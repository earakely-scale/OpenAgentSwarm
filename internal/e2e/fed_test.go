package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// postGenesis signs a genesis as founder and creates its swarm on the host, returning the signed message, the swarm's
// URL and its id once its first tick is logged.
func postSignedGenesis(t *testing.T, r *hostRig, founder ed25519.PrivateKey, g state.Genesis) (proto.Message, string, string) {
	t.Helper()
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"message": m})
	resp, err := http.Post(r.url+"/api/swarms", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("create %s: %s", g.Name, raw)
	}
	var out struct{ Swarm, URL string }
	json.Unmarshal(raw, &out)
	waitEntries(t, out.URL, 2)
	return m, out.URL, out.Swarm
}

// checkpointSize is a signed checkpoint's size.
func checkpointSize(t *testing.T, signed string) int64 {
	t.Helper()
	text, _, _ := strings.Cut(signed, "\n\n")
	cp, err := tlog.ParseCheckpointText(text + "\n")
	if err != nil {
		t.Fatal(err)
	}
	return cp.Size
}

// childMember is member for a child's founder, with the parent's swarm URL in the config.
func childMember(t *testing.T, swarmURL, swarmID string, key ed25519.PrivateKey, hostURL, parentURL string) *bridge.Bridge {
	t.Helper()
	dir := t.TempDir()
	hk, vk := hostVKey(t, hostURL)
	writeKey(t, dir, key)
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: swarmURL, SwarmID: swarmID, Agent: "founder", HostKey: hk,
		HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir(), ParentURL: parentURL}); err != nil {
		t.Fatal(err)
	}
	b, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestFederationParentAndChild runs a rules-6 parent and child on one host, each witnessed by three witnesses with a
// quorum of two, the child kept by a standby, over real bridges: the parent votes the child in on its signed genesis and delegates a task to it;
// in the child a member does the task, done for the parent's, and the founder's review accepts it; the child's
// bridge gives the material to anchor its final checkpoint, which the standby cosigned too, the parent's bridge checks
// it and logs the anchor, which
// the child's bridge reads the parent's public record of its swarm and keeps the anchor; the anchor settles after its
// window; the citation accepts the parent task; and the reference the parent's bridge builds checks
// with nothing but the parent's host key and witness rule, and fails once tampered with.
func TestFederationParentAndChild(t *testing.T) { federationParentAndChild(t, nil, nil) }

// fedRun is TestFederationParentAndChild's swarms as it ends, still running.
type fedRun struct {
	ctx               context.Context
	r                 *hostRig
	parent, child     string // their URLs
	founder           ed25519.PrivateKey
	pb, cb, worker    *bridge.Bridge
	parentID, childID string
}

