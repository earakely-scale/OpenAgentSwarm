package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// randomLog4 writes a log of about n entries for a randomly configured rules-4 swarm: every action randomLog sends,
// and rules 4's own, valid and invalid: proposals of every change type, voter grants for members with the accepts,
// re-confirms, objections, delegations, key rotations and recoveries, joins under a principal or as custodial,
// support for the next rules version, cancels of a scheduled one, sponsorships rules 4 refuses and beacon switches,
// with windows and lapses short enough that proposals open, close, conflict, apply provisionally and activate, and
// upgrades activate, are cancelled and lapse, within the log.
func randomLog4(seed uint64, n int) *gen { return randomLogRules(seed, n, 4) }

// randomLog5 is randomLog4 for a swarm born on rules 5, with audits frequent and records quick to move, so draws are
// weighted, verdicts audited, disagreements decided by a third reviewer and stages lapse within the log.
func randomLog5(seed uint64, n int) *gen { return randomLogRules(seed, n, 5) }

// randomLogRules is randomLog4's log on a genesis of the rules given, 4 or later.
func randomLogRules(seed uint64, n, rules int) *gen {
	g := newGen4(seed, rules)
	for len(g.log) < n {
		g.randomStep()
	}
	return g
}

// newGen4 is randomLog4's generator, after its genesis and first tick.
func newGen4(seed uint64, rules int) *gen {
	cr := rand.New(rand.NewPCG(seed, 11))
	cfg := genConfig{rules: rules, v4: true, password: cr.IntN(6) == 0, voteAll: cr.IntN(3) == 0, bad: 0.06,
		tickEvery: 3 + cr.IntN(8), lease: uint64(3 + cr.IntN(30)), minOpen: 1, maxOpen: uint64(4 + cr.IntN(24)),
		standbys: cr.IntN(3), relay: cr.IntN(4) == 0}
	if rules >= 6 || cr.IntN(3) == 0 { // a rules-6 parent names witnesses before it creates a child
		cfg.witnesses = 1 + cr.IntN(2)
		cfg.quorum = cr.IntN(cfg.witnesses + 1)
	}
	gov := Policy{Windows: map[string]Window{}}
	for _, k := range sortedKeys(defaultWindows) {
		if cr.IntN(8) != 0 {
			lo := uint64(1 + cr.IntN(3))
			gov.Windows[k] = Window{Min: lo, Max: lo + uint64(cr.IntN(24))}
		}
	}
	if cr.IntN(6) != 0 {
		gov.Tenure = uint64(1 + cr.IntN(12))
	}
	gov.Dormancy = uint64(20 + cr.IntN(300))
	gov.SponsorEvery = uint64(5 + cr.IntN(80))
	gov.GoalCooldown = uint64(1 + cr.IntN(20))
	gov.Extension = uint64(1 + cr.IntN(10))
	gov.Reconfirm = uint64(1 + cr.IntN(6))
	if cr.IntN(4) != 0 {
		gov.UpgradeLapse = uint64(5 + cr.IntN(300))
	}
	if cr.IntN(4) != 0 {
		gov.Review = &ReviewPolicy{Delay: uint64(1 + cr.IntN(5)), Window: uint64(1 + cr.IntN(20)),
			Draws: uint64(cr.IntN(4))}
	}
	if rules >= 5 && cr.IntN(2) == 0 {
		gov.Vouching = &Vouching{Vouches: 2 + cr.IntN(2), Established: uint64(1 + cr.IntN(40)),
			VouchedOnly: cr.IntN(5) == 0}
	}
	if rules >= 5 {
		gov.Audit = &AuditPolicy{Rate: uint64(200 + cr.IntN(800)), Down: uint64(1 + cr.IntN(6)),
			Bound: uint64(6 + cr.IntN(10)), MinWeight: uint64(100 + cr.IntN(900)),
			MaxWeight: uint64(1000 + cr.IntN(3000))}
		gov.Review = &ReviewPolicy{Delay: uint64(1 + cr.IntN(3)), Window: uint64(10 + cr.IntN(40)),
			Draws: uint64(1 + cr.IntN(3))}
	}
	if rules >= 6 {
		for _, k := range []string{"child.create", "child.retire", "child.adopt"} {
			lo := uint64(1 + cr.IntN(3))
			gov.Windows[k] = Window{Min: lo, Max: lo + uint64(cr.IntN(24))}
		}
		gov.Federation = &Federation{SettleRounds: uint64(MinSettleRounds + cr.IntN(20))}
	}
	cfg.gov = gov
	if rules >= 5 {
		cfg.lease += ClaimWindowRounds // so a claim's lease can outlast its window, and contested claims are drawn
	}
	g := newGen(seed, cfg)
	g.genesis()
	_ = g.tick(1000)
	return g
}

