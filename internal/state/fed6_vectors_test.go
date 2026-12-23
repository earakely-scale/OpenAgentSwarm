package state

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed/fedtest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// fedWorld is a rules-6 parent: the founder and n voters, with a settling window of an hour, and a child of it that
// the founder starts, with three witnesses of which two cosign a checkpoint and two standbys. The child isn't created
// in the parent yet; create votes it in.
type fedWorld struct {
	*vw
	child   *fedtest.Child
	genesis json.RawMessage
	anchors int64 // the size of the last anchor the world posted
	witness *tlog.Signer
}

func (c *vctx) fedWorld(n int, mutate ...func(*Genesis)) *fedWorld {
	c.t.Helper()
	wit, err := tlog.NewSigner("parent-witness", newKey())
	if err != nil {
		c.t.Fatal(err)
	}
	v := c.world("all", n, append([]func(*Genesis){func(g *Genesis) {
		g.Rules = 6
		g.Policy.Federation = &Federation{SettleRounds: max(MinSettleRounds, c.r(HourRounds))}
		g.Policy.Witnesses = []Witness{{Name: "parent-witness", URL: "https://parent-witness.example", VKey: wit.VKey}}
	}}, mutate...)...)
	f := &fedWorld{vw: v, witness: wit}
	f.child, f.genesis = f.newChild("child", v.founder, v.st.SwarmID, 2)
	return f
}

// newChild makes a child genesis founded by founder naming parent, with its witnesses' quorum and two standbys; edits
// change the genesis action as JSON, for fields this build's Genesis doesn't have.
func (f *fedWorld) newChild(seed string, founder *actor, parent string, quorum int,
	edits ...func(map[string]any)) (*fedtest.Child, json.RawMessage) {
	f.t.Helper()
	ch := fedtest.New("", parent, seed, 3, quorum, 2)
	k := ch.Keys()
	g := Genesis{Kind: "swarm.genesis", Name: seed, Goal: "Do the parent's work", Join: Join{Mode: "open"}, Rules: 6,
		HostKey: k.HostKey, Parent: parent, Policy: Policy{Listed: true, WitnessQuorum: quorum}}
	for _, w := range k.Witnesses {
		g.Policy.Witnesses = append(g.Policy.Witnesses, Witness{Name: w.Name, URL: "https://" + w.Name, VKey: w.VKey})
	}
	for _, s := range k.Standbys {
		g.Policy.Standbys = append(g.Policy.Standbys, Standby{Name: s.Name, URL: "https://" + s.Name, Key: s.Key,
			VKey: s.VKey})
	}
	var action any = g
	if len(edits) > 0 {
		var a map[string]any
		if err := json.Unmarshal([]byte(jsonOf(g)), &a); err != nil {
			f.t.Fatal(err)
		}
		for _, e := range edits {
			e(a)
		}
		action = a
	}
	fresh := &actor{id: founder.id, key: founder.key}
	id, m := fresh.msg(f.t, "", action, "")
	raw, err := json.Marshal(m)
	if err != nil {
		f.t.Fatal(err)
	}
	ch.Swarm = proto.SwarmIDFromGenesis(id)
	ch.Sync()
	ch.Append("genesis", 1)
	return ch, raw
}

func createValue(genesis json.RawMessage) string { return jsonOf(map[string]any{"genesis": genesis}) }

// passFinal passes a proposal, which a parent with witnesses applies at the next checkpoint.final covering it.
func (f *fedWorld) passFinal(by *actor, typ, value string) string {
	f.t.Helper()
	pid := f.open(by, typ, value)
	f.allVote(pid, "yes")
	f.tickTo(f.p(pid).MinRound)
	f.final()
	f.want(pid, "applied")
	return pid
}

// final logs a checkpoint.final of the parent's log now, cosigned by its witness.
func (f *fedWorld) final() {
	f.t.Helper()
	notes, err := tlog.NewSigner("test-host", f.host.key)
	if err != nil {
		f.t.Fatal(err)
	}
	note, err := notes.Checkpoint("test-host/s/"+f.st.SwarmID+"/"+fmt.Sprint(f.st.Tenure), f.index, [32]byte{1})
	if err != nil {
		f.t.Fatal(err)
	}
	cs, err := f.witness.Cosign(note)
	if err != nil {
		f.t.Fatal(err)
	}
	mustOK(f.t, f.apply(f.host, map[string]any{"oas": "checkpoint.final", "host_vkey": notes.VKey,
		"note": string(tlog.MergeCosignatures(note, cs))}, ""))
}

// create votes the child in.
func (f *fedWorld) create() {
	f.t.Helper()
	f.passFinal(f.founder, "child.create", createValue(f.genesis))
	if c := f.st.Children[f.child.Swarm]; c == nil || c.Status != "active" {
		f.t.Fatalf("no active child after child.create: %+v", c)
	}
}

// anchorAction is a child.anchor of the child's log now, cosigned by w witnesses and s standbys, from size prev.
func (f *fedWorld) anchorAction(ch *fedtest.Child, w, s int, prev int64) map[string]any {
	return map[string]any{"oas": "child.anchor", "child": ch.Swarm, "checkpoint": string(ch.Checkpoint(w, s)),
		"consistency": ch.Consistency(prev), "leaves": ch.AnchorLeaves()}
}

// anchor posts an anchor of the child's log now, by the founder.
func (f *fedWorld) anchor() error {
	err := f.apply(f.founder, f.anchorAction(f.child, 2, 1, f.anchors), "")
	if err == nil {
		f.anchors = f.child.Size()
	}
	return err
}

// childTask writes an accepted child task done for the parent task tid into the child's state.
func (f *fedWorld) childTask(ctid, status, tid string) {
	f.child.State.Set("tasks/"+ctid, mustCanonical(map[string]any{"id": ctid, "status": status,
		"origin": map[string]string{"swarm": f.st.SwarmID, "task": tid}}))
}

func (f *fedWorld) parentTask() string {
	f.t.Helper()
	mustOK(f.t, f.apply(f.founder, map[string]any{"oas": "task.create", "title": "Seals"}, ""))
	return ShortID("t-", f.founder.last)
}

func (f *fedWorld) delegate(tid string) error {
	return f.apply(f.founder, map[string]any{"oas": "task.delegate", "task": tid, "child": f.child.Swarm}, "")
}

func (f *fedWorld) cite(tid, ctid string) error {
	return f.apply(f.founder, map[string]any{"oas": "task.cite", "task": tid, "child_task": ctid,
		"leaf": f.child.Leaves("tasks/" + ctid)[0]}, "")
}

func (f *fedWorld) settle() { f.tickBy(max(MinSettleRounds, f.c.r(HourRounds))) }

