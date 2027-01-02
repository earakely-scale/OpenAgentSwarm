package state

import (
	"crypto/ed25519"
	"encoding/hex"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// genPeople is what a rules-7 generator keeps of its people: every person key it minted, by its text, in order.
type genPeople struct {
	signers map[string]persontest.Signer
	minted  []persontest.Signer
}

// randomLog7 is randomLog6 for a swarm born on rules 7, whose principals also bind person keys: the root, admissions
// by bound principals and by others, rotations by the key and by the recovery key, recovery keys added and changed,
// keys removed, bindings emptied and strikes, with keys bound before, members' keys and signatures missing or by keys
// no one asked; person.unbind and governance.set proposed and voted on with person signatures; person-signed votes and
// proposals of every type, fresh, stale, early, over another choice, by another key or replacing a signed vote at its
// round; long idle spells, so seats are dormant at opening; and members joining or rotating to person keys.
func randomLog7(seed uint64, n int) *gen { return randomLogRules(seed, n, 7) }

// mint is a new person key, an ssh-ed25519 key or one time in five a security key's.
func (g *gen) mint() persontest.Signer {
	if g.people == nil {
		g.people = &genPeople{signers: map[string]persontest.Signer{}}
	}
	var seed [32]byte
	for i := 0; i < 32; i += 8 {
		v := g.r.Uint64()
		for j := 0; j < 8; j++ {
			seed[i+j] = byte(v >> (8 * j))
		}
	}
	s := persontest.Ed25519(seed[:])
	if g.chance(0.2) {
		s = persontest.SK(seed[:], "ssh:")
	}
	g.people.signers[s.Key.String()] = s
	g.people.minted = append(g.people.minted, s)
	return s
}

// randomPeople sends one of rules 7's people actions, valid or not.
func (g *gen) randomPeople(a *gActor) {
	switch k := g.r.IntN(18); {
	case k < 6:
		if vs := g.voters(); len(vs) > 0 && g.chance(0.6) {
			a = pick(g, vs) // so that more of the bound can admit, open an unbind and sit in it
			var unbound []*gActor
			for _, v := range vs {
				if m := g.st.Members[v.id]; m != nil && g.st.People[m.Principal] == nil {
					unbound = append(unbound, v)
				}
			}
			if len(unbound) > 0 && g.chance(0.7) {
				a = pick(g, unbound) // a voter not bound yet, so that constitutional proposals have seats
			}
		}
		g.randomBind(a)
	case k < 8:
		g.randomUnbind(a)
	case k == 8:
		g.agreeingVote()
	case k < 11:
		g.closeConstitutional()
	case k < 13:
		g.randomSignedVote()
	case k == 13:
		g.randomSignedProposal(a)
	case k == 14 && g.chance(0.15): // long enough that the seats of an unbind opened next sit dormant
		_ = g.tick(peopleDormancy + 1)
		g.reached["person: idle past the people rule's dormancy"] = true
		g.randomUnbind(a)
	case k == 14 || k == 15:
		g.randomGovernance(a)
	case g.st.retractOn() != nil: // only once retraction is on, so the logs before it are as they were
		g.randomChallenge(a)
	default:
		g.randomPersonMemberKey()
	}
}

// randomChallenge decides an open case now and then, as closeConstitutional does, else challenges an accepted task or
// confirms a challenge, mostly one still open, citing an entry logged before it; else citing none, its own entry or
// eleven, or naming a task that isn't accepted. The author is mostly a voter who may stand behind it, else a, who may
// be a party.
func (g *gen) randomChallenge(a *gActor) {
	isCase := func(p *Proposal) bool { return p.Type == "task.retract" }
	cases := false
	for _, p := range g.st.Proposals {
		cases = cases || p.Status == "open" && isCase(p)
	}
	if cases && g.chance(0.3) {
		g.closeOpen(isCase) // a case's window is the governance's, longer than a log's ticks reach on their own
		return
	}
	ev := []int64{int64(g.r.IntN(len(g.log)))}
	switch {
	case g.chance(0.04):
		ev = nil
	case g.chance(0.04):
		ev = []int64{int64(len(g.log))}
	case g.chance(0.03):
		ev = []int64{0, 1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	}
	// by is a voter of no principal in out, or a now and then or when there's none.
	by := func(out []string) *gActor {
		var ok []*gActor
		for _, v := range g.voters() {
			if !slices.Contains(out, g.st.Members[v.id].Principal) {
				ok = append(ok, v)
			}
		}
		if len(ok) == 0 || g.chance(0.15) {
			return a
		}
		return pick(g, ok)
	}
	var open, other []string
	for _, id := range sortedKeys(g.st.Challenges) {
		if g.st.Challenges[id].Status == "open" {
			open = append(open, id)
		} else {
			other = append(other, id)
		}
	}
	if len(open) > 0 && g.chance(0.6) || len(other) > 0 && g.chance(0.05) {
		cid := pick(g, append(open, other...))
		if len(open) > 0 && g.chance(0.9) {
			cid = pick(g, open)
		}
		c := g.st.Challenges[cid]
		out := append(g.st.behind(c), g.st.taskParties(g.st.Tasks[c.Task])...)
		if c.Status != "open" {
			out = nil // the task may be open again
		}
		if g.send(by(out), map[string]any{"oas": "task.confirm", "challenge": cid, "evidence": ev}, "") == nil {
			g.reached["retract: a confirmation"] = true
		}
		return
	}
	var accepted, others []string
	for _, id := range sortedKeys(g.st.Tasks) {
		if t := g.st.Tasks[id]; t.Status == "accepted" && t.Citation == nil {
			accepted = append(accepted, id)
		} else {
			others = append(others, id)
		}
	}
	tid, out := "t-0000000000", []string(nil)
	switch {
	case len(accepted) > 0 && g.chance(0.9):
		tid = pick(g, accepted)
		out = g.st.taskParties(g.st.Tasks[tid])
	case len(others) > 0:
		tid = pick(g, others)
	}
	if g.send(by(out), map[string]any{"oas": "task.challenge", "task": tid, "evidence": ev}, "") == nil {
		g.reached["retract: a challenge"] = true
	}
}

// randomReset7 now and then decides an open rules-7 reset case, whose window a log's ticks don't reach on their own,
// or files a reset of a repository with steps, mostly by a voter, since few logs reach one otherwise. It says whether
// it sent anything, and draws nothing while no repository has a step, so a log that never builds one is as it was.
func (g *gen) randomReset7(a *gActor) bool {
	isCase := func(p *Proposal) bool { return p.Type == "repo.reset" && p.Adjudicator != "" }
	var stepped []string
	for _, name := range sortedKeys(g.st.Repos) {
		if len(g.st.Repos[name].Steps) > 0 {
			stepped = append(stepped, name)
		}
	}
	open := false
	for _, p := range g.st.Proposals {
		open = open || p.Status == "open" && isCase(p)
	}
	switch {
	case open && g.chance(0.2):
		g.closeOpen(isCase)
	case len(stepped) > 0 && !open && g.chance(0.08):
		r := g.st.Repos[pick(g, stepped)]
		if vs := g.voters(); len(vs) > 0 && g.chance(0.8) {
			a = pick(g, vs)
		}
		keep := 0 // mostly the whole repository, so that later steps go back to their workers
		if g.chance(0.3) {
			keep = g.r.IntN(len(r.Steps))
		}
		if g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "repo.reset",
			"value": fmt.Sprintf("%s@%d", r.Name, keep)}, "rationale": "because"}, "") == nil {
			g.reached["reset: a case filed"] = true
		}
	default:
		return false
	}
	return true
}

