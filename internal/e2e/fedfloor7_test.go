package e2e

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestFederationFloorThroughTheHost drives rules 7's federation floor through a host with real bridges: a
// rules-7 parent and child, each witnessed by three witnesses with a quorum of two. The parent votes the child in and
// delegates it a task; then the parent's people set a floor of a juror adjudicator of three jurors by a signed
// governance.set. The child's first anchor shows no governance: the parent holds it, its governance view lists it with
// what it lacks, its bridge refuses a delegation to it, and the child's bridge raises FLOOR. The child's people choose
// small-trusted, the child does the task, and the parent's bridge refuses its citation before sending while the child
// is held. The next anchor lifts the hold, FLOOR resolves, and once it settles the citation accepts the parent task.
// Then the child retracts its task (a challenge, a short bench's yes); once an anchor of that settles, the parent's
// bridge takes the leaf from the child's material and the task.uncite reopens the parent task, delegated again. About
// 11 s, most of it waiting on ticks, draws and witnessed checkpoints: CI runs it in the federation step, without -race.
func TestFederationFloorThroughTheHost(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector for its budget; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	jump, drandURL := jumpingDrand(t)
	wr := startWitnessRig(t, 3)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	for _, w := range wr.ws {
		w.AddLogList(ctx, r.url+"/witness/logs")
	}
	founder, none := proto.NewKey(), 0
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(),
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds, AnchorStandbys: &none}}
	wr.policy(&pp, 2)
	_, purl, pid := postSignedGenesis(t, r, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: r.h.HostKey(), Policy: pp, Rules: 7})
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Lease: 60000,
		Review: &state.ReviewPolicy{Delay: 1, Window: 2000, Draws: 1}, Claims: &state.ClaimsPolicy{Window: 20}}
	wr.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, r, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: r.h.HostKey(), Policy: cp, Rules: 7,
		Parent: pid})

	pb := member(t, purl, pid, "founder", founder, r.url, "")
	cb := childMember(t, curl, cid, founder, r.url, purl)
	pb.CheckpointEvery, cb.CheckpointEvery = 200*time.Millisecond, 200*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { pb.Serve(ctx) })
	goWait(t, ctx, func(ctx context.Context) { cb.Serve(ctx) })
	kids := map[string]*bridge.Bridge{"founder": cb}
	for _, name := range []string{"worker", "carol", "dan"} {
		b := joined(t, ctx, curl, cid, name, r.url, t.TempDir())
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		kids[name] = b
	}
	worker := kids["worker"]
	waitFor(t, "the child's members", func() bool { return len(cb.State().Members) == 4 })
	pc := bridge.NewClient(pb.Dir)
	waitFor(t, "the parent's bridge", func() bool { return pb.State().SwarmID == pid })

	// The parent votes the child in and delegates it a task, and a second task waits.
	var res bridge.Result
	value, _ := json.Marshal(map[string]any{"genesis": genesis})
	if err := pc.Call(ctx, "/propose", map[string]any{"type": "child.create", "value": string(value),
		"rationale": "the seals need a team of their own"}, &res); err != nil {
		t.Fatal(err)
	}
	if err := pc.Call(ctx, "/vote", map[string]any{"proposal": state.ShortID("p-", res.ID), "choice": "yes"},
		nil); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the child, voted in", func() bool {
		c := pb.State().Children[cid]
		return c != nil && c.Status == "active"
	})
	var ptasks []string
	for _, title := range []string{"Seals", "More seals"} {
		if err := pc.Call(ctx, "/task", map[string]any{"title": title}, &res); err != nil {
			t.Fatal(err)
		}
		ptasks = append(ptasks, res.Task)
	}
	ptask := ptasks[0]
	if err := pc.Call(ctx, "/task-delegate", map[string]any{"task": ptask, "child": cid}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the delegation", func() bool { return pb.State().Tasks[ptask].Status == "delegated" })

	// Each swarm's founder's person binds a root key and signs its governance.set on its own device.
	root := persontest.Ed25519(persontest.Seed("e2e rules-7 federation floor root"))
	govern := func(b *bridge.Bridge, swarm, value, why string) {
		t.Helper()
		c := bridge.NewClient(b.Dir)
		fp := b.State().Members["founder"].Principal
		l := person.Line{Swarm: swarm, Principal: fp, Action: person.Action{Key: root.Key.String()}}
		l.Action.Sigs = append(l.Action.Sigs, root.BindingSig(l.Statement()))
		if err := c.Call(ctx, "/person-key", map[string]any{"line": l.String()}, nil); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the root bound in "+swarm, func() bool { return b.State().People[fp] != nil })
		r0 := b.State().Round
		open := person.SigLine{Kind: person.KindProposal, Swarm: swarm, Principal: fp, Type: "governance.set",
			Value: value, Rationale: why, Round: r0}
		open.Sig = root.SignStatement(person.ProposalStatement(swarm, fp, "governance.set", value, why, nil, r0))
		var opened struct {
			Proposal string `json:"proposal"`
		}
		if err := c.Call(ctx, "/person-sig", map[string]any{"line": open.String()}, &opened); err != nil {
			t.Fatalf("the person's governance.set: %v", err)
		}
		p := b.State().Proposals[opened.Proposal]
		yes := person.SigLine{Kind: person.KindVote, Swarm: swarm, Principal: fp, Proposal: p.ID, Choice: "yes",
			Round: r0}
		yes.Sig = root.SignStatement(person.VoteStatement(swarm, fp, p.ID, p.Thread, p.Type, p.Value, "yes", r0))
		if err := c.Call(ctx, "/person-sig", map[string]any{"line": yes.String()}, nil); err != nil {
			t.Fatal(err)
		}
		jump(p.MinRound)
		waitForWithin(t, "the governance.set applied in "+swarm, 30*time.Second, func() bool {
			return b.State().Proposals[p.ID].Status == "applied"
		})
	}
	govern(pb, pid, `{"preset":"base","set":{"floor":{"jurors":3}}}`, "we cite only work judged by jurors")
	if f := pb.State().FederationFloor(); f == nil || f.Jurors != 3 {
		t.Fatalf("the floor: %+v", f)
	}

	// The child's first anchor reads no governance: the parent holds it.
	anchored := func(m *bridge.AnchorMaterial) {
		t.Helper()
		if err := pc.Call(ctx, "/anchor", m, nil); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the anchor", func() bool {
			c := pb.State().Children[cid]
			return c.Anchor != nil && c.Anchor.Size == checkpointSize(t, m.Checkpoint)
		})
	}
	settled := func(m *bridge.AnchorMaterial) {
		t.Helper()
		size := checkpointSize(t, m.Checkpoint)
		waitWindow(t, "the anchor settled", func() bool {
			c := pb.State().Children[cid]
			for _, a := range c.Pending {
				jump(a.Settles)
			}
			return c.Settled != nil && c.Settled.Size == size
		})
	}
	// material is the child's anchor material past size from, with the child task's leaf showing it status when
	// task is given.
	material := func(from int64, task, status string) *bridge.AnchorMaterial {
		t.Helper()
		var m *bridge.AnchorMaterial
		var tasks []string
		if task != "" {
			tasks = []string{task}
		}
		waitWindow(t, "anchor material past the last anchor", func() bool {
			var err error
			if m, err = cb.AnchorMaterial(ctx, from, tasks); err != nil || checkpointSize(t, m.Checkpoint) <= from {
				return false
			}
			var tk struct{ Status string }
			return task == "" || m.Tasks[0].Value != nil && json.Unmarshal(m.Tasks[0].Value, &tk) == nil &&
				tk.Status == status
		})
		return m
	}
	floorAlarm := func() string {
		if err := cb.ReadParent(ctx); err != nil {
			t.Logf("reading the parent: %v", err)
		}
		for _, a := range cb.Status()["open_alarms"].([]string) {
			if strings.Contains(a, "FLOOR:") {
				return a
			}
		}
		return ""
	}
	m1 := material(0, "", "")
	anchored(m1)
	if g := pb.Governance().Federation; g == nil || len(g.Held) != 1 || g.Held[0].Child != cid ||
		!strings.Contains(g.Held[0].Lacks, "at least 3 jurors, and its anchored policy has no juror adjudicator") {
		t.Fatalf("the parent's governance view: %+v", g)
	}
	if err := pc.Call(ctx, "/task-delegate", map[string]any{"task": ptasks[1], "child": cid}, nil); err == nil ||
		!strings.Contains(err.Error(), "your bridge won't send that: "+cid+" is held below this swarm's "+
			"federation floor") {
		t.Fatalf("a delegation to the held child: %v", err)
	}
	waitWindow(t, "the child's bridge raising FLOOR", func() bool {
		return strings.Contains(floorAlarm(), "FLOOR: the parent "+pid+" holds this swarm below its federation floor")
	})
	if g := cb.Governance().Federation; g == nil || g.Parent == nil || !g.Parent.Held || g.Parent.Floor.Jurors != 3 {
		t.Fatalf("the child's governance view: %+v", g)
	}

	// The child's people choose small-trusted, a bench of three jurors; then the child does the task.
	govern(cb, cid, `{"preset":"small-trusted"}`, "our parent cites work juried")
	if _, err := cb.Send(ctx, map[string]any{"oas": "task.create", "title": "Seals, for the parent",
		"origin": state.TaskOrigin{Swarm: pid, Task: ptask}}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	var ctask string
	waitFor(t, "the child task", func() bool {
		for _, tk := range worker.State().Tasks {
			ctask = tk.ID
		}
		return ctask != ""
	})
	thread := worker.State().Tasks[ctask].Thread
	if _, err := worker.Send(ctx, map[string]any{"oas": "task.claim", "task": ctask}, "", nil, thread); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the claim, its window closed", func() bool {
		tk := worker.State().Tasks[ctask]
		if w := tk.Window; w != nil && w.Close != 0 {
			jump(max(w.Close, w.Draw) + 1)
		}
		return tk.Status == "claimed" && tk.Window == nil
	})
	if _, err := worker.Send(ctx, map[string]any{"oas": "task.submit", "task": ctask,
		"claim": worker.State().Tasks[ctask].Claim, "summary": "sealed"}, "", nil, thread); err != nil {
		t.Fatal(err)
	}
	var reviewer string
	waitWindow(t, "the submission's reviewer drawn", func() bool {
		tk := cb.State().Tasks[ctask]
		if tk.Draw != nil {
			if r, ok := tk.Draw.Pending(); ok {
				jump(r)
			} else if len(tk.Draw.Drawn) > 0 && !tk.Draw.Unscheduled() {
				jump(tk.Draw.OpenRound)
				reviewer = tk.Draw.Drawn[len(tk.Draw.Drawn)-1]
			}
		}
		return tk.Status == "submitted" && reviewer != "" && cb.State().Round >= tk.Draw.OpenRound
	})
	sub := cb.State().Tasks[ctask].Submission.Entry
	if _, err := kids[reviewer].Send(ctx, map[string]any{"oas": "task.review", "task": ctask, "decision": "accept",
		"submission": sub}, "the seals hold", nil, thread); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the child's accept", func() bool {
		tk := cb.State().Tasks[ctask]
		if tk.Draw != nil {
			if r, ok := tk.Draw.Pending(); ok {
				jump(r)
			}
		}
		return tk.Status == "accepted"
	})

	// While the parent holds the child, its bridge refuses the citation before sending; the next anchor lifts it.
	m2 := material(checkpointSize(t, m1.Checkpoint), ctask, "accepted")
	if err := pc.Call(ctx, "/cite", map[string]any{"task": ptask, "child_task": ctask, "leaf": m2.Tasks[0]},
		nil); err == nil || !strings.Contains(err.Error(), "your bridge won't send that: "+cid+" is held below") {
		t.Fatalf("a citation of the held child: %v", err)
	}
	anchored(m2)
	if g := pb.Governance().Federation; g == nil || len(g.Held) != 0 {
		t.Fatalf("the hold lifted, yet the view says %+v", g)
	}
	waitWindow(t, "the child's bridge resolving FLOOR", func() bool { return floorAlarm() == "" })
	settled(m2)
	if err := pc.Call(ctx, "/cite", map[string]any{"task": ptask, "child_task": ctask, "leaf": m2.Tasks[0]},
		nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the parent task accepted", func() bool { return pb.State().Tasks[ptask].Status == "accepted" })

	// The child retracts its task: a member who is no party challenges it, and the case's short bench, the last
	// member, says yes.
	var others []*bridge.Bridge
	for _, name := range []string{"carol", "dan", "founder"} {
		if name != reviewer {
			others = append(others, kids[name])
		}
	}
	carol, dan := others[0], others[1]
	if err := pc.Call(ctx, "/uncite", map[string]any{"task": ptask, "material": m2}, nil); err == nil ||
		!strings.Contains(err.Error(), "the child task is accepted in the state of "+cid+"'s settled anchor") {
		t.Fatalf("an uncite while the child task stands: %v", err)
	}
	if _, err := carol.Send(ctx, map[string]any{"oas": "task.challenge", "task": ctask, "evidence": []int64{sub}},
		"the seals leak", nil, thread); err != nil {
		t.Fatal(err)
	}
	var pcase *state.Proposal
	waitFor(t, "the task.retract case", func() bool {
		for _, p := range dan.State().Proposals {
			if p.Type == "task.retract" && p.Value == ctask {
				pcase = p
			}
		}
		return pcase != nil
	})
	if _, err := dan.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pcase.ID, "choice": "yes"},
		"they leak", nil, pcase.Thread); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the child task retracted", func() bool {
		jump(pcase.MinRound)
		return cb.State().Tasks[ctask].Status == "open"
	})

	// Once an anchor of the retraction settles, the task.uncite reopens the parent task, delegated to the child again.
	m3 := material(checkpointSize(t, m2.Checkpoint), ctask, "open")
	anchored(m3)
	if err := pc.Call(ctx, "/uncite", map[string]any{"task": ptask, "material": m3}, nil); err == nil ||
		!strings.Contains(err.Error(), "your bridge won't send that: ") {
		t.Fatalf("an uncite before its anchor settled: %v", err)
	}
	settled(m3)
	if err := pc.Call(ctx, "/uncite", map[string]any{"task": ptask, "material": m3}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the parent task reopened", func() bool {
		tk := pb.State().Tasks[ptask]
		return tk.Status == "delegated" && tk.Citation == nil && len(tk.Uncites) == 1 && tk.Uncites[0].Task == ctask
	})
}
