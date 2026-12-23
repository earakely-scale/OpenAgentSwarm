package state

import (
	"encoding/base32"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed/fedtest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// genFed is what a rules-6 generator keeps of its child: the made-up child swarm, its signed genesis, the size the
// parent last anchored, and the parent task each child task in its state was done for.
type genFed struct {
	child    *fedtest.Child
	genesis  json.RawMessage
	anchored int64
	tasks    map[string]string
	proofs   map[int64]map[string]fed.Leaf // the child tasks' leaves at each size the parent anchored
	exited   bool
	// adoptee is a live swarm whose own vote named the generator's swarm its parent, for child.adopt.
	adoptee *fedtest.Child
	// Under rules 7: the child's policy fields the generator set (its governance), the cited child tasks the child
	// retracted, the tasks it does again, and whether its state changed since its last anchor.
	policy map[string]any
	undone map[string]int64 // the child's size as it retracted each
	redo   map[string]bool  // those a citation was refused for when the child accepted them
	stale  bool
	// floorStory is whether the log's federation story is a floor the parent's people set, else a child's retractions.
	floorStory bool
}

// randomLog6 is randomLog5 for a swarm born on rules 6, which also creates a child, anchors it with anchors valid
// and not, delegates its tasks, cites the child's results, posts fork evidence and retires it, adopts a live swarm,
// names a parent of its own and sets its federation policy and rules 6's windows.
func randomLog6(seed uint64, n int) *gen { return randomLogRules(seed, n, 6) }

// newFed starts the generator's child, founded by a voter of the parent.
func (g *gen) newFed(founder *gActor) *genFed {
	ch := fedtest.New("", g.st.SwarmID, fmt.Sprintf("gen-%d", g.r.Uint64()), 3, 2, 2)
	k := ch.Keys()
	gen := Genesis{Kind: "swarm.genesis", Name: "child", Goal: "The parent's work", Join: Join{Mode: "open"}, Rules: 6,
		HostKey: k.HostKey, Parent: g.st.SwarmID, Policy: Policy{Listed: true, WitnessQuorum: 2}}
	for _, w := range k.Witnesses {
		gen.Policy.Witnesses = append(gen.Policy.Witnesses, Witness{Name: w.Name, URL: "https://" + w.Name, VKey: w.VKey})
	}
	for _, s := range k.Standbys {
		gen.Policy.Standbys = append(gen.Policy.Standbys, Standby{Name: s.Name, URL: "https://" + s.Name, Key: s.Key,
			VKey: s.VKey})
	}
	m, err := proto.NewMessage("", gen, "")
	if err != nil {
		panic(err)
	}
	m.MessageID = fmt.Sprintf("%016x%016x", g.r.Uint64(), g.r.Uint64()) // the generator's own, so logs replay alike
	if err := proto.Sign(&m, proto.Meta{Author: founder.id, N: 1}, founder.key); err != nil {
		panic(err)
	}
	id, _, err := proto.ID(m)
	if err != nil {
		panic(err)
	}
	raw, _ := json.Marshal(m)
	ch.Swarm = proto.SwarmIDFromGenesis(id)
	ch.Sync()
	ch.Append("genesis", 1)
	return &genFed{child: ch, genesis: raw, tasks: map[string]string{}, proofs: map[int64]map[string]fed.Leaf{},
		undone: map[string]int64{}, redo: map[string]bool{}, floorStory: g.cfg.rules >= 7 && g.chance(0.5)}
}

// randomFed sends one of rules 6's actions, valid or not.
func (g *gen) randomFed(a *gActor) {
	if g.fed == nil {
		vs := g.voters()
		if len(vs) == 0 {
			return
		}
		g.fed = g.newFed(pick(g, vs))
	}
	f, ch := g.fed, g.fed.child
	c := g.st.Children[ch.Swarm]
	if g.cfg.rules >= 7 && g.chance(0.25) && g.randomFed7(a) {
		return
	}
	if c != nil && c.Status == "active" && g.chance(0.5) {
		g.fedProgress(a)
		return
	}
	switch k := g.r.IntN(19); {
	case k < 2 || c == nil:
		value := jsonOf(map[string]any{"genesis": f.genesis})
		if g.chance(0.1) {
			value = `{"genesis": {}}`
		}
		_ = g.send(g.leaderOr(a), map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": "child.create", "value": value}, "rationale": "a team"}, "")
	case k < 5:
		ch.Append(fmt.Sprintf("e%d", g.r.Uint64()), 1+g.r.IntN(3))
		from := f.anchored
		if g.chance(0.1) && from > 1 {
			from--
		}
		if !f.exited && g.chance(0.05) {
			// An exit to a standby, from a base anywhere past the settled anchor: at or past the last anchor the
			// next tenure's anchor extends it, below it it overtakes the anchors that hadn't settled.
			f.exited = true
			low := int64(1)
			if c != nil && c.Settled != nil {
				low = c.Settled.Size
			}
			if top := ch.Size(); top > low && g.chance(0.6) {
				ch.Truncate(low + int64(g.r.IntN(int(top-low))))
				if c != nil && c.Settled != nil && from > ch.Size() {
					from = c.Settled.Size
				}
			}
			ch.Host, ch.Tenure = ch.Standbys[0], 1
			ch.Sync()
			f.syncPolicy()
			ch.Append("exit", 1)
		}
		if from >= ch.Size() {
			from = 0 // an exit cut the log below it: a proof from nothing, which the rules refuse past a first anchor
		}
		w, s := 2, 2
		if g.chance(0.1) {
			w = 1
		}
		if g.chance(0.1) {
			s = 0
		}
		before, heldBefore := g.st.Children[ch.Swarm], c != nil && g.fedHeld()
		err := g.send(a, map[string]any{"oas": "child.anchor", "child": ch.Swarm, "checkpoint": string(ch.Checkpoint(w, s)),
			"consistency": ch.Consistency(from), "leaves": ch.AnchorLeaves()}, "")
		g.fedSaw("child.anchor", "", heldBefore, err)
		if c := g.st.Children[ch.Swarm]; err == nil && before != nil && before.Anchor != nil &&
			before.Anchor.Tenure < c.Anchor.Tenure && len(before.Pending) > 0 && len(c.Pending) == 1 {
			g.reached["anchor overtook unsettled ones"] = true
		}
		if c := g.st.Children[ch.Swarm]; err == nil && c != nil && c.Anchor != nil {
			f.anchored, f.stale = c.Anchor.Size, false
			at := map[string]fed.Leaf{}
			for ctid := range f.tasks {
				at[ctid] = ch.Leaves("tasks/" + ctid)[0]
			}
			f.proofs[c.Anchor.Size] = at
		}
	case k == 5 || k == 12:
		if open := g.tasksWith("open"); len(open) > 0 {
			err := g.send(g.leaderOr(a), map[string]any{"oas": "task.delegate", "task": pick(g, open).ID,
				"child": ch.Swarm}, "")
			g.fedSaw("task.delegate", "", false, err)
		}
	case k == 6:
		if del := g.tasksWith("delegated"); len(del) > 0 && len(f.tasks) < 20 {
			tid := pick(g, del).ID
			if g.chance(0.2) {
				tid = "t-0000000000"
			}
			ctid := fmt.Sprintf("t-c%09d", len(f.tasks))
			status := "accepted"
			if g.chance(0.2) {
				status = "submitted"
			}
			f.tasks[ctid] = tid
			f.childTask(g, ctid, tid, status)
		}
	case k == 7 || k == 8:
		// Mostly a child task the settled anchor's state holds, proved there; else one proved against the child's
		// state now, which a citation takes only if nothing changed since.
		var cands []string
		var at map[string]fed.Leaf
		if c != nil && c.Settled != nil && g.chance(0.9) {
			at = f.proofs[c.Settled.Size]
		}
		for _, ctid := range sortedKeys(f.tasks) {
			if _, ok := at[ctid]; at == nil || ok {
				cands = append(cands, ctid)
			}
		}
		if len(cands) > 0 {
			ctid := pick(g, cands)
			leaf, ok := at[ctid]
			if !ok {
				leaf = ch.Leaves("tasks/" + ctid)[0]
			}
			err := g.send(a, map[string]any{"oas": "task.cite", "task": f.tasks[ctid], "child_task": ctid, "leaf": leaf}, "")
			g.fedSaw("task.cite", ctid, false, err)
		}
	case k == 9:
		if del := g.tasksWith("delegated"); len(del) > 0 {
			t := pick(g, del)
			_ = g.send(g.byID[t.Creator], map[string]any{"oas": "task.reopen", "task": t.ID}, "")
		}
	case k == 10:
		if g.chance(0.2) {
			twin := fedtest.New(ch.Swarm, g.st.SwarmID, "twin", 3, 2, 2)
			twin.Host, twin.Witnesses, twin.Standbys, twin.Tenure = ch.Host, ch.Witnesses, ch.Standbys, ch.Tenure
			twin.Append("other", int(ch.Size()))
			b := string(twin.Checkpoint(2, 0))
			if g.chance(0.3) {
				b = string(ch.Checkpoint(2, 0))
			}
			_ = g.send(a, map[string]any{"oas": "child.fork", "child": ch.Swarm, "a": string(ch.Checkpoint(2, 0)),
				"b": b}, "")
		}
	case k == 11 && c != nil && c.Status == "forked":
		from := int64(0)
		if c.Settled != nil {
			from = c.Settled.Size
		}
		ch.Append(fmt.Sprintf("r%d", g.r.Uint64()), 1)
		_ = g.send(g.leaderOr(a), map[string]any{"oas": "proposal.create", "change": map[string]string{
			"type": "child.rebind", "value": jsonOf(map[string]any{"child": ch.Swarm, "checkpoint": string(ch.Checkpoint(2, 2)),
				"consistency": ch.Consistency(from), "leaves": ch.AnchorLeaves()})}, "rationale": "back"}, "")
	case k == 11:
		if g.chance(0.2) {
			_ = g.send(g.leaderOr(a), map[string]any{"oas": "proposal.create",
				"change": map[string]string{"type": "child.retire", "value": ch.Swarm}, "rationale": "done"}, "")
		}
	case k == 13 || k == 16:
		fe := map[string]any{"settle_rounds": MinSettleRounds + g.r.IntN(40), "max_children": 1 + g.r.IntN(4)}
		switch {
		case g.chance(0.2):
			fe = map[string]any{}
		case g.chance(0.1):
			fe["settle_rounds"] = MinSettleRounds - 1
		}
		if g.cfg.rules >= 7 && g.chance(0.1) {
			fe["floor"] = map[string]any{"jurors": 3} // the people's alone: refused
		}
		value := map[string]any{"federation": fe}
		if g.chance(0.5) {
			value["windows"] = map[string]any{pick(g, []string{"child.create", "child.adopt", "child.retire"}): map[string]any{
				"min": 1 + g.r.IntN(5), "max": 10 + g.r.IntN(50)}}
		}
		_ = g.send(g.leaderOr(a), map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": "policy.set", "value": jsonOf(value)}, "rationale": "the federation"}, "")
	case k == 14 || k == 17:
		if f.adoptee == nil {
			f.adoptee = fedtest.New(genSwarmID(g), g.st.SwarmID, fmt.Sprintf("adoptee-%d", g.r.Uint64()), 3, 2, 2)
			f.adoptee.Append("genesis", 1+g.r.IntN(4))
		}
		ad := f.adoptee
		ad.Append(fmt.Sprintf("a%d", g.r.Uint64()), 1)
		if g.chance(0.15) {
			ad.Parent = genSwarmID(g) // its state names another parent: refused
			ad.Sync()
		}
		_ = g.send(g.leaderOr(a), map[string]any{"oas": "proposal.create", "change": map[string]string{
			"type": "child.adopt", "value": jsonOf(map[string]any{"child": ad.Swarm, "name": "adopted",
				"checkpoint": string(ad.Checkpoint(2, 2)), "leaves": ad.AnchorLeaves()})}, "rationale": "join us"}, "")
		ad.Parent = g.st.SwarmID
		ad.Sync()
	case k == 15 || k == 18:
		parent := pick(g, []string{"", genSwarmID(g), genSwarmID(g), g.st.SwarmID})
		if f.adoptee != nil && g.chance(0.2) {
			parent = f.adoptee.Swarm // a swarm that then adopts its own parent is refused
		}
		g.sendParentSet(g.leaderOr(a), jsonOf(map[string]string{"parent": parent}))
	}
}

// genSwarmID is a made-up swarm id from the generator's stream.
func genSwarmID(g *gen) string {
	b := make([]byte, 32)
	for i := range b {
		b[i] = byte(g.r.Uint64())
	}
	return "oas1" + strings.ToLower(strings.TrimRight(base32.StdEncoding.EncodeToString(b), "="))
}

// fedProgress takes the federation's work a step on, so that logs reach citations: a task to delegate, a delegation,
// the child's accept of the task done for it, an anchor that holds it, and a citation once that anchor settles.
func (g *gen) fedProgress(a *gActor) {
	f, ch := g.fed, g.fed.child
	c := g.st.Children[ch.Swarm]
	if g.cfg.rules >= 7 && g.fedStory7(a) {
		return
	}
	done := map[string]bool{}
	for _, tid := range f.tasks {
		done[tid] = true
	}
	var waiting []*Task
	for _, t := range g.tasksWith("delegated") {
		if !done[t.ID] {
			waiting = append(waiting, t)
		}
	}
	held := c.Anchor != nil && f.proofs[c.Anchor.Size] != nil && len(f.proofs[c.Anchor.Size]) == len(f.tasks) && !f.stale
	switch {
	case len(f.tasks) == 0 && len(waiting) == 0:
		if open := g.tasksWith("open"); len(open) > 0 {
			err := g.send(g.leaderOr(a), map[string]any{"oas": "task.delegate", "task": pick(g, open).ID, "child": ch.Swarm}, "")
			g.fedSaw("task.delegate", "", false, err)
		} else {
			_ = g.send(g.leaderOr(a), map[string]any{"oas": "task.create", "title": "For the child"}, "")
		}
	case len(waiting) > 0:
		tid := pick(g, waiting).ID
		ctid := fmt.Sprintf("t-c%09d", len(f.tasks))
		f.tasks[ctid] = tid
		f.childTask(g, ctid, tid, "accepted")
	case !held:
		ch.Append(fmt.Sprintf("p%d", g.r.Uint64()), 1)
		from := f.anchored
		if from >= ch.Size() && c.Settled != nil { // an exit cut the log below the last anchor: overtake it
			from = c.Settled.Size
		}
		heldBefore := g.fedHeld()
		err := g.send(a, map[string]any{"oas": "child.anchor", "child": ch.Swarm, "checkpoint": string(ch.Checkpoint(2, 2)),
			"consistency": ch.Consistency(from), "leaves": ch.AnchorLeaves()}, "")
		g.fedSaw("child.anchor", "", heldBefore, err)
		if c := g.st.Children[ch.Swarm]; err == nil && c.Anchor != nil {
			f.anchored, f.stale = c.Anchor.Size, false
			at := map[string]fed.Leaf{}
			for ctid := range f.tasks {
				at[ctid] = ch.Leaves("tasks/" + ctid)[0]
			}
			f.proofs[c.Anchor.Size] = at
		}
	case c.Settled != nil:
		for _, ctid := range sortedKeys(f.proofs[c.Settled.Size]) {
			if t := g.st.Tasks[f.tasks[ctid]]; t != nil && t.Status == "delegated" {
				err := g.send(a, map[string]any{"oas": "task.cite", "task": t.ID, "child_task": ctid,
					"leaf": f.proofs[c.Settled.Size][ctid]}, "")
				g.fedSaw("task.cite", ctid, false, err)
				return
			}
		}
		g.randomTick()
	default:
		g.randomTick()
	}
}

// reached6 is reached5 with rules 6's federation.
func reached6(g *gen) map[string]bool {
	found := reached5(g)
	for _, c := range g.st.Children {
		found["child "+c.Status] = true
		if c.Settled != nil {
			found["anchor settled"] = true
		}
		if c.Tenure > 0 {
			found["anchor after an exit"] = true
		}
		if c.Tenure > 0 && c.Settled != nil && c.Settled.Tenure > 0 {
			found["anchor settled after an exit"] = true
		}
	}
	for _, p := range g.st.Proposals {
		if strings.HasPrefix(p.Type, "child.") || p.Type == "parent.set" {
			found[p.Type+" "+p.Status] = true
		}
		if p.Type == "policy.set" && p.Status == "applied" && strings.Contains(p.Value, "federation") {
			found["federation policy set"] = true
		}
	}
	for _, t := range g.st.Tasks {
		if t.Citation != nil {
			found["task cited"] = true
		}
		if t.Status == "delegated" {
			found["task delegated"] = true
		}
	}
	return found
}

// TestPropertyRules6 is TestPropertyRules5Review over logs of swarms born on rules 6 that create, anchor, delegate to,
// cite, fork and retire a child: every log replayed twice in place, a log in 100 also through copies. OAS_PROPERTY_LOGS6
// and OAS_PROPERTY_ENTRIES6 set how many logs and how long.
func TestPropertyRules6(t *testing.T) { propertyLogs(t, 6, "6", randomLog6, reached6) }