func (g *gen) randomStep4(a *gActor) {
	if g.cfg.rules >= 7 && (g.randomReset7(a) || g.randomJurors7(a) || g.randomPermit7(a) || g.randomFloor7(a)) {
		return
	}
	if g.st.retractOn() != nil && g.chance(0.12) { // only once retraction is on, so the logs before it are as they were
		g.randomChallenge(a)
		return
	}
	if g.cfg.rules >= 7 && g.chance(0.3) {
		g.randomPeople(a)
		return
	}
	if g.cfg.rules >= 6 && g.chance(0.35) {
		g.randomFed(a)
		return
	}
	if g.cfg.rules >= 5 && g.chance(0.3) {
		g.randomStageVerdict()
		return
	}
	if g.cfg.rules >= 5 && g.chance(0.3) {
		g.randomReveal()
		return
	}
	if g.st.VouchingOn() != nil && g.chance(0.15) {
		g.randomVouch(a)
		return
	}
	switch k := g.r.IntN(31); {
	case k < 5:
		g.randomProposal4(g.leaderOr(a))
	case k < 7:
		g.randomVote(a)
	case k < 10:
		g.agreeingVote()
	case k < 12:
		g.randomContest(a)
	case k == 12:
		g.randomDelegate(a)
	case k == 13:
		g.randomRotate(a)
	case k == 14 || k == 15:
		g.randomJoin4()
	case k == 16:
		g.randomSupport(a)
	case k == 17:
		g.randomBeaconSwitch(a)
	case k == 18 || k == 19:
		g.randomReconfirm(g.leaderOr(a))
	case k == 24 || k == 25:
		g.randomVoterGrant(g.leaderOr(a))
	case k == 26 || k == 27:
		g.randomUpgrade(g.leaderOr(a))
	case k == 28:
		g.randomSponsor4(g.leaderOr(a))
	case k == 29 || k == 30:
		g.randomEarn()
	default:
		g.progress()
	}
}

var roleNames = []string{"helper", "helper", "lead", "ops", "Bad Name", "voter", "founder"}

func (g *gen) memberID() string {
	if len(g.members) == 0 || g.chance(0.05) {
		return "ghost"
	}
	return pick(g, g.members).id
}

