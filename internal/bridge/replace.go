package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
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

// errRelayForked is what a read of a relay this bridge holds a fork proof against gives: the bridge never makes one.
var errRelayForked = errors.New("this bridge holds a proof that the relay signed two histories of the mailbox, or a " +
	"follow note that lies about its decision (relay-fork.json), and reads it no more")

// A relay caught showing two histories of the mailbox (relay.Fork) stays caught: the bridge keeps the proof in
// relay-fork.json, reads that relay no more, finds it lost at once whenever the log is frozen for a change of host with
// a replacement relay to turn to, and never goes back to it while it answers (probeLostRelay). A bridge that went
// back would flip between the forked relay and the replacement until the replacement took effect.

// loadFork reads the fork proof this bridge kept, if any. A proof that checks under the relay key it names, for this
// swarm, marks that relay forked again after a restart; any other file is left alone and ignored.
func (b *Bridge) loadFork() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "relay-fork.json"))
	if err != nil {
		return
	}
	var f relay.Fork
	if err := json.Unmarshal(raw, &f); err != nil || f.Swarm != b.cfg.SwarmID {
		b.log.Printf("relay: relay-fork.json holds no proof against a relay of this swarm; ignoring it")
		return
	}
	if err := f.Check(); err != nil {
		b.log.Printf("relay: the proof in relay-fork.json doesn't check (%v); ignoring it", err)
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if f.Kind() == "note" {
		b.markLiedLocked(f.Relay)
		b.alarm(fmt.Sprintf("FORK: this bridge holds a proof against relay %s: %v; relay-fork.json holds it", f.Relay,
			&f))
		return
	}
	b.markForkedLocked(f.Relay)
	b.alarm(fmt.Sprintf("FORK: this bridge holds a proof against relay %s: %v. It reads that relay no more; "+
		"relay-fork.json holds the proof", f.Relay, &f))
}

// keepForkLocked keeps a proof of a relay's fork in relay-fork.json, the newest one this bridge found, and marks the
// relay forked. Call with b.mu held.
func (b *Bridge) keepForkLocked(f *relay.Fork) error {
	b.markForkedLocked(f.Relay)
	raw, _ := json.MarshalIndent(f, "", " ")
	return durable.WriteFile(filepath.Join(b.Dir, "relay-fork.json"), raw, 0o600)
}

// keepLieLocked keeps a proof that a relay's follow note lies about its decision in relay-fork.json, unless that holds
// a proof that a relay showed two histories of its mailbox, which takes precedence. Call with b.mu held.
func (b *Bridge) keepLieLocked(f *relay.Fork) error {
	b.markLiedLocked(f.Relay)
	if len(b.forked) > 0 {
		return nil
	}
	raw, _ := json.MarshalIndent(f, "", " ")
	return durable.WriteFile(filepath.Join(b.Dir, "relay-fork.json"), raw, 0o600)
}

func (b *Bridge) markLiedLocked(vkey string) {
	if b.lied == nil {
		b.lied = map[string]bool{}
	}
	b.lied[vkey] = true
}

func (b *Bridge) markForkedLocked(vkey string) {
	if b.forked == nil {
		b.forked = map[string]bool{}
	}
	b.forked[vkey] = true
}

// forkedLocked says whether this bridge holds a fork proof against relay r. Call with b.mu held.
func (b *Bridge) forkedLocked(r *state.Relay) bool { return r != nil && b.forked[r.VKey] }

