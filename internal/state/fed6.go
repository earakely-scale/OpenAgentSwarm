package state

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/gowebpki/jcs"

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
	// Floor is rules 7's federation floor (fedfloor7.go), which only a governance.set sets.
	Floor *FedFloor `json:"floor,omitempty"`
}

// federation6 is the federation policy as a genesis and a policy.set write it: without the floor, which only rules
// 7's governance.set sets, so that a key naming it, in any case, is refused as reserved (checkReservedFederation).
type federation6 struct {
	SettleRounds   uint64 `json:"settle_rounds,omitempty"`
	AnchorStandbys *int   `json:"anchor_standbys,omitempty"`
	PendingAnchors int    `json:"pending_anchors,omitempty"`
	MaxChildren    int    `json:"max_children,omitempty"`
}

// full is f as the policy holds it; nil for none.
func (f *federation6) full() *Federation {
	if f == nil {
		return nil
	}
	return &Federation{SettleRounds: f.SettleRounds, AnchorStandbys: f.AnchorStandbys, PendingAnchors: f.PendingAnchors,
		MaxChildren: f.MaxChildren}
}

// The federation policy's defaults and bounds.
const (
	DefaultSettleRounds   = HourRounds
	DefaultPendingAnchors = 8
	DefaultMaxChildren    = 64
	maxSettleRounds       = WeekRounds
	maxMaxChildren        = 1024
	// MinSettleRounds floors a set settle_rounds: five minutes, five reads of a child's bridge (open question 22).
	MinSettleRounds = 100
)

// reservedFederation are the names rules 6 keeps out of policy.federation for a later rules version: floor, the least
// governance a parent will ask of a child it cites. Rules 6 neither reads nor sets them, so a rules-6 genesis or
// policy.set that names one, in any case, is refused rather than taken for a floor nothing enforces. Rules 7 reads the
// floor and still refuses it there: only a governance.set, its people's, sets it.
var reservedFederation = []string{"floor"}

// checkReservedFederation refuses a policy object, as JSON text, whose federation names a reserved field. Text it
// can't read as an object of objects is left to the policy's own reading.
func checkReservedFederation(policy []byte, rules int) error {
	var p map[string]json.RawMessage
	var f map[string]json.RawMessage
	if json.Unmarshal(policy, &p) != nil || json.Unmarshal(p["federation"], &f) != nil {
		return nil
	}
	for _, k := range slices.Sorted(maps.Keys(f)) {
		for _, r := range reservedFederation {
			if strings.EqualFold(k, r) && rules >= 7 {
				return fmt.Errorf("federation: %q is set only by a governance.set, a constitutional change", k)
			}
			if strings.EqualFold(k, r) {
				return fmt.Errorf("federation: %q is reserved for a later rules version, and rules 6 sets no %s", k, r)
			}
		}
	}
	return nil
}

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
	if f.SettleRounds != 0 && f.SettleRounds < MinSettleRounds {
		return fmt.Errorf("federation: settle_rounds is at least %d", MinSettleRounds)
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
	// Governance is what rules 7's federation floor reads of the child's policy at its newest anchor (fedfloor7.go).
	Governance *ChildGovernance `json:"governance,omitempty"`
	// Clock is what rules 8 keeps of its ends (ends8.go).
	Clock *EndClock `json:"clock,omitempty"`
}