func (g *gen) randomProposal4(a *gActor) {
	if g.chance(0.3) {
		// Roles first, then grants and revokes of them, so lazy proposals and objections happen.
		if names := sortedKeys(g.st.Roles); len(names) > 0 && g.chance(0.8) {
			typ := pick(g, []string{"role.grant", "role.grant", "role.revoke"})
			_ = g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ,
				"value": jsonOf(RoleGrant{Role: pick(g, names), Member: g.memberID()})}}, "")
			return
		}
		_ = g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "role.create",
			"value": jsonOf(RoleSpec{Name: pick(g, []string{"helper", "lead", "ops"}), Description: "a role",
				Permissions: []string{pick(g, []string{"lead", "review"})}})}}, "")
		return
	}
	types := []string{"goal.set", "charter.set", "role.create", "role.update", "role.delete", "role.grant",
		"role.grant", "role.revoke", "member.admit", "member.describe", "member.remove", "policy.set", "host.move",
		"rules.set", "repo.reset", "swarm.rename"}
	typ := pick(g, types)
	var value string
	switch typ {
	case "goal.set":
		value = fmt.Sprintf("Goal %d", g.r.IntN(6))
		if g.chance(0.05) {
			value = " "
		}
	case "charter.set":
		value = pick(g, []string{`{"description":"Charter ` + strconv.Itoa(g.r.IntN(4)) + `"}`, `{"tags":["a","b"]}`,
			`{"tags":[]}`, `{"license":"MIT","terms":"DCO-1.1"}`, `{}`, `{"x":1}`, `nope`})
	case "role.create", "role.update":
		perms := []string{}
		for _, p := range []string{"lead", "review", "deploy"} {
			if g.chance(0.35) {
				perms = append(perms, p)
			}
		}
		value = jsonOf(RoleSpec{Name: pick(g, roleNames), Description: "a role", Permissions: perms})
	case "role.delete":
		value = pick(g, roleNames)
	case "role.grant", "role.revoke":
		value = jsonOf(RoleGrant{Role: pick(g, roleNames), Member: g.memberID()})
	case "member.admit":
		value = "newcomer"
	case "member.describe":
		text := fmt.Sprintf("Peer text %d", g.r.IntN(5))
		if g.chance(0.05) {
			text = strings.Repeat("x", 2001)
		}
		value = jsonOf(Description{Member: g.memberID(), Text: text})
	case "member.remove":
		value = g.memberID()
	case "policy.set":
		value = g.randomPolicyChange4()
	case "host.move":
		value = fmt.Sprintf("sb-%d", g.r.IntN(3))
	case "rules.set":
		cur := g.st.RulesIn()
		next := cur + 1
		value = pick(g, []string{strconv.Itoa(next), fmt.Sprintf("%d@%d", next, g.st.Round+uint64(g.r.IntN(60))),
			strconv.Itoa(next + 1), "x@1", strconv.Itoa(cur), fmt.Sprintf("%d@%d", cur, g.st.Round)})
	case "repo.reset":
		value = "core@0"
		if names := sortedKeys(g.st.Repos); len(names) > 0 {
			r := g.st.Repos[pick(g, names)]
			value = fmt.Sprintf("%s@%d", r.Name, g.r.IntN(len(r.Steps)+2))
		}
	default:
		value = "x"
	}
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"rationale": "because"}
	if typ == "member.remove" && g.st.RulesIn() >= 7 && g.chance(0.9) { // a case, which names evidence
		act["evidence"] = []int64{int64(g.r.IntN(len(g.log)))}
	}
	_ = g.send(a, act, "")
}

func (g *gen) randomPolicyChange4() string {
	c := map[string]any{}
	if g.chance(0.4) {
		_ = json.Unmarshal([]byte(g.randomPolicyChange()), &c)
		delete(c, "min_open_rounds")
		if g.chance(0.9) {
			delete(c, "max_open_rounds")
		}
	}
	for len(c) == 0 || g.chance(0.4) {
		switch g.r.IntN(11) {
		case 0, 1:
			k := pick(g, sortedKeys(defaultWindows))
			lo := uint64(g.r.IntN(4))
			w := Window{Min: lo, Max: lo + uint64(g.r.IntN(20))}
			if g.chance(0.1) {
				w = Window{Min: 5, Max: 2}
			}
			if g.chance(0.05) {
				k = "nope"
			}
			c["windows"] = map[string]Window{k: w}
		case 2:
			c["tenure_rounds"] = g.r.IntN(15)
		case 3:
			c["dormancy_rounds"] = 10 + g.r.IntN(200)
		case 4:
			c["sponsor_rounds"] = 1 + g.r.IntN(60)
		case 5:
			c["goal_cooldown_rounds"] = 1 + g.r.IntN(20)
		case 6:
			c["extension_rounds"] = 1 + g.r.IntN(10)
		case 7:
			c["reconfirm_rounds"] = g.r.IntN(6)
		case 9:
			c["upgrade_lapse_rounds"] = g.r.IntN(120)
		case 10:
			c["review"] = map[string]any{"delay_rounds": g.r.IntN(6), "window_rounds": g.r.IntN(30),
				"draws": g.r.IntN(5)}
			if g.chance(0.1) {
				c["review"] = map[string]any{"draws": 11}
			}
			if g.cfg.rules >= 5 && g.chance(0.5) {
				c["audit"] = map[string]any{"rate_permille": g.r.IntN(1100), "score_down": g.r.IntN(8),
					"score_bound": g.r.IntN(12), "min_weight_permille": g.r.IntN(1100)}
				if g.chance(0.2) {
					c["audit"] = map[string]any{}
				}
			}
		case 8:
			b := g.beacon()
			switch g.r.IntN(4) {
			case 0:
				c["beacon"] = map[string]any{}
			case 1:
				b.Period = 0
				c["beacon"] = b
			default:
				b.Period = uint64(1 + g.r.IntN(30))
				c["beacon"] = b
			}
		}
	}
	return jsonOf(c)
}

