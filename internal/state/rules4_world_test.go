package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The rules-4 vectors run under two profiles: the design's defaults, where an hour is 1200 rounds, and a test profile
// where every window and duration is 600 times shorter, so an hour is 2 rounds. A vector says every time in design
// rounds through vctx.r, so the same vector checks both.

type profile struct {
	name   string
	scale  uint64 // design rounds per profile round
	policy func() Policy
}

func profiles() []profile {
	return []profile{
		{name: "default", scale: 1, policy: func() Policy { return Policy{Listed: true} }},
		{name: "test", scale: 600, policy: func() Policy {
			ws := map[string]Window{}
			for k, w := range defaultWindows {
				ws[k] = Window{Min: w.Min / 600, Max: w.Max / 600}
			}
			return Policy{Listed: true, Windows: ws, Tenure: DefaultTenure / 600, Dormancy: DefaultDormancy / 600,
				SponsorEvery: DefaultSponsorEvery / 600, GoalCooldown: DefaultGoalCooldown / 600,
				Extension: DefaultExtension / 600, Reconfirm: DefaultReconfirm / 600,
				UpgradeLapse: DefaultUpgradeLapse / 600,
				Review:       &ReviewPolicy{Delay: 1, Window: DefaultReviewWindow / 600}} // a minute's delay is a round
		}},
	}
}

// vctx is one vector's run under one profile.
type vctx struct {
	t *testing.T
	p profile
}

// r turns design rounds into the profile's rounds.
func (c *vctx) r(d uint64) uint64 { return d / c.p.scale }

// vw is a rules-4 swarm a vector drives.
type vw struct {
	*world
	c       *vctx
	t       *testing.T
	founder *actor
	m       []*actor
	by      map[string]*actor
}

// world starts a rules-4 swarm at round 1000 with n members m00, m01, …; with voting "all" every member votes, and
// the clock moves on by the tenure so they count in electorates.
func (c *vctx) world(voting string, n int, mutate ...func(*Genesis)) *vw {
	t := c.t
	t.Helper()
	host := &actor{id: "host", key: newKey()}
	founder := &actor{id: "founder", key: newKey()}
	pol := c.p.policy()
	pol.Voting = voting
	g := Genesis{Kind: "swarm.genesis", Name: "v4", Goal: "Start", Join: Join{Mode: "open"}, Rules: 4,
		HostKey: did(host.key), Policy: pol}
	for _, f := range mutate {
		f(&g)
	}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.applyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last, w.index = 1, id, 1
	v := &vw{world: w, c: c, t: t, founder: founder, by: map[string]*actor{"founder": founder}}
	mustOK(t, w.tick(1000))
	for i := 0; i < n; i++ {
		v.join(fmt.Sprintf("m%02d", i))
	}
	if voting == "all" {
		v.tickBy(c.r(DefaultTenure))
	}
	return v
}

func (v *vw) join(id string, extra ...map[string]any) *actor {
	v.t.Helper()
	a := &actor{id: id, key: newKey()}
	act := map[string]any{"oas": "member.join", "harness": "test"}
	for _, e := range extra {
		for k, x := range e {
			act[k] = x
		}
	}
	mustOK(v.t, v.apply(a, act, ""))
	v.m = append(v.m, a)
	v.by[id] = a
	return a
}

// claim is the principal claim of's agent signs for a new key.
func (v *vw) claim(of *actor, key ed25519.PrivateKey) map[string]any {
	principal := v.st.Members[of.id].Principal
	sig := ed25519.Sign(of.key, PrincipalStatement(v.st.SwarmID, principal, did(key)))
	return map[string]any{"id": principal, "by": of.id, "sig": hex.EncodeToString(sig)}
}

// joinUnder joins a second agent under of's principal.
func (v *vw) joinUnder(id string, of *actor) *actor {
	v.t.Helper()
	a := &actor{id: id, key: newKey()}
	mustOK(v.t, v.apply(a, map[string]any{"oas": "member.join", "harness": "test", "principal": v.claim(of, a.key)}, ""))
	v.m = append(v.m, a)
	v.by[id] = a
	return a
}

func (v *vw) tickBy(d uint64) {
	v.t.Helper()
	v.tickTo(v.st.Round + d)
}

