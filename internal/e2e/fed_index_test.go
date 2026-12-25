package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestFederationThroughTheIndex runs TestFederationParentAndChild's parent and child through to the citation, then has
// an index follow both: the parent's federation view holds the child as the parent's state does, with its keys, its
// settled anchor and the task accepted on its work, linked to the child the index follows and mutual, the child naming
// the parent; the child's names the parent, linked and mutual, and lists nothing of its own; the directory gives the
// parent its child and the child its parent; and the parent's task says the child task it was accepted on, the child's
// the parent task it was done for.
func TestFederationThroughTheIndex(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	federationParentAndChild(t, nil, func(f fedRun) {
		x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{f.r.url}, nil })
		x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, f.ctx, func(ctx context.Context) { x.Run(ctx) })
		api := httptest.NewServer(x.Handler())
		t.Cleanup(api.Close)
		get := func(path string, v any) bool {
			resp, err := http.Get(api.URL + path)
			if err != nil {
				return false
			}
			defer resp.Body.Close()
			return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(v) == nil
		}

		pst := f.pb.State()
		var ptask, ctask string
		for _, tk := range pst.Tasks {
			if tk.Citation != nil {
				ptask, ctask = tk.ID, tk.Citation.Task
			}
		}
		if ptask == "" {
			t.Fatal("the parent has no task accepted on a citation")
		}
		// checked says the index has read enough of the child's log to check each of the parent's anchors of it.
		checked := func(c index.FedChild) bool {
			for _, a := range append([]*index.FedAnchor{c.Anchor, c.Settled}, ptrs(c.Pending)...) {
				if a != nil && a.Log == "unchecked" {
					return false
				}
			}
			return true
		}
		var pv, cv index.FederationView
		waitFor(t, "the index to read the citation in the parent, to follow the child and to check its anchors", func() bool {
			pv, cv = index.FederationView{}, index.FederationView{}
			return get("/v1/swarms/"+f.parentID+"/federation", &pv) && len(pv.Cited) == 1 && len(pv.Children) == 1 &&
				pv.Children[0].Swarm.Followed && pv.Children[0].Swarm.Mutual && checked(pv.Children[0]) &&
				get("/v1/swarms/"+f.childID+"/federation", &cv) && cv.Parent != nil && cv.Parent.Mutual
		})

		c, want := pv.Children[0], pst.Children[f.childID]
		if c.Swarm.ID != f.childID || c.Name != want.Name || c.Status != "active" || c.Held != "" ||
			c.Proposal != want.Proposal || c.CreatedRound != want.CreatedRound || c.Tenure != want.Tenure ||
			c.Quorum != want.WitnessQuorum || len(c.Witnesses) != len(want.Witnesses) || len(c.Standbys) != len(want.Standbys) {
			t.Fatalf("the parent's view of its child is %+v; its state holds %+v", c, want)
		}
		for i, w := range want.Witnesses {
			if c.Witnesses[i] != w.Name {
				t.Fatalf("the child's witnesses are %v; the parent's state names %v", c.Witnesses, want.Witnesses)
			}
		}
		for i, s := range want.Standbys {
			if c.Standbys[i] != s.Name {
				t.Fatalf("the child's standbys are %v; the parent's state names %v", c.Standbys, want.Standbys)
			}
		}
		same := func(what string, got *index.FedAnchor, want *state.ChildAnchor) {
			if got == nil || want == nil || got.Size != want.Size || got.Root != want.Root || got.State != want.State ||
				got.Entry != want.Entry || got.Round != want.Round || got.Settles != want.Settles || got.At == "" ||
				got.SettlesAt == "" || got.Dropped || got.Log != "matches" {
				t.Fatalf("the child's %s anchor is %+v; the parent's state holds %+v", what, got, want)
			}
		}
		same("settled", c.Settled, want.Settled)
		same("newest", c.Anchor, want.Anchor)
		for i, p := range c.Pending {
			if p.Log != "matches" {
				t.Fatalf("the child's pending anchor %d is %+v, which the child's log as the index reads it doesn't match", i, p)
			}
		}
		if len(c.Pending) != len(want.Pending) || c.Fork != nil || c.Cited != 1 || c.Delegated != 0 {
			t.Fatalf("the child's pending anchors, fork and counts are %v, %v, %d cited, %d delegated", c.Pending, c.Fork,
				c.Cited, c.Delegated)
		}
		if c.Swarm.Entries < want.Settled.Size || c.Swarm.Name != "child" {
			t.Fatalf("the index has read %d of the child's entries, below the settled anchor's %d, or names it %q",
				c.Swarm.Entries, want.Settled.Size, c.Swarm.Name)
		}
		cit := pst.Tasks[ptask].Citation
		if got := pv.Cited[0]; got.Task != ptask || got.Child != f.childID || got.ChildTask != ctask || got.Size != cit.Size ||
			got.Entry != cit.Entry || got.Title == "" {
			t.Fatalf("the parent's citation is %+v; its state holds %+v", got, cit)
		}
		if len(pv.Delegated) != 0 || len(pv.Uncited) != 0 || pv.Parent != nil || pv.Rules != 6 {
			t.Fatalf("the parent's view lists %v delegated, %v uncited, parent %v, on rules %d", pv.Delegated, pv.Uncited,
				pv.Parent, pv.Rules)
		}
		if p := pv.Policy; p == nil || p.SettleRounds != state.MinSettleRounds || p.AnchorStandbys != 1 ||
			p.PendingAnchors != state.DefaultPendingAnchors || p.MaxChildren != state.DefaultMaxChildren || p.Floor != nil {
			t.Fatalf("the parent's federation policy is %+v", pv.Policy)
		}

		if p := cv.Parent; p.ID != f.parentID || !p.Followed || p.Name != "parent" || p.Status != "active" || p.Entries == 0 {
			t.Fatalf("the child's view names its parent as %+v", p)
		}
		if len(cv.Children) != 0 || len(cv.Cited) != 0 || len(cv.Delegated) != 0 || cv.Policy == nil {
			t.Fatalf("the child's own federation is %+v", cv)
		}

		var ps, cs index.Summary
		waitFor(t, "the directory to give the parent its child and the child its parent", func() bool {
			return get("/v1/swarms/"+f.parentID, &ps) && get("/v1/swarms/"+f.childID, &cs) && ps.Children == 1 &&
				cs.Parent == f.parentID
		})
		if ps.Parent != "" || cs.Children != 0 || ps.Tasks.Delegated != 0 {
			t.Fatalf("the parent's summary names parent %q with %d delegated; the child's, %d children", ps.Parent,
				ps.Tasks.Delegated, cs.Children)
		}

		var pt, ct index.TaskDetail
		if !get("/v1/swarms/"+f.parentID+"/tasks/"+ptask, &pt) || pt.Status != "accepted" || pt.CitedFrom == nil ||
			pt.CitedFrom.Task != ctask || pt.CitedFrom.Child != f.childID || pt.DelegatedTo != "" || pt.Reviewer != "" {
			t.Fatalf("the parent's task reads %+v", pt.Task)
		}
		if !get("/v1/swarms/"+f.childID+"/tasks/"+ctask, &ct) || ct.DoneFor == nil || ct.DoneFor.Swarm != f.parentID ||
			ct.DoneFor.Task != ptask || ct.CitedFrom != nil {
			t.Fatalf("the child's task reads %+v", ct.Task)
		}
	})
}

// ptrs points at each of xs.
func ptrs[T any](xs []T) []*T {
	out := make([]*T, len(xs))
	for i := range xs {
		out[i] = &xs[i]
	}
	return out
}
