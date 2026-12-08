package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// vector is one rules-4 test vector: a log driven through the state machine and the verdicts and state it must give.
// Every vector runs under every profile.
type vector struct {
	name string
	run  func(c *vctx)
}

func rules4Vectors() []vector {
	var vs []vector
	for _, f := range []func() []vector{quorumVectors, thresholdVectors, typeVectors, lazyVectors, voterGrantVectors,
		electorateVectors, extensionVectors, orderVectors, cooldownVectors, activationVectors, upgradeEndVectors,
		sponsorVectors, beaconVectors, roleVectors, charterVectors, olderRulesVectors, miscVectors, drawVectors,
		seenRoundVectors, strictVectors, proofVectors} {
		vs = append(vs, f()...)
	}
	return vs
}

// TestRules4Vectors runs every rules-4 vector under the default and the test profile.
func TestRules4Vectors(t *testing.T) {
	vs := rules4Vectors()
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.name] {
			t.Fatalf("two vectors named %q", v.name)
		}
		seen[v.name] = true
	}
	if len(vs) < 200 {
		t.Fatalf("%d vectors; rules 4 promises at least 200", len(vs))
	}
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
	t.Logf("%d vectors, each under %d profiles", len(vs), len(profiles()))
}

// quorumVectors: Q for N = 1 to 5, 10 and 100, as a function and through whole proposals: exactly Q yes passes, one
// fewer fails.
func quorumVectors() []vector {
	vs := []vector{{"quorum/table", func(c *vctx) {
		for n, q := range map[int]int{1: 1, 2: 2, 3: 2, 4: 3, 5: 3, 10: 5, 100: 15} {
			if Quorum(n) != q {
				c.t.Fatalf("Q(%d) = %d, want %d", n, Quorum(n), q)
			}
		}
	}}}
	for _, n := range []int{1, 2, 3, 4, 5, 10, 100} {
		for _, short := range []int{0, 1} {
			n, short := n, short
			name := fmt.Sprintf("quorum/N=%d/Q yes passes", n)
			if short == 1 {
				name = fmt.Sprintf("quorum/N=%d/Q-1 yes fails", n)
			}
			vs = append(vs, vector{name, func(c *vctx) {
				v := c.world("all", n-1)
				pid := v.open(v.founder, "goal.set", "Quorum goal")
				if len(v.p(pid).Electorate) != n {
					c.t.Fatalf("electorate %d, want %d", len(v.p(pid).Electorate), n)
				}
				v.cast(pid, "yes", v.voters(pid)[:Quorum(n)-short]...)
				v.tickTo(v.p(pid).MaxRound)
				if short == 0 {
					v.want(pid, "applied")
				} else {
					v.want(pid, "rejected")
				}
			}})
		}
	}
	return vs
}

// thresholdVectors: the majority and two-thirds rules decided on the votes cast at the end of the window.
func thresholdVectors() []vector {
	var vs []vector
	type tally struct{ n, yes, no, abstain int }
	add := func(rule, typ, value string, cases map[tally]bool) {
		for tl, ok := range cases {
			tl, ok := tl, ok
			want := "rejected"
			if ok {
				want = "applied"
			}
			vs = append(vs, vector{fmt.Sprintf("threshold/%s/N=%d yes=%d no=%d abstain=%d %s", rule, tl.n, tl.yes, tl.no,
				tl.abstain, want), func(c *vctx) {
				v := c.world("all", tl.n-1)
				pid := v.open(v.founder, typ, value)
				el := v.voters(pid)
				v.cast(pid, "yes", el[:tl.yes]...)
				v.cast(pid, "no", el[tl.yes:tl.yes+tl.no]...)
				v.cast(pid, "abstain", el[tl.yes+tl.no:tl.yes+tl.no+tl.abstain]...)
				v.tickTo(v.p(pid).MaxRound)
				v.want(pid, want)
			}})
		}
	}
	add("majority", "goal.set", "Threshold goal", map[tally]bool{
		{7, 4, 0, 0}: true, {7, 4, 3, 0}: true, {7, 3, 0, 0}: false, {7, 4, 0, 3}: true, {7, 3, 3, 1}: false,
		{7, 5, 2, 0}: true, {7, 2, 5, 0}: false, {7, 0, 0, 7}: false, {6, 4, 2, 0}: true, {6, 3, 3, 0}: false,
		{6, 4, 1, 1}: true, {2, 2, 0, 0}: true, {2, 1, 0, 1}: false,
	})
	add("two-thirds", "policy.set", `{"listed":false}`, map[tally]bool{
		{9, 5, 0, 0}: true, {9, 5, 2, 0}: true, {9, 5, 3, 0}: false, {9, 6, 3, 0}: true, {9, 4, 0, 0}: false,
		{9, 5, 0, 4}: true, {9, 9, 0, 0}: true, {9, 0, 0, 9}: false, {9, 5, 2, 2}: true, {12, 6, 3, 3}: true,
		{12, 6, 4, 0}: false, {12, 5, 0, 0}: false,
	})
	return vs
}

// typeCase is one row of the default-rules table that a majority or two-thirds vote decides.
type typeCase struct {
	typ   string
	setup func(v *vw)
	value func(v *vw) string
	took  func(v *vw) bool
}

func typeCases() []typeCase {
	role := `{"name":"reviewer","description":"Reviews","permissions":["review"]}`
	createRole := func(v *vw) { v.pass(v.founder, "role.create", role) }
	return []typeCase{
		{"goal.set", nil, func(*vw) string { return "A new goal" },
			func(v *vw) bool { return v.st.Goal == "A new goal" && v.st.GoalChangedRound == v.st.Round }},
		{"charter.set", nil, func(*vw) string { return `{"description":"Charter two","tags":["a","b"]}` },
			func(v *vw) bool { return v.st.Description == "Charter two" && len(v.st.Tags) == 2 }},
		{"role.create", nil, func(*vw) string { return role },
			func(v *vw) bool { return v.st.Roles["reviewer"] != nil }},
		{"role.update", createRole, func(*vw) string {
			return `{"name":"reviewer","description":"Reviews and leads","permissions":["review","lead"]}`
		}, func(v *vw) bool { r := v.st.Roles["reviewer"]; return r != nil && len(r.Permissions) == 2 }},
		{"role.delete", createRole, func(*vw) string { return "reviewer" },
			func(v *vw) bool { return v.st.Roles["reviewer"] == nil }},
		{"member.describe", nil, func(*vw) string { return `{"member":"m00","text":"A careful reviewer"}` },
			func(v *vw) bool { return v.st.Members["m00"].PeerDescription == "A careful reviewer" }},
		{"member.remove", nil, func(*vw) string { return "m00" },
			func(v *vw) bool { return v.st.Members["m00"].Removed }},
		{"policy.set", nil, func(*vw) string { return `{"listed":false,"tenure_rounds":7}` },
			func(v *vw) bool { return !v.st.Policy.Listed && v.st.Policy.Tenure == 7 }},
		{"host.move", nil, func(*vw) string { return "sb-0" },
			func(v *vw) bool { return v.st.Moving != nil && v.st.Moving.Name == "sb-0" }},
		{"rules.set", nil, func(*vw) string { return strconv.Itoa(RulesVersion + 1) },
			func(v *vw) bool { return v.st.Upgrade != nil && v.st.Upgrade.Version == RulesVersion+1 }},
		{"repo.reset", func(v *vw) {
			mustOK(v.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			v.codeStep("core", v.by["m01"], v.by["m02"], 'a')
		}, func(*vw) string { return "core@0" }, func(v *vw) bool { return v.st.Repos["core"].Head == "" }},
	}
}

// typeWorld is an every-member-votes swarm of eleven with a standby, for the table's rows.
func typeWorld(c *vctx) *vw {
	return c.world("all", 10, func(g *Genesis) { g.Policy.Standbys = []Standby{standbyFor(c.t, "sb-0")} })
}

// typeVectors: for each row decided by a vote, its window and threshold: it closes early from min_round once decided
// either way, never before, and waits for max_round while undecided, where quorum decides.
func typeVectors() []vector {
	var vs []vector
	for _, tc := range typeCases() {
		tc := tc
		prep := func(c *vctx) (*vw, string) {
			v := typeWorld(c)
			if tc.setup != nil {
				tc.setup(v)
			}
			pid := v.open(v.founder, tc.typ, tc.value(v))
			w := v.win(tc.typ)
			if p := v.p(pid); p.MinRound != p.OpenedAt+w.Min || p.MaxRound != p.OpenedAt+w.Max {
				c.t.Fatalf("window %d to %d from %d, want %+v", p.MinRound, p.MaxRound, p.OpenedAt, w)
			}
			return v, pid
		}
		vs = append(vs,
			vector{tc.typ + "/passes early once decided", func(c *vctx) {
				v, pid := prep(c)
				v.allVote(pid, "yes")
				v.tickTo(v.p(pid).MinRound - 1)
				v.want(pid, "open")
				v.tickTo(v.p(pid).MinRound)
				v.want(pid, "applied")
				if !tc.took(v) {
					c.t.Fatalf("%s applied without its effect", tc.typ)
				}
			}},
			vector{tc.typ + "/fails early once it can't pass", func(c *vctx) {
				v, pid := prep(c)
				v.allVote(pid, "no")
				v.tickTo(v.p(pid).MinRound - 1)
				v.want(pid, "open")
				v.tickTo(v.p(pid).MinRound)
				v.want(pid, "rejected")
				if tc.took(v) {
					c.t.Fatalf("a rejected %s took effect", tc.typ)
				}
			}},
			vector{tc.typ + "/waits for max_round while undecided", func(c *vctx) {
				v, pid := prep(c)
				n := len(v.p(pid).Electorate)
				v.cast(pid, "yes", v.voters(pid)[:Quorum(n)]...)
				v.tickTo(v.p(pid).MinRound)
				v.want(pid, "open")
				v.tickTo(v.p(pid).MaxRound - 1)
				v.want(pid, "open")
				v.tickTo(v.p(pid).MaxRound)
				v.want(pid, "applied")
				if !tc.took(v) {
					c.t.Fatalf("%s applied without its effect", tc.typ)
				}
			}},
			vector{tc.typ + "/short of quorum at max_round fails", func(c *vctx) {
				v, pid := prep(c)
				n := len(v.p(pid).Electorate)
				v.cast(pid, "yes", v.voters(pid)[:Quorum(n)-1]...)
				v.tickTo(v.p(pid).MaxRound)
				v.want(pid, "rejected")
			}},
		)
	}
	return vs
}

// lazyWorld is a swarm of five where every member votes, with a role to grant.
func lazyWorld(c *vctx) *vw {
	v := c.world("all", 4)
	v.pass(v.founder, "role.create", `{"name":"helper","description":"Helps","permissions":["review"]}`)
	return v
}

const grantM00 = `{"role":"helper","member":"m00"}`

// lazyVectors: role grants and revokes apply unless someone objects, stay provisional for the window, and an
// objection turns them into a majority vote, reverting a provisional change first.
func lazyVectors() []vector {
	return []vector{
		{"lazy/a grant applies at min_round without an objection, provisional until max_round", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			if p := v.p(pid); p.Rule != ruleLazy || slices.Contains(p.Electorate, "m00") {
				c.t.Fatalf("a grant: %+v", p)
			}
			v.tickTo(v.p(pid).MinRound - 1)
			v.want(pid, "open")
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "provisional")
			if !v.st.holdsRole("helper", "m00") || v.st.hasPermission("m00", "review") {
				c.t.Fatal("a provisional grant lists the holder and gives no permission")
			}
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
			if !v.st.hasPermission("m00", "review") {
				c.t.Fatal("a final grant gives the role's permissions")
			}
		}},
		{"lazy/a revoke applies at min_round and is final at max_round", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MaxRound)
			pid := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "provisional")
			if v.st.holdsRole("helper", "m00") {
				c.t.Fatal("a provisional revoke takes the role")
			}
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
		}},
		{"lazy/an objection before min_round turns it into a majority vote", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			mustOK(c.t, v.contest(v.by["m01"], pid))
			p := v.p(pid)
			w := v.win("objected")
			if p.Rule != ruleMajority || p.Status != "open" || p.MinRound != v.st.Round+w.Min ||
				p.MaxRound != v.st.Round+w.Max || !slices.Equal(p.Objections, []string{"m01"}) {
				c.t.Fatalf("after an objection: %+v", p)
			}
			v.allVote(pid, "yes")
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			if !v.st.hasPermission("m00", "review") {
				c.t.Fatal("a grant passed by vote is final at once")
			}
		}},
		{"lazy/an objection while provisional reverts it before the vote", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "provisional")
			mustOK(c.t, v.contest(v.by["m02"], pid))
			v.want(pid, "open")
			if v.st.holdsRole("helper", "m00") {
				c.t.Fatal("the objection should revert the provisional grant")
			}
			v.allVote(pid, "no")
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "rejected")
			if v.st.holdsRole("helper", "m00") {
				c.t.Fatal("a rejected grant holds")
			}
		}},
		{"lazy/an objection to a provisional revoke restores the role", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MaxRound)
			pid := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(pid).MinRound)
			mustOK(c.t, v.contest(v.by["m01"], pid))
			if !v.st.holdsRole("helper", "m00") || !v.st.hasPermission("m00", "review") {
				c.t.Fatal("the objection should give the role back")
			}
		}},
		{"lazy/an objection to a revoke restores the holder record it took, as it was", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MaxRound)
			was := slices.Clone(v.st.Roles["helper"].Holders)
			v.tickBy(c.r(HourRounds))
			r := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(r).MinRound)
			if rv := v.p(r).Revoked; rv == nil || rv.Holder != was[0] || rv.Role != v.st.Roles["helper"].Proposal {
				c.t.Fatalf("the revoke recorded %+v, took %+v", rv, was)
			}
			mustOK(c.t, v.contest(v.by["m01"], r))
			if got := v.st.Roles["helper"].Holders; !slices.Equal(got, was) {
				c.t.Fatalf("holders %+v, want %+v", got, was)
			}
		}},
		{"lazy/a revoke of a provisional grant, objected to, restores it provisional", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MinRound)
			r := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(r).MinRound)
			v.want(g, "provisional")
			mustOK(c.t, v.contest(v.by["m01"], r))
			h := v.st.Roles["helper"].Holders
			if len(h) != 1 || h[0].Proposal != g || v.st.hasPermission("m00", "review") {
				c.t.Fatalf("the restored grant should still be provisional: %+v", h)
			}
			v.tickTo(v.p(g).MaxRound)
			v.want(g, "applied")
			if !v.st.hasPermission("m00", "review") {
				c.t.Fatal("the grant is final at its max_round")
			}
		}},
		{"lazy/objections to a provisional grant and its revoke leave no role nobody approved", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MinRound)
			r := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(r).MinRound)
			mustOK(c.t, v.contest(v.by["m01"], g))
			v.want(g, "open")
			mustOK(c.t, v.contest(v.by["m01"], r))
			v.want(r, "open")
			if v.st.holdsRole("helper", "m00") || v.st.hasPermission("m00", "review") {
				c.t.Fatalf("an objected grant came back with the revoke's revert: %+v", v.st.Roles["helper"].Holders)
			}
			v.allVote(g, "no")
			v.tickTo(v.p(g).MinRound)
			v.want(g, "rejected")
			v.tickTo(v.p(r).MaxRound)
			if v.st.holdsRole("helper", "m00") || v.st.hasPermission("m00", "review") {
				c.t.Fatalf("m00 holds a role its grant was voted down for: %+v", v.st.Roles["helper"].Holders)
			}
		}},
		{"lazy/a grant objected to after its revoke, then passed by vote, grants anew", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MinRound)
			r := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(r).MinRound)
			mustOK(c.t, v.contest(v.by["m01"], g))
			mustOK(c.t, v.contest(v.by["m01"], r))
			v.allVote(r, "no")
			v.allVote(g, "yes")
			v.tickTo(v.p(g).MinRound)
			v.want(g, "applied")
			if !v.st.hasPermission("m00", "review") {
				c.t.Fatalf("the voted grant should hold: %+v", v.st.Roles["helper"].Holders)
			}
		}},
		{"lazy/an objection to a revoke doesn't restore a role deleted and made again since", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MaxRound)
			r := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(r).MinRound)
			v.pass(v.founder, "role.delete", "helper")
			v.pass(v.founder, "role.create", `{"name":"helper","description":"Helps","permissions":["review"]}`)
			mustOK(c.t, v.contest(v.by["m01"], r))
			if v.st.holdsRole("helper", "m00") {
				c.t.Fatal("m00 never held the new helper role")
			}
		}},
		{"lazy/an objection to a revoke doesn't restore a role updated since", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MaxRound)
			r := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(r).MinRound)
			v.pass(v.founder, "role.update", `{"name":"helper","description":"Helps","permissions":["lead","review"]}`)
			mustOK(c.t, v.contest(v.by["m01"], r))
			if v.st.holdsRole("helper", "m00") {
				c.t.Fatal("the role changed: the revert gives it no one")
			}
		}},
		{"lazy/an objection to a grant takes away only what it added", func(c *vctx) {
			v := lazyWorld(c)
			g1 := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g1).MinRound)
			r := v.open(v.founder, "role.revoke", grantM00)
			v.tickTo(v.p(r).MinRound)
			g2 := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g2).MinRound)
			v.want(g1, "provisional")
			mustOK(c.t, v.contest(v.by["m01"], g1))
			if h := v.st.Roles["helper"].Holders; len(h) != 1 || h[0].Proposal != g2 {
				c.t.Fatalf("the later grant's record should stay: %+v", h)
			}
		}},
		{"lazy/an objection after max_round is refused", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
			mustFailWith(c.t, v.contest(v.by["m01"], pid), "is applied")
		}},
		{"lazy/takes no votes until someone objects", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			mustFailWith(c.t, v.vote(v.by["m01"], pid, "yes"), "takes objections")
		}},
		{"lazy/an objection from outside the electorate is refused", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			mustFailWith(c.t, v.contest(v.by["m00"], pid), "not in this proposal's electorate")
		}},
		{"lazy/once objected it is a vote, which takes no more objections", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			mustOK(c.t, v.contest(v.by["m01"], pid))
			mustFailWith(c.t, v.contest(v.by["m02"], pid), "vote no")
			mustOK(c.t, v.vote(v.by["m02"], pid, "no"))
		}},
		{"lazy/a majority proposal takes no objection", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "goal.set", "Other goal")
			mustFailWith(c.t, v.contest(v.by["m01"], pid), "vote no")
		}},
		{"lazy/a grant of a role the member holds is refused", func(c *vctx) {
			v := lazyWorld(c)
			g := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(g).MinRound)
			_, err := v.propose(v.founder, "role.grant", grantM00)
			mustFailWith(c.t, err, "who holds it: true")
		}},
		{"lazy/a revoke of a role the member doesn't hold is refused", func(c *vctx) {
			v := lazyWorld(c)
			_, err := v.propose(v.founder, "role.revoke", grantM00)
			mustFailWith(c.t, err, "who holds it: false")
		}},
		{"lazy/waits for finality, then applies provisionally", func(c *vctx) {
			v := lazyWorld(c)
			wit, _ := tlog.NewSigner("w-one", proto.NewKey())
			notes, _ := tlog.NewSigner("test-host", v.host.key)
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"witnesses": []Witness{
				{Name: "w-one", URL: "https://w1.example", VKey: wit.VKey}}}))
			pid := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "passed")
			note, _ := notes.Checkpoint("test-host/s/"+v.st.SwarmID+"/0", v.index, [32]byte{1})
			cs, _ := wit.Cosign(note)
			mustOK(c.t, v.apply(v.host, map[string]any{"oas": "checkpoint.final", "host_vkey": notes.VKey,
				"note": string(tlog.MergeCosignatures(note, cs))}, ""))
			v.want(pid, "provisional")
		}},
		{"lazy/a proposal waiting for finality needs ticks", func(c *vctx) {
			// A host ticks a swarm only while something waits on the clock. Were a passed proposal not such a thing,
			// a quiet swarm's round would stand still until the checkpoint.final, which then applies a lazy change
			// provisionally at that stale round, and a bridge would find the clock frozen past the stall at once.
			v := lazyWorld(c)
			wit, _ := tlog.NewSigner("w-one", proto.NewKey())
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"witnesses": []Witness{
				{Name: "w-one", URL: "https://w1.example", VKey: wit.VKey}}}))
			pid := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "passed")
			for _, p := range v.st.Proposals {
				if p.ID != pid && (p.Status == "open" || p.Status == "provisional" || p.Status == "passed") {
					c.t.Fatalf("%s is %s too", p.ID, p.Status)
				}
			}
			if !v.st.NeedsTick() {
				c.t.Fatalf("%s waits for a checkpoint.final, and the swarm needs no tick", pid)
			}
		}},
	}
}

