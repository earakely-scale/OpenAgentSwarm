package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed/fedtest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// oas verify --reference checks a reference under the host key and witness rule of the state the membership's log
// replays to, and names what it found; a reference of another swarm, or one that doesn't check, is a problem.
func TestVerifyReference(t *testing.T) {
	const parentID = "oas1parentaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const childID = "oas1childaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	p := fedtest.New(parentID, "", "parent", 3, 2, 0)
	c := fedtest.New(childID, parentID, "child", 3, 2, 1)
	c.State.Set("tasks/t-c000000001", []byte(`{"id":"t-c000000001","origin":{"swarm":"`+parentID+
		`","task":"t-p000000001"},"status":"accepted"}`))
	p.State.Set("children/"+childID, []byte(`{"id":"`+childID+`","status":"active"}`))
	p.State.Set("tasks/t-p000000001", []byte(`{"citation":{"child":"`+childID+`","size":3,"state":"`+c.StateRoot()+
		`","task":"t-c000000001"},"id":"t-p000000001","status":"accepted"}`))
	p.Append("e", 4)
	ref := fed.Reference{
		Parent: fed.ParentSide{Checkpoint: string(p.Checkpoint(2, 0)), Leaves: p.Leaves("children/"+childID,
			"tasks/t-p000000001")},
		Child: fed.ChildSide{Swarm: childID, Task: "t-c000000001", Leaf: c.Leaves("tasks/t-c000000001")[0]},
	}
	st := state.New()
	k := p.Keys()
	st.HostKey, st.Policy.WitnessQuorum = k.HostKey, k.WitnessQuorum
	for _, w := range k.Witnesses {
		st.Policy.Witnesses = append(st.Policy.Witnesses, state.Witness{Name: w.Name, URL: "https://" + w.Name,
			VKey: w.VKey})
	}
	path := filepath.Join(t.TempDir(), "reference.json")
	write := func(r fed.Reference) {
		raw, _ := json.Marshal(r)
		if err := os.WriteFile(path, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(ref)
	rep := &verifyReport{}
	verifyReference(path, parentID, st, nil, rep)
	if rep.Reference == nil || rep.Reference.Task != "t-p000000001" || len(rep.Problems) > 0 {
		t.Fatalf("report %+v", rep)
	}
	rep = &verifyReport{}
	verifyReference(path, "oas1another", st, nil, rep)
	if rep.Reference != nil || len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "not this one") {
		t.Fatalf("a reference of another swarm: %+v", rep)
	}
	// After an exit the state's host key is the standby's: a reference made under the host before checks under the
	// key the replay saw for its tenure.
	moved := *st
	moved.HostKey, moved.Tenure = fedtest.New(parentID, "", "standby", 3, 2, 0).Keys().HostKey, 1
	write(ref)
	rep = &verifyReport{}
	verifyReference(path, parentID, &moved, nil, rep)
	if rep.Reference != nil {
		t.Fatal("a reference of tenure 0 checked under tenure 1's host key")
	}
	rep = &verifyReport{}
	rep.keys.note(1, st)
	rep.keys.note(5, &moved)
	verifyReference(path, parentID, &moved, nil, rep)
	if rep.Reference == nil || len(rep.Problems) > 0 {
		t.Fatalf("a reference made before the exit, after it: %+v", rep)
	}
	bad := ref
	bad.Child.Leaf.Value = json.RawMessage(strings.Replace(string(ref.Child.Leaf.Value), "accepted", "submitted", 1))
	write(bad)
	rep = &verifyReport{}
	verifyReference(path, parentID, st, nil, rep)
	if rep.Reference != nil || len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "doesn't check") {
		t.Fatalf("a changed reference: %+v", rep)
	}
}
