package bridge

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A relay entry the host hasn't logged is looked for again on every relay poll. The first look walks the log; each
// later one walks only what was logged since, where it used to walk the whole log every time, with b.mu held.
func TestRelayEntriesAreLookedForInWhatWasLoggedSince(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 300)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	later, early := &RelayedEntry{ID: log[350].ID}, &RelayedEntry{ID: log[120].ID}
	look := func(r *RelayedEntry) (int64, bool) {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.loggedLocked(r.ID, &r.searched)
	}
	if _, ok := look(later); ok || later.searched != 300 {
		t.Fatalf("found entry 350 in a log of 300, or looked through %d", later.searched)
	}
	if i, ok := look(early); !ok || i != 120 {
		t.Fatalf("the first look found entry 120 at %d, %v", i, ok)
	}
	for _, e := range log[300:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if i, ok := look(later); !ok || i != 350 || later.searched != 400 {
		t.Fatalf("entry 350, logged since the last look, found at %d, %v; looked through %d", i, ok, later.searched)
	}
	if _, ok := look(early); ok {
		t.Fatal("a later look walked the entries an earlier one had")
	}
	// An exit's rewind drops the entries past the base: they are looked through again as the new host logs them.
	b.mu.Lock()
	b.relayed = []*RelayedEntry{later}
	b.mu.Unlock()
	b.truncate(250, nil)
	if later.searched != 250 {
		t.Fatalf("after a rewind to 250 the entry counts %d entries looked through", later.searched)
	}
	for _, e := range log[250:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if i, ok := look(later); !ok || i != 350 {
		t.Fatalf("after the rewind, entry 350 found at %d, %v", i, ok)
	}
}

// A relayed message whose author's chain is past this replica's, which lacks the author's earlier messages (the host
// didn't serve them, or didn't log them), waits until the replica catches up: it counts toward the host's stall, and
// once the replica holds the earlier messages it is checked as any other. It used to count as superseded for good, so
// a member short of the log never found a dead host failed from another member's relayed message, never signed the
// exit, and an exit that needed its signature never completed (trace validation of formal/exit, internal/e2e).
func TestARelayedMessageAheadOfTheReplicaWaits(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 300)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var r *RelayedEntry
	at := 0
	for i := 300; i < len(log) && r == nil; i++ {
		var m proto.Message
		if json.Unmarshal(log[i].Message, &m) != nil {
			continue
		}
		meta, err := m.SwarmMeta()
		if mem := b.State().Members[meta.Author]; err == nil && mem != nil && meta.N > mem.N+1 {
			// Received after every tick in the log, so no grace has passed.
			r = &RelayedEntry{ID: log[i].ID, Author: meta.Author, Round: 1 << 40, Status: "waiting", m: m, n: meta.N}
			at = i
		}
	}
	if r == nil {
		t.Fatal("no message past 300 whose author has an earlier one past 300")
	}
	check := func() string {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.relayed = []*RelayedEntry{r}
		b.checkRelayedLocked("relay-1")
		return r.Status
	}
	if s := check(); s != "waiting" {
		t.Fatalf("entry %d's message, its author's earlier ones not held: %s", at, s)
	}
	b.mu.Lock()
	b.lastAdvance, b.waitingSince = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
	finding := b.failureLocked()
	b.mu.Unlock()
	if finding != "stall" {
		t.Fatalf("a replica behind a relayed message that has waited an hour finds %q", finding)
	}
	// Held whole by this replica, a host that answers never logged the author's earlier messages: it can't log this one
	// either, and isn't held to it.
	b.mu.Lock()
	b.hostAnswered, b.hostSize = true, b.entries.len()
	finding = b.failureLocked()
	b.hostAnswered, b.hostSize = false, 0
	b.mu.Unlock()
	if finding != "" {
		t.Fatalf("a replica holding all the host serves, behind the message's author, finds %q", finding)
	}
	for _, e := range log[300:at] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if s := check(); s != "waiting" {
		t.Fatalf("entry %d's message, the replica just short of it: %s", at, s)
	}
	if err := b.applyEntry(log[at], 0); err != nil {
		t.Fatal(err)
	}
	if s := check(); s != "logged" {
		t.Fatalf("entry %d's message once logged: %s", at, s)
	}
}

