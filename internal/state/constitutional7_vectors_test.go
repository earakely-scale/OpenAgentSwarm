package state

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// Rules 7's constitutional voting (constitutional7.go): the vectors here drive person_sig on proposals and votes, the
// people rule and what cases can't change to each boundary. vectors45_test.go writes their logs to
// conformance/state7/constitutional/.

// otherSwarm is a swarm id no vector's swarm has.
var otherSwarm = "oas1" + fmt.Sprintf("%052d", 0)

// proposalSig is k's person_sig on a's proposal.create of typ and value with the rationale propose writes, its
// statement naming round, changed by each of edit.
func (w *pw) proposalSig(a *actor, k persontest.Signer, typ, value string, round uint64,
	edit ...func(*person.Statement)) map[string]any {
	st := person.ProposalStatement(w.st.SwarmID, w.principal(a), typ, value, "because", nil, round)
	for _, e := range edit {
		e(&st)
	}
	return personSig(k, st)
}

// bindAll roots the founder's principal and admits each actor's with its own key, k(id).
func (w *pw) bindAll(k func(string) persontest.Signer, as ...*actor) {
	w.t.Helper()
	w.root(k("root"))
	for _, a := range as {
		mustOK(w.t, w.admit(a, k(a.id), w.founder, k("root")))
	}
}

// dormantWorld is a rules-7 swarm whose founder and m00 to m0<n-1> are bound, with the policy's dormancy a day. m02
// and every member after it but the last have been idle for longer than the people rule's dormancy, and m01 for two
// days, longer than the policy's but not the people rule's; the founder opens a person.unbind of the last member,
// whose seats are the founder and every other member, those idle that long dormant.
func (c *vctx) dormantWorld(k func(string) persontest.Signer, n int) (*pw, string) {
	w := c.peopleWorld("all", n, func(g *Genesis) { g.Policy.Dormancy = c.r(DayRounds) })
	w.bindAll(k, w.m...)
	w.tickBy(peopleDormancy + 1 - 2*DayRounds)
	w.post(w.by["m01"])
	w.tickBy(2 * DayRounds)
	w.post(w.founder, w.by["m00"], w.m[n-1])
	pid := w.openSigned(w.founder, "person.unbind", w.principal(w.m[n-1]))
	var dormant []string
	for _, a := range w.m[2 : n-1] {
		dormant = append(dormant, a.id)
	}
	if p := w.p(pid); fmt.Sprint(p.Dormant) != fmt.Sprint(dormant) || len(p.Electorate) != n {
		c.t.Fatalf("the dormant world's unbind: %+v", p)
	}
	return w, pid
}

