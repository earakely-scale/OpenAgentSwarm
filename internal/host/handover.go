package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Handover is a checkpoint.final of a rules-6 swarm whose checkpoint's state names other anchor keys (host key, tenure,
// witness rule, standbys) than the handover before it, the genesis's before the first, and which those earlier keys
// accept (fed.CheckAnchor): signed by a host they name, cosigned by their witness quorum and, when the witnesses
// changed, by the new quorum too. A light client of the swarm, a child's bridge reading its parent, walks them from the
// keys it holds to the newest, each checked under the one before (docs/rules-6/federation.md, "Following a parent past
// its key changes").
type Handover struct {
	Checkpoint string     `json:"checkpoint"`
	Leaves     []fed.Leaf `json:"leaves"`
	Entry      int64      `json:"entry"`
	tenure     int
	size       int64
}

// After says whether the handover comes after a tenure and size: a later tenure, or a larger size in that tenure.
func (h Handover) After(tenure int, size int64) bool {
	return h.tenure > tenure || h.tenure == tenure && h.size > size
}

// handovers is what a swarm keeps of its handovers: the list, the keys of the newest (the genesis's before one) and
// the witnesses those keys name with their URLs, which a host asks to hand over to a new witness set.
type handovers struct {
	list      []Handover
	keys      fed.Keys
	witnesses []state.Witness
	ready     bool // built from handovers.json or the log
	building  bool
}

// keysOf is the anchor keys a state names.
func keysOf(st *state.State) fed.Keys {
	k := fed.Keys{HostKey: st.HostKey, Tenure: st.Tenure, WitnessQuorum: st.Policy.WitnessQuorum}
	for _, w := range st.Policy.Witnesses {
		k.Witnesses = append(k.Witnesses, fed.Witness{Name: w.Name, VKey: w.VKey})
	}
	for _, sb := range st.Policy.Standbys {
		k.Standbys = append(k.Standbys, fed.Standby{Name: sb.Name, Key: sb.Key, VKey: sb.VKey})
	}
	return k
}

// handoverPos is a handover checkpoint's tenure, by its origin, and size.
func handoverPos(signed string) (int, int64, error) {
	text, _, _ := strings.Cut(signed, "\n\n")
	cp, err := tlog.ParseCheckpointText(text + "\n")
	if err != nil {
		return 0, 0, err
	}
	_, _, tenure, err := fed.Origin(cp.Origin)
	return tenure, cp.Size, err
}

// finalNote is a checkpoint.final entry's note; "" for any other entry.
func finalNote(raw []byte) string {
	var m proto.Message
	if json.Unmarshal(raw, &m) != nil {
		return ""
	}
	act, ok := m.Action()
	if !ok || act.Kind != "checkpoint.final" {
		return ""
	}
	var f struct {
		Note string `json:"note"`
	}
	if act.Decode(&f) != nil {
		return ""
	}
	return f.Note
}

// ensureHandovers builds the swarm's handovers once it is on rules 6, in the background: from handovers.json when
// it checks against the log, else by replaying the log (a host that took the swarm over holds no file of its
// predecessor's). Call with s.mu held.
func (s *Swarm) ensureHandoversLocked() {
	if s.ho.ready || s.ho.building || s.st.RulesIn() < 6 || s.outdated {
		return
	}
	s.ho.building = true
	go func() {
		ho, err := s.buildHandovers()
		s.mu.Lock()
		defer s.mu.Unlock()
		s.ho.building = false
		if err != nil {
			log.Printf("swarm %s: handovers: %v", s.Handle, err)
			return
		}
		s.ho = ho
	}()
}

// buildHandovers reads handovers.json, or replays the log to find them, and checks each under the keys before it.
func (s *Swarm) buildHandovers() (handovers, error) {
	s.mu.Lock()
	size := s.log.Size()
	s.mu.Unlock()
	g, err := s.entry(0)
	if err != nil {
		return handovers{}, err
	}
	first := s.h.newState()
	var gm proto.Message
	if err := json.Unmarshal(g.Message, &gm); err != nil {
		return handovers{}, err
	}
	if _, err := first.Apply(0, g.ID, gm); err != nil {
		return handovers{}, fmt.Errorf("the genesis: %w", err)
	}
	ho := handovers{keys: keysOf(first), witnesses: first.Policy.Witnesses, ready: true}
	if raw, err := os.ReadFile(filepath.Join(s.dir, "handovers.json")); err == nil {
		var list []Handover
		if json.Unmarshal(raw, &list) == nil {
			if got, ok := s.checkHandovers(ho, list, size); ok {
				return got, nil
			}
		}
	}
	// The log's checkpoint.final entries, by the size of their checkpoints, then a replay that looks at the state at
	// each of those sizes.
	finals := map[int64]int64{}
	notes := map[int64]string{}
	var last int64
	for i := int64(1); i < size; i++ {
		e, err := s.entry(i)
		if err != nil {
			return handovers{}, err
		}
		if note := finalNote(e.Message); note != "" {
			if _, n, err := handoverPos(note); err == nil && n <= i {
				finals[n], notes[n], last = i, note, max(last, n)
			}
		}
	}
	st := s.h.newState()
	for i := int64(0); i <= last; i++ {
		if j, ok := finals[i]; ok && i > 0 && !keysOf(st).Same(ho.keys) {
			if m, mapped := st.FreezeMap(i); mapped {
				var leaves []fed.Leaf
				for _, key := range fed.AnchorLeaves {
					leaves = append(leaves, leafOf(m.Prove(key)))
				}
				ho.add(st.SwarmID, Handover{Checkpoint: notes[i], Leaves: leaves, Entry: j})
			}
		}
		if i == last {
			break
		}
		e, err := s.entry(i)
		if err != nil {
			return handovers{}, err
		}
		var m proto.Message
		if json.Unmarshal(e.Message, &m) == nil {
			st.Apply(i, e.ID, m)
		}
	}
	s.mu.Lock()
	s.saveHandoversLocked(ho.list)
	s.mu.Unlock()
	return ho, nil
}