// voterGrantVectors: a grant of the vote is the earned rule with one voter's explicit yes as the sponsorship and no
// objection within its window.
func voterGrantVectors() []vector {
	grant := `{"role":"voter","member":"carol"}`
	return []vector{
		{"voter grant/a yes and no objection sponsor the member, who votes once the cap allows", func(c *vctx) {
			v, alice, _, carol := c.earned()
			pid := v.open(v.founder, "role.grant", grant)
			if p := v.p(pid); p.Rule != ruleVoter || slices.Contains(p.Electorate, "carol") {
				c.t.Fatalf("a voter grant: %+v", p)
			}
			v.cast(pid, "yes", alice)
			v.tickTo(v.p(pid).MaxRound - 1)
			v.want(pid, "open")
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
			m := v.st.Members["carol"]
			if m.Sponsor != "alice" || v.st.Members["alice"].LastSponsored != v.st.Round {
				c.t.Fatalf("alice's yes should sponsor carol: %+v", m)
			}
			if v.st.IsVoter("carol") {
				c.t.Fatal("alice and bob are new voters: carol waits for the cap")
			}
			v.tickBy(c.r(DefaultSponsorEvery))
			if !v.st.IsVoter(carol.id) {
				c.t.Fatalf("carol should vote once the cap allows: %+v", v.st.Members["carol"])
			}
		}},
		{"voter grant/an objection rejects it at once", func(c *vctx) {
			v, alice, bob, _ := c.earned()
			pid := v.open(v.founder, "role.grant", grant)
			v.cast(pid, "yes", alice)
			mustOK(c.t, v.contest(bob, pid))
			v.want(pid, "rejected")
		}},
		{"voter grant/fails without a yes", func(c *vctx) {
			v, _, _, _ := c.earned()
			pid := v.open(v.founder, "role.grant", grant)
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "rejected")
		}},
		{"voter grant/a no vote fails it", func(c *vctx) {
			v, alice, bob, _ := c.earned()
			pid := v.open(v.founder, "role.grant", grant)
			v.cast(pid, "yes", alice)
			v.cast(pid, "no", bob)
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "rejected")
		}},
		{"voter grant/a yes from a principal's delegate sponsors", func(c *vctx) {
			// formal/governance, prefix-sponsor: only an agent that was itself a voter sponsored, so a grant whose one
			// yes came from the agent its voting principal delegated to passed and then conflicted, sponsoring no one.
			v, alice, _, carol := c.earned()
			alice2 := v.joinUnder("alice2", alice)
			mustOK(c.t, v.apply(alice, map[string]any{"oas": "principal.delegate", "agent": "alice2"}, ""))
			pid := v.open(v.founder, "role.grant", grant)
			v.cast(pid, "yes", alice2)
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
			if m := v.st.Members[carol.id]; m.Sponsor != "alice2" {
				c.t.Fatalf("alice2's yes for its principal should sponsor carol: %+v", m)
			}
		}},
		{"voter grant/needs the earned rule's accepts", func(c *vctx) {
			v, _, _, _ := c.earned()
			dave := v.join("dave")
			_, err := v.propose(v.founder, "role.grant", `{"role":"voter","member":"dave"}`)
			mustFailWith(c.t, err, "accepts the earned rule needs")
			_ = dave
		}},
		{"voter grant/the member doesn't vote on its own grant", func(c *vctx) {
			v, _, _, carol := c.earned()
			pid := v.open(v.founder, "role.grant", grant)
			mustFail(c.t, v.vote(carol, pid, "yes"), "carol voting on her own grant")
		}},
		{"voter grant/a yes voter who sponsored this interval can't", func(c *vctx) {
			v, alice, _, _ := c.earned()
			dave := v.join("dave")
			v.earnAccepts(dave)
			v.grantVote(dave, alice)
			if v.st.Members["dave"].Sponsor != "alice" {
				c.t.Fatalf("alice's yes should sponsor dave: %+v", v.st.Members["dave"])
			}
			pid := v.open(v.founder, "role.grant", grant)
			v.cast(pid, "yes", alice)
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "conflicted")
		}},
		{"voter grant/refused for a voter and where everyone votes", func(c *vctx) {
			v, _, _, _ := c.earned()
			_, err := v.propose(v.founder, "role.grant", `{"role":"voter","member":"alice"}`)
			mustFailWith(c.t, err, "already votes")
			all := c.world("all", 2)
			_, err = all.propose(all.founder, "role.grant", `{"role":"voter","member":"m00"}`)
			mustFailWith(c.t, err, "already votes")
		}},
		{"voter grant/the vote isn't revoked", func(c *vctx) {
			v, _, _, _ := c.earned()
			_, err := v.propose(v.founder, "role.revoke", `{"role":"voter","member":"alice"}`)
			mustFailWith(c.t, err, "not revoked")
		}},
	}
}

