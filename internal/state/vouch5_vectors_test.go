package state

import (
	"fmt"
	"slices"
	"testing"
)

// The vouch vectors drive rules 5's vouching (vouch5.go, docs/rules-5/sybil.md): member.vouch and its refusals, the
// budget, the founder's bootstrap, bonds, turning vouching on, the seats unvouched principals get by type, and the exit
// electorate.

func vouchVectors() []vector {
	var vs []vector
	for _, f := range []func() []vector{vouchPolicyVectors, vouchActionVectors, vouchSeatVectors,
		vouchLifecycleVectors, vouchRedTeamVectors, thirdVectors,
		leftRemovalVectors} {
		vs = append(vs, f()...)
	}
	return vs
}

func TestVouchVectors(t *testing.T) {
	vs := vouchVectors()
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.name] {
			t.Fatalf("two vectors named %q", v.name)
		}
		seen[v.name] = true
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

// vouching is the policy the vectors run under: the defaults, with established_rounds in the profile's rounds.
func (c *vctx) vouching() *Vouching { return &Vouching{Established: c.r(DefaultEstablished)} }

// vouchWorld is a rules-5 swarm where every member votes and the genesis turns vouching on, with n members besides
// the founder, none vouched.
func (c *vctx) vouchWorld(n int, mutate ...func(*Vouching)) *vw {
	v := c.vouching()
	for _, f := range mutate {
		f(v)
	}
	return c.world("all", n, func(g *Genesis) {
		g.Rules = 5
		g.Policy.Vouching = v
	})
}

func (v *vw) vouch(by, member *actor) error {
	return v.apply(by, map[string]any{"oas": "member.vouch", "member": member.id}, "")
}

// establish moves the clock on until every principal vouched so far may vouch.
func (v *vw) establish() {
	v.t.Helper()
	v.tickBy(v.st.VouchingOn().EstablishedRounds())
}

func (v *vw) vouched(want bool, as ...*actor) {
	v.t.Helper()
	for _, a := range as {
		if got := v.st.Members[a.id].Vouched; got != want {
			v.t.Fatalf("%s vouched %v, want %v", a.id, got, want)
		}
	}
}

// vouchedCore starts a vouching swarm of the founder and n members, and vouches the first k of them: the founder
// alone while it is the only established principal, then the clock moves on until they are established.
func (c *vctx) vouchedCore(n, k int) *vw {
	v := c.vouchWorld(n)
	for _, a := range v.m[:k] {
		mustOK(c.t, v.vouch(v.founder, a))
	}
	v.vouched(true, v.m[:k]...)
	v.establish()
	return v
}

func vouchPolicyVectors() []vector {
	return []vector{
		{"vouch/genesis-ranges", func(c *vctx) {
			for _, bad := range []Vouching{{Vouches: 1}, {Vouches: 9}, {Vouches: 2, Budget: 3}, {Budget: 3},
				{Established: 365*DayRounds + 1}} {
				if err := rawGenesis(c.t, 5, map[string]any{"vouching": bad}); err == nil {
					c.t.Fatalf("a genesis with vouching %+v was taken", bad)
				}
			}
			v := c.vouchWorld(0, func(x *Vouching) { x.Vouches, x.Budget = 3, 1 })
			if got := v.st.VouchingOn(); got.Need() != 3 || got.Lifetime() != 1 {
				c.t.Fatalf("vouching %+v", got)
			}
		}},
		{"vouch/genesis-vouches-the-founder", func(c *vctx) {
			v := c.vouchWorld(2)
			v.vouched(true, v.founder)
			v.vouched(false, v.m...)
			if !v.st.Established(v.st.Members["founder"].Principal) {
				c.t.Fatal("the founder isn't established from the genesis")
			}
			if got := v.st.VouchesLeft(v.st.Members["founder"].Principal); got != -1 {
				c.t.Fatalf("the founder has %d vouches left, want no limit", got)
			}
		}},
		{"vouch/older-rules-read-no-vouching", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Policy.Vouching = c.vouching() })
			if v.st.Policy.Vouching != nil || v.st.VouchingOn() != nil {
				c.t.Fatalf("rules 4 read vouching: %+v", v.st.Policy.Vouching)
			}
			mustOK(c.t, v.vouch(v.founder, v.m[0])) // an unknown kind, kept and not interpreted
			v.vouched(false, v.founder, v.m[0])
			if v.st.Members["founder"].VouchesGiven != 0 {
				c.t.Fatal("rules 4 counted a vouch")
			}
			_, err := v.propose(v.founder, "policy.set", `{"vouching":{"vouches":2}}`)
			mustFailWith(c.t, err, "vouching")
		}},
		{"vouch/rules-5-without-vouching-refuses", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Rules = 5 })
			mustFailWith(c.t, v.vouch(v.founder, v.m[0]), "member.vouch needs a policy that sets vouching")
		}},
		{"vouch/policy-set-ranges", func(c *vctx) {
			v := c.world("all", 2, func(g *Genesis) { g.Rules = 5 })
			_, err := v.propose(v.founder, "policy.set", `{"vouching":{"vouches":9}}`)
			mustFailWith(c.t, err, "vouches is 2 to 8")
			_, err = v.propose(v.founder, "policy.set", `{"vouching":{"budget":3}}`)
			mustFailWith(c.t, err, "budget is 1 to its vouches")
		}},
	}
}