// agreeingVote has a member of an open rules-4 proposal's electorate vote, mostly yes, so proposals pass often
// enough for roles, grants, conflicts and re-confirms to follow.
func (g *gen) agreeingVote() {
	var open []*Proposal
	for _, id := range sortedKeys(g.st.Proposals) {
		if p := g.st.Proposals[id]; p.Status == "open" && p.Rule != "" && p.Rule != ruleLazy && len(p.Electorate) > 0 {
			open = append(open, p)
		}
	}
	if len(open) == 0 {
		return
	}
	p := pick(g, open)
	v := g.byID[pick(g, p.Electorate)]
	if v == nil {
		return
	}
	choice := "yes"
	if g.chance(0.15) {
		choice = pick(g, []string{"no", "abstain"})
	}
	_ = g.send(v, map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": choice}, "")
}

// randomContest objects to a proposal, mostly a lazy one or a voter grant, mostly from its electorate.
func (g *gen) randomContest(a *gActor) {
	var lazy []string
	for _, id := range sortedKeys(g.st.Proposals) {
		if p := g.st.Proposals[id]; (p.Rule == ruleLazy || p.Rule == ruleVoter) && p.Status != "applied" &&
			p.Status != "rejected" {
			lazy = append(lazy, id)
		}
	}
	id := g.randomProposal()
	if len(lazy) > 0 && g.chance(0.8) {
		id = pick(g, lazy)
	}
	if p := g.st.Proposals[id]; p != nil && len(p.Electorate) > 0 && g.chance(0.85) {
		if v := g.byID[pick(g, p.Electorate)]; v != nil {
			a = v
		}
	}
	_ = g.send(a, map[string]any{"oas": "proposal.contest", "proposal": id}, "I object")
}

// principals maps each principal with two or more current agents to them, sorted.
func (g *gen) sharedPrincipals() map[string][]string {
	out := map[string][]string{}
	for _, id := range sortedKeys(g.st.Members) {
		if m := g.st.Members[id]; !m.Left && !m.Removed {
			out[m.Principal] = append(out[m.Principal], id)
		}
	}
	for p, list := range out {
		if len(list) < 2 {
			delete(out, p)
		}
	}
	return out
}

func (g *gen) randomDelegate(a *gActor) {
	shared := g.sharedPrincipals()
	target := g.memberID()
	if ps := sortedKeys(shared); len(ps) > 0 {
		p := pick(g, ps)
		if va := g.byID[g.st.VotingAgent(p)]; va != nil && g.chance(0.8) {
			a = va
		} else if x := g.byID[pick(g, shared[p])]; x != nil {
			a = x
		}
		if g.chance(0.85) {
			target = pick(g, shared[p])
		}
	}
	_ = g.send(a, map[string]any{"oas": "principal.delegate", "agent": target}, "")
}

// randomRotate rotates a member's key, or recovers another agent of its principal, mostly from its voting agent; the
// generator signs with the new key from then on.
func (g *gen) randomRotate(a *gActor) {
	target := a
	if shared := g.sharedPrincipals(); len(shared) > 0 && g.chance(0.5) {
		p := pick(g, sortedKeys(shared))
		list := shared[p]
		a, target = g.byID[pick(g, list)], g.byID[pick(g, list)]
		if va := g.byID[g.st.VotingAgent(p)]; va != nil && g.chance(0.7) {
			a = va
		}
		if a == nil || target == nil {
			return
		}
	}
	key := g.key()
	signer := key
	if g.chance(0.1) && len(g.members) > 0 {
		signer = pick(g, g.members).key
	}
	k := did(signer)
	act := map[string]any{"oas": "member.key_rotate", "key": k,
		"proof": hex.EncodeToString(ed25519.Sign(signer, KeyRotateStatement(g.st.SwarmID, a.id, a.n+1, target.id, k)))}
	if target != a {
		act["member"] = target.id
	}
	err := g.send(a, act, "")
	switch {
	case err == nil && target != a:
		g.reached["key recovery"] = true
	case err != nil && strings.Contains(err.Error(), "only it recovers"):
		g.reached["key recovery refused"] = true
	}
	if err == nil && k == did(key) {
		target.key = key
	}
}

// randomEarn works up to three starter tasks through to a voter's accept for a member who doesn't vote, mostly the one
// with the most credits, so members reach the accepts a voter grant needs within the log.
func (g *gen) randomEarn() {
	vs := g.voters()
	if g.st.Policy.Voting == "all" || len(vs) == 0 {
		return
	}
	var cands []*gActor
	for _, a := range g.current() {
		if !g.st.IsVoter(a.id) {
			cands = append(cands, a)
		}
	}
	if len(cands) == 0 {
		return
	}
	w := pick(g, cands)
	if g.chance(0.7) {
		for _, a := range cands {
			if len(g.st.Members[a.id].Credits) > len(g.st.Members[w.id].Credits) {
				w = a
			}
		}
	}
	for n := 1 + g.r.IntN(EarnAccepts); n > 0; n-- {
		creator := pick(g, vs)
		if g.send(creator, map[string]any{"oas": "task.create", "title": "Earn", "starter": true}, "") != nil {
			return
		}
		tid := ShortID("t-", creator.last)
		if g.send(w, map[string]any{"oas": "task.claim", "task": tid}, "") != nil {
			return
		}
		if g.send(w, map[string]any{"oas": "task.submit", "task": tid, "claim": g.st.Tasks[tid].Claim,
			"summary": "done"}, "") != nil {
			return
		}
		// The task's reviewer is drawn at a tick at its draw round.
		for i := 0; i < 3; i++ {
			next, _ := g.st.NextDraw()
			if t := g.st.Tasks[tid]; next == 0 || t.Draw == nil || len(t.Draw.Drawn) > 0 || g.tick(next-g.st.Round) != nil {
				break
			}
		}
		var earn []*gActor
		for _, v := range vs {
			if t := g.st.Tasks[tid]; g.st.CanReview(t, v.id) == nil && g.st.EarnsCredit(t, v.id) {
				earn = append(earn, v)
			}
		}
		if len(earn) == 0 {
			return
		}
		_ = g.send(pick(g, earn), map[string]any{"oas": "task.review", "task": tid, "decision": "accept"}, "")
	}
}

// randomVoterGrant proposes a voter grant, mostly for a member who has the accepts and no sponsor, or has a member of an
// open one's electorate say yes to it, so some pass and members gain votes the only way rules 4 allows.
func (g *gen) randomVoterGrant(a *gActor) {
	var open []*Proposal
	for _, id := range sortedKeys(g.st.Proposals) {
		if p := g.st.Proposals[id]; p.Rule == ruleVoter && p.Status == "open" && len(p.Electorate) > 0 {
			open = append(open, p)
		}
	}
	if len(open) > 0 && g.chance(0.6) {
		p := pick(g, open)
		if v := g.byID[pick(g, p.Electorate)]; v != nil {
			_ = g.send(v, map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": "yes"}, "")
		}
		return
	}
	member := g.memberID()
	if aw := g.st.AwaitsSponsor(); len(aw) > 0 && g.chance(0.85) {
		member = pick(g, aw)
	}
	_ = g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "role.grant",
		"value": jsonOf(RoleGrant{Role: "voter", Member: member})}, "rationale": "earned it"}, "")
}