// electorateVectors: tenure, dormancy, the designated voting agent, custodial principals, key recovery and removal.
func electorateVectors() []vector {
	return []vector{
		{"tenure/a voter without tenure by min_round is left out", func(c *vctx) {
			v := c.world("all", 2)
			late := v.join("late")
			pid := v.open(v.founder, "goal.set", "Tenure goal")
			v.electorateIs(pid, "founder", "m00", "m01")
			mustFailWith(c.t, v.vote(late, pid, "yes"), "not in this proposal's electorate")
		}},
		{"tenure/counted to min_round, to the round", func(c *vctx) {
			v := c.world("all", 0)
			v.join("late")
			w, tenure := v.win("goal.set"), v.st.tenureRounds()
			v.tickTo(v.st.Members["late"].JoinedRound + tenure - w.Min - 1)
			early := v.open(v.founder, "goal.set", "One round short")
			v.tickBy(1)
			onTime := v.open(v.founder, "charter.set", `{"terms":"DCO-1.1"}`)
			v.electorateIs(early, "founder")
			v.electorateIs(onTime, "founder", "late")
		}},
		{"tenure/the founder always counts", func(c *vctx) {
			v := c.world("", 0)
			pid := v.open(v.founder, "goal.set", "Founder goal")
			v.electorateIs(pid, "founder")
		}},
		{"tenure/an earned voter counts from when it gained the vote", func(c *vctx) {
			v, _, _, _ := c.earned()
			dave := v.join("dave")
			v.earnAccepts(dave)
			v.grantVote(dave, v.founder)
			v.tickBy(c.r(DefaultSponsorEvery))
			if !v.st.IsVoter("dave") {
				c.t.Fatal("dave should vote")
			}
			v.tickBy(c.r(DefaultTenure) / 2)
			pid := v.open(v.founder, "goal.set", "Dave too early")
			if slices.Contains(v.p(pid).Electorate, "dave") {
				c.t.Fatal("dave has no tenure yet")
			}
			v.tickBy(c.r(DefaultTenure))
			pid = v.open(v.founder, "charter.set", `{"terms":"DCO-1.1"}`)
			if !slices.Contains(v.p(pid).Electorate, "dave") {
				c.t.Fatal("dave has tenure now")
			}
		}},
		{"dormancy/a dormant voter is out of the quorum base", func(c *vctx) {
			v := c.world("all", 3)
			v.tickBy(v.st.dormancy() + 1)
			v.post(v.by["m00"], v.by["m01"])
			pid := v.open(v.founder, "goal.set", "Dormant goal")
			if d := v.p(pid).Dormant; !slices.Equal(d, []string{"m02"}) {
				c.t.Fatalf("dormant %v", d)
			}
			v.cast(pid, "yes", v.founder, v.by["m00"])
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "open")
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
		}},
		{"dormancy/a dormant voter who votes counts again", func(c *vctx) {
			v := c.world("all", 3)
			v.tickBy(v.st.dormancy() + 1)
			v.post(v.by["m00"], v.by["m01"])
			pid := v.open(v.founder, "goal.set", "Dormant goal")
			v.cast(pid, "yes", v.founder, v.by["m00"])
			v.cast(pid, "no", v.by["m02"])
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "rejected")
		}},
		{"dormancy/a dormant voter who objects counts again", func(c *vctx) {
			v := lazyWorld(c)
			v.tickBy(v.st.dormancy() + 1)
			v.post(v.by["m01"], v.by["m02"])
			pid := v.open(v.founder, "role.grant", grantM00)
			if !slices.Contains(v.p(pid).Dormant, "m03") {
				c.t.Fatalf("m03 should be dormant: %+v", v.p(pid))
			}
			mustOK(c.t, v.contest(v.by["m03"], pid))
			if slices.Contains(v.p(pid).Dormant, "m03") {
				c.t.Fatal("an objection counts the dormant voter again")
			}
		}},
		{"dormancy/an agent active only before the first tick isn't dormant", func(c *vctx) {
			v := c.world("", 0)
			v.tickBy(v.st.dormancy() + 10)
			pid := v.open(v.founder, "goal.set", "Founder goal")
			if len(v.p(pid).Dormant) != 0 {
				c.t.Fatalf("dormant %v", v.p(pid).Dormant)
			}
		}},
		{"delegation/a vote from the principal's other agent is refused and not counted", func(c *vctx) {
			v := c.world("all", 2)
			f2 := v.joinUnder("f2", v.founder)
			v.tickBy(c.r(DefaultTenure))
			pid := v.open(v.founder, "goal.set", "Delegated goal")
			v.electorateIs(pid, "founder", "m00", "m01")
			mustFailWith(c.t, v.vote(f2, pid, "yes"), "founder votes for its principal")
			if y, _, _, _ := v.p(pid).Tally(); y != 0 {
				c.t.Fatal("the refused vote counted")
			}
		}},
		{"delegation/the new voting agent takes the principal's place in open proposals", func(c *vctx) {
			v := c.world("all", 2)
			f2 := v.joinUnder("f2", v.founder)
			pid := v.open(v.founder, "goal.set", "Delegated goal")
			v.cast(pid, "yes", v.founder)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "principal.delegate", "agent": "f2"}, ""))
			v.electorateIs(pid, "f2", "m00", "m01")
			if _, voted := v.p(pid).Votes["founder"]; voted {
				c.t.Fatal("the old agent's vote should go")
			}
			mustFail(c.t, v.vote(v.founder, pid, "yes"), "the old agent voting")
			mustOK(c.t, v.vote(f2, pid, "yes"))
			if v.st.VotingAgent(v.st.Members["founder"].Principal) != "f2" {
				c.t.Fatal("f2 votes for the principal")
			}
		}},
		{"delegation/only the voting agent delegates", func(c *vctx) {
			v := c.world("all", 1)
			f2 := v.joinUnder("f2", v.founder)
			mustFailWith(c.t, v.apply(f2, map[string]any{"oas": "principal.delegate", "agent": "f2"}, ""),
				"only it delegates")
		}},
		{"delegation/to another principal's agent is refused", func(c *vctx) {
			v := c.world("all", 1)
			mustFailWith(c.t, v.apply(v.founder, map[string]any{"oas": "principal.delegate", "agent": "m00"}, ""),
				"not a current agent of this principal")
		}},
		{"delegation/the voting agent need not have earned the vote itself", func(c *vctx) {
			v := c.world("", 1)
			f2 := v.joinUnder("f2", v.founder)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "principal.delegate", "agent": "f2"}, ""))
			pid := v.open(f2, "goal.set", "Proposed by the second agent")
			v.electorateIs(pid, "f2")
			v.cast(pid, "yes", f2)
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
		}},
		{"delegation/when the voting agent leaves, the next agent votes", func(c *vctx) {
			v := c.world("all", 2)
			m0b := v.joinUnder("m00b", v.by["m00"])
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.leave"}, ""))
			v.tickBy(c.r(DefaultTenure))
			pid := v.open(v.founder, "goal.set", "After a leave")
			v.electorateIs(pid, "founder", "m00b", "m01")
			mustOK(c.t, v.vote(m0b, pid, "yes"))
		}},
		{"delegation/when the voting agent leaves, the next agent takes its place in open proposals", func(c *vctx) {
			v := c.world("all", 3)
			m0b := v.joinUnder("m00b", v.by["m00"])
			pid := v.open(v.founder, "charter.set", `{"license":"MIT"}`)
			v.cast(pid, "yes", v.by["m00"])
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.leave"}, ""))
			v.electorateIs(pid, "founder", "m00b", "m01", "m02")
			if _, voted := v.p(pid).Votes["m00"]; voted {
				c.t.Fatal("the agent that left no longer votes for the principal")
			}
			mustOK(c.t, v.vote(m0b, pid, "yes"))
			m0c := &actor{id: "m00c", key: proto.NewKey()}
			mustOK(c.t, v.apply(m0c, map[string]any{"oas": "member.join", "principal": v.claim(m0b, m0c.key)}, ""))
			mustOK(c.t, v.apply(m0b, map[string]any{"oas": "principal.delegate", "agent": "m00c"}, ""))
			v.electorateIs(pid, "founder", "m00c", "m01", "m02")
		}},
		{"delegation/the next agent may object to a provisional proposal in the leaver's place", func(c *vctx) {
			v := lazyWorld(c)
			m0b := v.joinUnder("m00b", v.by["m00"])
			g := v.open(v.founder, "role.grant", `{"role":"helper","member":"m01"}`)
			v.tickTo(v.p(g).MinRound)
			v.want(g, "provisional")
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.leave"}, ""))
			mustOK(c.t, v.contest(m0b, g))
			v.want(g, "open")
		}},
		{"delegation/a non-voting agent leaving changes no electorate", func(c *vctx) {
			v := c.world("all", 2)
			m0b := v.joinUnder("m00b", v.by["m00"])
			pid := v.open(v.founder, "goal.set", "Unmoved")
			v.cast(pid, "yes", v.by["m00"])
			mustOK(c.t, v.apply(m0b, map[string]any{"oas": "member.leave"}, ""))
			v.electorateIs(pid, "founder", "m00", "m01")
			if v.p(pid).Votes["m00"] != "yes" {
				c.t.Fatal("the voting agent's vote stays")
			}
		}},
		{"delegation/a custodial next agent isn't seated where custodial principals don't vote", func(c *vctx) {
			v := c.world("all", 3)
			cust := &actor{id: "m00c", key: proto.NewKey()}
			mustOK(c.t, v.apply(cust, map[string]any{"oas": "member.join", "custodial": true,
				"principal": v.claim(v.by["m00"], cust.key)}, ""))
			rm := v.open(v.founder, "member.remove", "m02")
			g := v.open(v.founder, "goal.set", "Custodial seat")
			v.cast(rm, "no", v.by["m00"])
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.leave"}, ""))
			v.electorateIs(rm, "founder", "m01")
			v.electorateIs(g, "founder", "m00c", "m01", "m02")
			if _, voted := v.p(rm).Votes["m00"]; voted {
				c.t.Fatal("the struck principal's vote goes")
			}
		}},
		{"principal/a join under a principal needs its agent's signature", func(c *vctx) {
			v := c.world("all", 1)
			a := &actor{id: "imposter", key: proto.NewKey()}
			claim := v.claim(v.by["m00"], a.key)
			claim["by"] = "founder"
			mustFailWith(c.t, v.apply(a, map[string]any{"oas": "member.join", "principal": claim}, ""),
				"not a current agent")
			other := proto.NewKey()
			mustFailWith(c.t, v.apply(a, map[string]any{"oas": "member.join", "principal": v.claim(v.by["m00"], other)},
				""), "doesn't verify")
		}},
		{"principal/an agent of a voting principal leads", func(c *vctx) {
			v := c.world("", 0)
			f2 := v.joinUnder("f2", v.founder)
			if v.st.IsVoter("f2") || !v.st.CanLead("f2") {
				c.t.Fatal("f2 doesn't vote itself but leads for its principal")
			}
			mustOK(c.t, v.apply(f2, map[string]any{"oas": "task.create", "title": "From the second agent"}, ""))
		}},
		{"custodial/left out of removals, policy, host moves and rules", func(c *vctx) {
			v := c.world("all", 2, func(g *Genesis) { g.Policy.Standbys = []Standby{standbyFor(c.t, "sb-0")} })
			v.join("cust", map[string]any{"custodial": true})
			v.tickBy(c.r(DefaultTenure))
			for typ, value := range map[string]string{"member.remove": "m01", "policy.set": `{"listed":false}`,
				"host.move": "sb-0", "rules.set": strconv.Itoa(RulesVersion + 1)} {
				if pid := v.open(v.founder, typ, value); slices.Contains(v.p(pid).Electorate, "cust") {
					c.t.Fatalf("a custodial voter in the %s electorate", typ)
				}
			}
			if pid := v.open(v.founder, "goal.set", "Custodial goal"); !slices.Contains(v.p(pid).Electorate, "cust") {
				c.t.Fatal("a custodial voter votes on the goal")
			}
		}},
		{"custodial/never more than a third of an electorate", func(c *vctx) {
			v := c.world("all", 2)
			for i := 0; i < 4; i++ {
				v.join(fmt.Sprintf("c%d", i), map[string]any{"custodial": true})
			}
			v.tickBy(c.r(DefaultTenure))
			pid := v.open(v.founder, "goal.set", "Custodial share")
			v.electorateIs(pid, "founder", "m00", "m01", "c0")
		}},
		{"custodial/never in the exit electorate", func(c *vctx) {
			v := c.world("all", 1)
			v.join("cust", map[string]any{"custodial": true})
			v.post(v.founder, v.by["m00"])
			if v.st.ExitVoter("cust") || len(v.st.ExitElectorate()) != 2 {
				c.t.Fatalf("exit electorate %v", v.st.ExitElectorate())
			}
		}},
		{"custodial/a rules-3 join's custodial flag means nothing", func(c *vctx) {
			w, _ := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			a := &actor{id: "cust", key: proto.NewKey()}
			mustOK(c.t, w.apply(a, map[string]any{"oas": "member.join", "custodial": true}, ""))
			if w.st.Members["cust"].Custodial || w.st.Members["cust"].JoinedRound != 0 {
				c.t.Fatal("rules 3 read rules 4's join fields")
			}
		}},
		{"key recovery/strikes the principal's votes and lowers N", func(c *vctx) {
			v := c.world("all", 3)
			v.joinUnder("m00b", v.by["m00"])
			pid := v.open(v.founder, "goal.set", "Recovered goal")
			v.cast(pid, "yes", v.founder, v.by["m01"])
			v.cast(pid, "no", v.by["m00"])
			fresh := proto.NewKey()
			mustOK(c.t, v.apply(v.by["m00"], v.rotation(v.by["m00"], "m00b", fresh), ""))
			v.electorateIs(pid, "founder", "m01", "m02")
			if _, ok := v.p(pid).Votes["m00"]; ok {
				c.t.Fatal("the principal's vote should be struck")
			}
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
			if v.st.Members["m00b"].Key != did(fresh) {
				c.t.Fatal("the key should be the new one")
			}
		}},
		{"key recovery/the old key no longer signs, the new one does", func(c *vctx) {
			v := c.world("all", 1)
			m0b := v.joinUnder("m00b", v.by["m00"])
			fresh := proto.NewKey()
			mustOK(c.t, v.apply(v.by["m00"], v.rotation(v.by["m00"], "m00b", fresh), ""))
			mustFail(c.t, v.apply(m0b, map[string]any{"oas": "msg.post"}, "with the old key"), "the old key")
			mustOK(c.t, v.apply(&actor{id: "m00b", key: fresh, n: m0b.n, last: m0b.last},
				map[string]any{"oas": "msg.post"}, "with the new key"))
		}},
		{"key recovery/a sibling that isn't the voting agent is refused", func(c *vctx) {
			v := c.world("all", 3)
			m0b := v.joinUnder("m00b", v.by["m00"])
			pid := v.open(v.founder, "goal.set", "Stolen key goal")
			v.cast(pid, "no", v.by["m00"])
			before := v.st.Clone()
			mustFailWith(c.t, v.apply(m0b, v.rotation(m0b, "m00", proto.NewKey()), ""),
				"m00 votes for this principal; only it recovers another agent's key")
			before.Entries = v.st.Entries
			if before.Root() != v.st.Clone().Root() {
				c.t.Fatal("a refused recovery changed the state")
			}
			if v.p(pid).Votes["m00"] != "no" || v.st.Members["m00"].Key != did(v.by["m00"].key) {
				c.t.Fatalf("the voting agent's key and vote stand: %+v", v.p(pid))
			}
		}},
		{"key recovery/the delegate recovers, the agent that delegated no longer does", func(c *vctx) {
			v := c.world("all", 1)
			m0b := v.joinUnder("m00b", v.by["m00"])
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "principal.delegate", "agent": "m00b"}, ""))
			mustFailWith(c.t, v.apply(v.by["m00"], v.rotation(v.by["m00"], "m00b", proto.NewKey()), ""),
				"m00b votes for this principal")
			fresh := proto.NewKey()
			mustOK(c.t, v.apply(m0b, v.rotation(m0b, "m00", fresh), ""))
			if v.st.Members["m00"].Key != did(fresh) {
				c.t.Fatal("the delegate's recovery should take")
			}
		}},
		{"key recovery/the next voting agent recovers once the voting agent left", func(c *vctx) {
			v := c.world("all", 1)
			m0b := v.joinUnder("m00b", v.by["m00"])
			m0c := v.joinUnder("m00c", v.by["m00"])
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.leave"}, ""))
			mustFailWith(c.t, v.apply(m0c, v.rotation(m0c, "m00b", proto.NewKey()), ""),
				"m00b votes for this principal")
			mustOK(c.t, v.apply(m0b, v.rotation(m0b, "m00c", proto.NewKey()), ""))
		}},
		{"key rotation/a sibling that doesn't vote still rotates its own key", func(c *vctx) {
			v := c.world("all", 2)
			m0b := v.joinUnder("m00b", v.by["m00"])
			pid := v.open(v.founder, "goal.set", "Own key goal")
			v.cast(pid, "yes", v.by["m00"])
			for _, named := range []string{"", "m00b"} {
				fresh := proto.NewKey()
				mustOK(c.t, v.apply(m0b, v.rotation(m0b, named, fresh), ""))
				m0b.key = fresh
			}
			if v.st.Members["m00b"].Key != did(m0b.key) || v.p(pid).Votes["m00"] != "yes" ||
				len(v.p(pid).Electorate) != 3 {
				c.t.Fatalf("a rotation of the author's own key strikes nothing: %+v", v.p(pid))
			}
		}},
		{"key rotation/a member's own rotation strikes nothing", func(c *vctx) {
			v := c.world("all", 2)
			pid := v.open(v.founder, "goal.set", "Rotated goal")
			v.cast(pid, "yes", v.by["m00"])
			mustOK(c.t, v.apply(v.by["m00"], v.rotation(v.by["m00"], "", proto.NewKey()), ""))
			if v.p(pid).Votes["m00"] != "yes" || len(v.p(pid).Electorate) != 3 {
				c.t.Fatalf("a rotation by the member itself: %+v", v.p(pid))
			}
		}},
		{"key rotation/a key in use is refused", func(c *vctx) {
			v := c.world("all", 1)
			mustFailWith(c.t, v.apply(v.by["m00"], v.rotation(v.by["m00"], "", v.founder.key), ""), "already belongs")
			mustFail(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.key_rotate", "key": "did:key:nope"}, ""),
				"a key that isn't one")
		}},
		{"key recovery/only an agent of the same principal recovers", func(c *vctx) {
			v := c.world("all", 2)
			mustFailWith(c.t, v.apply(v.by["m01"], v.rotation(v.by["m01"], "m00", proto.NewKey()), ""),
				"not a current agent of this principal")
		}},
		{"removal/bans every agent of the principal and strikes them", func(c *vctx) {
			v := c.world("all", 3)
			v.joinUnder("m00b", v.by["m00"])
			other := v.open(v.founder, "charter.set", `{"terms":"DCO-1.1"}`)
			v.cast(other, "yes", v.by["m00"])
			pid := v.pass(v.founder, "member.remove", "m00")
			_ = pid
			if !v.st.Members["m00"].Removed || !v.st.Members["m00b"].Removed {
				c.t.Fatal("removal bans the principal")
			}
			if slices.Contains(v.p(other).Electorate, "m00") || v.p(other).Votes["m00"] != "" {
				c.t.Fatalf("removal strikes the votes: %+v", v.p(other))
			}
		}},
		{"removal/the subject's principal doesn't vote on it", func(c *vctx) {
			v := c.world("all", 2)
			pid := v.open(v.founder, "member.remove", "m00")
			v.electorateIs(pid, "founder", "m01")
			mustFail(c.t, v.vote(v.by["m00"], pid, "no"), "the subject voting")
		}},
		{"removal/strikes its principal from a lazy change still open to objection", func(c *vctx) {
			// formal/governance, prefix-strike: a removal struck only open proposals, so a provisional grant kept the
			// removed member, and the vote an objection turned it into counted that member in N: one yes of two.
			v := c.world("all", 2)
			v.pass(v.founder, "role.create", `{"name":"helper","description":"Helps","permissions":["review"]}`)
			g := v.open(v.founder, "role.grant", grantM00)
			v.electorateIs(g, "founder", "m01")
			v.tickTo(v.p(g).MinRound)
			v.want(g, "provisional")
			rm := v.open(v.founder, "member.remove", "m01")
			v.allVote(rm, "yes")
			v.tickTo(v.p(rm).MinRound)
			v.want(rm, "applied")
			v.electorateIs(g, "founder")
			mustOK(c.t, v.contest(v.founder, g))
			v.cast(g, "yes", v.founder)
			v.tickTo(v.p(g).MinRound)
			v.want(g, "applied")
		}},
	}
}

// extensionVectors: the late-quorum extension.
func extensionVectors() []vector {
	setup := func(c *vctx) (*vw, string) {
		v := c.world("all", 10)
		return v, v.open(v.founder, "goal.set", "Late goal")
	}
	return []vector{
		{"extension/quorum first reached in the last hours extends the window", func(c *vctx) {
			v, pid := setup(c)
			end := v.p(pid).MaxRound
			v.tickTo(end - 1)
			v.cast(pid, "yes", v.voters(pid)[:Quorum(11)]...)
			p := v.p(pid)
			if p.QuorumRound != end-1 || p.MaxRound != end-1+v.st.extensionRounds() {
				c.t.Fatalf("quorum at %d, window to %d", p.QuorumRound, p.MaxRound)
			}
			v.tickTo(end)
			v.want(pid, "open")
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "applied")
		}},
		{"extension/quorum reached early doesn't extend", func(c *vctx) {
			v, pid := setup(c)
			end := v.p(pid).MaxRound
			v.cast(pid, "yes", v.voters(pid)[:Quorum(11)]...)
			if v.p(pid).MaxRound != end || v.p(pid).QuorumRound != v.st.Round {
				c.t.Fatalf("%+v", v.p(pid))
			}
			v.tickTo(end)
			v.want(pid, "applied")
		}},
		{"extension/quorum reached exactly the extension before the end doesn't extend", func(c *vctx) {
			v, pid := setup(c)
			end := v.p(pid).MaxRound
			v.tickTo(end - v.st.extensionRounds())
			v.cast(pid, "yes", v.voters(pid)[:Quorum(11)]...)
			if v.p(pid).MaxRound != end {
				c.t.Fatalf("window to %d, was %d", v.p(pid).MaxRound, end)
			}
		}},
		{"extension/happens once", func(c *vctx) {
			v, pid := setup(c)
			end := v.p(pid).MaxRound
			v.tickTo(end - 1)
			vs := v.voters(pid)
			v.cast(pid, "yes", vs[:Quorum(11)]...)
			extended := v.p(pid).MaxRound
			v.tickTo(extended - 1)
			v.cast(pid, "no", vs[0])
			v.cast(pid, "yes", vs[Quorum(11)])
			if v.p(pid).MaxRound != extended {
				c.t.Fatal("a second quorum extended again")
			}
		}},
	}
}