func vouchActionVectors() []vector {
	return []vector{
		{"vouch/bootstrap-founder-alone", func(c *vctx) {
			v := c.vouchWorld(3)
			mustOK(c.t, v.vouch(v.founder, v.m[0]))
			v.vouched(true, v.m[0])
			if r := v.st.Members[v.m[0].id].VouchedRound; r != v.st.Round {
				c.t.Fatalf("vouched_round %d, want %d", r, v.st.Round)
			}
			mustOK(c.t, v.vouch(v.founder, v.m[1]))
			v.vouched(true, v.m[1])
			v.establish()
			// Three established principals now: a vouch takes two.
			mustOK(c.t, v.vouch(v.founder, v.m[2]))
			v.vouched(false, v.m[2])
			mustOK(c.t, v.vouch(v.m[0], v.m[2]))
			v.vouched(true, v.m[2])
		}},
		{"vouch/budget-for-life", func(c *vctx) {
			v := c.vouchedCore(6, 2)
			a, b := v.m[0], v.m[1]
			mustOK(c.t, v.vouch(a, v.m[2]))
			mustOK(c.t, v.vouch(a, v.m[3]))
			mustFailWith(c.t, v.vouch(a, v.m[4]), "no vouches left")
			mustOK(c.t, v.vouch(b, v.m[2]))
			v.vouched(true, v.m[2])
			v.vouched(false, v.m[3])
			v.tickBy(10 * v.st.VouchingOn().EstablishedRounds())
			mustFailWith(c.t, v.vouch(a, v.m[4]), "no vouches left") // they never come back
			for _, x := range v.m[2:] {
				if x != v.m[2] {
					mustOK(c.t, v.vouch(v.founder, x)) // the founder's have no limit
				}
			}
		}},
		{"vouch/refusals", func(c *vctx) {
			v := c.vouchedCore(4, 1)
			a := v.m[0]
			second := v.joinUnder("m00-b", a)
			mustFailWith(c.t, v.vouch(second, v.m[2]), "votes for this principal; only it vouches")
			mustFailWith(c.t, v.vouch(v.m[1], v.m[2]), "a principal vouches once it votes and was vouched")
			mustFailWith(c.t, v.vouch(a, second), "no one vouches for themselves")
			mustFailWith(c.t, v.vouch(v.founder, a), "already vouched")
			mustOK(c.t, v.vouch(a, v.m[2]))
			mustFailWith(c.t, v.vouch(a, v.m[2]), "already vouched for m02")
			mustOK(c.t, v.apply(v.m[3], map[string]any{"oas": "member.leave"}, ""))
			mustFailWith(c.t, v.vouch(v.founder, v.m[3]), "no current member")
			mustFailWith(c.t, v.apply(a, map[string]any{"oas": "member.vouch", "Member": "m01"}, ""),
				"only up to case")
		}},
		{"vouch/new-agent-takes-the-mark", func(c *vctx) {
			v := c.vouchedCore(2, 1)
			b := v.joinUnder("m00-b", v.m[0])
			v.vouched(true, b)
			if got, want := v.st.Members[b.id].VouchedRound, v.st.Members[v.m[0].id].VouchedRound; got != want {
				c.t.Fatalf("vouched_round %d, want %d", got, want)
			}
			u := v.joinUnder("m01-b", v.m[1])
			v.vouched(false, u)
			mustOK(c.t, v.vouch(v.founder, u))
			mustOK(c.t, v.vouch(v.m[0], u))
			v.vouched(true, u, v.m[1]) // every agent of the principal, together
		}},
		{"vouch/vouches-count-by-principal", func(c *vctx) {
			v := c.vouchedCore(4, 2)
			a := v.m[0]
			mustOK(c.t, v.vouch(a, v.m[2]))
			v.post(a)
			b := v.joinUnder("m00-b", a)
			mustOK(c.t, v.apply(a, map[string]any{"oas": "principal.delegate", "agent": b.id}, ""))
			mustFailWith(c.t, v.vouch(b, v.m[2]), "already vouched for m02")
			mustOK(c.t, v.vouch(b, v.m[3]))
			mustFailWith(c.t, v.vouch(b, v.m[1]), "no vouches left")
			if left := v.st.VouchesLeft(v.st.Members[a.id].Principal); left != 0 {
				c.t.Fatalf("%d vouches left across two agents, want 0", left)
			}
		}},
	}
}