// ChildAnchor is a child checkpoint the parent anchored: its size, base64 root and state root, its tenure, the parent
// entry and round that anchored it, and the round it settles at, fixed when it is posted: a later policy.set of
// settle_rounds doesn't shorten the window the child's bridges were given (open question 22).
type ChildAnchor struct {
	Size    int64  `json:"size"`
	Root    string `json:"root"`
	State   string `json:"state"`
	Tenure  int    `json:"tenure,omitempty"`
	Entry   int64  `json:"entry"`
	Round   uint64 `json:"round"`
	Settles uint64 `json:"settles"`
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
var fedWindows = map[string]Window{"child.create": {DayRounds, 3 * DayRounds}, "child.retire": {DayRounds, 3 * DayRounds},
	"child.rebind": {DayRounds, 3 * DayRounds}, "child.adopt": {DayRounds, 3 * DayRounds}}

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

// genesisMessage reads a child genesis as its log will read its first entry: in its canonical form (JCS), so no
// object in it repeats a key, and exactly (exactMessage).
func genesisMessage(raw json.RawMessage) (proto.Message, error) {
	if len(raw) == 0 {
		return proto.Message{}, errors.New("a child.create value is {\"genesis\": <the child's genesis>}")
	}
	c, err := jcs.Transform(raw)
	if err != nil {
		return proto.Message{}, errors.New("child genesis: it has no canonical form: an object in it repeats a key, " +
			"or a number is out of range")
	}
	m, err := exactMessage(c)
	if err != nil {
		return m, fmt.Errorf("child genesis: %w", err)
	}
	return m, nil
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
	m, err := genesisMessage(v.Genesis)
	if err != nil {
		return nil, err
	}
	meta, err := proto.Verify(m)
	if err != nil {
		return nil, fmt.Errorf("child genesis: %w", err)
	}
	act, ok := m.Action()
	if !ok || act.Kind != "swarm.genesis" || meta.Swarm != "" || meta.N != 1 {
		return nil, errors.New("child genesis: not a swarm.genesis")
	}
	var r struct {
		Rules int `json:"rules"`
	}
	var g Genesis
	if err := readAction(act, &r); err != nil {
		return nil, fmt.Errorf("child genesis: %w", err)
	}
	if r.Rules >= 6 {
		if g, err = decodeGenesis6(act); err != nil {
			return nil, fmt.Errorf("child genesis: %w", err)
		}
	}
	if g.Rules < 6 || g.Parent != s.SwarmID {
		return nil, errors.New("the child's genesis isn't on rules 6 naming this swarm as its parent")
	}
	if len(s.Policy.Witnesses) == 0 {
		return nil, errors.New("a parent names witnesses before it creates a child: the child's bridges follow it by " +
			"the checkpoints its witnesses cosign, and without them can't keep the child's exits from dropping what " +
			"it anchored")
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
	case "child.rebind":
		if _, err := s.childRebind(value, 0); err != nil {
			return "", "", "", err
		}
	case "child.adopt":
		if _, err := s.childAdopt(value, 0); err != nil {
			return "", "", "", err
		}
	case "parent.set":
		if _, err := s.parentSet(value); err != nil {
			return "", "", "", err
		}
		if s.RulesIn() >= 7 {
			// Rules 7's federation floor: a child leaves its parent's floor only by its people.
			return rulePeople, typ, "", nil
		}
		return ruleMargin, "policy.set", "", nil
	}
	return ruleMargin, typ, "", nil
}

// parentSetValue is a parent.set's value: the swarm's new parent ("" for none) and where its members find it, a hint
// like a genesis's parent_url, which the state doesn't keep; and, optionally, a witnessed checkpoint of the parent with
// its four anchor leaves, from which the swarm's bridges take the parent's keys when no handover leads them there (open
// question 28), which the state doesn't keep either.
type parentSetValue struct {
	Parent     *string    `json:"parent"`
	ParentURL  string     `json:"parent_url,omitempty"`
	Checkpoint string     `json:"checkpoint,omitempty"`
	Leaves     []fed.Leaf `json:"leaves,omitempty"`
}

// parentSet reads a parent.set: the child's own two-thirds vote naming its parent, or none to leave its federation.
// A checkpoint of the parent it carries checks under the keys its own leaves name, as a child.adopt's does.
func (s *State) parentSet(value string) (parentSetValue, error) {
	var v parentSetValue
	if err := readValue(value, &v); err != nil {
		return v, fmt.Errorf("a parent.set value is {\"parent\", \"parent_url\", \"checkpoint\", \"leaves\"}: %w", err)
	}
	if v.Parent == nil {
		return v, errors.New("a parent.set names the parent, \"\" for none")
	}
	if *v.Parent != "" && !swarmIDRe.MatchString(*v.Parent) {
		return v, fmt.Errorf("parent %q isn't a swarm id", *v.Parent)
	}
	if *v.Parent == s.SwarmID {
		return v, errors.New("a swarm isn't its own parent")
	}
	if v.ParentURL != "" {
		u, err := url.Parse(v.ParentURL)
		if *v.Parent == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			return v, fmt.Errorf("parent_url %q isn't the http(s) URL of a parent the value names", v.ParentURL)
		}
	}
	if v.Checkpoint != "" || len(v.Leaves) > 0 {
		if *v.Parent == "" {
			return v, errors.New("a parent.set names a checkpoint of the parent it names, and this one names none")
		}
		keys, err := fed.ProvedKeys([]byte(v.Checkpoint), v.Leaves)
		if err != nil {
			return v, fmt.Errorf("the parent's leaves: %w", err)
		}
		if _, err := fed.CheckAnchor(*v.Parent, keys, 0, []byte(v.Checkpoint), v.Leaves); err != nil {
			return v, fmt.Errorf("the parent's checkpoint: %w", err)
		}
	}
	return v, nil
}

