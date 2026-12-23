package state

import (
	"encoding/json"
	"maps"
	"strings"
)

// randomFed7 now and then sends or makes one of the federation floor's moves under rules 7, valid or not: the child's
// governance rewritten, at the parent's floor or not; a cited child task the child retracts; a task.uncite proved from
// the settled anchor, the child's state now or another task's leaf; a floor the parent's people set; or child.hold,
// which rules 7 keep and don't read. It reports whether it did anything.
func (g *gen) randomFed7(a *gActor) bool {
	f, ch := g.fed, g.fed.child
	if g.st.Children[ch.Swarm] == nil {
		return false
	}
	switch g.r.IntN(6) {
	case 0:
		gov := map[string]any{"preset": presetOpenPublic,
			"adjudicator": pick(g, []string{adjElectorate, adjPanel, adjJurors, adjPanelJurors}),
			"jurors":      pick(g, []int{0, 3, 5, 15}), "since": ch.Size(),
			"auditors": map[string]any{"permille": pick(g, []uint64{0, 100, 500}), "window_rounds": 1200}}
		if g.chance(0.5) {
			gov["protected"] = map[string][]string{"main": {"scripts/**"}}
		}
		extra := map[string]any{"governance": gov}
		if g.chance(0.3) {
			extra["audit"] = map[string]any{"rate_permille": pick(g, []int{0, 100, 500})}
		}
		f.setPolicy(extra)
	case 1:
		return g.retract7()
	case 2, 3:
		var cited []*Task
		for _, tid := range sortedKeys(g.st.Tasks) {
			if t := g.st.Tasks[tid]; t.Citation != nil && t.Citation.Child == ch.Swarm {
				cited = append(cited, t)
			}
		}
		if len(cited) == 0 {
			return false
		}
		t := pick(g, cited)
		ctid := t.Citation.Task
		leaf, ok := f.proofs[g.settledSize()][ctid]
		switch {
		case ok && g.chance(0.7):
		case g.chance(0.5):
			leaf = ch.Leaves("tasks/" + ctid)[0]
		default:
			leaf = ch.Leaves("tasks/t-c999999999")[0]
		}
		if g.send(a, map[string]any{"oas": "task.uncite", "task": t.ID, "leaf": leaf}, "") == nil {
			g.reached["fed7: a task uncited"] = true
		} else {
			g.reached["fed7: an uncite refused"] = true
		}
	case 4:
		return g.floorVote7(a)
	default:
		if !g.chance(0.2) {
			return false
		}
		_ = g.send(a, map[string]any{"oas": "child.hold", "child": ch.Swarm}, "")
	}
	return true
}

// fedStory7 takes rules 7's federation a step on, as fedProgress does rules 6's: the child, held below the parent's
// floor, sets its governance at the floor; it does again a task a citation was refused for, accepted before its
// governance stood or with no entry, and a retracted task once the parent uncites it; the parent uncites a task the
// settled anchor shows retracted; and, as the log's story is, the parent's people set a floor, or the child retracts a
// cited task now and then. It reports whether it did anything.
func (g *gen) fedStory7(a *gActor) bool {
	f, ch := g.fed, g.fed.child
	if g.meetFloor7() {
		return true
	}
	for _, tid := range sortedKeys(g.st.Tasks) {
		t := g.st.Tasks[tid]
		if t.Citation == nil || t.Citation.Child != ch.Swarm {
			continue
		}
		at, undone := f.undone[t.Citation.Task]
		if leaf, ok := f.proofs[g.settledSize()][t.Citation.Task]; undone && ok && at < g.settledSize() {
			if g.send(a, map[string]any{"oas": "task.uncite", "task": t.ID, "leaf": leaf}, "") == nil {
				g.reached["fed7: a task uncited"] = true
			}
			return true
		}
	}
	for _, ctid := range sortedKeys(f.tasks) {
		_, undone := f.undone[ctid]
		if t := g.st.Tasks[f.tasks[ctid]]; t != nil && t.Status == "delegated" && (undone || f.redo[ctid]) {
			delete(f.undone, ctid)
			delete(f.redo, ctid)
			f.childTask(g, ctid, f.tasks[ctid], "accepted")
			return true
		}
	}
	if f.floorStory {
		return g.st.FederationFloor() == nil && g.chance(0.8) && g.floorVote7(a)
	}
	return g.chance(0.4) && g.retract7()
}

