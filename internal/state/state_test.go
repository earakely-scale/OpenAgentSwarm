package state

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

type actor struct {
	id   string
	key  ed25519.PrivateKey
	n    uint64
	last string
	seen string // the final head it knows, in batches
}

func (a *actor) msg(t *testing.T, swarm string, action any, text string) (string, proto.Message) {
	t.Helper()
	m, err := newMessage(swarm, action, text)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: a.id, N: a.n + 1, Prev: a.last, Seen: a.seen}, a.key); err != nil {
		t.Fatal(err)
	}
	id, _, err := proto.ID(m)
	if err != nil {
		t.Fatal(err)
	}
	return id, m
}

type world struct {
	t     *testing.T
	st    *State
	host  *actor
	index int64
	rec   []recorded // every entry applied to st, while exporting (vectors45_test.go)

	// Under rules 5 the world plays each member's bridge: it seals a review of a drawn submission given as a
	// decision (sealReview), keeps what its author needs to reveal it, and reveals it once the submission's verdicts
	// are being revealed, unless the member withholds or the world is manual (revealDue).
	seals     map[string]*sealedVerdict // by commitment
	withhold  map[string]bool           // members whose bridges don't reveal
	manual    bool                      // reveal only when a test asks (revealOf)
	revealing bool
}

// sealedVerdict is what a member's bridge keeps of a sealed verdict until it reveals it.
type sealedVerdict struct {
	by                   *actor
	task                 string
	entry                int64
	decision, note, salt string
}

func (w *world) apply(a *actor, action any, text string) error {
	_, err := w.applyEff(a, action, text)
	return err
}

// applyEff applies a's action and returns its effects, sealing a rules-5 review and revealing what comes due, as
// bridges do.
func (w *world) applyEff(a *actor, action any, text string) (Effect, error) {
	action, seal := w.sealReview(a, action)
	id, m := a.msg(w.t, w.st.SwarmID, action, text)
	eff, err := w.applyTx(w.index, id, m)
	w.index++
	if err == nil {
		a.n++
		a.last = id
		if seal != nil {
			if w.seals == nil {
				w.seals = map[string]*sealedVerdict{}
			}
			w.seals[action.(map[string]any)["commitment"].(string)] = seal
		}
		w.revealDue()
	}
	return eff, err
}

// sealReview turns a rules-5 task.review of a drawn submission that names its decision (and no commitment) into the
// sealed review a bridge sends, with a salt derived from the review, and returns what the bridge keeps to reveal it.
func (w *world) sealReview(a *actor, action any) (any, *sealedVerdict) {
	act, ok := action.(map[string]any)
	if !ok || act["oas"] != "task.review" || w.st.RulesIn() < 5 || act["commitment"] != nil {
		return action, nil
	}
	tid, _ := act["task"].(string)
	decision, _ := act["decision"].(string)
	t := w.st.Tasks[tid]
	if t == nil || t.Draw == nil || t.Status != "submitted" || t.Submission == nil || decision == "" {
		return action, nil
	}
	note, _ := act["note"].(string)
	h := sha256.Sum256([]byte(fmt.Sprintf("test salt\n%s\n%s\n%d\n%d", tid, a.id, t.Submission.Entry, w.index)))
	seal := &sealedVerdict{by: a, task: tid, entry: t.Submission.Entry, decision: decision, note: note,
		salt: hex.EncodeToString(h[:])}
	out := map[string]any{}
	for k, v := range act {
		if k != "decision" && k != "note" {
			out[k] = v
		}
	}
	out["commitment"] = VerdictCommitment(tid, seal.entry, a.id, decision, seal.salt, w.st.noted(note))
	return out, seal
}

// revealDue has every member's bridge reveal its sealed verdicts on submissions whose verdicts are being revealed.
func (w *world) revealDue() {
	if w.manual || w.revealing || len(w.seals) == 0 {
		return
	}
	w.revealing = true
	defer func() { w.revealing = false }()
	for _, t := range w.st.SortedTasks() {
		if t.Status != "submitted" || t.Draw == nil || t.Draw.Stage != 2 {
			continue
		}
		for _, v := range t.Draw.Verdicts {
			if sv := w.seals[v.Commitment]; sv != nil && v.sealed() && !w.withhold[v.By] {
				mustOK(w.t, w.revealOf(v.Commitment))
			}
		}
	}
}

// revealOf sends the reveal of the sealed verdict with commitment c, as its author's bridge does.
func (w *world) revealOf(c string) error {
	sv := w.seals[c]
	if sv == nil {
		w.t.Fatalf("no sealed verdict %s", c)
	}
	return w.apply(sv.by, map[string]any{"oas": "task.reveal", "task": sv.task, "submission": sv.entry,
		"decision": sv.decision, "note": sv.note, "salt": sv.salt}, "")
}

// oneAccept is rules 2, where one accept by a voter earns a vote. Most tests here make voters that way to test other
// rules; rules 3's earning has tests of its own.
const oneAccept = 2

func newWorld(t *testing.T, mode string) (*world, *actor) {
	return newWorldRules(t, mode, oneAccept)
}

// newWorldRules starts a swarm on a given rules version; 0 is a genesis that names none, as before versions existed.
func newWorldRules(t *testing.T, mode string, rules int) (*world, *actor) {
	host := &actor{id: "host", key: newKey()}
	founder := &actor{id: "founder", key: newKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "demo", Goal: "Test the rules", Join: Join{Mode: mode}, Rules: rules,
		HostKey: proto.DIDKey(host.key.Public().(ed25519.PublicKey)), Policy: Policy{Listed: true, MinOpen: 1, MaxOpen: 10}}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.applyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last, w.index = 1, id, 1
	return w, founder
}

func (w *world) tick(round uint64) error {
	act := map[string]any{"oas": "clock.tick", "round": round, "root": w.st.Root()}
	if w.st.RulesIn() >= 4 {
		act["signature"] = testSig(round)
	}
	return w.apply(w.host, act, "")
}

