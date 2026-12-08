package bridge

import (
	"errors"
	"fmt"
	"path/filepath"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// keptSizeMaps is how many state maps after the latest entries a replica keeps: a rules-4 host's checkpoint names the
// state root after its entries, and this replica may have applied more by the time it reads the checkpoint.
const keptSizeMaps = 256

// noteSizeMapLocked keeps the state map after the replica's first size entries, under rules 4, once size is at or
// past the newest checkpoint the host has shown: the host signs each checkpoint at its latest size, so the sizes a
// coming checkpoint can name are those. Before the first checkpoint, as when catching up a long log, it keeps none.
// Call with b.mu held.
func (b *Bridge) noteSizeMapLocked(size int64) {
	if b.frozen != nil || b.hostSize == 0 || size < b.hostSize {
		return
	}
	m, ok := b.st.FreezeMap(size)
	if !ok {
		return
	}
	if n := len(b.sizeMaps); n > 0 && b.sizeMaps[n-1].Size >= size {
		b.sizeMaps = nil // the replica was rebuilt from an earlier size (an exit)
	}
	if len(b.sizeMaps) >= keptSizeMaps {
		b.sizeMaps = append([]state.SizeMap(nil), b.sizeMaps[len(b.sizeMaps)-keptSizeMaps+1:]...)
	}
	b.sizeMaps = append(b.sizeMaps, m)
}

// sizeMapLocked is the state map after the replica's first size entries, if it is a rules-4 map this replica holds:
// its own at its size, or one it kept. Call with b.mu held.
func (b *Bridge) sizeMapLocked(size int64) (state.SizeMap, bool) {
	if b.frozen != nil {
		return state.SizeMap{}, false
	}
	if size == b.entries.len() {
		return b.st.FreezeMap(size)
	}
	for i := len(b.sizeMaps) - 1; i >= 0; i-- {
		if b.sizeMaps[i].Size == size {
			return b.sizeMaps[i], true
		}
	}
	return state.SizeMap{}, false
}

// stateRootAtLocked is the state root after the replica's first size entries under rules 4, from the maps it holds or
// else by replaying to size; ok is false before rules 4 or past the replica. Call with b.mu held.
func (b *Bridge) stateRootAtLocked(size int64) (string, bool) {
	m, err := b.mapAtLocked(size)
	if err != nil {
		return "", false
	}
	return m.Root, true
}

// mapAtLocked is sizeMapLocked, falling back to a replay of the first size entries. Call with b.mu held.
func (b *Bridge) mapAtLocked(size int64) (state.SizeMap, error) {
	if m, ok := b.sizeMapLocked(size); ok {
		return m, nil
	}
	if b.frozen != nil || b.st.RulesIn() < 4 || size > b.entries.len() {
		return state.SizeMap{}, errors.New("this replica holds no rules-4 state at that size")
	}
	st, err := b.stateAtLocked(size)
	if err != nil {
		return state.SizeMap{}, err
	}
	m, ok := st.FreezeMap(size)
	if !ok {
		return state.SizeMap{}, errors.New("this replica holds no rules-4 state at that size")
	}
	return m, nil
}

// checkStateLocked compares the state root a host's checkpoint names in its oas-state line with this replica's after
// the checkpoint's entries, and returns an error, raising FORK, for a host that signed a state the rules don't give.
// The signed checkpoint, which anyone holding the log can check the same way, is kept beside the replica. Rules 1 to
// 3, whose checkpoints name no state, a checkpoint without the line (a host on an older release), and a size this
// replica no longer holds a map of are left unchecked. Call with b.mu held.
func (b *Bridge) checkStateLocked(cp *tlog.Checkpoint, raw []byte) error {
	claimed, perr := cp.StateRoot()
	if perr == nil && claimed == "" {
		return nil
	}
	m, ok := b.sizeMapLocked(cp.Size)
	if !ok || (perr == nil && claimed == m.Root) {
		return nil
	}
	b.forkSeen = true
	evidence := filepath.Join(b.Dir, fmt.Sprintf("false-state-%d.checkpoint", cp.Size))
	if err := durable.WriteFile(evidence, raw, 0o600); err != nil {
		b.log.Printf("checkpoint: keeping the evidence: %v", err)
	}
	if perr != nil {
		b.alarm(fmt.Sprintf("FORK: the host signed size %d with a checkpoint that %v (kept in %s)", cp.Size, perr,
			evidence))
	} else {
		b.alarm(fmt.Sprintf("FORK: the host signed size %d with state root %s, and the state after those entries is "+
			"%s (the signed checkpoint is kept in %s)", cp.Size, claimed, m.Root, evidence))
	}
	return errors.New("fork detected: the checkpoint names a state the entries don't give")
}

// baseStateLocked says whether a notice's base note may stand under rules 4: it names no state, or the state this
// replica holds at the base. Call with b.mu held.
func (b *Bridge) baseStateLocked(cp *tlog.Checkpoint) bool {
	claimed, err := cp.StateRoot()
	if err != nil {
		return false
	}
	if claimed == "" || b.st.RulesIn() < 4 {
		return true
	}
	want, ok := b.stateRootAtLocked(cp.Size)
	return !ok || want == claimed
}

// withBase adds to a rules-4 notice's proof the moving leaf of the state at the notice's base, proved against the
// state root its base note names: the relay lets a host.failure decide only where no move or a move to its target has
// taken effect by the base, and a host.move only where its move has.
func (b *Bridge) withBase(m proto.Message, p *relay.Proof) *relay.Proof {
	a, ok := m.Action()
	var n exitNotice
	if !ok || (a.Kind != "host.failure" && a.Kind != "host.move") || a.Decode(&n) != nil {
		return p
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.RulesIn() < 4 || b.frozen != nil {
		return p
	}
	sm, err := b.mapAtLocked(n.Statement.BaseSize)
	if err != nil {
		b.log.Printf("relay: can't prove the state at the base of %d entries: %v", n.Statement.BaseSize, err)
		return p
	}
	lp := sm.Prove("moving")
	out := relay.Proof{}
	if p != nil {
		out = *p
	}
	out.Moving = &relay.Leaf{Key: lp.Key, Found: lp.Found, Value: lp.Value, Proof: lp.Proof}
	return &out
}

// ProveLeafAt returns a leaf of this replica's state map after its first size entries, the state a rules-4 host's
// checkpoint of that size names, if this replica holds that map: at its own size, or at one of the latest sizes past
// the host's newest checkpoint it kept.
func (b *Bridge) ProveLeafAt(key string, size int64) (StateLeaf, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	m, ok := b.sizeMapLocked(size)
	if !ok {
		return StateLeaf{}, fmt.Errorf("this replica keeps no rules-4 state map after %d entries", size)
	}
	leaf := host.StateLeaf{LeafProof: m.Prove(key)}
	if b.cp != nil && b.cp.Size == size {
		leaf.Checkpoint = b.cpRaw
	}
	return StateLeaf{leaf, sizeOf(b.cp)}, nil
}
