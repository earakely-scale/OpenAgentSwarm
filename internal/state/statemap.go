package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

// Under rules 4 the state root is the root of a sparse Merkle map (internal/smt) over the state's leaves, written
// smt-sha256:<hex>, so a tick's root proves any one leaf on its own. A leaf is keyed by its place in the state's JSON:
// "<field>/<key>" for each entry of the state's keyed maps (mapFields), and "<field>" for each other top-level field
// the JSON writes (one with omitempty and an empty value has no leaf). Its value is that entry's or field's JCS form,
// the same bytes the flat root of rules 1 to 3 hashes in place. A keyed map that is null or empty has no leaves. The
// one exception is a member's credits, which grow with its accepted work: they are the leaf credits/<id> of their own,
// and members/<id> is the member without them, so the leaf a membership proof carries stays small.
//
// The map follows the state the way the flat root's cache does: Apply marks each member, task, proposal and
// repository it touches (change.go), and Root sets only those leaves, plus the keys when one was added or removed. The
// other leaves (the top-level fields, roles and delegates, all small and replaced rather than changed in place) are
// encoded on every Root, as the flat root encodes them, and set only when their hash moved.

// mapFields are the state's keyed maps, whose entries are leaves of their own.
var mapFields = map[string]bool{"members": true, "keys": true, "tasks": true, "proposals": true, "repos": true,
	"roles": true, "delegates": true, "records": true, "children": true, "people": true, "person_keys": true,
	"challenges": true, "jurors": true, "filings": true, "holds": true, "seats": true}

var kindField = [nKinds]string{byMember: "members", byTask: "tasks", byProposal: "proposals", byRepo: "repos",
	byRecord: "records"}

// stateMap is the map behind a rules-4 root, kept between Roots in the root cache.
type stateMap struct {
	tree      smt.Tree
	dirty     [nKinds]map[string]bool // ids touched since the last Root
	keysDirty bool
	keys      map[string]string   // State.Keys as the tree holds it
	small     map[string]smt.Hash // every other leaf the tree holds, by its value's hash
	elect     *electorate         // under rules 5, the exit electorate behind the electorate leaf (electorate.go)
	electHash smt.Hash            // the electorate leaf's value hash; zero while the tree holds none
}

// tickMap is the map as the latest rules-4 tick's root committed to it, for proofs against that root. It lives in an
// unexported field of State, so the undo log restores it with the rest of the state's fields.
type tickMap struct {
	ref  TickRef
	root string
	snap *smt.Snapshot
}

// TickRef names the tick a proof is against: its log index and entry id (so a client can check the tick is in a
// witnessed checkpoint) and its round.
type TickRef struct {
	Index int64  `json:"index"`
	ID    string `json:"id"`
	Round uint64 `json:"round"`
}

// LeafProof is one leaf of a rules-4 state map, or its absence, with the proof against the root the latest tick
// carried, or, with Size, the root a checkpoint of that many entries names.
type LeafProof struct {
	Key   string          `json:"key"`
	Found bool            `json:"found"`
	Value json.RawMessage `json:"value,omitempty"`
	Root  string          `json:"root"`
	Tick  TickRef         `json:"tick,omitzero"`
	Size  int64           `json:"size,omitempty"`
	Proof smt.Proof       `json:"proof"`
}

// Verify checks the proof against its root. It says nothing of where the root came from: the caller checks that the
// tick named carries it.
func (p LeafProof) Verify() error {
	root, err := smt.ParseRoot(p.Root)
	if err != nil {
		return err
	}
	var value []byte
	if p.Found {
		if value, err = proto.Canonical(p.Value); err != nil {
			return fmt.Errorf("leaf value: %w", err)
		}
	}
	return smt.Verify(root, p.Key, p.Found, value, p.Proof)
}

// ErrNoMapRoot is ProveLeaf's error for a swarm with no rules-4 tick to prove against yet.
var ErrNoMapRoot = errors.New("no tick has carried a state map root yet (the swarm isn't on rules 4, or hasn't ticked since)")

// ProveLeaf returns a leaf of the state map as the latest tick's root committed to it, with its proof.
func (s *State) ProveLeaf(key string) (LeafProof, error) {
	tm := s.tickMap
	if tm == nil {
		return LeafProof{}, ErrNoMapRoot
	}
	v, found, p := tm.snap.Prove(key)
	return LeafProof{Key: key, Found: found, Value: v, Root: tm.root, Tick: tm.ref, Proof: p}, nil
}