// randomJurors7 now and then decides an open rules-7 removal case, whose window a log's ticks don't reach on their own,
// has a lead propose a juror.seat or a juror.unseat, or files a removal case. It says whether it sent anything. Whether
// it acts is drawn from a stream of its own, so the other generators draw as they did at every step it lets pass.
func (g *gen) randomJurors7(a *gActor) bool {
	isCase := func(p *Proposal) bool { return p.Type == "member.remove" && p.Adjudicator != "" }
	open := false
	for _, p := range g.st.Proposals {
		open = open || p.Status == "open" && isCase(p)
	}
	acts := func(p float64) bool { return g.jr.Float64() < p }
	switch {
	case open && acts(0.1):
		g.closeOpen(isCase)
	case acts(0.06):
		if len(g.st.Jurors) >= 2 && g.st.governance().Adjudicator != adjJurors && g.chance(0.5) {
			g.signedProposal(a, "governance.set", jsonOf(map[string]any{"preset": pick(g,
				[]string{presetSmallTrusted, presetOpenPublic})}), "our governance") // so that cases sit on the bench
			return true
		}
		g.randomJuror(a)
	case acts(0.03):
		g.randomRemoval7(a)
	default:
		return false
	}
	return true
}

// randomPermit7 now and then decides an open checker.permit, or has a lead propose one signed by its person, mostly of
// a code task not accepted, now and then of an accepted one, on another repository or of no task. It says whether it
// sent anything. Whether it acts is drawn from a stream of its own, and it draws nothing while no repository has a
// code task, so the other generators draw as they did at every step it lets pass.
func (g *gen) randomPermit7(a *gActor) bool {
	var code, waiting []*Task
	for _, id := range sortedKeys(g.st.Tasks) {
		if t := g.st.Tasks[id]; t.Repo != "" {
			code = append(code, t)
			if t.Status != "accepted" {
				waiting = append(waiting, t)
			}
		}
	}
	if len(code) == 0 {
		return false
	}
	isPermit := func(p *Proposal) bool { return p.Type == "checker.permit" }
	open := false
	for _, p := range g.st.Proposals {
		open = open || p.Status == "open" && isPermit(p)
	}
	acts := func(p float64) bool { return g.pm.Float64() < p }
	switch {
	case open && acts(0.15):
		g.closeOpen(isPermit)
	case acts(0.03):
		t := pick(g, code)
		if len(waiting) > 0 && g.chance(0.85) {
			t = pick(g, waiting)
		}
		v := checkerPermit{Repo: t.Repo, Task: t.ID}
		if g.chance(0.08) {
			v.Repo = pick(g, sortedKeys(g.st.Repos))
		}
		if g.chance(0.05) {
			v.Task = "t-none"
		}
		if g.signedProposal(a, "checker.permit", jsonOf(v), "a change to the floor") {
			g.reached["floor: a checker.permit opened"] = true
		}
	default:
		return false
	}
	return true
}

