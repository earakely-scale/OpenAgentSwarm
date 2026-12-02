package state

import (
	"fmt"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The red-team vectors attack rules 5's vouching and seats with what a sybil farm, a ring of insiders or a careless
// voucher can do through the real rules (docs/rules-5/red-team-sybil.md). Each holds the bound sybil.md states; the
// ones named in that file's "Broke" rows failed before their fix.

func vouchRedTeamVectors() []vector {
	return []vector{
		{"redteam/no-vouch-before-the-first-tick", func(c *vctx) {
			v := c.untickedVouchWorld(8)
			// At round 0 a vouch would be recorded at vouched_round 0, which means "from before vouching": a principal
			// established at once. Two of the founder's vouchees could then vouch each other's sybils in a chain, each
			// new one established and vouching in turn, without end, before the first tick.
			_ = v.vouch(v.founder, v.m[0])
			_ = v.vouch(v.founder, v.m[1])
			_ = v.vouch(v.m[0], v.m[1])
			for i := 2; i < len(v.m); i++ {
				_ = v.vouch(v.m[i-2], v.m[i])
				_ = v.vouch(v.m[i-1], v.m[i])
			}
			n := 0
			for _, a := range v.m {
				if v.st.Members[a.id].Vouched {
					n++
				}
			}
			if n > 0 {
				c.t.Fatalf("%d members vouched before the first tick, by a chain that started from the founder's two", n)
			}
			mustFailWith(c.t, v.vouch(v.founder, v.m[0]), "waits for the swarm's first tick")
			mustOK(c.t, v.tick(1000))
			mustOK(c.t, v.vouch(v.founder, v.m[0]))
			mustOK(c.t, v.vouch(v.founder, v.m[1])) // still the only established principal: its vouch alone
			v.vouched(true, v.m[0], v.m[1])
			e := v.st.VouchingOn().EstablishedRounds()
			mustFailWith(c.t, v.vouch(v.m[0], v.m[2]), "a principal vouches once it votes and was vouched")
			v.tickTo(1000 + e - 1)
			mustFailWith(c.t, v.vouch(v.m[0], v.m[2]), "a principal vouches once it votes and was vouched")
			v.tickTo(1000 + e)
			mustOK(c.t, v.vouch(v.m[0], v.m[2]))
			v.vouched(false, v.m[2]) // three are established now: it takes two
		}},
		{"redteam/agents-of-a-principal-share-one-mark", func(c *vctx) {
			v := c.vouchWorld(3)
			a := v.m[0]
			mustOK(c.t, v.vouch(v.founder, a))
			since := v.st.Members[a.id].VouchedRound
			v.pass(v.founder, "policy.set", `{"vouching":{}}`)
			// An agent joining a vouched principal while vouching is off takes its mark, or turning vouching back on
			// would find the principal's agents marked apart: this one at round 0, as a voter from before, the first
			// at the round it was vouched.
			b := v.joinUnder("m00-b", a)
			v.vouched(true, b)
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"vouching": c.vouching()}))
			if got := v.st.Members[b.id].VouchedRound; got != since {
				c.t.Fatalf("m00-b vouched at round %d, its principal at %d", got, since)
			}
			// The principal isn't established before established_rounds from its vouch, whichever agent is read first.
			p := v.st.Members[a.id].Principal
			for range 64 {
				if v.st.Established(p) {
					c.t.Fatalf("established at round %d, vouched at %d", v.st.Round, since)
				}
			}
			mustOK(c.t, v.apply(a, map[string]any{"oas": "principal.delegate", "agent": b.id}, ""))
			pid := v.open(v.founder, "member.remove", v.m[1].id)
			if !slices.Contains(v.p(pid).Electorate, b.id) {
				c.t.Fatalf("the vouched principal, voting through m00-b, has no seat in a removal: %v", v.p(pid).Electorate)
			}
		}},
		{"redteam/dormant-vouched-make-no-room-for-the-third", func(c *vctx) {
			v := c.vouchWorld(10)
			for _, a := range v.m[:5] {
				mustOK(c.t, v.vouch(v.founder, a))
			}
			v.establish()
			awake, asleep, farm := []*actor{v.founder, v.m[0]}, v.m[1:5], v.m[5:]
			// Four of the six vouched go quiet for dormancy_rounds; the farm and two vouched keep posting.
			v.tickBy(v.st.dormancy() + 1)
			v.post(append(append([]*actor{}, awake...), farm...)...)
			gid := v.open(farm[0], "goal.set", "Serve the farm")
			seated := 0
			for _, a := range farm {
				if slices.Contains(v.p(gid).Electorate, a.id) {
					seated++
				}
			}
			if seated > len(awake)/2 {
				c.t.Fatalf("%d of the farm seated beside %d vouched principals that aren't dormant (%d are)", seated,
					len(awake), len(asleep))
			}
			// The farm says yes, every vouched principal still there says no: the third can't outvote them.
			for _, a := range v.voters(gid) {
				if slices.Contains(farm, a) {
					mustOK(c.t, v.vote(a, gid, "yes"))
				} else if slices.Contains(awake, a) {
					mustOK(c.t, v.vote(a, gid, "no"))
				}
			}
			v.tickTo(v.p(gid).MaxRound)
			v.want(gid, "rejected")
			if v.st.Goal == "Serve the farm" {
				c.t.Fatal("the farm set the goal")
			}
		}},
		{"redteam/a-ring-grows-in-a-straight-line", func(c *vctx) {
			v := c.vouchedCore(8, 2)
			ring, sybils := v.m[:2], v.m[2:]
			count := func() int {
				n := 0
				for _, s := range sybils {
					if v.st.Members[s.id].Vouched {
						n++
					}
				}
				return n
			}
			for period := 1; period <= 3; period++ {
				for _, s := range sybils[2*(period-1) : 2*period] {
					mustOK(c.t, v.vouch(ring[0], s))
					mustOK(c.t, v.vouch(ring[1], s))
				}
				if period < 3 {
					// The two just vouched can't vouch before established_rounds; the ring has nothing left.
					next := sybils[2*period]
					mustFailWith(c.t, v.vouch(sybils[2*period-1], next), "a principal vouches once it votes")
					mustFailWith(c.t, v.vouch(ring[0], next), "no vouches left")
				}
				if got := count(); got != 2*period {
					c.t.Fatalf("period %d: %d sybils vouched, want %d", period, got, 2*period)
				}
				v.establish()
				ring = sybils[2*(period-1) : 2*period]
			}
			// Neither a fresh key nor a fresh agent gives an exhausted principal its vouches back.
			first := v.m[0]
			fresh := proto.NewKey()
			mustOK(c.t, v.apply(first, v.rotation(first, "", fresh), ""))
			first.key = fresh
			late := v.join("late")
			mustFailWith(c.t, v.vouch(first, late), "no vouches left")
			second := v.joinUnder("m00-b", first)
			mustOK(c.t, v.apply(first, map[string]any{"oas": "principal.delegate", "agent": second.id}, ""))
			mustFailWith(c.t, v.vouch(second, late), "no vouches left")
		}},
		{"redteam/a-lone-established-principal-vouches-within-its-budget", func(c *vctx) {
			v := c.vouchedCore(4, 1)
			insider := v.m[0]
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "member.leave"}, ""))
			// With the founder gone, the insider is the only established principal, and its vouch alone suffices, as
			// the founder's did: for its budget, no more.
			mustOK(c.t, v.vouch(insider, v.m[1]))
			mustOK(c.t, v.vouch(insider, v.m[2]))
			v.vouched(true, v.m[1], v.m[2])
			mustFailWith(c.t, v.vouch(insider, v.m[3]), "no vouches left")
			mustFailWith(c.t, v.vouch(v.m[1], v.m[3]), "a principal vouches once it votes")
			v.establish()
			mustOK(c.t, v.vouch(v.m[1], v.m[3]))
			v.vouched(false, v.m[3]) // three established now: two vouches
		}},
		{"redteam/a-removed-vouchee-rejoins-with-nothing", func(c *vctx) {
			v := c.vouchedCore(4, 2)
			a, b, s := v.m[0], v.m[1], v.m[2]
			mustOK(c.t, v.vouch(a, s))
			mustOK(c.t, v.vouch(b, s))
			v.pass(v.founder, "member.remove", s.id)
			again := v.join("m02-again")
			v.vouched(false, again)
			mustFailWith(c.t, v.vouch(a, again), "no vouches left")
			mustFailWith(c.t, v.vouch(b, again), "no vouches left")
			mustOK(c.t, v.vouch(v.founder, again)) // one of the two it needs
			v.vouched(false, again)
			v.tickBy(c.r(DefaultTenure))
			pid := v.open(v.founder, "member.remove", v.m[3].id)
			if slices.Contains(v.p(pid).Electorate, again.id) {
				c.t.Fatal("the rejoined vouchee has a seat in a removal")
			}
		}},
		{"redteam/a-vouchee-that-leaves-spares-its-voucher", func(c *vctx) {
			v := c.vouchedCore(4, 2)
			a, s := v.m[0], v.m[2]
			mustOK(c.t, v.vouch(a, s))
			mustOK(c.t, v.apply(s, map[string]any{"oas": "member.leave"}, ""))
			// Only a current member can be removed, so no bond follows a vouchee that left: the voucher keeps the
			// vouch it has left. It spent the one it gave.
			_, err := v.propose(v.founder, "member.remove", s.id)
			mustFailWith(c.t, err, "no current member")
			if left := v.st.VouchesLeft(v.st.Members[a.id].Principal); left != 1 {
				c.t.Fatalf("%d vouches left, want 1", left)
			}
		}},
		{"redteam/a-lent-mark-holds-one-seat", func(c *vctx) {
			v := c.vouchedCore(3, 1)
			p := v.m[0]
			lent := []*actor{p}
			for i := range 3 {
				lent = append(lent, v.joinUnder(fmt.Sprintf("m00-%d", i), p))
			}
			v.vouched(true, lent...)
			v.tickBy(c.r(DefaultTenure))
			v.post(append([]*actor{v.founder}, lent...)...)
			for _, typ := range []string{"goal.set", "member.remove"} {
				value := "Grow"
				if typ == "member.remove" {
					value = v.m[1].id
				}
				pid := v.open(v.founder, typ, value)
				n := 0
				for _, a := range lent {
					if slices.Contains(v.p(pid).Electorate, a.id) {
						n++
					}
				}
				if n != 1 {
					c.t.Fatalf("a principal with %d agents holds %d seats in a %s", len(lent), n, typ)
				}
			}
			// An exit counts principals: the founder's and the lending one, however many agents sign for it.
			if got := v.st.ExitElectorate(); len(got) != 2 {
				c.t.Fatalf("exit electorate %v, want two principals", got)
			}
			if sum, ok := v.st.ElectorateSummary(); !ok || sum.Count != 2 {
				c.t.Fatalf("electorate leaf %+v, want two principals", sum)
			}
		}},
		{"redteam/the-bond-leaves-the-founders-vouches", func(c *vctx) {
			v := c.vouchWorld(3)
			mustOK(c.t, v.vouch(v.founder, v.m[0])) // a stranger who deceived the founder
			v.pass(v.founder, "member.remove", v.m[0].id)
			// The founder is the only established principal. Had the bond taken its vouches, no one could vouch again:
			// nobody vouched would ever be established, and a principal vouches only once it is. The founder's vouches
			// have no limit, so a bond bounds nothing it could vouch, and ends the swarm's vouching for good.
			v.tickBy(2 * v.st.VouchingOn().EstablishedRounds())
			if v.st.Members["founder"].VouchForfeit || v.st.VouchesLeft(v.st.Members["founder"].Principal) != -1 {
				c.t.Fatal("the founder took the bond")
			}
			mustOK(c.t, v.vouch(v.founder, v.m[1]))
			v.vouched(true, v.m[1])

			// The founder's co-voucher still takes it.
			w := c.vouchedCore(4, 1)
			x := w.m[1]
			mustOK(c.t, w.vouch(w.founder, x))
			mustOK(c.t, w.vouch(w.m[0], x))
			w.vouched(true, x)
			w.pass(w.founder, "member.remove", x.id)
			mustFailWith(c.t, w.vouch(w.m[0], w.m[2]), "no vouches left")
			mustOK(c.t, w.vouch(w.founder, w.m[2]))
		}},
		{"redteam/undo-a-vouch-that-marks-a-principal", func(c *vctx) {
			v := c.vouchedCore(3, 2)
			s := v.m[2]
			second := v.joinUnder("m02-b", s)
			mustOK(c.t, v.vouch(v.m[0], s))
			root := v.st.Root()
			id, m := v.m[1].msg(c.t, v.st.SwarmID, map[string]any{"oas": "member.vouch", "member": s.id}, "")
			if _, err := v.st.Tentative(v.index, id, m); err != nil {
				c.t.Fatal(err)
			}
			v.vouched(true, s, second)
			v.st.Undo()
			if got := v.st.Root(); got != root {
				c.t.Fatalf("root after an undone vouch %s, want %s", got, root)
			}
			v.vouched(false, s, second)
			if got := v.st.Members[s.id].Vouchers; !slices.Equal(got, []string{v.m[0].id}) {
				c.t.Fatalf("vouchers after the undo %v", got)
			}
			if v.st.Members[v.m[1].id].VouchesGiven != 0 {
				c.t.Fatal("an undone vouch was counted")
			}
			if why := checkElectorate(v.st); why != "" {
				c.t.Fatal(why)
			}
		}},
		{"redteam/a-draw-falls-to-the-third-only-without-a-vouched-candidate", func(c *vctx) {
			v := c.vouchWorld(4)
			mustOK(c.t, v.vouch(v.founder, v.m[0]))
			v.establish()
			v.post(append([]*actor{v.founder}, v.m...)...)
			farm := ids(v.m[1:])
			// A farm member's work is drawn to the one vouched voter who isn't the task's creator.
			if got := v.drawOf(v.submitted(v.m[1])).Candidates; !slices.Equal(got, []string{v.m[0].id}) {
				c.t.Fatalf("candidates %v, want the vouched m00", got)
			}
			// The vouched member's own work: the founder created the task, so its accept earns no credit while others
			// vote (rules 3), and no vouched candidate is left. The draw is the third's, as under rules 4.
			if got := v.drawOf(v.submitted(v.m[0])).Candidates; !slices.Equal(got, farm) {
				c.t.Fatalf("candidates %v, want the farm %v", got, farm)
			}
		}},
		{"redteam/a-farms-late-verdict-is-audited-and-decided-by-the-vouched", func(c *vctx) {
			v := c.vouchWorld(6)
			for _, a := range v.m[:3] {
				mustOK(c.t, v.vouch(v.founder, a))
			}
			v.establish()
			v.post(append([]*actor{v.founder}, v.m...)...)
			vouched, farm := ids(v.m[:3]), v.m[3:]
			only := func(stage string, got []string) {
				for _, id := range got {
					if !slices.Contains(vouched, id) {
						c.t.Fatalf("%s: %s, not vouched, in %v", stage, id, got)
					}
				}
			}
			tid := v.drawTask(farm[0])
			only("candidates", v.drawOf(tid).Candidates)
			// The vouched reviewer drawn lets its windows pass, and a farm member accepts its peer's work once the draw
			// opens to everyone: a late verdict, always audited, by a vouched auditor and a vouched third.
			v.tickTo(v.drawOf(tid).OpenRound)
			mustOK(c.t, v.review(farm[1], tid, "accept"))
			if d := v.drawOf(tid); d.Stage != 1 || d.AuditRate != maxAuditRate || !d.Verdicts[0].Late {
				c.t.Fatalf("a late verdict: %+v", d)
			}
			v.toStage(tid, true)
			auditor := v.drawOf(tid).Drawn
			only("auditor", auditor)
			mustOK(c.t, v.review(v.by[auditor[0]], tid, "send_back"))
			v.toStage(tid, false)
			third := v.drawOf(tid).Drawn
			only("third reviewer", third)
			if third[0] == auditor[0] {
				c.t.Fatal("the auditor was drawn to decide")
			}
			mustOK(c.t, v.review(v.by[third[0]], tid, "send_back"))
			if tk := v.st.Tasks[tid]; tk.Status == "accepted" || tk.Status == "submitted" {
				c.t.Fatalf("the farm's accept stood: %s", tk.Status)
			}
			if r := v.record(farm[1].id); r.Overturned != 1 || r.Score >= 0 {
				c.t.Fatalf("the farm reviewer's record %+v", r)
			}

			// The record is its principal's: a new key, a new agent and a delegation keep it.
			low := v.st.DrawWeight(farm[1].id)
			fresh := proto.NewKey()
			mustOK(c.t, v.apply(farm[1], v.rotation(farm[1], "", fresh), ""))
			farm[1].key = fresh
			second := v.joinUnder("m04-b", farm[1])
			mustOK(c.t, v.apply(farm[1], map[string]any{"oas": "principal.delegate", "agent": second.id}, ""))
			if got := v.st.DrawWeight(second.id); got != low || low >= newMemberWeight {
				c.t.Fatalf("draw weight %d after a rotation and a delegation, was %d", got, low)
			}
			// Rejoining sheds it, as a new principal, which nobody vouched for: no candidate while a vouched one is.
			again := v.join("m04-again")
			v.tickBy(c.r(DefaultTenure))
			v.post(append([]*actor{v.founder, again}, v.m[:3]...)...)
			if v.st.DrawWeight(again.id) != newMemberWeight {
				c.t.Fatal("a new principal doesn't start at a new member's weight")
			}
			only("candidates after a rejoin", v.drawOf(v.drawTask(farm[2])).Candidates)
		}},
		{"redteam/a-silent-electorate-lets-the-third-pass", func(c *vctx) {
			v := c.vouchWorld(24)
			vouched := append([]*actor{v.founder}, v.m[:16]...)
			for _, a := range v.m[:16] {
				mustOK(c.t, v.vouch(v.founder, a))
			}
			v.establish()
			v.post(append([]*actor{v.founder}, v.m...)...)
			farm := v.m[16:]
			gid := v.open(farm[0], "goal.set", "Serve the farm")
			seated := 0
			for _, a := range farm {
				if slices.Contains(v.p(gid).Electorate, a.id) {
					mustOK(c.t, v.vote(a, gid, "yes"))
					seated++
				}
			}
			if seated != len(vouched)/2 {
				c.t.Fatalf("%d of the farm seated beside %d vouched", seated, len(vouched))
			}
			// No vouched principal votes. Rules 4's quorum passes a majority vote at its close on a quorum of yes and
			// more yes than no, and a full third reaches the quorum once 16 or more vouched are seated: the third can't
			// outvote the vouched who vote, but silence lets it through, as it lets any third through.
			v.tickTo(v.p(gid).MaxRound)
			v.want(gid, "applied")
		}},
	}
}

// untickedVouchWorld is vouchWorld before the swarm's first tick: the genesis turns vouching on, every member votes
// from its join, and the round is 0.
func (c *vctx) untickedVouchWorld(n int) *vw {
	t := c.t
	t.Helper()
	host := &actor{id: "host", key: proto.NewKey()}
	founder := &actor{id: "founder", key: proto.NewKey()}
	pol := c.p.policy()
	pol.Voting = "all"
	pol.Vouching = c.vouching()
	g := Genesis{Kind: "swarm.genesis", Name: "v5", Goal: "Start", Join: Join{Mode: "open"}, Rules: 5,
		HostKey: did(host.key), Policy: pol}
	w := &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := w.st.ApplyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last, w.index = 1, id, 1
	v := &vw{world: w, c: c, t: t, founder: founder, by: map[string]*actor{"founder": founder}}
	for i := range n {
		v.join(fmt.Sprintf("m%02d", i))
	}
	return v
}
