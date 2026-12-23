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
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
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
// leaves of tasks; a negative from takes it from how a membership of the parent on this machine holds this swarm
// (anchoredFromLocked). The checkpoint carries the cosignature of every standby the policy names whose latest cosigned
// checkpoint is the same, so that the parent sees the state checked. Standbys cosign a final checkpoint a moment after
// it is final, so when none has cosigned this replica's latest yet, the material is of the newest final checkpoint a
// standby has cosigned, if this replica holds it and it is past from. When the bridge knows how many standby
// cosignatures the parent's anchors need (from that membership, or the parent's policy as its record last proved it)
// and the material would carry fewer, it says so rather than give material the parent refuses.
func (b *Bridge) AnchorMaterial(ctx context.Context, from int64, tasks []string) (*AnchorMaterial, error) {
	b.mu.Lock()
	list := append([]state.Standby(nil), b.st.Policy.Standbys...)
	hostVKey, parent := b.cfg.HostVKey, b.st.Parent
	if b.st.RulesIn() < 6 {
		parent = ""
	}
	need := -1
	if b.parentAnchor != nil && b.parentAnchor.AnchorStandbys != nil {
		need = *b.parentAnchor.AnchorStandbys
	}
	b.mu.Unlock()
	if parent == "" {
		return nil, errors.New("this swarm names no parent")
	}
	var held *ChildHeld
	if from < 0 {
		h, err := b.parentHeld(ctx, parent)
		if err != nil {
			return nil, err
		}
		held, need = h, h.AnchorStandbys
	}
	var copies [][]byte
	var sbKeys []string
	for _, sb := range list {
		sbKeys = append(sbKeys, sb.VKey)
		if _, raw, err := b.fetchStandbyNote(ctx, sb); err == nil && raw != nil {
			copies = append(copies, raw)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.cp == nil {
		return nil, errors.New("this bridge holds no final checkpoint yet")
	}
	if held != nil {
		var err error
		if from, err = b.anchoredFromLocked(held.Child); err != nil {
			return nil, err
		}
	}
	signed, size := fed.MergeLines([]byte(b.cpRaw), copies...), b.cp.Size
	if tlog.Cosigners(signed, sbKeys) == 0 {
		vkeys, quorum := b.st.Policy.WitnessRule()
		var best []byte
		bestSize := int64(0)
		for _, c := range copies {
			cp, err := tlog.ParseCheckpoint(c, hostVKey)
			if err != nil || cp.Size <= from || cp.Size <= bestSize || cp.Size > b.tree.Size() {
				continue
			}
			merged := fed.MergeLines(c, copies...)
			if root, err := b.tree.Root(cp.Size); err != nil || root != cp.Root || tlog.Cosigners(merged, vkeys) < quorum {
				continue
			}
			best, bestSize = merged, cp.Size
		}
		if best != nil {
			signed, size = best, bestSize
		}
	}
	if from > 0 && size <= from {
		return nil, fmt.Errorf("this bridge holds no final checkpoint of this swarm past size %d, the parent's last "+
			"anchor: ask again once the log has grown past it and the witnesses have cosigned that (UNWITNESSED says "+
			"when they don't)", from)
	}
	if n := tlog.Cosigners(signed, sbKeys); n < need {
		return nil, standbysShort(n, need, len(list), from)
	}
	m, err := b.mapAtLocked(size)
	if err != nil {
		return nil, err
	}
	out := &AnchorMaterial{Child: b.cfg.SwarmID, Checkpoint: string(signed)}
	for _, k := range fed.AnchorLeaves {
		out.Leaves = append(out.Leaves, fedLeaf(m.Prove(k)))
	}
	for _, t := range tasks {
		out.Tasks = append(out.Tasks, fedLeaf(m.Prove("tasks/"+t)))
	}
	if from > 0 && from < size {
		p, err := b.tree.ConsistencyProof(size, from)
		if err != nil {
			return nil, err
		}
		out.Consistency = fed.EncodeProof(p)
	}
	return out, nil
}

// standbysShort says why no material this bridge holds can be anchored yet: n standbys cosigned the newest final
// checkpoint past from, the parent's anchors need the cosignatures of need, and the policy names named.
func standbysShort(n, need, named int, from int64) error {
	if named < need {
		names := fmt.Sprintf("only %d standbys", named)
		switch named {
		case 0:
			names = "no standby"
		case 1:
			names = "only one standby"
		}
		return fmt.Errorf("this swarm's policy names %s (each exit spends one), and the parent's anchors need the "+
			"cosignatures of %d: the parent can anchor it again once its voters name more (oas propose-standby <url>)",
			names, need)
	}
	past := ""
	if from > 0 {
		past = fmt.Sprintf(" past size %d, the parent's last anchor,", from)
	}
	who := fmt.Sprintf("only %d of this swarm's standbys have", n)
	switch n {
	case 0:
		who = "no standby of this swarm has"
	case 1:
		who = "only one of this swarm's standbys has"
	}
	return fmt.Errorf("%s cosigned a final checkpoint%s yet, and the parent's anchors need the cosignatures of %d: "+
		"ask again in a moment (a standby cosigns a final checkpoint shortly after it is final; if none does, see "+
		"whether the standbys are up)", who, past, need)
}

// ChildHeld is a child as a replica of its parent holds it, entries past the latest final checkpoint applied, with how
// many of the child's standbys must cosign a checkpoint the parent anchors: what the child's bridge on the same
// machine builds anchor material from (GET /child), fresher than the parent's public record, which trails its
// witnesses.
type ChildHeld struct {
	Child          state.Child `json:"child"`
	AnchorStandbys int         `json:"anchor_standbys"`
}

// ChildHeld is the child id as this replica holds it.
func (b *Bridge) ChildHeld(id string) (*ChildHeld, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	c := b.st.Children[id]
	if c == nil {
		return nil, fmt.Errorf("%s isn't a child of this swarm", id)
	}
	raw, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	out := &ChildHeld{AnchorStandbys: b.st.AnchorStandbys()}
	return out, json.Unmarshal(raw, &out.Child)
}

// KeyMaterial is a swarm's keys as a replica of it holds them: its latest final checkpoint, with the four anchor leaves
// at it, which check under the keys they name (fed.ProvedKeys), and where the replica reads the swarm. A child's
// bridge that can't follow its parent along handovers takes the parent's keys from it (open question 28), from a
// membership of the parent on its machine (GET /keys) or from a parent.set that names the parent anew.
type KeyMaterial struct {
	Checkpoint string     `json:"checkpoint"`
	Leaves     []fed.Leaf `json:"leaves"`
	Hosts      []string   `json:"hosts,omitempty"`
}

// KeyMaterial is this replica's key material of its own swarm, which must be on rules 6.
func (b *Bridge) KeyMaterial() (*KeyMaterial, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.RulesIn() < 6 {
		return nil, errors.New("this swarm isn't on rules 6")
	}
	if b.cp == nil {
		return nil, errors.New("this bridge holds no final checkpoint yet")
	}
	m, err := b.mapAtLocked(b.cp.Size)
	if err != nil {
		return nil, err
	}
	out := &KeyMaterial{Checkpoint: b.cpRaw, Hosts: []string{b.cfg.SwarmURL}}
	for _, k := range fed.AnchorLeaves {
		out.Leaves = append(out.Leaves, fedLeaf(m.Prove(k)))
	}
	for _, h := range parentHosts(out.Leaves[2].Value, b.cfg.SwarmURL) {
		if !slices.Contains(out.Hosts, h) {
			out.Hosts = append(out.Hosts, h)
		}
	}
	return out, nil
}

// keyStart is where key material lets a light client of swarm start: the keys its checkpoint's own leaves name, and
// that checkpoint's tenure and size, past which it walks handovers.
func keyStart(swarm string, m *KeyMaterial) (*ParentAnchor, error) {
	keys, err := fed.ProvedKeys([]byte(m.Checkpoint), m.Leaves)
	if err != nil {
		return nil, err
	}
	got, err := fed.CheckAnchor(swarm, keys, 0, []byte(m.Checkpoint), m.Leaves)
	if err != nil {
		return nil, err
	}
	return &ParentAnchor{Keys: got.Keys, Checked: &ParentPos{Tenure: got.Keys.Tenure, Size: got.Checkpoint.Size}}, nil
}

// parentKeysHeld asks a membership of this swarm's parent on this machine for its key material of the parent.
func (b *Bridge) parentKeysHeld(ctx context.Context, parent string) (*KeyMaterial, error) {
	paths, _ := filepath.Glob(filepath.Join(Home(), "swarms", "*", "*", "config.json"))
	var errs []error
	for _, p := range paths {
		dir := filepath.Dir(p)
		cfg, err := ReadConfig(dir)
		if err != nil || cfg.SwarmID != parent {
			continue
		}
		var m KeyMaterial
		if err := NewClient(dir).Call(ctx, "/keys", nil, &m); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dir, err))
			continue
		}
		return &m, nil
	}
	if len(errs) == 0 {
		return nil, errors.New("no membership of the parent is on this machine")
	}
	return nil, fmt.Errorf("no membership of the parent on this machine answered: %w", errors.Join(errs...))
}

