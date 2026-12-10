package bridge

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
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
	if _, err := state.ExtendsAnchor(c, got, m.Consistency); err != nil {
		return nil, err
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

// ParentAnchor is what a rules-6 child's bridge keeps of its parent in parent-anchor.json: the parent's keys as it
// last checked them (taken first from the parent's genesis, then from each checkpoint it checks, as a parent takes
// its child's), and the newest anchor of this swarm it saw there. No exit this bridge signs goes below that anchor,
// even once the parent's own exit drops it.
type ParentAnchor struct {
	Keys   fed.Keys `json:"keys"`
	Size   int64    `json:"size,omitempty"`
	Root   string   `json:"root,omitempty"`
	Status string   `json:"status,omitempty"`
}

func (b *Bridge) loadParentAnchor() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "parent-anchor.json"))
	if err != nil {
		return
	}
	var p ParentAnchor
	if err := json.Unmarshal(raw, &p); err != nil {
		b.log.Printf("parent: parent-anchor.json: %v", err)
		return
	}
	b.mu.Lock()
	b.parentAnchor = &p
	b.mu.Unlock()
}

// ParentAnchorSeen is the newest anchor of this swarm this bridge saw in its parent, if any.
func (b *Bridge) ParentAnchorSeen() *ParentAnchor {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.parentAnchor == nil {
		return nil
	}
	p := *b.parentAnchor
	return &p
}

// ReadParent reads this swarm's record in its rules-6 parent, at the parent's swarm URL the config names: it checks
// the parent's checkpoint and its own leaves as a light client (fed.CheckAnchor, under the keys it last held, or the
// parent genesis's, which must hash to the parent the state names), then this swarm's leaf under it, and keeps the
// newest anchor. An anchor whose root this replica's entries don't give raises ANCHOR and isn't kept.
func (b *Bridge) ReadParent(ctx context.Context) error {
	b.mu.Lock()
	parent, rules, url := b.st.Parent, b.st.RulesIn(), b.cfg.ParentURL
	var held *ParentAnchor
	if b.parentAnchor != nil {
		p := *b.parentAnchor
		held = &p
	}
	b.mu.Unlock()
	if rules < 6 || parent == "" || url == "" {
		return nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(url, "/")+"/federation/"+
		b.cfg.SwarmID, nil)
	if err != nil {
		return err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("the parent answered %s: %s", resp.Status, bytes.TrimSpace(msg))
	}
	var fl host.FederationLeaves
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&fl); err != nil {
		return err
	}
	keys := fed.Keys{}
	if held != nil {
		keys = held.Keys
	} else if keys, err = parentGenesisKeys(fl.Genesis, parent); err != nil {
		return err
	}
	got, err := fed.CheckAnchor(parent, keys, 0, []byte(fl.Checkpoint), fl.Leaves)
	if err != nil {
		return fmt.Errorf("the parent's checkpoint: %w", err)
	}
	if fl.Child.Key != "children/"+b.cfg.SwarmID {
		return errors.New("the parent proved another leaf than this swarm's")
	}
	if err := fl.Child.Verify(got.State); err != nil {
		return err
	}
	witnessed := b.parentWitnessed(ctx, got.Checkpoint.Origin, fl.Leaves[2].Value, got.Keys)
	next := ParentAnchor{Keys: got.Keys}
	if held != nil {
		next.Size, next.Root, next.Status = held.Size, held.Root, held.Status
	}
	var c struct {
		Status string             `json:"status"`
		Anchor *state.ChildAnchor `json:"anchor"`
	}
	if fl.Child.Value != nil {
		if err := json.Unmarshal(fl.Child.Value, &c); err != nil {
			return err
		}
		next.Status = c.Status
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.checkParentFreshLocked(got.Checkpoint.Size, witnessed, time.Now())
	if a := c.Anchor; a != nil && a.Size > next.Size {
		if a.Size <= b.tree.Size() {
			if root, err := b.tree.Root(a.Size); err == nil && base64.StdEncoding.EncodeToString(root[:]) != a.Root {
				b.alarmFor("anchor", fmt.Sprintf("ANCHOR: the parent anchored this swarm's checkpoint of size %d, "+
					"whose root this replica's entries don't give: the host showed the parent another history", a.Size))
				return errors.New("the parent anchored another history")
			}
		}
		// An anchor past this replica's entries is kept too: the parent's rules checked it against this swarm's
		// witness quorum, and an exit below it would drop what the parent holds.
		next.Size, next.Root = a.Size, a.Root
	}
	raw, _ := json.Marshal(next)
	if err := durable.WriteFile(filepath.Join(b.Dir, "parent-anchor.json"), raw, 0o600); err != nil {
		return err
	}
	b.parentAnchor = &next
	return nil
}

// ParentStaleAfter is how long the parent's record of this swarm may trail the newest checkpoint its witnesses cosigned
// before a child's bridge raises PARENT: a host keeps state maps of its latest checkpoints only, and the newest the
// witnesses cosigned lags a little, but one that serves an old record for long may be hiding anchors that settle unseen.
const ParentStaleAfter = 5 * time.Minute