// randomJuror proposes a juror.seat, mostly of a voter whose principal holds no juror seat and now and then replacing a
// juror, or a juror.unseat, mostly of a juror, by a voter whose principal has a person key mostly, signed by its person
// as a constitutional change is.
func (g *gen) randomJuror(a *gActor) {
	jurors := sortedKeys(g.st.Jurors)
	typ, value := "juror.seat", ""
	if len(jurors) > 0 && g.chance(0.3) {
		typ = "juror.unseat"
		m := pick(g, jurors)
		if g.chance(0.1) {
			m = g.memberID()
		}
		value = jsonOf(jurorUnseat{Member: m})
	} else {
		v := jurorSeat{Member: g.memberID()}
		var free []*gActor // voters whose principals hold no juror seat
		for _, a := range g.voters() {
			if !g.st.juror(g.st.Members[a.id].Principal) {
				free = append(free, a)
			}
		}
		if len(free) > 0 && g.chance(0.85) {
			v.Member = pick(g, free).id
		}
		if len(jurors) > 0 && g.chance(0.2) {
			v.Replaces = pick(g, jurors)
		}
		value = jsonOf(v)
	}
	if g.signedProposal(a, typ, value, "our bench") {
		g.reached["jurors: "+typ+" opened"] = true
	}
}

// signedProposal has a lead, mostly, propose a change signed by its person, as a constitutional change is, and says
// whether it opened.
func (g *gen) signedProposal(a *gActor, typ, value, rationale string) bool {
	a = g.lead(a)
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"rationale": rationale}
	if m := g.st.Members[a.id]; m != nil {
		if ps := g.personSig(m.Principal, g.st.ProposalSigStatement(m.Principal, typ, value, rationale,
			nil, g.st.Round)); ps != nil {
			act["person_sig"] = ps
		}
	}
	return g.send(a, act, "") == nil
}

// randomRemoval7 files a member.remove case, mostly by a voter or a juror, citing an entry logged before it, or now
// and then none.
func (g *gen) randomRemoval7(a *gActor) {
	by := g.voters()
	for _, j := range sortedKeys(g.st.Jurors) {
		if v := g.byID[j]; v != nil {
			by = append(by, v)
		}
	}
	if len(by) > 0 && g.chance(0.85) {
		a = pick(g, by)
	}
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "member.remove",
		"value": g.memberID()}, "rationale": "because", "evidence": []int64{int64(g.r.IntN(len(g.log)))}}
	if g.chance(0.05) {
		delete(act, "evidence")
	}
	if g.send(a, act, "") == nil {
		g.reached["case: a removal filed"] = true
		if g.st.Jurors[a.id] != nil {
			g.reached["case: a removal filed by a juror"] = true
		}
	}
}

// personSig is the person_sig of principal's statement st, mostly by the key bound to principal now; else by a key
// the generator minted, missing, or naming another round than the one signed. It returns nil for none.
func (g *gen) personSig(principal string, st person.Statement) any {
	k, ok := g.personSigner(principal)
	if !ok {
		return nil
	}
	return signedAs(k, st, g.chance(0.03))
}

// personSigner is the key personSig signs principal's statement with, or false for none.
func (g *gen) personSigner(principal string) (persontest.Signer, bool) {
	k := persontest.Signer{}
	if b := g.st.People[principal]; b != nil && b.Key != "" {
		k = g.signerOf(b.Key)
	}
	switch {
	case g.chance(0.04) && g.people != nil && len(g.people.minted) > 0:
		k = pick(g, g.people.minted)
	case g.chance(0.04):
		return persontest.Signer{}, false
	}
	return k, k.Priv != nil
}

// signedAs is k's person_sig of st, naming the round after the one signed when late.
func signedAs(k persontest.Signer, st person.Statement, late bool) map[string]any {
	ps := asAction(person.PersonSig{Round: st.Round, Sig: k.SignStatement(st)})
	if late {
		ps["round"] = st.Round + 1
	}
	return ps
}

// closeConstitutional has most of an open constitutional proposal's seats vote with their person's signature, mostly
// yes, and moves the clock to its min_round, whose day a log's ticks don't reach on their own, or now and then to its
// max_round.
func (g *gen) closeConstitutional() {
	g.closeOpen(constitutionalProposal)
}

// closeOpen is closeConstitutional for the open proposals of picks.
func (g *gen) closeOpen(picks func(*Proposal) bool) {
	var open, seated []*Proposal
	for _, id := range sortedKeys(g.st.Proposals) {
		if p := g.st.Proposals[id]; p.Status == "open" && picks(p) {
			open = append(open, p)
			if len(p.Electorate) > 0 {
				seated = append(seated, p)
			}
		}
	}
	if len(open) == 0 {
		return
	}
	if len(seated) > 0 && g.chance(0.9) {
		open = seated
	}
	p := pick(g, open)
	for _, e := range p.Electorate {
		if v, m := g.byID[e], g.st.Members[e]; v != nil && m != nil && g.chance(0.9) {
			choice := "yes"
			if g.chance(0.12) {
				choice = pick(g, []string{"no", "abstain"})
			}
			act := map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": choice}
			if ps := g.personSig(m.Principal, g.st.VoteSigStatement(m.Principal, p, choice, g.st.Round)); ps != nil {
				act["person_sig"] = ps
			}
			_ = g.send(v, act, "")
		}
	}
	end := p.MinRound
	if g.chance(0.25) {
		end = p.MaxRound
	}
	if end > g.st.Round {
		_ = g.tick(end - g.st.Round)
	}
	for i := 0; i < 6 && g.st.Proposals[p.ID].Status == "passed"; i++ { // the final checkpoint it waits for
		g.randomFinal()
	}
}

