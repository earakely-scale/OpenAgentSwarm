package bridge

import (
	"os"
	"path/filepath"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// checkpointFile is the last final checkpoint the bridge verified against its own entries. A bridge restarted while its
// host is down has no other, and under rules 4 it needs one to prove membership to the relay.
const checkpointFile = "checkpoint"

// keepCheckpointLocked makes a final checkpoint verified against this replica's entries the one the bridge holds, when
// it is newer, and records it. It leaves lastAdvance alone: only the host's own checkpoints show the host advancing.
// Call with b.mu held.
func (b *Bridge) keepCheckpointLocked(raw string, cp *tlog.Checkpoint) {
	if b.cp != nil && cp.Size <= b.cp.Size {
		return
	}
	b.cp, b.cpRaw = cp, raw
	b.saveCheckpointLocked()
	b.relayProofLocked()
}

func (b *Bridge) saveCheckpointLocked() {
	if err := durable.WriteFile(filepath.Join(b.Dir, checkpointFile), []byte(b.cpRaw), 0o600); err != nil {
		b.log.Printf("checkpoint: %v", err)
	}
}

// loadCheckpoint takes back the checkpoint on disk if it still checks out: signed by the host the config names, with
// the witnesses' cosignatures the policy needs, and the root of the entries replayed.
func (b *Bridge) loadCheckpoint() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, checkpointFile))
	if err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	witnesses, quorum := b.witnessRuleLocked()
	cp, err := tlog.ParseCheckpoint(raw, b.cfg.HostVKey, witnesses...)
	if err != nil || cp.Size > b.tree.Size() || tlog.Cosigners(raw, witnesses) < quorum {
		return
	}
	if root, err := b.tree.Root(cp.Size); err != nil || root != cp.Root {
		return
	}
	b.cp, b.cpRaw = cp, string(raw)
	b.relayProofLocked()
}
