package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Replacing a lost relay under a rules-5 committee (docs/rules-5/relay-replacement.md). The relay orders each change
// of host; once a log frozen for one has waited handoff_rounds on a relay this bridge can't read, the bridge finds the
// relay lost for that tenure: it reads and posts to the state's replacement relay (a voted next relay, else the
// backup) until the tenure moves on, posts there an exit naming that relay that takes the frozen log to the member it is
// frozen for, and signs the first such exit there once. The quorum's certificate takes the swarm over, as any exit's
// does; the takeover makes the replacement the swarm's relay.

// forcedPatience is how long a bridge keeps reading the relay that ordered a takeover which applied a relay change,
// while it doesn't answer, before it reads the swarm's relay without checking the takeover's forced messages.
const forcedPatience = time.Minute

// orderingRelayLocked is the relay that orders the next tenure as this bridge sees it: the state's relay, or the
// replacement relay once this bridge found the state's lost in this tenure. Call with b.mu held.
func (b *Bridge) orderingRelayLocked() *state.Relay {
	if b.relayLostLocked() {
		return b.st.ReplacementRelay()
	}
	return b.st.Policy.Relay
}

// readingRelayLocked is the relay this bridge reads: the one that ordered the latest takeover until its forced
// messages are checked (a takeover that applied a voted relay change leaves another relay in the policy, while the
// messages the new host owed are on the relay that ordered it), then the one that orders the next tenure. Call with
// b.mu held.
func (b *Bridge) readingRelayLocked() *state.Relay {
	if b.forcedState != nil && !b.forcedRead && b.forcedRelay != nil && b.st.Policy.Relay != nil &&
		*b.forcedRelay != *b.st.Policy.Relay && !b.relayLostLocked() {
		return b.forcedRelay
	}
	return b.orderingRelayLocked()
}

// relayLostLocked says whether this bridge found the swarm's relay lost in this tenure. Call with b.mu held.
func (b *Bridge) relayLostLocked() bool {
	return b.relayLost == b.st.Tenure+1 && b.st.ReplacementRelay() != nil
}

// noteRelayReadLocked records whether this bridge's last read of the relay it orders by failed, and finds the swarm's
// relay lost once its reads have failed for handoff_rounds while the log is frozen for a change of host, with a
// replacement relay to turn to. Call with b.mu held.
func (b *Bridge) noteRelayReadLocked(failed bool) {
	if b.forcedState != nil && !b.forcedRead && b.forcedRelay != nil && b.st.Policy.Relay != nil &&
		*b.forcedRelay != *b.st.Policy.Relay {
		// Reading the relay that ordered a takeover which applied a relay change, for the messages the new host owed.
		switch {
		case !failed:
			b.forcedFailing = time.Time{}
		case b.forcedFailing.IsZero():
			b.forcedFailing = time.Now()
		case time.Since(b.forcedFailing) > forcedPatience:
			b.forcedState, b.forcedFailing = nil, time.Time{}
			b.alarm(fmt.Sprintf("RELAY %s, which ordered the takeover at entry %d, didn't answer for %s: this bridge "+
				"can't check that the new host logged the messages it held first, and reads %s, the swarm's relay now",
				b.forcedRelay.Name, b.forcedFrom-1, forcedPatience, b.st.Policy.Relay.Name))
		}
	}
	if b.relayLost != 0 && !b.relayLostLocked() {
		b.relayLost = 0 // the tenure moved on
		b.resolve("relay-lost")
	}
	switch {
	case !failed:
		b.relayFailedAt = 0
	case b.relayFailedAt == 0:
		b.relayFailedAt = max(b.drandRound, 1)
	}
	c := b.st.CommitteeOn()
	if b.relayLostLocked() || c == nil || b.st.Moving == nil || b.relayFailedAt == 0 || b.drandRound == 0 ||
		b.st.Policy.Relay == nil {
		return
	}
	r := b.st.ReplacementRelay()
	if r == nil || b.drandRound <= satAdd(b.relayFailedAt, c.Handoff()) {
		return
	}
	b.relayLost = b.st.Tenure + 1
	b.alarmFor("relay-lost", fmt.Sprintf("RELAY %s hasn't answered for %d rounds while the log is frozen for %s: this "+
		"bridge reads %s, the policy's replacement relay, and signs there the exit that takes the frozen log to %s "+
		"with it", b.st.Policy.Relay.Name, c.Handoff(), b.st.Moving.Name, r.Name, b.st.Moving.Name))
}