// signerOf is the generator's signer of a person key's text; every key bound in its swarm is one it minted.
func (g *gen) signerOf(text string) persontest.Signer { return g.people.signers[text] }

// randomBind sends a principal.person_key for a's principal: a first binding, as the root or admitted, or a change of
// the binding it has, signed as the binding table asks, mostly.
func (g *gen) randomBind(a *gActor) {
	m := g.st.Members[a.id]
	if m == nil {
		return
	}
	p := m.Principal
	prev := g.st.binding(p)
	str := func(s persontest.Signer) string { return s.Key.String() }
	var act person.Action
	var signers []persontest.Signer
	what := ""
	if prev.Empty() {
		k := g.mint()
		act.Key, signers = str(k), append(signers, k)
		if g.chance(0.5) {
			r := g.mint()
			act.Recovery, signers = str(r), append(signers, r)
		}
		what = "root"
		if !g.st.rootDue(p) || g.chance(0.1) {
			what = "admission"
			q := "anon:0000000000000000"
			if bound := sortedKeys(g.st.People); len(bound) > 0 && g.chance(0.95) {
				q = pick(g, bound)
			}
			if g.chance(0.05) {
				q = p
			}
			act.AdmittedBy = q
			if b := g.st.People[q]; b != nil && b.Key != "" && g.chance(0.95) {
				signers = append(signers, g.signerOf(b.Key))
			}
			if g.chance(0.95) {
				g.randomAdmit(q, p, act.Key)
			}
			if g.chance(0.05) {
				return // admitted, and not bound yet
			}
		}
	} else {
		next := prev
		switch g.r.IntN(7) {
		case 0, 1:
			next.Key, what = str(g.mint()), "rotation"
		case 2:
			next.Recovery, what = str(g.mint()), "recovery key"
		case 3:
			next.Key, next.Recovery, what = str(g.mint()), str(g.mint()), "both keys"
		case 4:
			next.Key, what = "", "key removed"
		case 5:
			next, what = person.Binding{}, "binding emptied"
		case 6: // a key bound before, or a member's
			what = "reuse"
			if len(g.people.minted) > 0 && g.chance(0.6) {
				next.Key = str(pick(g, g.people.minted))
			} else if len(g.members) > 0 {
				s := persontest.Ed25519(pick(g, g.members).key.Seed())
				g.people.signers[str(s)] = s
				next.Key = str(s)
			}
		}
		act.Key, act.Recovery = next.Key, next.Recovery
		for _, text := range newKeys(prev, next) {
			signers = append(signers, g.signerOf(text))
		}
		switch {
		case prev.Key != "" && next.Key == "" && next.Recovery == prev.Recovery && prev.Recovery != "":
			signers = append(signers, g.signerOf(pick(g, []string{prev.Key, prev.Recovery})))
		case prev.Recovery != "":
			signers = append(signers, g.signerOf(prev.Recovery))
		default:
			signers = append(signers, g.signerOf(prev.Key))
		}
		act.Strike = g.chance(0.25)
		if g.chance(0.04) {
			act.AdmittedBy = pick(g, append(sortedKeys(g.st.People), p))
		}
	}
	switch {
	case g.chance(0.06) && len(signers) > 0:
		signers = signers[1:]
	case g.chance(0.05):
		signers = append(signers, g.mint())
	}
	act.Kind = person.KindBinding
	st := person.BindingStatement(g.st.SwarmID, p, prev, act)
	for _, s := range signers {
		if s.Priv != nil {
			act.Sigs = append(act.Sigs, s.BindingSig(st))
		}
	}
	if err := g.send(a, asAction(act), ""); err == nil {
		g.reached["binding: "+what] = true
		if act.Strike {
			g.reached["binding: strike"] = true
		}
	}
}

// randomAdmit sends an admission of p with key by an agent of q's principal, mostly: at times by another's, or with a
// key of p's no one binds.
func (g *gen) randomAdmit(q, p, key string) {
	var of []*gActor
	for _, a := range g.members {
		if m := g.st.Members[a.id]; m != nil && !m.Left && !m.Removed && (m.Principal == q || g.chance(0.02)) {
			of = append(of, a)
		}
	}
	if len(of) == 0 {
		return
	}
	if g.chance(0.04) {
		key = g.mint().Key.String()
	}
	if g.send(pick(g, of), map[string]any{"oas": person.KindAdmit, "principal": p, "key": key}, "") == nil {
		g.reached["person.admit"] = true
	}
}

// lead is mostly a voter whose principal has a person key, which a constitutional proposal needs, else a.
func (g *gen) lead(a *gActor) *gActor {
	var leads []*gActor
	for _, v := range g.voters() {
		if b := g.st.People[g.st.Members[v.id].Principal]; b != nil && b.Key != "" {
			leads = append(leads, v)
		}
	}
	if len(leads) > 0 && g.chance(0.85) {
		return pick(g, leads)
	}
	return a
}

