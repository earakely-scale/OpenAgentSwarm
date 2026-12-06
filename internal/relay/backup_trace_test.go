package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Trace validation of formal/relay/Backup.tla: behaviors TLC draws from BackupTrace.tla replayed on a real backup
// relay, with the swarm's logs, notices, proofs and certificates made as the relay tests make them. The model's
// Send is a Submit that checks its post's proof and then waits in its drand read, before the relay's lock; its Apply
// lets that read answer, so the post is kept under the lock against what the relay holds by then. Each post reads
// drand through a client of its own, so the replay lets posts in flight go on in any order. A Restart fails the reads
// in flight and opens the relay again on its folder. After each step the relay's trust (the tenure it follows, its
// host and base, its decision, Then and served mark, and whether it is replacing), its mailbox's notices, and whether
// it would take a post with a proof of each tenure's log the swarm took must be the model's. The mapping is in
// formal/relay/README.md.

// heldDrand is one post's drand read: it reports that the post got that far (its proof checked) and waits for the
// replay to let it answer, or fail as the relay's restart fails it.
type heldDrand struct {
	at      chan struct{}
	release chan bool
}

func (h *heldDrand) RoundTrip(req *http.Request) (*http.Response, error) {
	close(h.at)
	if !<-h.release {
		return nil, errors.New("the relay restarted")
	}
	return &http.Response{StatusCode: http.StatusOK, Header: http.Header{}, Request: req,
		Body: io.NopCloser(strings.NewReader(`{"round":1000,"randomness":"00","signature":"00"}`))}, nil
}

type flight struct {
	key  string // the model's notice, or "" for a plain post
	held *heldDrand
	done chan error
}

// backupReplay is the swarm as Backup.tla's Init has it, and the backup relay. The model's hosts are the policy's
// standbys: In member-b, N member-c, C member-d; its voters founder, alice and bob.
type backupReplay struct {
	t        *testing.T
	ctx      context.Context
	rig      *rig
	backup   *Relay
	lost     *Relay
	w, early *world          // A's log frozen at F1 for In; A's log at E1
	note     Follow          // the lost relay's last follow note
	evidence *NoticeEvidence // the bridges' evidence of the lost relay's first notice of tenure 1, from its witnessed mailbox
	sbs      map[string]standby
	sbKeys   map[string]ed25519.PrivateKey
	rfirst   proto.Message // the lost relay's first notice of tenure 1, if any
	sizes    map[string]int64
	logs     [3]*world                // the log of each tenure the swarm took, frozen for the next once taken
	certs    [3]*exitcert.Certificate // the certificate of the exit that took it, if any
	notes    [3]string                // and that exit's base note
	msgs     map[string]proto.Message // the model's notices, by key
	keys     map[string]string        // and their message ids
	init     tlaState
	fly      []*flight
	round    uint64
	said     int
}

var modelHost = map[string]string{"In": "member-b", "N": "member-c", "C": "member-d", "X": "liar"}

// lieTenure is the tenure of the lost relay's made-up note, the model's LieT.
const lieTenure = 3

type tlaRec map[string]any

func rec(v any) tlaRec             { return tlaRec(v.(map[string]any)) }
func (r tlaRec) s(k string) string { return r[k].(string) }
func (r tlaRec) n(k string) int    { return int(r[k].(int64)) }
func (r tlaRec) b(k string) bool   { return r[k].(bool) }
func (r tlaRec) r(k string) tlaRec { return rec(r[k]) }

// stmtKey and noticeKey name a model statement and notice; "-" is none.
func stmtKey(s tlaRec) string {
	if s.n("t") == 0 {
		return "-"
	}
	return fmt.Sprintf("%s(%d,%s,%s)", s.s("k"), s.n("t"), s.s("h"), s.s("b"))
}

func noticeKey(n tlaRec) string {
	if stmtKey(n.r("s")) == "-" {
		return "-"
	}
	return stmtKey(n.r("s")) + "/" + n.s("a")
}