// A relayed message that names a file is never an omission: the relay carries no files, so a host that took the swarm
// over, or any host its author didn't upload the file to, can't log it from the relay, and leaving it out proves
// nothing against that host. Its author's bridge uploads the file and sends it again. A live soak had every bridge
// raise CENSORED against a committee's new host, and exit from it, over a task.submit sent during the handoff, whose
// bundle only the outgoing host held. A message naming no file is omitted as before.
func TestARelayedMessageNamingAFileIsNoOmission(t *testing.T) {
	path, g, log := submitsLog(t)
	check := func(kind string, files bool) string {
		t.Helper()
		for i := 150; i < len(log); i++ {
			var m proto.Message
			if json.Unmarshal(log[i].Message, &m) != nil {
				continue
			}
			a, _ := m.Action()
			meta, _ := m.SwarmMeta()
			if a.Kind != kind || (len(state.NamedFiles(m)) > 0) != files {
				continue
			}
			b, err := Open(loadMembership(t, path, g, int64(i)))
			if err != nil {
				t.Fatal(err)
			}
			defer b.Close()
			b.mu.Lock()
			defer b.mu.Unlock()
			// Received at round 0, so the grace has long passed at a tick logged next, which the rules take it
			// right before.
			r := &RelayedEntry{ID: log[i].ID, Author: meta.Author, Kind: kind, Status: "waiting", m: m, n: meta.N}
			b.relayed = []*RelayedEntry{r}
			b.checkRelayedLocked("relay-1")
			round := b.st.Round + 1
			b.omitAtTickLocked(int64(i), round)
			readRelayFrom(b, round)
			return r.Status
		}
		kinds := map[string]int{}
		for _, e := range log {
			var m proto.Message
			json.Unmarshal(e.Message, &m)
			a, _ := m.Action()
			kinds[a.Kind]++
		}
		t.Fatalf("no %s past entry 150 (naming files: %v): %v", kind, files, kinds)
		return ""
	}
	if s := check("task.submit", true); s != "waiting" {
		t.Fatalf("a relayed task.submit naming a file, past the grace: %s", s)
	}
	if s := check("msg.post", false); s != "omitted" {
		t.Fatalf("a relayed post, past the grace: %s", s)
	}
}

// submitsLog is a rules-3 log of 400 entries by a founder and five members, whose tasks are submitted as soon as they
// are claimed (no rules-5 claim windows), with files.
func submitsLog(t *testing.T) (string, *loadLog, []host.Entry) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 7)
	founder := &loadActor{id: "founder", key: g.key()}
	if !g.send(founder, state.Genesis{Kind: "swarm.genesis", Name: "load", Goal: "Carry a load",
		Join: state.Join{Mode: "open"}, HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: 3,
		Policy: state.Policy{Voting: "all", MinOpen: 1, MaxOpen: 20}}, "", nil) {
		t.Fatal("genesis refused")
	}
	g.members, g.byID[founder.id] = append(g.members, founder), founder
	for i := 0; i < 5; i++ {
		a := &loadActor{id: fmt.Sprintf("load-%d", i), key: g.key()}
		if !g.send(a, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
			t.Fatalf("join of %s refused", a.id)
		}
		g.members, g.byID[a.id] = append(g.members, a), a
	}
	g.grow(400, 0.3)
	return path, g, readLog(t, path)
}

// A relayed message that names a file and that the rules can no longer take (its author's chain moved on: the author's
// bridge dropped it and sent another in its place) is superseded, as one naming no file is. It used to wait for good,
// since a message naming a file was set aside before the rules were asked: every bridge counted it toward the host's
// stall, and every host that took the swarm over stalled the same way. In the federation soak a child's bridge dropped
// a task.submit as its host died, the relay kept it, and the child's members left two healthy standbys in turn within
// eight minutes, spending every standby it had.
func TestARelayedMessageNamingAFileTheRulesNoLongerTakeIsSuperseded(t *testing.T) {
	path, g, log := submitsLog(t)
	for i := 150; i < len(log); i++ {
		var m proto.Message
		if json.Unmarshal(log[i].Message, &m) != nil {
			continue
		}
		a, _ := m.Action()
		meta, _ := m.SwarmMeta()
		if a.Kind != "task.submit" || len(state.NamedFiles(m)) == 0 {
			continue
		}
		// Another message in its place in its author's chain, not logged: the one logged at i took its place.
		other := m
		other.MessageID = "another-" + m.MessageID
		meta.Key, meta.Sig = "", ""
		if err := proto.Sign(&other, meta, g.byID[meta.Author].key); err != nil {
			t.Fatal(err)
		}
		id, _, err := proto.ID(other)
		if err != nil {
			t.Fatal(err)
		}
		b, err := Open(loadMembership(t, path, g, int64(i+1)))
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		b.mu.Lock()
		defer b.mu.Unlock()
		r := &RelayedEntry{ID: id, Author: meta.Author, Kind: a.Kind, Round: 1 << 40, Status: "waiting", m: other,
			n: meta.N}
		b.relayed = []*RelayedEntry{r}
		b.checkRelayedLocked("relay-1")
		if r.Status != "superseded" {
			t.Fatalf("a relayed task.submit naming a file, in a place its author's chain took with another: %s", r.Status)
		}
		b.lastAdvance, b.waitingSince = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
		if f := b.failureLocked(); f != "" {
			t.Fatalf("an hour later, with nothing else waiting, the host is found failed: %s", f)
		}
		return
	}
	t.Fatal("no task.submit naming a file past entry 150")
}