// tickTo moves the clock to round r, ticking on the way at each round a review is drawn at, under rules 5 a claim
// window closes or is drawn at, or under rules 7 a panel seat is drawn at, as the host does, and under rules 7 first
// at the next round when a case's panel waits for the tick that fixes its draw, which the host makes at once.
func (v *vw) tickTo(r uint64) {
	v.t.Helper()
	if r > v.st.Round+1 && (slices.ContainsFunc(slices.Collect(maps.Values(v.st.Proposals)), func(p *Proposal) bool {
		return p.Status == "open" && p.Panel != nil && p.Panel.Round == 0
	}) || slices.ContainsFunc(slices.Collect(maps.Values(v.st.Tasks)), func(t *Task) bool {
		return t.Audit.waits() && t.Audit.Round == 0
	})) {
		mustOK(v.t, v.tick(v.st.Round+1))
	}
	for round, what := v.st.NextForced(); what != "" && round < r; round, what = v.st.NextForced() {
		mustOK(v.t, v.tick(round))
	}
	mustOK(v.t, v.tick(max(r, v.st.Round)))
}

func (v *vw) post(as ...*actor) {
	v.t.Helper()
	for _, a := range as {
		mustOK(v.t, v.apply(a, map[string]any{"oas": "msg.post"}, "still here"))
	}
}

func (v *vw) propose(a *actor, typ, value string, extra ...map[string]any) (string, error) {
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"rationale": "because"}
	if typ == "member.remove" && v.st.RulesIn() >= 7 {
		act["evidence"] = []int64{0} // a removal under rules 7 is a case, which names its evidence
	}
	for _, e := range extra {
		for k, x := range e {
			act[k] = x
		}
	}
	if err := v.apply(a, act, ""); err != nil {
		return "", err
	}
	return ShortID("p-", a.last), nil
}

func (v *vw) open(a *actor, typ, value string, extra ...map[string]any) string {
	v.t.Helper()
	pid, err := v.propose(a, typ, value, extra...)
	mustOK(v.t, err)
	return pid
}

func (v *vw) vote(a *actor, pid, choice string) error {
	return v.apply(a, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": choice}, "")
}

// cast has each actor vote choice on pid.
func (v *vw) cast(pid, choice string, as ...*actor) {
	v.t.Helper()
	for _, a := range as {
		mustOK(v.t, v.vote(a, pid, choice))
	}
}

func (v *vw) contest(a *actor, pid string) error {
	return v.apply(a, map[string]any{"oas": "proposal.contest", "proposal": pid}, "I object")
}

func (v *vw) p(pid string) *Proposal {
	v.t.Helper()
	p := v.st.Proposals[pid]
	if p == nil {
		v.t.Fatalf("no proposal %s", pid)
	}
	return p
}

func (v *vw) want(pid, status string) {
	v.t.Helper()
	if p := v.p(pid); p.Status != status {
		v.t.Fatalf("%s %s: status %s, want %s (%s); round %d, window %d to %d", p.Type, pid, p.Status, status,
			p.Result, v.st.Round, p.MinRound, p.MaxRound)
	}
}

// voters returns the actors in a proposal's electorate.
func (v *vw) voters(pid string) []*actor {
	var out []*actor
	for _, e := range v.p(pid).Electorate {
		out = append(out, v.by[e])
	}
	return out
}

// allVote has the whole electorate vote choice.
func (v *vw) allVote(pid, choice string) {
	v.t.Helper()
	v.cast(pid, choice, v.voters(pid)...)
}

// pass opens a majority or two-thirds proposal, has every voter say yes and moves the clock to its window's start,
// where it applies.
func (v *vw) pass(by *actor, typ, value string) string {
	v.t.Helper()
	pid := v.open(by, typ, value)
	v.allVote(pid, "yes")
	v.tickTo(v.p(pid).MinRound)
	v.want(pid, "applied")
	return pid
}

func (v *vw) win(key string) Window { return v.st.window(key) }

func (v *vw) electorateIs(pid string, want ...string) {
	v.t.Helper()
	want = slices.Sorted(slices.Values(want))
	if got := v.p(pid).Electorate; !slices.Equal(got, want) {
		v.t.Fatalf("electorate of %s: %v, want %v", pid, got, want)
	}
}

func jsonOf(x any) string {
	raw, err := json.Marshal(x)
	if err != nil {
		panic(err)
	}
	return string(raw)
}

func mustFailWith(t *testing.T, err error, want string) {
	t.Helper()
	if err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("want an error with %q, got %v", want, err)
	}
}

