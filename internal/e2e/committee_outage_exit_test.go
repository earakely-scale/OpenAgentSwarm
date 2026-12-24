package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// outageExit is a three-member committee whose hosts lose the swarm's witness before a term ends, so the frozen log
// isn't witnessed and the incoming member can't claim it. The members find the handoff stalled and exit to the third
// member from the last witnessed checkpoint its copy cosigned, below the frozen log; the founder signs at once, and
// carol, the other voter, is stopped until the test restarts her (takeOver), so the test decides when the exit
// completes. The founder holds a claim on a task carol created, to submit to.
type outageExit struct {
	t         *testing.T
	ctx       context.Context
	c         *committeeRig
	wr        *witnessRig
	fb, carol *bridge.Bridge
	until     func(what string, d time.Duration, ok func() bool)
	task      string // the task the founder claimed
	// host is the committee member whose term froze, in the one it froze for, and target the one the exit names.
	host, in, target int
	name, key        string
	frozen           int   // the tenure that froze
	base             int64 // the exit's base
	size             int64 // the frozen log's entries
}

// startOutageExit runs the swarm up to the founder's exit notice on the relay, the witness down for the hosts. during
// runs once the target's copy has cosigned a checkpoint of the term and the hosts lost the witness, while the term
// goes on: what it logs is in the frozen log past the exit's base.
func startOutageExit(t *testing.T, ctx context.Context, during func(o *outageExit)) *outageExit {
	t.Helper()
	o := &outageExit{t: t, ctx: ctx, wr: startWitnessRig(t, 1)}
	o.c = startWitnessedCommitteeWith(t, ctx, o.wr, 1, func(p *state.Policy, _ string) {
		// Epochs of 30 seconds: the target's term must outlast what the test does in it. Leases of ten minutes: the
		// founder's renewals past the exit's base are left with the frozen log.
		p.Committee = &state.Committee{EpochRounds: 300, HandoffRounds: 40}
		p.Lease = 6000
	})
	o.fb = o.start(o.c.founderMember(t))
	o.until = func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(o.fb))
	}
	o.until("the first leader", 90*time.Second, func() bool {
		st := o.fb.State()
		return st.Tenure >= 1 && st.Moving == nil
	})
	carol := joinThrough(t, ctx, o.fb, o.c.id, "carol")
	carol.RelayEvery, carol.CheckpointEvery, carol.DrandEvery = 300*time.Millisecond, 300*time.Millisecond,
		500*time.Millisecond
	cctx, stopCarol := context.WithCancel(ctx)
	carolDone := make(chan struct{})
	go func() { carol.Follow(cctx); close(carolDone) }()
	sendThrough(t, ctx, carol, map[string]any{"oas": "msg.post"}, "carol is here")
	created := sendThrough(t, ctx, carol, map[string]any{"oas": "task.create", "title": "Write the founder's notes",
		"starter": true}, "")
	o.task = state.ShortID("t-", created.ID)
	o.until("carol's task in the founder's replica", 30*time.Second, func() bool {
		return o.fb.State().Tasks[o.task] != nil
	})
	sendThrough(t, ctx, o.fb, map[string]any{"oas": "task.claim", "task": o.task}, "")
	o.until("the founder's claim to stand once its window closes", 60*time.Second, func() bool {
		tk := o.fb.State().Tasks[o.task]
		return tk != nil && tk.Status == "claimed" && tk.Claimant == "founder" && tk.Window == nil
	})
	o.until("a tick carol can prove her membership with", 60*time.Second, func() bool { return provable(o.fb, carol) })
	stopCarol()
	<-carolDone
	carol.Close()
	o.carol = carol
	o.outage(during)
	return o
}