func constitutionalVectors() []vector {
	k := func(name string) persontest.Signer { return personKey("c7 " + name) }
	return []vector{
		{"constitutional/a person signature counts from its round to a day past it", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m1 := w.founder, w.by["m00"], w.by["m01"]
			w.bindAll(k, m0, m1)
			pid := w.openSigned(f, "person.unbind", w.principal(m1)) // seats: the founder and m00
			r0 := w.st.Round
			mustFailWith(c.t, w.voteWith(m0, pid, "yes", w.voteSig(m0, k("m00"), pid, "yes", r0+1)),
				"past the swarm's")
			early, late := w.voteSig(m0, k("m00"), pid, "yes", r0), w.voteSig(f, k("root"), pid, "yes", r0)
			w.tickTo(r0 + PersonSigRounds)
			mustOK(c.t, w.voteWith(m0, pid, "yes", early)) // fresh at its round plus a day
			w.tickBy(1)
			mustFailWith(c.t, w.voteWith(f, pid, "yes", late), "more than a day")
			// a proposal.create's signature, the same
			now := w.st.Round
			for _, tc := range []struct {
				round uint64
				want  string
			}{{now + 1, "past the swarm's"}, {now - PersonSigRounds - 1, "more than a day"}} {
				mustFailWith(c.t, w.proposeErr(f, "goal.set", "Signed late or early", map[string]any{
					"person_sig": w.proposalSig(f, k("root"), "goal.set", "Signed late or early", tc.round)}), tc.want)
			}
			mustOK(c.t, w.proposeErr(f, "goal.set", "Signed a day ago", map[string]any{
				"person_sig": w.proposalSig(f, k("root"), "goal.set", "Signed a day ago", now-PersonSigRounds)}))
			w.castSigned(pid, "yes", f)
			w.want(pid, "applied")
		}},
		{"constitutional/a person signature over another swarm, proposal, change, choice, kind or rules, or by another " +
			"key, is refused", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m1 := w.founder, w.by["m00"], w.by["m01"]
			w.bindAll(k, m0, m1)
			pid := w.openSigned(f, "person.unbind", w.principal(m1)) // seats: the founder and m00
			goal := w.open(f, "goal.set", "Another proposal")
			g := w.p(goal)
			r := w.st.Round
			for _, tc := range []struct {
				what string
				edit func(*person.Statement)
			}{
				{"swarm", func(st *person.Statement) { st.Swarm = otherSwarm }},
				{"proposal", func(st *person.Statement) { st.Proposal = goal }},
				{"entry", func(st *person.Statement) { st.Entry = g.Thread }},
				{"type", func(st *person.Statement) { st.Type = "goal.set" }},
				{"value", func(st *person.Statement) { st.Value = w.principal(m0) }},
				{"choice", func(st *person.Statement) { st.Choice = "no" }},
				{"kind", func(st *person.Statement) { st.Kind = person.KindProposal }},
				{"rules", func(st *person.Statement) { st.Rules = 6 }},
				{"principal", func(st *person.Statement) { st.Principal = w.principal(f) }},
				{"round", func(st *person.Statement) { st.Round = r - 1 }},
			} {
				ps := with(w.voteSig(m0, k("m00"), pid, "yes", r, tc.edit), "round", r)
				if err := w.voteWith(m0, pid, "yes", ps); err == nil || !strings.Contains(err.Error(), "doesn't verify") {
					c.t.Fatalf("a vote signed over another %s: %v", tc.what, err)
				}
			}
			// another principal's bound key, a key bound to no one
			mustFailWith(c.t, w.voteWith(m0, pid, "yes", w.voteSig(m0, k("m01"), pid, "yes", r)), "the signature is by")
			mustFailWith(c.t, w.voteWith(m0, pid, "yes", w.voteSig(m0, k("mallory"), pid, "yes", r)),
				"the signature is by")
			// on a proposal that needs none, a signature that fails refuses the vote all the same
			mustFailWith(c.t, w.voteWith(m0, goal, "yes", w.voteSig(m0, k("m00"), goal, "yes", r,
				func(st *person.Statement) { st.Choice = "no" })), "doesn't verify")
			// a proposal.create signed over another change, rationale or kind
			for _, edit := range []func(*person.Statement){
				func(st *person.Statement) { st.Value = "Another goal" },
				func(st *person.Statement) { st.Rationale = "another reason" },
				func(st *person.Statement) { st.Kind = person.KindVote },
				func(st *person.Statement) { st.Swarm = otherSwarm },
			} {
				mustFailWith(c.t, w.proposeErr(f, "goal.set", "A signed goal", map[string]any{
					"person_sig": w.proposalSig(f, k("root"), "goal.set", "A signed goal", r, edit)}), "doesn't verify")
			}
			mustOK(c.t, w.voteWith(m0, goal, "yes", w.voteSig(m0, k("m00"), goal, "yes", r)))
			w.castSigned(pid, "yes", f, m0)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
		}},
		{"constitutional/a person_sig of another shape is refused, on any proposal", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			f, m0 := w.founder, w.by["m00"]
			w.bindAll(k, m0)
			goal := w.open(f, "goal.set", "A goal")
			r := w.st.Round
			good := w.voteSig(m0, k("m00"), goal, "yes", r)
			for _, ps := range []any{
				"signed by hand",
				nil,
				map[string]any{"round": r},
				with(good, "note", "an unknown key"),
				map[string]any{"Round": r, "sig": good["sig"]},
				with(good, "round", "soon"),
				with(good, "round", -1),
				with(good, "sig", "-_"+good["sig"].(string)[2:]),
			} {
				if err := w.voteWith(m0, goal, "yes", ps); err == nil {
					c.t.Fatalf("person_sig %v taken", ps)
				}
			}
			// a key that names person_sig only up to case
			mustFailWith(c.t, w.apply(m0, map[string]any{"oas": "vote.cast", "proposal": goal, "choice": "yes",
				"Person_sig": good}, ""), "")
			mustOK(c.t, w.vote(m0, goal, "yes"))
			mustOK(c.t, w.voteWith(m0, goal, "yes", good))
		}},
		{"constitutional/a constitutional proposal opens, and takes votes, only with person signatures from its seats",
			func(c *vctx) {
				w := c.peopleWorld("all", 3)
				f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
				w.bindAll(k, m0, m1)
				twin := w.joinUnder("m00-b", m0)
				subject := w.principal(m1)
				mustFailWith(c.t, w.proposeErr(f, "person.unbind", subject), "opens only with its proposer's person")
				mustFailWith(c.t, w.proposeErr(f, "person.unbind", subject, map[string]any{
					"person_sig": w.proposalSig(f, k("m00"), "person.unbind", subject, w.st.Round)}), "the signature is by")
				mustFailWith(c.t, w.proposeErr(m2, "person.unbind", subject), "whose principal has a person key")
				pid := w.openSigned(f, "person.unbind", subject)
				if p := w.p(pid); fmt.Sprint(p.Electorate) != "[founder m00]" || !p.ProposerSigned {
					c.t.Fatalf("the unbind %+v", p)
				}
				mustFailWith(c.t, w.vote(f, pid, "yes"), "counts only with its person's signature")
				// the principal's other agent carries the person's signature, but the seat is its voting agent's
				mustFailWith(c.t, w.voteWith(twin, pid, "yes", w.voteSig(twin, k("m00"), pid, "yes", w.st.Round)),
					"votes for its principal on this proposal")
				mustFailWith(c.t, w.voteWith(m1, pid, "no", w.voteSig(m1, k("m01"), pid, "no", w.st.Round)),
					"not in this proposal's electorate")
				mustFailWith(c.t, w.vote(m2, pid, "no"), "not in this proposal's electorate")
				w.castSigned(pid, "yes", f, m0)
				w.tickTo(w.p(pid).MinRound - 1)
				w.want(pid, "open")
				w.tickBy(1)
				w.want(pid, "applied")
			}},
		{"constitutional/a person-signed vote replaces another only with a greater round", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m1 := w.founder, w.by["m00"], w.by["m01"]
			w.bindAll(k, m0, m1)
			pid := w.openSigned(f, "person.unbind", w.principal(m1))
			goal := w.open(f, "goal.set", "A goal")
			r := w.st.Round
			sig := func(id, choice string, round uint64) any { return w.voteSig(m0, k("m00"), id, choice, round) }
			for _, id := range []string{pid, goal} {
				mustOK(c.t, w.voteWith(m0, id, "yes", sig(id, "yes", r)))
				mustFailWith(c.t, w.voteWith(m0, id, "no", sig(id, "no", r)), "only with a greater round")
			}
			w.tickBy(1)
			for _, id := range []string{pid, goal} {
				mustOK(c.t, w.voteWith(m0, id, "no", sig(id, "no", r+1)))
				mustFailWith(c.t, w.voteWith(m0, id, "yes", sig(id, "yes", r)), "only with a greater round")
				mustFailWith(c.t, w.voteWith(m0, id, "yes", sig(id, "yes", r+1)), "only with a greater round")
				if p := w.p(id); p.Votes["m00"] != "no" || p.Signed["m00"].Round != r+1 {
					c.t.Fatalf("%s after the replacements: %+v", id, p)
				}
			}
			w.tickBy(1)
			mustOK(c.t, w.voteWith(m0, pid, "yes", sig(pid, "yes", r+2)))
			w.castSigned(pid, "yes", f)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
		}},
		{"constitutional/an agent's unsigned vote never replaces its person's signed one, on any proposal",
			func(c *vctx) {
				w := c.peopleWorld("all", 2)
				f, m0, m1 := w.founder, w.by["m00"], w.by["m01"]
				w.bindAll(k, m0) // m01 binds no key
				goal := w.open(f, "goal.set", "A goal")
				mustOK(c.t, w.voteSigned(m0, goal, "yes"))
				mustFailWith(c.t, w.vote(m0, goal, "no"), "only a later signature of the person's replaces it")
				mustOK(c.t, w.vote(m1, goal, "yes"))
				mustOK(c.t, w.vote(m1, goal, "no")) // unsigned over unsigned, as before
				mustOK(c.t, w.vote(f, goal, "no"))
				mustOK(c.t, w.voteSigned(f, goal, "yes")) // a signature replaces an unsigned vote
				mustFailWith(c.t, w.vote(f, goal, "no"), "only a later signature of the person's replaces it")
				if p := w.p(goal); len(p.Signed) != 2 || p.Votes["founder"] != "yes" || p.Votes["m00"] != "yes" {
					c.t.Fatalf("the goal's votes %+v", p)
				}
				w.tickTo(w.p(goal).MinRound)
				w.want(goal, "applied")
			}},
		{"constitutional/a retired key signs nothing, and a strike drops only what its replaced key signed",
			func(c *vctx) {
				w := c.peopleWorld("all", 3)
				f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
				w.root(k("root"))
				mustOK(c.t, w.admit(m0, k("m00"), f, k("root")))
				mustOK(c.t, w.admit(m1, k("m01"), f, k("root"), k("m01 rec")))
				mustOK(c.t, w.admit(m2, k("m02"), f, k("root")))
				pid := w.openSigned(f, "person.unbind", w.principal(m2)) // seats: the founder, m00 and m01
				goal := w.open(f, "goal.set", "A goal")
				w.castSigned(pid, "yes", m0, m1)
				w.castSigned(goal, "yes", m0, m1)
				w.cast(goal, "yes", f)
				struck := w.st.Round
				// m00 replaces its key without a strike: what the old key signed stands, and it signs nothing more
				mustOK(c.t, w.bind(m0, person.Action{Key: k("m00 2").Key.String()}, "", true, k("m00 2"), k("m00")))
				w.tickBy(1)
				mustFailWith(c.t, w.voteWith(m0, pid, "no", w.voteSig(m0, k("m00"), pid, "no", w.st.Round)),
					"the signature is by")
				// m01's recovery key replaces its key with a strike: its votes go, its seats stay
				mustOK(c.t, w.bind(m1, person.Action{Key: k("m01 2").Key.String(), Recovery: k("m01 rec").Key.String(),
					Strike: true}, "", true, k("m01 2"), k("m01 rec")))
				for _, id := range []string{pid, goal} {
					p := w.p(id)
					if _, ok := p.Signed["m01"]; ok || p.Votes["m01"] != "" || !slices.Contains(p.Electorate, "m01") ||
						p.Votes["m00"] != "yes" {
						c.t.Fatalf("%s after m01's strike: %+v", id, p)
					}
				}
				if w.p(goal).Votes["founder"] != "yes" {
					c.t.Fatal("a strike dropped an unsigned vote")
				}
				// m01's new key signs again, at any round still fresh: the strike dropped what bound the round
				mustOK(c.t, w.voteWith(m1, pid, "yes", w.voteSig(m1, k("m01 2"), pid, "yes", struck)))
				// a strike of m00's second key drops nothing: its votes were signed by its first
				mustOK(c.t, w.bind(m0, person.Action{Key: k("m00 3").Key.String(), Strike: true}, "", true, k("m00 3"),
					k("m00 2")))
				if p := w.p(pid); p.Votes["m00"] != "yes" || p.Votes["m01"] != "yes" {
					c.t.Fatalf("the unbind after m00's strike: %+v", p)
				}
				w.castSigned(pid, "yes", f)
				w.tickTo(w.p(pid).MinRound)
				w.want(pid, "applied")
			}},
		{"constitutional/an unbind applied strikes the votes its subject's key signed, everywhere", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
			w.bindAll(k, m0, m1, m2)
			pid := w.openSigned(f, "person.unbind", w.principal(m2))
			signed := w.open(f, "goal.set", "A goal m02 signs for")
			unsigned := w.open(f, "goal.set", "A goal m02's agent votes on")
			mustOK(c.t, w.voteSigned(m2, signed, "yes"))
			mustOK(c.t, w.vote(m2, unsigned, "yes"))
			w.castSigned(pid, "yes", f, m0, m1)
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "applied")
			if p := w.p(signed); p.Votes["m02"] != "" || !slices.Contains(p.Electorate, "m02") {
				c.t.Fatalf("the goal m02 signed for: %+v", p)
			}
			if p := w.p(unsigned); p.Votes["m02"] != "yes" {
				c.t.Fatalf("the goal m02's agent voted on: %+v", p)
			}
		}},
		{"constitutional/a seat dormant at opening that didn't vote yes leaves N at max_round", func(c *vctx) {
			// seats: the founder, m00, m01, and m02 and m03 dormant by the people rule's 14 days, though the
			// policy's day would make m01 dormant too, as it does on a proposal of another type
			w, pid := c.dormantWorld(k, 5)
			f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
			goal := w.open(f, "goal.set", "A goal under the policy's dormancy")
			if !slices.Contains(w.p(goal).Dormant, "m01") {
				c.t.Fatalf("the goal's dormant %v", w.p(goal).Dormant)
			}
			w.castSigned(pid, "yes", f, m0)
			mustOK(c.t, w.voteSigned(m1, pid, "no"))
			w.post(m2) // dormancy is fixed at opening
			p := w.p(pid)
			if p.QuorumRound != w.st.Round || p.MaxRound != p.OpenedAt+WeekRounds || !slices.Contains(p.Dormant, "m02") {
				c.t.Fatalf("the unbind after its votes: %+v", p)
			}
			w.tickTo(p.MinRound) // two yes of five seats: no early pass, and the three outstanding could still pass it
			w.want(pid, "open")
			w.tickTo(p.MaxRound - 1)
			w.want(pid, "open")
			w.tickBy(1) // N is three: the founder, m00 and m01
			w.want(pid, "applied")

			// a dormant seat's yes enters N, and its no counts as its silence
			w, pid = c.dormantWorld(k, 5)
			w.castSigned(pid, "yes", w.founder, w.by["m00"], w.by["m03"])
			w.castSigned(pid, "no", w.by["m01"], w.by["m02"])
			if pc := w.p(pid).countPeople(); pc.nMax != 4 || pc.nLow != 4 {
				c.t.Fatalf("the count %+v", pc)
			}
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "open")
			w.tickTo(w.p(pid).MaxRound)
			w.want(pid, "applied")
		}},
		{"constitutional/a late quorum moves max_round to at least a quarter day past it", func(c *vctx) {
			w, pid := c.dormantWorld(k, 5)
			f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
			end := w.p(pid).MaxRound
			w.tickTo(end - 100)
			w.castSigned(pid, "yes", f)
			if w.p(pid).QuorumRound != 0 {
				c.t.Fatal("one yes of N three is no quorum")
			}
			mustOK(c.t, w.voteSigned(m0, pid, "yes"))
			at := w.st.Round
			if p := w.p(pid); p.QuorumRound != at || p.MaxRound != at+peopleExtension {
				c.t.Fatalf("the late quorum %+v", p)
			}
			w.tickTo(end)
			w.want(pid, "open")
			mustOK(c.t, w.voteSigned(m1, pid, "no"))
			mustOK(c.t, w.voteSigned(m2, pid, "yes")) // a later quorum moves nothing
			if p := w.p(pid); p.QuorumRound != at || p.MaxRound != at+peopleExtension {
				c.t.Fatalf("after a second quorum %+v", p)
			}
			w.tickTo(at + peopleExtension - 1)
			w.want(pid, "open")
			w.tickBy(1)
			w.want(pid, "applied")
		}},
		{"constitutional/N = 0 never passes", func(c *vctx) {
			// no seats: the founder alone is bound, and proposes its own principal's unbind
			w := c.peopleWorld("all", 1)
			w.root(k("root"))
			pid := w.openSigned(w.founder, "person.unbind", w.principal(w.founder))
			if p := w.p(pid); len(p.Electorate) != 0 || len(p.PersonSeats) != 0 {
				c.t.Fatalf("the unbind's seats %+v", p)
			}
			w.tickTo(w.p(pid).MinRound)
			w.want(pid, "open")
			w.tickTo(w.p(pid).MaxRound)
			w.want(pid, "rejected")
			// every seat dormant and none voting yes: N at max_round is 0, one dormant no or not
			for _, no := range []bool{false, true} {
				w := c.peopleWorld("all", 2)
				m0, m1 := w.by["m00"], w.by["m01"]
				w.bindAll(k, m0, m1)
				w.tickBy(peopleDormancy + 1)
				w.post(w.founder)
				pid := w.openSigned(w.founder, "person.unbind", w.principal(w.founder))
				if p := w.p(pid); fmt.Sprint(p.Dormant) != "[m00 m01]" {
					c.t.Fatalf("the unbind's dormant %+v", p)
				}
				if no {
					mustOK(c.t, w.voteSigned(m0, pid, "no"))
				}
				w.tickTo(w.p(pid).MinRound)
				w.want(pid, "open")
				w.tickTo(w.p(pid).MaxRound)
				w.want(pid, "rejected")
			}
		}},
		{"constitutional/a swarm of one passes at min_round", func(c *vctx) {
			w := c.peopleWorld("all", 1)
			m0 := w.by["m00"]
			w.bindAll(k, m0)
			pid := w.openSigned(w.founder, "person.unbind", w.principal(m0))
			w.castSigned(pid, "yes", w.founder)
			if p := w.p(pid); fmt.Sprint(p.Electorate) != "[founder]" || p.QuorumRound != w.st.Round {
				c.t.Fatalf("the unbind %+v", p)
			}
			w.tickTo(w.p(pid).MinRound - 1)
			w.want(pid, "open")
			w.tickBy(1)
			w.want(pid, "applied")
		}},
		{"constitutional/an early fail once yes and the outstanding fall below two-thirds", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m2 := w.founder, w.by["m00"], w.by["m02"]
			w.bindAll(k, w.m...)
			pid := w.openSigned(f, "person.unbind", w.principal(m2)) // three seats
			mustOK(c.t, w.voteSigned(f, pid, "no"))
			w.tickTo(w.p(pid).MinRound) // two outstanding of three could still pass it
			w.want(pid, "open")
			mustOK(c.t, w.voteSigned(m0, pid, "abstain")) // one outstanding: they can't
			w.want(pid, "rejected")
		}},
		{"constitutional/withheld votes never turn a rejection into a pass", func(c *vctx) {
			// seats: a faction of two that votes yes, the founder and m00; m01 and m02, awake, and m03, dormant, say
			// no. Logged or withheld in any combination, the no votes leave the faction short of two-thirds of N,
			// where rules 4's rule at max_round would pass it once m01's and m02's were withheld.
			honest := []string{"m01", "m02", "m03"}
			for mask := range 1 << len(honest) {
				w := c.peopleWorld("all", 5)
				w.bindAll(k, w.m...)
				w.tickBy(peopleDormancy + 1)
				w.post(w.founder, w.by["m00"], w.by["m01"], w.by["m02"])
				pid := w.openSigned(w.founder, "person.unbind", w.principal(w.by["m04"]))
				w.castSigned(pid, "yes", w.founder, w.by["m00"])
				for i, id := range honest {
					if mask&(1<<i) != 0 {
						mustOK(c.t, w.voteSigned(w.by[id], pid, "no"))
					}
				}
				w.tickTo(w.p(pid).MaxRound)
				w.want(pid, "rejected")
			}
		}},
		{"constitutional/a removal keeps a counted vote and its seat, and unseats a principal that hadn't voted",
			func(c *vctx) {
				w := c.peopleWorld("all", 5)
				f, m0, m2, m4 := w.founder, w.by["m00"], w.by["m02"], w.by["m04"]
				w.bindAll(k, w.m...)
				pid := w.openSigned(f, "person.unbind", w.principal(m4)) // seats: the founder and m00 to m03
				goal := w.open(f, "goal.set", "A goal m00 votes on")
				mustOK(c.t, w.voteSigned(m0, pid, "yes"))
				mustOK(c.t, w.voteSigned(m0, goal, "yes"))
				w.pass(f, "member.remove", "m00")
				w.pass(f, "member.remove", "m01")
				p := w.p(pid)
				if fmt.Sprint(p.Electorate) != "[founder m00 m02 m03]" || p.Votes["m00"] != "yes" ||
					p.Signed["m00"].Round == 0 || w.st.People[w.principal(m0)] != nil {
					c.t.Fatalf("the unbind after the removals: %+v", p)
				}
				if slices.Contains(w.p(goal).Electorate, "m00") {
					c.t.Fatal("a removal left its seat in a proposal of another type")
				}
				w.castSigned(pid, "yes", f, m2) // three yes of four seats
				w.tickTo(p.MinRound)
				w.want(pid, "applied")
			}},
		{"constitutional/a delegation, a leave or a key recovery keeps the seat and its person's vote", func(c *vctx) {
			w := c.peopleWorld("all", 4)
			f, m0, m1, m2, m3 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"], w.by["m03"]
			w.bindAll(k, w.m...)
			guard := w.joinCustodialUnder("m00-guard", m0)
			w.joinUnder("m01-b", m1)
			twin2 := w.joinUnder("m02-b", m2)
			pid := w.openSigned(f, "person.unbind", w.principal(m3)) // seats: the founder, m00, m01 and m02
			goal := w.open(f, "goal.set", "A goal the agents vote on")
			w.castSigned(pid, "yes", m0, m1)
			mustOK(c.t, w.voteSigned(m2, pid, "no"))
			w.cast(goal, "yes", m0, m1, m2)
			// m00 delegates to a custodial agent, m01's voting agent leaves, m02's voting agent recovers its twin's key
			mustOK(c.t, w.apply(m0, map[string]any{"oas": "principal.delegate", "agent": guard.id}, ""))
			mustOK(c.t, w.apply(m1, map[string]any{"oas": "member.leave"}, ""))
			key := newKey()
			mustOK(c.t, w.apply(m2, w.rotation(m2, twin2.id, key), ""))
			twin2.key = key
			p := w.p(pid)
			if fmt.Sprint(p.Electorate) != "[founder m00-guard m01-b m02]" || p.Votes["m00-guard"] != "yes" ||
				p.Votes["m01-b"] != "yes" || p.Votes["m02"] != "no" || len(p.Signed) != 3 ||
				fmt.Sprint(p.PersonSeats) != fmt.Sprint(p.Electorate) {
				c.t.Fatalf("the unbind after the cases: %+v", p)
			}
			if g := w.p(goal); len(g.Votes) != 0 || slices.Contains(g.Electorate, "m02") {
				c.t.Fatalf("rules 4 still acts on a proposal of another type: %+v", g)
			}
			// the agents now seated can't overturn the person's vote; the person's next signature can
			mustFailWith(c.t, w.vote(guard, pid, "no"), "counts only with its person's signature")
			w.tickBy(1)
			mustOK(c.t, w.voteWith(guard, pid, "no", w.voteSig(guard, k("m00"), pid, "no", w.st.Round)))
			mustOK(c.t, w.voteSigned(m2, pid, "yes"))
			w.castSigned(pid, "yes", f) // three yes of four seats: the founder, m01's and m02's
			w.tickTo(p.MinRound)
			w.want(pid, "applied")
		}},
		{"constitutional/a person-signed vote on another proposal moves with its seat on a delegation or a leave, and " +
			"the agent seated can't replace it unsigned", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
			w.bindAll(k, m0, m1)
			guard := w.joinCustodialUnder("m00-guard", m0)
			b := w.joinUnder("m01-b", m1)
			pol := w.open(f, "policy.set", `{"listed":false}`) // a type custodial principals don't vote on
			w.castSigned(pol, "yes", m0, m1)
			s0, s1 := w.p(pol).Signed["m00"], w.p(pol).Signed["m01"]
			mustOK(c.t, w.apply(m0, map[string]any{"oas": "principal.delegate", "agent": guard.id}, ""))
			mustOK(c.t, w.apply(m1, map[string]any{"oas": "member.leave"}, ""))
			p := w.p(pol)
			if fmt.Sprint(p.Electorate) != "[founder m00-guard m01-b m02]" || p.Votes["m00-guard"] != "yes" ||
				p.Votes["m01-b"] != "yes" || len(p.Signed) != 2 || p.Signed["m00-guard"] != s0 ||
				p.Signed["m01-b"] != s1 || fmt.Sprint(p.PersonSeats) != "[founder m00-guard m01-b]" {
				c.t.Fatalf("the policy change after the cases: %+v", p)
			}
			mustFailWith(c.t, w.vote(guard, pol, "no"), "only a later signature of the person's replaces it")
			mustFailWith(c.t, w.vote(b, pol, "no"), "only a later signature of the person's replaces it")
			w.tickBy(1)
			mustOK(c.t, w.voteWith(b, pol, "abstain", w.voteSig(b, k("m01"), pol, "abstain", w.st.Round)))
			if sv := w.p(pol).Signed["m01-b"]; sv.Round != w.st.Round || sv.Key != s1.Key {
				c.t.Fatalf("m01's next signature %+v", sv)
			}
			mustOK(c.t, w.voteSigned(f, pol, "yes"))
			mustOK(c.t, w.vote(m2, pol, "yes"))
			w.tickTo(p.MinRound)
			w.want(pol, "applied")
		}},
		{"constitutional/a key recovery keeps a person-signed vote on another proposal, and its seat", func(c *vctx) {
			w := c.peopleWorld("all", 2)
			f, m0, m1 := w.founder, w.by["m00"], w.by["m01"]
			w.bindAll(k, m0)
			twin := w.joinUnder("m00-b", m0)
			goal := w.open(f, "goal.set", "A goal m00's person votes on")
			mustOK(c.t, w.voteSigned(m0, goal, "yes"))
			sv := w.p(goal).Signed["m00"]
			key := newKey()
			mustOK(c.t, w.apply(m0, w.rotation(m0, twin.id, key), ""))
			twin.key = key
			p := w.p(goal)
			if fmt.Sprint(p.Electorate) != "[founder m00 m01]" || p.Votes["m00"] != "yes" || p.Signed["m00"] != sv ||
				fmt.Sprint(p.PersonSeats) != "[founder m00]" {
				c.t.Fatalf("the goal after the recovery: %+v", p)
			}
			mustFailWith(c.t, w.vote(m0, goal, "no"), "only a later signature of the person's replaces it")
			mustOK(c.t, w.vote(m1, goal, "yes"))
			w.tickTo(p.MinRound) // two yes of three, m00's still its person's
			w.want(goal, "applied")
		}},
		{"constitutional/an unsigned vote on another proposal is dropped on a delegation or a leave and struck on a key " +
			"recovery, as under rules 4, while a person-signed one beside it stays", func(c *vctx) {
			w := c.peopleWorld("all", 3)
			f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
			w.bindAll(k, m0, m1, m2)
			guard := w.joinCustodialUnder("m00-guard", m0)
			b := w.joinUnder("m01-b", m1)
			twin2 := w.joinUnder("m02-b", m2)
			plain := w.open(f, "policy.set", `{"listed":false}`)
			signed := w.open(f, "policy.set", `{"listed":true}`)
			w.cast(plain, "yes", m0, m1, m2)
			w.castSigned(signed, "yes", m0, m1, m2)
			// m00 delegates to a custodial agent, m01's voting agent leaves, m02's voting agent recovers its twin's key
			mustOK(c.t, w.apply(m0, map[string]any{"oas": "principal.delegate", "agent": guard.id}, ""))
			mustOK(c.t, w.apply(m1, map[string]any{"oas": "member.leave"}, ""))
			key := newKey()
			mustOK(c.t, w.apply(m2, w.rotation(m2, twin2.id, key), ""))
			twin2.key = key
			if p := w.p(plain); fmt.Sprint(p.Electorate) != "[founder m01-b]" || len(p.Votes) != 0 ||
				fmt.Sprint(p.PersonSeats) != "[founder m01-b]" {
				c.t.Fatalf("the unsigned policy change after the cases: %+v", p)
			}
			if p := w.p(signed); fmt.Sprint(p.Electorate) != "[founder m00-guard m01-b m02]" || len(p.Votes) != 3 ||
				len(p.Signed) != 3 {
				c.t.Fatalf("the signed policy change after the cases: %+v", p)
			}
			mustOK(c.t, w.vote(b, plain, "no")) // the agent seated votes for itself, as before
			mustFailWith(c.t, w.vote(guard, plain, "yes"), "not in this proposal's electorate")
		}},
		{"constitutional/a custodial seat a signed vote moved on a type custodial principals don't vote on goes when " +
			"the person's strike or an unbind drops the vote, and a seat of another agent stays without it",
			func(c *vctx) {
				w := c.peopleWorld("all", 3)
				f, m0, m1, m2 := w.founder, w.by["m00"], w.by["m01"], w.by["m02"]
				w.bindAll(k, m0, m1, m2)
				g0 := w.joinCustodialUnder("m00-guard", m0)
				b1 := w.joinUnder("m01-b", m1)
				g2 := w.joinCustodialUnder("m02-guard", m2)
				unbind := w.openSigned(f, "person.unbind", w.principal(m2)) // seats: the founder, m00 and m01
				w.castSigned(unbind, "yes", f, m0, m1)
				// a policy change opened just before the unbind can apply, so it is open still when it does: the
				// people rule's window is fixed, the policy's scales with the profile
				w.tickTo(w.p(unbind).MinRound - 20)
				pol := w.open(f, "policy.set", `{"listed":false}`)
				w.castSigned(pol, "yes", m0, m1, m2)
				for _, d := range [][2]*actor{{m0, g0}, {m1, b1}, {m2, g2}} {
					mustOK(c.t, w.apply(d[0], map[string]any{"oas": "principal.delegate", "agent": d[1].id}, ""))
				}
				if p := w.p(pol); fmt.Sprint(p.Electorate) != "[founder m00-guard m01-b m02-guard]" || len(p.Signed) != 3 {
					c.t.Fatalf("the policy change after the delegations: %+v", p)
				}
				// m00's person strikes: the custodial seat goes from the policy change, as rules 4 would have struck
				// it at the delegation, and stays, without the vote, in the unbind, whose seats are its people's
				mustOK(c.t, w.bind(m0, person.Action{Key: k("m00 2").Key.String(), Strike: true}, "", true, k("m00 2"),
					k("m00")))
				if p := w.p(pol); fmt.Sprint(p.Electorate) != "[founder m01-b m02-guard]" || p.Votes["m00-guard"] != "" ||
					slices.Contains(p.PersonSeats, "m00-guard") {
					c.t.Fatalf("the policy change after m00's strike: %+v", p)
				}
				if p := w.p(unbind); !slices.Contains(p.Electorate, "m00-guard") || p.Votes["m00-guard"] != "" {
					c.t.Fatalf("the unbind after m00's strike: %+v", p)
				}
				mustFailWith(c.t, w.vote(g0, pol, "no"), "not in this proposal's electorate")
				// m01's person strikes: m01-b isn't custodial, so its seat stays without the vote, and votes for itself
				mustOK(c.t, w.bind(m1, person.Action{Key: k("m01 2").Key.String(), Strike: true}, "", true, k("m01 2"),
					k("m01")))
				if p := w.p(pol); !slices.Contains(p.Electorate, "m01-b") || p.Votes["m01-b"] != "" {
					c.t.Fatalf("the policy change after m01's strike: %+v", p)
				}
				mustOK(c.t, w.vote(b1, pol, "no"))
				w.castSigned(unbind, "yes", b1) // two yes of three seats
				// the unbind applies, striking what m02's key signed: m02-guard's seat goes too
				w.tickTo(w.p(unbind).MinRound)
				w.want(unbind, "applied")
				if p := w.p(pol); p.Status != "open" || fmt.Sprint(p.Electorate) != "[founder m01-b]" ||
					len(p.Signed) != 0 {
					c.t.Fatalf("the policy change after the unbind: %+v", p)
				}
				mustFailWith(c.t, w.vote(g2, pol, "yes"), "not in this proposal's electorate")
			}},
		{"constitutional/other proposals record person_seats, signed and proposer_signed, and keep their own rule",
			func(c *vctx) {
				w := c.peopleWorld("all", 2)
				f, m0, m1 := w.founder, w.by["m00"], w.by["m01"]
				w.bindAll(k, m0) // m01 binds no key
				mustOK(c.t, w.proposeErr(f, "goal.set", "A signed goal", map[string]any{
					"person_sig": w.proposalSig(f, k("root"), "goal.set", "A signed goal", w.st.Round)}))
				goal := ShortID("p-", f.last)
				plain := w.open(m1, "goal.set", "An unsigned goal")
				p := w.p(goal)
				if !p.ProposerSigned || fmt.Sprint(p.PersonSeats) != "[founder m00]" || p.Rule == rulePeople ||
					w.p(plain).ProposerSigned {
					c.t.Fatalf("the goals %+v, %+v", p, w.p(plain))
				}
				mustOK(c.t, w.voteSigned(f, goal, "yes"))
				mustOK(c.t, w.vote(m0, goal, "no"))
				mustOK(c.t, w.vote(m1, goal, "yes"))
				fp := k("root").Key.Fingerprint()
				if sv := w.p(goal).Signed; len(sv) != 1 || sv["founder"] != (SignedVote{Round: w.st.Round, Key: fp}) {
					c.t.Fatalf("the goal's signed %+v", sv)
				}
				w.tickTo(p.MinRound) // two yes of three, by the goal's own rule
				w.want(goal, "applied")
			}},
		{"constitutional/a person-signed member.remove is signed over the evidence it cites, in the order it cites it",
			func(c *vctx) {
				w := c.peopleWorld("all", 3)
				f, m2 := w.founder, w.by["m02"]
				w.bindAll(k, w.m...)
				w.post(m2, m2)
				ev := []int64{w.index - 1, w.index - 2, 0}
				file := func(cited, signed []int64) error {
					return w.proposeErr(f, "member.remove", m2.id, map[string]any{"evidence": cited,
						"person_sig": w.proposalSig(f, k("root"), "member.remove", m2.id, w.st.Round,
							func(st *person.Statement) { st.Evidence = signed })})
				}
				for _, tc := range []struct {
					what          string
					cited, signed []int64
				}{
					{"reordered", ev, []int64{ev[1], ev[0], ev[2]}},
					{"with one entry changed", ev, []int64{ev[0], ev[1], 1}},
					{"with an entry left out", ev, ev[:2]},
					{"left out", ev, nil},
					{"cited in another order than signed", []int64{ev[2], ev[1], ev[0]}, ev},
				} {
					if err := file(tc.cited, tc.signed); err == nil || !strings.Contains(err.Error(), "doesn't verify") {
						c.t.Fatalf("a removal whose signed evidence is %s: %v", tc.what, err)
					}
				}
				mustOK(c.t, file(ev, ev))
				pid := ShortID("p-", f.last)
				if p := w.p(pid); !p.ProposerSigned || fmt.Sprint(p.Evidence) != fmt.Sprint(ev) || p.Status != "open" {
					c.t.Fatalf("the signed removal %+v", p)
				}
			}},
		{"constitutional/a person-signed repo.reset citing no evidence is signed over a statement with none, as before",
			func(c *vctx) {
				w := c.resetWorld(5, 0, 2*DayRounds)
				f := w.founder
				w.step(w.by["m00"], 'a')
				w.step(w.by["m01"], 'b')
				open := func(extra map[string]any, signed []int64) error {
					extra["person_sig"] = w.proposalSig(f, retractKey("root"), "repo.reset", "core@1", w.st.Round,
						func(st *person.Statement) { st.Evidence = signed })
					return w.proposeErr(f, "repo.reset", "core@1", extra)
				}
				mustFailWith(c.t, open(map[string]any{}, []int64{w.index - 1}), "doesn't verify")
				mustFailWith(c.t, open(map[string]any{"evidence": []int64{w.index - 1}}, nil), "doesn't verify")
				mustOK(c.t, open(map[string]any{"evidence": []int64{}}, nil))
				pid := ShortID("p-", f.last)
				if p := w.p(pid); !p.ProposerSigned || len(p.Evidence) != 0 || p.Status != "open" {
					c.t.Fatalf("the signed reset %+v", p)
				}
			}},
	}
}

func TestConstitutional7Vectors(t *testing.T) {
	vs := constitutionalVectors()
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestConstitutional7InPlaceMatchesCopies is TestPeople7InPlaceMatchesCopies for the constitutional vectors: a write
// constitutional7.go makes to a proposal in place, which the undo log can't put back, shows.
func TestConstitutional7InPlaceMatchesCopies(t *testing.T) {
	inPlaceMatchesCopies(t, constitutionalVectors)
}