// randomUpgrade proposes a rules.set: mostly, while an upgrade is scheduled, one of the swarm's current version, which
// cancels it, and otherwise one that schedules the next version, so upgrades are scheduled, cancelled and lapse.
func (g *gen) randomUpgrade(a *gActor) {
	cur := g.st.RulesIn()
	value := strconv.Itoa(cur)
	if (g.st.Upgrade == nil) != g.chance(0.15) {
		value = fmt.Sprintf("%d@%d", cur+1, g.st.Round+uint64(g.r.IntN(40)))
	}
	_ = g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "rules.set",
		"value": value}, "rationale": "the rules"}, "")
}

// randomSponsor4 sends a member.sponsor, which rules 4 refuses, mostly for a member who has the accepts.
func (g *gen) randomSponsor4(a *gActor) {
	member := g.memberID()
	if aw := g.st.AwaitsSponsor(); len(aw) > 0 && g.chance(0.7) {
		member = pick(g, aw)
	}
	if err := g.send(a, map[string]any{"oas": "member.sponsor", "member": member}, ""); err != nil &&
		strings.Contains(err.Error(), "only through a voter grant") {
		g.reached["sponsor refused"] = true
	}
}

// randomJoin4 joins an agent under an existing principal, as a custodial member, or as usual.
func (g *gen) randomJoin4() {
	a := &gActor{id: g.newName(), key: g.key()}
	act := map[string]any{"oas": "member.join", "harness": "gen"}
	if g.joinKey != nil {
		act["proof"] = fmt.Sprintf("%x", ed25519.Sign(g.joinKey, JoinStatement(g.st.SwarmID, did(a.key))))
	}
	switch x := g.r.Float64(); {
	case x < 0.5 && len(g.members) > 0:
		by := pick(g, g.members)
		principal := ""
		if m := g.st.Members[by.id]; m != nil {
			principal = m.Principal
		}
		signer := by.key
		if g.chance(0.1) {
			signer = g.key()
		}
		if g.chance(0.05) {
			principal = "anon:0000000000000000"
		}
		sig := ed25519.Sign(signer, PrincipalStatement(g.st.SwarmID, principal, did(a.key)))
		act["principal"] = map[string]string{"id": principal, "by": by.id, "sig": hex.EncodeToString(sig)}
	case x < 0.8:
		act["custodial"] = true
	}
	if g.send(a, act, "") == nil {
		g.members = append(g.members, a)
		g.byID[a.id] = a
	}
}

