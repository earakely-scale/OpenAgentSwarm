package state

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Rules 6: federation (docs/rules-6/federation.md). A parent creates children by vote, anchors their witnessed
// checkpoints, delegates tasks to them and accepts a delegated task on a proof that the child accepted the task done
// for it. The parent's rules check a child only as a light client does, through internal/fed: signatures, consistency
// proofs and map proofs, never the child's own rules.

// Federation is a rules-6 parent's policy for its children, each field 0 or absent for its default.
type Federation struct {
	// SettleRounds is how long an anchor waits before a citation may use it: the time the child's bridges have to
	// read it and post evidence against it.
	SettleRounds uint64 `json:"settle_rounds,omitempty"`
	// AnchorStandbys is how many of the child's standbys must cosign an anchored checkpoint (1 when absent).
	AnchorStandbys *int `json:"anchor_standbys,omitempty"`
	// PendingAnchors bounds a child's unsettled anchors.
	PendingAnchors int `json:"pending_anchors,omitempty"`
	// MaxChildren bounds the active children.
	MaxChildren int `json:"max_children,omitempty"`
}

// The federation policy's defaults and bounds.
const (
	DefaultSettleRounds   = HourRounds
	DefaultPendingAnchors = 8
	DefaultMaxChildren    = 64
	maxSettleRounds       = WeekRounds
	maxMaxChildren        = 1024
)

func checkFederation(p Policy) error {
	if err := checkFedWindows(p); err != nil {
		return err
	}
	f := p.Federation
	if f == nil {
		return nil
	}
	if f.SettleRounds > maxSettleRounds {
		return fmt.Errorf("federation: settle_rounds is at most %d", maxSettleRounds)
	}
	if f.AnchorStandbys != nil && (*f.AnchorStandbys < 0 || *f.AnchorStandbys > MaxStandbys) {
		return fmt.Errorf("federation: anchor_standbys is 0 to %d", MaxStandbys)
	}
	if f.PendingAnchors < 0 || f.PendingAnchors > 64 {
		return errors.New("federation: pending_anchors is 1 to 64")
	}
	if f.MaxChildren < 0 || f.MaxChildren > maxMaxChildren {
		return fmt.Errorf("federation: max_children is at most %d", maxMaxChildren)
	}
	return nil
}

func (s *State) federation() Federation {
	if s.Policy.Federation != nil {
		return *s.Policy.Federation
	}
	return Federation{}
}

func (s *State) settleRounds() uint64 {
	return orDefault(s.federation().SettleRounds, DefaultSettleRounds)
}

func (s *State) anchorStandbys() int {
	if n := s.federation().AnchorStandbys; n != nil {
		return *n
	}
	return 1
}

func (s *State) pendingAnchors() int {
	if n := s.federation().PendingAnchors; n > 0 {
		return n
	}
	return DefaultPendingAnchors
}

func (s *State) maxChildren() int {
	if n := s.federation().MaxChildren; n > 0 {
		return n
	}
	return DefaultMaxChildren
}

// Child is a child swarm as its parent holds it: the keys its checkpoints are checked under (as its state named them
// at the last anchor, or its genesis before the first), its anchors, and whether evidence of a fork froze it.
type Child struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Status       string `json:"status"` // active, forked or retired
	Proposal     string `json:"proposal"`
	CreatedRound uint64 `json:"created_round"`
	fed.Keys
	// Anchor is the newest anchor; Pending are the anchors not yet settled, oldest first; Settled is the newest anchor
	// a citation may use. Each is replaced, never changed in place.
	Anchor  *ChildAnchor  `json:"anchor,omitempty"`
	Pending []ChildAnchor `json:"pending,omitempty"`
	Settled *ChildAnchor  `json:"settled,omitempty"`
	Fork    *ChildFork    `json:"fork,omitempty"`
}

// ChildAnchor is a child checkpoint the parent anchored: its size, base64 root and state root, its tenure, and the
// parent entry and round that anchored it.
type ChildAnchor struct {
	Size   int64  `json:"size"`
	Root   string `json:"root"`
	State  string `json:"state"`
	Tenure int    `json:"tenure,omitempty"`
	Entry  int64  `json:"entry"`
	Round  uint64 `json:"round"`
}