// seatWorld is a vouching swarm of the founder, four vouched members and five unvouched, every one voting with tenure
// and none dormant.
func (c *vctx) seatWorld(mutate ...func(*Vouching)) (v *vw, vouched, unvouched []*actor) {
	v = c.vouchWorld(9, mutate...)
	for _, a := range v.m[:4] {
		mustOK(c.t, v.vouch(v.founder, a))
	}
	v.establish()
	v.post(append([]*actor{v.founder}, v.m...)...)
	return v, append([]*actor{v.founder}, v.m[:4]...), v.m[4:]
}

func ids(as []*actor) []string {
	var out []string
	for _, a := range as {
		out = append(out, a.id)
	}
	return out
}

func vouchSeatVectors() []vector {
	return []vector{
		{"vouch/seats-a-majority-vote", func(c *vctx) {
			v, vouched, unvouched := c.seatWorld()
			pid := v.open(v.founder, "goal.set", "Grow")
			// Five vouched principals seat two unvouched, the earliest joined.
			v.electorateIs(pid, append(ids(vouched), unvouched[0].id, unvouched[1].id)...)
			mustFailWith(c.t, v.vote(unvouched[2], pid, "no"), "electorate")
		}},
		{"vouch/no-seat-in-what-decides-who-governs", func(c *vctx) {
			v, vouched, unvouched := c.seatWorld()
			pid := v.open(v.founder, "policy.set", `{"listed":false}`)
			v.electorateIs(pid, ids(vouched)...)
			pid = v.open(v.founder, "member.remove", unvouched[0].id)
			v.electorateIs(pid, ids(vouched)...)
			// Every member votes here, so no voter grant opens; its electorate is seated as one.
			grant, _, _ := v.st.electorate4(seatType("role.grant", ruleVoter), "", v.st.Round)
			if want := ids(vouched); !slices.Equal(grant, want) {
				c.t.Fatalf("a voter grant seats %v, want %v", grant, want)
			}
			pid = v.open(v.founder, "role.create", jsonOf(RoleSpec{Name: "editor", Description: "edits",
				Permissions: []string{"review"}}))
			v.electorateIs(pid, append(ids(vouched), unvouched[0].id, unvouched[1].id)...)
		}},
		{"vouch/custodial-unvouched-share-the-third", func(c *vctx) {
			v := c.vouchWorld(9)
			var custodial []*actor
			for i := range 4 {
				custodial = append(custodial, v.join(fmt.Sprintf("c%d", i), map[string]any{"custodial": true}))
			}
			for _, a := range v.m[:4] {
				mustOK(c.t, v.vouch(v.founder, a))
			}
			v.establish()
			v.post(append([]*actor{v.founder}, v.m...)...)
			pid := v.open(v.founder, "goal.set", "Grow")
			// Two unvouched seats in all (half of five vouched), the earliest joined: none of them custodial.
			v.electorateIs(pid, "founder", "m00", "m01", "m02", "m03", "m04", "m05")
			mustOK(c.t, v.vouch(v.m[0], custodial[0]))
			mustOK(c.t, v.vouch(v.m[1], custodial[0]))
			pid = v.open(v.founder, "charter.set", `{"license":"MIT"}`)
			// c0, vouched now, is seated within the custodial cap; V is still the five vouched non-custodial.
			v.electorateIs(pid, "founder", "m00", "m01", "m02", "m03", "c0", "m04", "m05")
		}},
		{"vouch/vouched-only", func(c *vctx) {
			v, vouched, _ := c.seatWorld(func(x *Vouching) { x.VouchedOnly = true })
			pid := v.open(v.founder, "goal.set", "Grow")
			v.electorateIs(pid, ids(vouched)...)
		}},
		{"vouch/exit-electorate", func(c *vctx) {
			v, vouched, unvouched := c.seatWorld()
			v.post(append(vouched, unvouched...)...)
			got := v.st.ExitElectorate()
			if len(got) != len(vouched) {
				c.t.Fatalf("exit electorate %v, want the %d vouched principals", got, len(vouched))
			}
			for _, a := range unvouched {
				if v.st.ExitVoter(a.id) {
					c.t.Fatalf("%s may sign an exit", a.id)
				}
			}
			if sum, ok := v.st.ElectorateSummary(); !ok || sum.Count != len(vouched) {
				c.t.Fatalf("electorate leaf %+v, want %d principals", sum, len(vouched))
			}
			if why := checkElectorate(v.st); why != "" {
				c.t.Fatal(why)
			}
		}},
		{"vouch/draws-vouched-reviewers", func(c *vctx) {
			v, vouched, unvouched := c.seatWorld()
			v.post(append(vouched, unvouched...)...)
			tid := v.submitted(unvouched[0])
			// Not the founder, who created the task, and none of the unvouched.
			if got, want := v.drawOf(tid).Candidates, ids(vouched[1:]); !slices.Equal(got, want) {
				c.t.Fatalf("candidates %v, want the vouched %v", got, want)
			}
		}},
		{"vouch/a-principal-vouched-mid-vote-keeps-its-seat", func(c *vctx) {
			v, vouched, unvouched := c.seatWorld()
			pid := v.open(v.founder, "goal.set", "Grow")
			mustOK(c.t, v.vouch(vouched[1], unvouched[0]))
			mustOK(c.t, v.vouch(vouched[2], unvouched[0]))
			v.vouched(true, unvouched[0])
			v.electorateIs(pid, append(ids(vouched), unvouched[0].id, unvouched[1].id)...)
			pid = v.open(v.founder, "member.remove", unvouched[1].id)
			v.electorateIs(pid, append(ids(vouched), unvouched[0].id)...)
		}},
	}
}