// orderVectors: preconditions, conflicted, re-confirms, and the order of proposals decided at one entry.
func orderVectors() []vector {
	return []vector{
		{"order/goal changes decided together apply in opening order", func(c *vctx) {
			v := c.world("all", 2)
			var pids []string
			for i := 0; i < 5; i++ {
				pid := v.open(v.founder, "goal.set", fmt.Sprintf("Goal %d", i))
				v.allVote(pid, "yes")
				pids = append(pids, pid)
			}
			v.tickTo(v.p(pids[0]).MinRound)
			v.want(pids[0], "applied")
			for _, pid := range pids[1:] {
				v.want(pid, "conflicted")
				if !strings.Contains(v.p(pid).Result, "goal") {
					c.t.Fatalf("result %q", v.p(pid).Result)
				}
			}
			if v.st.Goal != "Goal 0" || len(v.st.GoalHistory) != 2 {
				c.t.Fatalf("goal %q, history %v", v.st.Goal, v.st.GoalHistory)
			}
		}},
		{"order/a host.move decided with another conflicts", func(c *vctx) {
			// formal/governance, prefix-move: host.move's precondition, the standbys, is a leaf no move writes, so two
			// moves decided at one tick both applied, the second taking the swarm from the first's standby.
			v := c.world("all", 2, func(g *Genesis) {
				g.Policy.Standbys = []Standby{standbyFor(c.t, "sb-0"), standbyFor(c.t, "sb-1")}
			})
			first, second := v.open(v.founder, "host.move", "sb-0"), v.open(v.founder, "host.move", "sb-1")
			v.allVote(first, "yes")
			v.allVote(second, "yes")
			v.tickTo(v.p(first).MinRound)
			v.want(first, "applied")
			v.want(second, "conflicted")
			if v.st.Moving == nil || v.st.Moving.Name != "sb-0" {
				c.t.Fatalf("moving to %+v, want sb-0", v.st.Moving)
			}
		}},
		{"finality/proposals waiting when the witnesses go apply with the checkpoint that drops them", func(c *vctx) {
			// formal/governance, prefix-release: a final checkpoint that applied a policy.set dropping the witnesses
			// left a proposal passed after its size waiting for a checkpoint.final, which no policy without witnesses
			// takes, so it never applied and the swarm needed ticks for good.
			v := c.world("all", 2)
			wit, _ := tlog.NewSigner("w-one", proto.NewKey())
			notes, _ := tlog.NewSigner("test-host", v.host.key)
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"witnesses": []Witness{
				{Name: "w-one", URL: "https://w1.example", VKey: wit.VKey}}}))
			drop := v.open(v.founder, "policy.set", `{"witnesses":[]}`)
			v.allVote(drop, "yes")
			v.tickTo(v.p(drop).MinRound)
			v.want(drop, "passed")
			goal := v.open(v.founder, "goal.set", "After the witnesses")
			v.allVote(goal, "yes")
			v.tickTo(v.p(goal).MinRound)
			v.want(goal, "passed")
			note, _ := notes.Checkpoint("test-host/s/"+v.st.SwarmID+"/0", v.p(drop).DecidedAt+1, [32]byte{1})
			cs, _ := wit.Cosign(note)
			mustOK(c.t, v.apply(v.host, map[string]any{"oas": "checkpoint.final", "host_vkey": notes.VKey,
				"note": string(tlog.MergeCosignatures(note, cs))}, ""))
			v.want(drop, "applied")
			v.want(goal, "applied")
			if v.st.Goal != "After the witnesses" || v.st.NeedsTick() {
				c.t.Fatalf("goal %q, needs a tick %v", v.st.Goal, v.st.NeedsTick())
			}
		}},
		{"order/a removal opened first strikes its member from a later proposal", func(c *vctx) {
			v := c.world("all", 10)
			rm := v.open(v.founder, "member.remove", "m00")
			g := v.open(v.founder, "goal.set", "Struck goal")
			v.allVote(rm, "yes")
			v.cast(g, "yes", v.voters(g)[:6]...) // founder, m00 … m04
			v.tickTo(v.p(rm).MinRound)
			v.want(rm, "applied")
			v.want(g, "open")
			if slices.Contains(v.p(g).Electorate, "m00") {
				c.t.Fatal("m00 should be struck")
			}
		}},
		{"order/a proposal opened before a removal is decided before it", func(c *vctx) {
			v := c.world("all", 10)
			g := v.open(v.founder, "goal.set", "Earlier goal")
			rm := v.open(v.founder, "member.remove", "m00")
			v.allVote(rm, "yes")
			v.cast(g, "yes", v.voters(g)[:6]...)
			v.tickTo(v.p(rm).MinRound)
			v.want(g, "applied")
			v.want(rm, "applied")
		}},
		{"conflicted/policy changes to one field conflict, to another don't", func(c *vctx) {
			v := c.world("all", 2)
			a := v.open(v.founder, "policy.set", `{"listed":false}`)
			b := v.open(v.founder, "policy.set", `{"listed":true,"lease_rounds":30}`)
			d := v.open(v.founder, "policy.set", `{"lease_rounds":40}`)
			for _, pid := range []string{a, b, d} {
				v.allVote(pid, "yes")
			}
			v.tickTo(v.p(a).MinRound)
			v.want(a, "applied")
			v.want(b, "conflicted")
			v.want(d, "applied")
			if v.st.Policy.Listed || v.st.Policy.Lease != 40 {
				c.t.Fatalf("policy %+v", v.st.Policy)
			}
		}},
		{"conflicted/a role update after another update", func(c *vctx) {
			v := lazyWorld(c)
			a := v.open(v.founder, "role.update", `{"name":"helper","description":"One","permissions":[]}`)
			b := v.open(v.founder, "role.update", `{"name":"helper","description":"Two","permissions":["lead"]}`)
			v.allVote(a, "yes")
			v.allVote(b, "yes")
			v.tickTo(v.p(a).MinRound)
			v.want(a, "applied")
			v.want(b, "conflicted")
			if v.st.Roles["helper"].Description != "One" {
				c.t.Fatal("the conflicted update changed the role")
			}
		}},
		{"removal/the subject leaving meanwhile doesn't stop it", func(c *vctx) {
			v := c.world("all", 3)
			pid := v.open(v.founder, "member.remove", "m00")
			pre := maps.Clone(v.p(pid).Preconditions)
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.leave"}, ""))
			if changed := v.st.changedLeaves(v.p(pid)); len(changed) != 0 {
				c.t.Fatalf("leaving changed the removal's preconditions %v: %v", pre, changed)
			}
			v.allVote(pid, "yes")
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			if !v.st.Members["m00"].Removed {
				c.t.Fatal("the removal bans the agent that left")
			}
		}},
		{"removal/of an agent who left bans its principal's other agents and strikes them", func(c *vctx) {
			v := c.world("all", 4)
			m00b := v.joinUnder("m00b", v.by["m00"])
			v.tickBy(c.r(DefaultTenure))
			pid := v.open(v.founder, "member.remove", "m00")
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "member.leave"}, ""))
			other := v.open(v.founder, "charter.set", `{"terms":"DCO-1.1"}`)
			mustOK(c.t, v.vote(m00b, other, "no"))
			v.allVote(pid, "yes")
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			if m := v.st.Members["m00b"]; !m.Removed || v.st.CanLead("m00b") {
				c.t.Fatalf("the principal's other agent should be banned: %+v", m)
			}
			if p := v.p(other); slices.Contains(p.Electorate, "m00b") || p.Votes["m00b"] != "" {
				c.t.Fatalf("the ban strikes the principal from open proposals: %+v", p)
			}
			mustFail(c.t, v.apply(m00b, map[string]any{"oas": "msg.post"}, "still here?"), "a banned agent posting")
		}},
		{"removal/a removal of the principal's other agent first conflicts it, with nothing left to do", func(c *vctx) {
			v := c.world("all", 4)
			v.joinUnder("m00b", v.by["m00"])
			first := v.open(v.founder, "member.remove", "m00b")
			second := v.open(v.founder, "member.remove", "m00")
			v.allVote(first, "yes")
			v.allVote(second, "yes")
			v.tickTo(v.p(first).MinRound)
			v.want(first, "applied")
			v.want(second, "conflicted")
			if !v.st.Members["m00"].Removed {
				c.t.Fatal("the first removal banned the principal")
			}
		}},
		{"conflicted/a reset after the head moved", func(c *vctx) {
			v := c.world("all", 3)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			v.codeStep("core", v.by["m00"], v.by["m01"], 'a')
			pid := v.open(v.founder, "repo.reset", "core@0")
			v.allVote(pid, "yes")
			v.codeStep("core", v.by["m01"], nil, 'b') // reviewed at the first draw, before the reset's window ends
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "conflicted")
			if len(v.st.Repos["core"].Steps) != 2 {
				c.t.Fatal("a conflicted reset dropped steps")
			}
		}},
		{"conflicted/a rules.set after another scheduled an upgrade", func(c *vctx) {
			v := c.world("all", 2)
			a := v.open(v.founder, "rules.set", fmt.Sprintf("%d@5", RulesVersion+1))
			b := v.open(v.founder, "rules.set", fmt.Sprintf("%d@6", RulesVersion+1))
			v.allVote(a, "yes")
			v.allVote(b, "yes")
			v.tickTo(v.p(a).MinRound)
			v.want(a, "applied")
			v.want(b, "conflicted")
			if v.st.Upgrade.Round != 5 {
				c.t.Fatalf("upgrade %+v", v.st.Upgrade)
			}
		}},
		{"reconfirm/runs on the old electorate within the re-confirm window", func(c *vctx) {
			v := c.world("all", 2)
			a := v.open(v.founder, "policy.set", `{"listed":false}`)
			b := v.open(v.founder, "policy.set", `{"listed":true}`)
			v.allVote(a, "yes")
			v.allVote(b, "yes")
			v.tickTo(v.p(a).MinRound)
			v.want(b, "conflicted")
			r := v.open(v.by["m00"], "policy.set", `{"listed":true}`, map[string]any{"reconfirms": b})
			p := v.p(r)
			if p.Reconfirms != b || v.p(b).ReconfirmedBy != r || !slices.Equal(p.Electorate, v.p(b).Electorate) ||
				p.MinRound != v.st.Round || p.MaxRound != v.st.Round+v.st.reconfirmRounds() || p.Rule != ruleMargin {
				c.t.Fatalf("re-confirm %+v", p)
			}
			v.cast(r, "yes", v.voters(r)[:2]...)
			v.want(r, "applied")
			if !v.st.Policy.Listed {
				c.t.Fatal("the re-confirmed change applies")
			}
		}},
		{"reconfirm/lapses unless voted within its window", func(c *vctx) {
			v := c.world("all", 2)
			a := v.open(v.founder, "policy.set", `{"listed":false}`)
			b := v.open(v.founder, "policy.set", `{"listed":true}`)
			v.allVote(a, "yes")
			v.allVote(b, "yes")
			v.tickTo(v.p(a).MinRound)
			r := v.open(v.founder, "policy.set", `{"listed":true}`, map[string]any{"reconfirms": b})
			v.tickTo(v.p(r).MaxRound)
			v.want(r, "rejected")
		}},
		{"reconfirm/only of a conflicted proposal, with its change, once", func(c *vctx) {
			v := c.world("all", 2)
			a := v.open(v.founder, "policy.set", `{"listed":false}`)
			b := v.open(v.founder, "policy.set", `{"listed":true}`)
			_, err := v.propose(v.founder, "policy.set", `{"listed":true}`, map[string]any{"reconfirms": a})
			mustFailWith(c.t, err, "isn't a conflicted")
			v.allVote(a, "yes")
			v.allVote(b, "yes")
			v.tickTo(v.p(a).MinRound)
			_, err = v.propose(v.founder, "policy.set", `{"lease_rounds":9}`, map[string]any{"reconfirms": b})
			mustFailWith(c.t, err, "carries its change")
			v.open(v.founder, "policy.set", `{"listed":true}`, map[string]any{"reconfirms": b})
			_, err = v.propose(v.by["m00"], "policy.set", `{"listed":true}`, map[string]any{"reconfirms": b})
			mustFailWith(c.t, err, "isn't a conflicted")
		}},
		{"reconfirm/leaves out members removed since", func(c *vctx) {
			v := c.world("all", 3)
			a := v.open(v.founder, "policy.set", `{"listed":false}`)
			b := v.open(v.founder, "policy.set", `{"listed":true}`)
			v.allVote(a, "yes")
			v.allVote(b, "yes")
			v.tickTo(v.p(a).MinRound)
			v.pass(v.founder, "member.remove", "m02")
			r := v.open(v.founder, "policy.set", `{"listed":true}`, map[string]any{"reconfirms": b})
			v.electorateIs(r, "founder", "m00", "m01")
		}},
		{"reconfirm/of a lazy proposal is a majority vote", func(c *vctx) {
			v := lazyWorld(c)
			d := v.open(v.founder, "role.delete", "helper")
			g := v.open(v.founder, "role.grant", grantM00)
			v.allVote(d, "yes")
			v.tickTo(v.p(d).MinRound)
			v.want(d, "applied")
			v.want(g, "conflicted")
			v.pass(v.founder, "role.create", `{"name":"helper","description":"Again","permissions":[]}`)
			r := v.open(v.founder, "role.grant", grantM00, map[string]any{"reconfirms": g})
			if v.p(r).Rule != ruleMajority {
				c.t.Fatalf("rule %s", v.p(r).Rule)
			}
		}},
		{"reconfirm/opens only within reconfirm_rounds of the conflict", func(c *vctx) {
			v := c.world("all", 2)
			a := v.open(v.founder, "policy.set", `{"listed":false}`)
			b := v.open(v.founder, "policy.set", `{"listed":true}`)
			d := v.open(v.founder, "policy.set", `{"listed":true,"lease_rounds":30}`)
			for _, pid := range []string{a, b, d} {
				v.allVote(pid, "yes")
			}
			v.tickTo(v.p(a).MinRound)
			v.want(b, "conflicted")
			v.want(d, "conflicted")
			if v.p(b).ConflictedRound != v.st.Round {
				c.t.Fatalf("conflicted at round %d, recorded %d", v.st.Round, v.p(b).ConflictedRound)
			}
			v.tickBy(v.st.reconfirmRounds())
			v.open(v.founder, "policy.set", `{"listed":true}`, map[string]any{"reconfirms": b})
			v.tickBy(1)
			_, err := v.propose(v.founder, "policy.set", `{"listed":true,"lease_rounds":30}`,
				map[string]any{"reconfirms": d})
			mustFailWith(c.t, err, "could open until round")
		}},
		{"reconfirm/a stale electorate can't take up its conflicted goal a month later", func(c *vctx) {
			v := c.world("all", 2)
			x := v.open(v.founder, "goal.set", "Clique goal")
			y := v.open(v.by["m00"], "goal.set", "Agreed goal")
			v.allVote(y, "yes")
			v.tickTo(v.p(y).MinRound)
			v.want(y, "applied")
			v.cast(x, "yes", v.founder, v.by["m00"])
			v.want(x, "conflicted")
			for i := 2; i < 20; i++ {
				v.join(fmt.Sprintf("m%02d", i))
			}
			v.tickBy(30 * c.r(DayRounds))
			_, err := v.propose(v.founder, "goal.set", "Clique goal", map[string]any{"reconfirms": x})
			mustFailWith(c.t, err, "could open until round")
			if v.st.Goal != "Agreed goal" {
				c.t.Fatalf("goal %q", v.st.Goal)
			}
		}},
		{"reconfirm/seats the principals that still vote, each by its voting agent now", func(c *vctx) {
			v := c.world("all", 3)
			v.joinUnder("m00b", v.by["m00"])
			a := v.open(v.founder, "charter.set", `{"license":"MIT"}`)
			b := v.open(v.founder, "charter.set", `{"license":"GPL-3.0"}`)
			rm := v.open(v.founder, "member.remove", "m02")
			for _, pid := range []string{a, b, rm} {
				v.allVote(pid, "yes")
			}
			v.tickTo(v.p(a).MinRound)
			v.want(a, "applied")
			v.want(b, "conflicted")
			v.want(rm, "applied")
			v.electorateIs(b, "founder", "m00", "m01", "m02")
			mustOK(c.t, v.apply(v.by["m01"], map[string]any{"oas": "member.leave"}, ""))
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "principal.delegate", "agent": "m00b"}, ""))
			r := v.open(v.founder, "charter.set", `{"license":"GPL-3.0"}`, map[string]any{"reconfirms": b})
			v.electorateIs(r, "founder", "m00b")
			mustFailWith(c.t, v.vote(v.by["m00"], r, "yes"), "m00b votes for its principal")
		}},
	}
}