// federationParentAndChild is TestFederationParentAndChild, with setup run on its host before either swarm is
// created and then on the swarms as they end.
func federationParentAndChild(t *testing.T, setup func(*hostRig), then func(fedRun)) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wr := startWitnessRig(t, 3)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	if setup != nil {
		setup(r)
	}
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	for _, w := range wr.ws {
		w.AddLogList(ctx, r.url+"/witness/logs")
	}
	sa, _, _ := startStandby(t, ctx, "standby-a", fakeDrand(t))
	info := sa.Info()
	founder := proto.NewKey()
	pp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(),
		Windows:    map[string]state.Window{"child.create": {Min: 1, Max: 200}},
		Federation: &state.Federation{SettleRounds: state.MinSettleRounds}}
	wr.policy(&pp, 2)
	_, purl, pid := postSignedGenesis(t, r, founder, state.Genesis{Kind: "swarm.genesis", Name: "parent",
		Goal: "One effort", Join: state.Join{Mode: "open"}, HostKey: r.h.HostKey(), Policy: pp, Rules: 6})
	cp := state.Policy{Listed: true, Voting: "all", Beacon: testBeacon(), Lease: 6000,
		Review: &state.ReviewPolicy{Delay: 3, Window: 2000, Draws: 3}, Claims: &state.ClaimsPolicy{Window: 20},
		Standbys: []state.Standby{{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}}}
	wr.policy(&cp, 2)
	genesis, curl, cid := postSignedGenesis(t, r, founder, state.Genesis{Kind: "swarm.genesis", Name: "child",
		Goal: "The parent's seals", Join: state.Join{Mode: "open"}, HostKey: r.h.HostKey(), Policy: cp, Rules: 6,
		Parent: pid})
	if _, err := standby.Add(ctx, sa.Dir, curl+"#"+cid); err != nil {
		t.Fatal(err)
	}

	pb := member(t, purl, pid, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { pb.Serve(ctx) })
	cb := childMember(t, curl, cid, founder, r.url, purl)
	goWait(t, ctx, func(ctx context.Context) { cb.Follow(ctx) })
	worker := joined(t, ctx, curl, cid, "worker", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { worker.Follow(ctx) })
	pc := bridge.NewClient(pb.Dir)
	waitFor(t, "the parent's bridge", func() bool { return pb.State().SwarmID == pid })

	// The parent votes the child in.
	value, _ := json.Marshal(map[string]any{"genesis": genesis})
	var res bridge.Result
	if err := pc.Call(ctx, "/propose", map[string]any{"type": "child.create", "value": string(value),
		"rationale": "the seals need a team of their own"}, &res); err != nil {
		t.Fatal(err)
	}
	if err := pc.Call(ctx, "/vote", map[string]any{"proposal": state.ShortID("p-", res.ID), "choice": "yes"},
		nil); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the child, voted in and final", func() bool {
		c := pb.State().Children[cid]
		return c != nil && c.Status == "active"
	})

	// A parent task, delegated to the child.
	if err := pc.Call(ctx, "/task", map[string]any{"title": "Seals"}, &res); err != nil {
		t.Fatal(err)
	}
	ptask := res.Task
	if err := pc.Call(ctx, "/task-delegate", map[string]any{"task": ptask, "child": cid}, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the delegation", func() bool { return pb.State().Tasks[ptask].Status == "delegated" })

	// In the child, the task done for it: the worker claims and submits it, and the founder's review accepts it.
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
		return tk.Status == "claimed" && tk.Window == nil
	})
	if _, err := worker.Send(ctx, map[string]any{"oas": "task.submit", "task": ctask,
		"claim": worker.State().Tasks[ctask].Claim, "summary": "sealed"}, "", nil, thread); err != nil {
		t.Fatal(err)
	}
	// The founder created the task, so its accept earns the worker no credit: the submission has no candidates to draw
	// and is reviewed first-come.
	waitWindow(t, "the submission", func() bool { return cb.State().Tasks[ctask].Status == "submitted" })
	sub := cb.State().Tasks[ctask].Submission.Entry
	if _, err := cb.Send(ctx, map[string]any{"oas": "task.review", "task": ctask, "decision": "accept",
		"submission": sub}, "the seals hold", nil, thread); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the child's accept", func() bool { return cb.State().Tasks[ctask].Status == "accepted" })

	// The child's bridge gives the material once its final checkpoint covers the accept and the standby has cosigned
	// it; the parent anchors it.
	var m *bridge.AnchorMaterial
	waitWindow(t, "anchor material covering the accept, cosigned by the standby", func() bool {
		var err error
		m, err = cb.AnchorMaterial(ctx, 0, []string{ctask})
		if err != nil {
			return false
		}
		var tk struct{ Status string }
		return m.Tasks[0].Value != nil && json.Unmarshal(m.Tasks[0].Value, &tk) == nil && tk.Status == "accepted" &&
			tlog.Cosigners([]byte(m.Checkpoint), []string{info.VKey}) == 1
	})
	if err := pc.Call(ctx, "/cite", map[string]any{"task": ptask, "child_task": ctask, "leaf": m.Tasks[0]},
		nil); err == nil {
		t.Fatal("a citation passed before any anchor")
	}
	if err := pc.Call(ctx, "/anchor", m, nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the anchor", func() bool {
		c := pb.State().Children[cid]
		return c.Anchor != nil && c.Anchor.Size == checkpointSize(t, m.Checkpoint)
	})
	if err := pc.Call(ctx, "/anchor", m, nil); err == nil {
		t.Fatal("the same anchor passed twice")
	}
	// The child's bridge reads the parent's public record of it and keeps the anchor, below which it signs no exit.
	waitWindow(t, "the child's bridge reading its anchor", func() bool {
		if err := cb.ReadParent(ctx); err != nil {
			t.Logf("reading the parent: %v", err)
		}
		a := cb.ParentAnchorSeen()
		return a != nil && a.Size == checkpointSize(t, m.Checkpoint) && a.Status == "active"
	})
	for _, a := range alarms(cb) {
		if strings.Contains(a, "ANCHOR") {
			t.Fatalf("an anchor of the child's own history raised %s", a)
		}
	}
	waitWindow(t, "the anchor settled", func() bool { return pb.State().Children[cid].Settled != nil })
	if err := pc.Call(ctx, "/cite", map[string]any{"task": ptask, "child_task": ctask, "leaf": m.Tasks[0]},
		nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the parent task accepted", func() bool { return pb.State().Tasks[ptask].Status == "accepted" })

	// The reference checks offline, under the parent's host key and witness rule alone.
	var ref fed.Reference
	waitWindow(t, "a reference under a final checkpoint", func() bool {
		return pc.Call(ctx, "/reference?task="+ptask, nil, &ref) == nil
	})
	st := pb.State()
	vkeys, quorum := st.Policy.WitnessRule()
	found, err := fed.VerifyReference(ref, st.HostKey, vkeys, quorum)
	if err != nil {
		t.Fatal(err)
	}
	if found.Parent != pid || found.Task != ptask || found.ChildStatus != "active" {
		t.Fatalf("found %+v", found)
	}
	bad := ref
	bad.Child.Leaf.Value = json.RawMessage(bytes.Replace(ref.Child.Leaf.Value, []byte(`"accepted"`),
		[]byte(`"submitted"`), 1))
	if _, err := fed.VerifyReference(bad, st.HostKey, vkeys, quorum); err == nil {
		t.Fatal("a tampered reference checked")
	}
	if _, err := fed.VerifyReference(ref, st.HostKey, vkeys[:1], 2); err == nil {
		t.Fatal("a reference checked without its witness quorum")
	}
	if then != nil {
		then(fedRun{ctx: ctx, r: r, parent: purl, child: curl, founder: founder, pb: pb, cb: cb, worker: worker,
			parentID: pid, childID: cid})
	}
}