// parentHeld asks a membership of this swarm's parent on this machine how its replica holds this swarm.
func (b *Bridge) parentHeld(ctx context.Context, parent string) (*ChildHeld, error) {
	paths, _ := filepath.Glob(filepath.Join(Home(), "swarms", "*", "*", "config.json"))
	var errs []error
	for _, p := range paths {
		dir := filepath.Dir(p)
		cfg, err := ReadConfig(dir)
		if err != nil || cfg.SwarmID != parent {
			continue
		}
		var held ChildHeld
		if err := NewClient(dir).Call(ctx, "/child?id="+url.QueryEscape(b.cfg.SwarmID), nil, &held); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", dir, err))
			continue
		}
		return &held, nil
	}
	if len(errs) == 0 {
		return nil, errors.New("no membership of the parent is on this machine to read its last anchor of this " +
			"swarm from: name the size of that anchor (0 for none)")
	}
	return nil, fmt.Errorf("no membership of the parent on this machine answered: %w", errors.Join(errs...))
}

// anchoredFromLocked is the size new anchor material extends, given this swarm as its parent holds it: the newest
// anchor, when this replica's log holds it; else, once this swarm has left the anchor's tenure, the settled anchor,
// which an anchor of a later tenure may extend instead (an exit went below the unsettled ones), or none before one
// settled. Call with b.mu held.
func (b *Bridge) anchoredFromLocked(c state.Child) (int64, error) {
	if c.Status != "active" {
		return 0, fmt.Errorf("the parent holds this swarm as %s", c.Status)
	}
	if c.Anchor == nil {
		return 0, nil
	}
	holds := func(a *state.ChildAnchor) bool {
		if a.Size > b.tree.Size() {
			return false
		}
		root, err := b.tree.Root(a.Size)
		return err == nil && base64.StdEncoding.EncodeToString(root[:]) == a.Root
	}
	switch {
	case holds(c.Anchor):
		return c.Anchor.Size, nil
	case b.st.Tenure <= c.Anchor.Tenure && c.Anchor.Size > b.tree.Size():
		return 0, fmt.Errorf("the parent's last anchor of this swarm is at size %d, past the %d entries this replica "+
			"holds: ask again once it has caught up", c.Anchor.Size, b.tree.Size())
	case b.st.Tenure <= c.Anchor.Tenure:
		return 0, fmt.Errorf("this replica's log doesn't hold the parent's last anchor of this swarm, at size %d",
			c.Anchor.Size)
	case c.Settled == nil:
		return 0, nil
	case holds(c.Settled):
		return c.Settled.Size, nil
	}
	return 0, fmt.Errorf("this replica's log holds neither the parent's last anchor of this swarm (size %d) nor its "+
		"settled one (size %d)", c.Anchor.Size, c.Settled.Size)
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
		if b.st.AnchorStandbys() > 0 && namesNoStandby(m.Leaves) {
			return nil, fmt.Errorf("%w; the child's policy names no standby now (each exit spends one), so no anchor "+
				"of it can carry a standby's cosignature until its voters name one (oas propose-standby <url>)", err)
		}
		return nil, err
	}
	if _, err := state.ExtendsAnchor(c, got, m.Consistency); err != nil {
		return nil, err
	}
	return map[string]any{"oas": "child.anchor", "child": c.ID, "checkpoint": m.Checkpoint,
		"consistency": m.Consistency, "leaves": m.Leaves}, nil
}