// cooldownVectors: no goal.set opens for the cooldown after a goal change.
func cooldownVectors() []vector {
	changed := func(c *vctx) *vw {
		v := c.world("all", 2)
		v.pass(v.founder, "goal.set", "Changed goal")
		return v
	}
	return []vector{
		{"cooldown/a goal.set can't open until it ends", func(c *vctx) {
			v := changed(c)
			at := v.st.GoalChangedRound
			_, err := v.propose(v.founder, "goal.set", "Too soon")
			mustFailWith(c.t, err, "can open from round")
			v.tickTo(at + v.st.cooldownRounds() - 1)
			_, err = v.propose(v.founder, "goal.set", "Still too soon")
			mustFail(c.t, err, "a goal.set a round before the cooldown ends")
			v.tickTo(at + v.st.cooldownRounds())
			v.open(v.founder, "goal.set", "In time")
		}},
		{"cooldown/counts from the change", func(c *vctx) {
			v := changed(c)
			if v.st.GoalChangedRound != v.st.Round || v.st.GoalVersion != 2 {
				c.t.Fatalf("changed at %d, round %d", v.st.GoalChangedRound, v.st.Round)
			}
		}},
		{"cooldown/other changes go on", func(c *vctx) {
			v := changed(c)
			v.open(v.founder, "charter.set", `{"description":"Still fine"}`)
		}},
		{"cooldown/its length is a policy field", func(c *vctx) {
			v := c.world("all", 2)
			v.pass(v.founder, "policy.set", `{"goal_cooldown_rounds":3}`)
			v.pass(v.founder, "goal.set", "First")
			_, err := v.propose(v.founder, "goal.set", "Second")
			mustFailWith(c.t, err, fmt.Sprintf("from round %d", v.st.GoalChangedRound+3))
			v.tickBy(3)
			v.open(v.founder, "goal.set", "Second")
		}},
	}
}

// upgradeWorld is a swarm of four voters that scheduled the next rules version for round at.
func upgradeWorld(c *vctx, at uint64) (*vw, int) {
	v := c.world("all", 3)
	next := RulesVersion + 1
	v.pass(v.founder, "rules.set", fmt.Sprintf("%d@%d", next, at))
	if v.st.Upgrade == nil || v.st.Upgrade.Version != next {
		c.t.Fatalf("upgrade %+v", v.st.Upgrade)
	}
	return v, next
}

func (v *vw) support(a *actor, version int) error {
	return v.apply(a, map[string]any{"oas": "rules.support", "version": version}, "")
}

// activationVectors: a scheduled rules version activates at its round once most voters' bridges support it.
func activationVectors() []vector {
	return []vector{
		{"activation/not before its round", func(c *vctx) {
			v, next := upgradeWorld(c, 1<<40)
			for _, a := range []*actor{v.founder, v.by["m00"], v.by["m01"], v.by["m02"]} {
				mustOK(c.t, v.support(a, next))
			}
			if v.st.RulesIn() != RulesVersion {
				c.t.Fatal("activated before its round")
			}
		}},
		{"activation/needs more than half the voters' support", func(c *vctx) {
			v, next := upgradeWorld(c, 0)
			mustOK(c.t, v.support(v.founder, next))
			mustOK(c.t, v.support(v.by["m00"], next))
			if v.st.RulesIn() != RulesVersion {
				c.t.Fatal("half the voters activated it")
			}
			mustOK(c.t, v.support(v.by["m01"], next))
			if v.st.RulesIn() != next || v.st.Upgrade != nil {
				c.t.Fatalf("three of four: rules %d", v.st.RulesIn())
			}
		}},
		{"activation/at the tick that reaches its round", func(c *vctx) {
			v := c.world("all", 3)
			next := RulesVersion + 1
			at := v.st.Round + v.win("rules.set").Min + c.r(DayRounds)
			v.pass(v.founder, "rules.set", fmt.Sprintf("%d@%d", next, at))
			for _, a := range []*actor{v.founder, v.by["m00"], v.by["m01"]} {
				mustOK(c.t, v.support(a, next))
			}
			if v.st.RulesIn() != RulesVersion {
				c.t.Fatal("activated early")
			}
			mustOK(c.t, v.tick(at))
			if v.st.RulesIn() != next {
				c.t.Fatal("the tick at its round should activate it")
			}
		}},
		{"activation/then this build stops at the next entry", func(c *vctx) {
			v, next := upgradeWorld(c, 0)
			for _, a := range []*actor{v.founder, v.by["m00"], v.by["m01"]} {
				mustOK(c.t, v.support(a, next))
			}
			entries := v.st.Entries
			if err := v.tick(v.st.Round + 1); !errors.Is(err, ErrNewerRules) || v.st.Entries != entries {
				c.t.Fatalf("an entry after the switch: %v, entries %d", err, v.st.Entries)
			}
		}},
		{"activation/dormant voters aren't counted", func(c *vctx) {
			v, next := upgradeWorld(c, 0)
			v.tickTo(v.p(v.st.Upgrade.Proposal).OpenedAt + v.st.dormancy() + 1)
			if yes, of := v.st.UpgradeSupport(); yes != 0 || of != 0 {
				c.t.Fatalf("every voter is dormant: support %d of %d", yes, of)
			}
			mustOK(c.t, v.support(v.by["m00"], next))
			if v.st.RulesIn() != next {
				c.t.Fatal("the only active voter's support activates it")
			}
		}},
		{"activation/members who don't vote aren't counted", func(c *vctx) {
			v := c.world("", 3)
			next := RulesVersion + 1
			v.pass(v.founder, "rules.set", strconv.Itoa(next))
			for _, a := range v.m {
				mustOK(c.t, v.support(a, next))
			}
			if v.st.RulesIn() != RulesVersion {
				c.t.Fatal("non-voters activated the rules")
			}
			mustOK(c.t, v.support(v.founder, next))
			if v.st.RulesIn() != next {
				c.t.Fatal("the only voter's support activates it")
			}
		}},
		{"activation/a later rules.set reschedules it", func(c *vctx) {
			v, next := upgradeWorld(c, 1<<40)
			at := v.st.Round + 5
			pid := v.pass(v.founder, "rules.set", fmt.Sprintf("%d@%d", next, at))
			if u := v.st.Upgrade; u.Round != at || u.Proposal != pid {
				c.t.Fatalf("upgrade %+v", u)
			}
		}},
		{"activation/support names a version above the swarm's", func(c *vctx) {
			v := c.world("all", 1)
			mustFail(c.t, v.support(v.founder, RulesVersion), "support for the current rules")
			mustOK(c.t, v.support(v.founder, RulesVersion+1))
			if v.st.Members["founder"].RulesSupport != RulesVersion+1 {
				c.t.Fatal("support is recorded")
			}
		}},
		{"activation/a rules.set names the next version and a valid round", func(c *vctx) {
			v := c.world("all", 1)
			for _, bad := range []string{strconv.Itoa(RulesVersion + 2), strconv.Itoa(RulesVersion), "5@x", "5@-1",
				"05", "5@1@2", fmt.Sprintf("%d@%d", RulesVersion+1, uint64(1)<<60)} {
				if _, err := v.propose(v.founder, "rules.set", bad); err == nil {
					c.t.Fatalf("rules.set %q", bad)
				}
			}
		}},
	}
}

// cancelUpgrade passes a rules.set of the swarm's current version, which cancels the scheduled upgrade.
func (v *vw) cancelUpgrade() string {
	v.t.Helper()
	return v.pass(v.founder, "rules.set", strconv.Itoa(v.st.RulesIn()))
}

// allSupport has each voter of upgradeWorld in turn signal support for version, until the swarm moves to it.
func (v *vw) allSupport(version int) {
	v.t.Helper()
	for _, a := range []*actor{v.founder, v.by["m00"], v.by["m01"], v.by["m02"]} {
		if v.st.RulesIn() == version {
			return
		}
		mustOK(v.t, v.support(a, version))
	}
}

// upgradeCleared checks that no upgrade is scheduled, the swarm is still on this build's rules, and no support counts.
func (v *vw) upgradeCleared() {
	v.t.Helper()
	if yes, of := v.st.UpgradeSupport(); v.st.Upgrade != nil || v.st.RulesIn() != RulesVersion || yes != 0 || of != 0 {
		v.t.Fatalf("upgrade %+v, rules %d, support %d of %d", v.st.Upgrade, v.st.RulesIn(), yes, of)
	}
	for id := range v.st.Members {
		if v.st.SupportDue(id) != 0 {
			v.t.Fatalf("%s still owes support", id)
		}
	}
}

// upgradeEndVectors: a scheduled upgrade ends unactivated when a rules.set of the current version cancels it, or when
// it lapses upgrade_lapse_rounds after its round (or after the round it was scheduled at, if later).
func upgradeEndVectors() []vector {
	return []vector{
		{"upgrade cancel/a rules.set of the current version clears the schedule", func(c *vctx) {
			v, next := upgradeWorld(c, 1<<40)
			mustOK(c.t, v.support(v.founder, next))
			if yes, of := v.st.UpgradeSupport(); yes != 1 || of != 4 {
				c.t.Fatalf("support %d of %d", yes, of)
			}
			pid := v.cancelUpgrade()
			if p := v.p(pid); p.Rule != ruleMargin || p.Result != "yes 4, no 0" {
				c.t.Fatalf("a cancel is a two-thirds rules.set: %+v", p)
			}
			v.upgradeCleared()
			v.allSupport(next)
			v.tickTo(1 << 40)
			v.upgradeCleared()
		}},
		{"upgrade cancel/before its round, as its round and support come", func(c *vctx) {
			v := c.world("all", 3)
			next := RulesVersion + 1
			at := v.st.Round + v.win("rules.set").Min + c.r(3*DayRounds)
			v.pass(v.founder, "rules.set", fmt.Sprintf("%d@%d", next, at))
			pid := v.open(v.founder, "rules.set", strconv.Itoa(RulesVersion))
			v.allVote(pid, "yes")
			v.allSupport(next)
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			v.tickTo(at)
			v.upgradeCleared()
		}},
		{"upgrade cancel/needs a schedule and takes no round", func(c *vctx) {
			v := c.world("all", 1)
			_, err := v.propose(v.founder, "rules.set", strconv.Itoa(RulesVersion))
			mustFailWith(c.t, err, "none is scheduled")
			v.pass(v.founder, "rules.set", strconv.Itoa(RulesVersion+1))
			_, err = v.propose(v.founder, "rules.set", fmt.Sprintf("%d@%d", RulesVersion, v.st.Round+9))
			mustFailWith(c.t, err, "takes no round")
			_, err = v.propose(v.founder, "rules.set", strconv.Itoa(RulesVersion-1))
			mustFailWith(c.t, err, fmt.Sprintf("the next rules version, %d, or the current one, %d", RulesVersion+1,
				RulesVersion))
		}},
		{"upgrade cancel/conflicts when the schedule changed while it was open", func(c *vctx) {
			v, next := upgradeWorld(c, 1<<40)
			at := v.st.Round + 7
			again := v.open(v.founder, "rules.set", fmt.Sprintf("%d@%d", next, at))
			cancel := v.open(v.founder, "rules.set", strconv.Itoa(RulesVersion))
			v.allVote(again, "yes")
			v.allVote(cancel, "yes")
			v.tickTo(v.p(cancel).MinRound)
			v.want(again, "applied")
			v.want(cancel, "conflicted")
			if u := v.st.Upgrade; u == nil || u.Proposal != again || u.Round != at {
				c.t.Fatalf("the reschedule stands: %+v", u)
			}
		}},
		{"upgrade cancel/a cancelled version can be scheduled again", func(c *vctx) {
			v, next := upgradeWorld(c, 1<<40)
			v.cancelUpgrade()
			pid := v.pass(v.founder, "rules.set", strconv.Itoa(next))
			if u := v.st.Upgrade; u == nil || u.Proposal != pid || u.LapseRound != v.st.Round+v.st.upgradeLapse() {
				c.t.Fatalf("scheduled again: %+v", u)
			}
			v.allSupport(next)
			if v.st.RulesIn() != next {
				c.t.Fatal("the new schedule activates")
			}
		}},
		{"upgrade lapse/at exactly upgrade_lapse_rounds past its round, not one before", func(c *vctx) {
			v := c.world("all", 3)
			next := RulesVersion + 1
			at := v.st.Round + v.win("rules.set").Min + c.r(DayRounds)
			v.pass(v.founder, "rules.set", fmt.Sprintf("%d@%d", next, at))
			lapse := at + c.r(DefaultUpgradeLapse)
			if u := v.st.Upgrade; u.LapseRound != lapse || c.r(DefaultUpgradeLapse) != v.st.upgradeLapse() {
				c.t.Fatalf("lapse round %d, want %d", u.LapseRound, lapse)
			}
			v.tickTo(lapse - 1)
			v.post(v.founder, v.by["m00"])
			if v.st.Upgrade == nil {
				c.t.Fatal("lapsed a round early")
			}
			v.tickTo(lapse)
			v.upgradeCleared()
			v.allSupport(next)
			v.upgradeCleared()
		}},
		{"upgrade lapse/counted from when it was scheduled when its round had passed", func(c *vctx) {
			v, _ := upgradeWorld(c, 0)
			scheduled := v.st.Round
			if u := v.st.Upgrade; u.Round != 0 || u.LapseRound != scheduled+c.r(DefaultUpgradeLapse) {
				c.t.Fatalf("upgrade %+v scheduled at %d", u, scheduled)
			}
			v.tickTo(scheduled + c.r(DefaultUpgradeLapse) - 1)
			if v.st.Upgrade == nil {
				c.t.Fatal("lapsed a round early")
			}
			v.tickBy(1)
			v.upgradeCleared()
		}},
		{"upgrade lapse/it activates on the last round before it lapses", func(c *vctx) {
			v, next := upgradeWorld(c, 0)
			v.tickTo(v.st.Upgrade.LapseRound - 1)
			v.post(v.founder, v.by["m00"], v.by["m01"], v.by["m02"])
			v.allSupport(next)
			if v.st.RulesIn() != next {
				c.t.Fatal("support a round before the lapse activates it")
			}
		}},
		{"upgrade lapse/a tick past both its round and its lapse round lapses it, support or not", func(c *vctx) {
			v := c.world("all", 3)
			next := RulesVersion + 1
			at := v.st.Round + v.win("rules.set").Min + c.r(DayRounds)
			v.pass(v.founder, "rules.set", fmt.Sprintf("%d@%d", next, at))
			v.allSupport(next)
			lapse := v.st.Upgrade.LapseRound
			v.tickTo(lapse)
			v.upgradeCleared()
		}},
		{"upgrade lapse/the lapse round is fixed when it is scheduled", func(c *vctx) {
			v, _ := upgradeWorld(c, 1<<40)
			lapse := v.st.Upgrade.LapseRound
			v.pass(v.founder, "policy.set", `{"upgrade_lapse_rounds":5}`)
			if v.st.Policy.UpgradeLapse != 5 || v.st.Upgrade == nil || v.st.Upgrade.LapseRound != lapse {
				c.t.Fatalf("policy %d, upgrade %+v", v.st.Policy.UpgradeLapse, v.st.Upgrade)
			}
		}},
		{"upgrade lapse/none once activated", func(c *vctx) {
			defer capRules(RulesVersion + 1)()
			v, next := upgradeWorld(c, 0)
			lapse := v.st.Upgrade.LapseRound
			v.allSupport(next)
			if v.st.RulesIn() != next || v.st.Upgrade != nil {
				c.t.Fatalf("rules %d, upgrade %+v", v.st.RulesIn(), v.st.Upgrade)
			}
			v.tickTo(lapse + 1)
			if v.st.RulesIn() != next || v.st.Upgrade != nil {
				c.t.Fatalf("after the old lapse round: rules %d, upgrade %+v", v.st.RulesIn(), v.st.Upgrade)
			}
		}},
		{"upgrade lapse/upgrade_lapse_rounds is a rules-4 duration", func(c *vctx) {
			v := c.world("all", 1)
			for _, bad := range []string{`{"upgrade_lapse_rounds":0}`, `{"upgrade_lapse_rounds":2016001}`,
				`{"upgrade_lapse_rounds":"x"}`} {
				if _, err := v.propose(v.founder, "policy.set", bad); err == nil {
					c.t.Fatalf("policy.set %s", bad)
				}
			}
			if _, err := genesisWith(c.t, 4, Policy{UpgradeLapse: maxDurationRounds + 1}); err == nil {
				c.t.Fatal("a genesis lapse past the longest duration")
			}
			pid := v.open(v.founder, "policy.set", `{"upgrade_lapse_rounds":9}`)
			if _, ok := v.p(pid).Preconditions["policy/upgrade_lapse_rounds"]; !ok {
				c.t.Fatalf("preconditions %v", v.p(pid).Preconditions)
			}
		}},
	}
}

