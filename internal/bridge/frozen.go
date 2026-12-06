package bridge

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync/atomic"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

var rulesSupported atomic.Int64

// SupportRules makes bridges opened from then on apply rules up to v instead of state.RulesVersion (0: that),
// standing for another release in a test.
func SupportRules(v int) { rulesSupported.Store(int64(v)) }

// frozen is where a bridge stopped applying the rules: the swarm runs rules this build doesn't apply, from the entry
// after at on. The state stays as it was there. Past it the bridge still checks what every rules version shares, each
// entry's signature and swarm, each author's chain, and the host's, besides the log itself (its tree, the host's and
// standbys' checkpoints, each message's seen), and it sends nothing but a leave. A restart replays the whole log, so
// an upgraded oas applies the rest with no step of the person's.
type frozen struct {
	rules  int   // the rules the swarm runs
	at     int64 // the last entry the state applied; -1 when the swarm began on newer rules
	host   chain
	chains map[string]*chain // by author
	// named holds, by member, the keys its key may change to: every rules version so far keeps a member's key, or
	// changes it only by an entry of the member's naming the new one, or one of another agent of the same principal
	// naming the member too (a key rotation or recovery). principal is each member's at the freeze; an agent that
	// joined after it can't be placed, so it rotates only its own key.
	named     map[string]map[string]bool
	principal map[string]string
	cp        string // the last host checkpoint within the entries the state applied, which a standby may cosign
	cpAt      int64
}

type chain struct {
	n    uint64
	last string
	key  string
}

// newState is an empty replica that applies the rules this bridge does.
func (b *Bridge) newState() *state.State {
	st := state.New()
	if b.supports != 0 {
		st.SupportRules(b.supports)
	}
	st.KeepTicks(b.keepTicks)
	return st
}

// freezeLocked stops applying the rules after entry at, the swarm being on rules this build doesn't apply. Call with
// b.mu held.
func (b *Bridge) freezeLocked(at int64, rules int) {
	f := &frozen{rules: rules, at: at, chains: map[string]*chain{}, named: map[string]map[string]bool{},
		principal: map[string]string{}, host: chain{n: b.st.HostN, last: b.st.HostLast, key: b.st.HostKey}}
	for id, m := range b.st.Members {
		f.chains[id] = &chain{n: m.N, last: m.Last, key: m.Key}
		f.principal[id] = m.Principal
	}
	if b.cp != nil && b.cp.Size <= at+1 {
		f.cp, f.cpAt = b.cpRaw, b.cp.Size
	}
	b.frozen = f
	b.upgrade = b.frozenMessageLocked()
	b.alarm("UPGRADE: " + b.upgrade)
}

// frozenMessageLocked says where the state stopped and what the person does about it. Call with b.mu held.
func (b *Bridge) frozenMessageLocked() string {
	f := b.frozen
	where := fmt.Sprintf("state checked to entry %d (the swarm moved to rules %d there)", f.at, f.rules)
	if f.at < 0 {
		where = "no state checked (the swarm began on them)"
	}
	return fmt.Sprintf("rules v%d unknown: %s. This oas applies rules up to %d: upgrade oas and restart its bridge "+
		"(oas stop, then oas start) to apply the rest of the log, which it keeps. Until then it keeps checking each entry's "+
		"signature, the authors' chains and the host's checkpoints, and reading and oas leave still work", f.rules,
		where, b.st.Supports())
}

// refuseFrozenLocked is the answer to a send that needs the state while the bridge is frozen, or nil. Call with b.mu
// held.
func (b *Bridge) refuseFrozenLocked(kind string) error {
	if b.frozen == nil || kind == "member.leave" {
		return nil
	}
	what := "anything that depends on the swarm's state"
	if kind != "" {
		what = kind
	}
	return fmt.Errorf("rules v%d unknown: this oas applies rules up to %d, so it can't send %s (state checked to "+
		"entry %d): upgrade oas and restart its bridge (oas stop, then oas start). Reading and oas leave still work", b.frozen.rules,
		b.st.Supports(), what, b.frozen.at)
}

