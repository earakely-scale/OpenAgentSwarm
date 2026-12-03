package bridge

import (
	"context"
	"encoding/base64"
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
// the replacement relay (replacing) one that names it and takes the frozen log to the member it is frozen for, or, from
// a handoff's frozen log, skips that member's tenure for another. Call with b.mu held.
func (b *Bridge) ordersLocked(x state.ExitStatement, lost bool) bool {
	if x.Relay == "" {
		return !lost
	}
	r := b.st.ReplacementRelay()
	if !lost || r == nil || r.VKey != x.Relay {
		return false
	}
	if x.Tenure == b.st.Tenure+2 {
		return b.st.Handoff != nil && b.st.Moving != nil && x.Target != *b.st.Moving
	}
	return x.Tenure == b.st.Tenure+1 && (b.st.Moving == nil || x.Target == *b.st.Moving)
}

// skippingLocked says whether this bridge skips the member a handoff froze the log for, by the replacement relay: it
// found the relay lost, and that member hasn't answered for handoff_rounds since, so a replacement naming it can't
// take the swarm over (the relay model's indown-prefix). The rules take an exit of the tenure after from the frozen
// log, with the quorum's signatures, naming the replacement relay. Call with b.mu held.
func (b *Bridge) skippingLocked() bool {
	c := b.st.CommitteeOn()
	return c != nil && b.relayLostLocked() && b.st.Handoff != nil && b.downSince > 0 &&
		b.drandRound > satAdd(b.downSince, c.Handoff())
}

// probeIncoming asks the member a frozen log waits for whether its copy answers, while this bridge finds the relay
// lost, and records since when it hasn't (downSince).
func (b *Bridge) probeIncoming(ctx context.Context) {
	b.mu.Lock()
	lost, moving, round := b.relayLostLocked(), b.st.Moving, b.drandRound
	if !lost || moving == nil {
		b.downSince = 0
	}
	b.mu.Unlock()
	if !lost || moving == nil || round == 0 {
		return
	}
	_, err := b.fetchStandby(ctx, *moving)
	b.mu.Lock()
	defer b.mu.Unlock()
	switch {
	case err == nil:
		b.downSince = 0
	case b.downSince == 0:
		b.downSince = round
		b.log.Printf("relay: %s, which the frozen log waits for, doesn't answer: %v", moving.Name, err)
	}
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
	if r == nil || !agentless || b.st.Moving == nil || b.relayLostLocked() ||
		b.exitCert != nil && b.exitCert.Statement.Tenure > b.st.Tenure+1 {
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
	var sigs []proto.Message
	for _, m := range b.replMsgs {
		if a, ok := m.Action(); ok && a.Kind == "exit.sign" {
			sigs = append(sigs, m)
		}
	}
	// Any exit that carries the quorum there takes the swarm: the replacement, a skip past its target, or an exit the
	// lost relay ordered whose signatures the members carried (carry).
	if c := b.quorumExitLocked(sigs); c != nil {
		b.exitCert = c
		b.log.Printf("relay: %d signed the exit to %s at entry %d on %s, the replacement relay", len(c.Signatures),
			c.Statement.Target.Name, c.Statement.BaseSize, r.Name)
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

// carrySignature is the relay model's Carry: a bridge that signed an exit on the relay it found lost posts the same
// signature to the replacement relay, where the exit's target collects its quorum, since no member may sign again for
// that tenure. The signature is deterministic, so the replacement relay holds it once however often it is carried.
func (b *Bridge) carrySignature(ctx context.Context) {
	b.mu.Lock()
	x, rules := b.exitSigned, b.st.RulesIn()
	due := b.relayLostLocked() && x != nil && x.Relay == "" && (b.carriedSig == nil || *b.carriedSig != *x)
	b.mu.Unlock()
	if !due {
		return
	}
	m, err := b.exitSignature(*x, rules)
	if err != nil {
		return
	}
	if _, err := b.postToRelay(ctx, m); err != nil {
		b.log.Printf("relay: carrying the exit signature to the replacement relay: %v", err)
		return
	}
	b.mu.Lock()
	c := *x
	b.carriedSig = &c
	b.mu.Unlock()
	b.log.Printf("relay: carried the signature of the exit to %s at entry %d to the replacement relay", x.Target.Name,
		x.BaseSize)
}

// quorumExitLocked is an exit of the next tenure, or of the one after for a skip, whose exit.sign messages among msgs
// reach the exit quorum at its base, a base this replica holds: an exit that carries the quorum takes its tenure
// whichever relay ordered it, since honest members sign one exit a tenure and two can't both reach it. A skip past a
// replacement whose target never served comes after it in the chain, so the later tenure's wins. Call with b.mu held.
func (b *Bridge) quorumExitLocked(msgs []proto.Message) *ExitCert {
	groups := map[state.ExitStatement][]proto.Message{}
	var order []state.ExitStatement
	for _, m := range msgs {
		a, ok := m.Action()
		var x state.ExitStatement
		if !ok || a.Kind != "exit.sign" || a.Decode(&x) != nil || x.Swarm != b.cfg.SwarmID || x.BaseSize < 1 ||
			x.BaseSize > b.tree.Size() || (x.Tenure != b.st.Tenure+1 && x.Tenure != b.st.Tenure+2) {
			continue
		}
		if _, seen := groups[x]; !seen {
			order = append(order, x)
		}
		groups[x] = append(groups[x], m)
	}
	var best *ExitCert
	for _, x := range order {
		if best != nil && x.Tenure <= best.Statement.Tenure {
			continue
		}
		root, err := b.tree.Root(x.BaseSize)
		if err != nil || base64.StdEncoding.EncodeToString(root[:]) != x.BaseRoot {
			continue
		}
		base, err := b.stateAtLocked(x.BaseSize)
		if err != nil {
			continue
		}
		if _, _, ok := base.ExitQuorum(x, groups[x]); !ok {
			continue
		}
		var keep []proto.Message
		for _, m := range groups[x] {
			if len(base.ExitSigners(x, []proto.Message{m})) == 1 {
				keep = append(keep, m)
			}
		}
		best = &ExitCert{Statement: x, Signatures: keep}
	}
	return best
}
