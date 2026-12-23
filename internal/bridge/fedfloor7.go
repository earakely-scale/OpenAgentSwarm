package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rules 7's federation floor as bridges work it (docs/governance/rules7.md, "The federation floor"). A parent's bridge
// refuses before sending a task.cite or task.delegate the floor's hold refuses and a task.uncite the rules would
// refuse, in the rules' words, and oas governance and swarm_governance show the floor and the children it holds. A
// child's bridge reads its parent's floor, and what the parent's last anchor read of this swarm's policy, off the
// parent's record of it, and raises FLOOR while the parent holds it, saying what the floor asks.

// floorAlarm keys the FLOOR alarm.
const floorAlarm = "parent-floor"

// FederationView is what the governance view shows of rules 7's federation floor: this swarm's floor and the children
// it holds below it, and, in a child, its parent's floor as the parent's record of this swarm last showed it.
type FederationView struct {
	Floor  *state.FedFloor  `json:"floor,omitempty"`
	Held   []HeldChildView  `json:"held,omitempty"`
	Parent *ParentFloorView `json:"parent_floor,omitempty"`
}

// HeldChildView is a child the floor holds: what its newest anchor read of its policy and what the floor asks that it
// lacks. Its governance is the child's own policy, quoted as data.
type HeldChildView struct {
	Child      string                 `json:"child"`
	Name       string                 `json:"name"`
	Status     string                 `json:"status"`
	Anchored   int64                  `json:"anchored_size,omitempty"`
	Governance *state.ChildGovernance `json:"anchored_policy,omitempty"`
	Lacks      string                 `json:"lacks"`
}

// ParentFloorView is the parent's federation floor as its record of this swarm, read at the parent's checkpoint of
// size Size, showed it: what the parent's newest anchor of this swarm read of its policy, and whether the parent holds
// it, saying what the floor asks that it lacks.
type ParentFloorView struct {
	Parent     string                 `json:"parent"`
	Size       int64                  `json:"size"`
	Floor      *state.FedFloor        `json:"floor"`
	Governance *state.ChildGovernance `json:"anchored_policy,omitempty"`
	Held       bool                   `json:"held"`
	Lacks      string                 `json:"lacks,omitempty"`
}

// fedFloorRefusalLocked is what a rules-7 parent's bridge refuses to send of the federation's kinds, in the rules'
// words: a citation or delegation of a child its floor holds, and an uncite the rules would refuse. Call with b.mu
// held.
func (b *Bridge) fedFloorRefusalLocked(kind string, action map[string]any) error {
	task, _ := action["task"].(string)
	switch kind {
	case "task.cite":
		return b.st.CanCite(task)
	case "task.delegate":
		child, _ := action["child"].(string)
		return b.st.ChildHeld(child)
	case "task.uncite":
		if leaf, ok := action["leaf"].(fed.Leaf); ok {
			return b.st.CheckUncite(task, leaf)
		}
		return b.st.CanUncite(task)
	}
	return nil
}

// maxMaterial is the most anchor material a bridge reads from a file.
const maxMaterial = 1 << 20