// A message that reached the relay while the swarm had no host gets its grace from when the host that took the swarm
// over could log it, this bridge's first drand read in its tenure, not from that host's first tick: it ticks first at
// the rounds its clock owed, from before it took over. A validation soak had three bridges raise CENSORED against a
// new host that had taken the swarm over a few rounds before, over a task.claim sent while the old host was down,
// counted from a catch-up tick 20 rounds before the tick that "left it out".
func TestRelayGraceCountsFromTheTakeoverNotACatchUpTick(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 8)
	g.genesis(4)
	g.grow(300, 0.3)
	log := readLog(t, path)
	at := -1
	var m proto.Message
	for i := 150; i < len(log) && at < 0; i++ {
		var x proto.Message
		if json.Unmarshal(log[i].Message, &x) != nil {
			continue
		}
		if a, _ := x.Action(); a.Kind == "msg.post" && len(state.NamedFiles(x)) == 0 {
			at, m = i, x
		}
	}
	if at < 0 {
		t.Fatal("no msg.post past entry 150")
	}
	meta, _ := m.SwarmMeta()
	b, err := Open(loadMembership(t, path, g, int64(at)))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	status := func(unread bool, ticks ...uint64) string {
		t.Helper()
		r := &RelayedEntry{ID: log[at].ID, Author: meta.Author, Kind: "msg.post", Status: "waiting", m: m, n: meta.N,
			Round: 990} // received while the swarm had no host
		b.relayed = []*RelayedEntry{r}
		b.st.Tenure, b.tenureUnread, b.tenureFrom = 1, unread, 1000 // the new host took over at about round 1000
		b.checkRelayedLocked("relay-1")
		for _, round := range ticks {
			b.omitAtTickLocked(int64(at), round)
		}
		readRelayFrom(b, ticks[len(ticks)-1])
		return r.Status
	}
	// Its first tick is at round 995, a round its clock owed from before the takeover.
	if s := status(false, 995, 1015); s != "waiting" {
		t.Fatalf("a tick 15 rounds after the takeover, 20 after the host's catch-up tick: %s", s)
	}
	if s := status(true, 995, 1030); s != "waiting" {
		t.Fatalf("before this bridge read drand in the new tenure: %s", s)
	}
	if s := status(false, 995, 1020); s != "omitted" {
		t.Fatalf("a tick the grace after the takeover: %s", s)
	}
}

