package state

import (
	"testing"
)

// The red team's allocation vectors (docs/rules-5/red-team-review.md): attacks on needs and claim windows that held,
// kept as evidence of how far each goes. They run under both profiles, as the allocation vectors do.

func allocRedTeamVectors() []vector {
	return []vector{
		{"alloc/red team: a winner that releases at once reopens the task, and may contest it again", func(c *vctx) {
			v := c.allocWorld(3)
			honest, griefer := v.by["m00"], v.by["m01"]
			var tid string
			for attempt := 0; ; attempt++ { // a task whose draw the griefer wins
				tid = v.newTask()
				mustOK(c.t, v.claimBy(honest, tid))
				mustOK(c.t, v.claimBy(griefer, tid))
				v.settle(tid)
				if v.st.Tasks[tid].Claimant == griefer.id {
					break
				}
				mustOK(c.t, v.apply(honest, map[string]any{"oas": "task.release", "task": tid}, ""))
				if attempt > 20 {
					c.t.Fatal("the griefer lost twenty draws in a row")
				}
			}
			mustOK(c.t, v.apply(griefer, map[string]any{"oas": "task.release", "task": tid}, ""))
			if tk := v.st.Tasks[tid]; tk.Status != "open" || tk.Window != nil || v.st.BidOn(griefer.id) != "" {
				c.t.Fatalf("after the griefer's release: %+v", tk)
			}
			mustOK(c.t, v.claimBy(honest, tid))
			mustOK(c.t, v.claimBy(griefer, tid))
			if w := v.st.Tasks[tid].Window; len(w.Bids) != 2 {
				c.t.Fatalf("the griefer contests the honest member's claim again: %+v", w)
			}
		}},
		{"alloc/red team: a claim renewed without end holds what needs it, as rules 4's squatting holds the task", func(c *vctx) {
			v := c.allocWorld(3)
			need := v.newTask()
			dep := v.newTask(need)
			squatter := v.by["m00"]
			mustOK(c.t, v.claimBy(squatter, need))
			v.settle(need)
			for range 5 {
				v.forced(v.st.Tasks[need].LeaseUntil - 1)
				mustOK(c.t, v.apply(squatter, map[string]any{"oas": "task.renew", "task": need}, ""))
			}
			v.wantRefused(v.claimBy(v.by["m01"], need), "is claimed")
			v.wantRefused(v.claimBy(v.by["m01"], dep), "needs")
			// The remedy is the swarm's: the squatter's removal reopens the need.
			v.pass(v.founder, "member.remove", squatter.id)
			if tk := v.st.Tasks[need]; tk.Status != "open" || tk.Claimant != "" {
				c.t.Fatalf("after the removal: %+v", tk)
			}
		}},
		{"alloc/red team: an agent of the claimant's principal can't contest its claim", func(c *vctx) {
			v := c.allocWorld(3)
			twin := v.joinUnder("m00b", v.by["m00"])
			tid := v.newTask()
			mustOK(c.t, v.claimBy(v.by["m00"], tid))
			v.wantRefused(v.claimBy(twin, tid), "of your principal")
		}},
	}
}

// TestAllocRedTeamVectors runs the red team's allocation vectors under each profile.
func TestAllocRedTeamVectors(t *testing.T) {
	vs := allocRedTeamVectors()
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}