// earned starts a rules-4 swarm where votes are earned: alice and bob earn theirs with the earned rule's accepts and a
// voter grant the founder says yes to, a day apart, carol has three accepts from three voters but no sponsor, and the
// clock moves on by the tenure.
func (c *vctx) earned() (v *vw, alice, bob, carol *actor) {
	t := c.t
	t.Helper()
	v = c.world("", 0)
	f := v.founder
	alice, bob, carol = v.join("alice"), v.join("bob"), v.join("carol")
	for i := 0; i < EarnAccepts; i++ {
		mustOK(t, accepted(t, v.world, f, alice, f))
	}
	v.grantVote(alice, f)
	mustOK(t, accepted(t, v.world, f, bob, alice))
	mustOK(t, accepted(t, v.world, alice, bob, f))
	mustOK(t, accepted(t, v.world, f, bob, alice))
	v.grantVote(bob, f)
	mustOK(t, accepted(t, v.world, f, carol, alice))
	mustOK(t, accepted(t, v.world, alice, carol, f))
	mustOK(t, accepted(t, v.world, f, carol, bob))
	if !v.st.IsVoter("alice") || !v.st.IsVoter("bob") || v.st.IsVoter("carol") {
		t.Fatalf("voters %v", v.st.Voters())
	}
	v.tickBy(c.r(DefaultTenure))
	return v, alice, bob, carol
}

// grantVote passes a voter grant for member: the founder opens it, each of yes says yes, and the clock moves to its
// max_round, where it applies.
func (v *vw) grantVote(member *actor, yes ...*actor) string {
	v.t.Helper()
	pid := v.open(v.founder, "role.grant", jsonOf(RoleGrant{Role: "voter", Member: member.id}))
	v.cast(pid, "yes", yes...)
	v.tickTo(v.p(pid).MaxRound)
	v.want(pid, "applied")
	return pid
}

// earnAccepts gives member the earned rule's accepts, from the founder, alice and bob.
func (v *vw) earnAccepts(member *actor) {
	v.t.Helper()
	f, alice, bob := v.founder, v.by["alice"], v.by["bob"]
	mustOK(v.t, accepted(v.t, v.world, f, member, alice))
	mustOK(v.t, accepted(v.t, v.world, alice, member, f))
	mustOK(v.t, accepted(v.t, v.world, f, member, bob))
}

// codeStep gives a repository one accepted step: the founder creates a code task, worker submits a change on the
// head, reviewer accepts it; a nil reviewer is the first the review draw picks.
func (v *vw) codeStep(repo string, worker, reviewer *actor, c byte) {
	v.t.Helper()
	mustOK(v.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "code", "repo": repo}, ""))
	tid := ShortID("t-", v.founder.last)
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.claim", "task": tid}, ""))
	digest := "sha256:" + strings.Repeat(string(c), 64)
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim,
		"summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
		"git": GitChange{Base: v.st.Repos[repo].Head, Head: hexOf(c), Bundle: digest}}, ""))
	if reviewer == nil {
		if v.drawOf(tid).Unscheduled() {
			v.tickTo(v.st.Round) // the next tick fixes the draw's rounds
		}
		r, _ := v.drawOf(tid).Pending()
		v.tickTo(r)
		reviewer = v.by[v.drawOf(tid).Drawn[0]]
	}
	v.awaitDraw(tid, reviewer.id)
	mustOK(v.t, v.apply(reviewer, map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""))
}

var testBeacon = Beacon{ChainHash: strings.Repeat("ab", 32), PublicKey: testSigner.PublicKeyHex(), Period: 3,
	Scheme: "bls-unchained-g1-rfc9380"}

// beaconSig is a voter's beacon.sign for a switch at round.
func (v *vw) beaconSig(a *actor, b Beacon, round uint64) proto.Message {
	v.t.Helper()
	m, err := newMessage(v.st.SwarmID, map[string]any{"oas": "beacon.sign", "swarm": v.st.SwarmID,
		"round": round, "beacon": b}, "")
	if err != nil {
		v.t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: v.st.SwarmID, Author: a.id}, a.key); err != nil {
		v.t.Fatal(err)
	}
	return m
}

func (v *vw) beaconSwitch(by *actor, b Beacon, round uint64, signers ...*actor) error {
	var sigs []proto.Message
	for _, s := range signers {
		sigs = append(sigs, v.beaconSig(s, b, round))
	}
	return v.apply(by, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID, "round": round, "beacon": b,
		"signatures": sigs}, "")
}

// rotation is by's member.key_rotate of member (by itself when empty) to key, with the proof the new key signs at by's
// next chain position.
func (w *world) rotation(by *actor, member string, key ed25519.PrivateKey) map[string]any {
	act := map[string]any{"oas": "member.key_rotate", "key": did(key)}
	target := by.id
	if member != "" {
		act["member"], target = member, member
	}
	act["proof"] = hex.EncodeToString(ed25519.Sign(key, KeyRotateStatement(w.st.SwarmID, by.id, by.n+1, target,
		did(key))))
	return act
}