// LatestTick is the tick ProveLeaf proves against, if there is one.
func (s *State) LatestTick() (TickRef, string, bool) {
	if s.tickMap == nil {
		return TickRef{}, "", false
	}
	return s.tickMap.ref, s.tickMap.root, true
}

// CheckpointRoot is the state root a rules-4 host's checkpoint of the entries applied names in its extension line: the
// map's root after them, where a tick's root is the map's before the tick. It is "" before rules 4, whose checkpoints
// name no state.
func (s *State) CheckpointRoot() string {
	if !s.mapped() {
		return ""
	}
	return s.Root()
}

// SizeMap is the state map after a log's first Size entries, frozen, so leaves prove against the root a checkpoint of
// that size names. It never changes, so it can be read without the state's lock.
type SizeMap struct {
	Size int64
	Root string
	snap *smt.Snapshot
}

// FreezeMap freezes the map after the log's first size entries, those the state has replayed (a replica counts the
// entries the rules refused, which Entries doesn't), for proofs against a checkpoint of that size. Later changes copy a
// node the frozen map holds before changing it, as they do for a tick's. ok is false before rules 4.
func (s *State) FreezeMap(size int64) (m SizeMap, ok bool) {
	root := s.CheckpointRoot()
	if root == "" {
		return SizeMap{}, false
	}
	return SizeMap{Size: size, Root: root, snap: s.cache.smap.tree.Snapshot()}, true
}

// Prove returns a leaf of the frozen map with its proof against the map's root.
func (m SizeMap) Prove(key string) LeafProof {
	v, found, p := m.snap.Prove(key)
	return LeafProof{Key: key, Found: found, Value: v, Root: m.Root, Size: m.Size, Proof: p}
}

// snapTick freezes the map whose root a rules-4 tick just carried. Root has just run.
func (s *State) snapTick(index int64, id string, round uint64, root string) {
	if !s.mapped() || s.cache == nil || s.cache.smap == nil {
		return
	}
	s.tickMap = &tickMap{ref: TickRef{Index: index, ID: id, Round: round}, root: root, snap: s.cache.smap.tree.Snapshot()}
	s.keepTick(s.tickMap)
}

// mapped says the root is the state map's: under rules 4, on a replica that applies them (a test replaying as an
// older build, capRules or SupportRules, gets the flat root such a build computes).
func (s *State) mapped() bool { return s.RulesIn() >= 4 && s.Supports() >= 4 }

// mapRoot is Root under rules 4.
func (s *State) mapRoot() string {
	c := s.cache
	for k := range c.objs { // the flat cache's encodings go stale from here; drop them rather than keep a second copy
		if len(c.objs[k].enc) > 0 {
			c.objs[k] = objCache{enc: map[string][]byte{}, dirty: map[string]bool{}}
		}
	}
	c.keys = nil
	m := c.smap
	if m == nil {
		m = &stateMap{keys: map[string]string{}, small: map[string]smt.Hash{}}
		for k := range m.dirty {
			m.dirty[k] = map[string]bool{}
		}
		for id, mem := range s.Members {
			setMember(&m.tree, id, mem)
		}
		syncAll(&m.tree, "tasks/", s.Tasks)
		syncAll(&m.tree, "proposals/", s.Proposals)
		syncAll(&m.tree, "repos/", s.Repos)
		syncAll(&m.tree, "records/", s.Records)
		m.keysDirty = true
		c.smap = m
		if s.certified() {
			m.elect = s.buildElectorate()
		}
	} else {
		if s.certified() {
			m.elect = s.settleElectorate(m.elect, m.dirty[byMember])
		}
		for id := range m.dirty[byMember] {
			if mem, ok := s.Members[id]; ok {
				setMember(&m.tree, id, mem)
			} else {
				m.tree.Delete("members/" + id)
				m.tree.Delete("credits/" + id)
			}
		}
		clear(m.dirty[byMember])
		syncDirty(&m.tree, m.dirty[byTask], "tasks/", s.Tasks)
		syncDirty(&m.tree, m.dirty[byProposal], "proposals/", s.Proposals)
		syncDirty(&m.tree, m.dirty[byRepo], "repos/", s.Repos)
		syncDirty(&m.tree, m.dirty[byRecord], "records/", s.Records)
	}
	if m.keysDirty {
		for k, v := range s.Keys {
			if was, ok := m.keys[k]; !ok || was != v {
				m.tree.Set("keys/"+k, mustCanonical(v))
				m.keys[k] = v
			}
		}
		for k := range m.keys {
			if _, ok := s.Keys[k]; !ok {
				m.tree.Delete("keys/" + k)
				delete(m.keys, k)
			}
		}
		m.keysDirty = false
	}
	seen := make(map[string]bool, len(m.small))
	s.smallLeaves(func(key string, value []byte) {
		seen[key] = true
		if h := smt.ValueHash(value); m.small[key] != h {
			m.tree.Set(key, value)
			m.small[key] = h
		}
	})
	for k := range m.small {
		if !seen[k] {
			m.tree.Delete(k)
			delete(m.small, k)
		}
	}
	switch {
	case m.elect != nil && s.certified():
		v := exitcert.SummaryValue(m.elect.summary())
		if h := smt.ValueHash(v); h != m.electHash {
			m.tree.Set(exitcert.SummaryKey, v)
			m.electHash = h
		}
	case m.electHash != smt.Empty:
		m.tree.Delete(exitcert.SummaryKey)
		m.elect, m.electHash = nil, smt.Empty
	}
	return smt.FormatRoot(m.tree.Root())
}