// ChildFork records the child.fork that froze a child: the smaller checkpoint's size and the entry.
type ChildFork struct {
	Size  int64 `json:"size"`
	Entry int64 `json:"entry"`
}

// TaskOrigin is the parent task a child task is done for.
type TaskOrigin struct {
	Swarm string `json:"swarm"`
	Task  string `json:"task"`
}

// Delegation is a parent task handed to a child.
type Delegation struct {
	Child string `json:"child"`
	Entry int64  `json:"entry"`
	Round uint64 `json:"round"`
}

// Citation is the child result a delegated task was accepted on: the child task and the settled anchor whose state
// held it accepted.
type Citation struct {
	Child string `json:"child"`
	Task  string `json:"task"`
	Size  int64  `json:"size"`
	State string `json:"state"`
	Entry int64  `json:"entry"`
}

var swarmIDRe = regexp.MustCompile(`^oas1[a-z2-7]{52}$`)

// fedWindows are rules 6's change types' windows, policy.set's; a rules-6 genesis may set them in its windows.
var fedWindows = map[string]Window{"child.create": {DayRounds, 3 * DayRounds}, "child.retire": {DayRounds, 3 * DayRounds}}

// withoutFedWindows is a policy whose windows rules 4 checks: under rules 6 those of rules 6's change types are
// checked here and left out, so a rules-5 genesis naming them is still refused as it was.
func withoutFedWindows(p Policy, rules int) Policy {
	if rules < 6 || p.Windows == nil {
		return p
	}
	ws := map[string]Window{}
	for k, w := range p.Windows {
		if _, fed := fedWindows[k]; !fed {
			ws[k] = w
		}
	}
	p.Windows = ws
	return p
}

// checkFedWindows checks a rules-6 genesis's windows of rules 6's change types.
func checkFedWindows(p Policy) error {
	for _, k := range slices.Sorted(maps.Keys(p.Windows)) {
		if _, fed := fedWindows[k]; fed {
			if w := p.Windows[k]; w.Min == 0 || w.Min > w.Max || w.Max > maxWindowRounds {
				return fmt.Errorf("window %q: 1 ≤ min ≤ max ≤ %d rounds", k, maxWindowRounds)
			}
		}
	}
	return nil
}

// setChild replaces a child's record. The map is copied, never changed in place, so the undo log's copy of the
// state's fields keeps the old one.
func (s *State) setChild(c *Child) {
	children := maps.Clone(s.Children)
	if children == nil {
		children = map[string]*Child{}
	}
	children[c.ID] = c
	s.Children = children
}

func (s *State) activeChildren() int {
	n := 0
	for _, c := range s.Children {
		if c.Status == "active" {
			n++
		}
	}
	return n
}

// childGenesis reads a child.create value: the child's signed genesis, which must name this swarm as its parent and
// be founded by one of its voters with the key it votes with, with a witness rule any two of whose quorums share a
// witness and the standbys an anchor needs.
func (s *State) childGenesis(value string) (*Child, error) {
	var v struct {
		Genesis json.RawMessage `json:"genesis"`
	}
	if err := readValue(value, &v); err != nil {
		return nil, fmt.Errorf("a child.create value is {\"genesis\": <the child's genesis>}: %w", err)
	}
	var m proto.Message
	if err := json.Unmarshal(v.Genesis, &m); err != nil {
		return nil, fmt.Errorf("child genesis: %w", err)
	}
	meta, err := proto.Verify(m)
	if err != nil {
		return nil, fmt.Errorf("child genesis: %w", err)
	}
	act, ok := m.Action()
	if !ok || act.Kind != "swarm.genesis" || meta.Swarm != "" || meta.N != 1 {
		return nil, errors.New("child genesis: not a swarm.genesis")
	}
	g, err := DecodeGenesis(act)
	if err != nil {
		return nil, fmt.Errorf("child genesis: %w", err)
	}
	if g.Rules < 6 || g.Parent != s.SwarmID {
		return nil, errors.New("the child's genesis isn't on rules 6 naming this swarm as its parent")
	}
	founder := s.Members[s.Keys[meta.Key]]
	if founder == nil || founder.Key != meta.Key || !s.IsVoter(founder.ID) {
		return nil, errors.New("a child's founder is a voter of its parent, signing with its key here")
	}
	id, _, err := proto.ID(m)
	if err != nil {
		return nil, err
	}
	c := &Child{ID: proto.SwarmIDFromGenesis(id), Name: g.Name, Status: "active"}
	c.HostKey, c.WitnessQuorum = g.HostKey, g.Policy.WitnessQuorum
	for _, w := range g.Policy.Witnesses {
		c.Witnesses = append(c.Witnesses, fed.Witness{Name: w.Name, VKey: w.VKey})
	}
	for _, sb := range g.Policy.Standbys {
		c.Standbys = append(c.Standbys, fed.Standby{Name: sb.Name, Key: sb.Key, VKey: sb.VKey})
	}
	if err := s.checkChildKeys(c.Keys); err != nil {
		return nil, err
	}
	if s.Children[c.ID] != nil {
		return nil, fmt.Errorf("%s is a child already", c.ID)
	}
	if s.activeChildren() >= s.maxChildren() {
		return nil, fmt.Errorf("the swarm has %d active children, its most", s.maxChildren())
	}
	return c, nil
}