// adoptValue is a child.adopt's value: the child's id and name, and a witnessed checkpoint of it with its four anchor
// leaves, as anchor material gives them.
type adoptValue struct {
	Child      string     `json:"child"`
	Name       string     `json:"name"`
	Checkpoint string     `json:"checkpoint"`
	Leaves     []fed.Leaf `json:"leaves"`
}

// childAdopt reads a child.adopt and returns the child it makes: a live swarm whose own vote named this swarm its
// parent (the proved parent leaf), checked as a rebind's checkpoint is, under the keys its own leaves name, the
// parent's voters vouching for them as for a genesis. The checkpoint is its first anchor, pending like any other
// (open question 26). It takes only an id the parent holds no record of (25), never the parent's own parent (27).
func (s *State) childAdopt(value string, entry int64) (*Child, error) {
	var v adoptValue
	if err := readValue(value, &v); err != nil {
		return nil, fmt.Errorf("a child.adopt value is {\"child\", \"name\", \"checkpoint\", \"leaves\"}: %w", err)
	}
	if !swarmIDRe.MatchString(v.Child) || v.Child == s.SwarmID {
		return nil, fmt.Errorf("child %q isn't another swarm's id", v.Child)
	}
	if v.Name == "" || len(v.Name) > 100 {
		return nil, errors.New("a child.adopt names the child, in at most 100 bytes")
	}
	if v.Child == s.Parent {
		return nil, errors.New("a swarm doesn't adopt its own parent")
	}
	if c := s.Children[v.Child]; c != nil {
		return nil, fmt.Errorf("%s is a child already (%s); a retired one comes back by child.rebind", c.ID, c.Status)
	}
	if len(s.Policy.Witnesses) == 0 {
		return nil, errors.New("a parent names witnesses before it adopts a child: the child's bridges follow it by " +
			"the checkpoints its witnesses cosign")
	}
	keys, err := fed.ProvedKeys([]byte(v.Checkpoint), v.Leaves)
	if err != nil {
		return nil, err
	}
	got, err := fed.CheckAnchor(v.Child, keys, s.anchorStandbys(), []byte(v.Checkpoint), v.Leaves)
	if err != nil {
		return nil, err
	}
	if got.Parent != s.SwarmID {
		return nil, errors.New("the swarm's state doesn't name this swarm as its parent: it passes parent.set first")
	}
	if err := s.checkChildKeys(got.Keys); err != nil {
		return nil, err
	}
	if s.activeChildren() >= s.maxChildren() {
		return nil, fmt.Errorf("the swarm has %d active children, its most", s.maxChildren())
	}
	cp := got.Checkpoint
	an := ChildAnchor{Size: cp.Size, Root: base64.StdEncoding.EncodeToString(cp.Root[:]), State: got.State,
		Tenure: got.Keys.Tenure, Entry: entry, Round: s.Round, Settles: satAdd(s.Round, s.settleRounds())}
	c := &Child{ID: v.Child, Name: v.Name, Status: "active", Keys: got.Keys, Anchor: &an, Pending: []ChildAnchor{an}}
	s.recordGovernance(c, v.Leaves)
	return c, nil
}