// parentLag is since when, and behind what size, the parent's record has trailed its witnesses.
type parentLag struct {
	since  time.Time
	target int64
}

// parentWitnessed is the largest size of the parent's log any of its witnesses (from the policy leaf the record proved)
// says it cosigned, by its own cosigned checkpoint of the origin: 0 when none answers.
func (b *Bridge) parentWitnessed(ctx context.Context, origin string, policy json.RawMessage, k fed.Keys) int64 {
	var p struct {
		Witnesses []struct {
			URL  string `json:"url"`
			VKey string `json:"vkey"`
		} `json:"witnesses"`
	}
	if json.Unmarshal(policy, &p) != nil {
		return 0
	}
	name, _, _, err := fed.Origin(origin)
	if err != nil {
		return 0
	}
	hostVKey, err := fed.HostVKey(name, k.HostKey)
	if err != nil {
		return 0
	}
	sum := sha256.Sum256([]byte(origin))
	best := int64(0)
	for _, w := range p.Witnesses {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(w.URL, "/")+"/"+
			hex.EncodeToString(sum[:])+"/checkpoint", nil)
		if err != nil {
			continue
		}
		resp, err := b.client.Do(req)
		if err != nil {
			continue
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			continue
		}
		cp, err := tlog.ParseCheckpoint(raw, hostVKey)
		if err != nil || cp.Origin != origin || tlog.Cosigners(raw, []string{w.VKey}) < 1 {
			continue
		}
		best = max(best, cp.Size)
	}
	return best
}

// checkParentFreshLocked raises PARENT once the parent's record of this swarm, at size record, has trailed the size its
// witnesses cosigned for longer than ParentStaleAfter, and resolves it once the record catches up. Call with b.mu held.
func (b *Bridge) checkParentFreshLocked(record, witnessed int64, now time.Time) {
	switch {
	case witnessed <= record || (b.parentBehind.target > 0 && record >= b.parentBehind.target):
		b.parentBehind = parentLag{}
		b.resolve("parent")
	case b.parentBehind.since.IsZero():
		b.parentBehind = parentLag{since: now, target: witnessed}
	case now.Sub(b.parentBehind.since) > ParentStaleAfter:
		b.alarmFor("parent", fmt.Sprintf("PARENT: the parent's host serves this swarm's record at size %d, and its "+
			"witnesses cosigned size %d over %s ago: it may be hiding anchors, which settle unseen", record,
			b.parentBehind.target, ParentStaleAfter))
	}
}

// parentGenesisKeys is the keys a parent's genesis names, once its id is the parent's swarm id.
func parentGenesisKeys(g proto.Message, parent string) (fed.Keys, error) {
	if _, err := proto.Verify(g); err != nil {
		return fed.Keys{}, fmt.Errorf("the parent's genesis: %w", err)
	}
	id, _, err := proto.ID(g)
	if err != nil || proto.SwarmIDFromGenesis(id) != parent {
		return fed.Keys{}, errors.New("the parent served a genesis that isn't its own")
	}
	act, ok := g.Action()
	if !ok {
		return fed.Keys{}, errors.New("the parent's genesis carries no action")
	}
	gen, err := state.DecodeGenesis(act)
	if err != nil {
		return fed.Keys{}, err
	}
	k := fed.Keys{HostKey: gen.HostKey, WitnessQuorum: gen.Policy.WitnessQuorum}
	for _, w := range gen.Policy.Witnesses {
		k.Witnesses = append(k.Witnesses, fed.Witness{Name: w.Name, VKey: w.VKey})
	}
	for _, s := range gen.Policy.Standbys {
		k.Standbys = append(k.Standbys, fed.Standby{Name: s.Name, Key: s.Key, VKey: s.VKey})
	}
	return k, nil
}

// keepsAnchorLocked says whether an exit at base keeps the newest anchor of this swarm the bridge saw in its parent;
// one that doesn't raises ANCHOR, once per base. Call with b.mu held.
func (b *Bridge) keepsAnchorLocked(base int64) bool {
	if b.parentAnchor == nil || base >= b.parentAnchor.Size {
		return true
	}
	b.alarmFor("anchor-exit", fmt.Sprintf("ANCHOR: not signing the exit at base %d, below the checkpoint of size %d "+
		"the parent anchored; an exit from there would drop work the parent may cite", base, b.parentAnchor.Size))
	return false
}

// parentLoop reads the parent's record of this swarm every minute, when the config names the parent: well inside
// the hour an anchor waits to settle, at about 10 KB a read.
func (b *Bridge) parentLoop(ctx context.Context) {
	for ctx.Err() == nil {
		if err := b.ReadParent(ctx); err != nil && ctx.Err() == nil {
			b.log.Printf("parent: %v", err)
		}
		b.waitOn(ctx, nil, time.Minute)
	}
}
