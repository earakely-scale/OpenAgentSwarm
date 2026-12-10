package fed

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Reference is what anyone needs to check that a parent swarm accepted a task on a child's result: a checkpoint of the
// parent, the leaves of the child and of the parent task under its state root, and the child task's leaf under the
// state root the parent's citation names, which the parent's rules took from an anchor they checked.
type Reference struct {
	Parent ParentSide `json:"parent"`
	Child  ChildSide  `json:"child"`
}

// ParentSide is a reference's parent checkpoint and its leaves: children/<child>, then tasks/<task>.
type ParentSide struct {
	Checkpoint string `json:"checkpoint"`
	Leaves     []Leaf `json:"leaves"`
}

// ChildSide is a reference's child task: its swarm, its id, and its leaf with the proof the citation carried.
type ChildSide struct {
	Swarm string `json:"swarm"`
	Task  string `json:"task"`
	Leaf  Leaf   `json:"leaf"`
}

// Found is what VerifyReference found: the parent, its checkpoint's size, the cited task, and the child's status there
// and state root the citation names.
type Found struct {
	Parent      string // the parent's swarm id
	Size        int64  // the parent checkpoint's size
	Task        string // the parent task
	ChildStatus string // the child's status in the parent at that size
	ChildState  string // the child state root the citation names
	ChildSize   int64  // the child checkpoint size that root is of
}

type citedTask struct {
	ID       string `json:"id"`
	Status   string `json:"status"`
	Citation *struct {
		Child string `json:"child"`
		Task  string `json:"task"`
		Size  int64  `json:"size"`
		State string `json:"state"`
	} `json:"citation"`
	Origin *struct {
		Swarm string `json:"swarm"`
		Task  string `json:"task"`
	} `json:"origin"`
}

// VerifyReference checks a reference against the parent's host key and witness rule, which the checker trusts (a
// membership's config holds them): the parent checkpoint's signatures, both parent leaves against its state root, the
// parent task accepted on a citation of the child task, and the child task, accepted and done for the parent task,
// against the state root the citation names.
func VerifyReference(r Reference, hostKey string, witnesses []string, quorum int) (*Found, error) {
	text, err := noteText([]byte(r.Parent.Checkpoint))
	if err != nil {
		return nil, err
	}
	cp, err := tlog.ParseCheckpointText(text)
	if err != nil {
		return nil, err
	}
	name, parent, _, err := Origin(cp.Origin)
	if err != nil {
		return nil, err
	}
	vkey, err := HostVKey(name, hostKey)
	if err != nil {
		return nil, err
	}
	if cp, err = tlog.ParseCheckpoint([]byte(r.Parent.Checkpoint), vkey); err != nil {
		return nil, fmt.Errorf("parent checkpoint: %w", err)
	}
	if n := tlog.Cosigners([]byte(r.Parent.Checkpoint), witnesses); n < quorum {
		return nil, fmt.Errorf("the parent checkpoint carries %d of the %d witness cosignatures it needs", n, quorum)
	}
	state, err := cp.StateRoot()
	if err != nil || state == "" {
		return nil, errors.New("the parent checkpoint names no state root")
	}
	if len(r.Parent.Leaves) != 2 || r.Parent.Leaves[0].Key != "children/"+r.Child.Swarm ||
		r.Parent.Leaves[1].Value == nil {
		return nil, errors.New("a reference proves the parent's children/<child> and tasks/<task> leaves")
	}
	for _, l := range r.Parent.Leaves {
		if err := l.Verify(state); err != nil {
			return nil, fmt.Errorf("parent %w", err)
		}
	}
	var child struct {
		Status string `json:"status"`
	}
	if r.Parent.Leaves[0].Value == nil || json.Unmarshal(r.Parent.Leaves[0].Value, &child) != nil {
		return nil, errors.New("the parent holds no such child")
	}
	var pt citedTask
	if err := json.Unmarshal(r.Parent.Leaves[1].Value, &pt); err != nil {
		return nil, fmt.Errorf("parent task: %w", err)
	}
	if r.Parent.Leaves[1].Key != "tasks/"+pt.ID || pt.Status != "accepted" || pt.Citation == nil ||
		pt.Citation.Child != r.Child.Swarm || pt.Citation.Task != r.Child.Task {
		return nil, errors.New("the parent task wasn't accepted on a citation of this child task")
	}
	if r.Child.Leaf.Key != "tasks/"+r.Child.Task || r.Child.Leaf.Value == nil {
		return nil, errors.New("the reference doesn't prove the child task's leaf")
	}
	if err := r.Child.Leaf.Verify(pt.Citation.State); err != nil {
		return nil, fmt.Errorf("child %w", err)
	}
	var ct citedTask
	if err := json.Unmarshal(r.Child.Leaf.Value, &ct); err != nil {
		return nil, fmt.Errorf("child task: %w", err)
	}
	if ct.Status != "accepted" || ct.Origin == nil || ct.Origin.Swarm != parent || ct.Origin.Task != pt.ID {
		return nil, errors.New("the child task isn't an accepted task done for the parent task")
	}
	return &Found{Parent: parent, Size: cp.Size, Task: pt.ID, ChildStatus: child.Status,
		ChildState: pt.Citation.State, ChildSize: pt.Citation.Size}, nil
}