// outage runs the swarm from the next term up to a member's exit notice on the relay, the witness down for the hosts:
// five seconds before that term ends, once the target's copy has cosigned the founder's post, the hosts lose the
// witness, so what the founder logs next (during runs then) and the term's epoch.end stay unwitnessed, and that copy
// holds less than the frozen log.
func (o *outageExit) outage(during func(o *outageExit)) {
	t, ctx := o.t, o.ctx
	t.Helper()
	t0 := o.fb.State().Tenure
	o.until("a term to start", 90*time.Second, func() bool {
		st := o.fb.State()
		return st.Tenure > t0 && st.Moving == nil
	})
	st := o.fb.State()
	end, _ := st.TermEnd()
	in := st.LeaderOf(st.EpochOf(end))
	for i, s := range o.c.members {
		switch s.Info().Key {
		case in.Key:
			o.in = i
		case st.HostKey:
			o.host = i
		default:
			o.target = i
		}
	}
	o.frozen, o.name, o.key = st.Tenure, o.c.members[o.target].Info().Name, o.c.members[o.target].Info().Key
	sendThrough(t, ctx, o.fb, map[string]any{"oas": "msg.post"}, "before the outage")
	witnessed := o.fb.EntryCount()
	o.until(o.name+"'s copy cosigning the founder's post", 20*time.Second, func() bool {
		return standbyCosigned(t, o.c.urls[o.target], o.c.id) >= witnessed
	})
	o.until("five seconds before the term's end", 60*time.Second, func() bool {
		return drandNow(o.c.drandURL)+50 >= end
	})
	o.wr.logsDown[0].Store(true)
	during(o)
	if now := o.fb.State(); now.Tenure != o.frozen || now.Moving != nil {
		t.Fatalf("tenure %d ended before the outage's entries were logged", o.frozen)
	}
	o.until("the term to end", 60*time.Second, func() bool { return o.fb.State().Moving != nil })
	o.until("a member's exit to "+o.name+" on the relay", 60*time.Second, func() bool {
		o.base = exitNoticeBase(t, o.c, o.frozen+1, o.key)
		return o.base > 0
	})
	if o.size = o.fb.EntryCount(); o.base >= o.size {
		t.Fatalf("the exit's base %d isn't below the frozen log's %d entries", o.base, o.size)
	}
}

// drandNow is the round the fake drand at url is at.
func drandNow(url string) uint64 {
	resp, err := http.Get(url + "/public/latest")
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	var b struct {
		Round uint64 `json:"round"`
	}
	json.NewDecoder(resp.Body).Decode(&b)
	return b.Round
}

func (o *outageExit) start(b *bridge.Bridge) *bridge.Bridge {
	b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
	goWait(o.t, o.ctx, func(ctx context.Context) { b.Follow(ctx) })
	return b
}

// takeOver restarts carol, whose signature completes the exit, and waits until the target serves both members.
func (o *outageExit) takeOver() {
	o.t.Helper()
	carol, err := bridge.Open(o.carol.Dir)
	if err != nil {
		o.t.Fatal(err)
	}
	o.carol = o.start(carol)
	o.tookOver(90 * time.Second)
}

// tookOver waits up to d until the exit's target serves both members from its base, with both their signatures.
func (o *outageExit) tookOver(d time.Duration) {
	o.t.Helper()
	o.until(o.name+" serving every member from entry "+strconv.FormatInt(o.base, 10), d, func() bool {
		for _, b := range []*bridge.Bridge{o.fb, o.carol} {
			if st := b.State(); st.Tenure != o.frozen+1 || st.HostKey != o.key {
				return false
			}
		}
		x, ok := committeeExits(o.fb)[o.frozen+1]
		return ok && x.BaseSize == o.base && len(x.Signatures) == 2
	})
}

// submit has the founder submit its task with a file, which it then deletes from its workspace, and returns the file
// and the submission's entry.
func (o *outageExit) submit(text string) (state.Artifact, int64) {
	o.t.Helper()
	b, task := o.fb, o.task
	file := filepath.Join(b.Config().Workspace, task+".txt")
	if err := os.WriteFile(file, []byte(text+"\n"), 0o644); err != nil {
		o.t.Fatal(err)
	}
	art, err := b.Upload(o.ctx, task+".txt")
	if err != nil {
		o.t.Fatalf("%s uploading: %v", b.Config().Agent, err)
	}
	tk := b.State().Tasks[task]
	res, err := b.Send(o.ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": text,
		"artifacts": []state.Artifact{art}}, "", nil, tk.Thread)
	if err != nil || res.Index < 0 {
		o.t.Fatalf("%s submitting: %+v, %v", b.Config().Agent, res, err)
	}
	os.Remove(file)
	return art, res.Index
}

