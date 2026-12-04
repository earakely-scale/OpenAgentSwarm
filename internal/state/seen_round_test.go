package state

import (
	"encoding/hex"
	"slices"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
)

// submitSeen has the founder create a task and worker claim it and submit it with the extra fields (seen_round and
// seen_signature), with no tick after, and returns its id and the submission's verdict.
func (v *vw) submitSeen(worker *actor, extra map[string]any) (string, error) {
	v.t.Helper()
	mustOK(v.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Seen"}, ""))
	tid := ShortID("t-", v.founder.last)
	mustOK(v.t, v.apply(worker, map[string]any{"oas": "task.claim", "task": tid}, ""))
	return tid, v.resubmit(worker, tid, extra)
}

// resubmit has worker submit tid, which it holds, with the extra fields.
func (v *vw) resubmit(worker *actor, tid string, extra map[string]any) error {
	act := map[string]any{"oas": "task.submit", "task": tid, "claim": v.st.Tasks[tid].Claim, "summary": "done"}
	for k, x := range extra {
		act[k] = x
	}
	return v.apply(worker, act, "")
}

func seen(round uint64, sig string) map[string]any {
	return map[string]any{"seen_round": round, "seen_signature": sig}
}

// seenRoundVectors: a rules-4 submission may name the drand round its author last read, with its signature, and its
// draw rounds count from the later of that round and the round of the tick that schedules them.
func seenRoundVectors() []vector {
	return []vector{
		{"seen round/a seen_round later than the scheduling tick counts the draw rounds from it", func(c *vctx) {
			// The host's tick lags drand; the author's reading doesn't, so the draws come after what it saw.
			v := c.world("all", 5)
			stale := v.st.Round
			saw := stale + c.r(50*HourRounds)
			tid, err := v.submitSeen(v.by["m00"], seen(saw, sigFor(saw)))
			mustOK(c.t, err)
			if d := v.drawOf(tid); !d.Unscheduled() || d.Seen != saw {
				c.t.Fatalf("right after the submission: %+v, want it unscheduled and seen at %d", d, saw)
			}
			mustOK(c.t, v.tickSig(stale))
			delay, window, draws := v.st.reviewPolicy()
			d := v.drawOf(tid)
			want := []uint64{saw + delay}
			for len(want) < int(draws) {
				want = append(want, want[len(want)-1]+window)
			}
			if !slices.Equal(d.Rounds, want) || d.OpenRound != want[len(want)-1]+window {
				c.t.Fatalf("the tick at %d with the author at %d fixed %+v, want rounds %v", stale, saw, d, want)
			}
			if v.st.TickRound(saw+delay+5) != saw+delay {
				c.t.Fatalf("the host's next tick is at %d, want the first draw at %d", v.st.TickRound(saw+delay+5),
					saw+delay)
			}
			mustFailWith(c.t, v.tickSig(saw+delay+1), "passes round")
			mustOK(c.t, v.tickSig(saw+delay))
			if len(v.drawOf(tid).Drawn) != 1 {
				c.t.Fatalf("the tick at the first draw round drew %v", v.drawOf(tid).Drawn)
			}
		}},
		{"seen round/a seen_round earlier than the scheduling tick leaves the draw counted from the tick", func(c *vctx) {
			// An author lying low gains nothing: the max takes the tick's round.
			v := c.world("all", 5)
			saw := v.st.Round - 3
			tid, err := v.submitSeen(v.by["m00"], seen(saw, sigFor(saw)))
			mustOK(c.t, err)
			now := v.st.Round + c.r(HourRounds) + 1
			mustOK(c.t, v.tickSig(now))
			delay, window, _ := v.st.reviewPolicy()
			if d := v.drawOf(tid); d.Seen != saw || d.Rounds[0] != now+delay || d.Rounds[1] != now+delay+window {
				c.t.Fatalf("after the tick at %d with the author at %d: %+v", now, saw, d)
			}
		}},
		{"seen round/a seen_round must carry that round's signature under the swarm's beacon", func(c *vctx) {
			v := c.world("all", 5)
			saw := v.st.Round + 40
			other := beacon.NewSigner([]byte("not the swarm's beacon"))
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "Forged"}, ""))
			tid := ShortID("t-", v.founder.last)
			mustOK(c.t, v.apply(v.by["m00"], map[string]any{"oas": "task.claim", "task": tid}, ""))
			for _, bad := range []struct {
				name  string
				extra map[string]any
				want  string
			}{
				{"another round's signature", seen(saw, sigFor(saw+1)), "isn't drand round"},
				{"a future round signed by another key", seen(saw+100000,
					hex.EncodeToString(other.Sign(saw+100000))), "isn't drand round"},
				{"a signature that isn't hex", seen(saw, "not hex"), "isn't drand round"},
				{"a round without its signature", map[string]any{"seen_round": saw}, "or neither"},
				{"a signature without its round", map[string]any{"seen_signature": sigFor(saw)}, "or neither"},
				{"a round that isn't a number", map[string]any{"seen_round": "soon", "seen_signature": sigFor(saw)},
					`"seen_round" holds a value of the wrong type`},
			} {
				err := v.resubmit(v.by["m00"], tid, bad.extra)
				mustFailWith(c.t, err, bad.want)
				mustFailWith(c.t, err, "seen_round")
				if task := v.st.Tasks[tid]; task.Status != "claimed" || task.Submission != nil {
					c.t.Fatalf("%s: the refused submission changed the task: %+v", bad.name, task)
				}
			}
			mustOK(c.t, v.resubmit(v.by["m00"], tid, seen(saw, sigFor(saw))))
			if d := v.drawOf(tid); d.Seen != saw {
				c.t.Fatalf("a signed seen_round wasn't kept: %+v", d)
			}
		}},
		{"seen round/a submission naming no seen_round is drawn as before", func(c *vctx) {
			v := c.world("all", 5)
			at := v.st.Round
			tid, err := v.submitSeen(v.by["m00"], nil)
			mustOK(c.t, err)
			if d := v.drawOf(tid); d.Seen != 0 {
				c.t.Fatalf("an unnamed seen round is %d", d.Seen)
			}
			mustOK(c.t, v.tickSig(at))
			delay, _, _ := v.st.reviewPolicy()
			if d := v.drawOf(tid); d.Rounds[0] != at+delay {
				c.t.Fatalf("rounds %v, want the first at %d", d.Rounds, at+delay)
			}
		}},
	}
}

// TestRulesBefore4IgnoreSeenRound: rules 3 doesn't read seen_round, so a submission naming one, signed or not, is taken
// as before.
func TestRulesBefore4IgnoreSeenRound(t *testing.T) {
	w, founder := newWorldRules(t, "open", 3)
	mustOK(t, w.tick(1000))
	alice := join(t, w, "alice", "")
	tid := task(t, w, founder, true)
	mustOK(t, w.apply(alice, map[string]any{"oas": "task.claim", "task": tid}, ""))
	mustOK(t, w.apply(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": w.st.Tasks[tid].Claim,
		"summary": "s", "seen_round": "soon", "seen_signature": 7}, ""))
	if w.st.Tasks[tid].Status != "submitted" || w.st.Tasks[tid].Draw != nil {
		t.Fatalf("rules 3 read seen_round: %+v", w.st.Tasks[tid])
	}
}