// rebindValue is a child.rebind's value: a checkpoint of the child, its consistency proof from the child's settled
// anchor, and the leaves an anchor proves.
type rebindValue struct {
	Child       string     `json:"child"`
	Checkpoint  string     `json:"checkpoint"`
	Consistency []string   `json:"consistency"`
	Leaves      []fed.Leaf `json:"leaves"`
}

// childRebind reads a child.rebind and returns the child it makes: the voters name a checkpoint of a child that isn't
// retired, which is checked as an anchor under the keys its own leaves name (the vote is the trust, as for a genesis)
// and must extend the child's settled anchor, so that nothing cited is dropped. The child is active again with those
// keys, its fork forgotten, and the checkpoint its anchor and its settled one, entry the entry that passed the vote.
func (s *State) childRebind(value string, entry int64) (*Child, error) {
	var v rebindValue
	if err := readValue(value, &v); err != nil {
		return nil, fmt.Errorf("a child.rebind value is {\"child\", \"checkpoint\", \"consistency\", \"leaves\"}: %w", err)
	}
	old, err := s.childNamed(v.Child)
	if err != nil {
		return nil, err
	}
	if old.Status == "retired" && s.activeChildren() >= s.maxChildren() {
		// A retired child comes back by a rebind (open question 25), as one more active child.
		return nil, fmt.Errorf("the swarm has %d active children, its most", s.maxChildren())
	}
	keys, err := fed.ProvedKeys([]byte(v.Checkpoint), v.Leaves)
	if err != nil {
		return nil, err
	}
	got, err := fed.CheckAnchor(old.ID, keys, s.anchorStandbys(), []byte(v.Checkpoint), v.Leaves)
	if err != nil {
		return nil, err
	}
	if got.Parent != s.SwarmID {
		return nil, errors.New("the child's state no longer names this swarm as its parent")
	}
	if err := s.checkChildKeys(got.Keys); err != nil {
		return nil, err
	}
	cp := got.Checkpoint
	root := base64.StdEncoding.EncodeToString(cp.Root[:])
	if st := old.Settled; st != nil && !(st.Size == cp.Size && st.Root == root) {
		r, err := tlog.ParseHash(st.Root)
		if err != nil {
			return nil, err
		}
		if err := fed.Extends(st.Size, r, cp, v.Consistency); err != nil {
			return nil, fmt.Errorf("a rebind keeps the settled anchor: %w", err)
		}
	}
	an := ChildAnchor{Size: cp.Size, Root: root, State: got.State, Tenure: got.Keys.Tenure, Entry: entry, Round: s.Round,
		Settles: s.Round}
	c := *old
	c.Status, c.Fork, c.Pending, c.Keys, c.Anchor, c.Settled = "active", nil, nil, got.Keys, &an, &an
	s.recordGovernance(&c, v.Leaves)
	return &c, nil
}