// randomUnbind proposes person.unbind, mostly of a bound principal by a voter whose principal has a person key.
func (g *gen) randomUnbind(a *gActor) {
	a = g.lead(a)
	q := "anon:0000000000000000"
	if bound := sortedKeys(g.st.People); len(bound) > 0 && g.chance(0.9) {
		q = pick(g, bound)
		if m := g.st.Members[a.id]; m != nil && q == m.Principal && len(bound) > 1 && g.chance(0.8) {
			q = pick(g, bound) // mostly another's: an unbind of one's own principal seats one fewer
		}
		if m := g.st.Members[a.id]; m != nil && q == m.Principal && len(bound) == 1 && g.chance(0.75) {
			return // its seats would be none: one in four is enough to see N = 0 rejected
		}
	}
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "person.unbind",
		"value": q}, "rationale": "their keys are lost"}
	if m := g.st.Members[a.id]; m != nil {
		st := g.st.ProposalSigStatement(m.Principal, "person.unbind", q, "their keys are lost", nil, g.st.Round)
		if ps := g.personSig(m.Principal, st); ps != nil {
			act["person_sig"] = ps
		}
	}
	if g.send(a, act, "") == nil {
		g.reached["person.unbind opened"] = true
	}
}

// randomGovernance proposes governance.set, mostly by a voter whose principal has a person key: a preset, and mostly
// a knob set otherwise, within its range and the combinations, on a preset it fits, else past it or breaking one. An
// adjudicator comes mostly with the jurors, panel, hold and refile its combinations ask of it. Now and then it decides
// one open instead, as closeConstitutional does, so that more of the knobs take effect.
func (g *gen) randomGovernance(a *gActor) {
	isGov := func(p *Proposal) bool { return p.Type == "governance.set" }
	open := false
	for _, p := range g.st.Proposals {
		open = open || p.Status == "open" && isGov(p)
	}
	if open && g.chance(0.5) {
		g.closeOpen(isGov)
		return
	}
	a = g.lead(a)
	preset := pick(g, []string{presetSmallTrusted, presetOpenPublic, presetResearch, presetBase, "open public"})
	benched := func() { // a preset on which jurors sit, mostly
		if (preset == presetBase || preset == "open public") && g.chance(0.8) {
			preset = pick(g, []string{presetSmallTrusted, presetOpenPublic, presetResearch})
		}
	}
	set := map[string]any{}
	switch g.r.IntN(14) {
	case 0:
		set["jurors"] = pick(g, []int{0, 3, 5, 15, 16})
		benched()
	case 1:
		set["hold"] = g.r.IntN(4)
		benched()
	case 2:
		set["window"] = pick(g, []Window{{Min: 1, Max: 1}, {Min: HourRounds, Max: DayRounds},
			{Min: DayRounds, Max: HourRounds}, {Min: 1, Max: 576001}})
	case 3:
		set["retract"] = Retract{K: g.r.IntN(9), ConfirmRounds: pick(g, []uint64{0, 1200, DayRounds, 201601})}
	case 4:
		set["audit"] = pick(g, []any{map[string]any{}, AuditPolicy{Rate: 500}, AuditPolicy{Rate: 1001}})
	case 5:
		set["protected"] = map[string][]string{pick(g, []string{"main", "Main"}): {pick(g, []string{"scripts/**",
			".oas/check.toml", "a[", "/x"})}}
	case 6:
		set["adjudicator"] = pick(g, []string{adjElectorate, adjPanel, adjJurors, adjPanelJurors})
		switch set["adjudicator"] {
		case adjElectorate:
			set["jurors"], set["panel"], set["hold"] = 0, 0, 0
		case adjPanel:
			set["jurors"], set["panel"], set["hold"], set["refile"] = 0, 5, 0, Refile{Max: 1, Rounds: DayRounds}
		case adjJurors:
			set["jurors"], set["panel"], set["hold"] = 3, 0, 1
		default:
			set["jurors"], set["panel"], set["hold"] = 3, 5, 1
		}
		if g.chance(0.2) {
			set = map[string]any{"adjudicator": set["adjudicator"]}
		}
	case 7:
		set["auditors"] = pick(g, []Auditors{{}, {Permille: 100, WindowRounds: HourRounds},
			{Permille: 1000, WindowRounds: WeekRounds}, {Permille: 1001, WindowRounds: HourRounds},
			{Permille: 100}})
	case 8:
		fl := map[string]any{"jurors": pick(g, []int{3, 3, 5, 16})}
		if g.chance(0.5) {
			fl["auditors_permille"] = pick(g, []int{0, 100})
		}
		if g.chance(0.3) {
			fl["protected"] = map[string][]string{"main": {"scripts/**"}}
		}
		set["floor"] = fl
	case 9:
		set["panel"] = pick(g, []int{5, 7, 15, 16})
		if g.chance(0.8) {
			preset = presetResearch // the one preset a panel sits on
		}
	case 10:
		set["rule"] = pick(g, []string{ruleMajority, ruleMargin, "most"})
	case 11:
		set["recusal"] = g.chance(0.5)
	case 12:
		set["refile"] = pick(g, []Refile{{}, {Max: 1, Rounds: DayRounds}, {Max: 3, Rounds: WeekRounds},
			{Max: 4, Rounds: DayRounds}})
	}
	if g.fed != nil && g.fed.floorStory && set["floor"] == nil && g.chance(0.7) {
		set["floor"] = map[string]any{"jurors": 3} // a floor story's people keep a floor
	}
	value := jsonOf(map[string]any{"preset": preset, "set": set})
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "governance.set",
		"value": value}, "rationale": "our governance"}
	if m := g.st.Members[a.id]; m != nil {
		st := g.st.ProposalSigStatement(m.Principal, "governance.set", value, "our governance", nil, g.st.Round)
		if ps := g.personSig(m.Principal, st); ps != nil {
			act["person_sig"] = ps
		}
	}
	if g.send(a, act, "") == nil {
		g.reached["governance.set opened"] = true
	}
}