// namesNoStandby says whether anchor leaves prove a policy that names no standby.
func namesNoStandby(leaves []fed.Leaf) bool {
	for _, l := range leaves {
		if l.Key != "policy" {
			continue
		}
		var p struct {
			Standbys []json.RawMessage `json:"standbys"`
		}
		return json.Unmarshal(l.Value, &p) == nil && len(p.Standbys) == 0
	}
	return false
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
	// Hosts are where the parent's standbys, as its last record named them, serve it once one takes it over: where
	// the bridge looks for the parent when its URL stops answering.
	Hosts []string `json:"hosts,omitempty"`
	// AnchorStandbys is how many of this swarm's standbys must cosign a checkpoint the parent anchors, by the parent's
	// policy as its last record proved it.
	AnchorStandbys *int `json:"anchor_standbys,omitempty"`
	// Checked is the tenure and size of the parent's checkpoint Keys come from: the bridge asks for the parent's
	// handovers after it.
	Checked *ParentPos `json:"checked,omitempty"`
	// Parent is the parent swarm Keys, Hosts and Checked are of. After a parent.set the bridge reads the new parent
	// from its genesis, and keeps Size and Root: no exit goes below an anchor any parent showed it (open question 24).
	Parent string `json:"parent,omitempty"`
	// MovedAt is the replica's size when the bridge found the swarm had left Parent: the old parent can still anchor
	// checkpoints from before that, whose state names it, and the bridge no longer reads it, so Size rises to the
	// first final checkpoint the bridge holds at or past MovedAt, which no exit goes below.
	MovedAt int64 `json:"moved_at,omitempty"`
	// Old is the parent the swarm left by parent.set, which the bridge reads until its record shows the swarm retired:
	// it can still anchor the swarm's checkpoints from before the move (open question 29).
	Old *OldParent `json:"old,omitempty"`
}

// OldParent is what a bridge keeps of the parent its swarm left: where it reads it and the keys it checks it under.
type OldParent struct {
	Parent  string     `json:"parent"`
	URL     string     `json:"url"`
	Keys    fed.Keys   `json:"keys"`
	Checked *ParentPos `json:"checked,omitempty"`
	Hosts   []string   `json:"hosts,omitempty"`
}