// UnciteAction is the task.uncite of task from anchor material, given as m or read from the workspace file named
// file: the leaf of the cited child task it proves, which must check against the child's settled anchor and show the
// child task no longer accepted. It refuses first what the rules would refuse, in their words, and returns the task's
// thread.
func (b *Bridge) UnciteAction(task string, m *AnchorMaterial, file string) (map[string]any, string, error) {
	if file != "" {
		f, err := b.openWorkspaceFile(file)
		if err != nil {
			return nil, "", err
		}
		defer f.Close()
		raw, err := io.ReadAll(io.LimitReader(f, maxMaterial+1))
		if err != nil {
			return nil, "", err
		}
		m = &AnchorMaterial{}
		if len(raw) > maxMaterial || json.Unmarshal(raw, m) != nil {
			return nil, "", fmt.Errorf("%s isn't anchor material: oas anchor-material <child task> writes it, in "+
				"the child", file)
		}
	}
	if m == nil {
		return nil, "", errors.New("an uncite needs the anchor material that proves the cited child task")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.st.CanUncite(task); err != nil {
		return nil, "", fmt.Errorf("your bridge won't send that: %w", err)
	}
	t := b.st.Tasks[task]
	if m.Child != t.Citation.Child {
		return nil, "", fmt.Errorf("the material is of %s, and %s was cited from %s", m.Child, task, t.Citation.Child)
	}
	i := slices.IndexFunc(m.Tasks, func(l fed.Leaf) bool { return l.Key == "tasks/"+t.Citation.Task })
	if i < 0 {
		return nil, "", fmt.Errorf("the material holds no leaf of the child task %s, which %s was cited on: make it "+
			"in the child with oas anchor-material %s, anchor it, and uncite with it once it settles",
			t.Citation.Task, task, t.Citation.Task)
	}
	if err := b.st.CheckUncite(task, m.Tasks[i]); err != nil {
		return nil, "", fmt.Errorf("your bridge won't send that: %w", err)
	}
	return map[string]any{"oas": "task.uncite", "task": task, "leaf": m.Tasks[i]}, t.Thread, nil
}

// federationViewLocked is the governance view's federation floor: this swarm's floor with the children it holds, and
// the parent's floor as its record last showed it, or nil when there is neither. Call with b.mu held.
func (b *Bridge) federationViewLocked() *FederationView {
	v := &FederationView{Floor: b.st.FederationFloor(), Parent: b.parentFloor}
	if v.Floor != nil {
		for _, id := range slices.Sorted(maps.Keys(b.st.Children)) {
			c := b.st.Children[id]
			if c.Status == "retired" || b.st.ChildHeld(id) == nil {
				continue
			}
			h := HeldChildView{Child: id, Name: c.Name, Status: c.Status, Governance: c.Governance,
				Lacks: state.HoldWords(v.Floor, c.Governance)}
			if c.Anchor != nil {
				h.Anchored = c.Anchor.Size
			}
			v.Held = append(v.Held, h)
		}
	}
	if v.Floor == nil && v.Parent == nil {
		return nil
	}
	return v
}

// parentFloorLocked reads the parent's federation floor from its policy leaf, and what its newest anchor of this swarm
// read of this swarm's policy from its record c, as the parent's checkpoint of size size proves them, and raises FLOOR
// while the parent holds this swarm below its floor. Call with b.mu held.
func (b *Bridge) parentFloorLocked(parent string, policy json.RawMessage, c *state.Child, size int64) {
	var pol struct {
		Federation *struct {
			Floor *state.FedFloor `json:"floor"`
		} `json:"federation"`
	}
	if json.Unmarshal(policy, &pol) != nil || pol.Federation == nil || pol.Federation.Floor == nil || c.ID == "" {
		b.parentFloor = nil
		b.resolve(floorAlarm)
		return
	}
	v := &ParentFloorView{Parent: parent, Size: size, Floor: pol.Federation.Floor, Governance: c.Governance,
		Lacks: state.HoldWords(pol.Federation.Floor, c.Governance)}
	v.Held = v.Lacks != ""
	b.parentFloor = v
	if !v.Held {
		b.resolve(floorAlarm)
		return
	}
	msg := fmt.Sprintf("FLOOR: the parent %s holds this swarm below its federation floor (policy.federation.floor), "+
		"as its record of this swarm at its checkpoint of size %d shows: %s. Its members cite none of this swarm's "+
		"work and delegate it nothing until an anchor shows this swarm's policy at the floor: this swarm's people meet "+
		"it with a governance.set, and the parent's next anchor after that lifts the hold. Only work submitted after "+
		"that governance.set is cited", parent, size, v.Lacks)
	if !b.alarmOpenLocked(floorAlarm, msg) {
		b.alarmFor(floorAlarm, msg)
	}
}