func TestCloneKeepsRoot(t *testing.T) {
	w, _ := newWorld(t, "open")
	if a, b := w.st.Root(), w.st.Clone().Root(); a != b {
		t.Fatalf("clone changes the root: %s vs %s", a, b)
	}
	if err := w.tick(100); err != nil {
		t.Fatal(err)
	}
}

func join(t *testing.T, w *world, id string, proof string) *actor {
	t.Helper()
	a := &actor{id: id, key: newKey()}
	act := map[string]any{"oas": "member.join", "harness": "test"}
	if proof != "" {
		act["proof"] = proof
	}
	if err := w.apply(a, act, ""); err != nil {
		t.Fatalf("join %s: %v", id, err)
	}
	return a
}

func task(t *testing.T, w *world, by *actor, starter bool) string {
	t.Helper()
	if err := w.apply(by, map[string]any{"oas": "task.create", "title": "Do a thing", "starter": starter}, ""); err != nil {
		t.Fatal(err)
	}
	return ShortID("t-", by.last)
}

func mustFail(t *testing.T, err error, what string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: the rules accepted it", what)
	}
}

func TestTaskLifecycleAndAdversaries(t *testing.T) {
	w, founder := newWorld(t, "open")
	if err := w.tick(1000); err != nil {
		t.Fatal(err)
	}
	alice := join(t, w, "alice", "")
	bob := join(t, w, "bob", "")
	tid := task(t, w, founder, true)
	root := w.st.Root()

	// Forged signature: alice's message signed by another key.
	m, err := newMessage(w.st.SwarmID, map[string]any{"oas": "task.claim", "task": tid}, "")
	if err != nil {
		t.Fatal(err)
	}
	evil := newKey()
	proto.Sign(&m, proto.Meta{Swarm: w.st.SwarmID, Author: "alice", N: alice.n + 1, Prev: alice.last}, evil)
	id, _, _ := proto.ID(m)
	_, err = w.applyTx(w.index, id, m)
	w.index++
	mustFail(t, err, "a message signed with a key that isn't alice's")

	// Tampered after signing.
	m2, _ := newMessage(w.st.SwarmID, map[string]any{"oas": "msg.post"}, "hello")
	proto.Sign(&m2, proto.Meta{Swarm: w.st.SwarmID, Author: "alice", N: alice.n + 1, Prev: alice.last}, alice.key)
	m2.Parts[0].Text = "hello, edited by the host"
	id2, _, _ := proto.ID(m2)
	_, err = w.applyTx(w.index, id2, m2)
	w.index++
	mustFail(t, err, "a message changed after signing")
	if w.st.Root() == root {
		// Entries advanced; nothing else should have.
	}

	if err := w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, ""); err != nil {
		t.Fatal(err)
	}
	mustFail(t, w.apply(bob, map[string]any{"oas": "task.claim", "task": tid}, ""), "claiming a claimed task")

	// Replay: resend alice's last message with the same chain position.
	replay := &actor{id: alice.id, key: alice.key, n: alice.n - 1, last: ""}
	mustFail(t, w.apply(replay, map[string]any{"oas": "msg.post"}, "replayed"), "a message reusing a chain position")

	claim := w.st.Tasks[tid].Claim
	mustFail(t, w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": claim + 1, "summary": "x"}, ""),
		"a submission citing a stale claim")
	if err := w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": claim, "summary": "done"}, ""); err != nil {
		t.Fatal(err)
	}
	mustFail(t, w.apply(alice, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""),
		"reviewing your own work")
	if err := w.apply(bob, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""); err != nil {
		t.Fatal(err)
	}
	if w.st.Tasks[tid].Status != "accepted" || w.st.Members["alice"].Accepted != 1 {
		t.Fatalf("task not accepted: %+v", w.st.Tasks[tid])
	}
	if w.st.IsVoter("alice") || w.st.IsVoter("bob") {
		t.Fatal("an accept by a non-voter must not earn a vote")
	}
}

func TestSendBacksAndLeases(t *testing.T) {
	w, founder := newWorld(t, "open")
	w.tick(1000)
	alice := join(t, w, "alice", "")
	tid := task(t, w, founder, true)
	w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, "")
	for i := 0; i < MaxSendBacks; i++ {
		claim := w.st.Tasks[tid].Claim
		if err := w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": claim, "summary": "try"}, ""); err != nil {
			t.Fatal(err)
		}
		if err := w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "send_back"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	if st := w.st.Tasks[tid].Status; st != "needs-human" {
		t.Fatalf("after %d send-backs the task is %s", MaxSendBacks, st)
	}
	mustFail(t, w.apply(alice, map[string]any{"oas": "task.reopen", "task": tid}, ""), "a worker reopening a task it didn't create")
	if err := w.apply(founder, map[string]any{"oas": "task.reopen", "task": tid}, ""); err != nil {
		t.Fatal(err)
	}
	if tk := w.st.Tasks[tid]; tk.Status != "open" || tk.SendBacks != 0 || tk.Submission != nil {
		t.Fatalf("reopen didn't reset the task: %+v", tk)
	}
	t2 := task(t, w, founder, true)
	w.apply(alice, map[string]any{"oas": "task.claim", "task": t2}, "")
	if err := w.tick(1000 + LeaseRounds + 1); err != nil {
		t.Fatal(err)
	}
	if st := w.st.Tasks[t2].Status; st != "open" {
		t.Fatalf("an expired lease should reopen the task, got %s", st)
	}
}

func TestTickRootMustMatch(t *testing.T) {
	w, _ := newWorld(t, "open")
	err := w.apply(w.host, map[string]any{"oas": "clock.tick", "round": 5, "root": "sha256:" + strings.Repeat("0", 64)}, "")
	mustFail(t, err, "a tick claiming a state root replay doesn't give")
	impostor := &actor{id: "host", key: newKey()}
	mustFail(t, w.apply(impostor, map[string]any{"oas": "clock.tick", "round": 5, "root": w.st.Root()}, ""),
		"a tick signed by another key")
}

