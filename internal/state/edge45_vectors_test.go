package state

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// The edge vectors of rules 4 and 5: rules the other vectors and the random logs never reach in a log, each pinned
// here so the logs in conformance/state4 and conformance/state5 carry it (docs/conformance.md). An independent
// replay of those logs found each of them reached nowhere else.

func edgeVectors4() []vector {
	const helper = `{"name":"helper","description":"","permissions":["review"]}`
	return []vector{
		{"edge/a voter loses its vote with its sponsor or the reviewer of its credits removed", func(c *vctx) {
			v, alice, bob, carol := c.earned()
			v.grantVote(carol, alice) // alice, the only yes, sponsors carol
			v.tickBy(c.r(DefaultSponsorEvery))
			if !v.st.IsVoter("carol") || v.st.Members["carol"].Sponsor != "alice" {
				c.t.Fatalf("carol votes %v, sponsored by %q", v.st.IsVoter("carol"), v.st.Members["carol"].Sponsor)
			}
			v.pass(v.founder, "member.remove", alice.id)
			if v.st.IsVoter("carol") || v.st.IsVoter("bob") {
				c.t.Fatalf("after alice's removal carol votes %v and bob %v; carol's sponsor and two of bob's "+
					"credits were alice's", v.st.IsVoter("carol"), v.st.IsVoter(bob.id))
			}
		}},
		{"edge/a role grant whose member is removed while it is open conflicts", func(c *vctx) {
			v := c.world("all", 3)
			v.pass(v.founder, "role.create", helper)
			rm := v.open(v.founder, "member.remove", "m01")
			g := v.open(v.founder, "role.grant", `{"role":"helper","member":"m01"}`)
			v.allVote(rm, "yes")
			v.tickTo(v.p(g).MinRound)
			v.want(rm, "applied")
			v.want(g, "conflicted")
			if r := v.p(g).Result; r != "the role or the member is gone" {
				c.t.Fatalf("result %q", r)
			}
		}},
		{"edge/a voter grant whose member left conflicts", func(c *vctx) {
			v, alice, _, carol := c.earned()
			pid := v.open(v.founder, "role.grant", jsonOf(RoleGrant{Role: "voter", Member: carol.id}))
			v.cast(pid, "yes", alice)
			mustOK(c.t, v.apply(carol, map[string]any{"oas": "member.leave"}, ""))
			v.tickTo(v.p(pid).MaxRound)
			v.want(pid, "conflicted")
			if r := v.p(pid).Result; r != "the member is gone" {
				c.t.Fatalf("result %q", r)
			}
		}},
		{"edge/a delegation keeps the old agent's objection", func(c *vctx) {
			v := c.world("all", 1)
			m00 := v.by["m00"]
			v.joinUnder("m00b", m00)
			v.pass(v.founder, "role.create", helper)
			g := v.open(v.founder, "role.grant", `{"role":"helper","member":"founder"}`)
			v.electorateIs(g, "m00")
			mustOK(c.t, v.contest(m00, g))
			mustOK(c.t, v.apply(m00, map[string]any{"oas": "principal.delegate", "agent": "m00b"}, ""))
			v.electorateIs(g, "m00b")
			if o := v.p(g).Objections; !slices.Equal(o, []string{"m00"}) {
				c.t.Fatalf("objections %v", o)
			}
			v.cast(g, "yes", v.by["m00b"])
			v.tickTo(v.p(g).MinRound)
			v.want(g, "applied")
		}},
		{"edge/an upgrade counts its support after the voters settle", func(c *vctx) {
			v, alice, bob, carol := c.earned()
			v.grantVote(carol, alice) // sponsored, carol waits for room under the growth cap
			if v.st.IsVoter(carol.id) {
				c.t.Fatal("carol votes before the cap lets her")
			}
			release := satAdd(v.st.Members[alice.id].VoterSince, v.st.sponsorRounds())
			pid := v.open(v.founder, "rules.set", fmt.Sprintf("5@%d", release))
			v.allVote(pid, "yes")
			v.tickTo(v.p(pid).MinRound)
			v.want(pid, "applied")
			for _, a := range []*actor{v.founder, alice} {
				mustOK(c.t, v.apply(a, map[string]any{"oas": "rules.support", "version": 5}, ""))
			}
			v.tickTo(release) // carol votes from this tick, so 2 of 4 support it, not 2 of 3
			if !v.st.IsVoter(carol.id) || v.st.RulesIn() != 4 || v.st.Upgrade == nil {
				c.t.Fatalf("carol votes %v, rules %d, upgrade %+v", v.st.IsVoter(carol.id), v.st.RulesIn(),
					v.st.Upgrade)
			}
			mustOK(c.t, v.apply(bob, map[string]any{"oas": "rules.support", "version": 5}, ""))
			if v.st.RulesIn() != 5 {
				c.t.Fatalf("rules %d with 3 of 4 supporting", v.st.RulesIn())
			}
		}},
		{"edge/a reopened task loses its draw", func(c *vctx) {
			v := c.world("all", 3)
			m00 := v.by["m00"]
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "work"}, ""))
			tid := ShortID("t-", v.founder.last)
			mustOK(c.t, v.apply(m00, map[string]any{"oas": "task.claim", "task": tid}, ""))
			for i := 0; i < MaxSendBacks; i++ {
				mustOK(c.t, v.apply(m00, map[string]any{"oas": "task.submit", "task": tid,
					"claim": v.st.Tasks[tid].Claim, "summary": "s"}, ""))
				if v.drawOf(tid).Unscheduled() {
					v.tickTo(v.st.Round) // the next tick fixes the draw's rounds
				}
				r, _ := v.drawOf(tid).Pending()
				v.tickTo(r)
				reviewer := v.by[v.drawOf(tid).Drawn[0]]
				mustOK(c.t, v.apply(reviewer, map[string]any{"oas": "task.review", "task": tid,
					"decision": "send_back"}, ""))
			}
			if tk := v.st.Tasks[tid]; tk.Status != "needs-human" || tk.Draw == nil {
				c.t.Fatalf("status %s, draw %+v", tk.Status, tk.Draw)
			}
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.reopen", "task": tid}, ""))
			if tk := v.st.Tasks[tid]; tk.Status != "open" || tk.Draw != nil {
				c.t.Fatalf("after the reopen: status %s, draw %+v", tk.Status, tk.Draw)
			}
		}},
		{"edge/rules.support names at most rules 2^20, and windows {} sets something", func(c *vctx) {
			v := c.world("all", 1)
			mustFailWith(c.t, v.apply(v.founder, map[string]any{"oas": "rules.support", "version": 1<<20 + 1}, ""),
				"above the swarm's")
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "rules.support", "version": 1 << 20}, ""))
			before := maps.Clone(v.st.Policy.Windows)
			pid := v.pass(v.founder, "policy.set", `{"windows":{}}`)
			if pre := v.p(pid).Preconditions; len(pre) != 0 || !maps.Equal(v.st.Policy.Windows, before) {
				c.t.Fatalf("preconditions %v, windows %v", pre, v.st.Policy.Windows)
			}
		}},
		{"edge/a rules-4 genesis refuses an empty beacon", func(c *vctx) {
			w := &world{t: c.t, st: New(), host: &actor{id: "host", key: newKey()}}
			founder := &actor{id: "founder", key: newKey()}
			pol := c.p.policy()
			pol.Beacon = &Beacon{}
			id, m := founder.msg(c.t, "", Genesis{Kind: "swarm.genesis", Name: "v4", Goal: "Start",
				Join: Join{Mode: "open"}, Rules: 4, HostKey: did(w.host.key), Policy: pol}, "")
			if _, err := w.applyTx(0, id, m); err == nil {
				c.t.Fatal("a rules-4 genesis took the beacon {}")
			}
			w.index = 1
			mustFailWith(c.t, w.apply(founder, map[string]any{"oas": "msg.post"}, "after it"), "no genesis")
		}},
		{"edge/a rules-3 proposal open on rules 4 is struck but not reseated", func(c *vctx) {
			v := c.world("all", 3, func(g *Genesis) { g.Rules = 3 })
			legacy := v.open(v.founder, "goal.set", "A goal rules 3 decides")
			up := v.open(v.founder, "rules.set", "4")
			v.allVote(up, "yes")
			v.tickBy(v.st.Policy.MinOpen)
			v.want(up, "applied")
			v.want(legacy, "open")
			if v.st.RulesIn() != 4 {
				c.t.Fatalf("rules %d", v.st.RulesIn())
			}
			v.joinUnder("m02b", v.by["m02"])
			rm := v.open(v.founder, "member.remove", "m00")
			v.allVote(rm, "yes")
			charter := v.open(v.founder, "charter.set", `{"license":"MIT"}`)
			mustOK(c.t, v.apply(v.by["m02"], map[string]any{"oas": "member.leave"}, ""))
			v.electorateIs(charter, "founder", "m00", "m01", "m02b")
			v.electorateIs(legacy, "founder", "m00", "m01", "m02")
			v.tickTo(v.p(rm).MinRound)
			v.want(rm, "applied")
			v.electorateIs(legacy, "founder", "m01", "m02")
			v.want(legacy, "open")
		}},
	}
}