// ParentPos is a parent checkpoint's tenure and size.
type ParentPos struct {
	Tenure int   `json:"tenure"`
	Size   int64 `json:"size"`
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

// ReadParent reads this swarm's record in its rules-6 parent, at the parent's swarm URL the config names and at its
// standbys' (as the parent's last record named them), and follows the parent to whichever serves the newest tenure:
// a parent's old host, restarted after its members left it, serves an old record nothing else flags. It checks
// the parent's checkpoint and its own leaves as a light client (fed.CheckAnchor, under the keys it last held, or the
// parent genesis's, which must hash to the parent the state names), so only a host the parent's keys hand over to
// passes, then this swarm's leaf under it, and keeps the newest anchor. An anchor whose root this replica's entries
// don't give raises ANCHOR and isn't kept; a parent no host of which answers for ParentStaleAfter raises PARENT.
func (b *Bridge) ReadParent(ctx context.Context) error {
	defer b.readOldParent(ctx)
	b.mu.Lock()
	parent, rules := b.st.Parent, b.st.RulesIn()
	b.floorPastMoveLocked(parent)
	if b.parentFloor != nil && b.parentFloor.Parent != parent {
		b.parentFloor = nil // the swarm voted to leave the parent whose federation floor it showed
		b.resolve(floorAlarm)
	}
	var held, floor *ParentAnchor
	if b.parentAnchor != nil {
		p := *b.parentAnchor
		held = &p
		if held.Parent != "" && held.Parent != parent {
			// The swarm's vote named another parent: its keys come from that parent's genesis, at the URL the vote
			// named, and only the anchor this bridge saw stays, as the floor of its exits.
			floor, held = &ParentAnchor{Size: p.Size, Root: p.Root, MovedAt: p.MovedAt, Old: p.Old}, nil
		}
	}
	if (held == nil || floor != nil) && parent != "" {
		if hint := b.parentSetURLLocked(parent); hint != "" && hint != b.cfg.ParentURL {
			b.log.Printf("parent: reading the parent the swarm voted for, %s, at %s", parent, hint)
			b.cfg.ParentURL = hint
			WriteConfig(b.Dir, b.cfg)
		}
	}
	url := b.cfg.ParentURL
	b.mu.Unlock()
	if rules < 6 || parent == "" || url == "" {
		return nil
	}
	urls := []string{url}
	if held != nil {
		for _, u := range held.Hosts {
			if !slices.Contains(urls, u) {
				urls = append(urls, u)
			}
		}
	}
	var (
		fl     *host.FederationLeaves
		got    *fed.Checked
		at     string
		source string
		errs   []error
	)
	best := func(g *fed.Checked) [2]int64 {
		_, _, tenure, _ := fed.Origin(g.Checkpoint.Origin)
		return [2]int64{int64(tenure), g.Checkpoint.Size}
	}
	try := func(urls []string, from *ParentAnchor, name string) (unchecked bool) {
		for _, u := range urls {
			l, g, err := b.parentRecordAt(ctx, u, parent, from)
			if err != nil {
				var pu *parentUnchecked
				unchecked = unchecked || errors.As(err, &pu)
				errs = append(errs, fmt.Errorf("%s: %w", u, err))
				continue
			}
			if b2 := best(g); got == nil || b2[0] > best(got)[0] || (b2[0] == best(got)[0] && b2[1] > best(got)[1]) {
				fl, got, at, source = l, g, u, name
			}
		}
		return unchecked
	}
	if try(urls, held, "") {
		// A host of the parent serves a record that neither the keys this bridge holds nor any handover from them
		// check (open question 28): the parent's keys as a membership of it on this machine holds them, or as a
		// parent.set the swarm passed names them, are where the bridge reads it from next.
		for _, s := range b.parentKeySources(ctx, parent) {
			start, err := keyStart(parent, s.m)
			if err != nil {
				errs = append(errs, fmt.Errorf("the parent's keys from %s: %w", s.name, err))
				continue
			}
			more := slices.Clone(urls)
			for _, u := range s.m.Hosts {
				if !slices.Contains(more, u) {
					more = append(more, u)
				}
			}
			try(more, start, s.name)
		}
	}
	if source != "" {
		b.log.Printf("parent: took the parent's keys from %s; its record at %s checks under them", source, at)
	}
	if fl == nil {
		var unchecked *parentUnchecked
		for _, err := range errs {
			if errors.As(err, &unchecked) {
				break
			}
		}
		b.mu.Lock()
		b.parentUnreadLocked(time.Now(), unchecked)
		b.mu.Unlock()
		return errors.Join(errs...)
	}
	witnessed := b.parentWitnessed(ctx, got.Checkpoint.Origin, fl.Leaves[2].Value, got.Keys)
	next := ParentAnchor{Keys: got.Keys, Hosts: parentHosts(fl.Leaves[2].Value, at),
		AnchorStandbys: parentAnchorStandbys(fl.Leaves[2].Value), Checked: &ParentPos{Tenure: got.Keys.Tenure,
			Size: got.Checkpoint.Size}, Parent: parent}
	if held != nil {
		next.Size, next.Root, next.Status, next.MovedAt, next.Old = held.Size, held.Root, held.Status, held.MovedAt,
			held.Old
	} else if floor != nil {
		next.Size, next.Root, next.MovedAt, next.Old = floor.Size, floor.Root, floor.MovedAt, floor.Old
	}
	var c state.Child
	if fl.Child.Value != nil {
		if err := json.Unmarshal(fl.Child.Value, &c); err != nil {
			return err
		}
		next.Status = c.Status
	}
	var fork *fed.Fork
	defer func() { // after the lock is let go: posting goes through another membership's bridge
		if fork != nil {
			b.postFork(ctx, parent, fork)
		}
	}()
	b.mu.Lock()
	defer b.mu.Unlock()
	b.parentUnread = time.Time{}
	if at != b.cfg.ParentURL {
		b.log.Printf("parent: following the parent from %s to %s, which its keys hand it to", b.cfg.ParentURL, at)
		b.cfg.ParentURL = at
		WriteConfig(b.Dir, b.cfg)
	}
	b.checkParentFreshLocked(got.Checkpoint.Size, witnessed, time.Now())
	b.parentFloorLocked(parent, fl.Leaves[2].Value, &c, got.Checkpoint.Size)
	if a := c.Anchor; a != nil && a.Size > next.Size {
		if a.Size <= b.tree.Size() {
			if root, err := b.tree.Root(a.Size); err == nil && base64.StdEncoding.EncodeToString(root[:]) != a.Root {
				msg := fmt.Sprintf("ANCHOR: the parent anchored this swarm's checkpoint of size %d, whose root this "+
					"replica's entries don't give: the host showed the parent another history", a.Size)
				if f := b.forkEvidenceLocked(c, fl.Anchored); f != nil {
					fork = f
					msg += "; the fork evidence is in fork-evidence.json, for a member of the parent to post with " +
						"oas fork, which freezes this swarm in the parent"
				}
				b.alarmFor("anchor", msg)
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

// FederationPolicyWarning names the active children a proposed rules-6 policy.set's federation policy wouldn't anchor:
// those that name fewer standbys than its anchor_standbys. It is a warning, not a rule: the change applies, and their
// anchors are refused until their own policies name more.
func FederationPolicyWarning(st *state.State, typ, value string) string {
	if typ != "policy.set" {
		return ""
	}
	var v struct {
		Federation *state.Federation `json:"federation"`
	}
	if json.Unmarshal([]byte(value), &v) != nil || v.Federation == nil {
		return ""
	}
	need := (&state.State{Policy: state.Policy{Federation: v.Federation}}).AnchorStandbys()
	var short []string
	for _, id := range slices.Sorted(maps.Keys(st.Children)) {
		if c := st.Children[id]; c.Status == "active" && len(c.Standbys) < need {
			short = append(short, fmt.Sprintf("%s (%s, %d)", c.Name, c.ID, len(c.Standbys)))
		}
	}
	if len(short) == 0 {
		return ""
	}
	return fmt.Sprintf("once this applies, anchors need %d standby cosignatures, and these active children name fewer "+
		"standbys, so their anchors are refused until their policies name more: %s", need, strings.Join(short, ", "))
}

// floorPastMoveLocked notes when the swarm has left the parent parent-anchor.json names, and raises the exit floor to
// the first final checkpoint this bridge holds past that point: the old parent can still anchor the swarm's
// checkpoints from before its parent.set, which name it, and this bridge reads it no more. Call with b.mu held.
func (b *Bridge) floorPastMoveLocked(parent string) {
	p := b.parentAnchor
	if p == nil {
		return
	}
	next := *p
	if p.Parent != "" && p.Parent != parent && p.MovedAt == 0 {
		next.MovedAt = max(b.entries.len(), 1)
		next.Old = nil
		if p.Status != "retired" {
			next.Old = &OldParent{Parent: p.Parent, URL: b.cfg.ParentURL, Keys: p.Keys, Checked: p.Checked,
				Hosts: p.Hosts}
		}
	}
	if next.MovedAt > 0 && b.cp != nil && b.cp.Size >= next.MovedAt {
		if b.cp.Size > next.Size {
			next.Size, next.Root = b.cp.Size, base64.StdEncoding.EncodeToString(b.cp.Root[:])
			b.log.Printf("parent: the swarm left %s; no exit goes below %d, past it", p.Parent, next.Size)
		}
		next.MovedAt = 0
	}
	if next.MovedAt == p.MovedAt && next.Size == p.Size && next.Old == p.Old {
		return
	}
	raw, _ := json.Marshal(next)
	if err := durable.WriteFile(filepath.Join(b.Dir, "parent-anchor.json"), raw, 0o600); err != nil {
		b.log.Printf("parent: %v", err)
		return
	}
	b.parentAnchor = &next
}

// readOldParent reads the record of the parent this swarm left until it shows the swarm retired: that parent can still
// anchor the swarm's checkpoints from before the move, whose state names it. An anchor this replica's entries give
// raises the exit floor, as the parent's own would; one they don't raises ANCHOR (open question 29).
func (b *Bridge) readOldParent(ctx context.Context) {
	b.mu.Lock()
	var old *OldParent
	if b.parentAnchor != nil && b.parentAnchor.Old != nil {
		o := *b.parentAnchor.Old
		old = &o
	}
	b.mu.Unlock()
	if old == nil {
		return
	}
	urls := []string{old.URL}
	for _, u := range old.Hosts {
		if !slices.Contains(urls, u) {
			urls = append(urls, u)
		}
	}
	var (
		fl  *host.FederationLeaves
		got *fed.Checked
		at  string
	)
	for _, u := range urls {
		l, g, err := b.parentRecordAt(ctx, u, old.Parent, &ParentAnchor{Keys: old.Keys, Checked: old.Checked})
		if err != nil {
			continue
		}
		if got == nil || g.Keys.Tenure > got.Keys.Tenure || g.Keys.Tenure == got.Keys.Tenure &&
			g.Checkpoint.Size > got.Checkpoint.Size {
			fl, got, at = l, g, u
		}
	}
	if fl == nil {
		return
	}
	var c state.Child
	if fl.Child.Value != nil && json.Unmarshal(fl.Child.Value, &c) != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	p := b.parentAnchor
	if p == nil || p.Old == nil || p.Old.Parent != old.Parent {
		return
	}
	next := *p
	if c.Status == "retired" {
		b.log.Printf("parent: %s, which this swarm left, retired it; no longer read", old.Parent)
		next.Old = nil
	} else {
		o := OldParent{Parent: old.Parent, URL: at, Keys: got.Keys, Hosts: parentHosts(fl.Leaves[2].Value, at),
			Checked: &ParentPos{Tenure: got.Keys.Tenure, Size: got.Checkpoint.Size}}
		next.Old = &o
		if a := c.Anchor; a != nil && a.Size > next.Size {
			root, err := b.tree.Root(min(a.Size, b.tree.Size()))
			switch {
			case a.Size <= b.tree.Size() && err == nil && base64.StdEncoding.EncodeToString(root[:]) != a.Root:
				b.alarmFor("anchor-old", fmt.Sprintf("ANCHOR: %s, the parent this swarm left, anchored its checkpoint "+
					"of size %d, whose root this replica's entries don't give, and can still settle and cite it: its "+
					"voters retire this swarm there", old.Parent, a.Size))
			default:
				next.Size, next.Root = a.Size, a.Root
			}
		}
	}
	raw, _ := json.Marshal(next)
	if err := durable.WriteFile(filepath.Join(b.Dir, "parent-anchor.json"), raw, 0o600); err != nil {
		b.log.Printf("parent: %v", err)
		return
	}
	b.parentAnchor = &next
}

// parentSetURLLocked is the parent_url the newest applied parent.set naming parent gave, if any. Call with b.mu held.
func (b *Bridge) parentSetURLLocked(parent string) string {
	var best *state.Proposal
	for _, p := range b.st.Proposals {
		if p.Type == "parent.set" && p.Status == "applied" && (best == nil || p.DecidedAt > best.DecidedAt) {
			best = p
		}
	}
	if best == nil {
		return ""
	}
	var v struct {
		Parent    string `json:"parent"`
		ParentURL string `json:"parent_url"`
	}
	if json.Unmarshal([]byte(best.Value), &v) != nil || v.Parent != parent {
		return ""
	}
	return v.ParentURL
}

// parentSetWarning is what a voter's bridge says of a parent.set that names its parent's keys with a checkpoint of it
// (open question 28): the swarm's bridges will take the parent's keys from it, so it compares them with the keys its
// own replica of the parent holds, when a membership of the parent is on this machine, and says when they differ or
// when it has none to compare them with. "" for any other proposal, or one the rules refuse.
func (b *Bridge) parentSetWarning(ctx context.Context, typ, value string) string {
	if typ != "parent.set" {
		return ""
	}
	var v struct {
		Parent     string     `json:"parent"`
		Checkpoint string     `json:"checkpoint"`
		Leaves     []fed.Leaf `json:"leaves"`
	}
	if json.Unmarshal([]byte(value), &v) != nil || v.Parent == "" || v.Checkpoint == "" {
		return ""
	}
	named, err := keyStart(v.Parent, &KeyMaterial{Checkpoint: v.Checkpoint, Leaves: v.Leaves})
	if err != nil {
		return ""
	}
	m, err := b.parentKeysHeld(ctx, v.Parent)
	if err != nil {
		return "this swarm's bridges will take the parent's keys from the checkpoint this parent.set names, and no " +
			"membership of the parent on this machine can say whether they are its keys (" + err.Error() + "): check " +
			"them against your own replica of the parent before voting yes"
	}
	held, err := keyStart(v.Parent, m)
	if err != nil {
		return "the parent's keys as your membership of it holds them don't check (" + err.Error() + "): check the " +
			"parent.set's against your own replica of the parent before voting yes"
	}
	if !named.Keys.Same(held.Keys) {
		return fmt.Sprintf("the parent's keys this parent.set names (tenure %d, at size %d) aren't those your membership "+
			"of the parent holds (tenure %d, at size %d): this swarm's bridges will take the parent's keys from it, so "+
			"vote yes only once you know why they differ", named.Checked.Tenure, named.Checked.Size, held.Checked.Tenure,
			held.Checked.Size)
	}
	return ""
}

// keySource is key material of the parent and where it came from.
type keySource struct {
	name string
	m    *KeyMaterial
}

// parentKeySources is the parent's key material a bridge can start from when no handover leads from the keys it holds
// (open question 28): a membership of the parent on this machine, whose replica replayed it from its genesis, then the
// newest applied parent.set naming the parent that carries a checkpoint of it and its leaves.
func (b *Bridge) parentKeySources(ctx context.Context, parent string) []keySource {
	var out []keySource
	if m, err := b.parentKeysHeld(ctx, parent); err == nil {
		out = append(out, keySource{"a membership of the parent on this machine", m})
	}
	b.mu.Lock()
	m, id := b.parentSetKeysLocked(parent)
	b.mu.Unlock()
	if m != nil {
		out = append(out, keySource{"the swarm's parent.set " + id, m})
	}
	return out
}

// parentSetKeysLocked is the key material the newest applied parent.set gave, when it names parent and carries a
// checkpoint of it, with the proposal's id. Call with b.mu held.
func (b *Bridge) parentSetKeysLocked(parent string) (*KeyMaterial, string) {
	var best *state.Proposal
	for _, p := range b.st.Proposals {
		if p.Type == "parent.set" && p.Status == "applied" && (best == nil || p.DecidedAt > best.DecidedAt) {
			best = p
		}
	}
	if best == nil {
		return nil, ""
	}
	var v struct {
		Parent     string     `json:"parent"`
		ParentURL  string     `json:"parent_url"`
		Checkpoint string     `json:"checkpoint"`
		Leaves     []fed.Leaf `json:"leaves"`
	}
	if json.Unmarshal([]byte(best.Value), &v) != nil || v.Parent != parent || v.Checkpoint == "" {
		return nil, ""
	}
	m := &KeyMaterial{Checkpoint: v.Checkpoint, Leaves: v.Leaves}
	if v.ParentURL != "" {
		m.Hosts = []string{v.ParentURL}
	}
	return m, state.ShortID("p-", best.ID)
}

// forkEvidenceLocked makes fork evidence of an anchored checkpoint this replica's history contradicts and its latest
// final checkpoint, of the same tenure and at least as large, and keeps it in fork-evidence.json; nil when it can't
// yet (the replica's final checkpoint is below the anchor, or of another tenure). Call with b.mu held.
func (b *Bridge) forkEvidenceLocked(c state.Child, anchored string) *fed.Fork {
	if b.cp == nil || anchored == "" {
		return nil
	}
	f, err := fed.BuildFork(b.cfg.SwarmID, c.Keys, []byte(anchored), []byte(b.cpRaw), b.tree.Reader())
	if err != nil {
		b.log.Printf("parent: no fork evidence of the anchor yet: %v", err)
		return nil
	}
	raw, _ := json.MarshalIndent(f, "", "  ")
	if err := durable.WriteFile(filepath.Join(b.Dir, "fork-evidence.json"), raw, 0o600); err != nil {
		b.log.Printf("parent: fork evidence: %v", err)
	}
	return f
}

// postFork posts fork evidence through a membership of the parent on this machine, if there is one; otherwise it
// waits in fork-evidence.json for a parent member to post it.
func (b *Bridge) postFork(ctx context.Context, parent string, f *fed.Fork) {
	paths, _ := filepath.Glob(filepath.Join(Home(), "swarms", "*", "*", "config.json"))
	for _, p := range paths {
		dir := filepath.Dir(p)
		cfg, err := ReadConfig(dir)
		if err != nil || cfg.SwarmID != parent {
			continue
		}
		var res Result
		if err := NewClient(dir).Call(ctx, "/fork", f, &res); err != nil {
			b.log.Printf("parent: posting the fork evidence as %s in the parent: %v", cfg.Agent, err)
			continue
		}
		b.log.Printf("parent: posted the fork evidence as %s in the parent (%s)", cfg.Agent, res.ID)
		return
	}
}

// parentRecordAt reads and checks the parent's record of this swarm at a parent swarm URL. It asks for the parent's
// handovers after the checkpoint its keys come from and walks them, each checked under the keys before it, so it
// follows the parent past key changes no record it read showed: a witness set the parent replaced, or a standby its
// policy added that then took it over.
func (b *Bridge) parentRecordAt(ctx context.Context, url, parent string, held *ParentAnchor) (*host.FederationLeaves,
	*fed.Checked, error) {
	from, q := ParentPos{}, ""
	switch {
	case held == nil:
		q = "?since=0.0"
	case held.Checked != nil:
		from = *held.Checked
		q = fmt.Sprintf("?since=%d.%d", from.Tenure, from.Size)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(url, "/")+"/federation/"+
		b.cfg.SwarmID+q, nil)
	if err != nil {
		return nil, nil, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, nil, fmt.Errorf("the parent answered %s: %s", resp.Status, bytes.TrimSpace(msg))
	}
	var fl host.FederationLeaves
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&fl); err != nil {
		return nil, nil, err
	}
	keys := fed.Keys{}
	if held != nil {
		keys = held.Keys
	} else if keys, err = parentGenesisKeys(fl.Genesis, parent); err != nil {
		return nil, nil, err
	}
	at := from
	for _, h := range fl.Handovers {
		g, err := fed.CheckAnchor(parent, keys, 0, []byte(h.Checkpoint), h.Leaves)
		if err != nil {
			return nil, nil, &parentUnchecked{fmt.Errorf("the parent's handover at entry %d: %w", h.Entry, err)}
		}
		if g.Keys.Tenure < at.Tenure || g.Keys.Tenure == at.Tenure && g.Checkpoint.Size <= at.Size {
			return nil, nil, &parentUnchecked{fmt.Errorf("the parent's handover at entry %d is at tenure %d, size "+
				"%d, not past tenure %d, size %d", h.Entry, g.Keys.Tenure, g.Checkpoint.Size, at.Tenure, at.Size)}
		}
		keys, at = g.Keys, ParentPos{Tenure: g.Keys.Tenure, Size: g.Checkpoint.Size}
	}
	got, err := fed.CheckAnchor(parent, keys, 0, []byte(fl.Checkpoint), fl.Leaves)
	if err != nil {
		return nil, nil, &parentUnchecked{fmt.Errorf("the parent's checkpoint: %w", err)}
	}
	if fl.Child.Key != "children/"+b.cfg.SwarmID {
		return nil, nil, errors.New("the parent proved another leaf than this swarm's")
	}
	if err := fl.Child.Verify(got.State); err != nil {
		return nil, nil, err
	}
	return &fl, got, nil
}

// parentHosts is where the standbys a parent's policy leaf names serve the parent, at url's swarm handle.
func parentHosts(policy json.RawMessage, url string) []string {
	i := strings.LastIndex(url, "/s/")
	if i < 0 {
		return nil
	}
	handle := url[i+len("/s/"):]
	var p struct {
		Standbys []struct {
			URL string `json:"url"`
		} `json:"standbys"`
	}
	if json.Unmarshal(policy, &p) != nil {
		return nil
	}
	var hosts []string
	for _, sb := range p.Standbys {
		if sb.URL != "" {
			hosts = append(hosts, strings.TrimSuffix(sb.URL, "/")+"/s/"+handle)
		}
	}
	return hosts
}

// parentAnchorStandbys is how many standby cosignatures a parent's anchors need, by its policy leaf; nil for a leaf
// that isn't a policy.
func parentAnchorStandbys(policy json.RawMessage) *int {
	var p state.Policy
	if json.Unmarshal(policy, &p) != nil {
		return nil
	}
	n := (&state.State{Policy: p}).AnchorStandbys()
	return &n
}

// parentUnchecked is a record a parent's host served that doesn't check under the keys this bridge holds: what keeps a
// bridge from following a parent whose keys changed with no handover it can walk (open question 28).
type parentUnchecked struct{ err error }

func (e *parentUnchecked) Error() string { return e.err.Error() }
func (e *parentUnchecked) Unwrap() error { return e.err }

// parentUnreadLocked raises PARENT once no host of the parent has served this swarm's record for longer than
// ParentStaleAfter: the parent's anchors of this swarm, and the exits they bar, go unseen. When a host served one
// that didn't check, it says so and why. Call with b.mu held.
func (b *Bridge) parentUnreadLocked(now time.Time, unchecked *parentUnchecked) {
	if b.parentUnread.IsZero() {
		b.parentUnread = now
		return
	}
	if now.Sub(b.parentUnread) <= parentStaleAfter() {
		return
	}
	msg := fmt.Sprintf("PARENT: no host of the parent has served this swarm's record for over %s, at %s or its "+
		"standbys: the parent's anchors of this swarm go unseen", parentStaleAfter(), b.cfg.ParentURL)
	if unchecked != nil {
		msg = fmt.Sprintf("PARENT: the parent's hosts have served no record of this swarm for over %s that checks "+
			"under the parent's keys this bridge holds, and no handover leads from them (%v): the parent's anchors "+
			"of this swarm go unseen", parentStaleAfter(), unchecked.err)
	}
	b.alarmFor("parent", msg)
}

// ParentStaleAfter is how long the parent's record of this swarm may trail the newest checkpoint its witnesses cosigned
// before a child's bridge raises PARENT: a host keeps state maps of its latest checkpoints only, and the newest the
// witnesses cosigned lags a little, but one that serves an old record for long may be hiding anchors that settle unseen.
const ParentStaleAfter = 5 * time.Minute

// parentStaleAfter is ParentStaleAfter as this build paces it (proto.Paced): shorter in a fast-clock soak, whose
// settle windows are as many rounds.
func parentStaleAfter() time.Duration { return proto.Paced(ParentStaleAfter) }

// ParentPollEvery is how often a child's bridge reads its parent's record of the swarm: well inside the shortest
// settle window, 100 rounds.
const ParentPollEvery = time.Minute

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
	case now.Sub(b.parentBehind.since) > parentStaleAfter():
		b.alarmFor("parent", fmt.Sprintf("PARENT: the parent's host serves this swarm's record at size %d, and its "+
			"witnesses cosigned size %d over %s ago: it may be hiding anchors, which settle unseen", record,
			b.parentBehind.target, parentStaleAfter()))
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

// parentLoop reads the parent's record of this swarm every ParentPollEvery (paced), when the config names the parent:
// well inside the window an anchor waits to settle, at about 10 KB a read.
func (b *Bridge) parentLoop(ctx context.Context) {
	for ctx.Err() == nil {
		if err := b.ReadParent(ctx); err != nil && ctx.Err() == nil {
			b.log.Printf("parent: %v", err)
		}
		b.waitOn(ctx, nil, proto.Paced(ParentPollEvery))
	}
}