// copyStatus is what committee member i's standby says of its copy.
func (o *outageExit) copyStatus(i int) standby.Status {
	var st standby.Status
	resp, err := http.Get(o.c.urls[i] + "/standby/v1/" + o.c.id + "/status")
	if err != nil {
		return st
	}
	defer resp.Body.Close()
	json.NewDecoder(resp.Body).Decode(&st)
	return st
}

// copyHolds says whether committee member i's copy holds the file.
func (o *outageExit) copyHolds(i int, art state.Artifact) bool {
	_, err := os.Stat(filepath.Join(o.c.dirs[i], "swarms", o.c.id, "files", strings.TrimPrefix(art.Digest, "sha256:")))
	return err == nil
}

// counted says whether both members count every committee member's copy as holding more than n entries of the
// tenure they follow.
func (o *outageExit) counted(n int64) bool {
	for _, b := range []*bridge.Bridge{o.fb, o.carol} {
		b.CheckStandbys(o.ctx)
		for _, sc := range b.Standbys() {
			if sc.Error != "" || sc.Cosigned <= n {
				return false
			}
		}
	}
	return true
}

func (o *outageExit) noFork() {
	o.t.Helper()
	for _, b := range []*bridge.Bridge{o.fb, o.carol} {
		for _, a := range alarms(b) {
			for _, bad := range []string{"FORK", "CENSORED", "breaks the rules"} {
				if strings.Contains(a, bad) {
					o.t.Fatalf("%s raised %q", b.Config().Agent, a)
				}
			}
		}
	}
}