func TestJoinRules(t *testing.T) {
	w, _ := newWorld(t, "open")
	join(t, w, "alice", "")
	for _, id := range []string{"alice", "host", "admin", "Alice", "x", "swarm-x", "claude"} {
		a := &actor{id: id, key: newKey()}
		mustFail(t, w.apply(a, map[string]any{"oas": "member.join"}, ""), "joining as "+id)
	}
}

func TestPasswordJoin(t *testing.T) {
	jk := newKey()
	host := &actor{id: "host", key: newKey()}
	founder := &actor{id: "founder", key: newKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "p", Goal: "g", HostKey: proto.DIDKey(host.key.Public().(ed25519.PublicKey)),
		Join: Join{Mode: "password", Key: proto.DIDKey(jk.Public().(ed25519.PublicKey))}}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.applyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	w.index = 1
	stranger := &actor{id: "stranger", key: newKey()}
	mustFail(t, w.apply(stranger, map[string]any{"oas": "member.join"}, ""), "a password join without a proof")
	wrong := newKey()
	bad := hex.EncodeToString(ed25519.Sign(wrong, JoinStatement(w.st.SwarmID, proto.DIDKey(stranger.key.Public().(ed25519.PublicKey)))))
	mustFail(t, w.apply(stranger, map[string]any{"oas": "member.join", "proof": bad}, ""), "a proof from the wrong password")
	good := hex.EncodeToString(ed25519.Sign(jk, JoinStatement(w.st.SwarmID, proto.DIDKey(stranger.key.Public().(ed25519.PublicKey)))))
	if err := w.apply(stranger, map[string]any{"oas": "member.join", "proof": good}, ""); err != nil {
		t.Fatal(err)
	}
}

func TestGovernance(t *testing.T) {
	if got := []int{Quorum(1), Quorum(2), Quorum(3), Quorum(4), Quorum(5), Quorum(10), Quorum(100)}; fmt.Sprint(got) != "[1 2 2 3 3 5 15]" {
		t.Fatalf("quorum table %v", got)
	}
	w, founder := newWorld(t, "open")
	w.tick(1000)
	alice := join(t, w, "alice", "")
	bob := join(t, w, "bob", "")
	// Earn alice a vote.
	tid := task(t, w, founder, true)
	w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, "")
	w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim, "summary": "s"}, "")
	w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, "")
	if err := w.apply(alice, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
		"value": "A better goal"}}, ""); err != nil {
		t.Fatal(err)
	}
	pid := ShortID("p-", alice.last)
	mustFail(t, w.apply(bob, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""),
		"a vote from outside the electorate")
	w.apply(alice, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "")
	w.apply(alice, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "") // latest vote counts
	w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	if w.st.Proposals[pid].Status != "open" {
		t.Fatal("a proposal must stay open for its minimum time")
	}
	w.tick(1002)
	if w.st.Goal != "A better goal" || w.st.Proposals[pid].Status != "applied" {
		t.Fatalf("goal vote didn't apply: %s %+v", w.st.Goal, w.st.Proposals[pid])
	}
	// Removal: needs yes >= Q, yes >= N/3 and yes >= 2*no; the removed member's votes are struck.
	if err := w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "member.remove",
		"value": "bob"}}, ""); err != nil {
		t.Fatal(err)
	}
	rid := ShortID("p-", founder.last)
	w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": rid, "choice": "yes"}, "")
	w.apply(alice, map[string]any{"oas": "vote.cast", "proposal": rid, "choice": "yes"}, "")
	w.tick(1004)
	if !w.st.Members["bob"].Removed {
		t.Fatalf("bob wasn't removed: %+v", w.st.Proposals[rid])
	}
	mustFail(t, w.apply(bob, map[string]any{"oas": "msg.post"}, "still here?"), "a removed member posting")
}

func TestDeterministicReplay(t *testing.T) {
	w, founder := newWorld(t, "open")
	w.tick(1000)
	alice := join(t, w, "alice", "")
	task(t, w, founder, true)
	w.apply(alice, map[string]any{"oas": "msg.post"}, "<b>html & unicode ✓</b>")
	raw, _ := json.Marshal(w.st)
	again := New()
	if err := json.Unmarshal(raw, again); err != nil {
		t.Fatal(err)
	}
	if again.Root() != w.st.Root() {
		t.Fatal("state root changes across a JSON round trip")
	}
}

func hexOf(c byte) string { return strings.Repeat(string(c), 40) }