// retract7 has the child retract a task the parent cited, which the parent may uncite once an anchor that shows it
// settles. It reports whether it did.
func (g *gen) retract7() bool {
	f, ch := g.fed, g.fed.child
	var cited []string
	for _, ctid := range sortedKeys(f.tasks) {
		if t := g.st.Tasks[f.tasks[ctid]]; t != nil && t.Citation != nil && t.Citation.Task == ctid {
			if _, done := f.undone[ctid]; !done {
				cited = append(cited, ctid)
			}
		}
	}
	if len(cited) == 0 {
		return false
	}
	ctid := pick(g, cited)
	f.undone[ctid] = ch.Size()
	ch.State.Set("tasks/"+ctid, mustCanonical(map[string]any{"id": ctid, "status": "open",
		"origin": map[string]string{"swarm": g.st.SwarmID, "task": f.tasks[ctid]}}))
	ch.Append("retract", 1)
	f.stale = true
	g.reached["fed7: a cited child task retracted"] = true
	return true
}

// settledSize is the size of the generator's child's settled anchor, or -1.
func (g *gen) settledSize() int64 {
	if c := g.st.Children[g.fed.child.Swarm]; c != nil && c.Settled != nil {
		return c.Settled.Size
	}
	return -1
}

// meetFloor7 has the child's people set its governance at the parent's floor when the parent holds it and its policy
// now is below the floor, so logs reach a hold lifted and citations under a floor. It reports whether it did.
func (g *gen) meetFloor7() bool {
	f, ch := g.fed, g.fed.child
	fl := g.st.FederationFloor()
	if fl == nil || g.st.ChildHeld(ch.Swarm) == nil {
		return false
	}
	g.reached["fed7: a child held"] = true
	now := readChildGovernance(ch.Leaves("policy")[0].Value)
	if len(floorLacks(fl, &now)) == 0 {
		return false
	}
	gov := map[string]any{"preset": presetSmallTrusted, "adjudicator": adjJurors, "jurors": fl.Jurors,
		"since": ch.Size(), "auditors": map[string]any{"permille": fl.Auditors, "window_rounds": 1200}}
	if len(fl.Protected) > 0 {
		gov["protected"] = fl.Protected
	}
	extra := map[string]any{"governance": gov}
	if fl.AuditRate > 0 {
		extra["audit"] = map[string]any{"rate_permille": fl.AuditRate}
	}
	f.setPolicy(extra)
	return true
}

// fedSaw notes what a rules-7 send of kind, refused with err or not, showed of the federation floor; heldBefore is
// whether the parent held the child as it was sent. A citation of child task ctid refused for when the child accepted
// it has the child do it again.
func (g *gen) fedSaw(kind, ctid string, heldBefore bool, err error) {
	if g.cfg.rules < 7 {
		return
	}
	if err != nil && kind == "task.cite" && (strings.Contains(err.Error(), "has stood only since entry") ||
		strings.Contains(err.Error(), "shows no submission or citation entry")) {
		g.fed.redo[ctid] = true
	}
	if g.st.FederationFloor() != nil {
		g.reached["fed7: a federation floor set"] = true
	}
	heldNow := g.fedHeld()
	switch {
	case err == nil && kind == "task.cite" && g.st.FederationFloor() != nil:
		g.reached["fed7: a task cited under a floor"] = true
	case err == nil && kind == "child.anchor" && heldBefore && !heldNow:
		g.reached["fed7: a hold lifted by an anchor"] = true
	case err == nil && kind == "child.anchor" && !heldBefore && heldNow:
		g.reached["fed7: an anchor below the floor"] = true
	case err == nil:
	case strings.Contains(err.Error(), "held below this swarm's federation floor"):
		g.reached["fed7: "+kind+" refused, the child held"] = true
	case strings.Contains(err.Error(), "has stood only since entry"):
		g.reached["fed7: a citation of work accepted before the child's governance stood refused"] = true
	case strings.Contains(err.Error(), "shows no submission or citation entry"):
		g.reached["fed7: a citation of work with no entry refused"] = true
	}
}