func setMember(t *smt.Tree, id string, m *Member) {
	without := *m
	without.Credits = nil
	t.Set("members/"+id, mustCanonical(&without))
	if len(m.Credits) > 0 {
		t.Set("credits/"+id, mustCanonical(m.Credits))
	} else {
		t.Delete("credits/" + id)
	}
}

func syncAll[T any](t *smt.Tree, prefix string, m map[string]*T) {
	for id, o := range m {
		t.Set(prefix+id, mustCanonical(o))
	}
}

func syncDirty[T any](t *smt.Tree, dirty map[string]bool, prefix string, m map[string]*T) {
	for id := range dirty {
		if o, ok := m[id]; ok {
			t.Set(prefix+id, mustCanonical(o))
		} else {
			t.Delete(prefix + id)
		}
	}
	clear(dirty)
}

// smallLeaves calls f with every leaf but the members, tasks, proposals, repositories and keys: the top-level fields,
// the roles and the delegates.
func (s *State) smallLeaves(f func(key string, value []byte)) {
	v := reflect.ValueOf(s).Elem()
	for _, tf := range topFields {
		fv := v.Field(tf.index)
		switch {
		case tf.name == "roles":
			for name, r := range s.Roles {
				f("roles/"+name, mustCanonical(r))
			}
		case tf.name == "delegates":
			for p, a := range s.Delegates {
				f("delegates/"+p, mustCanonical(a))
			}
		case tf.name == "children":
			for id, c := range s.Children {
				f("children/"+id, mustCanonical(c))
			}
		case tf.name == "people":
			for p, b := range s.People {
				f("people/"+p, mustCanonical(b))
			}
		case tf.name == "person_keys":
			for fp, k := range s.PersonKeys {
				f("person_keys/"+fp, mustCanonical(k))
			}
		case tf.name == "challenges":
			for id, c := range s.Challenges {
				f("challenges/"+id, mustCanonical(c))
			}
		case tf.name == "jurors":
			for a, j := range s.Jurors {
				f("jurors/"+a, mustCanonical(j))
			}
		case tf.name == "filings":
			for k, r := range s.Filings {
				f("filings/"+k, mustCanonical(r))
			}
		case tf.name == "holds":
			for p, h := range s.Holds {
				f("holds/"+p, mustCanonical(h))
			}
		case tf.name == "seats":
			for p, c := range s.Seats {
				f("seats/"+p, mustCanonical(c))
			}
		case mapFields[tf.name]:
		case tf.omitempty && emptyValue(fv):
		case tf.name == "accepted_log":
			f(tf.name, appendAcceptLog(nil, s.AcceptedLog))
		default:
			f(tf.name, mustCanonical(fv.Interface()))
		}
	}
}

func mustCanonical(v any) []byte {
	c, err := proto.Canonical(v)
	if err != nil {
		panic(err)
	}
	return c
}