// checkChildKeys checks what the parent's federation policy asks of a child's keys.
func (s *State) checkChildKeys(k fed.Keys) error {
	if !k.MajorityQuorum() {
		return errors.New("a child's witness quorum must be more than half its witnesses")
	}
	if len(k.Standbys) < s.anchorStandbys() {
		return fmt.Errorf("a child names at least the %d standbys an anchor needs", s.anchorStandbys())
	}
	return nil
}

// childNamed is the child a change or an action names.
func (s *State) childNamed(id string) (*Child, error) {
	c := s.Children[id]
	if c == nil {
		return nil, fmt.Errorf("no child %q", id)
	}
	return c, nil
}

// checkChange6 checks rules 6's change types, as checkChange4 does the others.
func (s *State) checkChange6(typ, value string) (rule, window, subject string, err error) {
	switch typ {
	case "child.create":
		if _, err := s.childGenesis(value); err != nil {
			return "", "", "", err
		}
	case "child.retire":
		c, err := s.childNamed(value)
		if err != nil {
			return "", "", "", err
		}
		if c.Status == "retired" {
			return "", "", "", fmt.Errorf("%s is retired", value)
		}
	}
	return ruleMargin, typ, "", nil
}

// childLeaf is the precondition leaf a rules-6 change writes: the child's id.
func childLeaf(typ, value string) string {
	if typ == "child.retire" {
		return "child/" + value
	}
	var v struct {
		Genesis json.RawMessage `json:"genesis"`
	}
	_ = json.Unmarshal([]byte(value), &v)
	var m proto.Message
	if json.Unmarshal(v.Genesis, &m) == nil {
		if id, _, err := proto.ID(m); err == nil {
			return "child/" + proto.SwarmIDFromGenesis(id)
		}
	}
	return "child/"
}

func (s *State) childStatus(id string) any {
	if c := s.Children[id]; c != nil {
		return c.Status
	}
	return nil
}

// applyChange6 applies a passed rules-6 change, or says why it conflicts.
func (s *State) applyChange6(p *Proposal) string {
	switch p.Type {
	case "child.create":
		c, err := s.childGenesis(p.Value)
		if err != nil {
			return err.Error()
		}
		c.Proposal, c.CreatedRound = p.ID, s.Round
		s.setChild(c)
	case "child.retire":
		old := s.Children[p.Value]
		if old == nil || old.Status == "retired" {
			return "the child is retired already"
		}
		c := *old
		c.Status, c.Pending = "retired", nil
		s.setChild(&c)
		for _, t := range s.sortedTasks() {
			if t.Status == "delegated" && t.Delegation != nil && t.Delegation.Child == c.ID {
				s.touchTask(t)
				t.Status, t.Delegation = "open", nil
			}
		}
	}
	return ""
}

