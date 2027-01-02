package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/gowebpki/jcs"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// authorForked proves that an author signed two entries for one place of its chain. Members pass on one entry for each
// place, so they may hold different ones. Any member may send the proof, and no batch then holds the author's entries
// until the next daily boundary.
const authorForked = "author.forked"

// PastKey is a key a member no longer has, and the last place in its chain that it signed.
type PastKey struct {
	Key  string `json:"key"`
	Last uint64 `json:"last"`
}

// Forked is what the last proof against a member did: it waits until a round, and only entries whose author knew the
// log's first Knew entries prove another fork. It is replaced, never changed in place.
type Forked struct {
	Until uint64 `json:"until"`
	Knew  int64  `json:"knew"`
}

// keyAt is the key m had at a place of its chain since its members hold the log.
func (m *Member) keyAt(n uint64) string {
	for _, k := range m.PastKeys {
		if n <= k.Last {
			return k.Key
		}
	}
	return m.Key
}

// retireKey notes that place last was the last that m's present key signed.
func (s *State) retireKey(m *Member, last uint64) {
	if s.byMembers() {
		m.PastKeys = append(slices.Clip(m.PastKeys), PastKey{Key: m.Key, Last: last})
	}
}

// forked applies an author.forked, and returns whose it is. An honest author signs a place again in some cases, and
// then it is no proof: a join that was set aside or named a head that didn't last; an entry for another log; one signed
// with the older key, after the entry that changed the key was set aside; and one signed after the last proof, or after
// the members took the log over, in place of one from before.
func (s *State) forked(index int64, act proto.Action) (string, error) {
	var v struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if err := s.read(act, &v); err != nil {
		return "", err
	}
	if len(v.Entries) != 2 {
		return "", fmt.Errorf("entries: a proof holds the two entries, not %d", len(v.Entries))
	}
	var metas [2]proto.Meta
	var signed [2][]byte
	for i, raw := range v.Entries {
		c, err := jcs.Transform(raw)
		if err != nil {
			return "", fmt.Errorf("entry %d has no canonical form: %w", i, err)
		}
		m, err := exactMessage(c)
		if err != nil {
			return "", fmt.Errorf("entry %d: %w", i, err)
		}
		if metas[i], err = proto.Verify(m); err != nil {
			return "", fmt.Errorf("entry %d: %w", i, err)
		}
		if signed[i], err = proto.SigningPayload(m); err != nil {
			return "", fmt.Errorf("entry %d: %w", i, err)
		}
	}
	a, b := metas[0], metas[1]
	if a.Swarm != s.SwarmID || b.Swarm != s.SwarmID {
		return "", errors.New("an entry of the proof is for another swarm")
	}
	if a.Author != b.Author || a.N != b.N {
		return "", fmt.Errorf("the entries are for two places: %d of %q and %d of %q", a.N, a.Author, b.N, b.Author)
	}
	mem := s.Members[a.Author]
	if mem == nil || mem.Left || mem.Removed {
		return a.Author, fmt.Errorf("%q is not a current member", a.Author)
	}
	if a.N < 2 {
		return mem.ID, errors.New("a join may be signed again")
	}
	if bytes.Equal(signed[0], signed[1]) { // one entry can have two signatures
		return mem.ID, errors.New("both entries say the same")
	}
	if key := mem.keyAt(a.N); a.Key != key || b.Key != key {
		return mem.ID, fmt.Errorf("the key of %s at place %d didn't sign both", mem.ID, a.N)
	}
	least := s.HeldFrom
	if mem.Forked != nil {
		least = max(least, mem.Forked.Knew)
	}
	for i, m := range metas {
		size, err := s.log.covers(m.Seen)
		if err != nil {
			return mem.ID, fmt.Errorf("entry %d: %w", i, err)
		}
		if size < least {
			return mem.ID, fmt.Errorf("entry %d is from before the log had %d entries, and its author may have had to "+
				"sign the place again since", i, least)
		}
	}
	s.touchMember(mem)
	mem.Forked = &Forked{Until: nextDay(s.Round), Knew: index + 1}
	return mem.ID, nil
}