func fedVectors() []vector {
	return []vector{
		{"fed/a child is created by the parent's vote on its genesis", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			ch := f.st.Children[f.child.Swarm]
			if ch.HostKey != f.child.Keys().HostKey || len(ch.Witnesses) != 3 || ch.WitnessQuorum != 2 ||
				len(ch.Standbys) != 2 || ch.Name != "child" {
				c.t.Fatalf("child %+v", ch)
			}
		}},
		{"fed/child.create refuses a genesis that doesn't fit", func(c *vctx) {
			f := c.fedWorld(2)
			stranger := &actor{id: "stranger", key: newKey()}
			for _, tc := range []struct {
				seed    string
				founder *actor
				parent  string
				quorum  int
				want    string
			}{
				{"x", f.founder, "oas1" + strings.Repeat("a", 52), 2, "naming this swarm"},
				{"y", f.founder, f.st.SwarmID, 1, "more than half"},
				{"z", stranger, f.st.SwarmID, 2, "founder is a voter"},
			} {
				_, g := f.newChild(tc.seed, tc.founder, tc.parent, tc.quorum)
				_, err := f.propose(f.founder, "child.create", createValue(g))
				mustFailWith(c.t, err, tc.want)
			}
		}},
		{"fed/an anchor settles, and a citation accepts the delegated task", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			if f.st.Tasks[tid].Status != "delegated" {
				c.t.Fatal("not delegated")
			}
			mustFailWith(c.t, f.apply(f.by["m00"], map[string]any{"oas": "task.claim", "task": tid}, ""), "")
			f.childTask("t-c000000001", "accepted", tid)
			f.child.Append("work", 4)
			mustOK(c.t, f.anchor())
			mustFailWith(c.t, f.cite(tid, "t-c000000001"), "no settled anchor")
			if r, ok := f.st.NextDeadline(); !ok || r != f.st.Children[f.child.Swarm].Pending[0].Round+max(MinSettleRounds,
				f.c.r(HourRounds)) {
				c.t.Fatalf("next deadline %d %v", r, ok)
			}
			f.settle()
			ch := f.st.Children[f.child.Swarm]
			if ch.Settled == nil || ch.Settled.Size != 5 || len(ch.Pending) != 0 {
				c.t.Fatalf("child after the window: %+v", ch)
			}
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			if tk := f.st.Tasks[tid]; tk.Status != "accepted" || tk.Citation == nil || tk.Citation.Task != "t-c000000001" ||
				tk.Reviewer != "" {
				c.t.Fatalf("cited task %+v", tk)
			}
		}},
		{"fed/a citation refuses what the child's state doesn't show", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid, other := f.parentTask(), f.parentTask()
			mustOK(c.t, f.delegate(tid))
			f.childTask("t-c000000001", "submitted", tid)
			f.childTask("t-c000000002", "accepted", other)
			f.childTask("t-c000000003", "accepted", tid)
			mustOK(c.t, f.anchor())
			f.settle()
			mustFailWith(c.t, f.cite(tid, "t-c000000001"), "not accepted")
			mustFailWith(c.t, f.cite(tid, "t-c000000002"), "wasn't done for this task")
			mustFailWith(c.t, f.cite(other, "t-c000000002"), "not delegated")
			leaf3 := f.child.Leaves("tasks/t-c000000003")[0]
			f.childTask("t-c000000004", "accepted", tid) // not in the anchored state
			mustFailWith(c.t, f.cite(tid, "t-c000000004"), "leaf")
			mustOK(c.t, f.apply(f.founder, map[string]any{"oas": "task.cite", "task": tid,
				"child_task": "t-c000000003", "leaf": leaf3}, ""))
		}},
		{"fed/a task is delegated only once every task it needs is accepted", func(c *vctx) {
			f := c.fedWorld(3)
			f.create()
			need := f.newTask()
			tid := f.newTask(need)
			mustFailWith(c.t, f.delegate(tid), need+" (open)")
			if f.st.Tasks[tid].Status != "open" {
				c.t.Fatalf("a refused delegation left %s %s", tid, f.st.Tasks[tid].Status)
			}
			mustOK(c.t, f.claimBy(f.by["m00"], need))
			mustFailWith(c.t, f.delegate(tid), need+" (claimed)")
			f.acceptTask(need)
			mustOK(c.t, f.delegate(tid))
		}},
		{"fed/a citation waits while a reset has reopened a task it needs", func(c *vctx) {
			f := c.fedWorld(3)
			f.create()
			mustOK(c.t, f.apply(f.founder, map[string]any{"oas": "repo.create", "name": "core"}, ""))
			need := f.codeTask("core", f.by["m00"], 'a')
			f.acceptNow(need)
			tid := f.newTask(need)
			mustOK(c.t, f.delegate(tid))
			f.childTask("t-c000000001", "accepted", tid)
			mustOK(c.t, f.anchor())
			f.settle()
			f.passFinal(f.founder, "repo.reset", "core@0")
			if f.st.Tasks[need].Status != "open" || f.st.Tasks[tid].Status != "delegated" {
				c.t.Fatalf("after the reset: %s %s, %s %s", need, f.st.Tasks[need].Status, tid, f.st.Tasks[tid].Status)
			}
			mustFailWith(c.t, f.cite(tid, "t-c000000001"), need+" (open)")
			if tk := f.st.Tasks[tid]; tk.Status != "delegated" || tk.Citation != nil {
				c.t.Fatalf("a refused citation left %+v", tk)
			}
			mustOK(c.t, f.claimBy(f.by["m01"], need))
			f.vw.settle(need)
			digest := "sha256:" + strings.Repeat("c", 64)
			mustOK(c.t, f.apply(f.by["m01"], map[string]any{"oas": "task.submit", "task": need,
				"claim": f.st.Tasks[need].Claim, "summary": "s", "artifacts": []Artifact{{Name: "b", Digest: digest}},
				"git": GitChange{Base: f.st.Repos["core"].Head, Head: hexOf('c'), Bundle: digest}}, ""))
			f.acceptNow(need)
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			if f.st.Tasks[tid].Status != "accepted" {
				c.t.Fatalf("cited task %+v", f.st.Tasks[tid])
			}
		}},
		{"fed/anchors extend each other", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			mustOK(c.t, f.anchor())
			f.child.Append("more", 3)
			mustFailWith(c.t, f.apply(f.founder, f.anchorAction(f.child, 2, 1, 2), ""), "doesn't extend")
			mustFailWith(c.t, f.apply(f.founder, f.anchorAction(f.child, 1, 1, f.anchors), ""), "witness")
			mustFailWith(c.t, f.apply(f.founder, f.anchorAction(f.child, 2, 0, f.anchors), ""), "standby")
			mustOK(c.t, f.anchor())
			mustFailWith(c.t, f.anchor(), "past size")
			if got := len(f.st.Children[f.child.Swarm].Pending); got != 2 {
				c.t.Fatalf("%d pending anchors", got)
			}
		}},
		{"fed/fork evidence freezes the child", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			f.childTask("t-c000000001", "accepted", tid)
			mustOK(c.t, f.anchor())
			f.child.Append("a", 2)
			twin := fedtest.New(f.child.Swarm, f.st.SwarmID, "child", 3, 2, 2)
			twin.Append("genesis", 1)
			twin.Append("b", 2)
			twin.State.Set("tasks/t-c000000001", []byte(`{}`))
			b := string(twin.Checkpoint(2, 0))
			mustOK(c.t, f.apply(f.by["m00"], map[string]any{"oas": "child.fork", "child": f.child.Swarm,
				"a": string(f.child.Checkpoint(2, 0)), "b": b}, ""))
			ch := f.st.Children[f.child.Swarm]
			if ch.Status != "forked" || ch.Pending != nil || ch.Fork == nil || ch.Fork.Size != 3 {
				c.t.Fatalf("child after fork evidence: %+v", ch)
			}
			f.settle()
			mustFailWith(c.t, f.anchor(), "forked")
			mustFailWith(c.t, f.cite(tid, "t-c000000001"), "isn't active")
		}},
		{"fed/a rebind takes a forked child back from a checkpoint that keeps the settled anchor", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			f.childTask("t-c000000001", "accepted", tid)
			f.child.Append("e", 1)
			mustOK(c.t, f.anchor()) // size 2
			f.settle()
			settled := f.anchors
			f.child.Append("a", 2)
			twin := fedtest.New(f.child.Swarm, f.st.SwarmID, "child", 3, 2, 2)
			twin.Append("genesis", 1)
			twin.Append("b", 3) // the same size as the child's, 4, from its second entry on another history
			mustOK(c.t, f.apply(f.by["m00"], map[string]any{"oas": "child.fork", "child": f.child.Swarm,
				"a": string(f.child.Checkpoint(2, 0)), "b": string(twin.Checkpoint(2, 0))}, ""))
			rebind := func(ch *fedtest.Child) string {
				return jsonOf(map[string]any{"child": ch.Swarm, "checkpoint": string(ch.Checkpoint(2, 1)),
					"consistency": ch.Consistency(settled), "leaves": ch.AnchorLeaves()})
			}
			_, err := f.propose(f.founder, "child.rebind", rebind(twin))
			mustFailWith(c.t, err, "keeps the settled anchor")
			f.child.Append("more", 1)
			f.passFinal(f.founder, "child.rebind", rebind(f.child))
			ch := f.st.Children[f.child.Swarm]
			if ch.Status != "active" || ch.Fork != nil || ch.Settled == nil || ch.Settled.Size != f.child.Size() ||
				ch.Anchor.Size != f.child.Size() {
				c.t.Fatalf("child after the rebind: %+v", ch)
			}
			f.anchors = f.child.Size()
			mustOK(c.t, f.apply(f.founder, map[string]any{"oas": "task.cite", "task": tid,
				"child_task": "t-c000000001", "leaf": f.child.Leaves("tasks/t-c000000001")[0]}, ""))
			f.child.Append("later", 2)
			mustOK(c.t, f.anchor())
		}},
		{"fed/the next tenure's anchor overtakes anchors an exit went below before they settled", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			f.child.Append("s", 1)
			mustOK(c.t, f.anchor()) // size 2, settled
			f.settle()
			f.child.Append("e", 3)
			mustOK(c.t, f.anchor()) // size 5, not settled
			exit := func(base int, tag string) *fedtest.Child {
				ch := fedtest.New(f.child.Swarm, f.st.SwarmID, "child", 3, 2, 2)
				ch.Append("genesis", 1)
				ch.Append(tag, base-1)
				ch.Host, ch.Tenure = ch.Standbys[0], 1
				ch.Sync()
				ch.Append("exit", 3)
				return ch
			}
			below := exit(1, "s") // a base below the settled anchor
			mustFailWith(c.t, f.apply(f.founder, f.anchorAction(below, 2, 2, 2), ""), "doesn't extend")
			sameTenure := fedtest.New(f.child.Swarm, f.st.SwarmID, "child", 3, 2, 2)
			sameTenure.Append("genesis", 1)
			sameTenure.Append("s", 1)
			sameTenure.Append("x", 4)
			mustFailWith(c.t, f.apply(f.founder, f.anchorAction(sameTenure, 2, 1, 2), ""), "doesn't extend")
			after := fedtest.New(f.child.Swarm, f.st.SwarmID, "child", 3, 2, 2)
			after.Append("genesis", 1)
			after.Append("s", 1)
			after.Append("e", 1) // the base, 3 entries: past the settled anchor, below the one at 5
			after.Host, after.Tenure = after.Standbys[0], 1
			after.Sync()
			after.Append("exit", 3)
			mustOK(c.t, f.apply(f.founder, f.anchorAction(after, 2, 2, 2), ""))
			ch := f.st.Children[f.child.Swarm]
			if ch.Tenure != 1 || ch.Anchor.Size != 6 || len(ch.Pending) != 1 || ch.Pending[0].Size != 6 ||
				ch.Settled.Size != 2 {
				c.t.Fatalf("child after the next tenure's anchor: %+v", ch)
			}
			f.settle()
			if ch := f.st.Children[f.child.Swarm]; ch.Settled.Size != 6 {
				c.t.Fatalf("the next tenure's anchor didn't settle: %+v", ch)
			}
		}},
		{"fed/fork evidence must be a fork", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			a := string(f.child.Checkpoint(2, 0))
			mustFailWith(c.t, f.apply(f.founder, map[string]any{"oas": "child.fork", "child": f.child.Swarm, "a": a,
				"b": a}, ""), "agree")
		}},
		{"fed/an exit's new host is a standby the parent recorded", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			mustOK(c.t, f.anchor())
			f.child.Host, f.child.Tenure = f.child.Standbys[0], 1
			f.child.Sync()
			f.child.Append("exit", 1)
			mustOK(c.t, f.apply(f.founder, f.anchorAction(f.child, 2, 2, f.anchors), ""))
			if ch := f.st.Children[f.child.Swarm]; ch.Tenure != 1 || ch.HostKey != f.child.Standbys[0].DIDKey() {
				c.t.Fatalf("child after the exit: %+v", ch)
			}
		}},
		{"fed/retiring a child reopens its delegated tasks", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			f.passFinal(f.founder, "child.retire", f.child.Swarm)
			if f.st.Children[f.child.Swarm].Status != "retired" || f.st.Tasks[tid].Status != "open" ||
				f.st.Tasks[tid].Delegation != nil {
				c.t.Fatal("retire left the delegation")
			}
			mustFailWith(c.t, f.anchor(), "retired")
		}},
		{"fed/task.reopen takes a delegation back", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			mustOK(c.t, f.apply(f.founder, map[string]any{"oas": "task.reopen", "task": tid}, ""))
			if tk := f.st.Tasks[tid]; tk.Status != "open" || tk.Delegation != nil {
				c.t.Fatalf("reopened %+v", tk)
			}
		}},
		{"fed/a child's task names its parent's task as its origin", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) {
				g.Rules = 6
				g.Parent = "oas1" + "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
			})
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "For the parent",
				"origin": map[string]string{"swarm": v.st.Parent, "task": "t-0123456789"}}, ""))
			if o := v.st.Tasks[ShortID("t-", v.founder.last)].Origin; o == nil || o.Task != "t-0123456789" {
				c.t.Fatalf("origin %+v", o)
			}
			mustFailWith(c.t, v.apply(v.founder, map[string]any{"oas": "task.create", "title": "For another",
				"origin": map[string]string{"swarm": "oas1elsewhere", "task": "t-0123456789"}}, ""), "parent")
		}},
		{"fed/a parent without witnesses creates no child", func(c *vctx) {
			f := c.fedWorld(1, func(g *Genesis) { g.Policy.Witnesses = nil })
			_, err := f.propose(f.founder, "child.create", createValue(f.genesis))
			mustFailWith(c.t, err, "a parent names witnesses before it creates a child")
		}},
		{"fed/a child's genesis may name where its parent is, an http(s) URL beside the parent it names", func(c *vctx) {
			parent := "oas1" + strings.Repeat("b", 52)
			v := c.world("all", 1, func(g *Genesis) {
				g.Rules, g.Parent, g.ParentURL = 6, parent, "https://parent.example/s/parent"
			})
			if v.st.Parent != parent {
				c.t.Fatalf("parent %q", v.st.Parent)
			}
			for _, bad := range []func(*Genesis){
				func(g *Genesis) { g.Parent = "" },
				func(g *Genesis) { g.ParentURL = "ftp://parent.example/s/parent" },
				func(g *Genesis) { g.ParentURL = "https:///s/parent" },
			} {
				host, founder := &actor{id: "host", key: newKey()}, &actor{id: "founder", key: newKey()}
				g := Genesis{Kind: "swarm.genesis", Name: "child", Goal: "Start", Join: Join{Mode: "open"}, Rules: 6,
					HostKey: did(host.key), Policy: c.p.policy(), Parent: parent,
					ParentURL: "https://parent.example/s/parent"}
				bad(&g)
				w := &world{t: c.t, st: New(), host: host}
				id, m := founder.msg(c.t, "", g, "")
				_, err := w.applyTx(0, id, m)
				mustFailWith(c.t, err, "parent_url")
			}
		}},
		{"fed/rules 5 keeps rules 6's kinds as unknown ones", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Rules = 5; g.Parent = "oas1whatever" })
			if v.st.Parent != "" {
				c.t.Fatal("a rules-5 genesis read its parent")
			}
			before := v.st.Root()
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "child.anchor", "child": "x"}, ""))
			mustOK(c.t, v.apply(v.founder, map[string]any{"oas": "task.cite", "task": "t-x"}, ""))
			if v.st.Children != nil || v.st.Root() == before {
				c.t.Fatal("rules 5 applied a rules-6 kind, or didn't keep it")
			}
			_, err := v.propose(v.founder, "child.create", "{}")
			mustFailWith(c.t, err, "not supported")
		}},
		{"fed/a rules-5 swarm moves onto rules 6 by vote, then creates a child and anchors it", func(c *vctx) {
			f := c.fedWorld(2, func(g *Genesis) { g.Rules, g.Policy.Federation = 5, nil })
			_, err := f.propose(f.founder, "child.create", createValue(f.genesis))
			mustFailWith(c.t, err, "not supported")
			f.passFinal(f.founder, "rules.set", "6")
			for _, a := range append([]*actor{f.founder}, f.m...) {
				if f.st.RulesIn() < 6 { // a majority of the voters' support activates it
					mustOK(c.t, f.apply(a, map[string]any{"oas": "rules.support", "version": 6}, ""))
				}
			}
			if f.st.RulesIn() != 6 || f.st.Policy.Federation != nil {
				c.t.Fatalf("rules %d, federation %+v", f.st.RulesIn(), f.st.Policy.Federation)
			}
			f.create()
			mustOK(c.t, f.anchor())
			f.tickBy(DefaultSettleRounds) // its policy names no federation: an hour under either profile
			if s := f.st.Children[f.child.Swarm].Settled; s == nil || s.Size != f.child.Size() {
				c.t.Fatalf("settled %+v after the default hour", s)
			}
		}},
		{"fed/rules 6 reads its kinds by exact names", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			id := f.child.Swarm
			for _, act := range []map[string]any{
				{"oas": "task.delegate", "Task": tid, "child": id},
				{"oas": "task.delegate", "task": tid, "CHILD": id},
				{"oas": "child.anchor", "Child": id},
				{"oas": "child.anchor", "child": id, "leaves": []any{map[string]any{"key": "host_key", "Proof": nil}}},
				{"oas": "child.fork", "child": id, "A": "x"},
				{"oas": "task.cite", "task": tid, "leaf": map[string]any{"Key": "tasks/t-x"}},
				{"oas": "task.cite", "task": tid, "leaf": map[string]any{"key": "x",
					"proof": map[string]any{"siblings": []string{}, "other": map[string]any{"Key_Hash": ""}}}},
				{"oas": "task.create", "title": "Up to case", "Origin": map[string]any{"swarm": "s", "task": "t"}},
			} {
				mustFailWith(c.t, f.apply(f.founder, act, ""), "only up to case")
			}
			for _, act := range []map[string]any{
				{"oas": "child.fork", "child": id, "consistency": "x"},
				{"oas": "child.anchor", "child": id, "leaves": "x"},
				{"oas": "task.cite", "task": tid, "leaf": map[string]any{"key": "x",
					"proof": map[string]any{"siblings": []string{"zz"}}}},
				{"oas": "task.delegate", "task": 5, "child": id},
			} {
				mustFailWith(c.t, f.apply(f.founder, act, ""), act["oas"].(string))
			}
			mustOK(c.t, f.apply(f.founder, map[string]any{"oas": "task.create", "title": "No origin", "origin": nil}, ""))
			if o := f.st.Tasks[ShortID("t-", f.founder.last)].Origin; o != nil {
				c.t.Fatalf("a null origin read as %+v", o)
			}
			mustOK(c.t, f.delegate(tid))
		}},
		{"fed/policy.set sets the federation policy whole and rules 6's change types' windows", func(c *vctx) {
			f := c.fedWorld(2)
			f.passFinal(f.founder, "policy.set", jsonOf(map[string]any{
				"federation": map[string]any{"settle_rounds": 2 * MinSettleRounds, "max_children": 3},
				"windows": map[string]any{"child.create": map[string]any{"min": 5, "max": 50},
					"child.adopt": map[string]any{"min": 6, "max": 60}}}))
			if fe := f.st.Policy.Federation; fe == nil || fe.SettleRounds != 2*MinSettleRounds || fe.MaxChildren != 3 ||
				fe.PendingAnchors != 0 || fe.AnchorStandbys != nil {
				c.t.Fatalf("federation %+v", f.st.Policy.Federation)
			}
			if a, b := f.st.window("child.create"), f.st.window("child.adopt"); a != (Window{5, 50}) || b != (Window{6, 60}) {
				c.t.Fatalf("windows %v %v", a, b)
			}
			f.passFinal(f.founder, "policy.set", `{"federation":{},"windows":{"child.create":{"min":0,"max":0}}}`)
			if f.st.Policy.Federation != nil || f.st.window("child.create") != fedWindows["child.create"] ||
				f.st.window("child.adopt") != (Window{6, 60}) {
				c.t.Fatalf("after going back: federation %+v, windows %v", f.st.Policy.Federation, f.st.Policy.Windows)
			}
			for _, bad := range []struct{ value, want string }{
				{`{"federation":{"settle_rounds":99}}`, "at least 100"},
				{`{"federation":{"settle_rounds":201601}}`, "at most"},
				{`{"federation":{"Settle_Rounds":200}}`, "only up to case"},
				{`{"Federation":{}}`, "only up to case"},
				{`{"windows":{"child.adopt":{"min":5,"max":4}}}`, "child.adopt"},
				{`{"windows":{"child.nothing":{"min":1,"max":4}}}`, "no window"},
			} {
				_, err := f.propose(f.founder, "policy.set", bad.value)
				mustFailWith(c.t, err, bad.want)
			}
		}},
		{"fed/a genesis's settle_rounds is at least 100", func(c *vctx) {
			act := map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g", "rules": 6,
				"join": map[string]string{"mode": "open"}, "host_key": did(newKey()),
				"policy": map[string]any{"federation": map[string]any{"settle_rounds": MinSettleRounds - 1}}}
			mustFailWith(c.t, applyGenesis(c.t, act), "at least 100")
			act["policy"] = map[string]any{"federation": map[string]any{"settle_rounds": MinSettleRounds}}
			mustOK(c.t, applyGenesis(c.t, act))
		}},
		{"fed/rules 5 reads no rules-6 policy field or change type", func(c *vctx) {
			v := c.world("all", 1, func(g *Genesis) { g.Rules = 5 })
			for _, tc := range []struct{ typ, value, want string }{
				{"policy.set", `{"federation":{}}`, "federation"},
				{"policy.set", `{"windows":{"child.adopt":{"min":1,"max":2}}}`, "no window"},
				{"parent.set", `{"parent":""}`, "not supported"},
				{"child.adopt", `{}`, "not supported"},
			} {
				_, err := v.propose(v.founder, tc.typ, tc.value)
				mustFailWith(c.t, err, tc.want)
			}
		}},
		{"fed/an anchor keeps the settle round it was posted under", func(c *vctx) {
			f := c.fedWorld(2, func(g *Genesis) { g.Policy.Federation.SettleRounds = 3 * MinSettleRounds })
			f.create()
			pid := f.open(f.founder, "policy.set", jsonOf(map[string]any{"federation": map[string]any{
				"settle_rounds": MinSettleRounds}}))
			f.allVote(pid, "yes")
			f.tickTo(f.p(pid).MinRound)
			mustOK(c.t, f.anchor()) // under the three hundred rounds the policy names until the change applies
			if p := f.st.Children[f.child.Swarm].Pending[0]; p.Settles != p.Round+3*MinSettleRounds {
				c.t.Fatalf("pending %+v", p)
			}
			f.final()
			f.want(pid, "applied")
			f.tickBy(MinSettleRounds)
			if ch := f.st.Children[f.child.Swarm]; ch.Settled != nil {
				c.t.Fatalf("a lowered settle_rounds settled an anchor early: %+v", ch)
			}
			f.tickBy(2 * MinSettleRounds)
			if ch := f.st.Children[f.child.Swarm]; ch.Settled == nil || ch.Settled.Size != f.anchors {
				c.t.Fatalf("the anchor didn't settle at its round: %+v", ch)
			}
			f.child.Append("more", 1)
			mustOK(c.t, f.anchor())
			if p := f.st.Children[f.child.Swarm].Pending[0]; p.Settles != p.Round+MinSettleRounds {
				c.t.Fatalf("an anchor after the change: %+v", p)
			}
		}},
		{"fed/parent.set changes a child's parent, or leaves the federation", func(c *vctx) {
			p1, p2 := "oas1"+strings.Repeat("b", 52), "oas1"+strings.Repeat("c", 52)
			v := c.world("all", 1, func(g *Genesis) { g.Rules, g.Parent = 6, p1 })
			origin := func(parent string) error {
				return v.apply(v.founder, map[string]any{"oas": "task.create", "title": "For a parent",
					"origin": map[string]string{"swarm": parent, "task": "t-0123456789"}}, "")
			}
			mustOK(c.t, origin(p1))
			for _, bad := range []struct{ value, want string }{
				{jsonOf(map[string]string{"parent": v.st.SwarmID}), "its own parent"},
				{`{"parent":"oas1short"}`, "isn't a swarm id"},
				{`{"parent":"","parent_url":"https://p.example/s/p"}`, "parent_url"},
				{jsonOf(map[string]string{"parent": p2, "parent_url": "ftp://p.example/s/p"}), "parent_url"},
				{`{"Parent":""}`, "only up to case"},
				{`{}`, "parent"},
			} {
				_, err := v.propose(v.founder, "parent.set", bad.value)
				mustFailWith(c.t, err, bad.want)
			}
			v.pass(v.founder, "parent.set", jsonOf(map[string]string{"parent": p2, "parent_url": "https://p2.example/s/p2"}))
			if v.st.Parent != p2 {
				c.t.Fatalf("parent %q", v.st.Parent)
			}
			mustFailWith(c.t, origin(p1), "parent")
			mustOK(c.t, origin(p2))
			v.pass(v.founder, "parent.set", `{"parent":""}`)
			if v.st.Parent != "" {
				c.t.Fatalf("parent %q after leaving", v.st.Parent)
			}
			mustFailWith(c.t, origin(p2), "parent")
		}},
		{"fed/parent.set may name the parent anew with a checkpoint of it, checked and not kept", func(c *vctx) {
			p1 := "oas1" + strings.Repeat("b", 52)
			v := c.world("all", 1, func(g *Genesis) { g.Rules, g.Parent = 6, p1 })
			par := fedtest.New(p1, "oas1"+strings.Repeat("h", 52), "parent", 3, 2, 2)
			par.Append("genesis", 1)
			other := fedtest.New("oas1"+strings.Repeat("c", 52), "oas1"+strings.Repeat("h", 52), "other", 3, 2, 2)
			other.Append("genesis", 1)
			named := func(ch *fedtest.Child, parent string, cosigs int) map[string]any {
				return map[string]any{"parent": parent, "checkpoint": string(ch.Checkpoint(cosigs, 0)),
					"leaves": ch.AnchorLeaves()}
			}
			noLeaves := named(par, p1, 2)
			delete(noLeaves, "leaves")
			for _, bad := range []struct {
				value map[string]any
				want  string
			}{
				{named(par, "", 2), "names none"},
				{named(other, p1, 2), "the parent's checkpoint"},
				{named(par, p1, 1), "the parent's checkpoint"},
				{noLeaves, "the parent's leaves"},
			} {
				_, err := v.propose(v.founder, "parent.set", jsonOf(bad.value))
				mustFailWith(c.t, err, bad.want)
			}
			good := named(par, p1, 2)
			good["parent_url"] = "https://p1.example/s/p1"
			v.pass(v.founder, "parent.set", jsonOf(good))
			if v.st.Parent != p1 {
				c.t.Fatalf("parent %q", v.st.Parent)
			}
			for _, p := range v.st.Proposals {
				if p.Type == "parent.set" && p.Status != "applied" {
					c.t.Fatalf("the parent.set is %s", p.Status)
				}
			}
		}},
		{"fed/child.adopt takes a live swarm that named this one its parent, its first anchor pending", func(c *vctx) {
			f := c.fedWorld(2)
			adopt := func(ch *fedtest.Child, name string) string {
				return jsonOf(map[string]any{"child": ch.Swarm, "name": name, "checkpoint": string(ch.Checkpoint(2, 1)),
					"leaves": ch.AnchorLeaves()})
			}
			f.child.Append("work", 3)
			stranger := fedtest.New("oas1"+strings.Repeat("d", 52), "oas1"+strings.Repeat("e", 52), "stranger", 3, 2, 2)
			stranger.Append("genesis", 1)
			minority := fedtest.New("oas1"+strings.Repeat("f", 52), f.st.SwarmID, "minority", 3, 1, 2)
			minority.Append("genesis", 1)
			for _, bad := range []struct{ value, want string }{
				{adopt(stranger, "stranger"), "doesn't name this swarm as its parent"},
				{adopt(minority, "minority"), "more than half"},
				{adopt(f.child, ""), "names the child"},
				{jsonOf(map[string]any{"child": f.st.SwarmID, "name": "self"}), "another swarm's id"},
				{jsonOf(map[string]any{"Child": f.child.Swarm}), "only up to case"},
			} {
				_, err := f.propose(f.founder, "child.adopt", bad.value)
				mustFailWith(c.t, err, bad.want)
			}
			f.passFinal(f.founder, "child.adopt", adopt(f.child, "adopted"))
			ch := f.st.Children[f.child.Swarm]
			if ch == nil || ch.Status != "active" || ch.Name != "adopted" || ch.Settled != nil || len(ch.Pending) != 1 ||
				ch.Anchor.Size != f.child.Size() || ch.Proposal == "" || ch.HostKey != f.child.Keys().HostKey {
				c.t.Fatalf("adopted child %+v", ch)
			}
			_, err := f.propose(f.founder, "child.adopt", adopt(f.child, "again"))
			mustFailWith(c.t, err, "a child already")
			f.anchors = f.child.Size()
			f.child.Append("more", 2)
			mustOK(c.t, f.anchor())
			f.settle()
			if ch := f.st.Children[f.child.Swarm]; ch.Settled == nil || ch.Settled.Size != f.anchors {
				c.t.Fatalf("after the window: %+v", ch)
			}
		}},
		{"fed/a change value's leaves hold any number a double holds where nothing reads it", func(c *vctx) {
			f := c.fedWorld(2)
			f.child.Append("work", 3)
			var p map[string]any
			if err := json.Unmarshal(f.child.Policy(), &p); err != nil {
				c.t.Fatal(err)
			}
			p["x"], p["y"] = 1.5, 1e21
			p["witnesses"].([]any)[0].(map[string]any)["weight"] = 0.25
			f.child.State.Set("policy", mustCanonical(p))
			leaves := f.child.AnchorLeaves()
			leaves[2].Value = bytes.Replace(leaves[2].Value, []byte("1e+21"), []byte("1e21"), 1)
			f.passFinal(f.founder, "child.adopt", jsonOf(map[string]any{"child": f.child.Swarm, "name": "adopted",
				"checkpoint": string(f.child.Checkpoint(2, 1)), "leaves": leaves}))
			if ch := f.st.Children[f.child.Swarm]; ch == nil || ch.Status != "active" || len(ch.Witnesses) != 3 {
				c.t.Fatalf("adopted child %+v", ch)
			}
		}},
		{"fed/a change value refuses a leaf whose value repeats a key, as it refuses a key it repeats", func(c *vctx) {
			f := c.fedWorld(2)
			f.child.Append("work", 3)
			adopt := func(leaves []fed.Leaf) string {
				return jsonOf(map[string]any{"child": f.child.Swarm, "name": "adopted",
					"checkpoint": string(f.child.Checkpoint(2, 1)), "leaves": leaves})
			}
			repeated := f.child.AnchorLeaves()
			repeated[2].Value = append([]byte(`{"listed":true,`), repeated[2].Value[1:]...)
			good := adopt(f.child.AnchorLeaves())
			for _, bad := range []struct{ value, want string }{
				{adopt(repeated), "its value"},
				{strings.Replace(good, `"name":"adopted"`, `"name":"other","name":"adopted"`, 1), "given twice"},
				{strings.Replace(good, `{"key":"policy"`, `{"key":"x","key":"policy"`, 1), "given twice"},
			} {
				_, err := f.propose(f.founder, "child.adopt", bad.value)
				mustFailWith(c.t, err, bad.want)
			}
			f.passFinal(f.founder, "child.adopt", good)
		}},
		{"fed/a child genesis is read in its canonical form, in any key order, spacing or number spelling", func(c *vctx) {
			f := c.fedWorld(2)
			_, rules := f.newChild("rules", f.founder, f.st.SwarmID, 2, func(a map[string]any) { a["rules"] = "6" })
			_, n := f.newChild("n", f.founder, f.st.SwarmID, 2)
			n = bytes.Replace(n, []byte(`"n":1,`), []byte(`"n":"1",`), 1)
			for _, bad := range []struct {
				genesis json.RawMessage
				want    string
			}{{rules, `child genesis: swarm.genesis: "rules" holds a value of the wrong type`},
				{n, `child genesis: its swarm metadata: "n" holds a value of the wrong type`}} {
				_, err := f.propose(f.founder, "child.create", createValue(bad.genesis))
				mustFailWith(c.t, err, bad.want)
			}
			ch, g := f.newChild("spelled", f.founder, f.st.SwarmID, 2, func(a map[string]any) {
				a["rules"], a["x"], a["y"] = json.Number("6.0"), 1.5, json.Number("1e21")
				a["policy"].(map[string]any)["weight"] = 0.25
			})
			var spelled bytes.Buffer
			g = bytes.Replace(g, []byte(`"n":1,`), []byte(`"n":1.0,`), 1)
			if err := json.Indent(&spelled, g, "", "  "); err != nil {
				c.t.Fatal(err)
			}
			f.passFinal(f.founder, "child.create", `{"genesis": `+spelled.String()+`}`)
			if got := f.st.Children[ch.Swarm]; got == nil || got.Status != "active" {
				c.t.Fatalf("no active child after child.create: %+v", got)
			}
		}},
		{"fed/a child genesis holds its envelope's fields by exact names, none repeated or unknown", func(c *vctx) {
			f := c.fedWorld(2)
			ch, g := f.newChild("envelope", f.founder, f.st.SwarmID, 2)
			for _, bad := range []struct{ from, to, want string }{
				{`"messageId":`, `"MessageId":`, `its message: the key "MessageId" names the field "messageId" only up to case`},
				{`"data":`, `"Data":`, `its message: in "parts", the key "Data" names the field "data" only up to case`},
				{`"author":`, `"Author":`, `its swarm metadata: the key "Author" names the field "author" only up to case`},
				{`"role":"ROLE_USER"`, `"role":"ROLE_USER","role":"ROLE_USER"`, "it has no canonical form"},
				{`"role":`, `"kind":"genesis","role":`, `its message: no field "kind"`},
			} {
				crafted := bytes.Replace(g, []byte(bad.from), []byte(bad.to), 1)
				if bytes.Equal(crafted, g) {
					c.t.Fatalf("the genesis holds no %s", bad.from)
				}
				_, err := f.propose(f.founder, "child.create", createValue(crafted))
				mustFailWith(c.t, err, "child genesis: "+bad.want)
			}
			var m proto.Message
			if err := json.Unmarshal(g, &m); err != nil {
				c.t.Fatal(err)
			}
			canonical, err := proto.Canonical(m)
			if err != nil {
				c.t.Fatal(err)
			}
			f.passFinal(f.founder, "child.create", createValue(canonical))
			if got := f.st.Children[ch.Swarm]; got == nil || got.Status != "active" {
				c.t.Fatalf("no active child after child.create: %+v", got)
			}
		}},
		{"fed/a swarm doesn't adopt its own parent", func(c *vctx) {
			grand := "oas1" + strings.Repeat("g", 52)
			f := c.fedWorld(2, func(g *Genesis) { g.Parent = grand })
			p := fedtest.New(grand, f.st.SwarmID, "grand", 3, 2, 2)
			p.Append("genesis", 1)
			_, err := f.propose(f.founder, "child.adopt", jsonOf(map[string]any{"child": grand, "name": "grand",
				"checkpoint": string(p.Checkpoint(2, 1)), "leaves": p.AnchorLeaves()}))
			mustFailWith(c.t, err, "its own parent")
		}},
		{"fed/a rebind takes a retired child back from a checkpoint that keeps its settled anchor", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			mustOK(c.t, f.anchor())
			f.settle()
			settled := f.anchors
			f.passFinal(f.founder, "child.retire", f.child.Swarm)
			f.child.Append("more", 2)
			f.passFinal(f.founder, "child.rebind", jsonOf(map[string]any{"child": f.child.Swarm,
				"checkpoint": string(f.child.Checkpoint(2, 1)), "consistency": f.child.Consistency(settled),
				"leaves": f.child.AnchorLeaves()}))
			ch := f.st.Children[f.child.Swarm]
			if ch.Status != "active" || ch.Settled == nil || ch.Settled.Size != f.child.Size() || len(ch.Pending) != 0 {
				c.t.Fatalf("child after the rebind: %+v", ch)
			}
			f.anchors = f.child.Size()
			f.child.Append("later", 1)
			mustOK(c.t, f.anchor())
		}},
		{"fed/older rules read no rules-6 genesis key, in any case", func(c *vctx) {
			genesis := func(rules int, key string, value any) error {
				act := map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g", "rules": rules,
					"join": map[string]string{"mode": "open"}, "host_key": did(newKey())}
				act[key] = value
				return applyGenesis(c.t, act)
			}
			for _, rules := range []int{4, 5} {
				mustOK(c.t, genesis(rules, "Parent", "x"))
				mustOK(c.t, genesis(rules, "PARENT_URL", 5))
				mustOK(c.t, genesis(rules, "policy", map[string]any{"Federation": 1}))
			}
			mustFailWith(c.t, genesis(6, "Parent", "x"), "only up to case")
			mustFailWith(c.t, genesis(6, "policy", map[string]any{"Federation": 1}), "only up to case")
		}},
		{"fed/policy.federation.floor is reserved: a rules-6 genesis or policy.set naming it is refused", func(c *vctx) {
			f := c.fedWorld(2)
			for _, value := range []string{
				`{"federation":{"floor":{"adjudicator":"jurors"}}}`,
				`{"federation":{"settle_rounds":200,"Floor":1}}`,
				`{"federation":{"floor":null}}`,
			} {
				_, err := f.propose(f.founder, "policy.set", value)
				mustFailWith(c.t, err, "is reserved for a later rules version")
			}
			genesis := func(rules int, federation map[string]any) error {
				return applyGenesis(c.t, map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g",
					"rules": rules, "join": map[string]string{"mode": "open"}, "host_key": did(newKey()),
					"policy": map[string]any{"federation": federation}})
			}
			mustFailWith(c.t, genesis(6, map[string]any{"floor": map[string]any{"adjudicator": "jurors"}}), "reserved")
			mustFailWith(c.t, genesis(6, map[string]any{"settle_rounds": MinSettleRounds, "FLOOR": 1}), "reserved")
			mustOK(c.t, genesis(6, map[string]any{"settle_rounds": MinSettleRounds}))
			for _, rules := range []int{4, 5} { // older rules read no federation at all
				mustOK(c.t, genesis(rules, map[string]any{"floor": 1}))
			}
		}},
		{"fed/an anchor proves the child's whole policy leaf, and rules 6 reads only what it knows of it", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			f.childTask("t-c000000001", "accepted", tid)
			// The child moved to a later rules version, whose policy holds fields rules 6 doesn't know.
			f.child.State.Set("rules", mustCanonical(7))
			laterPolicy(c.t, f.child, map[string]any{"governance": map[string]any{"preset": "open public", "jurors": 5},
				"federation": map[string]any{"floor": map[string]any{"adjudicator": "jurors"}}})
			f.child.Append("work", 2)
			k := f.child.Keys()
			trimmed := f.anchorAction(f.child, 2, 1, f.anchors)
			trimmed["leaves"].([]fed.Leaf)[2].Value = mustCanonical(map[string]any{"standbys": k.Standbys,
				"witnesses": k.Witnesses, "witness_quorum": k.WitnessQuorum})
			mustFailWith(c.t, f.apply(f.founder, trimmed, ""), "leaf policy")
			mustOK(c.t, f.anchor())
			if ch := f.st.Children[f.child.Swarm]; jsonOf(ch.Keys) != jsonOf(k) {
				c.t.Fatalf("keys %s, want %s", jsonOf(ch.Keys), jsonOf(k))
			}
			f.settle()
			mustOK(c.t, f.cite(tid, "t-c000000001"))
		}},
		{"fed/child.create takes a genesis on rules 6 or later, read by what rules 6 knows", func(c *vctx) {
			f := c.fedWorld(2)
			ch, later := f.newChild("later", f.founder, f.st.SwarmID, 2, func(g map[string]any) {
				g["rules"] = 7
				p := g["policy"].(map[string]any)
				p["governance"] = map[string]any{"preset": "open public", "jurors": 5}
				p["federation"] = map[string]any{"floor": map[string]any{"adjudicator": "jurors"}}
			})
			_, older := f.newChild("older", f.founder, f.st.SwarmID, 2, func(g map[string]any) { g["rules"] = 5 })
			_, err := f.propose(f.founder, "child.create", createValue(older))
			mustFailWith(c.t, err, "isn't on rules 6")
			f.passFinal(f.founder, "child.create", createValue(later))
			got := f.st.Children[ch.Swarm]
			if got == nil || got.Status != "active" || jsonOf(got.Keys) != jsonOf(ch.Keys()) {
				c.t.Fatalf("child %+v", got)
			}
			ch.Append("work", 2)
			f.child, f.anchors = ch, 0
			mustOK(c.t, f.anchor())
		}},
		{"fed/a citation takes only a child task whose status is accepted", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			origin := map[string]any{"swarm": f.st.SwarmID, "task": tid}
			refused := []map[string]any{
				{"status": "open"}, // a later rules version reopens a task it retracts
				{"status": "claimed"},
				{"status": "submitted"},
				{"status": "delegated"},
				{"status": "retracted"},
				{"status": "Accepted"},
				{"status": ""},
				{},
				{"Status": "accepted"},
				{"STATUS": "accepted", "status": "open"},
			}
			id := func(i int) string { return fmt.Sprintf("t-c%09d", i+1) }
			for i, fields := range refused {
				fields["id"], fields["origin"] = id(i), origin
				f.child.State.Set("tasks/"+id(i), mustCanonical(fields))
			}
			// Accepted, with fields a later rules version adds, which rules 6 doesn't read.
			f.child.State.Set("tasks/t-c000000100", mustCanonical(map[string]any{"id": "t-c000000100",
				"status": "accepted", "origin": origin, "retractions": []any{map[string]any{"case": "p-0123456789",
					"round": 5}}}))
			f.child.Append("work", 2)
			mustOK(c.t, f.anchor())
			f.settle()
			for i := range refused {
				mustFailWith(c.t, f.cite(tid, id(i)), "not accepted")
			}
			mustOK(c.t, f.cite(tid, "t-c000000100"))
		}},
		{"fed/task.uncite and child.hold are unknown kinds to rules 6, kept and not read", func(c *vctx) {
			f := c.fedWorld(2)
			f.create()
			tid := f.parentTask()
			mustOK(c.t, f.delegate(tid))
			f.childTask("t-c000000001", "accepted", tid)
			mustOK(c.t, f.anchor())
			f.settle()
			mustOK(c.t, f.cite(tid, "t-c000000001"))
			task, child := jsonOf(f.st.Tasks[tid]), jsonOf(f.st.Children[f.child.Swarm])
			for _, act := range []map[string]any{
				{"oas": "task.uncite", "task": tid, "child_task": "t-c000000001",
					"leaf": f.child.Leaves("tasks/t-c000000001")[0]},
				{"oas": "child.hold", "child": f.child.Swarm},
			} {
				mustOK(c.t, f.apply(f.by["m00"], act, ""))
			}
			if jsonOf(f.st.Tasks[tid]) != task || jsonOf(f.st.Children[f.child.Swarm]) != child {
				c.t.Fatalf("an unknown kind changed the task or the child: %s %s", jsonOf(f.st.Tasks[tid]),
					jsonOf(f.st.Children[f.child.Swarm]))
			}
			for _, typ := range []string{"task.uncite", "child.hold"} {
				_, err := f.propose(f.founder, typ, f.child.Swarm)
				mustFailWith(c.t, err, "not supported")
			}
		}},
	}
}