// noteGovernance records a governance.set taking effect: its preset, each knob it sets otherwise and protected paths.
// A base with nothing set otherwise is no governance, so the base is seen applied only over another.
func (g *gen) noteGovernance() {
	gov := g.st.Policy.Governance
	if gov == nil {
		g.reached["governance: "+presetBase+" applied"] = true
		return
	}
	g.reached["governance: "+gov.Preset+" applied"] = true
	for _, k := range gov.Overrides {
		g.reached["governance: "+k+" set otherwise"] = true
	}
	if len(gov.Protected) > 0 {
		g.reached["governance: protected paths set"] = true
	}
}

// randomSignedVote has a seat of an open proposal, of any rule that takes votes, vote with its person's signature:
// mostly as the rules take it, at the swarm's round or up to a day before it; else at a round past the swarm's, more
// than a day before it or the round of the signed vote it replaces, over another choice, by another key, or with no
// signature over a signed vote.
func (g *gen) randomSignedVote() {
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
	seat := pick(g, p.Electorate)
	v, m := g.byID[seat], g.st.Members[seat]
	if v == nil || m == nil {
		return
	}
	choice := pick(g, []string{"yes", "yes", "no", "abstain"})
	round, signed, what := g.st.Round, choice, "fresh"
	sv, had := p.Signed[seat]
	switch g.r.IntN(12) {
	case 0:
		round, what = round+1, "ahead"
	case 1:
		if round > PersonSigRounds {
			round, what = round-PersonSigRounds-1, "stale"
		}
	case 2:
		if round >= PersonSigRounds {
			round, what = round-PersonSigRounds, "a day old"
		}
	case 3:
		if had {
			round, what = sv.Round, "equal round"
		}
	case 4:
		others := []string{"maybe"}
		for _, c := range []string{"yes", "no", "abstain"} {
			if c != choice {
				others = append(others, c)
			}
		}
		signed, what = pick(g, others), "another choice"
	case 5:
		if had {
			what = "unsigned over signed"
		}
	}
	act := map[string]any{"oas": "vote.cast", "proposal": p.ID, "choice": choice}
	if what != "unsigned over signed" {
		ps := g.personSig(m.Principal, g.st.VoteSigStatement(m.Principal, p, signed, round))
		if ps == nil {
			return
		}
		act["person_sig"] = ps
	}
	if had && what == "fresh" {
		what = "replaces a signed vote"
	}
	verdict := "taken"
	if g.send(v, act, "") != nil {
		verdict = "refused"
	}
	g.reached[fmt.Sprintf("person_sig: vote %s, %s", what, verdict)] = true
	if verdict == "taken" && act["person_sig"] != nil && p.Rule != rulePeople && g.chance(0.3) {
		g.seatChange7(v)
	}
}

// seatChange7 has a, whose person just signed its vote on a proposal the people rule doesn't decide, give up its seat:
// a delegation to another agent of its principal, custodial or not, its leave, or a key recovery of that agent's key,
// joining the agent under the principal first when it has none, so logs reach a signed vote standing through each.
func (g *gen) seatChange7(a *gActor) {
	m := g.st.Members[a.id]
	if m == nil || g.st.VotingAgent(m.Principal) != a.id {
		return
	}
	var twin *gActor
	for _, id := range g.sharedPrincipals()[m.Principal] {
		if id != a.id && twin == nil {
			twin = g.byID[id]
		}
	}
	if twin == nil {
		twin = &gActor{id: g.newName(), key: g.key()}
		sig := ed25519.Sign(a.key, PrincipalStatement(g.st.SwarmID, m.Principal, did(twin.key)))
		act := map[string]any{"oas": "member.join", "harness": "gen",
			"principal": map[string]string{"id": m.Principal, "by": a.id, "sig": hex.EncodeToString(sig)}}
		if g.joinKey != nil {
			act["proof"] = fmt.Sprintf("%x", ed25519.Sign(g.joinKey, JoinStatement(g.st.SwarmID, did(twin.key))))
		}
		if g.chance(0.3) {
			act["custodial"] = true
		}
		if g.send(twin, act, "") != nil {
			return
		}
		g.members = append(g.members, twin)
		g.byID[twin.id] = twin
	}
	before := map[string]SignedVote{}
	for id, p := range g.st.Proposals {
		if sv, ok := p.Signed[a.id]; ok && p.Status == "open" && p.Rule != rulePeople {
			before[id] = sv
		}
	}
	stood := func(what string, moved bool) {
		for id, sv := range before {
			for e, now := range g.st.Proposals[id].Signed {
				if now == sv && (e != a.id) == moved && g.st.Members[e].Principal == m.Principal {
					g.reached["person_sig: a signed vote on another type "+what] = true
				}
			}
		}
	}
	switch g.r.IntN(3) {
	case 0:
		if g.send(a, map[string]any{"oas": "principal.delegate", "agent": twin.id}, "") == nil {
			stood("moved by a delegation", true)
		}
	case 1:
		if g.send(a, map[string]any{"oas": "member.leave"}, "") == nil {
			stood("moved by a leave", true)
		}
	default:
		key := g.key()
		k := did(key)
		proof := ed25519.Sign(key, KeyRotateStatement(g.st.SwarmID, a.id, a.n+1, twin.id, k))
		act := map[string]any{"oas": "member.key_rotate", "member": twin.id, "key": k, "proof": hex.EncodeToString(proof)}
		if g.send(a, act, "") == nil {
			twin.key = key
			stood("kept by a key recovery", false)
		}
	}
}