// probeLostRelay asks the relay this bridge found lost whether it answers again, and if it does goes back to it: its
// first notice still decides the tenure for this bridge, which signs nothing more there than it signed already (one
// exit a tenure), and follows whichever host.exit of that tenure the member it is frozen for logs. A bridge whose own
// link to the relay failed for a while would otherwise read only the replacement relay until the tenure moved on.
func (b *Bridge) probeLostRelay(ctx context.Context) {
	b.mu.Lock()
	rp := b.st.Policy.Relay
	lost := b.relayLostLocked()
	b.mu.Unlock()
	if !lost || rp == nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(rp.URL, "/")+"/relay/v1/info", nil)
	if err != nil {
		return
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return
	}
	b.mu.Lock()
	b.relayLost, b.relayFailedAt = 0, 0
	b.resolve("relay-lost")
	b.mu.Unlock()
}

// ordersLocked says whether the relay a notice of x was read from orders it: the state's relay one that names no relay,
// the replacement relay (replacing) one that names it and takes the frozen log to the member it is frozen for. Call
// with b.mu held.
func (b *Bridge) ordersLocked(x state.ExitStatement, lost bool) bool {
	if x.Relay == "" {
		return !lost
	}
	r := b.st.ReplacementRelay()
	return lost && r != nil && r.VKey == x.Relay && x.Tenure == b.st.Tenure+1 &&
		(b.st.Moving == nil || x.Target == *b.st.Moving)
}

// readReplacement is how a standby's copy, which signs nothing and reads no drand, sees the replacement of a lost relay
// that takes the frozen log to it: while the log is frozen it reads the replacement relay too, whether or not the relay
// answers it (the members may have found the relay lost while it reaches this standby), and holds the exit certificate
// of the first notice there that names that relay, once two-thirds of the electorate at the base signed it. Its
// promote then takes the swarm over by it, or by its own move when the relay decided that first: the same host.
func (b *Bridge) readReplacement(ctx context.Context) {
	b.mu.Lock()
	r := b.st.ReplacementRelay()
	agentless := b.st.Members[b.cfg.Agent] == nil
	if r == nil || !agentless || b.st.Moving == nil || b.relayLostLocked() || b.exitCert != nil {
		b.mu.Unlock()
		return
	}
	if b.replFor != b.st.Tenure+1 || b.replRelay != r.VKey {
		b.replFor, b.replRelay, b.replNext, b.replMsgs = b.st.Tenure+1, r.VKey, 0, nil
	}
	from, tenure := b.replNext, b.st.Tenure
	b.mu.Unlock()
	entries, err := readRelayEntries(ctx, b, *r, from)
	if err != nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.Tenure != tenure {
		return
	}
	for _, e := range entries {
		if e.Index != b.replNext {
			return
		}
		rec, err := relay.OpenReceipt(e.Receipt, r.VKey)
		var m proto.Message
		if err != nil || rec.Swarm != b.cfg.SwarmID || json.Unmarshal(e.Message, &m) != nil {
			return
		}
		if id, _, _ := proto.ID(m); id != rec.ID {
			return
		}
		b.replNext++
		if a, ok := m.Action(); ok && (a.Kind == "host.failure" || a.Kind == "exit.sign") {
			b.replMsgs = append(b.replMsgs, m)
		}
	}
	var notice *exitNotice
	var sigs []proto.Message
	for _, m := range b.replMsgs {
		a, _ := m.Action()
		meta, err := proto.Verify(m)
		if err != nil {
			continue
		}
		switch a.Kind {
		case "host.failure":
			var n exitNotice
			mem := b.st.Members[meta.Author]
			if notice != nil || a.Decode(&n) != nil || mem == nil || mem.Left || mem.Removed || mem.Key != meta.Key {
				continue
			}
			if b.ordersLocked(n.Statement, true) && b.checkBaseLocked(n) {
				notice = &n
			}
		case "exit.sign":
			sigs = append(sigs, m)
		}
	}
	if notice == nil {
		return
	}
	base, err := b.stateAtLocked(notice.Statement.BaseSize)
	if err != nil {
		return
	}
	if _, _, ok := base.ExitQuorum(notice.Statement, sigs); ok {
		var keep []proto.Message
		for _, m := range sigs {
			if len(base.ExitSigners(notice.Statement, []proto.Message{m})) == 1 {
				keep = append(keep, m)
			}
		}
		b.exitCert = &ExitCert{Statement: notice.Statement, Signatures: keep}
		b.log.Printf("relay: %s replaces the lost relay; %d signed the exit to %s at entry %d", r.Name, len(keep),
			notice.Statement.Target.Name, notice.Statement.BaseSize)
	}
}

// readRelayEntries reads a page of a relay's entries for the swarm from index from.
func readRelayEntries(ctx context.Context, b *Bridge, r state.Relay, from int64) ([]relay.Entry, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/relay/v1/%s/messages?from=%d",
		strings.TrimSuffix(r.URL, "/"), b.cfg.SwarmID, from), nil)
	if err != nil {
		return nil, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("relay answered %s", resp.Status)
	}
	var entries []relay.Entry
	err = json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&entries)
	return entries, err
}