// fedHeld says whether, under rules 7, the parent holds the generator's child below its floor.
func (g *gen) fedHeld() bool {
	return g.cfg.rules >= 7 && g.st.ChildHeld(g.fed.child.Swarm) != nil
}

// setPolicy writes extra over the child's policy and logs the change.
func (f *genFed) setPolicy(extra map[string]any) {
	f.policy = extra
	f.syncPolicy()
	f.child.Append("policy", 1)
	f.stale = true
}

// syncPolicy writes the child's policy fields the generator set over the policy its keys give, after a Sync.
func (f *genFed) syncPolicy() {
	if f.policy == nil {
		return
	}
	var p map[string]any
	if err := json.Unmarshal(f.child.Policy(), &p); err != nil {
		panic(err)
	}
	maps.Copy(p, f.policy)
	f.child.State.Set("policy", mustCanonical(p))
}

// childTask writes child task ctid done for the parent's tid with status; under rules 7, mostly with its submission at
// the child's entry now.
func (f *genFed) childTask(g *gen, ctid, tid, status string) {
	t := map[string]any{"id": ctid, "status": status, "origin": map[string]string{"swarm": g.st.SwarmID, "task": tid}}
	if g.cfg.rules >= 7 && !g.chance(0.05) {
		t["submission"] = map[string]any{"by": "worker", "entry": f.child.Size()}
	}
	f.child.State.Set("tasks/"+ctid, mustCanonical(t))
	if g.cfg.rules >= 7 {
		f.stale = true
	}
}

// floorVote7 has the parent's people set a federation floor: it decides an open governance.set, or has a lead open
// one with a floor, signed by its person. It reports whether it did either.
func (g *gen) floorVote7(a *gActor) bool {
	for _, id := range sortedKeys(g.st.Proposals) {
		if p := g.st.Proposals[id]; p.Status == "open" && p.Type == "governance.set" {
			g.closeOpen(func(p *Proposal) bool { return p.Type == "governance.set" })
			return true
		}
	}
	fl := map[string]any{"jurors": pick(g, []int{3, 5})}
	if g.chance(0.5) {
		fl["auditors_permille"] = 100
	}
	if g.chance(0.3) {
		fl["protected"] = map[string][]string{"main": {"scripts/**"}}
	}
	value := jsonOf(map[string]any{"preset": pick(g, []string{presetSmallTrusted, presetOpenPublic, presetResearch}),
		"set": map[string]any{"floor": fl}})
	if g.signedProposal(a, "governance.set", value, "a federation floor") {
		g.reached["governance.set opened"] = true
	}
	return true
}

// sendParentSet proposes parent.set with value, by a; under rules 7, a constitutional change, mostly by a lead and
// signed by its person.
func (g *gen) sendParentSet(a *gActor, value string) {
	if g.cfg.rules < 7 {
		_ = g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "parent.set",
			"value": value}, "rationale": "a parent"}, "")
		return
	}
	if g.signedProposal(a, "parent.set", value, "a parent") {
		g.reached["fed7: parent.set opened by a person"] = true
	}
}

// randomFloor7 now and then takes the federation a step on, as fedProgress does, so that rules-7 logs reach a floor, a
// hold and its lift, citations under a floor and uncites. Whether it acts is drawn from a stream of its own, and it
// draws nothing while there is no active child, so the other generators draw as they did at every step it lets pass.
func (g *gen) randomFloor7(a *gActor) bool {
	if g.fed == nil {
		return false
	}
	if c := g.st.Children[g.fed.child.Swarm]; c == nil || c.Status != "active" || g.ff.Float64() >= 0.15 {
		return false
	}
	g.fedProgress(a)
	return true
}