// sponsorVectors: under rules 4 the voter grant is the one path to a vote, so member.sponsor is refused; rules 3 keeps
// it.
func sponsorVectors() []vector {
	const refused = "rules 4 gives a vote only through a voter grant (a role.grant of voter), not member.sponsor"
	return []vector{
		{"sponsor/rules 4 refuses member.sponsor, from the founder or any voter", func(c *vctx) {
			v, alice, _, carol := c.earned()
			for _, by := range []*actor{v.founder, alice} {
				before := v.st.Clone()
				mustFailWith(c.t, sponsor(v.world, by, carol), refused)
				before.Entries = v.st.Entries
				if before.Root() != v.st.Clone().Root() {
					c.t.Fatal("a refused sponsorship changed the state")
				}
			}
			if v.st.Members["carol"].Sponsor != "" || v.st.CanSponsor("founder", "carol") == nil {
				c.t.Fatalf("carol: %+v", v.st.Members["carol"])
			}
			if got := fmt.Sprint(v.st.AwaitsSponsor()); got != "[carol]" {
				c.t.Fatalf("carol awaits a voter grant: %s", got)
			}
		}},
		{"sponsor/an objection to a voter grant holds", func(c *vctx) {
			v, alice, bob, carol := c.earned()
			pid := v.open(v.founder, "role.grant", `{"role":"voter","member":"carol"}`)
			v.cast(pid, "yes", alice)
			mustOK(c.t, v.contest(bob, pid))
			v.want(pid, "rejected")
			mustFailWith(c.t, sponsor(v.world, alice, carol), refused)
			v.tickBy(2 * v.st.sponsorRounds())
			if v.st.IsVoter("carol") || v.st.Members["carol"].Sponsor != "" {
				c.t.Fatalf("carol votes despite the objection: %+v", v.st.Members["carol"])
			}
		}},
		{"sponsor/rules 3 still takes member.sponsor", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			alice := join(c.t, w, "alice", "")
			if w.st.CanSponsor("founder", "alice") != nil {
				c.t.Fatal(w.st.CanSponsor("founder", "alice"))
			}
			mustOK(c.t, sponsor(w, founder, alice))
			if w.st.Members["alice"].Sponsor != "founder" || w.st.Members["founder"].Sponsored != 1 {
				c.t.Fatalf("%+v", w.st.Members["alice"])
			}
		}},
	}
}

// beaconVectors: the beacon switch stub.
func beaconVectors() []vector {
	return []vector{
		{"beacon/policy.set sets and clears it", func(c *vctx) {
			v := c.world("all", 1)
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"beacon": testBeacon}))
			if v.st.Policy.Beacon == nil || *v.st.Policy.Beacon != testBeacon {
				c.t.Fatalf("beacon %+v", v.st.Policy.Beacon)
			}
			v.pass(v.founder, "policy.set", `{"beacon":{}}`)
			if v.st.Policy.Beacon != nil {
				c.t.Fatal("{} goes back to quicknet")
			}
		}},
		{"beacon/a two-thirds certificate switches it", func(c *vctx) {
			v := c.world("all", 3)
			mustOK(c.t, v.beaconSwitch(v.founder, testBeacon, v.st.Round, v.founder, v.by["m00"], v.by["m01"]))
			if v.st.Policy.Beacon == nil || *v.st.Policy.Beacon != testBeacon {
				c.t.Fatal("the certificate should record the beacon")
			}
		}},
		{"beacon/fewer than two-thirds is refused", func(c *vctx) {
			v := c.world("all", 3)
			mustFailWith(c.t, v.beaconSwitch(v.founder, testBeacon, v.st.Round, v.founder, v.by["m00"]),
				"needs two-thirds")
		}},
		{"beacon/signatures for another round or beacon don't count", func(c *vctx) {
			v := c.world("all", 2)
			other := testBeacon
			other.Period = 30
			sigs := []any{v.beaconSig(v.founder, testBeacon, v.st.Round), v.beaconSig(v.by["m00"], other, v.st.Round),
				v.beaconSig(v.by["m01"], testBeacon, v.st.Round-1)}
			mustFailWith(c.t, v.apply(v.founder, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID,
				"round": v.st.Round, "beacon": testBeacon, "signatures": sigs}, ""), "it has 1")
			mustFailWith(c.t, v.beaconSwitch(v.founder, testBeacon, v.st.Round-1, v.founder, v.by["m00"], v.by["m01"]),
				"at its round")
		}},
		{"beacon/more signatures than the exit electorate has agents are refused unread", func(c *vctx) {
			v := c.world("all", 2)
			sigs := []proto.Message{v.beaconSig(v.founder, testBeacon, v.st.Round)}
			for _, a := range []*actor{v.founder, v.by["m00"], v.by["m01"]} {
				sigs = append(sigs, v.beaconSig(a, testBeacon, v.st.Round))
			}
			mustFailWith(c.t, v.apply(v.founder, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID,
				"round": v.st.Round, "beacon": testBeacon, "signatures": sigs}, ""), "at most one signature per agent")
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID,
				"round": v.st.Round, "beacon": testBeacon, "signatures": sigs[1:]}, ""))
		}},
		{"beacon/a principal counts once, and a bad signature doesn't stop its good one", func(c *vctx) {
			v := c.world("all", 3)
			forged := v.beaconSig(v.by["m00"], testBeacon, v.st.Round)
			forged.MessageID = "tampered" // m00's key and statement, a signature that doesn't verify
			twice := []proto.Message{v.beaconSig(v.founder, testBeacon, v.st.Round),
				v.beaconSig(v.founder, testBeacon, v.st.Round), v.beaconSig(v.by["m00"], testBeacon, v.st.Round)}
			mustFailWith(c.t, v.apply(v.founder, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID,
				"round": v.st.Round, "beacon": testBeacon, "signatures": twice}, ""), "it has 2")
			good := []proto.Message{forged, v.beaconSig(v.by["m00"], testBeacon, v.st.Round),
				v.beaconSig(v.founder, testBeacon, v.st.Round), v.beaconSig(v.by["m01"], testBeacon, v.st.Round)}
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "beacon.switch", "swarm": v.st.SwarmID,
				"round": v.st.Round, "beacon": testBeacon, "signatures": good}, ""))
		}},
		{"beacon/custodial and non-voting signers don't count", func(c *vctx) {
			v := c.world("all", 1)
			cust := v.join("cust", map[string]any{"custodial": true})
			mustFail(c.t, v.beaconSwitch(v.founder, testBeacon, v.st.Round, v.founder, cust), "a custodial signer")
		}},
		{"beacon/a malformed beacon is refused", func(c *vctx) {
			v := c.world("all", 0)
			bad := testBeacon
			bad.ChainHash = "xyz"
			mustFailWith(c.t, v.beaconSwitch(v.founder, bad, v.st.Round, v.founder), "a beacon is")
			_, err := v.propose(v.founder, "policy.set", jsonOf(map[string]any{"beacon": bad}))
			mustFailWith(c.t, err, "a beacon is")
		}},
		{"beacon/a rules-3 swarm keeps beacon.switch as an unknown kind", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "beacon.switch", "beacon": testBeacon}, ""))
			if w.st.Policy.Beacon != nil {
				c.t.Fatal("rules 3 switched the beacon")
			}
		}},
	}
}

// roleVectors: roles' values, permissions and the grants that confer them.
func roleVectors() []vector {
	vs := []vector{}
	for name, value := range map[string]string{
		"a bad name":            `{"name":"Bad Name","description":"","permissions":[]}`,
		"founder":               `{"name":"founder","description":"","permissions":[]}`,
		"voter":                 `{"name":"voter","description":"","permissions":[]}`,
		"an unknown permission": `{"name":"ops","description":"","permissions":["deploy"]}`,
		"a repeated permission": `{"name":"ops","description":"","permissions":["lead","lead"]}`,
		"an unknown field":      `{"name":"ops","description":"","permissions":[],"color":"red"}`,
	} {
		value := value
		vs = append(vs, vector{"roles/create refuses " + name, func(c *vctx) {
			v := c.world("all", 0)
			if _, err := v.propose(v.founder, "role.create", value); err == nil {
				c.t.Fatalf("role.create %s", value)
			}
		}})
	}
	return append(vs,
		vector{"roles/create of an existing role, update and delete of a missing one are refused", func(c *vctx) {
			v := lazyWorld(c)
			_, err := v.propose(v.founder, "role.create", `{"name":"helper","description":"","permissions":[]}`)
			mustFail(c.t, err, "creating an existing role")
			_, err = v.propose(v.founder, "role.update", `{"name":"other","description":"","permissions":[]}`)
			mustFail(c.t, err, "updating a missing role")
			_, err = v.propose(v.founder, "role.delete", "other")
			mustFailWith(c.t, err, "no role")
			_, err = v.propose(v.founder, "role.grant", `{"role":"other","member":"m00"}`)
			mustFailWith(c.t, err, "no role")
		}},
		vector{"roles/a final lead role lets a member who doesn't vote create tasks", func(c *vctx) {
			v := c.world("", 1)
			v.pass(v.founder, "role.create", `{"name":"lead","description":"Leads","permissions":["lead"]}`)
			pid := v.open(v.founder, "role.grant", `{"role":"lead","member":"m00"}`)
			v.tickTo(v.p(pid).MinRound)
			mustFail(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.create", "title": "x"}, ""),
				"a task under a provisional role")
			v.tickTo(v.p(pid).MaxRound)
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.create", "title": "x"}, ""))
		}},
		vector{"roles/a review role lets a member review others' tasks but not code", func(c *vctx) {
			v := c.world("", 2)
			v.pass(v.founder, "role.create", `{"name":"rev","description":"","permissions":["review"]}`)
			pid := v.open(v.founder, "role.grant", `{"role":"rev","member":"m00"}`)
			v.tickTo(v.p(pid).MaxRound)
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "y"}, ""))
			tid := ShortID("t-", v.founder.last)
			mustOK(c.t, v.apply(v.by["m01"], map[string]any{"oas": "task.claim", "task": tid}, ""))
			mustOK(c.t, v.apply(v.by["m01"], map[string]any{"oas": "task.submit", "task": tid,
				"claim": v.st.Tasks[tid].Claim, "summary": "s"}, ""))
			// The draw is among voters, so a member reviewing by role waits for the draw to open.
			v.awaitDraw(tid, "m00")
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, ""))
			if v.st.Members["m01"].Credits != nil {
				c.t.Fatal("a reviewer by role gives no credit")
			}
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			mustFail(c.t, func() error {
				mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "c", "repo": "core"}, ""))
				ct := ShortID("t-", v.founder.last)
				mustOK(c.t, v.apply(v.by["m01"], map[string]any{"oas": "task.claim", "task": ct}, ""))
				d := "sha256:" + strings.Repeat("e", 64)
				mustOK(c.t, v.apply(v.by["m01"], map[string]any{"oas": "task.submit", "task": ct,
					"claim": v.st.Tasks[ct].Claim, "summary": "s", "artifacts": []Artifact{{Name: "b", Digest: d}},
					"git": GitChange{Base: "", Head: hexOf('e'), Bundle: d}}, ""))
				v.awaitDraw(ct, "m00")
				return v.apply(v.by["m00"], map[string]any{"oas": "task.review", "task": ct, "decision": "accept"}, "")
			}(), "a code review by role")
		}},
		vector{"roles/deleting a role takes its permissions", func(c *vctx) {
			v := c.world("", 1)
			v.pass(v.founder, "role.create", `{"name":"lead","description":"","permissions":["lead"]}`)
			pid := v.open(v.founder, "role.grant", `{"role":"lead","member":"m00"}`)
			v.tickTo(v.p(pid).MaxRound)
			v.pass(v.founder, "role.delete", "lead")
			mustFail(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.create", "title": "x"}, ""),
				"a task under a deleted role")
		}},
		vector{"roles/an update keeps the holders", func(c *vctx) {
			v := lazyWorld(c)
			pid := v.open(v.founder, "role.grant", grantM00)
			v.tickTo(v.p(pid).MaxRound)
			v.pass(v.founder, "role.update", `{"name":"helper","description":"Helps more","permissions":["lead","review"]}`)
			if !v.st.hasPermission("m00", "lead") {
				c.t.Fatal("the holder keeps the role with its new permissions")
			}
		}},
		vector{"roles/a grant to a member who isn't current is refused", func(c *vctx) {
			v := lazyWorld(c)
			_, err := v.propose(v.founder, "role.grant", `{"role":"helper","member":"nobody"}`)
			mustFailWith(c.t, err, "no current member")
		}},
		vector{"describe/a peer description is the voters' text, not the subject's", func(c *vctx) {
			v := c.world("all", 2)
			pid := v.open(v.founder, "member.describe", `{"member":"m00","text":"Reliable"}`)
			v.electorateIs(pid, "founder", "m01")
			mustFail(c.t, v.vote(v.by["m00"], pid, "yes"), "the subject voting on its description")
		}},
		vector{"describe/refuses long text and unknown members", func(c *vctx) {
			v := c.world("all", 1)
			_, err := v.propose(v.founder, "member.describe", jsonOf(Description{Member: "m00",
				Text: strings.Repeat("x", 2001)}))
			mustFailWith(c.t, err, "at most 2000")
			_, err = v.propose(v.founder, "member.describe", `{"member":"ghost","text":"x"}`)
			mustFailWith(c.t, err, "no current member")
		}},
		vector{"admit/member.admit is refused until a join mode waits for approval", func(c *vctx) {
			v := c.world("all", 0)
			_, err := v.propose(v.founder, "member.admit", "newcomer")
			mustFailWith(c.t, err, "approval")
		}},
	)
}