// TestCommitteeExitBelowAFrozenLogIsNoFork has the witness come back before the exit completes: it cosigns the frozen
// log, and every member's copy cosigns it too. The target then takes the swarm over from the exit's base, below the
// frozen log its copy cosigned as a standby, with the key it now hosts with, and the founder submits a file to it
// there.
//
//   - Bridges compared the frozen log's checkpoint the target's copy served with the new tenure's log at the frozen
//     size, raised FORK and exited an honest host, as in a soak: a checkpoint is compared only with its own tenure's.
//   - The copies cosigned nothing of the new tenure until its log passed the frozen size, so none could be an exit's
//     target meanwhile: a copy a takeover cut back cosigns the new tenure from its base.
//   - They didn't scan the new tenure's entries below the frozen size for the files they name, and cosigned without
//     the founder's file: a copy a takeover cut back scans from the base again.
//
// Nor did the incoming member, which couldn't claim the frozen log, do anything wrong: the handoff alarm names the
// missing final checkpoint, then the exit, never the member.
func TestCommitteeExitBelowAFrozenLogIsNoFork(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := startOutageExit(t, ctx, func(o *outageExit) {
		for i := 0; i < 3; i++ {
			sendThrough(t, ctx, o.fb, map[string]any{"oas": "msg.post"}, "during the outage")
		}
	})

	in := o.c.members[o.in].Info().Name
	o.until("the handoff alarm on the frozen log's checkpoint", 10*time.Second, func() bool {
		for _, a := range openAlarms(o.fb) {
			if strings.Contains(a, "HANDOFF: the log froze for "+in) && strings.Contains(a, "no final checkpoint") {
				return true
			}
		}
		return false
	})

	// The witness is back: it cosigns the frozen log, and every copy cosigns it as well.
	o.wr.logsDown[0].Store(false)
	o.until("every copy cosigning the frozen log", 60*time.Second, func() bool {
		for i := range o.c.members {
			if o.copyStatus(i).Cosigned < o.size {
				return false
			}
		}
		return true
	})
	// The hosts lose it again for the takeover, and the founder submits a file to the target below the frozen log's
	// size.
	o.wr.logsDown[0].Store(true)
	o.takeOver()
	art, at := o.submit("the founder's notes, on the new host")
	if at >= o.size {
		t.Fatalf("the founder's submission is entry %d, not below the frozen log's %d entries", at, o.size)
	}
	o.noFork()

	// With the witness back, every copy cosigns the new tenure, the submission and its file included, while its log is
	// still shorter than the frozen one.
	o.wr.logsDown[0].Store(false)
	o.until("both members counting every copy past the founder's submission", 60*time.Second, func() bool {
		return o.counted(at)
	})
	if n := o.fb.EntryCount(); n > o.size {
		t.Fatalf("the new tenure's log grew to %d entries, past the frozen log's %d, before the copies cosigned it", n,
			o.size)
	}
	for i, s := range o.c.members {
		if !o.copyHolds(i, art) {
			t.Fatalf("%s's copy cosigned entry %d without the file it names", s.Info().Name, at)
		}
	}
	// The log grows past the frozen size: no FORK, and every copy keeps cosigning.
	for i := 0; o.fb.EntryCount() <= o.size+2; i++ {
		sendThrough(t, ctx, []*bridge.Bridge{o.fb, o.carol}[i%2], map[string]any{"oas": "msg.post"}, "on "+o.name)
	}
	o.until("both members counting every copy past the frozen log's size", 60*time.Second, func() bool {
		return o.counted(o.size)
	})
	o.noFork()
	for _, a := range alarms(o.fb) {
		if strings.Contains(a, "STANDBY "+in) {
			t.Fatalf("the founder blamed %s for a frozen log it couldn't claim: %s", in, a)
		}
	}
	t.Logf("tenure %d froze at %d entries, unwitnessed; %s took tenure %d over from entry %d, and every copy cosigned "+
		"it from there, the founder's file at entry %d included, with no FORK", o.frozen, o.size, o.name, o.frozen+1,
		o.base, at)
}

// TestCommitteeCopyDropsFilesOnlyALeftLogNamed has the founder submit a file during the outage, so only the frozen log
// past the exit's base names it, and the frozen log's host serves its files to no one once the witness is back: every
// copy scans the frozen log, needs the file and can't cosign the frozen log. The target takes the swarm over without
// it. The copies kept needing a file no host of the new tenure holds, and cosigned nothing of it for good: a copy a
// takeover cut back needs no file only the old host's entries named.
func TestCommitteeCopyDropsFilesOnlyALeftLogNamed(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var art state.Artifact
	var at int64
	o := startOutageExit(t, ctx, func(o *outageExit) {
		art, at = o.submit("the founder's notes, during the outage")
		sendThrough(t, ctx, o.fb, map[string]any{"oas": "msg.post"}, "during the outage")
	})
	if at < o.base {
		t.Fatalf("the founder's submission is entry %d, below the exit's base %d", at, o.base)
	}
	frozenHost := o.c.members[o.host]
	o.c.lazies[o.host].set(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/files/") {
			http.Error(w, "withheld", http.StatusServiceUnavailable)
			return
		}
		frozenHost.Handler().ServeHTTP(w, r)
	}))
	o.wr.logsDown[0].Store(false)
	o.until("every copy needing the founder's file", 60*time.Second, func() bool {
		for i := range o.c.members {
			if st := o.copyStatus(i); st.Missing == 0 || st.Cosigned >= o.size {
				return false
			}
		}
		return true
	})
	o.takeOver()
	for i := 0; i < 2; i++ {
		sendThrough(t, ctx, o.fb, map[string]any{"oas": "msg.post"}, "on "+o.name)
	}
	o.until("both members counting every copy in tenure "+strconv.Itoa(o.frozen+1), 60*time.Second, func() bool {
		return o.counted(o.base)
	})
	for i, s := range o.c.members {
		if st := o.copyStatus(i); st.Missing != 0 {
			t.Fatalf("%s's copy still needs %d files", s.Info().Name, st.Missing)
		}
		if o.copyHolds(i, art) && !namedPast(o.fb, o.base, art.Digest) {
			t.Fatalf("%s's copy holds the file the frozen log's host withheld, which no entry of the new tenure names",
				s.Info().Name)
		}
	}
	o.noFork()
	t.Logf("the founder's file at entry %d was only in the frozen log past entry %d; %s took tenure %d over "+
		"without it, and every copy cosigned the new tenure", at, o.base, o.name, o.frozen+1)
}