// checkFrozenLocked checks entry index, past the point the state stopped at, for what every rules version refuses,
// and moves the chains on when it passes. It is not the rules: an entry that passes may still be one the swarm's rules
// refuse, which an upgraded oas finds. Call with b.mu held.
func (b *Bridge) checkFrozenLocked(index int64, id string, m proto.Message) error {
	f := b.frozen
	meta, err := proto.Verify(m)
	if err != nil {
		return err
	}
	act, ok := m.Action()
	if !ok {
		return errors.New("message carries no swarm action")
	}
	if index == 0 {
		// The genesis of a swarm that began on newer rules: it starts the founder's chain and names the host.
		var g struct {
			HostKey string `json:"host_key"`
		}
		if err := act.Decode(&g); err != nil {
			return err
		}
		if meta.N != 1 || meta.Prev != "" {
			return errors.New("founder chain must start at n=1")
		}
		f.host = chain{key: g.HostKey}
		f.chains[meta.Author] = &chain{n: 1, last: id, key: meta.Key}
		return nil
	}
	if meta.Swarm != b.cfg.SwarmID {
		return fmt.Errorf("message is for swarm %q", meta.Swarm)
	}
	switch {
	case act.Kind == "host.exit":
		// A new host's first entry. Its signatures need the rules to check; its chain is the host's from here.
		if meta.N != 1 || meta.Prev != "" {
			return errors.New("the new host signs its exit certificate as the first entry of its chain")
		}
		f.host = chain{n: 1, last: id, key: meta.Key}
		b.log.Printf("entry %d: an exit hands the swarm to the host with key %s; this oas can't check its signatures "+
			"under rules %d", index, meta.Key, f.rules)
		return nil
	case act.Kind == "clock.tick" || act.Kind == "checkpoint.final" || meta.Author == "host":
		if meta.Key != f.host.key {
			return fmt.Errorf("%s must be signed by the host key", act.Kind)
		}
		return f.host.next(meta, id, "host chain broken")
	}
	c := f.chains[meta.Author]
	if c == nil {
		if meta.N != 1 || meta.Prev != "" {
			return fmt.Errorf("%s's first entry must start its chain at n=1, not n=%d", meta.Author, meta.N)
		}
		f.chains[meta.Author] = &chain{n: 1, last: id, key: meta.Key}
		f.noteNamed(meta.Author, act)
		return nil
	}
	if meta.Key != c.key && !f.named[meta.Author][meta.Key] {
		return fmt.Errorf("%q signs with key %s, which no entry of its own, or of its principal's, named: a "+
			"member's key changes only by such an entry", meta.Author, meta.Key)
	}
	if err := c.next(meta, id, "author chain broken for "+meta.Author); err != nil {
		return err
	}
	c.key = meta.Key
	f.noteNamed(meta.Author, act)
	return nil
}

func (c *chain) next(meta proto.Meta, id, broken string) error {
	if meta.N != c.n+1 || meta.Prev != c.last {
		return fmt.Errorf("%s: got n=%d prev=%s, want n=%d prev=%s", broken, meta.N, meta.Prev, c.n+1, c.last)
	}
	c.n, c.last = meta.N, id
	return nil
}

// noteNamed records the did:keys author's entry names among its action's fields, as keys for author, or for the
// member its "member" field names when both had one principal at the freeze.
func (f *frozen) noteNamed(author string, act proto.Action) {
	var fields map[string]json.RawMessage
	if json.Unmarshal(act.Raw, &fields) != nil {
		return
	}
	target := author
	var member string
	if json.Unmarshal(fields["member"], &member) == nil && member != "" && member != author {
		if p := f.principal[author]; p == "" || p != f.principal[member] {
			return
		}
		target = member
	}
	for _, raw := range fields {
		var s string
		if json.Unmarshal(raw, &s) == nil && strings.HasPrefix(s, "did:key:") {
			if _, err := proto.ParseDIDKey(s); err == nil {
				if f.named[target] == nil {
					f.named[target] = map[string]bool{}
				}
				f.named[target][s] = true
			}
		}
	}
}

// applyFrozenLocked takes an entry past the point the state stopped at: checked as checkFrozenLocked checks it and
// kept in the log, as a refused entry is. Call with b.mu held.
func (b *Bridge) applyFrozenLocked(index int64, id string, m proto.Message) {
	if err := b.checkFrozenLocked(index, id, m); err != nil {
		b.alarm(fmt.Sprintf("entry %d breaks the rules every version shares (the host should have refused it): %v",
			index, err))
		if b.refused == nil {
			b.refused = map[int64]bool{}
		}
		b.refused[index] = true
		return
	}
	meta, _ := m.SwarmMeta()
	if a, _ := m.Action(); a.Kind == "msg.post" && meta.Author != b.cfg.Agent && slices.Contains(meta.To, b.cfg.Agent) {
		b.fileLocked(note{index: index, why: "addressed to you"})
	}
	if meta.Seen != "" && meta.Author != "host" {
		b.checkSeenLocked(index, b.st.Tenure, meta)
	}
}

// frozenCheckpointLocked records a host checkpoint the bridge verified, for a standby to cosign, while it is within
// the entries the state applied. Call with b.mu held.
func (b *Bridge) frozenCheckpointLocked(raw string, size int64) {
	if f := b.frozen; f != nil && size <= f.at+1 && size > f.cpAt {
		f.cp, f.cpAt = raw, size
	}
}
