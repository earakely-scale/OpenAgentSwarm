package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// StateLeaf is a leaf of a rules-4 swarm's state map with its proof against the latest tick's root, the tick's
// message, and FinalSize: the size of the final checkpoint this bridge verified (cosigned by the witnesses, where the
// swarm or the membership names any), which covers the tick when it is past the tick's index.
type StateLeaf struct {
	host.StateLeaf
	FinalSize int64 `json:"final_size"`
}

// ErrTickNotFinal is HostLeaf's error for a proof against a tick that no final checkpoint this bridge holds covers
// yet: a moment later it may.
var ErrTickNotFinal = errors.New("no final checkpoint this bridge holds covers the tick yet")

// ProveLeaf returns a leaf of this replica's state map as its latest tick's root committed to it.
func (b *Bridge) ProveLeaf(key string) (StateLeaf, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	lp, err := b.st.ProveLeaf(key)
	if err != nil {
		return StateLeaf{}, err
	}
	r := b.entries.reader(&b.tree)
	defer r.close()
	msg, err := r.message(lp.Tick.Index)
	if err != nil {
		return StateLeaf{}, err
	}
	return StateLeaf{host.StateLeaf{LeafProof: lp, TickMessage: bytes.Clone(msg)}, sizeOf(b.cp)}, nil
}

// HostLeaf fetches a leaf of the state map from the host and checks it as a light client would, with this replica's
// log to hand: the proof against the root it names, that root against the tick it names (this replica's own latest
// tick, which its replay accepted, so the root is the state the replay reached, and its entry on disk), and that a
// final checkpoint covers that tick. The value is then what the witnessed log says the leaf held at the tick.
func (b *Bridge) HostLeaf(ctx context.Context, key string) (StateLeaf, error) {
	resp, err := b.get(ctx, "/state?key="+url.QueryEscape(key))
	if err != nil {
		return StateLeaf{}, err
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	resp.Body.Close()
	if err != nil {
		return StateLeaf{}, err
	}
	if resp.StatusCode != http.StatusOK {
		return StateLeaf{}, fmt.Errorf("the host answered %s: %s", resp.Status, bytes.TrimSpace(raw))
	}
	var leaf StateLeaf
	if err := json.Unmarshal(raw, &leaf.StateLeaf); err != nil {
		return StateLeaf{}, err
	}
	if leaf.Key != key {
		return StateLeaf{}, fmt.Errorf("the host proved %q, not %q", leaf.Key, key)
	}
	if err := leaf.Verify(); err != nil {
		return StateLeaf{}, fmt.Errorf("the host's proof doesn't verify: %w", err)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	// The root is the replay's only if this replica accepted the tick, which its own latest tick says.
	if own, root, ok := b.st.LatestTick(); !ok || own != leaf.Tick || root != leaf.Root {
		return StateLeaf{}, fmt.Errorf("the host proves against the tick at entry %d, and this replica's latest is at "+
			"entry %d: try again once it has caught up", leaf.Tick.Index, own.Index)
	}
	r := b.entries.reader(&b.tree)
	defer r.close()
	e, err := r.entry(leaf.Tick.Index)
	if err != nil {
		return StateLeaf{}, err
	}
	var m proto.Message
	var tick struct {
		Round uint64 `json:"round"`
		Root  string `json:"root"`
	}
	act, ok := proto.Action{}, false
	if err := json.Unmarshal(e.Message, &m); err == nil {
		act, ok = m.Action()
	}
	if !ok || act.Kind != "clock.tick" || act.Decode(&tick) != nil || e.ID != leaf.Tick.ID ||
		tick.Round != leaf.Tick.Round || tick.Root != leaf.Root {
		return StateLeaf{}, fmt.Errorf("entry %d of this replica's log isn't a tick carrying root %s", leaf.Tick.Index,
			leaf.Root)
	}
	leaf.TickMessage = e.Message
	if leaf.FinalSize = sizeOf(b.cp); leaf.FinalSize <= leaf.Tick.Index {
		return leaf, ErrTickNotFinal
	}
	return leaf, nil
}