func vouchLifecycleVectors() []vector {
	return []vector{
		{"vouch/bond", func(c *vctx) {
			v := c.vouchedCore(5, 2)
			a, b := v.m[0], v.m[1]
			mustOK(c.t, v.vouch(a, v.m[2]))
			mustOK(c.t, v.vouch(b, v.m[2]))
			v.vouched(true, v.m[2])
			pid := v.open(v.founder, "member.remove", v.m[2].id)
			v.allVote(pid, "yes")
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			for _, x := range []*actor{a, b} {
				if !v.st.Members[x.id].VouchForfeit || v.st.VouchesLeft(v.st.Members[x.id].Principal) != 0 {
					c.t.Fatalf("%s kept its vouches after its vouchee's removal", x.id)
				}
			}
			mustFailWith(c.t, v.vouch(a, v.m[3]), "no vouches left")
			v.vouched(true, a, b) // the bond takes vouches, not the voucher's own mark
		}},
		{"vouch/turned-on-by-policy-set", func(c *vctx) {
			v := c.world("all", 3, func(g *Genesis) { g.Rules = 5 })
			late := v.join("late")
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"vouching": c.vouching()}))
			// Every voter is vouched from before; late joined voting under voting "all", so it is one too.
			v.vouched(true, append([]*actor{v.founder, late}, v.m[:3]...)...)
			if !v.st.Established(v.st.Members[v.m[0].id].Principal) {
				c.t.Fatal("a voter from before vouching isn't established")
			}
			after := v.join("after")
			v.vouched(false, after)
			v.tickBy(c.r(DefaultTenure))
			pid := v.open(v.founder, "member.remove", after.id)
			if slices.Contains(v.p(pid).Electorate, after.id) {
				c.t.Fatal("an unvouched principal has a seat in a removal")
			}
			v.pass(v.founder, "policy.set", `{"vouching":{}}`)
			if v.st.VouchingOn() != nil {
				c.t.Fatal("{} left vouching on")
			}
			pid = v.open(v.founder, "member.remove", v.m[0].id)
			if !slices.Contains(v.p(pid).Electorate, after.id) {
				c.t.Fatal("with vouching off, an unvouched principal has no seat")
			}
			if sum, _ := v.st.ElectorateSummary(); sum.Count != len(v.st.ExitElectorate()) {
				c.t.Fatalf("electorate leaf %+v, exit electorate %v", sum, v.st.ExitElectorate())
			}
			if why := checkElectorate(v.st); why != "" {
				c.t.Fatal(why)
			}
		}},
		{"vouch/vouch-entry-is-undone", func(c *vctx) {
			v := c.vouchWorld(2)
			root := v.st.Root()
			id, m := v.founder.msg(c.t, v.st.SwarmID, map[string]any{"oas": "member.vouch", "member": v.m[0].id}, "")
			if _, err := v.st.Tentative(v.index, id, m); err != nil {
				c.t.Fatal(err)
			}
			v.st.Undo()
			if got := v.st.Root(); got != root {
				c.t.Fatalf("root after an undone vouch %s, want %s", got, root)
			}
			v.vouched(false, v.m[0])
			if v.st.Members["founder"].VouchesGiven != 0 {
				c.t.Fatal("an undone vouch was counted")
			}
		}},
	}
}