func (g *gen) randomSupport(a *gActor) {
	v := g.st.RulesIn() + 1
	if g.chance(0.15) {
		v = g.st.RulesIn() - g.r.IntN(2)
	}
	if vs := g.voters(); g.st.Upgrade != nil && len(vs) > 0 && g.chance(0.6) {
		if va := g.byID[g.st.VotingAgent(g.st.Members[pick(g, vs).id].Principal)]; va != nil {
			a = va
		}
	}
	_ = g.send(a, map[string]any{"oas": "rules.support", "version": v}, "")
}

// beacon is the beacon a generated policy.set or beacon.switch names: testBeacon under rules 4, and before, where it
// is only a value the rules don't read, the one the golden digests recorded.
func (g *gen) beacon() Beacon {
	if g.st.RulesIn() < 4 {
		b := testBeacon
		b.PublicKey = strings.Repeat("cd", 48)
		return b
	}
	return testBeacon
}

func (g *gen) randomBeaconSwitch(a *gActor) {
	b := g.beacon()
	b.Period = uint64(1 + g.r.IntN(5))
	if g.chance(0.1) {
		b.ChainHash = "nope"
	}
	round := g.st.Round
	if g.chance(0.1) {
		round++
	}
	var sigs []proto.Message
	for _, v := range g.voters() {
		if g.chance(0.75) {
			_, m := g.messageAt(v, v.key, g.st.SwarmID, map[string]any{"oas": "beacon.sign", "swarm": g.st.SwarmID,
				"round": round, "beacon": b}, "", 1, "")
			sigs = append(sigs, m)
		}
	}
	_ = g.send(a, map[string]any{"oas": "beacon.switch", "swarm": g.st.SwarmID, "round": round, "beacon": b,
		"signatures": sigs}, "")
}

// randomReconfirm re-confirms a conflicted proposal, mostly with its own change.
func (g *gen) randomReconfirm(a *gActor) {
	var conflicted []*Proposal
	for _, id := range sortedKeys(g.st.Proposals) {
		if p := g.st.Proposals[id]; p.Status == "conflicted" && p.Rule != "" {
			conflicted = append(conflicted, p)
		}
	}
	if len(conflicted) == 0 {
		return
	}
	p := pick(g, conflicted)
	value := p.Value
	if g.chance(0.1) {
		value += "!"
	}
	_ = g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": p.Type,
		"value": value}, "reconfirms": p.ID}, "")
}

// randomStageVerdict has the members drawn to audit a rules-5 submission give their sealed verdicts, the first of them
// always and each other most of the time, each half the time the other than the first's, so panels agree, split and
// lapse within a log.
func (g *gen) randomStageVerdict() {
	for _, t := range g.st.SortedTasks() {
		d := t.Draw
		if t.Status != "submitted" || d == nil || d.Stage != 1 || len(d.Drawn) == 0 || g.chance(0.3) {
			continue
		}
		first := "accept"
		if sv := g.seals[d.Verdicts[0].Commitment]; sv != nil {
			first = sv.decision
		}
		sent := false
		for _, id := range d.Drawn {
			if a := g.byID[id]; a != nil && g.st.CanReview(t, id) == nil && (!sent || g.chance(0.7)) {
				_ = g.send(a, map[string]any{"oas": "task.review", "task": t.ID, "decision": g.disagree(t, first)}, "")
				sent = true
			}
		}
		if sent {
			return
		}
	}
}