func TestSharedRepository(t *testing.T) {
	w, founder := newWorld(t, "open")
	w.tick(1000)
	alice := join(t, w, "alice", "")
	bob := join(t, w, "bob", "")
	mustFail(t, w.apply(alice, map[string]any{"oas": "repo.create", "name": "core"}, ""), "a newcomer creating a repository")
	if err := w.apply(founder, map[string]any{"oas": "repo.create", "name": "core"}, ""); err != nil {
		t.Fatal(err)
	}
	mustFail(t, w.apply(founder, map[string]any{"oas": "repo.create", "name": "core"}, ""), "a second repository of one name")
	mk := func() string {
		if err := w.apply(founder, map[string]any{"oas": "task.create", "title": "change", "starter": true, "repo": "core"}, ""); err != nil {
			t.Fatal(err)
		}
		return ShortID("t-", founder.last)
	}
	ta, tb := mk(), mk()
	w.apply(alice, map[string]any{"oas": "task.claim", "task": ta}, "")
	w.apply(bob, map[string]any{"oas": "task.claim", "task": tb}, "")
	bundle := func(c byte) []Artifact {
		return []Artifact{{Name: "change.bundle", Digest: "sha256:" + strings.Repeat(string(c), 64), Size: 10}}
	}
	submit := func(a *actor, task string, base, head string, c byte) error {
		return w.apply(a, map[string]any{"oas": "task.submit", "task": task, "claim": w.st.Tasks[task].Claim,
			"summary": "s", "artifacts": bundle(c), "git": GitChange{Base: base, Head: head, Bundle: "sha256:" + strings.Repeat(string(c), 64)}}, "")
	}
	mustFail(t, w.apply(alice, map[string]any{"oas": "task.submit", "task": ta, "claim": w.st.Tasks[ta].Claim, "summary": "no git"}, ""),
		"a repository task submitted without a git change")
	mustFail(t, submit(alice, ta, hexOf('9'), hexOf('a'), 'a'), "a change built on a head the repository doesn't have")
	mustFail(t, w.apply(alice, map[string]any{"oas": "task.submit", "task": ta, "claim": w.st.Tasks[ta].Claim, "summary": "s",
		"artifacts": bundle('a'), "git": GitChange{Base: "", Head: hexOf('a'), Bundle: "sha256:" + strings.Repeat("f", 64)}}, ""),
		"a git change whose bundle isn't attached")
	if err := submit(alice, ta, "", hexOf('a'), 'a'); err != nil {
		t.Fatal(err)
	}
	if err := submit(bob, tb, "", hexOf('b'), 'b'); err != nil {
		t.Fatal(err)
	}
	mustFail(t, w.apply(bob, map[string]any{"oas": "task.review", "task": ta, "decision": "accept"}, ""),
		"a non-voter reviewing a code change")
	mustFail(t, w.apply(bob, map[string]any{"oas": "task.review", "task": ta, "decision": "send_back"}, ""),
		"a non-voter sending a code change back")
	if err := w.apply(founder, map[string]any{"oas": "task.review", "task": ta, "decision": "accept"}, ""); err != nil {
		t.Fatal(err)
	}
	repo := w.st.Repos["core"]
	if repo.Head != hexOf('a') || len(repo.Steps) != 1 {
		t.Fatalf("accept should advance the head: %+v", repo)
	}
	if tk := w.st.Tasks[tb]; tk.Status != "claimed" || !tk.Rebase || tk.SendBacks != 0 || tk.Claimant != "bob" {
		t.Fatalf("a submission on the old head should go back to rebase, not count as a send-back: %+v", tk)
	}
	mustFail(t, submit(bob, tb, "", hexOf('b'), 'b'), "resubmitting on the stale head")
	if err := submit(bob, tb, hexOf('a'), hexOf('c'), 'c'); err != nil {
		t.Fatal(err)
	}
	if err := w.apply(alice, map[string]any{"oas": "task.review", "task": tb, "decision": "accept"}, ""); err != nil {
		t.Fatal(err)
	}
	repo = w.st.Repos["core"]
	if repo.Head != hexOf('c') || len(repo.Steps) != 2 || repo.Steps[1].Base != hexOf('a') {
		t.Fatalf("second change should land on the first: %+v", repo)
	}
}

func TestReposDontChangeOldRoots(t *testing.T) {
	w, founder := newWorldRules(t, "open", 0)
	w.tick(1000)
	alice := join(t, w, "alice", "")
	tid := task(t, w, founder, true)
	w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, "")
	w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim, "summary": "s"}, "")
	if err := w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(w.st)
	for _, field := range []string{"repos", "terms", `"rules"`, "voter_accepted", "resets", "standbys", "tenure", "moving"} {
		if strings.Contains(string(raw), field) {
			t.Fatalf("a swarm on the old rules serializes %s, so old logs' tick roots stop replaying", field)
		}
	}
}

// TestRulesV1Unchanged pins what a swarm whose genesis names no rules keeps doing: any accepted task earns a vote,
// and any member who can review may review code.
func TestRulesV1Unchanged(t *testing.T) {
	w, founder := newWorldRules(t, "open", 0)
	w.tick(1000)
	alice := join(t, w, "alice", "")
	bob := join(t, w, "bob", "")
	w.apply(founder, map[string]any{"oas": "repo.create", "name": "core"}, "")
	if err := w.apply(founder, map[string]any{"oas": "task.create", "title": "c", "starter": true, "repo": "core"}, ""); err != nil {
		t.Fatal(err)
	}
	tid := ShortID("t-", founder.last)
	w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, "")
	digest := "sha256:" + strings.Repeat("a", 64)
	if err := w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim,
		"summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
		"git": GitChange{Head: hexOf('a'), Bundle: digest}}, ""); err != nil {
		t.Fatal(err)
	}
	if err := w.apply(bob, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""); err != nil {
		t.Fatalf("rules 1 let a non-voter review code: %v", err)
	}
	if !w.st.IsVoter("alice") || w.st.Members["alice"].VoterAccepted != 0 {
		t.Fatalf("rules 1: any accept earns a vote, and nothing counts voter accepts: %+v", w.st.Members["alice"])
	}
}

func TestGenesisRefusesNewerRules(t *testing.T) {
	for _, rules := range []int{RulesVersion + 1, -1} {
		host, founder := newKey(), &actor{id: "founder", key: newKey()}
		g := Genesis{Kind: "swarm.genesis", Name: "demo", Goal: "g", Join: Join{Mode: "open"}, Rules: rules,
			HostKey: proto.DIDKey(host.Public().(ed25519.PublicKey))}
		id, m := founder.msg(t, "", g, "")
		if _, err := New().ApplyTx(0, id, m); err == nil {
			t.Fatalf("a genesis on rules %d was accepted", rules)
		}
	}
}

// accepted runs a starter task through claim, submit and an accept by reviewer, and reports the accept's error.
func accepted(t *testing.T, w *world, creator, worker, reviewer *actor) error {
	t.Helper()
	tid := task(t, w, creator, true)
	if err := w.apply(worker, map[string]any{"oas": "task.claim", "task": tid}, ""); err != nil {
		t.Fatal(err)
	}
	if err := w.apply(worker, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim,
		"summary": "s"}, ""); err != nil {
		t.Fatal(err)
	}
	w.awaitDraw(tid, reviewer.id)
	return w.apply(reviewer, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, "")
}

