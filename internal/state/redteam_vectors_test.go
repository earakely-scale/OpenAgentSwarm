package state

import (
	"testing"
)

// Red-team vectors for a rules-5 host committee (docs/rules-5/red-team-hosting.md): attacks on the rules a committee
// hosts by, each with what the rules must do.

func hostingAttackVectors() []vector {
	// vote opens a proposal by the founder and has every voter in its electorate say yes.
	vote := func(c *vctx, w *cw, typ, value string) string {
		c.t.Helper()
		act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
			"rationale": "because"}
		founder := w.voters[0]
		mustOK(c.t, w.apply(founder, act, ""))
		pid := ShortID("p-", founder.last)
		p := w.st.Proposals[pid]
		if p == nil {
			c.t.Fatalf("no proposal %s", pid)
		}
		for _, v := range w.voters {
			for _, e := range p.Electorate {
				if e == v.id {
					mustOK(c.t, w.apply(v, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""))
				}
			}
		}
		return pid
	}
	// weekly is a committee world of week-long epochs whose genesis host has handed the log to sb-b (epoch 1's leader)
	// and whose voters have their tenure.
	weekly := func(c *vctx) *cw {
		w := committeeWorld(c.t, func(g *Genesis) { g.Policy.Committee = &Committee{EpochRounds: WeekRounds} })
		w.handTo(WeekRounds)
		mustOK(c.t, w.tickAt(WeekRounds+DefaultTenure+10))
		return w
	}
	return []vector{
		{"attack/a voted move to the member that hosts conflicts", func(c *vctx) {
			w := weekly(c)
			host := w.sbs[1]
			if w.st.HostKey != host.Key {
				c.t.Fatalf("host %s, want sb-b", w.st.HostKey)
			}
			pid := vote(c, w, "host.move", host.Name)
			mustOK(c.t, w.tickAt(w.st.Proposals[pid].MinRound))
			if p := w.st.Proposals[pid]; p.Status != "conflicted" || w.st.Moving != nil {
				c.t.Fatalf("a move to the host: %s (%s), moving %v", p.Status, p.Result, w.st.Moving)
			}
			mustOK(c.t, w.tickAt(w.st.Round+1))
		}},
		{"attack/a move voted while another member hosted conflicts once that member hosts", func(c *vctx) {
			w := weekly(c)
			mustOK(c.t, w.tickAt(2*WeekRounds-1000))
			pid := vote(c, w, "host.move", "sb-c") // epoch 2's leader, the next to host
			mustOK(c.t, w.end(2*WeekRounds))
			mustOK(c.t, w.takeOver(2, w.stmt(2, w.st.Tenure+1), nil, nil))
			mustOK(c.t, w.tickAt(w.st.Proposals[pid].MinRound))
			if p := w.st.Proposals[pid]; p.Status != "conflicted" || w.st.Moving != nil {
				c.t.Fatalf("a move to the host: %s (%s), moving %v", p.Status, p.Result, w.st.Moving)
			}
			mustOK(c.t, w.tickAt(w.st.Round+1))
		}},
		{"attack/a shorter epoch restarts the term at the clock, so no epoch.end goes back past it", func(c *vctx) {
			w := weekly(c)
			pid := vote(c, w, "policy.set", `{"committee":{"epoch_rounds":100}}`)
			mustOK(c.t, w.tickAt(w.st.Proposals[pid].MinRound))
			if p := w.st.Proposals[pid]; p.Status != "applied" {
				c.t.Fatalf("the policy.set: %s (%s)", p.Status, p.Result)
			}
			clock := w.st.Round
			if w.st.TermRound != clock {
				c.t.Fatalf("term round %d, clock %d", w.st.TermRound, clock)
			}
			// Counted from the term's old round, the term would have ended epochs ago: an epoch.end could name any
			// round since, below the clock, and with it any member as the next host.
			old := uint64(WeekRounds/100+1) * 100
			mustFail(c.t, w.end(old+100), "an epoch.end below the clock")
			end := w.termEnd()
			if end <= clock {
				c.t.Fatalf("the term ends at %d, the clock is at %d", end, clock)
			}
			mustOK(c.t, w.tickAt(end-1))
			mustOK(c.t, w.end(end))
		}},
		{"attack/a reordered committee restarts the term at the clock", func(c *vctx) {
			w := weekly(c)
			sbs := []Standby{w.sbs[2], w.sbs[0], w.sbs[1]}
			pid := vote(c, w, "policy.set", jsonOf(map[string]any{"standbys": sbs}))
			mustOK(c.t, w.tickAt(w.st.Proposals[pid].MinRound))
			if p := w.st.Proposals[pid]; p.Status != "applied" || w.st.TermRound != w.st.Round {
				c.t.Fatalf("the policy.set: %s (%s); term round %d, clock %d", p.Status, p.Result, w.st.TermRound,
					w.st.Round)
			}
		}},
		{"attack/a voted move to another member still passes", func(c *vctx) {
			w := weekly(c)
			pid := vote(c, w, "host.move", "sb-a")
			mustOK(c.t, w.tickAt(w.st.Proposals[pid].MinRound))
			if p := w.st.Proposals[pid]; p.Status != "applied" || w.st.Moving == nil || w.st.Moving.Name != "sb-a" {
				c.t.Fatalf("a move to sb-a: %s (%s), moving %v", p.Status, p.Result, w.st.Moving)
			}
			mustOK(c.t, w.takeOver(0, w.stmt(0, w.st.Tenure+1), nil, at(w.st.Round)))
			if w.st.HostKey != w.sbs[0].Key {
				c.t.Fatal("sb-a didn't take the move over")
			}
		}},
	}
}

func TestHostingAttackVectors(t *testing.T) {
	for _, v := range hostingAttackVectors() {
		t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: profiles()[0]}) })
	}
}