func newBackupReplay(t *testing.T, init tlaState) *backupReplay {
	t.Helper()
	x := &backupReplay{t: t, ctx: context.Background(), sbs: map[string]standby{}, sbKeys: map[string]ed25519.PrivateKey{},
		sizes: map[string]int64{}, msgs: map[string]proto.Message{}, keys: map[string]string{}, init: init, round: 2000}
	quiet := func(r *Relay) { r.log = log.New(io.Discard, "", 0) }
	x.lost = newRig(t, quiet).open()
	x.rig = newRig(t, quiet)
	x.backup = x.rig.open()
	w := newWorldOn(t, x.lost.VKey(), 5, true)
	w.certified = true
	for _, h := range []string{"In", "N", "C"} {
		x.sbs[h], x.sbKeys[h] = w.addStandby(modelHost[h])
	}
	w.policy["backup_relay"] = relayEntry(x.backup)
	if err := w.say(x.lost, "alice", w.keys["alice"], w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	first, note := rec(init["rfirst"]), init["note"].(string)
	takeNote := func() {
		f, ok, err := x.lost.Follow(w.swarm)
		if err != nil || !ok {
			t.Fatalf("the lost relay's follow note: %v", err)
		}
		x.note = f
	}
	if stmtKey(first) != "-" && first.s("b") == "E1" {
		if note == "stale" {
			takeNote()
		}
		p := w.tick(1001, "bob")
		x.rfirst = w.notice("host.failure", "bob", w.keys["bob"], x.sbs[first.s("h")])
		p.Moving, p.Electorate = w.prove("moving"), w.prove(exitcert.SummaryKey)
		if _, err := x.lost.Submit(x.ctx, w.swarm, Submission{Message: x.rfirst, Genesis: &w.genesis,
			Proof: p}); err != nil {
			t.Fatalf("bob's exit at the lost relay: %v", err)
		}
	}
	x.early = w.fork()
	x.sizes["E1"] = w.tree.Size()
	x.sizes["FX"] = 1 // the base of the made-up log of lyingNote
	for round := uint64(1002); round < 1005; round++ {
		if err := w.say(x.lost, "alice", w.keys["alice"], w.tick(round, "alice")); err != nil {
			t.Fatal(err)
		}
	}
	w.moving, w.handoff = ptr(x.sbs["In"]), map[string]any{"round": 1005, "from": w.hostKey()}
	if err := w.say(x.lost, "alice", w.keys["alice"], w.tick(1005, "alice")); err != nil {
		t.Fatal(err)
	}
	x.sizes["F1"] = w.tree.Size()
	if stmtKey(first) != "-" && first.s("b") == "F1" {
		if note == "stale" {
			takeNote()
		}
		author := "alice" // a host.move is admitted from its standby's key, on any member's proof
		if first.s("k") == "move" {
			x.rfirst = w.frozenNotice("host.move", modelHost["In"], x.sbKeys["In"], 1, x.sbs["In"])
		} else {
			x.rfirst, author = w.frozenNotice("host.failure", "bob", w.keys["bob"], 1, x.sbs[first.s("h")]), "bob"
		}
		if err := w.announce(x.lost, x.rfirst, w.withLeaves(w.fork().tick(1006, author))); err != nil {
			t.Fatalf("the lost relay's first notice: %v", err)
		}
	}
	// The witnesses cosign the lost relay's mailbox, and the bridges, which acted on its first notice, hold the
	// evidence of it, which they send beside the note (R3: trace/backup.cfg's NoteRule "first").
	witnessMailbox(t, w, x.lost)
	if stmtKey(first) != "-" {
		id, _, _ := proto.ID(x.rfirst)
		x.evidence = mailboxEvidence(t, x.lost, w.swarm, id)
	}
	if note != "stale" || stmtKey(first) == "-" {
		takeNote()
	}
	x.w = w
	x.logs[0] = w
	if stmtKey(first) != "-" {
		author := "bob"
		if first.s("k") == "move" {
			author = "In"
		}
		key := stmtKey(first) + "/" + author
		x.msgs[key] = x.rfirst
		id, _, _ := proto.ID(x.rfirst)
		x.keys[key] = id
	}
	return x
}

func ptr[T any](v T) *T { return &v }

func (x *backupReplay) fail(format string, a ...any) {
	x.t.Helper()
	x.t.Fatalf(format, a...)
}

// base is the size of the log at a model base: E1 and F1 in A's log, F2In or F2C where tenure 1's log froze.
func (x *backupReplay) base(b string) int64 {
	if b == "F2In" || b == "F2C" {
		return x.sizes["F2"]
	}
	return x.sizes[b]
}

// notice is the message a model notice stands for, made once and kept, so the same notice is the same message.
func (x *backupReplay) notice(n tlaRec) proto.Message {
	key := noticeKey(n)
	if m, ok := x.msgs[key]; ok {
		return m
	}
	s, a := n.r("s"), n.s("a")
	var m proto.Message
	switch t, k := s.n("t"), s.s("k"); {
	case t == 1 && k == "repl":
		m = x.w.replacementNotice(a, x.sbs["In"], x.backup.VKey())
	case t == 1 && k == "move":
		m = x.w.frozenNotice("host.move", modelHost["In"], x.sbKeys["In"], 1, x.sbs["In"])
	case t == 2 && k == "repl":
		m = x.logs[1].replacementNotice(a, x.sbs["N"], x.backup.VKey())
	case t == 2 && k == "move":
		m = x.logs[1].frozenNotice("host.move", modelHost["N"], x.sbKeys["N"], 2, x.sbs["N"])
	case t == 2 && k == "exit":
		m = x.logs[1].frozenNotice("host.failure", a, x.w.keys[a], 2, x.sbs[s.s("h")])
	default:
		x.fail("no message for notice %s", key)
	}
	x.msgs[key] = m
	id, _, _ := proto.ID(m)
	x.keys[key] = id
	return m
}

// proof is a member's proof of the log of tenure j the swarm took, against a new tick, carrying the certificate of the
// exit that took it, with its base note; for a notice, with the leaves of the state at its base.
func (x *backupReplay) proof(j int, author string, n tlaRec) *Proof {
	x.round++
	l := x.logs[j]
	p := l.fork().tick(x.round, author)
	if x.certs[j] != nil {
		p.Exit, p.BaseNote = x.certs[j], x.notes[j]
	}
	if n != nil {
		at := x.w
		switch b := n.r("s").s("b"); b {
		case "E1":
			at = x.early
		case "F2In", "F2C":
			at = x.logs[1]
		}
		p = at.withLeaves(p)
	}
	return p
}

// send posts as the model's Send: it must be checked and then wait in its drand read.
func (x *backupReplay) send(st tlaRec) {
	x.t.Helper()
	j := st.n("j")
	var m proto.Message
	key, author := "", "alice"
	if n := st.r("n"); noticeKey(n) != "-" {
		m, key = x.notice(n), noticeKey(n)
		if a := n.s("a"); a == "alice" || a == "bob" {
			author = a
		}
	} else {
		x.said++
		m = x.w.msg("alice", x.w.keys["alice"], fmt.Sprintf("replay message %d", x.said))
	}
	var nr tlaRec
	if key != "" {
		nr = st.r("n")
	}
	sub := Submission{Message: m, Genesis: &x.w.genesis, Proof: x.proof(j, author, nr)}
	if st.b("boot") {
		sub.Bootstrap = x.bootstrap()
	}
	x.submit(sub, key, fmt.Sprintf("%s, a proof of tenure %d's log", key, j))
}

// submit starts a post, which must be checked and then wait in its drand read, as the model's Send.
func (x *backupReplay) submit(sub Submission, key, what string) {
	x.t.Helper()
	h := &heldDrand{at: make(chan struct{}), release: make(chan bool, 1)}
	c := drand.New("http://drand.invalid")
	c.HTTP = &http.Client{Transport: h}
	x.backup.drand = c
	f := &flight{key: key, held: h, done: make(chan error, 1)}
	r := x.backup
	go func() {
		_, err := r.Submit(x.ctx, x.w.swarm, sub)
		f.done <- err
	}()
	select {
	case <-h.at:
	case err := <-f.done:
		x.fail("the relay refused a post the model takes (%s): %v", what, err)
	case <-time.After(30 * time.Second):
		x.fail("a post never reached the relay's drand read")
	}
	x.fly = append(x.fly, f)
}

// lie posts as the model's PostLie: the lost relay, faulty, takes the backup up from a note it made up at tenure 3 of
// a log its own key hosts, which names the backup, with a member's post on that log; it must be checked and then wait
// in its drand read.
func (x *backupReplay) lie() {
	x.t.Helper()
	boot, p := lyingNote(x.t, x.lost, x.w, lieTenure, map[string]any{"relay": x.w.policy["relay"],
		"backup_relay": relayEntry(x.backup)})
	x.said++
	sub := Submission{Message: x.w.msg("bob", x.w.keys["bob"], fmt.Sprintf("lie %d", x.said)), Genesis: &x.w.genesis,
		Proof: p, Bootstrap: boot}
	x.submit(sub, "", "the lost relay's made-up note")
}

// apply lets the i-th post in flight answer its drand read. The model keeps it, or, under step 1, refuses a notice that
// decides no tenure the backup holds no decision of: the mailbox doesn't grow though the notice wasn't in it.
func (x *backupReplay) apply(i int, before, after tlaState) {
	x.t.Helper()
	f := x.fly[i-1]
	x.fly = append(x.fly[:i-1], x.fly[i:]...)
	f.held.release <- true
	err := <-f.done
	held := false
	for _, n := range before["mbox"].([]any) {
		held = held || noticeKey(rec(n)) == f.key
	}
	refused := f.key != "" && !held && len(after["mbox"].([]any)) == len(before["mbox"].([]any))
	switch {
	case refused && !errors.Is(err, ErrForbidden):
		x.fail("the relay didn't refuse a notice the model refuses (%s): %v", f.key, err)
	case !refused && err != nil:
		x.fail("the relay refused a post at keeping it (%s): %v", f.key, err)
	}
}

func (x *backupReplay) restart() {
	x.t.Helper()
	for _, f := range x.fly {
		f.held.release <- false
		if err := <-f.done; err == nil {
			x.fail("a post in flight was kept across the relay's restart")
		}
	}
	x.fly = nil
	x.backup = x.rig.open()
}

// take is a takeover: the target's log from the statement's base, by its certificate where it has one.
func (x *backupReplay) take(s tlaRec) {
	x.t.Helper()
	t, k, h, b := s.n("t"), s.s("k"), s.s("h"), s.s("b")
	from := x.w
	switch b {
	case "E1":
		from = x.early
	case "F2In", "F2C":
		from = x.logs[1]
	}
	var cert *exitcert.Certificate
	relay, policy := "", map[string]any(nil)
	switch k {
	case "repl":
		signers := []string{"founder", "alice"}
		if t == 1 {
			signers = nil
			sgn := traceStrings(x.init["sgn"])
			for _, v := range []string{"founder", "alice", "bob"} {
				if !slices.Contains(sgn, v) {
					signers = append(signers, v)
				}
			}
		}
		cert = from.certify(x.sbs[h], signers, nil)
		cert.Statement.Relay = x.backup.VKey()
		resign(x.t, from, cert, signers)
		relay, policy = x.backup.VKey(), map[string]any{"relay": relayEntry(x.backup), "backup_relay": nil}
	case "exit":
		signers := []string{"founder", "alice"}
		if t == 1 {
			signers = traceStrings(x.init["sgn"])
		}
		cert = from.certify(x.sbs[h], signers, nil)
	}
	c := from.takeOver(x.sbs[h], x.sbKeys[h], relay, policy)
	x.logs[t], x.certs[t] = c, cert
	if cert != nil {
		x.notes[t] = from.checkpoint()
	}
	if t == 1 {
		c.tick(1010, "alice")
		c.moving, c.handoff = ptr(x.sbs["N"]), map[string]any{"round": 1020, "from": c.hostKey()}
		c.tick(1020, "alice")
		x.sizes["F2"] = c.tree.Size()
	}
}

// traceStrings is a TLA+ set of strings, sorted.
func traceStrings(v any) []string {
	var out []string
	for _, e := range v.([]any) {
		out = append(out, e.(string))
	}
	sort.Strings(out)
	return out
}

// accepts says whether the relay would take a post with proof p, as Submit checks it before its drand read: against
// what it holds, and with the lost relay's note when it answers that it needs one.
func (x *backupReplay) accepts(p *Proof) bool {
	x.said++
	m := x.w.msg("alice", x.w.keys["alice"], fmt.Sprintf("probe %d", x.said))
	meta, err := proto.Verify(m)
	if err != nil {
		x.fail("%v", err)
	}
	view, cached, booted, err := x.backup.trustView(x.w.swarm, &x.w.genesis, nil, meta.Key, p)
	if err == nil {
		_, err = x.backup.check(view, cached, x.w.swarm, meta, "msg.post", p)
	}
	if err != nil && !booted && needsBootstrap(&view, x.w.swarm, err, x.backup.VKey(), p) {
		view, cached, _, err = x.backup.trustView(x.w.swarm, &x.w.genesis, x.bootstrap(), meta.Key, p)
		if err == nil {
			_, err = x.backup.check(view, cached, x.w.swarm, meta, "msg.post", p)
		}
	}
	return err == nil
}

// bootstrap is what a bridge sends a relay that answers that it needs one: the lost relay's note, and its own evidence
// of the first notice of tenure 1 there.
func (x *backupReplay) bootstrap() *Bootstrap {
	b := x.note.Bootstrap()
	if x.evidence != nil {
		b.Evidence = x.evidence
	}
	return b
}

// decided names a decision as the model does: its statement's tenure, target and base, and its notice.
func (x *backupReplay) decided(d *decision) string {
	if d == nil {
		return "-"
	}
	note := "?" + d.Notice
	for k, id := range x.keys {
		if id == d.Notice {
			note = k[strings.LastIndex(k, "/")+1:]
		}
	}
	return fmt.Sprintf("%d,%s,%d by %s", d.Tenure, d.Target.Name, d.Base.Size, note)
}

func (x *backupReplay) modelDecided(d tlaRec) string {
	s := d.r("s")
	if stmtKey(s) == "-" {
		return "-"
	}
	return fmt.Sprintf("%d,%s,%d by %s", s.n("t"), modelHost[s.s("h")], x.base(s.s("b")), d.r("n").s("a"))
}

// compare checks the relay against the model's state.
func (x *backupReplay) compare(st tlaState) string {
	x.t.Helper()
	m := rec(st["rp"])
	x.backup.mu.Lock()
	held, err := x.backup.trustLocked(x.w.swarm)
	var h trust
	if held != nil {
		h = *held
	}
	x.backup.mu.Unlock()
	if err != nil {
		return err.Error()
	}
	var diffs []string
	if (held != nil) != m.b("on") {
		return fmt.Sprintf("the relay holds the swarm: %v, the model: %v", held != nil, m.b("on"))
	}
	if held != nil {
		host, base := "A", int64(0)
		if h.Host != nil {
			host = h.Host.Name
		}
		if h.Base != nil {
			base = h.Base.Size
		}
		want, wantBase := "A", int64(0)
		if m.n("t") > 0 {
			want, wantBase = modelHost[m.r("s").s("h")], x.base(m.r("s").s("b"))
		}
		if h.Tenure != m.n("t") || host != want || base != wantBase {
			diffs = append(diffs, fmt.Sprintf("follows tenure %d of %s from %d, the model tenure %d of %s from %d",
				h.Tenure, host, base, m.n("t"), want, wantBase))
		}
		if got, want := x.decided(h.Decided), x.modelDecided(m.r("dec")); got != want {
			diffs = append(diffs, fmt.Sprintf("decided %s, the model %s", got, want))
		}
		if got, want := x.decided(h.Then), x.modelDecided(m.r("then")); got != want {
			diffs = append(diffs, fmt.Sprintf("then %s, the model %s", got, want))
		}
		served, want := "", ""
		if h.Decided != nil && h.Decided.Served != "" {
			served = h.Decided.Served
		}
		if sv := m.r("dec").r("sv"); noticeKey(sv) != "-" {
			want = x.keys[noticeKey(sv)]
		}
		if served != want {
			diffs = append(diffs, fmt.Sprintf("the winner served by %q, the model %q", served, want))
		}
		if h.Replacing != m.b("repl") {
			diffs = append(diffs, fmt.Sprintf("replacing %v, the model %v", h.Replacing, m.b("repl")))
		}
	}
	var box []string
	entries, err := x.backup.Entries(x.w.swarm, 0, 1<<10)
	if err != nil {
		return err.Error()
	}
	for _, e := range entries {
		var msg proto.Message
		if json.Unmarshal(e.Message, &msg) != nil {
			continue
		}
		if a, ok := msg.Action(); ok && (a.Kind == "host.failure" || a.Kind == "host.move") {
			id, _, _ := proto.ID(msg)
			name := "?" + id
			for k, v := range x.keys {
				if v == id {
					name = k
				}
			}
			box = append(box, name)
		}
	}
	var want []string
	for _, n := range st["mbox"].([]any) {
		want = append(want, noticeKey(rec(n)))
	}
	if strings.Join(box, " ") != strings.Join(want, " ") {
		diffs = append(diffs, fmt.Sprintf("mailbox %v, the model %v", box, want))
	}
	acc := st["acc"].([]any)
	for j := 0; j < 3 && j < len(acc); j++ {
		if x.logs[j] == nil {
			continue
		}
		if got := x.accepts(x.proof(j, "alice", nil)); got != acc[j].(bool) {
			diffs = append(diffs, fmt.Sprintf("takes a proof of tenure %d's log: %v, the model %v", j, got, acc[j]))
		}
	}
	return strings.Join(diffs, "; ")
}

// replayBackup drives the relay through a behavior, comparing it with the model after every step.
func replayBackup(t *testing.T, tr tlaTrace) {
	init := tr.states[0]
	if b := init["build"].(string); b != "back" {
		t.Logf("%s: a behavior of the model's %q build", tr.name, b)
	}
	x := newBackupReplay(t, init)
	if why := x.compare(init); why != "" {
		t.Fatalf("%s, state 1: %s", tr.name, why)
	}
	for i, st := range tr.states[1:] {
		step := rec(st["step"])
		switch step.s("a") {
		case "Send":
			x.send(step)
		case "Lie":
			x.lie()
		case "Apply":
			x.apply(step.n("i"), tr.states[i], st)
		case "Restart":
			x.restart()
		case "Take":
			x.take(step.r("s"))
		default:
			t.Fatalf("%s: unknown step %v", tr.name, step)
		}
		if why := x.compare(st); why != "" {
			t.Fatalf("%s, state %d (%s): %s", tr.name, i+2, describeStep(step), why)
		}
	}
	for _, f := range x.fly {
		f.held.release <- false
		<-f.done
	}
}

func describeStep(s tlaRec) string {
	switch s.s("a") {
	case "Send":
		return fmt.Sprintf("Send %s with a proof of tenure %d's log, bootstrap %v", noticeKey(s.r("n")), s.n("j"),
			s.b("boot"))
	case "Take":
		return "Take " + stmtKey(s.r("s"))
	case "Lie":
		return "Lie: the lost relay's made-up note"
	case "Apply":
		return fmt.Sprintf("Apply %d", s.n("i"))
	}
	return s.s("a")
}

// TestBackupTraces replays the behaviors kept in testdata/traces/backup: a sample of what TestBackupTracesTLC draws.
func TestBackupTraces(t *testing.T) {
	traces, err := readTLATraces(filepath.Join("testdata", "traces", "backup"))
	if err != nil {
		t.Fatal(err)
	}
	if len(traces) == 0 {
		t.Fatal("no traces kept")
	}
	for _, tr := range traces {
		tr := tr
		t.Run(tr.name, func(t *testing.T) { replayBackup(t, tr) })
	}
}

// TestBackupTracesTLC draws OAS_TRACES behaviors from formal/relay's trace config with TLC, seeded by OAS_TRACE_SEED
// (default 1), and replays them; OAS_TRACE_CONFIG names another config in formal/relay/trace, OAS_TRACE_KEEP a folder
// each behavior that diverged is written to and OAS_TRACE_SAVE one every behavior is, and OAS_TRACE_FILE names a
// behavior (a trace module, or a counterexample TLC printed) to replay alone.
func TestBackupTracesTLC(t *testing.T) {
	if f := os.Getenv("OAS_TRACE_FILE"); f != "" {
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		states, err := parseTLATrace(string(raw))
		if err != nil {
			t.Fatal(err)
		}
		replayBackup(t, tlaTrace{name: filepath.Base(f), states: states, raw: string(raw)})
		return
	}
	num, _ := strconv.Atoi(os.Getenv("OAS_TRACES"))
	if num <= 0 {
		t.Skip("set OAS_TRACES to the number of behaviors to draw, or OAS_TRACE_FILE to one to replay")
	}
	seed, _ := strconv.ParseInt(os.Getenv("OAS_TRACE_SEED"), 10, 64)
	if seed == 0 {
		seed = 1
	}
	cfg := os.Getenv("OAS_TRACE_CONFIG")
	if cfg == "" {
		cfg = "backup"
	}
	traces := tlcSimulate(t, filepath.Join("..", "..", "formal", "relay"), "BackupTrace.tla",
		filepath.Join("trace", cfg+".cfg"), num, 30, seed)
	t.Logf("%d behaviors; %s", len(traces), backupCoverage(traces))
	keep, save := os.Getenv("OAS_TRACE_KEEP"), os.Getenv("OAS_TRACE_SAVE")
	if save != "" {
		os.MkdirAll(save, 0o755)
		for _, tr := range traces {
			os.WriteFile(filepath.Join(save, cfg+"-"+tr.name+".trace"), []byte(tr.raw), 0o644)
			os.WriteFile(filepath.Join(save, cfg+"-"+tr.name+".features"),
				[]byte(strings.Join(backupFeatures(tr), "\n")+"\n"), 0o644)
		}
	}
	for _, tr := range traces {
		tr := tr
		t.Run(tr.name, func(t *testing.T) {
			defer func() {
				if t.Failed() && keep != "" {
					os.MkdirAll(keep, 0o755)
					os.WriteFile(filepath.Join(keep, cfg+"-"+tr.name+".trace"), []byte(tr.raw), 0o644)
				}
			}()
			replayBackup(t, tr)
		})
	}
}

// backupCoverage counts the behaviors that reach what the replays are for: two posts in flight, the later kept first,
// a restart, each kind of takeover, an inherited decision replaced, a Then, the backup following tenure 2, and the lost
// relay's far note taking the backup up and the members taking it back, with its own decisions or to an earlier tenure.
func backupCoverage(traces []tlaTrace) string {
	counts := map[string]int{}
	for _, tr := range traces {
		for _, k := range backupFeatures(tr) {
			counts[k]++
		}
	}
	var keys []string
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []string
	for _, k := range keys {
		out = append(out, fmt.Sprintf("%s %d", k, counts[k]))
	}
	return strings.Join(out, ", ")
}

// backupFeatures is what backupCoverage counts that one behavior reaches, sorted.
func backupFeatures(tr tlaTrace) []string {
	seen := map[string]bool{}
	for i, st := range tr.states {
		step := rec(st["step"])
		switch step.s("a") {
		case "Apply":
			if step.n("i") > 1 {
				seen["kept out of order"] = true
			}
		case "Restart":
			seen["restart"] = true
		case "Take":
			seen["tenure "+fmt.Sprint(step.r("s").n("t"))+" by "+step.r("s").s("k")] = true
		case "Lie":
			seen["a lie sent"] = true
		}
		if len(st["fly"].([]any)) > 1 {
			seen["two in flight"] = true
		}
		m := rec(st["rp"])
		if m.n("t") == 2 {
			seen["follows tenure 2"] = true
		}
		if stmtKey(m.r("then").r("s")) != "-" {
			seen["a Then"] = true
		}
		if i > 0 {
			before := rec(tr.states[i-1]["rp"])
			was := before.r("dec")
			if was.s("src") == "note" && m.r("dec").s("src") == "rp" && m.n("t") == 0 {
				seen["inherited decision replaced"] = true
			}
			switch {
			case m.n("t") == lieTenure && before.n("t") != lieTenure:
				seen["taken up by the lie"] = true
			case before.n("t") == lieTenure && m.n("t") != lieTenure:
				seen["back from the lie"] = true
				if m.r("dec").s("src") == "rp" || m.r("then").s("src") == "rp" {
					seen["back from the lie holding its own decision"] = true
				}
			case before.b("on") && m.n("t") < before.n("t"):
				seen["taken back to an earlier tenure"] = true
			}
		}
	}
	var out []string
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