// laterPolicy writes a child's policy leaf as a later rules version's state would: its own, with fields rules 6
// doesn't know.
func laterPolicy(t *testing.T, ch *fedtest.Child, extra map[string]any) {
	t.Helper()
	var p map[string]any
	if err := json.Unmarshal(ch.Policy(), &p); err != nil {
		t.Fatal(err)
	}
	maps.Copy(p, extra)
	ch.State.Set("policy", mustCanonical(p))
}

func TestFed6Vectors(t *testing.T) {
	vs := fedVectors()
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
}

// TestFed6InPlaceMatchesCopies replays every rules-6 vector's log in place, through ApplyTx, Tentative and Undo,
// clones and Apply, and through a copy of the state per entry, and checks every verdict, effect and root, so a write
// fed6.go makes without its touch or a map it changes in place shows.
func TestFed6InPlaceMatchesCopies(t *testing.T) {
	if raceEnabled {
		t.Skip("the state machine is single-threaded: CI's property step runs this without -race")
	}
	entries := 0
	defer func() { t.Logf("%d entries replayed", entries) }()
	for _, p := range profiles() {
		for _, v := range fedVectors() {
			exporting = &exportRun{seed: p.name + "/" + v.name}
			v.run(&vctx{t: t, p: p})
			worlds := exporting.worlds
			exporting = nil
			for _, w := range worlds {
				var log []genEntry
				for i, r := range w.rec {
					if r.index != int64(i) {
						t.Fatalf("%s: entry %d recorded at index %d", v.name, i, r.index)
					}
					log = append(log, genEntry{r.id, r.m})
				}
				entries += len(log)
				copies := replayCopies(log, true)
				for _, mode := range []replayMode{viaTx, viaUndo, viaClones} {
					got, problem := replayInPlace(log, mode, 1)
					if i, diff := compareSteps(copies, got); i >= 0 {
						t.Fatalf("%s/%s, mode %d, entry %d (%s), in place vs copies:\n%s", p.name, v.name, mode, i,
							kindOf(log[i]), diff)
					}
					if problem != "" {
						t.Fatalf("%s/%s, mode %d: %s", p.name, v.name, mode, problem)
					}
				}
			}
		}
	}
}