func edgeVectors5() []vector {
	return []vector{
		{"edge/a reset sends a dependent's submission back to wait for its need", func(c *vctx) {
			v := c.allocWorld(6, func(g *Genesis) { g.Policy.Lease = 10 * HourRounds })
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			a := v.codeTask("core", v.by["m00"], 'a')
			v.acceptNow(a)
			b := v.newTask(a)
			v.submitFresh(v.by["m01"], b)
			pid := v.open(v.founder, "repo.reset", "core@0")
			v.allVote(pid, "yes")
			v.firstReview(b, "accept")
			v.toStage(b, true)
			v.forced(v.p(pid).MinRound)
			v.want(pid, "applied")
			if tb := v.st.Tasks[b]; tb.Status != "claimed" || tb.Claimant != "m01" || tb.Draw.Candidates != nil {
				c.t.Fatalf("b after the reset: %+v", tb)
			}
			v.forced(v.st.Round + c.r(2*HourRounds))
			v.wantRefused(v.submitBy(v.by["m01"], b), a+" (open)")
		}},
		{"edge/a record back at zero stays", func(c *vctx) {
			v := c.review5World(1)
			f, m := v.founder, v.by["m00"]
			work := func(decision string) {
				mustOK(c.t, v.apply(f, map[string]any{"oas": "task.create", "title": "work"}, ""))
				tid := ShortID("t-", f.last)
				mustOK(c.t, v.apply(m, map[string]any{"oas": "task.claim", "task": tid}, ""))
				if v.st.Tasks[tid].Window != nil {
					v.settle(tid) // rules 5 holds a submission until its claim window closes
				}
				mustOK(c.t, v.apply(m, map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim,
					"summary": "s"}, ""))
				if d := v.st.Tasks[tid].Draw; d != nil {
					c.t.Fatalf("the founder's task, which no one may review for credit, has a draw: %+v", d)
				}
				mustOK(c.t, v.apply(f, map[string]any{"oas": "task.review", "task": tid, "decision": decision}, ""))
				if decision == "send_back" {
					mustOK(c.t, v.apply(m, map[string]any{"oas": "task.release", "task": tid}, ""))
				}
			}
			for _, d := range []string{"accept", "send_back", "accept", "accept", "accept"} {
				work(d)
			}
			if r := v.st.Records[v.st.Members["m00"].Principal]; r == nil || *r != (ReviewRecord{}) {
				c.t.Fatalf("m00's record after work 1, -4 and 3: %+v", r)
			}
		}},
		{"edge/an exit counts no exit.sign but the certificate's form", func(c *vctx) {
			v, sb := c.world5("all", 2)
			exit := func(x ExitStatement, sigs []proto.Message) error {
				var raw []json.RawMessage
				for _, m := range sigs {
					b, err := json.Marshal(m)
					mustOK(c.t, err)
					raw = append(raw, b)
				}
				return v.apply(sb, map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure,
					"base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target, "signatures": raw}, "")
			}
			sign := func(x ExitStatement, as ...*actor) []proto.Message {
				var out []proto.Message
				for _, a := range as {
					m, err := exitcert.Sign(x, a.id, a.key)
					mustOK(c.t, err)
					out = append(out, m)
				}
				return out
			}
			x := v.statement()
			mustFailWith(c.t, exit(x, []proto.Message{exitSign(c.t, v.founder, x), exitSign(c.t, v.by["m00"], x)}),
				"two-thirds")
			x = v.statement() // the refused exit took its index
			other := x
			other.BaseRoot = "b3RoZXI="
			mustFailWith(c.t, exit(x, sign(other, v.founder, v.by["m00"])), "two-thirds")
			x = v.statement()
			mustOK(c.t, exit(x, sign(x, v.founder, v.by["m00"])))
			if v.st.Tenure != 1 || v.st.HostKey != did(sb.key) {
				c.t.Fatalf("tenure %d, host %s", v.st.Tenure, v.st.HostKey)
			}
		}},
		{"edge/a voted move under a committee names its round", func(c *vctx) {
			w := committeeWorld(c.t, func(g *Genesis) {
				g.Policy.Windows = map[string]Window{"host.move": {Min: 1, Max: 5}}
			})
			f := w.voters[0]
			mustOK(c.t, w.apply(f, map[string]any{"oas": "proposal.create", "rationale": "because",
				"change": map[string]string{"type": "host.move", "value": "sb-b"}}, ""))
			pid := ShortID("p-", f.last)
			mustOK(c.t, w.apply(f, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""))
			mustOK(c.t, w.tickAt(w.st.Proposals[pid].MinRound))
			if w.st.Moving == nil || w.st.Moving.Name != "sb-b" || w.st.Handoff != nil {
				c.t.Fatalf("moving %+v, handoff %+v", w.st.Moving, w.st.Handoff)
			}
			round := w.st.Round
			mustFailWith(c.t, w.takeOver(2, w.stmt(2, w.st.Tenure+1), nil, at(round)), "is moving to sb-b")
			mustFailWith(c.t, w.takeOver(1, w.stmt(1, w.st.Tenure+1), nil, nil), "goes back")
			mustOK(c.t, w.takeOver(1, w.stmt(1, w.st.Tenure+1), nil, at(round+1)))
			if w.st.HostKey != w.sbs[1].Key || w.st.Tenure != 1 || w.st.Moving != nil || w.st.TermRound != round+1 ||
				len(w.st.Policy.Standbys) != 3 {
				c.t.Fatalf("host %s, tenure %d, moving %+v, term %d, %d standbys", w.st.HostKey, w.st.Tenure,
					w.st.Moving, w.st.TermRound, len(w.st.Policy.Standbys))
			}
		}},
	}
}