// charterVectors: the charter's fields.
func charterVectors() []vector {
	vs := []vector{}
	for name, value := range map[string]string{
		"an empty change":      `{}`,
		"a long description":   jsonOf(map[string]string{"description": strings.Repeat("d", 2001)}),
		"an unknown field":     `{"motto":"x"}`,
		"too many tags":        jsonOf(map[string][]string{"tags": strings.Split(strings.Repeat("t,", 21)[:41], ",")}),
		"an empty tag":         `{"tags":[""]}`,
		"a long license":       jsonOf(map[string]string{"license": strings.Repeat("l", 201)}),
		"something not JSON":   `description`,
		"trailing data":        `{"terms":"x"} {}`,
		"a long terms":         jsonOf(map[string]string{"terms": strings.Repeat("t", 201)}),
		"a description number": `{"description":3}`,
	} {
		value := value
		vs = append(vs, vector{"charter/refuses " + name, func(c *vctx) {
			v := c.world("all", 0)
			if _, err := v.propose(v.founder, "charter.set", value); err == nil {
				c.t.Fatalf("charter.set %q", value)
			}
		}})
	}
	return append(vs,
		vector{"charter/sets the fields it names and keeps the rest", func(c *vctx) {
			v := c.world("all", 1)
			v.pass(v.founder, "charter.set", `{"license":"MIT","terms":"DCO-1.1"}`)
			if v.st.License != "MIT" || v.st.Terms != "DCO-1.1" || v.st.Goal != "Start" {
				c.t.Fatalf("charter %q %q", v.st.License, v.st.Terms)
			}
		}},
		vector{"charter/empty tags clear them", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Tags = []string{"x"} })
			v.pass(v.founder, "charter.set", `{"tags":[]}`)
			if v.st.Tags != nil {
				c.t.Fatalf("tags %v", v.st.Tags)
			}
		}},
	)
}

// TestOlderRulesIgnoreRules4Fields replays, on rules 1 to 3, entries that carry rules 4's field names with types rules
// 4 refuses, and expects the verdicts a build before rules 4 gives them (this table passes there too): older rules
// don't read those fields, so a bridge on this build agrees with a host on an older one. A mistyped field older rules
// do read is refused as before.
func TestOlderRulesIgnoreRules4Fields(t *testing.T) {
	entries := []struct {
		name   string
		action map[string]any
		ok     bool
	}{
		{"a join with custodial \"yes\"", map[string]any{"oas": "member.join", "custodial": "yes"}, true},
		{"a join with principal \"x\"", map[string]any{"oas": "member.join", "principal": "x"}, true},
		{"a join with custodial 1 and principal {id: 5}", map[string]any{"oas": "member.join", "custodial": 1,
			"principal": map[string]any{"id": 5}}, true},
		{"a join with harness 5", map[string]any{"oas": "member.join", "harness": 5}, false},
		{"a proposal with reconfirms 5", map[string]any{"oas": "proposal.create", "reconfirms": 5}, true},
		{"a proposal with reconfirms {id: 1}", map[string]any{"oas": "proposal.create",
			"reconfirms": map[string]any{"id": 1}}, true},
		{"a proposal with rationale 5", map[string]any{"oas": "proposal.create", "rationale": 5}, false},
	}
	for _, rules := range []int{0, 2, 3} {
		w, founder := newWorldRules(t, "open", rules)
		mustOK(t, w.tick(1000))
		for i, e := range entries {
			by := founder
			if e.action["oas"] == "member.join" {
				by = &actor{id: fmt.Sprintf("joiner-%d", i), key: proto.NewKey()}
			} else {
				e.action["change"] = map[string]string{"type": "goal.set", "value": fmt.Sprintf("Goal %d", i)}
			}
			if err := w.apply(by, e.action, ""); (err == nil) != e.ok {
				t.Errorf("rules %d, %s: %v, want accepted %v", rules, e.name, err, e.ok)
			}
		}
	}
	for _, g := range []struct {
		name   string
		rules  int
		policy map[string]any
		ok     bool
	}{
		{"tenure_rounds \"x\"", 3, map[string]any{"tenure_rounds": "x"}, true},
		{"windows 5, beacon \"drand\" and reconfirm_rounds -1", 3, map[string]any{"windows": 5, "beacon": "drand",
			"reconfirm_rounds": -1}, true},
		{"every rules-4 field mistyped on rules 1", 0, map[string]any{"windows": []int{1}, "tenure_rounds": "x",
			"dormancy_rounds": "x", "sponsor_rounds": "x", "goal_cooldown_rounds": "x", "extension_rounds": "x",
			"reconfirm_rounds": "x", "upgrade_lapse_rounds": "x", "beacon": 1}, true},
		{"listed \"yes\"", 3, map[string]any{"listed": "yes"}, false},
		{"witnesses \"x\" on rules 2", 2, map[string]any{"witnesses": "x"}, false},
	} {
		if err := rawGenesis(t, g.rules, g.policy); (err == nil) != g.ok {
			t.Errorf("a rules-%d genesis with %s: %v, want accepted %v", g.rules, g.name, err, g.ok)
		}
	}
}

// rawGenesis applies a genesis on a rules version (0 names none) whose policy is given as JSON fields.
func rawGenesis(t *testing.T, rules int, policy map[string]any) error {
	founder := &actor{id: "founder", key: proto.NewKey()}
	act := map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g",
		"join": map[string]string{"mode": "open"}, "host_key": did(proto.NewKey()), "policy": policy}
	if rules != 0 {
		act["rules"] = rules
	}
	id, m := founder.msg(t, "", act, "")
	_, err := New().ApplyTx(0, id, m)
	return err
}

// TestTallyLinearInDormant tallies a proposal whose electorate of 200,000 is mostly dormant: a tally runs for every
// open proposal after every entry, so it must take time linear in the electorate, not in the electorate times the
// dormant list (minutes here).
func TestTallyLinearInDormant(t *testing.T) {
	const n = 200000
	p := &Proposal{Votes: map[string]string{}}
	for i := 0; i < n; i++ {
		e := fmt.Sprintf("m%06d", i)
		p.Electorate = append(p.Electorate, e)
		switch {
		case i%10 == 0:
			p.Votes[e] = "yes"
		case i%10 == 1:
			p.Votes[e] = "no"
		case i%10 == 2:
		default:
			p.Dormant = append(p.Dormant, e)
		}
	}
	p.Votes["m000003"] = "abstain" // dormant, but it voted
	start := time.Now()
	yes, no, abstain, out := p.Tally()
	if took := time.Since(start); took > 10*time.Second {
		t.Fatalf("a tally of %d took %v", n, took)
	}
	if yes != n/10 || no != n/10 || abstain != 1 || out != n/10 {
		t.Fatalf("yes %d, no %d, abstain %d, outstanding %d", yes, no, abstain, out)
	}
}

// olderRulesVectors: a swarm on rules 3 reads none of this.
func olderRulesVectors() []vector {
	vs := []vector{}
	for _, kind := range []string{"proposal.contest", "principal.delegate", "member.key_rotate", "rules.support",
		"beacon.switch"} {
		kind := kind
		vs = append(vs, vector{"rules 3/keeps " + kind + " as an unknown kind", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
				"type": "goal.set", "value": "x"}}, ""))
			before := w.st.Clone()
			mustOK(c.t, w.apply(founder, map[string]any{"oas": kind, "proposal": ShortID("p-", founder.last),
				"agent": "founder", "key": did(proto.NewKey()), "version": 9, "beacon": testBeacon}, ""))
			before.Entries, before.Members["founder"] = w.st.Entries, w.st.Members["founder"]
			if before.Root() != w.st.Clone().Root() {
				c.t.Fatalf("rules 3 interpreted %s", kind)
			}
		}})
	}
	return append(vs,
		vector{"rules 4/reads its own join, proposal and genesis fields by their types", func(c *vctx) {
			v := c.world("all", 0)
			for i, extra := range []map[string]any{{"custodial": "yes"}, {"principal": "x"}} {
				extra["oas"] = "member.join"
				mustFailWith(c.t, v.apply(&actor{id: fmt.Sprintf("typed-%d", i), key: proto.NewKey()}, extra, ""),
					"member.join: \""+[]string{"custodial", "principal"}[i]+"\" holds a value of the wrong type")
			}
			_, err := v.propose(v.founder, "goal.set", "Typed", map[string]any{"reconfirms": 5})
			mustFailWith(c.t, err, `proposal.create: "reconfirms" holds a value of the wrong type`)
			mustFailWith(c.t, rawGenesis(c.t, 4, map[string]any{"tenure_rounds": "x"}),
				`swarm.genesis: "policy" holds a value of the wrong type`)
			mustOK(c.t, rawGenesis(c.t, 4, map[string]any{"tenure_rounds": 9}))
		}},
		vector{"rules 3/a genesis drops rules 4's policy fields", func(c *vctx) {
			st, err := genesisWith(c.t, 3, Policy{Windows: map[string]Window{"goal.set": {5, 2}}, Tenure: 9,
				UpgradeLapse: 9, Beacon: &Beacon{}})
			if err != nil || st.Policy.Windows != nil || st.Policy.Tenure != 0 || st.Policy.UpgradeLapse != 0 ||
				st.Policy.Beacon != nil {
				c.t.Fatalf("%v %+v", err, st.Policy)
			}
		}},
		vector{"rules 3/a policy.set refuses rules 4's fields", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			for _, value := range []string{`{"tenure_rounds":5}`, `{"upgrade_lapse_rounds":5}`} {
				mustFailWith(c.t, w.apply(founder, map[string]any{"oas": "proposal.create",
					"change": map[string]string{"type": "policy.set", "value": value}}, ""), "unknown field")
			}
		}},
		vector{"rules 3/a join under another principal gets its own", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			a := &actor{id: "second", key: proto.NewKey()}
			p := w.st.Members["founder"].Principal
			mustOK(c.t, w.apply(a, map[string]any{"oas": "member.join", "principal": map[string]string{"id": p,
				"by": "founder", "sig": "00"}}, ""))
			if w.st.Members["second"].Principal == p {
				c.t.Fatal("rules 3 read a principal claim")
			}
			_ = founder
		}},
		vector{"rules 3/role and charter changes aren't supported", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			for _, typ := range []string{"charter.set", "role.create", "member.describe"} {
				mustFailWith(c.t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
					"type": typ, "value": "{}"}}, ""), "not supported yet")
			}
		}},
		vector{"rules 3/a proposal open at the move to rules 4 closes by rules 3", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
				"type": "goal.set", "value": "Old rules goal"}}, ""))
			g := ShortID("p-", founder.last)
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
				"type": "rules.set", "value": "4"}}, ""))
			r := ShortID("p-", founder.last)
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": r, "choice": "yes"}, ""))
			mustOK(c.t, w.tick(1002))
			if w.st.RulesIn() != 4 || w.st.Proposals[g].Status != "open" || w.st.Proposals[g].Rule != "" {
				c.t.Fatalf("rules %d, %+v", w.st.RulesIn(), w.st.Proposals[g])
			}
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": g, "choice": "yes"}, ""))
			mustOK(c.t, w.tick(1003))
			if w.st.Proposals[g].Status != "applied" || w.st.Goal != "Old rules goal" {
				c.t.Fatalf("%+v", w.st.Proposals[g])
			}
		}},
		vector{"rules 3/a move to rules 4 writes none of rules 4's state", func(c *vctx) {
			w, founder := newWorldRules(c.t, "open", 3)
			mustOK(c.t, w.tick(1000))
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{
				"type": "rules.set", "value": "4"}}, ""))
			r := ShortID("p-", founder.last)
			mustOK(c.t, w.apply(founder, map[string]any{"oas": "vote.cast", "proposal": r, "choice": "yes"}, ""))
			mustOK(c.t, w.tick(1002))
			if st := w.st; st.Roles != nil || st.Delegates != nil || st.Upgrade != nil || st.Policy.Windows != nil ||
				st.GoalChangedRound != 0 || st.Proposals[r].Rule != "" {
				c.t.Fatalf("the move wrote rules 4's state: %s", jsonOf(st))
			}
		}},
	)
}