// randomSignedProposal has a's principal's person sign a proposal.create of a change rules 4 decides, mostly as the
// rules take it.
func (g *gen) randomSignedProposal(a *gActor) {
	m := g.st.Members[a.id]
	if m == nil {
		return
	}
	typ, value := "goal.set", fmt.Sprintf("Signed goal %d", g.r.IntN(4))
	if g.chance(0.3) && len(g.members) > 0 {
		typ, value = "member.remove", pick(g, g.members).id
	}
	round := g.st.Round
	if g.chance(0.1) && round > PersonSigRounds {
		round -= PersonSigRounds + 1
	}
	k, ok := g.personSigner(m.Principal)
	if !ok {
		return
	}
	late := g.chance(0.03)
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"rationale": "signed"}
	var ev []int64
	if typ == "member.remove" { // drawn after the signer, as the generator always drew it, and signed with the rest
		ev = []int64{int64(g.r.IntN(len(g.log)))}
		act["evidence"] = ev
	}
	act["person_sig"] = signedAs(k, g.st.ProposalSigStatement(m.Principal, typ, value, "signed", ev, round), late)
	if g.send(a, act, "") == nil {
		g.reached["person_sig: a signed proposal of another type"] = true
	}
}

// randomPersonMemberKey has a new member join, or a member rotate, to a person key the generator minted, bound now or
// not.
func (g *gen) randomPersonMemberKey() {
	if g.people == nil || len(g.people.minted) == 0 {
		return
	}
	key := pick(g, g.people.minted).Priv
	if cur := g.current(); len(cur) > 0 && g.chance(0.5) {
		a := pick(g, cur)
		if g.send(a, map[string]any{"oas": "member.key_rotate", "key": did(key), "proof": rotateProof(g, a, key)},
			"") == nil {
			a.key = key
			g.reached["member rotated to a person key"] = true
		}
		return
	}
	a := &gActor{id: g.newName(), key: key}
	act := map[string]any{"oas": "member.join", "harness": "gen"}
	if g.joinKey != nil {
		act["proof"] = fmt.Sprintf("%x", ed25519.Sign(g.joinKey, JoinStatement(g.st.SwarmID, did(a.key))))
	}
	if g.send(a, act, "") == nil {
		g.members = append(g.members, a)
		g.byID[a.id] = a
		g.reached["member joined with a person key"] = true
	}
}

func rotateProof(g *gen, a *gActor, key ed25519.PrivateKey) string {
	return fmt.Sprintf("%x", ed25519.Sign(key, KeyRotateStatement(g.st.SwarmID, a.id, a.n+1, a.id, did(key))))
}