// TestARelayedMessageNamingAFileStallsTheHostUnlessItAnswersItLacksTheFile checks that a relayed message the rules
// take, naming a file the host answers it doesn't hold, doesn't find the host stalled: the relay carries no files, so a
// host that took the swarm over holds only those authors upload to it, and an author gone for good would have every
// host found stalled in turn until the standbys ran out. Once the host serves the file, the message it still doesn't
// log does; and so does a host that doesn't answer, or a dead host would never be left by a member whose replica is
// short of its checkpoint (formal/omission, served-live-prefix).
func TestARelayedMessageNamingAFileStallsTheHostUnlessItAnswersItLacksTheFile(t *testing.T) {
	path, g, log := submitsLog(t)
	for i := 150; i < len(log); i++ {
		var m proto.Message
		if json.Unmarshal(log[i].Message, &m) != nil {
			continue
		}
		a, _ := m.Action()
		meta, _ := m.SwarmMeta()
		files := state.NamedFiles(m)
		if a.Kind != "task.submit" || len(files) == 0 {
			continue
		}
		var served atomic.Bool
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			for _, d := range files {
				if r.URL.Path == "/s/x/files/"+strings.TrimPrefix(d, "sha256:") && served.Load() {
					return
				}
			}
			http.NotFound(w, r)
		}))
		defer srv.Close()
		b, err := Open(loadMembership(t, path, g, int64(i)))
		if err != nil {
			t.Fatal(err)
		}
		defer b.Close()
		id, _, err := proto.ID(m)
		if err != nil {
			t.Fatal(err)
		}
		b.mu.Lock()
		b.cfg.SwarmURL = srv.URL + "/s/x"
		b.hostAnswered = true
		r := &RelayedEntry{ID: id, Author: meta.Author, Kind: a.Kind, Round: 1 << 40, Status: "waiting", m: m, n: meta.N}
		b.relayed = []*RelayedEntry{r}
		b.checkRelayedLocked("relay-1")
		b.mu.Unlock()
		if r.Status != "waiting" {
			t.Fatalf("a relayed task.submit the rules take: %s", r.Status)
		}
		ctx := context.Background()
		stalled := func() string {
			b.probeRelayedFiles(ctx)
			b.mu.Lock()
			defer b.mu.Unlock()
			b.lastAdvance, b.waitingSince = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
			return b.failureLocked()
		}
		if f := stalled(); f != "" {
			t.Fatalf("an hour on, the host, which answers it doesn't hold %v, is found failed: %s", files, f)
		}
		served.Store(true)
		if f := stalled(); f != "stall" {
			t.Fatalf("an hour on, the host serves %v and hasn't logged the message: found %q, want stall", files, f)
		}
		served.Store(false)
		if f := stalled(); f != "" {
			t.Fatalf("an hour on, the host lacks %v again: found %q", files, f)
		}
		srv.Close()
		b.mu.Lock()
		b.hostAnswered = false // as a checkpoint read of a host that doesn't answer leaves it
		b.mu.Unlock()
		if f := stalled(); f != "stall" {
			t.Fatalf("an hour on, the host doesn't answer: found %q, want stall", f)
		}
		return
	}
	t.Fatal("no task.submit naming a file past entry 150")
}