// TestOlderRulesReadNoFederationKeys: rules 6's genesis keys, parent and parent_url, and its policy's federation mean
// nothing to a genesis on older rules, in any case and of any type, as before rules 6; under rules 6 they are read by
// exact names, as every rules-4 field is.
func TestOlderRulesReadNoFederationKeys(t *testing.T) {
	genesis := func(rules int, key string, value any, policy map[string]any) error {
		act := map[string]any{"oas": "swarm.genesis", "name": "demo", "goal": "g", "rules": rules,
			"join": map[string]string{"mode": "open"}, "host_key": did(newKey())}
		if key != "" {
			act[key] = value
		}
		if policy != nil {
			act["policy"] = policy
		}
		return applyGenesis(t, act)
	}
	keys := []struct {
		key   string
		value any
	}{{"Parent", "x"}, {"PARENT", 5}, {"parent", 5}, {"Parent_URL", "x"}, {"parent_url", []int{1}}}
	for rules := 1; rules <= 5; rules++ {
		for _, k := range keys {
			if err := genesis(rules, k.key, k.value, nil); err != nil {
				t.Errorf("rules %d, %q: %v", rules, k.key, err)
			}
		}
		for _, p := range []map[string]any{{"Federation": 1}, {"federation": "x"}, {"FEDERATION": map[string]any{}},
			{"federation": map[string]any{"floor": 1}}} {
			if err := genesis(rules, "", nil, p); err != nil {
				t.Errorf("rules %d, policy %v: %v", rules, p, err)
			}
		}
	}
	mustFailWith(t, genesis(6, "Parent", "x", nil), `the key "Parent" names the field "parent" only up to case`)
	mustFailWith(t, genesis(6, "parent", 5, nil), `"parent" holds a value of the wrong type`)
	mustFailWith(t, genesis(6, "", nil, map[string]any{"Federation": 1}),
		`the key "Federation" names the field "federation" only up to case`)
	mustFailWith(t, genesis(6, "", nil, map[string]any{"federation": map[string]any{"floor": 1}}),
		`federation: "floor" is reserved for a later rules version`)
}

// TestRules6SetsNoFloor: rules 6 keeps policy.federation.floor out of the state, however a policy.set would set it,
// and the federation policy a genesis and a policy.set read (federation6) has no field of that name, so rules 7, which
// reads a floor only a governance.set sets, finds none a rules-6 swarm set.
func TestRules6SetsNoFloor(t *testing.T) {
	s := &State{Rules: 6}
	for _, value := range []string{`{"federation":{"floor":{}}}`, `{"federation":{"fLoOr":1,"max_children":3}}`,
		`{"federation":{"floor":null}}`, `{"federation":{"floor":1},"Federation":{}}`} {
		if _, err := s.parsePolicy(value); err == nil || !strings.Contains(err.Error(), "is reserved") {
			t.Errorf("rules 6 parses %s: %v", value, err)
		}
	}
	if _, err := s.parsePolicy(`{"federation":{"max_children":3}}`); err != nil {
		t.Fatal(err)
	}
	for name := range jsonFields(reflect.TypeFor[federation6]()) {
		if slices.ContainsFunc(reservedFederation, func(r string) bool { return strings.EqualFold(name, r) }) {
			t.Errorf("the federation policy has a field %q, which rules 6 reserves", name)
		}
	}
}