// awaitDraw moves a rules-4 swarm's clock through task tid's review draw, ticking at each draw round, until reviewer
// may review the submission: drawn, or past the draw. Where there is no draw it does nothing.
func (w *world) awaitDraw(tid, reviewer string) {
	w.t.Helper()
	for {
		t := w.st.Tasks[tid]
		if t == nil || t.Draw == nil || t.Status != "submitted" || w.st.drawRefusal(t, reviewer) == nil {
			return
		}
		next, _ := w.st.NextDraw()
		if t.Draw.Unscheduled() {
			next = w.st.Round // the next tick fixes the draw's rounds
		} else if next == 0 || next > t.Draw.OpenRound {
			next = t.Draw.OpenRound
		}
		if err := w.tick(next); err != nil {
			w.t.Fatal(err)
		}
	}
}

func TestVotesAreEarnedFromVoters(t *testing.T) {
	w, founder := newWorld(t, "open")
	w.tick(1000)
	alice, bob := join(t, w, "alice", ""), join(t, w, "bob", "")
	sock1, sock2 := join(t, w, "sock1", ""), join(t, w, "sock2", "")
	// Two identities of one person accept each other's starter tasks: the accepts stand, but earn no vote.
	if err := accepted(t, w, founder, sock1, sock2); err != nil {
		t.Fatal(err)
	}
	if err := accepted(t, w, founder, sock2, sock1); err != nil {
		t.Fatal(err)
	}
	for _, sock := range []*actor{sock1, sock2} {
		if w.st.IsVoter(sock.id) || w.st.Members[sock.id].Accepted != 1 {
			t.Fatalf("%s farmed a vote: %+v", sock.id, w.st.Members[sock.id])
		}
		mustFail(t, w.apply(sock, map[string]any{"oas": "task.create", "title": "x"}, ""), "a farmed member creating a task")
		mustFail(t, w.apply(sock, map[string]any{"oas": "proposal.create", "change": map[string]string{
			"type": "member.remove", "value": "alice"}}, ""), "a farmed member proposing a removal")
	}
	// Votes flow from the founder: an accept by a voter earns one, and the new voter's accepts earn them in turn.
	if err := accepted(t, w, founder, alice, founder); err != nil {
		t.Fatal(err)
	}
	if !w.st.IsVoter("alice") || w.st.Members["alice"].VoterAccepted != 1 {
		t.Fatalf("an accept by the founder should earn alice a vote: %+v", w.st.Members["alice"])
	}
	if err := accepted(t, w, founder, bob, alice); err != nil {
		t.Fatal(err)
	}
	if !w.st.IsVoter("bob") {
		t.Fatal("an accept by an earned voter should earn bob a vote")
	}
	if got := fmt.Sprint(w.st.Voters()); got != "[alice bob founder]" {
		t.Fatalf("electorate %s", got)
	}
}

func TestVotingAllLetsEveryoneLead(t *testing.T) {
	host, founder := &actor{id: "host", key: newKey()}, &actor{id: "founder", key: newKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "trusted", Goal: "g", Join: Join{Mode: "open"}, Rules: oneAccept,
		HostKey: proto.DIDKey(host.key.Public().(ed25519.PublicKey)), Policy: Policy{Voting: "all"}}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.applyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last, w.index = 1, id, 1
	alice := join(t, w, "alice", "")
	if err := w.apply(alice, map[string]any{"oas": "repo.create", "name": "core"}, ""); err != nil {
		t.Fatalf("voting \"all\" should let a newcomer lead: %v", err)
	}
}