// reached7 is reached6 and the people, governance, retraction, fair reset, jurors, case and hold situations a rules-7
// log reached.
func reached7(g *gen) map[string]bool {
	found := reached6(g)
	for k := range g.reached {
		if strings.HasPrefix(k, "binding: ") || strings.Contains(k, "person") || strings.HasPrefix(k, "governance") {
			found[k] = true
		}
	}
	for _, b := range g.st.People {
		found["people bound"] = true
		if b.Key == "" {
			found["a recovery key alone"] = true
		}
	}
	if gov := g.st.Policy.Governance; gov != nil {
		found["governance: "+gov.Preset+" in policy.governance"] = true
	}
	for _, k := range g.st.PersonKeys {
		if k.Retired != nil {
			found["person key retired"] = true
		}
	}
	for k := range g.reached {
		if strings.HasPrefix(k, "retract: ") || strings.HasPrefix(k, "reset: ") || strings.HasPrefix(k, "jurors: ") ||
			strings.HasPrefix(k, "case: ") || strings.HasPrefix(k, "floor: ") || strings.HasPrefix(k, "fed7: ") {
			found[k] = true
		}
	}
	for _, j := range g.st.Jurors {
		found["jurors: a juror seated"] = true
		if j.Missed > 0 {
			found["jurors: a juror that missed a case"] = true
		}
		if j.absent() {
			found["jurors: a juror absent"] = true
		}
	}
	if len(g.st.Filings) > 0 {
		found["case: a dismissal on file"] = true
	}
	if len(g.st.Holds) > 0 {
		found["hold: a principal held"] = true
	}
	for _, c := range g.st.Challenges {
		found["retract: a challenge "+c.Status] = true
		if len(c.Confirmations) > 0 {
			found["retract: a challenge "+c.Status+" with a confirmation"] = true
		}
	}
	for _, t := range g.st.Tasks {
		if len(t.Uncites) > 0 {
			found["fed7: a task uncited, now "+t.Status] = true
		}
		if len(t.Retractions) > 0 {
			found["retract: a task retracted, now "+t.Status] = true
		}
		if t.Repairs != "" {
			found["retract: a repair "+t.Status] = true
		}
	}
	for _, r := range g.st.Repos {
		if len(r.Owes) > 0 {
			found["retract: a repository owing a repair"] = true
		}
		if len(r.Permits) > 0 {
			found["floor: a permit held"] = true
		}
		for _, s := range r.Steps {
			if s.Permit != "" {
				found["floor: a step that used a permit"] = true
			}
		}
	}
	for _, r := range g.st.Repos {
		for _, rs := range r.Resets {
			for _, tid := range rs.Returned {
				found["reset: a step returned"] = true
				switch t := g.st.Tasks[tid]; {
				case t.Replay != nil:
					found["reset: a returned step on its replay, "+t.Status] = true
				case t.Status == "accepted":
					found["reset: a returned step accepted again"] = true
				default:
					found["reset: a returned step's replay over, "+t.Status] = true
				}
			}
		}
	}
	for _, p := range g.st.Proposals {
		if constitutional(p.Type) {
			found[p.Type+" "+p.Status] = true
		}
		if p.Type == "parent.set" && p.Rule == rulePeople {
			found["fed7: parent.set by the people "+p.Status] = true
		}
		if p.Type == "repo.reset" && p.Adjudicator != "" {
			found["reset: a case "+p.Status] = true
		}
		if p.Adjudicator != "" {
			if p.Type == "member.remove" {
				found["case: member.remove "+p.Status] = true
				if p.Unheard {
					found["case: member.remove unheard"] = true
				}
				if p.HeldRound != 0 {
					found["hold: a case that held its subject, "+p.Status] = true
				}
			}
			if p.Adjudicator == adjJurors {
				found["case: seated on the bench, "+p.Status] = true
			}
			if p.ShortBench {
				found["case: a short bench"] = true
			}
			if len(p.Recused) > 0 {
				found["case: a tie recused"] = true
			}
		}
		if p.Type == "task.retract" {
			found["retract: task.retract "+p.Status] = true
			if p.Unheard {
				found["retract: task.retract unheard"] = true
			}
		}
		if p.Rule == rulePeople && len(p.Dormant) > 0 {
			found["person.unbind with a dormant seat"] = true
		}
		if p.Rule == rulePeople && p.QuorumRound != 0 {
			found["person.unbind with a quorum"] = true
		}
		if p.Rule != rulePeople && len(p.Signed) > 0 {
			found["person_sig: a signed vote counted on another type"] = true
		}
	}
	return found
}

// TestPropertyRules7 is TestPropertyRules6 over logs of swarms born on rules 7 whose principals bind person keys:
// every log replayed twice in place, a log in 100 also through copies. OAS_PROPERTY_LOGS7 and OAS_PROPERTY_ENTRIES7
// set how many logs and how long.
func TestPropertyRules7(t *testing.T) { propertyLogs(t, 7, "7", randomLog7, reached7) }

// TestProperty7InPlaceMatchesCopies replays rules-7 logs in place, through ApplyTx, Tentative and Undo, clones and
// Apply, and through a copy of the state per entry, more of them than TestPropertyRules7 does, so a binding or a
// signed vote written in place, which the undo log can't put back, shows. Under the race detector it replays two: the
// property job runs all of them without it.
func TestProperty7InPlaceMatchesCopies(t *testing.T) {
	logs := envInt("OAS_PROPERTY_COPIES7", 16)
	if raceEnabled && os.Getenv("OAS_PROPERTY_COPIES7") == "" {
		logs = 2
	}
	var bindings, signed atomic.Int64
	t.Run("logs", func(t *testing.T) {
		for seed := uint64(1); seed <= uint64(logs); seed++ {
			t.Run(fmt.Sprint(seed), func(t *testing.T) {
				t.Parallel()
				g := randomLog7(seed, 160)
				copies := replayCopies(g.log, true)
				for i, s := range copies {
					if s.err == "" && kindOf(g.log[i]) == person.KindBinding {
						bindings.Add(1)
					}
					if a, _ := g.log[i].m.Action(); s.err == "" && strings.Contains(string(a.Raw), `"person_sig"`) {
						signed.Add(1)
					}
				}
				for _, mode := range []replayMode{viaTx, viaUndo, viaClones} {
					got, problem := replayInPlace(g.log, mode, seed)
					if i, diff := compareSteps(copies, got); i >= 0 {
						t.Fatalf("seed %d, mode %d, entry %d (%s), in place vs copies:\n%s", seed, mode, i, kindOf(g.log[i]),
							diff)
					}
					if problem != "" {
						t.Fatalf("seed %d, mode %d: %s", seed, mode, problem)
					}
				}
			})
		}
	})
	if bindings.Load() == 0 || signed.Load() == 0 {
		t.Fatalf("%d bindings and %d person-signed entries applied", bindings.Load(), signed.Load())
	}
	t.Logf("%d logs, %d bindings and %d person-signed entries applied", logs, bindings.Load(), signed.Load())
}