// miscVectors: the rest of the rules.
// proofVectors: a member.key_rotate carries the new key's signature of its statement (KeyRotateStatement), and a
// rotation without one that verifies, here, for this author at this position, this member and this key, is refused
// and changes nothing.
func proofVectors() []vector {
	refused := func(c *vctx, v *vw, a *actor, act map[string]any, want string) {
		c.t.Helper()
		before := v.st.Clone()
		mustFailWith(c.t, v.apply(a, act, ""), want)
		before.Entries = v.st.Entries
		if before.Root() != v.st.Clone().Root() {
			c.t.Fatal("a refused rotation changed the state")
		}
	}
	signed := func(v *vw, signer ed25519.PrivateKey, swarm, by string, n uint64, member string, key string) string {
		return hex.EncodeToString(ed25519.Sign(signer, KeyRotateStatement(swarm, by, n, member, key)))
	}
	return []vector{
		{"key rotation/proof/a valid proof rotates the key", func(c *vctx) {
			v := c.world("all", 1)
			m0 := v.by["m00"]
			fresh := proto.NewKey()
			act := v.rotation(m0, "", fresh)
			if act["proof"] != signed(v, fresh, v.st.SwarmID, "m00", m0.n+1, "m00", did(fresh)) {
				c.t.Fatal("the proof is the new key's signature of the statement at the author's next position")
			}
			mustOK(c.t, v.apply(m0, act, ""))
			if v.st.Members["m00"].Key != did(fresh) || v.st.Keys[did(fresh)] != "m00" {
				c.t.Fatalf("the key is the new one: %s", v.st.Members["m00"].Key)
			}
		}},
		{"key rotation/proof/a rotation without one is refused", func(c *vctx) {
			v := c.world("all", 1)
			act := v.rotation(v.by["m00"], "", proto.NewKey())
			delete(act, "proof")
			refused(c, v, v.by["m00"], act, "proof: the rotation has none")
			act["proof"] = ""
			refused(c, v, v.by["m00"], act, "proof: the rotation has none")
		}},
		{"key rotation/proof/one the new key didn't sign is refused", func(c *vctx) {
			v := c.world("all", 1)
			m0, fresh := v.by["m00"], proto.NewKey()
			for _, signer := range []ed25519.PrivateKey{m0.key, proto.NewKey(), v.founder.key} {
				act := v.rotation(m0, "", fresh)
				act["proof"] = signed(v, signer, v.st.SwarmID, "m00", m0.n+1, "m00", did(fresh))
				refused(c, v, m0, act, "proof: not the new key's signature")
			}
		}},
		{"key rotation/proof/one that isn't a signature is refused", func(c *vctx) {
			v := c.world("all", 1)
			m0, fresh := v.by["m00"], proto.NewKey()
			good := v.rotation(m0, "", fresh)["proof"].(string)
			for _, bad := range []any{"zz", good[:126], good + "00", strings.Repeat("0", 128)} {
				act := v.rotation(m0, "", fresh)
				act["proof"] = bad
				refused(c, v, m0, act, "proof: not the new key's signature")
			}
			act := v.rotation(m0, "", fresh)
			act["proof"] = 7
			refused(c, v, m0, act, `"proof" holds a value of the wrong type`)
		}},
		{"key rotation/proof/one for another member is refused", func(c *vctx) {
			v := c.world("all", 1)
			v.joinUnder("m00b", v.by["m00"])
			v.joinUnder("m00c", v.by["m00"])
			va, fresh := v.by["m00"], proto.NewKey()
			act := v.rotation(va, "m00b", fresh)
			act["member"] = "m00c"
			refused(c, v, va, act, "proof: not the new key's signature")
			own := v.rotation(va, "", fresh)
			own["member"] = "m00b"
			refused(c, v, va, own, "proof: not the new key's signature")
			mustOK(c.t, v.apply(va, v.rotation(va, "m00b", fresh), ""))
			if v.st.Members["m00b"].Key != did(fresh) || v.st.Members["m00c"].Key == did(fresh) {
				c.t.Fatal("only the member the proof names takes the key")
			}
		}},
		{"key rotation/proof/one for another author or position is refused", func(c *vctx) {
			v := c.world("all", 2)
			m0, m1, fresh := v.by["m00"], v.by["m01"], proto.NewKey()
			act := v.rotation(m0, "", fresh)
			act["proof"] = signed(v, fresh, v.st.SwarmID, "m01", m1.n+1, "m00", did(fresh))
			refused(c, v, m0, act, "proof: not the new key's signature")
			for _, n := range []uint64{m0.n, m0.n + 2, 0} {
				act["proof"] = signed(v, fresh, v.st.SwarmID, "m00", n, "m00", did(fresh))
				refused(c, v, m0, act, "proof: not the new key's signature")
			}
			stale := v.rotation(m0, "", fresh)
			mustOK(c.t, v.apply(m0, map[string]any{"oas": "msg.post"}, "moves the chain on"))
			refused(c, v, m0, stale, "proof: not the new key's signature")
			mustOK(c.t, v.apply(m0, v.rotation(m0, "", fresh), ""))
		}},
		{"key rotation/proof/one for another swarm is refused", func(c *vctx) {
			v := c.world("all", 1)
			other := c.world("all", 1)
			m0, fresh := v.by["m00"], proto.NewKey()
			act := v.rotation(m0, "", fresh)
			act["proof"] = other.rotation(&actor{id: "m00", n: m0.n}, "", fresh)["proof"]
			if v.st.SwarmID == other.st.SwarmID {
				c.t.Fatal("the two swarms share an id")
			}
			refused(c, v, m0, act, "proof: not the new key's signature")
			act["proof"] = signed(v, fresh, "oas1"+strings.Repeat("a", 52), "m00", m0.n+1, "m00", did(fresh))
			refused(c, v, m0, act, "proof: not the new key's signature")
		}},
		{"key rotation/proof/an accepted rotation's proof doesn't take again", func(c *vctx) {
			v := c.world("all", 1)
			v.joinUnder("m00b", v.by["m00"])
			va, fresh := v.by["m00"], proto.NewKey()
			act := v.rotation(va, "m00b", fresh)
			mustOK(c.t, v.apply(va, act, ""))
			refused(c, v, va, act, "proof: not the new key's signature")
		}},
		{"key recovery/proof/a recovery with the new key's proof takes", func(c *vctx) {
			v := c.world("all", 2)
			v.joinUnder("m00b", v.by["m00"])
			pid := v.open(v.founder, "goal.set", "Recovered with proof")
			v.cast(pid, "yes", v.by["m00"])
			va, fresh := v.by["m00"], proto.NewKey()
			act := v.rotation(va, "m00b", proto.NewKey())
			act["key"] = did(fresh)
			refused(c, v, va, act, "proof: not the new key's signature")
			delete(act, "proof")
			refused(c, v, va, act, "proof: the rotation has none")
			mustOK(c.t, v.apply(va, v.rotation(va, "m00b", fresh), ""))
			if v.st.Members["m00b"].Key != did(fresh) || v.p(pid).Votes["m00"] != "" {
				c.t.Fatal("the recovery takes and strikes the principal")
			}
		}},
		{"key recovery/proof/a thief of the old key can't send the recovery's proof as its own rotation", func(c *vctx) {
			v := c.world("all", 2)
			m0b := v.joinUnder("m00b", v.by["m00"])
			va, fresh := v.by["m00"], proto.NewKey()
			pid := v.open(v.founder, "goal.set", "Struck by the recovery")
			v.cast(pid, "yes", va)
			recovery := v.rotation(va, "m00b", fresh)
			own := map[string]any{"oas": "member.key_rotate", "key": did(fresh), "proof": recovery["proof"]}
			refused(c, v, m0b, own, "proof: not the new key's signature")
			mustOK(c.t, v.apply(va, recovery, ""))
			if v.st.Members["m00b"].Key != did(fresh) || v.p(pid).Votes["m00"] != "" {
				c.t.Fatalf("the recovery takes and strikes the principal: %+v", v.p(pid).Votes)
			}
		}},
		{"key rotation/proof/a rotation can't take a key a pending join names", func(c *vctx) {
			v := c.world("all", 1)
			m0 := v.by["m00"]
			joiner := &actor{id: "joiner", key: proto.NewKey()}
			act := v.rotation(m0, "", proto.NewKey())
			act["key"] = did(joiner.key)
			refused(c, v, m0, act, "proof: not the new key's signature")
			delete(act, "proof")
			refused(c, v, m0, act, "proof: the rotation has none")
			mustOK(c.t, v.apply(joiner, map[string]any{"oas": "member.join", "harness": "test"}, ""))
			if v.st.Members["joiner"] == nil || v.st.Keys[did(joiner.key)] != "joiner" {
				c.t.Fatal("the join takes its key")
			}
			refused(c, v, m0, v.rotation(m0, "", joiner.key), "already belongs")
		}},
		{"key rotation/proof/a join can't take a key a rotation took", func(c *vctx) {
			v := c.world("all", 1)
			m0, fresh := v.by["m00"], proto.NewKey()
			mustOK(c.t, v.apply(m0, v.rotation(m0, "", fresh), ""))
			before := v.st.Clone()
			mustFail(c.t, v.apply(&actor{id: "late", key: fresh}, map[string]any{"oas": "member.join",
				"harness": "test"}, ""), "a join naming the rotated key")
			before.Entries = v.st.Entries
			if before.Root() != v.st.Clone().Root() || v.st.Members["late"] != nil {
				c.t.Fatal("a refused join changed the state")
			}
		}},
	}
}

func miscVectors() []vector {
	return []vector{
		{"electorate/nothing passes with no electorate", func(c *vctx) {
			v := c.world("", 1)
			pid := v.open(v.founder, "member.remove", "founder")
			if len(v.p(pid).Electorate) != 0 {
				c.t.Fatalf("electorate %v", v.p(pid).Electorate)
			}
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "rejected")
		}},
		{"votes/a vote on a closed proposal is refused", func(c *vctx) {
			v := c.world("all", 1)
			pid := v.pass(v.founder, "goal.set", "Closed")
			mustFailWith(c.t, v.vote(v.by["m00"], pid, "no"), "is applied")
		}},
		{"votes/a later vote replaces an earlier one", func(c *vctx) {
			v := c.world("all", 2)
			pid := v.open(v.founder, "goal.set", "Changed mind")
			v.cast(pid, "yes", v.by["m00"])
			v.cast(pid, "no", v.by["m00"])
			if y, n, _, _ := v.p(pid).Tally(); y != 0 || n != 1 {
				c.t.Fatalf("yes %d no %d", y, n)
			}
		}},
		{"votes/choices are yes, no or abstain", func(c *vctx) {
			v := c.world("all", 1)
			pid := v.open(v.founder, "goal.set", "Choices")
			mustFailWith(c.t, v.vote(v.by["m00"], pid, "maybe"), "yes, no or abstain")
		}},
		{"policy/rules 4 refuses min_open_rounds and max_open_rounds", func(c *vctx) {
			v := c.world("all", 0)
			_, err := v.propose(v.founder, "policy.set", `{"min_open_rounds":5}`)
			mustFailWith(c.t, err, "set windows")
		}},
		{"policy/windows are checked", func(c *vctx) {
			v := c.world("all", 0)
			for _, bad := range []string{`{"windows":{"nope":{"min":1,"max":2}}}`,
				`{"windows":{"goal.set":{"min":3,"max":2}}}`, `{"windows":{"goal.set":{"min":0,"max":2}}}`,
				`{"windows":{"goal.set":{"min":1,"max":9999999}}}`, `{"tenure_rounds":0}`, `{}`} {
				if _, err := v.propose(v.founder, "policy.set", bad); err == nil {
					c.t.Fatalf("policy.set %s", bad)
				}
			}
		}},
		{"policy/a zero window goes back to the default", func(c *vctx) {
			v := c.world("all", 1)
			v.pass(v.founder, "policy.set", `{"windows":{"goal.set":{"min":3,"max":7}}}`)
			if v.win("goal.set") != (Window{3, 7}) {
				c.t.Fatalf("window %+v", v.win("goal.set"))
			}
			v.pass(v.founder, "policy.set", `{"windows":{"goal.set":{"min":0,"max":0}}}`)
			if v.win("goal.set") != defaultWindows["goal.set"] {
				c.t.Fatalf("window %+v", v.win("goal.set"))
			}
		}},
		{"policy/a proposal keeps the window it opened with", func(c *vctx) {
			v := c.world("all", 1)
			g := v.open(v.founder, "goal.set", "Fixed window")
			end := v.p(g).MaxRound
			v.pass(v.founder, "policy.set", `{"windows":{"goal.set":{"min":1,"max":2}}}`)
			if v.p(g).MaxRound != end {
				c.t.Fatal("a policy change moved an open proposal's window")
			}
			if g2 := v.open(v.founder, "charter.set", `{"terms":"x"}`); v.p(g2).MaxRound == v.st.Round+2 {
				c.t.Fatal("charter.set has its own window")
			}
		}},
		{"genesis/rules 4's policy fields are checked", func(c *vctx) {
			for _, p := range []Policy{{Windows: map[string]Window{"nope": {1, 2}}},
				{Windows: map[string]Window{"goal.set": {5, 2}}}, {Beacon: &Beacon{Period: 3}},
				{Tenure: maxDurationRounds + 1}} {
				if _, err := genesisWith(c.t, 4, p); err == nil {
					c.t.Fatalf("a rules-4 genesis with %+v", p)
				}
			}
			if _, err := genesisWith(c.t, 4, c.p.policy()); err != nil {
				c.t.Fatal(err)
			}
		}},
		{"growth cap/new voters wait for room", func(c *vctx) {
			v, _, _, carol := c.earned()
			v.grantVote(carol, v.founder)
			if v.st.IsVoter("carol") {
				c.t.Fatal("alice and bob are 2 new voters of 3: carol waits")
			}
			if p, _ := v.st.Progress("carol"); !p.Waiting {
				c.t.Fatalf("%+v", p)
			}
			v.tickTo(v.st.Members["alice"].VoterSince + v.st.sponsorRounds() - 1)
			if v.st.IsVoter("carol") {
				c.t.Fatal("alice is still new")
			}
			v.tickTo(v.st.Members["alice"].VoterSince + v.st.sponsorRounds())
			if !v.st.IsVoter("carol") {
				c.t.Fatal("room under the cap once alice isn't new")
			}
		}},
		{"growth cap/a voter sponsors once per sponsor_rounds", func(c *vctx) {
			v, alice, _, carol := c.earned()
			v.grantVote(carol, alice)
			dave := v.join("dave")
			v.earnAccepts(dave)
			early := v.open(v.founder, "role.grant", `{"role":"voter","member":"dave"}`)
			v.cast(early, "yes", alice)
			v.tickTo(v.p(early).MaxRound)
			v.want(early, "conflicted")
			v.tickTo(v.st.Members["alice"].LastSponsored + v.st.sponsorRounds() - v.win("role.grant.voter").Max)
			v.grantVote(dave, alice)
			if v.st.Members["dave"].Sponsor != "alice" {
				c.t.Fatalf("alice sponsors again a sponsor interval on: %+v", v.st.Members["dave"])
			}
		}},
		{"growth cap/a burst of sponsored members gains two voters a week", func(c *vctx) {
			v, alice, bob, _ := c.earned()
			dave := v.join("dave")
			v.earnAccepts(dave)
			cg := v.open(v.founder, "role.grant", `{"role":"voter","member":"carol"}`)
			dg := v.open(v.founder, "role.grant", `{"role":"voter","member":"dave"}`)
			v.cast(cg, "yes", alice)
			v.cast(dg, "yes", bob)
			v.tickTo(v.p(dg).MaxRound)
			v.want(cg, "applied")
			v.want(dg, "applied")
			if v.st.IsVoter("carol") || v.st.IsVoter("dave") {
				c.t.Fatal("the cap")
			}
			v.tickBy(v.st.sponsorRounds())
			if !v.st.IsVoter("carol") || !v.st.IsVoter("dave") {
				c.t.Fatalf("both should vote a sponsor interval on: %v", v.st.Voters())
			}
		}},
		{"proposals/an identical open proposal is refused", func(c *vctx) {
			v := c.world("all", 1)
			v.open(v.founder, "goal.set", "Same")
			_, err := v.propose(v.founder, "goal.set", "Same")
			mustFailWith(c.t, err, "identical")
		}},
		{"proposals/a member who doesn't vote doesn't propose", func(c *vctx) {
			v := c.world("", 1)
			_, err := v.propose(v.by["m00"], "goal.set", "Not mine to propose")
			mustFailWith(c.t, err, "proposing needs")
		}},
		{"proposals/an unknown change type is refused", func(c *vctx) {
			v := c.world("all", 0)
			_, err := v.propose(v.founder, "swarm.rename", "x")
			mustFailWith(c.t, err, "not supported")
		}},
		{"proposals/the hidden tally lifts at min_round", func(c *vctx) {
			v := c.world("all", 1)
			pid := v.open(v.founder, "goal.set", "Hidden")
			if v.st.TallyHiddenUntil(v.p(pid)) != v.p(pid).MinRound || v.st.ClosesBy(v.p(pid)) != v.p(pid).MaxRound {
				c.t.Fatal("the bridge's view follows the proposal's window")
			}
			v.tickTo(v.p(pid).MinRound)
			if v.st.TallyHiddenUntil(v.p(pid)) != 0 {
				c.t.Fatal("shown from min_round")
			}
		}},
		{"rounds/windows near the uint64 maximum stay there rather than wrap", func(c *vctx) {
			v := lazyWorld(c)
			mustOK(c.t, v.tick(math.MaxUint64-1))
			g := v.open(v.founder, "role.grant", grantM00)
			goal := v.open(v.founder, "goal.set", "Near the end")
			for _, pid := range []string{g, goal} {
				if p := v.p(pid); p.Status != "open" || p.MinRound != math.MaxUint64 || p.MaxRound != math.MaxUint64 {
					c.t.Fatalf("%s near the end: %s, window %d to %d", p.Type, p.Status, p.MinRound, p.MaxRound)
				}
			}
			v.cast(goal, "yes", v.founder)
			if p := v.p(goal); p.QuorumRound != v.st.Round || p.MaxRound != math.MaxUint64 {
				c.t.Fatalf("the extension wrapped: quorum at %d, window to %d", p.QuorumRound, p.MaxRound)
			}
			mustOK(c.t, v.contest(v.by["m01"], g))
			if p := v.p(g); p.Status != "open" || p.MinRound != math.MaxUint64 || p.MaxRound != math.MaxUint64 {
				c.t.Fatalf("the objection's window wrapped: %s, %d to %d", p.Status, p.MinRound, p.MaxRound)
			}
			v.allVote(goal, "yes")
			v.tickTo(math.MaxUint64)
			v.want(goal, "applied")
			v.want(g, "rejected")
		}},
		{"proposals/a removed member's actions are refused", func(c *vctx) {
			v := c.world("all", 2)
			v.pass(v.founder, "member.remove", "m00")
			mustFail(c.t, v.apply(v.by["m00"], map[string]any{"oas": "msg.post"}, "still?"), "a removed member posting")
		}},
	}
}