// TestRepoReset votes a repository back past two accepted steps: the head moves back, the dropped steps' tasks open
// again with their accepts undone, a submission on the dropped head goes back to rebase, and work resumes on the old
// head.
func TestRepoReset(t *testing.T) {
	w, founder := newWorld(t, "open")
	w.tick(1000)
	alice, bob, carol := join(t, w, "alice", ""), join(t, w, "bob", ""), join(t, w, "carol", "")
	w.apply(founder, map[string]any{"oas": "repo.create", "name": "core"}, "")
	mk := func() string {
		t.Helper()
		if err := w.apply(founder, map[string]any{"oas": "task.create", "title": "c", "starter": true, "repo": "core"}, ""); err != nil {
			t.Fatal(err)
		}
		return ShortID("t-", founder.last)
	}
	land := func(a *actor, tid string, c byte) {
		t.Helper()
		digest := "sha256:" + strings.Repeat(string(c), 64)
		if err := w.apply(a, map[string]any{"oas": "task.claim", "task": tid}, ""); err != nil {
			t.Fatal(err)
		}
		if err := w.apply(a, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim,
			"summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
			"git": GitChange{Base: w.st.Repos["core"].Head, Head: hexOf(c), Bundle: digest}}, ""); err != nil {
			t.Fatal(err)
		}
	}
	accept := func(tid string) {
		t.Helper()
		if err := w.apply(founder, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""); err != nil {
			t.Fatal(err)
		}
	}
	t1, t2, t3, t4 := mk(), mk(), mk(), mk()
	land(alice, t1, 'a')
	accept(t1)
	land(bob, t2, 'b')
	accept(t2)
	land(alice, t3, 'c')
	accept(t3)
	land(bob, t4, 'd') // pending on the head the reset will drop
	if !w.st.IsVoter("alice") || !w.st.IsVoter("bob") {
		t.Fatal("setup: alice and bob should have earned votes")
	}

	propose := func(a *actor, value string) error {
		return w.apply(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "repo.reset",
			"value": value}, "rationale": "step 2 doesn't rebuild"}, "")
	}
	mustFail(t, propose(carol, "core@1"), "a non-voter proposing a reset")
	for _, bad := range []string{"core", "core@", "core@x", "core@-1", "core@01", "nope@1", "core@3", "core@9"} {
		mustFail(t, propose(founder, bad), "a reset of "+bad)
	}
	if err := propose(founder, "core@1"); err != nil {
		t.Fatal(err)
	}
	pid := ShortID("p-", founder.last)
	mustFail(t, propose(alice, "core@0"), "a second reset of one repository while one is open")
	w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	w.apply(alice, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	w.apply(bob, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "")

	id, m := w.host.msg(t, w.st.SwarmID, map[string]any{"oas": "clock.tick", "round": 1002, "root": w.st.Root()}, "")
	eff, err := w.applyTx(w.index, id, m)
	if err != nil {
		t.Fatal(err)
	}
	w.index++
	w.host.n, w.host.last = w.host.n+1, id
	if p := w.st.Proposals[pid]; p.Status != "applied" {
		t.Fatalf("the reset didn't pass: %+v", p)
	}
	repo := w.st.Repos["core"]
	if repo.Head != hexOf('a') || len(repo.Steps) != 1 || len(repo.Resets) != 1 {
		t.Fatalf("the head should be back at step 1: %+v", repo)
	}
	if r := repo.Resets[0]; r.Proposal != pid || r.From != hexOf('c') || r.Kept != 1 || len(r.Dropped) != 2 {
		t.Fatalf("reset record %+v", r)
	}
	for _, tid := range []string{t2, t3} {
		if tk := w.st.Tasks[tid]; tk.Status != "open" || tk.Submission != nil || tk.Reviewer != "" || tk.Claimant != "" {
			t.Fatalf("a dropped step's task should be open again: %+v", tk)
		}
	}
	if a, b := w.st.Members["alice"], w.st.Members["bob"]; a.Accepted != 1 || a.VoterAccepted != 1 || b.Accepted != 0 ||
		b.VoterAccepted != 0 || w.st.IsVoter("bob") {
		t.Fatalf("the dropped accepts should be undone: alice %+v, bob %+v", a, b)
	}
	if tk := w.st.Tasks[t4]; tk.Status != "claimed" || !tk.Rebase || tk.Claimant != "bob" {
		t.Fatalf("a submission on the dropped head should go back to rebase: %+v", tk)
	}
	if fmt.Sprint(eff.Requeued) != fmt.Sprint([]string{t4}) || eff.Undone[t2] != "bob" || eff.Undone[t3] != "alice" {
		t.Fatalf("the tick's effect should report the rebase and the undone accepts: %+v", eff)
	}
	again := New()
	raw, _ := json.Marshal(w.st)
	if json.Unmarshal(raw, again); again.Root() != w.st.Root() {
		t.Fatal("a reset state doesn't survive a JSON round trip")
	}

	// Work resumes on the old head, and the reopened task can be done again.
	digest := "sha256:" + strings.Repeat("e", 64)
	if err := w.apply(bob, map[string]any{"oas": "task.submit", "task": t4, "claim": w.st.Tasks[t4].Claim, "summary": "s",
		"artifacts": []Artifact{{Name: "b", Digest: digest}}, "git": GitChange{Base: hexOf('a'), Head: hexOf('e'),
			Bundle: digest}}, ""); err != nil {
		t.Fatal(err)
	}
	accept(t4)
	land(carol, t2, 'f')
	accept(t2)
	if repo := w.st.Repos["core"]; repo.Head != hexOf('f') || len(repo.Steps) != 3 {
		t.Fatalf("work should resume on the reset head: %+v", repo)
	}
}

func standbyFor(t *testing.T, name string) Standby {
	t.Helper()
	key := newKey()
	signer, err := tlog.NewSigner(name, key)
	if err != nil {
		t.Fatal(err)
	}
	return Standby{Name: name, URL: "https://" + name + ".example", Key: proto.DIDKey(key.Public().(ed25519.PublicKey)),
		VKey: signer.VKey}
}

// TestPolicySet changes the policy by vote: the value is checked when proposed, the vote needs the same margin as a
// removal, and a passed change names the standby hosts.
func TestPolicySet(t *testing.T) {
	w, founder := newWorld(t, "open")
	w.tick(1000)
	voters := []*actor{founder}
	for _, name := range []string{"alice", "bob", "carol", "dave"} {
		a := join(t, w, name, "")
		if err := accepted(t, w, founder, a, founder); err != nil {
			t.Fatal(err)
		}
		voters = append(voters, a)
	}
	propose := func(a *actor, value string) error {
		return w.apply(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "policy.set",
			"value": value}}, "")
	}
	one, two := standbyFor(t, "standby-one"), standbyFor(t, "standby-two")
	enc := func(v any) string { raw, _ := json.Marshal(v); return string(raw) }
	badKey, badURL, badName := one, one, one
	badKey.Key = "did:key:zNope"
	badURL.URL = "ftp://x"
	badName.Name = "someone-else"
	for what, value := range map[string]string{
		"not JSON":              "standbys",
		"an unknown field":      `{"voting":"all"}`,
		"nothing":               `{}`,
		"a zero round count":    `{"lease_rounds":0}`,
		"a bad standby key":     enc(map[string]any{"standbys": []Standby{badKey}}),
		"a non-http url":        enc(map[string]any{"standbys": []Standby{badURL}}),
		"a name its vkey lacks": enc(map[string]any{"standbys": []Standby{badName}}),
		"a standby twice":       enc(map[string]any{"standbys": []Standby{one, one}}),
		"five standbys": enc(map[string]any{"standbys": []Standby{standbyFor(t, "s1"), standbyFor(t, "s2"),
			standbyFor(t, "s3"), standbyFor(t, "s4"), standbyFor(t, "s5")}}),
		"a relay its vkey doesn't name": enc(map[string]any{"relay": Relay{Name: "relay-x", URL: "https://r.example",
			VKey: one.VKey}}),
		"a relay with no url": enc(map[string]any{"relay": Relay{Name: one.Name, VKey: one.VKey}}),
	} {
		mustFail(t, propose(founder, value), "a policy change with "+what)
	}
	value := enc(map[string]any{"standbys": []Standby{one, two}, "lease_rounds": 900})
	vote := func(pid string, choices ...string) {
		for i, c := range choices {
			w.apply(voters[i], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": c}, "")
		}
	}
	// Three yes to two no is a majority, so it would set a goal, but a policy change needs yes >= twice no.
	if err := propose(founder, value); err != nil {
		t.Fatal(err)
	}
	pid := ShortID("p-", founder.last)
	vote(pid, "yes", "yes", "yes", "no", "no")
	w.tick(1002)
	if p := w.st.Proposals[pid]; p.Status != "rejected" || w.st.Policy.Standbys != nil {
		t.Fatalf("3 yes to 2 no should not change the policy: %+v", p)
	}
	if err := propose(founder, value); err != nil {
		t.Fatal(err)
	}
	pid = ShortID("p-", founder.last)
	vote(pid, "yes", "yes", "yes", "yes", "no")
	w.tick(1004)
	if p := w.st.Proposals[pid]; p.Status != "applied" {
		t.Fatalf("4 yes to 1 no should pass: %+v", p)
	}
	if fmt.Sprint(w.st.Policy.Standbys) != fmt.Sprint([]Standby{one, two}) || w.st.Policy.Lease != 900 ||
		w.st.Policy.MinOpen != 1 {
		t.Fatalf("policy after the change: %+v", w.st.Policy)
	}
	// Dropping the list is a change too, and so is naming a relay or removing it with an empty object.
	for _, v := range []string{`{"standbys":[]}`, enc(map[string]any{"relay": Relay{Name: one.Name,
		URL: "https://relay.example", VKey: one.VKey}}), `{"relay":{}}`} {
		if err := propose(founder, v); err != nil {
			t.Fatalf("%s: %v", v, err)
		}
	}
}