// noteRelayReadLocked records whether this bridge's last read of the relay it orders by failed, and finds the swarm's
// relay lost once its reads have failed for handoff_rounds while the log is frozen for a change of host, with a
// replacement relay to turn to. Call with b.mu held.
func (b *Bridge) noteRelayReadLocked(failed bool) {
	if x := b.exitCert; b.relayLostLocked() && x != nil && x.Statement.Relay != "" &&
		x.Statement.Tenure == b.st.Tenure+1 {
		if b.replCertAt == 0 {
			b.replCertAt = max(b.drandRound, 1) // since when this bridge holds the replacement's certificate
			for _, r := range b.exitMsgs {
				var n exitNotice
				if a, ok := r.m.Action(); ok && a.Kind == "host.failure" && a.Decode(&n) == nil && n.Statement == x.Statement {
					b.replNote = n.BaseNote // the replacement's base note, which a skip of its target starts from
					break
				}
			}
		}
	} else if !b.relayLostLocked() {
		b.replCertAt, b.replNote = 0, ""
	}
	if b.forcedState != nil && !b.forcedRead && b.forcedRelay != nil && b.st.Policy.Relay != nil &&
		*b.forcedRelay != *b.st.Policy.Relay {
		// Reading the relay that ordered a takeover which applied a relay change, for the messages the new host owed.
		switch {
		case !failed:
			b.forcedFailing = time.Time{}
		case b.forcedFailing.IsZero():
			b.forcedFailing = time.Now()
		case time.Since(b.forcedFailing) > proto.Paced(forcedPatience):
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
		if b.relayFailedAt > 0 {
			b.clearedAt = max(b.clearedAt, b.drandRound) // a handoff's incoming member has handoff_rounds from here
		}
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
	forked := b.forkedLocked(b.st.Policy.Relay)
	if r == nil || !forked && b.drandRound <= satAdd(b.relayFailedAt, c.Handoff()) {
		return
	}
	// This bridge reads the replacement from here, and the reads that fail from now on are the replacement's; the way to
	// the frozen log goes through it, and the incoming member has handoff_rounds again.
	b.relayLost, b.relayFailedAt, b.clearedAt = b.st.Tenure+1, 0, max(b.clearedAt, b.drandRound)
	why := fmt.Sprintf("hasn't answered for %d rounds", c.Handoff())
	if forked {
		why = "signed two histories of its mailbox (relay-fork.json)"
	}
	b.alarmFor("relay-lost", fmt.Sprintf("RELAY %s %s while the log is frozen for %s: this bridge reads %s, the "+
		"policy's replacement relay, and signs there the exit that takes the frozen log to %s with it",
		b.st.Policy.Relay.Name, why, b.st.Moving.Name, r.Name, b.st.Moving.Name))
}

// A relay can answer and still refuse every post, as a backup relay with a bug in its proof checks did in two soaks
// (401 "needs a membership proof"): it took none of the members' messages, their exits or the incoming member's
// host.move, and froze the swarm while bridges read it fine. A bridge sees only its own posts' answers, so it counts
// the relay as refusing its posts once it refused refusingPosts of them in a row for their proofs, in a tenure, and
// took none since, nor any one's proof; until it does, a RELAY alarm says so (refusalAlarmLocked), and a stalled
// handoff waits on the relay, not on the incoming member (handoffHeldLocked). A relay that refuses a post it took the
// proof of, as it refuses a member's late notice that decides nothing past what it holds, is no such relay.

// refusingPosts is how many posts in a row, with none taken since, a relay refuses for their proofs (refusedStatus) in
// a tenure before this bridge counts it as refusing its posts. One refusal can be this bridge's own, a proof gone stale
// while it was away, which the next post, made once its replica caught up, doesn't repeat (postRelay already catches up
// and proves again once). A relay that refuses every post refuses the next ones too, and while a handoff stalls this
// bridge posts its exit notice again every relay pass, so three come within two passes of the first.
const refusingPosts = 3

// relayRefusals is a run of posts a relay answered and refused: the relay, the tenure they were posted in, how many in
// a row with none taken since, the drand round of the first, and the last refusal as an alarm quotes it.
type relayRefusals struct {
	relay  state.Relay
	tenure int
	posts  int
	since  uint64
	why    string
}

// refusedStatus says whether a relay's answer to a post is a refusal that holds the way for every member: 401, a proof
// of membership it doesn't take (a post's proof that its author is a member of the swarm's log, as the incoming
// member's host.move carries too), or 409, a swarm it hasn't taken up from the relay before. Either says the relay
// can't check posts against the swarm's log, as the soaks' backup relay couldn't. No other answer does: a 403 is the
// relay's judgement of the post (an author it doesn't admit, or a notice that decides nothing past what the relay
// holds, as a member's late exit notice may be); 422 and 428 are about the post; 429 and 507 are the relay's limits,
// which a standby's host.move passes; and 408 and 5xx, or no answer, are a relay that doesn't answer, which the reads
// find.
func refusedStatus(status int) bool {
	return status == http.StatusUnauthorized || status == http.StatusConflict
}

// refusalText is a relay's refusal as an alarm quotes it: one line of printable text, at most 200 characters.
func refusalText(s string) string {
	s = strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsSpace(r) || !unicode.IsPrint(r) }), " ")
	if r := []rune(s); len(r) > 200 {
		s = string(r[:199]) + "…"
	}
	return s
}

