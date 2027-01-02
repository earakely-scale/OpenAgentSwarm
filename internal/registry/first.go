package registry

import (
	"encoding/json"
	"errors"
	"fmt"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// ReadFirst reads a swarm's first entry as the swarm's own members check it (state.CheckFirst), for Options.Read: the
// swarm id is the entry's hash, and the handle and registry are what the founder signed.
func ReadFirst(entry []byte) (FirstEntry, error) {
	if len(entry) > order.MaxEntry {
		return FirstEntry{}, fmt.Errorf("it is %d bytes long, and at most %d are allowed", len(entry), order.MaxEntry)
	}
	var m proto.Message
	if err := json.Unmarshal(entry, &m); err != nil {
		return FirstEntry{}, fmt.Errorf("it isn't a message: %w", err)
	}
	f, err := state.CheckFirst(m)
	if err != nil {
		return FirstEntry{}, err
	}
	if f.Registry == nil {
		return FirstEntry{}, errors.New("it names no registry, so its handle isn't held for good")
	}
	return FirstEntry{Swarm: f.Swarm, Handle: f.Handle, Registry: f.Registry.Name, VKey: f.Registry.VKey}, nil
}