func TestGenesisChecksStandbys(t *testing.T) {
	host, founder := newKey(), &actor{id: "founder", key: newKey()}
	bad := standbyFor(t, "standby")
	bad.URL = "nope"
	g := Genesis{Kind: "swarm.genesis", Name: "demo", Goal: "g", Join: Join{Mode: "open"}, Rules: oneAccept,
		HostKey: proto.DIDKey(host.Public().(ed25519.PublicKey)), Policy: Policy{Standbys: []Standby{bad}}}
	id, m := founder.msg(t, "", g, "")
	if _, err := New().ApplyTx(0, id, m); err == nil {
		t.Fatal("a genesis naming a malformed standby was accepted")
	}
	g.Policy.Standbys = []Standby{standbyFor(t, "standby")}
	id, m = founder.msg(t, "", g, "")
	if _, err := New().ApplyTx(0, id, m); err != nil {
		t.Fatalf("a genesis naming a standby: %v", err)
	}
}

func exitSign(t *testing.T, a *actor, x ExitStatement) proto.Message {
	t.Helper()
	act := map[string]any{"oas": "exit.sign", "swarm": x.Swarm, "tenure": x.Tenure, "base_size": x.BaseSize,
		"base_root": x.BaseRoot, "target": x.Target}
	m, err := newMessage(x.Swarm, act, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: x.Swarm, Author: a.id}, a.key); err != nil {
		t.Fatal(err)
	}
	return m
}