// childAnchor applies a child.anchor: a child checkpoint, its consistency proof from the last anchor, and its leaves.
func (s *State) childAnchor(index int64, act proto.Action) (string, error) {
	var a struct {
		Child       string     `json:"child"`
		Checkpoint  string     `json:"checkpoint"`
		Consistency []string   `json:"consistency"`
		Leaves      []fed.Leaf `json:"leaves"`
	}
	if err := s.read(act, &a); err != nil {
		return "", err
	}
	old, err := s.childNamed(a.Child)
	if err != nil {
		return "", err
	}
	if old.Status != "active" {
		return "", fmt.Errorf("%s is %s", old.ID, old.Status)
	}
	if len(old.Pending) >= s.pendingAnchors() {
		return "", fmt.Errorf("%s has %d anchors waiting to settle, its most", old.ID, len(old.Pending))
	}
	got, err := fed.CheckAnchor(old.ID, old.Keys, s.anchorStandbys(), []byte(a.Checkpoint), a.Leaves)
	if err != nil {
		return "", err
	}
	if got.Parent != s.SwarmID {
		return "", errors.New("the child's state no longer names this swarm as its parent")
	}
	if err := s.checkChildKeys(got.Keys); err != nil {
		return "", err
	}
	if old.Anchor != nil {
		root, err := tlog.ParseHash(old.Anchor.Root)
		if err != nil {
			return "", err
		}
		if err := fed.Extends(old.Anchor.Size, root, got.Checkpoint, a.Consistency); err != nil {
			return "", err
		}
	}
	cp := got.Checkpoint
	an := ChildAnchor{Size: cp.Size, Root: base64.StdEncoding.EncodeToString(cp.Root[:]), State: got.State,
		Tenure: got.Keys.Tenure, Entry: index, Round: s.Round}
	c := *old
	c.Keys, c.Anchor = got.Keys, &an
	c.Pending = append(slices.Clone(old.Pending), an)
	s.setChild(&c)
	return fmt.Sprintf("anchored %s at size %d", c.ID, cp.Size), nil
}

// childFork applies a child.fork: two checkpoints of the child's recorded tenure that no consistency proof joins. The
// child is frozen: its unsettled anchors are dropped, and nothing is anchored or cited of it until a rebind.
func (s *State) childFork(index int64, act proto.Action) (string, error) {
	var f struct {
		Child       string   `json:"child"`
		A           string   `json:"a"`
		B           string   `json:"b"`
		Consistency []string `json:"consistency"`
	}
	if err := s.read(act, &f); err != nil {
		return "", err
	}
	old, err := s.childNamed(f.Child)
	if err != nil {
		return "", err
	}
	if old.Status != "active" {
		return "", fmt.Errorf("%s is %s", old.ID, old.Status)
	}
	if err := fed.CheckFork(old.ID, old.Keys, []byte(f.A), []byte(f.B), f.Consistency); err != nil {
		return "", err
	}
	size := int64(0)
	for _, n := range []string{f.A, f.B} {
		if t, err := tlog.ParseCheckpointText(noteBody(n)); err == nil && (size == 0 || t.Size < size) {
			size = t.Size
		}
	}
	c := *old
	c.Status, c.Pending, c.Fork = "forked", nil, &ChildFork{Size: size, Entry: index}
	s.setChild(&c)
	return fmt.Sprintf("%s forked at size %d", c.ID, size), nil
}

func noteBody(signed string) string {
	for i := 0; i+1 < len(signed); i++ {
		if signed[i] == '\n' && signed[i+1] == '\n' {
			return signed[:i+1]
		}
	}
	return signed
}

// settleAnchors moves each active child's pending anchors on at a tick: the newest whose window has passed becomes the
// settled one, and it and those before it leave the pending list.
func (s *State) settleAnchors() {
	d := s.settleRounds()
	for _, id := range slices.Sorted(maps.Keys(s.Children)) {
		old := s.Children[id]
		if old.Status != "active" {
			continue
		}
		n := 0
		for n < len(old.Pending) && satAdd(old.Pending[n].Round, d) <= s.Round {
			n++
		}
		if n == 0 {
			continue
		}
		c := *old
		settled := old.Pending[n-1]
		c.Settled = &settled
		c.Pending = slices.Clone(old.Pending[n:])
		if len(c.Pending) == 0 {
			c.Pending = nil
		}
		s.setChild(&c)
	}
}

// nextSettle is the earliest round at which a pending anchor settles, for NextDeadline.
func (s *State) nextSettle() (uint64, bool) {
	best, ok := uint64(0), false
	d := s.settleRounds()
	for _, c := range s.Children {
		if c.Status != "active" || len(c.Pending) == 0 {
			continue
		}
		if r := satAdd(c.Pending[0].Round, d); !ok || r < best {
			best, ok = r, true
		}
	}
	return best, ok
}