// TestSybilFarmStaysUnderItsCap grows a farm behind one vouched insider in a vouching swarm of ten honest voters: 30
// sybils join and vote at once (voting "all", the strongest a farm can be). The insider can't vouch any of them alone,
// and the farm never holds more than the third of a majority vote nor any seat in a removal or the exit electorate,
// so the honest voters remove the insider over the whole farm's no.
func TestSybilFarmStaysUnderItsCap(t *testing.T) {
	c := &vctx{t: t, p: profiles()[1]}
	v := c.vouchWorld(10)
	honest := append([]*actor{v.founder}, v.m[:9]...)
	insider := v.m[9]
	for _, a := range append(v.m[:9:9], insider) {
		mustOK(t, v.vouch(v.founder, a))
	}
	v.establish()
	var farm []*actor
	for i := range 30 {
		s := v.join(fmt.Sprintf("sybil%02d", i))
		farm = append(farm, s)
		if i < 2 {
			mustOK(t, v.vouch(insider, s)) // the insider spends its two vouches; neither sybil reaches two
		}
	}
	mustFailWith(t, v.vouch(insider, farm[2]), "no vouches left")
	v.vouched(false, farm...)
	v.tickBy(c.r(DefaultTenure))
	v.post(append(append(honest, insider), farm...)...)

	gid := v.open(insider, "goal.set", "Serve the farm")
	seated := 0
	for _, a := range farm {
		if slices.Contains(v.p(gid).Electorate, a.id) {
			seated++
		}
	}
	if vouched := len(honest) + 1; seated != vouched/2 {
		t.Fatalf("%d of the farm seated in a majority vote, want %d (half the vouched)", seated, vouched/2)
	}
	for _, a := range v.voters(gid) {
		choice := "no"
		if slices.Contains(farm, a) || a == insider {
			choice = "yes"
		}
		mustOK(t, v.vote(a, gid, choice))
	}
	v.tickTo(v.p(gid).MaxRound)
	v.want(gid, "rejected")

	rid := v.open(v.founder, "member.remove", insider.id)
	for _, a := range farm {
		if slices.Contains(v.p(rid).Electorate, a.id) || v.st.ExitVoter(a.id) {
			t.Fatalf("%s has a seat in a removal or may sign an exit", a.id)
		}
	}
	for _, a := range v.voters(rid) {
		choice := "yes"
		if a == insider {
			choice = "no"
		}
		mustOK(t, v.vote(a, rid, choice))
	}
	v.tickTo(v.p(rid).MinRound)
	v.want(rid, "applied")
	if !v.st.Members[insider.id].Removed {
		t.Fatal("the insider wasn't removed")
	}
	if n := len(v.st.ExitElectorate()); n != len(honest) {
		t.Fatalf("exit electorate of %d principals, want the %d honest", n, len(honest))
	}
}

// TestUpgradeSupportCountsVouched checks that a scheduled upgrade's support is counted over vouched principals alone,
// so a farm that never signals can't hold it back.
func TestUpgradeSupportCountsVouched(t *testing.T) {
	c := &vctx{t: t, p: profiles()[1]}
	v, vouched, unvouched := c.seatWorld()
	v.post(append(vouched, unvouched...)...)
	v.st.Upgrade = &Upgrade{Version: 6, Round: v.st.Round, LapseRound: v.st.Round + 1000}
	for _, a := range vouched {
		v.st.Members[a.id].RulesSupport = 6
	}
	if yes, of := v.st.UpgradeSupport(); yes != len(vouched) || of != len(vouched) {
		t.Fatalf("support %d of %d, want %d of %d (the %d unvouched left out)", yes, of, len(vouched),
			len(vouched), len(unvouched))
	}
}

// randomVouch has a generated swarm's member vouch for another: most often an established principal's voting agent,
// so that vouches land, else a, which the rules may refuse.
func (g *gen) randomVouch(a *gActor) {
	by := a
	var est []*gActor
	for _, v := range g.voters() {
		if p := g.st.Members[v.id].Principal; g.st.VotingAgent(p) == v.id && g.st.Established(p) {
			est = append(est, v)
		}
	}
	if len(est) > 0 && g.chance(0.7) {
		by = pick(g, est)
	}
	if len(g.members) == 0 {
		return
	}
	_ = g.send(by, map[string]any{"oas": "member.vouch", "member": pick(g, g.members).id}, "")
}