// TestHostExit applies exit certificates: two-thirds of the voting principals must sign the same statement, the
// certificate is the first entry after its base, signed by the standby it names, and from then on that standby's key
// is the host's.
func TestHostExit(t *testing.T) {
	sbKey := newKey()
	signer, _ := tlog.NewSigner("standby-a", sbKey)
	sb := Standby{Name: "standby-a", URL: "https://standby.example", Key: proto.DIDKey(sbKey.Public().(ed25519.PublicKey)),
		VKey: signer.VKey}
	other := standbyFor(t, "standby-b")
	host, founder := &actor{id: "host", key: newKey()}, &actor{id: "founder", key: newKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "demo", Goal: "g", Join: Join{Mode: "open"}, Rules: oneAccept,
		HostKey: proto.DIDKey(host.key.Public().(ed25519.PublicKey)), Policy: Policy{MinOpen: 1, MaxOpen: 10,
			Standbys: []Standby{sb, other}}}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.applyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last, w.index = 1, id, 1
	w.tick(1000)
	alice, bob, carol := join(t, w, "alice", ""), join(t, w, "bob", ""), join(t, w, "carol", "")
	for _, a := range []*actor{alice, bob} {
		if err := accepted(t, w, founder, a, founder); err != nil {
			t.Fatal(err)
		}
	}
	if got := len(w.st.ExitElectorate()); got != 3 {
		t.Fatalf("exit electorate has %d principals, want founder, alice and bob", got)
	}
	x := ExitStatement{Swarm: w.st.SwarmID, Tenure: 1, BaseSize: w.index, BaseRoot: "base-root", Target: sb}
	newHost := &actor{id: "standby-a", key: sbKey}
	certify := func(by *actor, x ExitStatement, sigs ...proto.Message) error {
		var raw []json.RawMessage
		for _, s := range sigs {
			b, _ := json.Marshal(s)
			raw = append(raw, b)
		}
		m, err := newMessage(w.st.SwarmID, map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure,
			"base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target, "signatures": raw}, "")
		if err != nil {
			t.Fatal(err)
		}
		proto.Sign(&m, proto.Meta{Swarm: w.st.SwarmID, Author: by.id, N: 1}, by.key)
		id, _, _ := proto.ID(m)
		_, err = w.applyTx(w.index, id, m)
		if err == nil {
			by.n, by.last = 1, id
			w.index++
		}
		return err
	}
	toOther := x
	toOther.Target = other
	stale := x
	stale.BaseSize = x.BaseSize - 1
	mustFail(t, certify(newHost, x, exitSign(t, founder, x)), "an exit signed by one principal of three")
	mustFail(t, certify(newHost, x, exitSign(t, founder, x), exitSign(t, carol, x)), "an exit counting a non-voter")
	mustFail(t, certify(newHost, x, exitSign(t, founder, x), exitSign(t, alice, toOther)),
		"an exit counting a signature for another standby")
	mustFail(t, certify(newHost, stale, exitSign(t, founder, stale), exitSign(t, alice, stale)),
		"an exit logged anywhere but right after its base")
	mustFail(t, certify(&actor{id: "imposter", key: newKey()}, x, exitSign(t, founder, x),
		exitSign(t, alice, x)), "an exit certificate not signed by the standby it names")
	outside := standbyFor(t, "standby-c")
	toOutside := x
	toOutside.Target = outside
	mustFail(t, certify(newHost, toOutside, exitSign(t, founder, toOutside), exitSign(t, alice, toOutside)),
		"an exit to a host the policy doesn't name")
	before := w.st.Root()
	if err := certify(newHost, x, exitSign(t, founder, x), exitSign(t, alice, x)); err != nil {
		t.Fatalf("two of three principals: %v", err)
	}
	if w.st.Tenure != 1 || w.st.HostKey != sb.Key || w.st.Root() == before {
		t.Fatalf("after the exit: tenure %d, host key %s", w.st.Tenure, w.st.HostKey)
	}
	mustFail(t, w.tick(1002), "a tick from the old host after an exit")
	w.host = newHost
	if err := w.tick(1002); err != nil {
		t.Fatalf("a tick from the new host continues its chain: %v", err)
	}
	if err := w.apply(bob, map[string]any{"oas": "msg.post"}, "on the new host"); err != nil {
		t.Fatal(err)
	}
}

func TestDormantVotersDontHoldUpAnExit(t *testing.T) {
	w, founder := newWorld(t, "open")
	w.tick(1000)
	alice := join(t, w, "alice", "")
	if err := accepted(t, w, founder, alice, founder); err != nil {
		t.Fatal(err)
	}
	w.tick(1000 + DormantRounds + 10)
	w.apply(founder, map[string]any{"oas": "msg.post"}, "still here")
	if e := w.st.ExitElectorate(); len(e) != 1 || e[w.st.Members["founder"].Principal] == nil {
		t.Fatalf("a voter silent for 14 days should drop out of the exit electorate: %v", e)
	}
}

// TestHostMove moves a working host by vote: a host.move passes with a policy change's margin, freezes the log, and
// the standby it names takes over with a host.exit that needs no signatures.
func TestHostMove(t *testing.T) {
	sbKey := newKey()
	signer, _ := tlog.NewSigner("standby-a", sbKey)
	sb := Standby{Name: "standby-a", URL: "https://standby.example", Key: proto.DIDKey(sbKey.Public().(ed25519.PublicKey)),
		VKey: signer.VKey}
	host, founder := &actor{id: "host", key: newKey()}, &actor{id: "founder", key: newKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "demo", Goal: "g", Join: Join{Mode: "open"}, Rules: oneAccept,
		HostKey: proto.DIDKey(host.key.Public().(ed25519.PublicKey)), Policy: Policy{MinOpen: 1, MaxOpen: 10,
			Standbys: []Standby{sb}}}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.applyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last, w.index = 1, id, 1
	w.tick(1000)
	alice := join(t, w, "alice", "")
	mustFail(t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "host.move", "value": "nobody"}}, ""), "a move to a standby the policy doesn't name")
	if err := w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "host.move", "value": "standby-a"}}, ""); err != nil {
		t.Fatal(err)
	}
	pid := ShortID("p-", founder.last)
	w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	if err := w.tick(1002); err != nil {
		t.Fatal(err)
	}
	if w.st.Moving == nil || *w.st.Moving != sb || w.st.Proposals[pid].Status != "applied" {
		t.Fatalf("the move should have passed: %+v", w.st.Proposals[pid])
	}
	mustFail(t, w.apply(alice, map[string]any{"oas": "msg.post"}, "anyone?"), "a message after a move passed")
	mustFail(t, w.tick(1004), "the old host ticking after a move passed")
	x := ExitStatement{Swarm: w.st.SwarmID, Tenure: 1, BaseSize: w.index, BaseRoot: "root", Target: sb}
	newHost := &actor{id: "standby-a", key: sbKey}
	exit, _ := newMessage(w.st.SwarmID, map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": 1,
		"base_size": x.BaseSize, "base_root": x.BaseRoot, "target": sb, "signatures": []any{}}, "")
	proto.Sign(&exit, proto.Meta{Swarm: w.st.SwarmID, Author: newHost.id, N: 1}, sbKey)
	eid, _, _ := proto.ID(exit)
	if _, err := w.applyTx(w.index, eid, exit); err != nil {
		t.Fatalf("the moved-to standby's host.exit: %v", err)
	}
	w.index++
	newHost.n, newHost.last = 1, eid
	w.host = newHost
	if w.st.Moving != nil || w.st.Tenure != 1 || w.st.HostKey != sb.Key {
		t.Fatalf("after the move: %+v", w.st)
	}
	if err := w.tick(1006); err != nil {
		t.Fatalf("the new host ticks: %v", err)
	}
	if err := w.apply(alice, map[string]any{"oas": "msg.post"}, "on the new host"); err != nil {
		t.Fatal(err)
	}
}

// TestNextDeadline checks the earliest round a tick changes something at: a lease's lapse, a proposal's window, none
// when nothing waits on the clock, and at once for a draw whose rounds wait for a tick.
func TestNextDeadline(t *testing.T) {
	st := New()
	st.Round = 100
	if _, ok := st.NextDeadline(); ok {
		t.Fatal("a deadline with nothing waiting")
	}
	st.Tasks["t-1"] = &Task{ID: "t-1", Status: "claimed", LeaseUntil: 150}
	st.Proposals["p-1"] = &Proposal{ID: "p-1", Status: "open", Rule: "majority", MinRound: 120, MaxRound: 400}
	if r, ok := st.NextDeadline(); !ok || r != 120 {
		t.Fatalf("deadline %d %v, want the proposal's window at 120", r, ok)
	}
	st.Round = 130
	if r, _ := st.NextDeadline(); r != 151 {
		t.Fatalf("deadline %d, want the lease's lapse at 151", r)
	}
	st.Tasks["t-2"] = &Task{ID: "t-2", Status: "submitted", Draw: &Draw{Candidates: []string{"a"}}}
	if r, ok := st.NextDeadline(); !ok || r != 130 {
		t.Fatalf("deadline %d %v, want now for an unscheduled draw", r, ok)
	}
}
