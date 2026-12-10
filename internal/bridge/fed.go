package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Rules 6's federation from the bridge's side (docs/rules-6/federation.md): a child's bridge, a full replica of the
// child, gives the material for an anchor; a parent's bridge checks it and sends child.anchor, delegates and cites;
// and either builds a reference anyone can check offline.

// AnchorMaterial is what a child's bridge hands a parent member to anchor the child: the latest final checkpoint it
// verified, with the cosignatures it was served with, a consistency proof to it from the parent's last anchor, the
// leaves an anchor proves at its size, and the leaves of any tasks asked for, which a citation proves later.
type AnchorMaterial struct {
	Child       string     `json:"child"`
	Checkpoint  string     `json:"checkpoint"`
	Consistency []string   `json:"consistency,omitempty"`
	Leaves      []fed.Leaf `json:"leaves"`
	Tasks       []fed.Leaf `json:"tasks,omitempty"`
}

func fedLeaf(lp state.LeafProof) fed.Leaf {
	l := fed.Leaf{Key: lp.Key, Proof: lp.Proof}
	if lp.Found {
		l.Value = json.RawMessage(lp.Value)
	}
	return l
}

// AnchorMaterial builds the material to anchor this bridge's swarm from size from (0 for a first anchor), with the
// leaves of tasks. The checkpoint carries the cosignature of every standby the policy names whose latest cosigned
// checkpoint is the same, so that the parent sees the state checked; a standby still behind adds none, and the parent
// refuses the material until enough have.
func (b *Bridge) AnchorMaterial(ctx context.Context, from int64, tasks []string) (*AnchorMaterial, error) {
	b.mu.Lock()
	list := append([]state.Standby(nil), b.st.Policy.Standbys...)
	b.mu.Unlock()
	var copies [][]byte
	for _, sb := range list {
		if _, raw, err := b.fetchStandbyNote(ctx, sb); err == nil && raw != nil {
			copies = append(copies, raw)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.RulesIn() < 6 || b.st.Parent == "" {
		return nil, errors.New("this swarm names no parent")
	}
	if b.cp == nil {
		return nil, errors.New("this bridge holds no final checkpoint yet")
	}
	m, err := b.mapAtLocked(b.cp.Size)
	if err != nil {
		return nil, err
	}
	out := &AnchorMaterial{Child: b.cfg.SwarmID, Checkpoint: string(fed.MergeLines([]byte(b.cpRaw), copies...))}
	for _, k := range fed.AnchorLeaves {
		out.Leaves = append(out.Leaves, fedLeaf(m.Prove(k)))
	}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, fedLeaf(m.Prove("tasks/"+t)))
	}
	if from > 0 && from < b.cp.Size {
		p, err := b.tree.ConsistencyProof(b.cp.Size, from)
		if err != nil {
			return nil, err
		}
		out.Consistency = fed.EncodeProof(p)
	}
	return out, nil
}

// AnchorAction checks anchor material against what this replica holds of the child, as the rules will, and returns
// the child.anchor to send.
func (b *Bridge) AnchorAction(m AnchorMaterial) (map[string]any, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.st.Children[m.Child]
	if c == nil {
		return nil, fmt.Errorf("%s isn't a child of this swarm", m.Child)
	}
	if c.Status != "active" {
		return nil, fmt.Errorf("%s is %s", c.ID, c.Status)
	}
	got, err := fed.CheckAnchor(c.ID, c.Keys, b.st.AnchorStandbys(), []byte(m.Checkpoint), m.Leaves)
	if err != nil {
		return nil, err
	}
	if c.Anchor != nil {
		root, err := tlog.ParseHash(c.Anchor.Root)
		if err != nil {
			return nil, err
		}
		if err := fed.Extends(c.Anchor.Size, root, got.Checkpoint, m.Consistency); err != nil {
			return nil, err
		}
	}
	return map[string]any{"oas": "child.anchor", "child": c.ID, "checkpoint": m.Checkpoint,
		"consistency": m.Consistency, "leaves": m.Leaves}, nil
}

// Reference builds a reference to a cited task: this replica's latest final checkpoint, the leaves of the task and
// its child at that size, and the child task's leaf the citation proved, read from the citation's entry.
func (b *Bridge) Reference(task string) (*fed.Reference, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t := b.st.Tasks[task]
	if t == nil || t.Citation == nil {
		return nil, fmt.Errorf("task %s wasn't accepted on a citation", task)
	}
	if b.cp == nil || b.cp.Size <= t.Citation.Entry {
		return nil, errors.New("no final checkpoint this bridge holds covers the citation yet")
	}
	m, err := b.mapAtLocked(b.cp.Size)
	if err != nil {
		return nil, err
	}
	r := b.entries.reader(&b.tree)
	defer r.close()
	raw, err := r.message(t.Citation.Entry)
	if err != nil {
		return nil, err
	}
	var msg proto.Message
	if err := json.Unmarshal(raw, &msg); err != nil {
		return nil, err
	}
	act, _ := msg.Action()
	var cite struct {
		Leaf fed.Leaf `json:"leaf"`
	}
	if err := act.Decode(&cite); err != nil {
		return nil, err
	}
	return &fed.Reference{
		Parent: fed.ParentSide{Checkpoint: b.cpRaw, Leaves: []fed.Leaf{fedLeaf(m.Prove("children/" + t.Citation.Child)),
			fedLeaf(m.Prove("tasks/" + task))}},
		Child: fed.ChildSide{Swarm: t.Citation.Child, Task: t.Citation.Task, Leaf: cite.Leaf},
	}, nil
}