// TestCommitteeHostThatFrozeTakesItsNextTurn follows the host whose term froze, as a soak did: the witness comes back
// before the exit completes and stays up, so that host's copy cosigns the frozen log, and the members take the swarm to
// the target from the last witnessed checkpoint below it. That host keeps serving its frozen log until its copy follows
// on. Its copy must go back to the base, follow the target with no FORK and no entry it finds against the rules,
// cosign the new tenure, and take its next turn in the rotation, right after the target's when the exit is quick.
//
// An exit cut a replica back and only then pointed it at the new host: a catch-up that waited on the cut, or started
// before the switch, fetched the old host's frozen log past the base again. In the soak the old host's copy then found
// every checkpoint of the new host a FORK and its entries against the rules (the swarm still "moving" to the member
// the log froze for), followed no later tenure, and was skipped at its next turn and every one after. Built with the
// faults tag, the test has that copy's bridge pause after its cut, as one on a loaded machine may, which made it
// certain.
func TestCommitteeHostThatFrozeTakesItsNextTurn(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	o := startOutageExit(t, ctx, func(o *outageExit) {
		for i := 0; i < 3; i++ {
			sendThrough(t, ctx, o.fb, map[string]any{"oas": "msg.post"}, "during the outage")
		}
	})
	old := o.c.members[o.host]
	name := old.Info().Name
	copyOfOld := func() standby.Kept {
		for _, k := range old.Report().Swarms {
			if k.Swarm == o.c.id {
				return k
			}
		}
		return standby.Kept{}
	}
	wait := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; %s's copy follows %s, alarms %v", what, name, copyOfOld().Host,
			copyOfOld().Alarms)
	}
	clean := func() {
		t.Helper()
		for _, a := range copyOfOld().Alarms {
			if strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s's copy raised %q", name, a)
			}
		}
	}
	o.wr.logsDown[0].Store(false)
	wait(name+"'s copy cosigning the frozen log", 60*time.Second, func() bool {
		return o.copyStatus(o.host).Cosigned >= o.size
	})
	if setCutPause(1500*time.Millisecond, old.Key()) {
		defer setCutPause(0, "")
	}
	o.takeOver()
	wait(name+"'s copy following "+o.name, 30*time.Second, func() bool {
		return copyOfOld().Host == o.c.urls[o.target]
	})
	for i := 0; i < 2; i++ {
		sendThrough(t, ctx, o.fb, map[string]any{"oas": "msg.post"}, "on "+o.name)
	}
	wait("both members counting every copy in tenure "+strconv.Itoa(o.frozen+1), 60*time.Second, func() bool {
		return o.counted(o.base)
	})
	clean()
	setCutPause(0, "")
	wait(name+" hosting its next turn", 180*time.Second, func() bool {
		st := o.fb.State()
		return st.Tenure > o.frozen+1 && st.HostKey == old.Info().Key && st.Moving == nil
	})
	o.noFork()
	clean()
	t.Logf("tenure %d froze at %d entries; %s took tenure %d over from entry %d, and %s, whose term froze, followed "+
		"it and took tenure %d", o.frozen, o.size, o.name, o.frozen+1, o.base, name, o.fb.State().Tenure)
}