// childLeaf is the precondition leaf a rules-6 change writes: the child's id.
func childLeaf(typ, value string) string {
	if typ == "child.retire" {
		return "child/" + value
	}
	if typ == "parent.set" {
		return "parent"
	}
	if typ == "child.rebind" || typ == "child.adopt" {
		var v struct {
			Child string `json:"child"`
		}
		_ = json.Unmarshal([]byte(value), &v)
		return "child/" + v.Child
	}
	var v struct {
		Genesis json.RawMessage `json:"genesis"`
	}
	_ = json.Unmarshal([]byte(value), &v)
	if m, err := genesisMessage(v.Genesis); err == nil {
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
	case "child.rebind":
		c, err := s.childRebind(p.Value, p.DecidedAt)
		if err != nil {
			return err.Error()
		}
		s.setChild(c)
	case "child.adopt":
		c, err := s.childAdopt(p.Value, p.DecidedAt)
		if err != nil {
			return err.Error()
		}
		c.Proposal, c.CreatedRound = p.ID, s.Round
		s.setChild(c)
	case "parent.set":
		v, err := s.parentSet(p.Value)
		if err != nil {
			return err.Error()
		}
		s.Parent = *v.Parent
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
	overtakes, err := extendsAnchor(old, got, a.Consistency)
	if err != nil {
		return "", err
	}
	cp := got.Checkpoint
	an := ChildAnchor{Size: cp.Size, Root: base64.StdEncoding.EncodeToString(cp.Root[:]), State: got.State,
		Tenure: got.Keys.Tenure, Entry: index, Round: s.Round, Settles: satAdd(s.Round, s.settleRounds())}
	c := *old
	c.Keys, c.Anchor = got.Keys, &an
	c.Pending = append(slices.Clone(old.Pending), an)
	if overtakes {
		c.Pending = []ChildAnchor{an}
	}
	s.recordGovernance(&c, a.Leaves)
	s.setChild(&c)
	return fmt.Sprintf("anchored %s at size %d", c.ID, cp.Size), nil
}

// extendsAnchor checks an anchor's consistency proof from the child's last anchor, or, for a checkpoint of a later
// tenure than the last anchor's, from its settled anchor (from nothing, before one settles). The second is an exit
// that took the child below anchors that hadn't settled: no child bridge saw them, or it would have refused to sign
// such an exit, and nothing was cited from them, so the new tenure's anchor overtakes them and they are dropped
// (overtakes). Without it the dropped anchors would settle within the hour, long before a vote could rebind the child.
func extendsAnchor(c *Child, got *fed.Checked, proof []string) (overtakes bool, err error) {
	if c.Anchor == nil {
		return false, nil
	}
	root, err := tlog.ParseHash(c.Anchor.Root)
	if err != nil {
		return false, err
	}
	err = fed.Extends(c.Anchor.Size, root, got.Checkpoint, proof)
	if err == nil || got.Keys.Tenure <= c.Anchor.Tenure {
		return false, err
	}
	if c.Settled == nil {
		return true, nil
	}
	sroot, serr := tlog.ParseHash(c.Settled.Root)
	if serr != nil {
		return false, serr
	}
	if serr := fed.Extends(c.Settled.Size, sroot, got.Checkpoint, proof); serr != nil {
		return false, fmt.Errorf("a checkpoint of a later tenure that doesn't extend the last anchor must extend the "+
			"settled one: %w", serr)
	}
	return true, nil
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
	for _, id := range slices.Sorted(maps.Keys(s.Children)) {
		old := s.Children[id]
		if old.Status != "active" {
			continue
		}
		n := 0
		for n < len(old.Pending) && s.reached(old.Pending[n].Settles) {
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
	for _, c := range s.Children {
		if c.Status != "active" || len(c.Pending) == 0 {
			continue
		}
		if r := c.Pending[0].Settles; !ok || r < best {
			best, ok = r, true
		}
	}
	return best, ok
}

// delegateTask applies a task.delegate: a lead hands an open task to an active child. Delegation is the parent's
// claim, so every task it needs is accepted first.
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
	if err := s.needsRefusal(t, "delegated"); err != nil {
		return t.ID, err
	}
	c, err := s.childNamed(d.Child)
	if err != nil {
		return t.ID, err
	}
	if c.Status != "active" {
		return t.ID, fmt.Errorf("%s is %s", c.ID, c.Status)
	}
	if err := s.childHeld(c); err != nil {
		return t.ID, err
	}
	s.touchTask(t)
	t.Status, t.Delegation = "delegated", &Delegation{Child: c.ID, Entry: index, Round: s.Round}
	return t.ID, nil
}

// citeTask applies a task.cite: a delegated task is accepted on a proof that its child accepted the task done for it,
// in the state of the child's settled anchor, once every task it needs is accepted: a reset that reopened one holds the
// citation, as it holds a submission.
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
	c, err := s.citeRefusal(t)
	if err != nil {
		return t.ID, err
	}
	if ct.Leaf.Key != "tasks/"+ct.ChildTask || ct.Leaf.Value == nil {
		return t.ID, errors.New("a citation proves the child task's leaf")
	}
	if err := ct.Leaf.Verify(c.Settled.State); err != nil {
		return t.ID, err
	}
	status, origin, err := childTask(ct.Leaf.Value)
	if err != nil {
		return t.ID, err
	}
	if status != "accepted" {
		return t.ID, fmt.Errorf("the child task is %s, not accepted", status)
	}
	if origin == nil || *origin != (TaskOrigin{Swarm: s.SwarmID, Task: t.ID}) {
		return t.ID, errors.New("the child task wasn't done for this task")
	}
	if err := s.floorSaw(c, ct.Leaf.Value); err != nil {
		return t.ID, err
	}
	if err := s.needsRefusal(t, "accepted"); err != nil {
		return t.ID, err
	}
	s.touchTask(t)
	t.Status = "accepted"
	t.Citation = &Citation{Child: c.ID, Task: ct.ChildTask, Size: c.Settled.Size, State: c.Settled.State, Entry: index}
	return t.ID, nil
}

// citeRefusal says why a task.cite of t is refused before its leaf is read, or returns the child it cites: t is
// delegated to an active child with a settled anchor, under rules 7 one not held below the federation floor.
func (s *State) citeRefusal(t *Task) (*Child, error) {
	if t.Status != "delegated" || t.Delegation == nil {
		return nil, fmt.Errorf("task %s is %s, not delegated", t.ID, t.Status)
	}
	c := s.Children[t.Delegation.Child]
	if c == nil || c.Status != "active" {
		return nil, fmt.Errorf("the child %s isn't active", t.Delegation.Child)
	}
	if err := s.childHeld(c); err != nil {
		return nil, err
	}
	if c.Settled == nil {
		return nil, fmt.Errorf("%s has no settled anchor yet", c.ID)
	}
	return c, nil
}

// childTask reads a cited child task's leaf by its fields' exact names, as the Python checker and any light client
// read it: its status, "" when absent, and its origin, nil when absent or null. Other fields, a later rules version's
// among them, are left unread, and a key that names status or origin only up to case is no status or origin.
func childTask(v json.RawMessage) (status string, origin *TaskOrigin, err error) {
	bad := errors.New("the child task's leaf isn't a task: an object whose status is a string and origin an object " +
		"of strings")
	var task, o map[string]json.RawMessage
	if json.Unmarshal(v, &task) != nil || task == nil {
		return "", nil, bad
	}
	if raw, ok := task["status"]; ok && json.Unmarshal(raw, &status) != nil {
		return "", nil, bad
	}
	raw, ok := task["origin"]
	if !ok {
		return status, nil, nil
	}
	if json.Unmarshal(raw, &o) != nil {
		return "", nil, bad
	}
	if o == nil {
		return status, nil, nil
	}
	origin = &TaskOrigin{}
	if raw, ok := o["swarm"]; ok && json.Unmarshal(raw, &origin.Swarm) != nil {
		return "", nil, bad
	}
	if raw, ok := o["task"]; ok && json.Unmarshal(raw, &origin.Task) != nil {
		return "", nil, bad
	}
	return status, origin, nil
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
	if len(o.Origin.Task) != 12 && (len(o.Origin.Task) != 34 || s.RulesIn() < 8) || o.Origin.Task[:2] != "t-" {
		return nil, errors.New("a task's origin names a task id")
	}
	return o.Origin, nil
}

// ExtendsAnchor is extendsAnchor, for a bridge that checks an anchor before it sends it.
func ExtendsAnchor(c *Child, got *fed.Checked, proof []string) (bool, error) {
	return extendsAnchor(c, got, proof)
}

// AnchorStandbys is how many of a child's standbys must cosign an anchored checkpoint, for bridges that check an
// anchor before sending it.
func (s *State) AnchorStandbys() int { return s.anchorStandbys() }