// delegateTask applies a task.delegate: a lead hands an open task to an active child.
func (s *State) delegateTask(index int64, mem *Member, act proto.Action) (string, error) {
	var d struct {
		Task  string `json:"task"`
		Child string `json:"child"`
	}
	if err := s.read(act, &d); err != nil {
		return "", err
	}
	if !s.canLead(mem) {
		return d.Task, errors.New("delegating a task needs " + s.earnHint())
	}
	t := s.Tasks[d.Task]
	if t == nil {
		return d.Task, fmt.Errorf("no task %q", d.Task)
	}
	if t.Status != "open" || t.Window != nil {
		return t.ID, fmt.Errorf("task %s is %s; only an open task is delegated", t.ID, t.Status)
	}
	c, err := s.childNamed(d.Child)
	if err != nil {
		return t.ID, err
	}
	if c.Status != "active" {
		return t.ID, fmt.Errorf("%s is %s", c.ID, c.Status)
	}
	s.touchTask(t)
	t.Status, t.Delegation = "delegated", &Delegation{Child: c.ID, Entry: index, Round: s.Round}
	return t.ID, nil
}

// citeTask applies a task.cite: a delegated task is accepted on a proof that its child accepted the task done for it,
// in the state of the child's settled anchor.
func (s *State) citeTask(index int64, act proto.Action) (string, error) {
	var ct struct {
		Task      string   `json:"task"`
		ChildTask string   `json:"child_task"`
		Leaf      fed.Leaf `json:"leaf"`
	}
	if err := s.read(act, &ct); err != nil {
		return "", err
	}
	t := s.Tasks[ct.Task]
	if t == nil {
		return ct.Task, fmt.Errorf("no task %q", ct.Task)
	}
	if t.Status != "delegated" || t.Delegation == nil {
		return t.ID, fmt.Errorf("task %s is %s, not delegated", t.ID, t.Status)
	}
	c := s.Children[t.Delegation.Child]
	if c == nil || c.Status != "active" {
		return t.ID, fmt.Errorf("the child %s isn't active", t.Delegation.Child)
	}
	if c.Settled == nil {
		return t.ID, fmt.Errorf("%s has no settled anchor yet", c.ID)
	}
	if ct.Leaf.Key != "tasks/"+ct.ChildTask || ct.Leaf.Value == nil {
		return t.ID, errors.New("a citation proves the child task's leaf")
	}
	if err := ct.Leaf.Verify(c.Settled.State); err != nil {
		return t.ID, err
	}
	var ctask struct {
		Status string      `json:"status"`
		Origin *TaskOrigin `json:"origin"`
	}
	if err := json.Unmarshal(ct.Leaf.Value, &ctask); err != nil {
		return t.ID, fmt.Errorf("child task: %w", err)
	}
	if ctask.Status != "accepted" {
		return t.ID, fmt.Errorf("the child task is %s, not accepted", ctask.Status)
	}
	if ctask.Origin == nil || *ctask.Origin != (TaskOrigin{Swarm: s.SwarmID, Task: t.ID}) {
		return t.ID, errors.New("the child task wasn't done for this task")
	}
	s.touchTask(t)
	t.Status = "accepted"
	t.Citation = &Citation{Child: c.ID, Task: ct.ChildTask, Size: c.Settled.Size, State: c.Settled.State, Entry: index}
	return t.ID, nil
}

// taskOrigin reads a rules-6 task.create's origin: a parent task, of the swarm the child's genesis named.
func (s *State) taskOrigin(act proto.Action) (*TaskOrigin, error) {
	var o struct {
		Origin *TaskOrigin `json:"origin"`
	}
	if err := s.read(act, &o); err != nil {
		return nil, err
	}
	if o.Origin == nil {
		return nil, nil
	}
	if s.Parent == "" || o.Origin.Swarm != s.Parent {
		return nil, errors.New("a task's origin is a task of the swarm's parent")
	}
	if len(o.Origin.Task) != 12 || o.Origin.Task[:2] != "t-" {
		return nil, errors.New("a task's origin names a task id")
	}
	return o.Origin, nil
}

// AnchorStandbys is how many of a child's standbys must cosign an anchored checkpoint, for bridges that check an
// anchor before sending it.
func (s *State) AnchorStandbys() int { return s.anchorStandbys() }