// noteRelayPostLocked records how relay rp answered a post of this bridge's: taken (err nil); refused for the proof it
// carried (status, as refusedStatus has it); refused by a relay that took its proof (403), which checks posts against
// the swarm's log as one that takes them does; or neither, which leaves the run as it was. A refusal of a post that
// carried no proof (proved false) is neither: a replica with nothing to prove membership from yet, as one starting over
// after a crash, is this bridge's own, not a relay that refuses the members' proofs. Once a relay that refused
// refusingPosts posts in a row takes one, or its proof, the way to a frozen log is clear again: a handoff's incoming
// member has handoff_rounds from here. Call with b.mu held.
func (b *Bridge) noteRelayPostLocked(rp state.Relay, status int, proved bool, err error) {
	r := &b.refusals
	switch {
	case err == nil || status == http.StatusForbidden:
		if r.relay == rp && r.tenure == b.st.Tenure && r.posts >= refusingPosts {
			b.clearedAt = max(b.clearedAt, b.drandRound)
		}
		*r = relayRefusals{}
	case refusedStatus(status) && proved:
		if r.relay != rp || r.tenure != b.st.Tenure {
			*r = relayRefusals{relay: rp, tenure: b.st.Tenure, since: b.drandRound}
		}
		r.posts++
		r.why = refusalText(err.Error())
	}
}

// refusingLocked says whether the relay this bridge posts to refuses its posts: its last refusingPosts posts there, in
// this tenure, were refused for their proofs, and none was taken since, nor its proof. Call with b.mu held.
func (b *Bridge) refusingLocked() bool {
	rp, r := b.orderingRelayLocked(), b.refusals
	return rp != nil && r.relay == *rp && r.tenure == b.st.Tenure && r.posts >= refusingPosts
}

// refusedLocked is what an alarm says of the relay's refusals: how many, since when, and the last one. Call with b.mu
// held.
func (b *Bridge) refusedLocked() string {
	r, since := b.refusals, ""
	if r.since > 0 {
		since = fmt.Sprintf(", posted since round %d,", r.since)
	}
	return fmt.Sprintf("it refused the last %d%s with %q and took none since", r.posts, since, r.why)
}

// refusalAlarmLocked raises a RELAY alarm while the relay this bridge posts to refuses its posts (refusingLocked), but
// for a stalled handoff's, whose HANDOFF alarm names the relay and its refusal then, and resolves it once the relay
// takes a post, the swarm turns to another relay, or the tenure moves on. Call with b.mu held.
func (b *Bridge) refusalAlarmLocked() {
	_, handoff := b.alarmKeys["handoff\x00"+strconv.Itoa(b.st.Tenure)]
	if !b.refusingLocked() || handoff && b.handoffBlame == "refused" {
		b.resolve("relay-refused")
		return
	}
	if _, raised := b.alarmKeys["relay-refused"]; raised {
		return
	}
	b.alarmFor("relay-refused", fmt.Sprintf("RELAY %s answers this bridge but refuses its posts: %s. What this bridge "+
		"sends there (a message the host didn't log, an exit notice or its signature) doesn't reach the other members",
		b.refusals.relay.Name, b.refusedLocked()))
}