// TestARelayedMessageAnExitCutWaitsAgain checks that an exit's rebuild puts a relayed message the old host logged past
// the base back to waiting, to be looked for in what the new host logs. It used to stay logged at its old index: the
// new host logs it again lower, its log shorter than that index, and under rules 5 a logged message waits until a final
// checkpoint covers its index, so a bridge found a quiet swarm's honest new host stalled.
func TestARelayedMessageAnExitCutWaitsAgain(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	b, err := Open(loadMembership(t, path, g, 400))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	var m proto.Message
	if err := json.Unmarshal(log[350].Message, &m); err != nil {
		t.Fatal(err)
	}
	meta, err := m.SwarmMeta()
	if err != nil {
		t.Fatal(err)
	}
	r := &RelayedEntry{ID: log[350].ID, Author: meta.Author, Round: 1 << 40, Status: "logged", Logged: 350, m: m,
		n: meta.N, searched: 400}
	// And one superseded at 400, whose author's chain the rewind may take back below it.
	passed := &RelayedEntry{ID: "sha256:" + strings.Repeat("00", 32), Author: meta.Author, Round: 1 << 40,
		Status: "superseded", m: m, n: meta.N, searched: 400}
	b.mu.Lock()
	b.relayed = []*RelayedEntry{r, passed}
	b.mu.Unlock()
	b.truncate(250, nil)
	if r.Status != "waiting" || r.Logged != 0 || r.searched != 250 {
		t.Fatalf("after a rewind to 250, a relayed message logged at 350: status %s, logged %d, looked through %d",
			r.Status, r.Logged, r.searched)
	}
	if passed.Status != "waiting" {
		t.Fatalf("after a rewind to 250, a relayed message superseded at 400: %s", passed.Status)
	}
	for _, e := range log[250:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	b.mu.Lock()
	b.checkRelayedLocked("relay-1")
	b.mu.Unlock()
	if r.Status != "logged" || r.Logged != 350 {
		t.Fatalf("once logged again: status %s at %d", r.Status, r.Logged)
	}
}

// claimBeforeItsTask is a rules-3 log ending in a clock.tick (entry tick), a task.create (c) and a claim of that task,
// and a replica at the tick, with the claim relayed and received at round 0: the claim reached the relay before its task
// was in the log, as when an exit cut the task and its author's bridge sent it again late.
func claimBeforeItsTask(t *testing.T) (b *Bridge, log []host.Entry, tick, c int, r *RelayedEntry) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 9)
	g.rules = 3
	g.genesis(4)
	g.grow(150, 0.5)
	tick = int(g.n)
	g.tick()
	c = int(g.n)
	creator := g.members[1]
	if !g.send(creator, map[string]any{"oas": "task.create", "title": "Relayed early", "starter": true}, "", nil) {
		t.Fatal("task.create refused")
	}
	var task string
	for id, x := range g.st.Tasks {
		if x.Title == "Relayed early" {
			task = id
		}
	}
	claimed := false
	for _, a := range g.members[1:] {
		if a != creator && !claimed {
			claimed = g.send(a, map[string]any{"oas": "task.claim", "task": task}, "", nil)
		}
	}
	if !claimed {
		t.Fatalf("every claim of %s refused", task)
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	log = readLog(t, path)
	var m proto.Message
	if err := json.Unmarshal(log[c+1].Message, &m); err != nil {
		t.Fatal(err)
	}
	meta, _ := m.SwarmMeta()
	b, err := Open(loadMembership(t, path, g, int64(tick)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, log, tick, c, &RelayedEntry{ID: log[c+1].ID, Author: meta.Author, Kind: "task.claim", Status: "waiting",
		m: m, n: meta.N}
}

// TestARelayedMessageIsOmittedOnlyAtATickTheRulesTookItBefore checks that a tick past a relayed message's grace counts
// as leaving it out only if the rules took the message right before that tick, as the host tries every relayed message
// it holds again right before each tick. A bridge used to count any tick of the tenure past the grace once the rules
// took the message at its replica's head: a claim relayed before its task was logged (an exit cut it, and the
// founder's bridge sent it again a minute later) was refused at the tick, taken once the task was logged, and held
// against the host as CENSORED before its next drain could log it (formal/omission, late-prefix).
func TestARelayedMessageIsOmittedOnlyAtATickTheRulesTookItBefore(t *testing.T) {
	b, log, tick, c, r := claimBeforeItsTask(t)
	b.mu.Lock()
	b.relayed = []*RelayedEntry{r}
	b.mu.Unlock()
	for _, e := range log[tick : c+1] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checkRelayedLocked("relay-1")
	if r.Status != "waiting" {
		t.Fatalf("a claim taken only once its task was logged at %d, after the tick at %d past its grace: %s", c, tick,
			r.Status)
	}
	round := b.st.Round + 1
	b.omitAtTickLocked(int64(c+1), round)
	readRelayFrom(b, round)
	if r.Status != "omitted" || len(b.omissions) != 1 || b.omissions[0].TickIndex != int64(c+1) {
		t.Fatalf("a claim the rules take right before a tick past its grace: %s, omissions %+v", r.Status, b.omissions)
	}
}

// TestARelayedMessageTheRulesRefuseIsJudgedAgain checks that a relayed message the rules refuse while its author's
// chain hasn't passed it isn't superseded for good: the entry it rests on may be logged later. It counts toward a stall
// only while the replica isn't caught up with a host that answers. It used to be superseded at the first refusal: a
// claim refused before its task reached a replica was never counted, and a replica short of a dead host's checkpoint
// never found the host failed (formal/omission, sticky-live-prefix).
func TestARelayedMessageTheRulesRefuseIsJudgedAgain(t *testing.T) {
	b, log, tick, c, r := claimBeforeItsTask(t)
	b.mu.Lock()
	b.relayed = []*RelayedEntry{r}
	b.checkRelayedLocked("relay-1")
	if r.Status != "refused" {
		t.Fatalf("a claim of a task the replica doesn't hold yet: %s", r.Status)
	}
	stalled := func(caught bool) string {
		b.hostAnswered, b.hostSize = true, b.entries.len()
		if !caught {
			b.hostSize++
		}
		b.lastAdvance, b.waitingSince = time.Now().Add(-time.Hour), time.Now().Add(-time.Hour)
		f := b.failureLocked()
		b.hostAnswered, b.hostSize = false, 0
		return f
	}
	if f := stalled(true); f != "" {
		t.Fatalf("an hour on, a host this replica holds whole, which can't log the claim either: found %q", f)
	}
	if f := stalled(false); f != "stall" {
		t.Fatalf("an hour on, a replica short of the host's checkpoint: found %q, want stall", f)
	}
	b.mu.Unlock()
	for _, e := range log[tick : c+1] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checkRelayedLocked("relay-1")
	if r.Status != "waiting" {
		t.Fatalf("the claim once its task is logged: %s", r.Status)
	}
}

// readRelayFrom settles the relay's entries as a read of the relay that began with the replica at round does. Call with
// b.mu held.
func readRelayFrom(b *Bridge, round uint64) {
	b.relayReadFrom = round
	b.checkRelayedLocked("relay-1")
}

// TestAnOmissionNeedsTheRelayToAnswerAfterTheTick checks that a relayed message the rules took right before a tick past
// its grace is omitted only once a read of the relay that began after this bridge applied the tick shows the relay
// answering: the host drains the relay right before each tick, and a relay lost before then held a message the host
// never could read. A farm soak had a member's post reach the relay just as a new host took the swarm over and the
// relay died for good; the members still reading it held the honest host as a censor at its first tick past the grace.
func TestAnOmissionNeedsTheRelayToAnswerAfterTheTick(t *testing.T) {
	b, log, tick, c, r := claimBeforeItsTask(t)
	b.mu.Lock()
	b.relayed = []*RelayedEntry{r}
	b.mu.Unlock()
	for _, e := range log[tick : c+1] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checkRelayedLocked("relay-1")
	round := b.st.Round + 1
	b.omitAtTickLocked(int64(c+1), round)
	if r.Status != "waiting" || len(b.omissions) != 0 {
		t.Fatalf("at the tick, before any read of the relay: %s, omissions %+v", r.Status, b.omissions)
	}
	readRelayFrom(b, round-1) // a read that began before this bridge applied the tick, the relay lost since
	if r.Status != "waiting" || len(b.omissions) != 0 {
		t.Fatalf("after a read that began before the tick: %s, omissions %+v", r.Status, b.omissions)
	}
	readRelayFrom(b, round)
	if r.Status != "omitted" || len(b.omissions) != 1 || b.omissions[0].TickIndex != int64(c+1) ||
		b.omissions[0].TickRound != round {
		t.Fatalf("after a read that began once the tick was applied: %s, omissions %+v", r.Status, b.omissions)
	}
}

// TestAnUploadOutlivesItsMessageUntilATenureBasePassesIt checks that a bridge keeps its copy of a file a message names
// after the message is logged, until a tenure's base passes the entry, below which no exit cuts. It used to drop the
// copy as soon as the message was logged: an exit that then cut the entry left the bridge sending the message again to
// a host that never held the file, which refused it for good, and the author's own bridge, its message pending, found
// the honest host stalled (a farm soak, the C1A schedule).
func TestAnUploadOutlivesItsMessageUntilATenureBasePassesIt(t *testing.T) {
	path, g := genLog(t, 100, 0.5)
	b, err := Open(loadMembership(t, path, g, 100))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	data := []byte("a submission's file")
	d := proto.Digest(data)
	b.keepUpload(d, data)
	m, err := proto.NewMessage(g.st.SwarmID, map[string]any{"oas": "task.submit", "task": "t-1",
		"artifacts": []map[string]any{{"name": "out.txt", "digest": d, "size": len(data)}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := proto.ID(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := b.holdPending(&pendingMsg{m: m, id: id, relayIndex: 1}); err != nil {
		t.Fatal(err)
	}
	kept := func() bool {
		_, err := os.Stat(filepath.Join(b.Dir, uploadsDir, strings.TrimPrefix(d, "sha256:")))
		return err == nil
	}
	b.popPending(id, 80)
	if !kept() {
		t.Fatal("once the message is logged at 80, its file's copy is gone, though an exit can still cut the entry")
	}
	for _, c := range []struct {
		base int64
		kept bool
	}{{80, true}, {81, false}} {
		b.mu.Lock()
		b.dropUploadsBeforeLocked(c.base)
		b.mu.Unlock()
		if kept() != c.kept {
			t.Fatalf("a tenure base at %d, the message logged at 80: copy kept %v, want %v", c.base, kept(), c.kept)
		}
	}
}