// checkHandovers checks a kept list against the log (each a checkpoint.final there) and the keys before it.
func (s *Swarm) checkHandovers(ho handovers, list []Handover, size int64) (handovers, bool) {
	for _, h := range list {
		if h.Entry >= size {
			return ho, false
		}
		e, err := s.entry(h.Entry)
		if err != nil || finalNote(e.Message) != h.Checkpoint {
			return ho, false
		}
		if !ho.add(s.ID, h) {
			return ho, false
		}
	}
	return ho, true
}

// add appends a handover that checks under the keys before it, taking the keys and witnesses it names.
func (ho *handovers) add(swarm string, h Handover) bool {
	got, err := fed.CheckAnchor(swarm, ho.keys, 0, []byte(h.Checkpoint), h.Leaves)
	if err != nil || got.Keys.Same(ho.keys) {
		return false
	}
	if h.tenure, h.size, err = handoverPos(h.Checkpoint); err != nil {
		return false
	}
	var p state.Policy
	if json.Unmarshal(h.Leaves[2].Value, &p) != nil {
		return false
	}
	ho.list = append(ho.list, h)
	ho.keys, ho.witnesses = got.Keys, p.Witnesses
	return true
}

// saveHandoversLocked keeps the list in handovers.json. A retired swarm keeps none: its folder moved aside (Retire,
// under s.mu), and the old path is the next tenure's once this host takes the swarm over again. Call with s.mu held.
func (s *Swarm) saveHandoversLocked(list []Handover) {
	if s.retired.Load() {
		return
	}
	raw, _ := json.Marshal(list)
	if err := durable.WriteFile(filepath.Join(s.dir, "handovers.json"), raw, 0o600); err != nil {
		log.Printf("swarm %s: keeping handovers: %v", s.Handle, err)
	}
}

// faultNoHandover, set only in a build with the faults tag, makes a host hand over no key change: as when the old
// witnesses are gone before any cosigns past it.
var faultNoHandover func(s *Swarm) bool

// handoverDueLocked says whether the state names other keys than the newest handover, and, when its witnesses
// changed, the old witness rule a handover's checkpoint must also meet. Call with s.mu held.
func (s *Swarm) handoverDueLocked() (due bool, oldVKeys []string, oldQuorum int) {
	if !s.ho.ready || s.st.RulesIn() < 6 || keysOf(s.st).Same(s.ho.keys) || faultNoHandover != nil && faultNoHandover(s) {
		return false, nil, 0
	}
	if !keysOf(s.st).SameWitnesses(s.ho.keys) {
		oldVKeys, oldQuorum = s.ho.keys.WitnessRule()
	}
	return true, oldVKeys, oldQuorum
}

// handoverLeavesLocked is a checkpoint's four anchor leaves when it would be a handover: the keys of the newest
// handover accept it and its state names others. The map at its size is the one the checkpoint kept. Call with s.mu
// held.
func (s *Swarm) handoverLeavesLocked(note []byte) []fed.Leaf {
	if due, _, _ := s.handoverDueLocked(); !due {
		return nil
	}
	_, size, err := handoverPos(string(note))
	if err != nil {
		return nil
	}
	for _, k := range s.maps {
		if k.m.Size != size {
			continue
		}
		var leaves []fed.Leaf
		for _, key := range fed.AnchorLeaves {
			leaves = append(leaves, leafOf(k.m.Prove(key)))
		}
		if got, err := fed.CheckAnchor(s.ID, s.ho.keys, 0, note, leaves); err != nil || got.Keys.Same(s.ho.keys) {
			return nil
		}
		return leaves
	}
	return nil
}

// tookHandoverLocked records a checkpoint.final this host just logged as a handover, when it is one. Call with s.mu
// held.
func (s *Swarm) tookHandoverLocked(note []byte, entry int64) {
	if leaves := s.handoverLeavesLocked(note); leaves != nil &&
		s.ho.add(s.ID, Handover{Checkpoint: string(note), Leaves: leaves, Entry: entry}) {
		s.saveHandoversLocked(s.ho.list)
	}
}

// errHandoversUnread answers a request for handovers while the host is still reading them from the swarm's log.
var errHandoversUnread = errors.New("this host is still reading the swarm's handovers from its log")

// handoversAfterLocked is the handovers after a "<tenure>.<size>" a light client names, oldest first; none for a bad one.
func (s *Swarm) handoversAfterLocked(since string) ([]Handover, error) {
	t, n, ok := strings.Cut(since, ".")
	tenure, err1 := strconv.Atoi(t)
	size, err2 := strconv.ParseInt(n, 10, 64)
	if !ok || err1 != nil || err2 != nil || tenure < 0 || size < 0 {
		return nil, errors.New(`since is "<tenure>.<size>"`)
	}
	if !s.ho.ready {
		return nil, errHandoversUnread
	}
	var out []Handover
	for _, h := range s.ho.list {
		if h.After(tenure, size) {
			out = append(out, h)
		}
	}
	return out, nil
}