// probeLostRelay asks the relay this bridge found lost whether it answers again, and if it does goes back to it: its
// first notice still decides the tenure for this bridge, which signs nothing more there than it signed already (one
// exit a tenure), and follows whichever host.exit of that tenure the member it is frozen for logs. A bridge whose own
// link to the relay failed for a while would otherwise read only the replacement relay until the tenure moved on. A
// relay this bridge holds a fork proof against stays lost: it answers, but the bridge reads it no more.
func (b *Bridge) probeLostRelay(ctx context.Context) {
	b.mu.Lock()
	rp := b.st.Policy.Relay
	lost := b.relayLostLocked()
	forked := b.forkedLocked(rp)
	b.mu.Unlock()
	if !lost || rp == nil || forked {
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

// skippingLocked says whether this bridge skips the member a handoff froze the log for, by the replacement relay (the
// relay model's SkipRepl): it found the relay lost, holds the certificate of the replacement that takes the frozen log
// to that member, and that member hasn't served for handoff_rounds since. The rules take an exit of the tenure after
// from the frozen log, with the quorum's signatures, naming the replacement relay. Call with b.mu held.
func (b *Bridge) skippingLocked() bool {
	c, x := b.st.CommitteeOn(), b.exitCert
	return c != nil && b.relayLostLocked() && b.st.Handoff != nil && b.st.Moving != nil && x != nil &&
		x.Statement.Relay != "" && x.Statement.Tenure == b.st.Tenure+1 && x.Statement.Target == *b.st.Moving &&
		b.replCertAt > 0 && b.drandRound > satAdd(b.replCertAt, c.Handoff())
}

// readReplacement reads the replacement relay beside the relay a bridge orders by, so that a bridge that didn't find
// the relay lost still follows what the members who did take through the replacement (the relay model's Follow with
// Carry, and Follow2): while the log is frozen for a change of host, any exit of the next tenure, or of the one after,
// whose signatures there reach the quorum (the replacement, an exit whose signatures were carried, a skip); and, early
// in a tenure an unsigned handoff began, a skip of that tenure from the frozen log it began at, which supersedes it as
// the committee's skip of a late winner does. A standby's copy reads no drand, so this is also how it sees a
// replacement that takes the frozen log to it, or a skip that does.
func (b *Bridge) readReplacement(ctx context.Context) {
	b.mu.Lock()
	r := b.st.ReplacementRelay()
	frozen := b.st.Moving != nil
	late := b.lateBase > 0 && b.lateBase == b.tenureBase && time.Since(b.lateAt) < lateWindow(b.st.CommitteeOn())
	if r == nil || b.relayLostLocked() || !frozen && !late ||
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
		if a, ok := m.Action(); ok && a.Kind == "exit.sign" {
			b.replMsgs = append(b.replMsgs, m)
		}
	}
	only := int64(0)
	if !frozen {
		only = b.tenureBase // a skip of this tenure, from the frozen log it began at
	}
	c := b.quorumExitLocked(b.replMsgs, only)
	if c != nil && (b.exitCert == nil || c.Statement.Tenure > b.exitCert.Statement.Tenure) {
		b.exitCert = c
		b.log.Printf("relay: %d signed the exit to %s at entry %d on %s, the replacement relay", len(c.Signatures),
			c.Statement.Target.Name, c.Statement.BaseSize, r.Name)
	}
}

// lateWindow is how long after an unsigned handoff began a tenure a bridge looks for a skip of it on the replacement
// relay: the members that skip it find the relay lost and its incoming member silent, a handoff_rounds each, and three
// of them at drand's pace covers that.
func lateWindow(c *state.Committee) time.Duration {
	if c == nil {
		return 0
	}
	return time.Duration(3*c.Handoff()) * proto.RoundDuration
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
// replacement whose target never served comes after it in the chain, so the later tenure's wins. With only set, it is
// a skip of the current tenure from that base, the frozen log the tenure began at. Call with b.mu held.
func (b *Bridge) quorumExitLocked(msgs []proto.Message, only int64) *ExitCert {
	groups := map[state.ExitStatement][]proto.Message{}
	var order []state.ExitStatement
	for _, m := range msgs {
		a, ok := m.Action()
		var x state.ExitStatement
		if !ok || a.Kind != "exit.sign" || a.Decode(&x) != nil || x.Swarm != b.cfg.SwarmID || x.BaseSize < 1 ||
			x.BaseSize > b.tree.Size() || (x.Tenure != b.st.Tenure+1 && x.Tenure != b.st.Tenure+2) ||
			only > 0 && (x.BaseSize != only || x.Tenure != b.st.Tenure+1) {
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