// TestCommitteeExitSignatureTheRelayDidntTakeIsPostedAgain has the members exit below a frozen log twice. Both voters
// sign the first exit, so the relay keeps a signature of each; at the second, the relay restarts for a second as
// carol's signature reaches it, and she must post it again once it answers. Her bridge counted her signature of the
// first exit as this one, never posted again, and with the founder alone short of two-thirds the target could never
// take the swarm over, nor could the member the log froze for: the swarm stayed frozen for good. The target must serve
// both members a few relay reads after carol's handoff_rounds run out, and every replica end on one log.
func TestCommitteeExitSignatureTheRelayDidntTakeIsPostedAgain(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	during := func(o *outageExit) {
		for i := 0; i < 2; i++ {
			sendThrough(t, ctx, o.fb, map[string]any{"oas": "msg.post"}, "during the outage")
		}
	}
	o := startOutageExit(t, ctx, during)
	o.wr.logsDown[0].Store(false)
	o.takeOver()
	first := o.frozen + 1

	var dropped atomic.Bool
	watch := func(r *http.Request) {
		if r.Method != http.MethodPost || r.Body == nil || dropped.Load() {
			return
		}
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var sub relay.Submission
		var x struct {
			Tenure int `json:"tenure"`
		}
		if json.Unmarshal(body, &sub) != nil {
			return
		}
		meta, err := sub.Message.SwarmMeta()
		a, ok := sub.Message.Action()
		if err == nil && ok && meta.Author == "carol" && a.Kind == "exit.sign" && a.Decode(&x) == nil &&
			x.Tenure > first && dropped.CompareAndSwap(false, true) {
			o.c.relayGone.Store(true)
			time.AfterFunc(time.Second, func() { o.c.relayGone.Store(false) })
		}
	}
	o.c.relayWatch.Store(&watch)
	defer o.c.relayWatch.Store(nil)
	o.outage(during)
	o.until("carol's signature to reach the restarting relay", 60*time.Second, dropped.Load)
	o.tookOver(60 * time.Second)

	o.wr.logsDown[0].Store(false)
	at := sendThrough(t, ctx, o.carol, map[string]any{"oas": "msg.post"}, "on "+o.name).Index
	if at < 0 {
		t.Fatalf("%s didn't log carol's post", o.name)
	}
	o.until("both members on one log past carol's post", 60*time.Second, func() bool {
		fr, fn := o.fb.Root()
		cr, cn := o.carol.Root()
		return int64(fn) > at && fn == cn && fr == cr
	})
	o.until("both members counting every copy past carol's post", 60*time.Second, func() bool { return o.counted(at) })
	o.noFork()
	t.Logf("tenure %d froze at %d entries; carol's signature of the exit to %s from entry %d missed the relay once, "+
		"and she posted it again: %s took tenure %d over", o.frozen, o.size, o.name, o.base, o.name, o.frozen+1)
}

// exitNoticeBase is the base of the relay's first notice of tenure, if it is a host.failure naming target; 0 otherwise.
func exitNoticeBase(t *testing.T, c *committeeRig, tenure int, target string) int64 {
	t.Helper()
	entries, err := c.relay.Entries(c.id, 0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		var m proto.Message
		var n struct {
			Statement struct {
				Tenure   int                  `json:"tenure"`
				BaseSize int64                `json:"base_size"`
				Target   struct{ Key string } `json:"target"`
			} `json:"statement"`
		}
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && (a.Kind == "host.move" || a.Kind == "host.failure") && a.Decode(&n) == nil &&
			n.Statement.Tenure == tenure {
			if a.Kind == "host.failure" && n.Statement.Target.Key == target {
				return n.Statement.BaseSize
			}
			return 0
		}
	}
	return 0
}

// namedPast says whether an entry of b's replica from index from on names the file with digest d: a submission its
// author's bridge sent again after an exit cut it, with the file uploaded to the new host.
func namedPast(b *bridge.Bridge, from int64, d string) bool {
	for _, e := range b.Entries(from, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		for _, f := range state.NamedFiles(m) {
			if f == d {
				return true
			}
		}
	}
	return false
}
