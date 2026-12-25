package bridge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/limits"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// HostRefusal is a JSON-RPC error the host answered a message with: for one turned away by the host's limits, Data
// says which limit, when to try again and what it counts. A host from before refusals carried data gives none.
type HostRefusal struct {
	Code    int
	Message string
	Data    *limits.Data
}

func (e *HostRefusal) Error() string { return "refused: " + e.Message }

// rateLimited is the host's JSON-RPC code for an author over its rate. It isn't censorship, so it isn't relayed.
const rateLimited = -32005

// DefaultRelayAfter is how long the bridge waits for the host to log a message it acknowledged before relaying it.
const DefaultRelayAfter = 60 * time.Second

// pendingMsg is a signed message of this member's the host hasn't logged: one the relay holds, one an exit queued to
// send again, or one sent after such a message while the log was frozen for a change of host. It keeps the author's
// next chain position, so nothing else is sent until it is logged or the rules can no longer take it.
type pendingMsg struct {
	m          proto.Message
	id         string
	match      string // its proto.MatchID, which the log is searched for
	n          uint64 // its place in its author's chain
	relayIndex int64  // its relay entry, or -1 while the relay doesn't hold it
	searched   int64  // how much of the log was looked through for it
	// queued is when an exit queued it to send again (sendAgain), or zero: the rules' refusal drops it only resendGrace
	// after that, on the relay or not.
	queued time.Time
	// acked is when the host acknowledged it as entry ackedAt, while the replica had been cut or repointed ackGen times
	// (cutGen), for one the relay doesn't hold; zero until the host does (sendQueued).
	acked   time.Time
	ackedAt int64
	ackGen  uint64
}

func newPending(m proto.Message, id string, relayIndex int64) *pendingMsg {
	match, err := proto.MatchID(m)
	if err != nil {
		match = id
	}
	p := &pendingMsg{m: m, id: id, match: match, relayIndex: relayIndex}
	if meta, err := m.SwarmMeta(); err == nil {
		p.n = meta.N
	}
	return p
}

// inChainOrder holds p in chain, after the messages chained before it, and returns the chain.
func inChainOrder(chain []*pendingMsg, p *pendingMsg) []*pendingMsg {
	i := len(chain)
	for i > 0 && chain[i-1].n > p.n {
		i--
	}
	return slices.Insert(chain, i, p)
}

// resendGrace is how long the rules may refuse a message an exit queued to send again before it is dropped, from when
// it was queued: it may name what another member's bridge has yet to send again after the same exit, as a confirmation
// does the challenge it confirms. It is the time the host has to log a message the relay holds (state.RelayGrace).
var resendGrace = state.RelayGrace * proto.RoundDuration

// RelayedEntry is a relay entry this bridge has checked.
type RelayedEntry struct {
	Index    int64  `json:"index"`
	ID       string `json:"id"`
	Author   string `json:"author"`
	Kind     string `json:"kind"`
	Round    uint64 `json:"round"`
	Proposal string `json:"proposal,omitempty"`
	Status   string `json:"status"` // waiting, logged, omitted, or superseded (the rules can no longer take it)
	Logged   int64  `json:"logged,omitempty"`
	entry    relay.Entry
	m        proto.Message
	match    string // its proto.MatchID, which the log is searched for
	key      string // the did:key that signed it
	n        uint64 // its place in its author's chain
	searched int64  // how much of the log was looked through for it
	// filesAbsent is set while the host this membership follows answers that it lacks a file the message names.
	filesAbsent bool
	// gap is set while this replica lacks an earlier message of the author's chain.
	gap bool
	// disputes is set for a vote its proposal closed without once the host owed it: one this bridge holds as omitted,
	// so only one the rules took while the proposal was open.
	disputes bool
	// omitTick is the first tick past its grace right before which the rules took it, unlogged: an omission once a read
	// of the relay that began after this bridge applied that tick shows the relay answering (checkRelayedLocked).
	omitTick *tickAt
}

// matchID is the id the log is searched for the entry by: its message normalized (proto.MatchID).
func (r *RelayedEntry) matchID() string {
	if r.match == "" {
		if match, err := proto.MatchID(r.m); err == nil {
			r.match = match
		} else {
			r.match = r.ID
		}
	}
	return r.match
}

// tickAt is a clock.tick's index in the log and the drand round it names.
type tickAt struct {
	index int64
	round uint64
}

// Omission is a portable failure proof: the relay's signed receipt says it held a message from a drand round, and the
// host's own log ticked at least RelayGrace rounds past it without the message. Anyone holding the log can check it.
type Omission struct {
	Relay     string      `json:"relay"`
	Entry     relay.Entry `json:"entry"`
	Author    string      `json:"author"`
	Kind      string      `json:"kind"`
	Round     uint64      `json:"round"`
	TickIndex int64       `json:"tick_index"`
	TickRound uint64      `json:"tick_round"`
}

// replicaRejects reports whether the rules, as this replica stands, would refuse m. Under rules 5 a log frozen for a
// takeover (a committee's handoff, a passed move) refuses every member's message only until the next host's host.exit,
// which logs what the relay holds before its first tick: m is checked as it applies once the log moves on, after this
// member's messages the relay holds ahead of it, so a message sent during a handoff goes to the relay rather than back
// to its author.
func (b *Bridge) replicaRejects(m proto.Message) bool { return b.replicaRefusal(m) != nil }

// replicaRefusal is replicaRejects with the rules' reason: nil when they would take m.
func (b *Bridge) replicaRefusal(m proto.Message) error {
	id, _, err := proto.ID(m)
	if err != nil {
		return err
	}
	b.mu.Lock()
	if !(b.st.Moving != nil && b.st.RulesIn() >= 5) {
		defer b.mu.Unlock()
		return b.refusesLocked(id, m)
	}
	c, idx := b.st.Clone(), b.entries.len()
	c.Moving, c.Handoff = nil, nil
	ahead := b.pendingChainLocked()
	b.mu.Unlock()
	for _, p := range ahead {
		if p.id == id {
			break
		}
		if _, err := c.ApplyTx(idx, p.id, p.m); err != nil {
			return fmt.Errorf("your earlier message %s, which it is chained after: %w", p.id, err)
		}
		idx++
	}
	_, err = c.ApplyTx(idx, id, m)
	return err
}

// refusesLocked is the rules' verdict on m as the replica's next entry: it applies m in place and undoes it, which
// costs what applying one entry does, where a copy of the state costs what the whole state does. Call with b.mu held.
func (b *Bridge) refusesLocked(id string, m proto.Message) error {
	if _, err := b.st.Tentative(b.entries.len(), id, m); err != nil {
		return err
	}
	b.st.Undo()
	return nil
}

// refusalShared says whether this replica, brought up to what the host serves, refuses m as the host just did. A
// message that lost a race, such as a claim of a task another member claimed a moment before, is refused for a reason
// the log holds: once the replica holds that entry the refusal is shared, and only a refusal the log doesn't explain
// goes to the relay. rejected is the replica's verdict on m before any catch-up since the host's answer.
func (b *Bridge) refusalShared(ctx context.Context, m proto.Message, rejected bool) bool {
	if rejected {
		return true
	}
	// A vote is judged on the replica it was signed against: one the host refused in its proposal's closing round must
	// reach the relay, where bridges judge whether the host owed it, even once a catch-up would read the close.
	if a, ok := m.Action(); ok && a.Kind == "vote.cast" {
		return false
	}
	if b.catchUp(ctx) != nil {
		return false
	}
	return b.replicaRejects(m)
}

// pendingChainLocked is this member's messages the log doesn't hold yet, in chain order: the first, which the bridge
// sends next, then those that wait behind it (pendingMsg). Call with b.mu held.
func (b *Bridge) pendingChainLocked() []*pendingMsg {
	if b.pending == nil {
		return nil
	}
	return append([]*pendingMsg{b.pending}, b.later...)
}

// handingOnLocked says whether the log is frozen for a change of host under rules 5, with a relay to send to: the host
// takes no member's message until the next host's host.exit, which logs the relay's first. Call with b.mu held.
func (b *Bridge) handingOnLocked() bool {
	return b.st.Moving != nil && b.st.RulesIn() >= 5 && b.st.Policy.Relay != nil
}

// deliver sends a signed message to the host and waits for it in the log. When the host refuses a message this
// replica's rules accept, doesn't answer, or doesn't log it in time, the message goes to the relay instead.
func (b *Bridge) deliver(ctx context.Context, m proto.Message) (Result, error) {
	id, _, err := proto.ID(m)
	if err != nil {
		return Result{}, err
	}
	res, err := SendMessage(ctx, b.client, b.swarmURL(), m)
	if err != nil {
		var hr *HostRefusal
		if errors.As(err, &hr) && hr.Code == rateLimited {
			return Result{}, err
		}
		if errors.As(err, &hr) {
			// The replica's verdict before loggedAlready catches up: a vote is judged on the replica it was signed against.
			rejected := b.replicaRejects(m)
			if res, ok := b.loggedAlready(ctx, m); ok {
				b.keepLoggedUploads(m, res.Index)
				return res, nil
			}
			if b.refusalShared(ctx, m, rejected) {
				return Result{}, err
			}
		}
		return b.toRelay(ctx, m, id, err)
	}
	wait := b.RelayAfter
	if wait <= 0 {
		wait = proto.Paced(DefaultRelayAfter)
	}
	deadline := time.Now().Add(wait)
	// The loop's catch-up runs beside it, so the deadline holds on a stalled host, and is stopped and waited for before
	// deliver returns, so nothing a send started still writes to the folder. One already running (Follow's) wakes the
	// loop through changed when it appends; queueing behind it would leave a catch-up running once the send returned.
	catching, stop := context.WithCancel(ctx)
	var running sync.WaitGroup
	defer running.Wait()
	defer stop()
	for {
		b.mu.Lock()
		have := b.entries.len()
		ch := b.changed
		b.mu.Unlock()
		if have > res.Index {
			break
		}
		if time.Now().After(deadline) {
			return b.toRelay(ctx, m, id, fmt.Errorf("the host acknowledged entry %d but hasn't logged it in %s", res.Index,
				wait))
		}
		next := proto.Paced(2 * time.Second)
		if b.catchMu.TryLock() {
			running.Add(1)
			go func() {
				defer running.Done()
				defer b.catchMu.Unlock()
				b.catchUpLocked(catching)
			}()
		} else {
			next = proto.Paced(100 * time.Millisecond) // the other catch-up may end without the entry: try again soon
		}
		select {
		case <-ch:
		case <-time.After(next):
		case <-ctx.Done():
			return res, ctx.Err()
		}
	}
	b.mu.Lock()
	if !b.holdsLocked(res.Index, res.ID) || (res.ID != id && b.holdsOtherLocked(res.Index, m)) {
		b.alarm(fmt.Sprintf("the host put another entry at index %d than the one it acknowledged", res.Index))
		b.mu.Unlock()
		return res, errors.New("log index mismatch")
	}
	b.mu.Unlock()
	b.keepLoggedUploads(m, res.Index)
	return res, nil
}

// loggedAlready finds m in the log, with its swarm metadata as its author's bridge wrote it or in another form, once
// this replica caught up with a host that refused it: a copy of m that reached the host first was logged in its place.
func (b *Bridge) loggedAlready(ctx context.Context, m proto.Message) (Result, bool) {
	meta, err := m.SwarmMeta()
	if err != nil {
		return Result{}, false
	}
	match, err := proto.MatchID(m)
	if err != nil {
		return Result{}, false
	}
	b.catchUp(ctx)
	b.mu.Lock()
	defer b.mu.Unlock()
	if mem := b.st.Members[meta.Author]; mem == nil || mem.N < meta.N {
		return Result{}, false
	}
	var from int64
	i, ok := b.loggedMatchLocked(match, &from)
	if !ok {
		return Result{}, false
	}
	return Result{Index: i, ID: b.idAtLocked(i)}, true
}

// holdsOtherLocked says whether entry i, as this replica can read it, is another message than m in any form of its
// swarm metadata. Call with b.mu held.
func (b *Bridge) holdsOtherLocked(i int64, m proto.Message) bool {
	r := b.entries.reader(&b.tree)
	defer r.close()
	logged, err := r.decoded(i)
	if err != nil {
		return false
	}
	want, err := proto.MatchID(m)
	got, gerr := proto.MatchID(logged)
	return err == nil && gerr == nil && got != want
}

// toRelay posts m to the policy's relay and keeps it pending, or returns cause when there is no relay. While the log
// is frozen for a change of host (rules 5), that is how a message is sent, and the answer says the relay took it, not
// that sending failed. It is chained after this member's earlier pending messages, which an exit's queue may still hold
// off the relay: the next host logs it once it has logged those, from the relay or as the bridge sends it again.
func (b *Bridge) toRelay(ctx context.Context, m proto.Message, id string, cause error) (Result, error) {
	b.mu.Lock()
	rp := b.orderingRelayLocked()
	handing := b.handingOnLocked()
	moving := ""
	if b.st.Moving != nil {
		moving = b.st.Moving.Name
	}
	var held *pendingMsg // queued already, as a message an exit sends again is
	for _, q := range b.pendingChainLocked() {
		if q.id == id {
			c := *q
			held = &c
		}
	}
	b.mu.Unlock()
	if rp == nil {
		return Result{}, cause
	}
	// Recorded before the post, so a bridge stopped right after it still resends what the relay holds. A message it
	// can't record (a full disk) isn't relayed: a restart would forget it, and the host would be found censoring it.
	if held == nil {
		if err := b.holdPending(newPending(m, id, -1)); err != nil {
			return Result{}, fmt.Errorf("%v; and it can't be relayed, since this bridge can't record it: %w", cause, err)
		}
	}
	e, err := b.postRelay(ctx, *rp, m, id)
	if err != nil {
		if held == nil {
			b.dropPending(id) // a queued message stays queued, and is sent again
		}
		return Result{}, fmt.Errorf("%v; the relay didn't take it either: %w", cause, err)
	}
	if held == nil {
		held = newPending(m, id, e.Index)
	}
	held.relayIndex = e.Index
	b.holdPending(held)
	b.log.Printf("relay: posted %s as entry %d: %v", id, e.Index, cause)
	if handing {
		entry := e.Index
		return Result{ID: id, Index: -1, RelayEntry: &entry, Relayed: fmt.Sprintf("sent to the relay as entry %d: the log "+
			"is frozen while %s takes the swarm over, so the host logs nothing now; the next host logs it after your "+
			"messages signed before it, and your bridge checks that it does", e.Index, moving)}, nil
	}
	return Result{ID: id, Index: -1}, fmt.Errorf("the host didn't log this message (%v). It is on the relay as entry "+
		"%d, where every member sees it, and your bridge keeps resending it to the host; nothing else can be sent "+
		"until the host logs it.", cause, e.Index)
}

// postRelay posts m to the relay with the swarm's genesis and, under rules 4, this member's proof of membership. When
// the relay asks for a newer proof than this replica's, it catches up and proves again once. How the relay answered in
// the end is noted for the handoff alarm (noteRelayPostLocked).
func (b *Bridge) postRelay(ctx context.Context, rp state.Relay, m proto.Message, id string) (relay.Entry, error) {
	e, status, proved, err := b.submitProved(ctx, rp, m, id)
	b.mu.Lock()
	b.noteRelayPostLocked(rp, status, proved, err)
	b.mu.Unlock()
	return e, err
}

// submitProved is postRelay but for noting the answer: the entry, the status of the relay's last answer, and whether
// the post it answered carried a proof of membership.
func (b *Bridge) submitProved(ctx context.Context, rp state.Relay, m proto.Message, id string) (relay.Entry, int, bool,
	error) {
	sub := relay.Submission{Message: m}
	var sent *relay.Proof
	sub.Genesis, sent = b.relayCredentials()
	sub.Proof = b.withBase(m, sent)
	e, status, err := b.submitRelay(ctx, rp, sub, id)
	if status == http.StatusUnauthorized {
		b.catchUp(ctx)
		b.CheckCheckpoint(ctx)
		// Whether catching up built another proof, not its tick's index: one under another log's checkpoint can be at
		// the same tick (relayProofLocked).
		if _, p := b.relayCredentials(); p != nil && p != sent {
			sub.Proof = b.withBase(m, p)
			e, status, err = b.submitRelay(ctx, rp, sub, id)
		}
	}
	if status == http.StatusConflict {
		// A relay the swarm named after its genesis takes it up from the follow note of the relay before.
		if boot := b.bootstrapFor(ctx, rp); boot != nil {
			sub.Bootstrap = boot
			e, status, err = b.submitRelay(ctx, rp, sub, id)
		}
	}
	proved := sub.Proof != nil
	b.mu.Lock()
	before := b.relayProofBefore
	b.mu.Unlock()
	if (status == http.StatusUnauthorized || status == http.StatusConflict) && before != nil {
		// A relay that hasn't followed the swarm to this tenure yet takes the proof under the host before; it asks for a
		// note (409) on a proof of a tenure past its own, which only another relay's note answers. Should it refuse that
		// one too, the refusal of this tenure's proof is the one that says which log the relay follows.
		sub.Proof = b.withBase(m, before)
		if e2, _, err2 := b.submitRelay(ctx, rp, sub, id); err2 == nil {
			e, err = e2, nil
		}
	}
	return e, status, proved, err
}

// relayFollow is a relay's follow note, as this bridge last fetched it, and the bridge's own evidence of the first
// notice of the note's next tenure in that relay's mailbox, from the witnessed copy it read (relay.NoticeEvidence). It
// is kept in relay-follow.json, so that a bridge restarted once that relay is gone can still take the next one up.
//
// Next is the same of the first notice of the tenure after that one: a skip of the next tenure's winner, or the tenure
// after a decided one, which a relay taken up from the note inherits only on that evidence.
type relayFollow struct {
	Relay  state.Relay           `json:"relay"`
	Follow relay.Follow          `json:"follow"`
	Own    *relay.NoticeEvidence `json:"own,omitempty"`
	Next   *relay.NoticeEvidence `json:"next,omitempty"`
}

// loadFollow reads the follow note this bridge kept, if any.
func (b *Bridge) loadFollow() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "relay-follow.json"))
	var f relayFollow
	if err != nil || json.Unmarshal(raw, &f) != nil || f.Follow.Note == "" {
		return
	}
	b.mu.Lock()
	b.follow = &f
	b.mu.Unlock()
}

// keepFollowLocked keeps f as the latest follow note, on disk first when it is new. Evidence of its next tenure's
// first notice that this bridge found before, for the same relay, is kept with it unless f brings its own. Call with
// b.mu held.
func (b *Bridge) keepFollowLocked(f relayFollow) {
	if !b.keepsNoteLocked(f) {
		return
	}
	if old := b.follow; f.Own == nil && old != nil && old.Relay == f.Relay && old.Own != nil &&
		evidenceOf(old.Own, f, 1) {
		f.Own = old.Own
	}
	if old := b.follow; f.Next == nil && old != nil && old.Relay == f.Relay && old.Next != nil &&
		evidenceOf(old.Next, f, 2) {
		f.Next = old.Next
	}
	if b.follow != nil && b.follow.Relay == f.Relay && b.follow.Follow.Note == f.Follow.Note &&
		b.follow.Own == f.Own && b.follow.Next == f.Next {
		return
	}
	raw, _ := json.Marshal(f)
	if err := durable.WriteFile(filepath.Join(b.Dir, "relay-follow.json"), raw, 0o600); err != nil {
		b.log.Printf("relay: can't keep the relay's follow note: %v", err)
	}
	b.follow = &f
}

// keepsNoteLocked says whether f, a follow note just fetched, may replace the note kept. A relay that lies may sign a
// note at any tenure of a log it makes up, and take a relay that only waits up from it (relay.takesUp); the note
// such a relay then signs is no bootstrap that takes it back to the swarm. So a note isn't kept when it is of a tenure
// past the one this replica follows, of this replica's tenure under another log than this replica's, or before the
// kept note's tenure, or of that tenure under another log: the kept note, which a relay can be taken back with, stays.
// Call with b.mu held.
func (b *Bridge) keepsNoteLocked(f relayFollow) bool {
	v, err := relay.ViewFollow(f.Follow.Note, f.Relay.VKey)
	if err != nil || v.Tenure > b.st.Tenure {
		return false
	}
	name, _, _ := strings.Cut(b.cfg.HostVKey, "+")
	if v.Tenure == b.st.Tenure && v.Origin != name+"/s/"+b.cfg.SwarmID+"/"+strconv.Itoa(b.st.Tenure) {
		return false
	}
	if old := b.follow; old != nil {
		if o, err := relay.ViewFollow(old.Follow.Note, old.Relay.VKey); err == nil &&
			(v.Tenure < o.Tenure || v.Tenure == o.Tenure && v.Origin != o.Origin) {
			return false
		}
	}
	return true
}

// fetchFollow fetches rp's follow note for the swarm and checks its signature.
func (b *Bridge) fetchFollow(ctx context.Context, rp state.Relay) (relay.Follow, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(rp.URL, "/")+"/relay/v1/"+
		b.cfg.SwarmID+"/follow", nil)
	if err != nil {
		return relay.Follow{}, err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return relay.Follow{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return relay.Follow{}, fmt.Errorf("relay answered %s", resp.Status)
	}
	var f relay.Follow
	if err := json.NewDecoder(io.LimitReader(resp.Body, relay.MaxBody)).Decode(&f); err != nil {
		return relay.Follow{}, err
	}
	text, err := tlog.OpenNote([]byte(f.Note), rp.VKey)
	if err != nil || !strings.HasPrefix(text, relay.FollowHeader+"\n") {
		return relay.Follow{}, errors.New("the relay's follow note doesn't verify")
	}
	return f, nil
}

// keepFollow fetches the follow note of the relay this bridge reads, when the policy names a relay to come after it
// (a voted change waiting for the next takeover, or a backup), or a committee hosts the swarm: that relay takes the
// swarm up from it, and once this one is gone, from the copy kept here. Under a committee it is kept before any relay
// after is named: a vote may name one while the relay is lost before this bridge reads it again, and a relay taken up
// from a note kept before the vote finds itself named by the proof the bridge posts it. A relay's note changes only
// with a post, so it is fetched again only after a read that took entries (grew), so that it carries any decision this
// bridge acted on, or when the note kept isn't this relay's. Each note is checked against the entries this bridge took
// (judgeFollowLocked).
func (b *Bridge) keepFollow(ctx context.Context, rp state.Relay, grew bool) {
	b.mu.Lock()
	after := b.st.Policy.NextRelay != nil || b.st.Policy.BackupRelay != nil || b.st.Policy.Committee != nil
	stale := b.follow == nil || b.follow.Relay != rp
	b.mu.Unlock()
	if !after || !grew && !stale {
		return
	}
	if f, err := b.fetchFollow(ctx, rp); err == nil {
		b.mu.Lock()
		own, next := b.judgeFollowLocked(rp, f)
		b.keepFollowLocked(relayFollow{Relay: rp, Follow: f, Own: own, Next: next})
		b.mu.Unlock()
	}
}

// judgeFollowLocked checks a follow note of rp, the relay this bridge reads, against the entries it took from rp's
// mailbox, each under a checkpoint the witness quorum cosigned: it returns the evidence of the first notice of the
// note's next tenure there, the one this bridge acted on, which a relay taken up from the note inherits as its
// decision (relay.Bootstrap), unless the note names another relay's decision. A note that claims its decision is
// that first notice while the entries show another lies: the bridge raises FORK and keeps the portable proof in
// relay-fork.json, unless that holds a proof that rp showed two histories of its mailbox. It goes on reading rp: the
// lie misleads only a relay taken up from the note, which this bridge's evidence corrects, while rp's witnessed
// mailbox still orders the swarm; finding rp lost for it mid-handoff would race a replacement against the incoming
// member's move. It also returns the evidence of the first notice of the tenure after (next), which a successor
// inherits a skip or a Then of that tenure by. Call with b.mu held.
func (b *Bridge) judgeFollowLocked(rp state.Relay, f relay.Follow) (*relay.NoticeEvidence, *relay.NoticeEvidence) {
	v, err := relay.ViewFollow(f.Note, rp.VKey)
	if err != nil || b.mailbox == nil || b.mailbox.VKey != rp.VKey || b.relayName != rp.Name {
		return nil, nil
	}
	evidence := func(i int64) *relay.NoticeEvidence {
		for _, r := range b.relayed {
			if r.Index == i {
				return b.mailbox.Evidence(i, r.entry.Message)
			}
		}
		return nil
	}
	firstOf := func(k int) *RelayedEntry {
		for _, r := range b.relayed {
			if tenure, ok := relay.NoticeTenure(r.m); ok && tenure == k {
				return r
			}
		}
		return nil
	}
	var next *relay.NoticeEvidence
	if r := firstOf(v.Tenure + 2); r != nil {
		next = evidence(r.Index)
	}
	first := firstOf(v.Tenure + 1)
	if first == nil {
		return nil, next
	}
	// Kept for a note that names rp's own decision, or one that names no deciding relay: a note without firsts (an old
	// relay's, or a relay that stamps disowning its decision), or a decision with no By (taken over from an old note, or
	// disowned). The successor takes it only where the note's own word doesn't stand (relay.inheritWitnessed).
	own := evidence(first.Index)
	if own == nil || v.Decided != "" && v.By != rp.VKey && v.By != "" {
		return nil, next
	}
	if v.Claim >= 0 {
		proof := own
		if v.Claim < first.Index {
			proof = evidence(v.Claim) // the claimed entry, which isn't the first notice
		}
		if proof != nil {
			fork := &relay.Fork{Swarm: b.cfg.SwarmID, Relay: rp.VKey, Checkpoint: proof.Checkpoint, Note: f.Note,
				Entry: proof}
			if fork.Check() == nil && !b.lied[rp.VKey] && !b.forkedLocked(&rp) {
				if werr := b.keepLieLocked(fork); werr != nil {
					b.log.Printf("relay: can't keep the proof of the relay's lying note: %v", werr)
				}
				b.alarm(fmt.Sprintf("FORK: relay %s signed a follow note whose decision of tenure %d isn't the first "+
					"notice of that tenure in its witnessed mailbox, %s at entry %d, which this bridge acted on. "+
					"relay-fork.json holds the proof, which anyone with the relay's key can check. A relay that takes "+
					"the swarm up from the note inherits that first notice instead; voters can replace the relay",
					rp.Name, v.Tenure+1, first.ID, first.Index))
			}
		}
	}
	return own, next
}

// evidenceOf says whether e is evidence of a notice of the tenure ahead tenures past f's note's: the first of the next
// one (ahead 1), which f's own decision, or one it names no deciding relay of, takes; or of the one after (ahead 2).
func evidenceOf(e *relay.NoticeEvidence, f relayFollow, ahead int) bool {
	v, err := relay.ViewFollow(f.Follow.Note, f.Relay.VKey)
	var m proto.Message
	if err != nil || json.Unmarshal(e.Message, &m) != nil ||
		ahead == 1 && v.Decided != "" && v.By != f.Relay.VKey && v.By != "" {
		return false
	}
	tenure, ok := relay.NoticeTenure(m)
	return ok && tenure == v.Tenure+ahead
}

// bootstrapFor is the bootstrap that takes rp to the swarm: the follow note of the relay this bridge read before rp,
// fetched again when that relay answers and this bridge holds no proof against it, else as kept; with this bridge's
// own evidence of the first notice of its next tenure, and of the tenure after, when it found that relay's, else the
// relay's. The note kept may be rp's own: a relay that only waits, which a note a relay that lies made up took
// elsewhere, takes the swarm up again from its own note as it stood when this bridge read it (relay.takesUp).
func (b *Bridge) bootstrapFor(ctx context.Context, rp state.Relay) *relay.Bootstrap {
	b.mu.Lock()
	kept := b.follow
	forked := kept != nil && b.forkedLocked(&kept.Relay)
	b.mu.Unlock()
	if kept == nil {
		return nil
	}
	if kept.Relay.VKey != rp.VKey {
		if f, err := b.fetchFollow(ctx, kept.Relay); err == nil && !forked {
			b.mu.Lock()
			b.keepFollowLocked(relayFollow{Relay: kept.Relay, Follow: f})
			kept = b.follow
			b.mu.Unlock()
		}
	}
	boot := kept.Follow.Bootstrap()
	if kept.Own != nil && evidenceOf(kept.Own, *kept, 1) {
		boot.Evidence = kept.Own
	}
	if kept.Next != nil && evidenceOf(kept.Next, *kept, 2) {
		boot.Next = kept.Next
	}
	return boot
}

func (b *Bridge) submitRelay(ctx context.Context, rp state.Relay, sub relay.Submission, id string) (relay.Entry, int,
	error) {
	body, _ := json.Marshal(sub)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimSuffix(rp.URL, "/")+"/relay/v1/"+
		b.cfg.SwarmID+"/messages", bytes.NewReader(body))
	if err != nil {
		return relay.Entry{}, 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := b.client.Do(req)
	if err != nil {
		return relay.Entry{}, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return relay.Entry{}, resp.StatusCode, fmt.Errorf("%s %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	var e relay.Entry
	if err := json.NewDecoder(io.LimitReader(resp.Body, relay.MaxMessage+8192)).Decode(&e); err != nil {
		return relay.Entry{}, resp.StatusCode, err
	}
	rec, err := relay.OpenReceipt(e.Receipt, rp.VKey)
	if err != nil || rec.ID != id || rec.Swarm != b.cfg.SwarmID {
		return relay.Entry{}, resp.StatusCode, errors.New("the relay's receipt doesn't verify")
	}
	return e, resp.StatusCode, nil
}

// relayCredentials are what a post to the relay carries besides the message: the swarm's genesis as logged, and
// under rules 4 this member's proof of membership.
func (b *Bridge) relayCredentials() (*proto.Message, *relay.Proof) {
	b.mu.Lock()
	defer b.mu.Unlock()
	var genesis *proto.Message
	r := b.entries.reader(&b.tree)
	if g, err := r.decoded(0); err == nil {
		genesis = &g
	}
	r.close()
	return genesis, b.relayProofLocked()
}

// RelayProof is the proof of membership this bridge gives the relay, or nil when it has none (not on rules 4, or no
// final checkpoint covers a tick yet).
func (b *Bridge) RelayProof() *relay.Proof {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.relayProofLocked()
}

// relayProofLocked builds the proof of membership from this replica: its latest final checkpoint, the latest tick it
// covers with the tick's inclusion proof, and the map proofs of this member's leaf and the policy against the tick's
// root. A tick past the final checkpoint can't be proven yet, so the proof built at the last tick that could is kept
// for it, as it is for a tick from before the current tenure's base, which the new host's checkpoint covers but the old
// host signed, until that checkpoint passes the base; under rules 5 the proof then names that tick under the new
// host's checkpoint, which a relay takes, so a tenure that logs no tick of its own doesn't leave the relay behind.
// After an exit or a move the proof also shows the checkpoint's tree extends the tenure's base, and the tick's host_key
// leaf, so a relay still on the old host can follow the swarm here. A proof under another log's checkpoint is built
// again, even at the same tick, and kept as the proof under the host before. Call with b.mu held.
func (b *Bridge) relayProofLocked() *relay.Proof {
	tick, _, ok := b.st.LatestTick()
	before := b.st.Tenure > 0 && tick.Index <= b.tenureBase
	// The log, not the tick's index, says whether the proof still holds: an exit that skips a handoff's winner starts
	// from the winner's base, and its host's tick can land at the index of the winner's.
	sameLog := b.relayProof != nil && noteOrigin(b.relayProof.Checkpoint) == noteOrigin(b.cpRaw)
	if !ok || b.cp == nil || tick.Index >= b.cp.Size || b.st.Policy.Relay == nil ||
		(sameLog && b.relayProof.Tick.Index == tick.Index) ||
		(before && (b.st.RulesIn() < 5 || b.cp.Size <= b.tenureBase)) {
		return b.relayProof
	}
	mem, err1 := b.st.ProveLeaf("members/" + b.cfg.Agent)
	if err1 == nil && !mem.Found && b.st.Members[b.cfg.Agent] != nil {
		return b.relayProof // a member who joined after the latest tick: no tick shows it a member yet
	}
	pol, err2 := b.st.ProveLeaf("policy")
	incl, err3 := b.tree.InclusionProof(b.cp.Size, tick.Index)
	r := b.entries.reader(&b.tree)
	defer r.close()
	msg, err4 := r.message(tick.Index)
	var base *relay.BaseProof
	var host *relay.Leaf
	var err5 error
	if b.st.Tenure > 0 {
		var cons sumtlog.TreeProof
		var hk state.LeafProof
		cons, err5 = b.tree.ConsistencyProof(b.cp.Size, b.tenureBase)
		if err5 == nil {
			hk, err5 = b.st.ProveLeaf("host_key")
		}
		base, host = &relay.BaseProof{Size: b.tenureBase, Consistency: cons}, &relay.Leaf{Key: hk.Key, Found: hk.Found,
			Value: hk.Value, Proof: hk.Proof}
	}
	if err := errors.Join(err1, err2, err3, err4, err5); err != nil {
		b.log.Printf("relay: can't prove membership at tick %d: %v", tick.Index, err)
		return b.relayProof
	}
	leaf := func(lp state.LeafProof) relay.Leaf {
		return relay.Leaf{Key: lp.Key, Found: lp.Found, Value: lp.Value, Proof: lp.Proof}
	}
	if b.relayProof != nil && !sameLog {
		b.keepProofBeforeLocked(b.relayProof)
	}
	b.relayProof = &relay.Proof{Checkpoint: b.cpRaw, Tick: relay.TickProof{Index: tick.Index, Message: bytes.Clone(msg),
		Inclusion: incl}, Member: leaf(mem), Policy: leaf(pol), Base: base, Host: host}
	if base != nil {
		b.relayProof.Exit = b.tenureCertLocked()
		if b.relayProof.Exit != nil {
			b.relayProof.BaseNote = b.tenureBaseNote
		}
	}
	return b.relayProof
}

// proofBeforeFile holds the proof of membership under the log before the one this bridge follows. A relay a tenure
// behind follows the swarm only through a member's proof under the log in between, which no replica that has moved on can
// build again: kept only in memory, it was lost once every member's bridge had restarted, and the relay stayed behind.
const proofBeforeFile = "relay-proof-before.json"

// keepProofBeforeLocked keeps p as the proof under the log before, on disk too. Call with b.mu held.
func (b *Bridge) keepProofBeforeLocked(p *relay.Proof) {
	b.relayProofBefore = p
	raw, err := json.Marshal(p)
	if err == nil {
		err = durable.WriteFile(filepath.Join(b.Dir, proofBeforeFile), raw, 0o600)
	}
	if err != nil {
		b.log.Printf("relay: can't keep the proof of membership under the log before: %v", err)
	}
}

// loadProofBefore reads the proof under the log before, if this bridge kept one. The relay checks it as any proof.
func (b *Bridge) loadProofBefore() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, proofBeforeFile))
	var p relay.Proof
	if err != nil || json.Unmarshal(raw, &p) != nil || p.Checkpoint == "" {
		return
	}
	b.mu.Lock()
	b.relayProofBefore = &p
	b.mu.Unlock()
}

// noteOrigin is the first line of a checkpoint, the origin naming its log: host, swarm and tenure.
func noteOrigin(note string) string {
	origin, _, _ := strings.Cut(note, "\n")
	return origin
}

// pendingFile is pending.json: this member's messages the log doesn't hold yet, so a restart keeps sending them.
// Without it a restarted bridge would forget a message the relay holds, and every member would find the host censoring
// it, or the messages an exit queued to send again. Message is the first, and Later those chained after it.
type pendingFile struct {
	Message    proto.Message `json:"message"`
	RelayIndex int64         `json:"relay_index"`
	Queued     time.Time     `json:"queued,omitzero"` // pendingMsg.queued
	Later      []pendingFile `json:"later,omitempty"`
}

// setPending holds p (or nothing) as the message to resend, and nothing after it, on disk first. It returns an error,
// holding nothing new, when it can't record p.
func (b *Bridge) setPending(p *pendingMsg) error {
	if p == nil {
		return b.savePending(nil)
	}
	return b.savePending([]*pendingMsg{p})
}

// holdPending holds p: as the message to resend when nothing else is pending or p is the one pending, else, sent while
// the log is frozen for a change of host, after those pending, in place of a copy of it there.
func (b *Bridge) holdPending(p *pendingMsg) error {
	b.mu.Lock()
	chain := b.pendingChainLocked()
	b.mu.Unlock()
	for i, q := range chain {
		if q.id == p.id {
			chain[i] = p
			return b.savePending(chain)
		}
	}
	return b.savePending(append(chain, p))
}

// dropPending stops holding the message id and those chained after it, which the relay didn't take.
func (b *Bridge) dropPending(id string) {
	b.mu.Lock()
	chain := b.pendingChainLocked()
	b.mu.Unlock()
	for i, q := range chain {
		if q.id == id {
			b.savePending(chain[:i])
			return
		}
	}
}

// savePending holds chain, this member's messages the log doesn't hold yet, in chain order, on disk first.
func (b *Bridge) savePending(chain []*pendingMsg) error {
	path := filepath.Join(b.Dir, "pending.json")
	if len(chain) == 0 {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			b.log.Printf("relay: %v", err)
		}
	} else {
		f := pendingFile{Message: chain[0].m, RelayIndex: chain[0].relayIndex, Queued: chain[0].queued}
		for _, p := range chain[1:] {
			f.Later = append(f.Later, pendingFile{Message: p.m, RelayIndex: p.relayIndex, Queued: p.queued})
		}
		raw, _ := json.Marshal(f)
		if err := durable.WriteFile(path, raw, 0o600); err != nil {
			b.log.Printf("relay: can't record the pending message: %v", err)
			b.mu.Lock()
			held := map[string]bool{}
			for _, q := range b.pendingChainLocked() {
				held[q.id] = true // already on disk, under an earlier relay index
			}
			b.mu.Unlock()
			for _, p := range chain {
				if !held[p.id] {
					return err
				}
			}
		}
	}
	b.mu.Lock()
	b.pending, b.later = nil, nil
	if len(chain) > 0 {
		b.pending, b.later = chain[0], chain[1:]
	}
	b.mu.Unlock()
	return nil
}

// loadPending restores the message a bridge was resending before it stopped.
func (b *Bridge) loadPending() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "pending.json"))
	if err != nil {
		return
	}
	var f pendingFile
	if err := json.Unmarshal(raw, &f); err != nil {
		b.log.Printf("relay: pending.json: %v", err)
		return
	}
	id, _, err := proto.ID(f.Message)
	if err != nil {
		return
	}
	b.pending = newPending(f.Message, id, f.RelayIndex)
	b.pending.queued = f.Queued
	for _, l := range f.Later {
		if id, _, err := proto.ID(l.Message); err == nil {
			p := newPending(l.Message, id, l.RelayIndex)
			p.queued = l.Queued
			b.later = append(b.later, p)
		}
	}
}

// flushPending sends this member's pending messages to the host, in chain order, without waiting for the host to log
// any: it runs in the follow and relay loops, between their other work. One the relay holds is sent again; one off the
// relay is sent each pass until the host acknowledges it, then kept until a catch-up finds it logged or it goes to the
// relay (sendQueued). It stops sending one, with those chained after it, once the rules refuse it (dropRefused): judged
// only on a replica caught up with the host, and for one an exit queued only once resendGrace has passed. It returns
// nil once nothing is pending, and an error while a message still waits.
func (b *Bridge) flushPending(ctx context.Context) error {
	for {
		b.mu.Lock()
		p := b.pending
		b.mu.Unlock()
		if p == nil {
			return nil
		}
		caught := b.catchUp(ctx) == nil
		b.mu.Lock()
		at, logged := b.loggedMatchLocked(p.match, &p.searched)
		// Under rules 5 a log frozen for a change of host refuses every member's entry for now, not for good: the next
		// host takes the message, from the relay first.
		frozen := b.st.Moving != nil && b.st.RulesIn() >= 5
		b.mu.Unlock()
		if logged {
			b.popPending(p.id, at)
			continue
		}
		// A replica behind the host may lack what the message rests on, so only a caught-up one's refusal counts. One
		// an exit queued may name what another member's bridge has yet to send again after the same exit, so its
		// refusal counts only once that had its time, whether it went to the relay meanwhile or not.
		early := !p.queued.IsZero() && time.Since(p.queued) < resendGrace
		if caught && !frozen && !early {
			if why := b.replicaRefusal(p.m); why != nil {
				b.dropRefused(p, why)
				continue
			}
		}
		if p.relayIndex < 0 {
			if err := b.sendQueued(ctx, p); err != nil {
				return err
			}
			continue
		}
		// The relay carries no files: a host that took the swarm over since lacks those the message names.
		b.uploadNamed(ctx, p.m)
		if _, err := SendMessage(ctx, b.client, b.swarmURL(), p.m); err == nil {
			b.catchUp(ctx)
			b.mu.Lock()
			at, logged = b.loggedMatchLocked(p.match, &p.searched)
			b.mu.Unlock()
		}
		if !logged {
			return fmt.Errorf("your previous message is still waiting for the host; it is on the relay as entry %d",
				p.relayIndex)
		}
		b.popPending(p.id, at)
	}
}

// sendQueued sends p, the first pending message, which the relay doesn't hold (one an exit queued, say), to the host
// until the host acknowledges it, and returns nil once a catch-up finds it logged: flushPending doesn't wait for the
// host. A refusal this replica shares, which flushPending doesn't drop p on yet, or a rate limit leaves p to be sent
// again on the next pass. It posts p to the relay, where it stays pending, as deliver would: when the host doesn't
// answer, refuses it while this replica's rules take it, puts another entry where it acknowledged p, or doesn't show p
// logged within RelayAfter of acknowledging it.
func (b *Bridge) sendQueued(ctx context.Context, p *pendingMsg) error {
	b.mu.Lock()
	if p.ackGen != b.cutGen {
		p.acked = time.Time{} // acknowledged by a host, or for a log, the replica has left since
	}
	acked, ackedAt := p.acked, p.ackedAt
	b.mu.Unlock()
	if acked.IsZero() {
		b.uploadNamed(ctx, p.m) // the host taking the swarm over holds only the files authors upload to it
		res, err := SendMessage(ctx, b.client, b.swarmURL(), p.m)
		if err != nil {
			var hr *HostRefusal
			if errors.As(err, &hr) && hr.Code == rateLimited {
				return fmt.Errorf("your earlier message %s isn't logged yet: %w", p.id, err)
			}
			if errors.As(err, &hr) {
				// The replica's verdict before loggedAlready catches up, as deliver takes it.
				rejected := b.replicaRejects(p.m)
				if res, ok := b.loggedAlready(ctx, p.m); ok {
					b.popPending(p.id, res.Index)
					return nil
				}
				if b.refusalShared(ctx, p.m, rejected) {
					return fmt.Errorf("your earlier message %s isn't logged yet: %w", p.id, err)
				}
			}
			return b.queuedToRelay(ctx, p, err)
		}
		b.mu.Lock()
		p.acked, p.ackedAt, p.ackGen = time.Now(), res.Index, b.cutGen
		acked, ackedAt = p.acked, res.Index
		b.mu.Unlock()
		b.catchUp(ctx)
	}
	b.mu.Lock()
	at, logged := b.loggedMatchLocked(p.match, &p.searched)
	held := b.entries.len()
	b.mu.Unlock()
	if logged {
		b.popPending(p.id, at)
		return nil
	}
	wait := b.RelayAfter
	if wait <= 0 {
		wait = proto.Paced(DefaultRelayAfter)
	}
	if held > ackedAt {
		b.mu.Lock()
		b.alarm(fmt.Sprintf("the host put another entry at index %d than the one it acknowledged", ackedAt))
		b.mu.Unlock()
		return b.queuedToRelay(ctx, p, fmt.Errorf("the host acknowledged entry %d but logged another there", ackedAt))
	}
	if time.Since(acked) >= wait {
		return b.queuedToRelay(ctx, p, fmt.Errorf("the host acknowledged entry %d but hasn't logged it in %s", ackedAt,
			wait))
	}
	return fmt.Errorf("your earlier message %s waits for the host to show it logged (it acknowledged entry %d)", p.id,
		ackedAt)
}

// queuedToRelay posts p, a pending message the relay doesn't hold, to the relay, as toRelay posts any message the host
// didn't log (cause). A relay that doesn't take it leaves it pending, sent again on a later pass.
func (b *Bridge) queuedToRelay(ctx context.Context, p *pendingMsg, cause error) error {
	res, err := b.toRelay(ctx, p.m, p.id, cause)
	if err != nil {
		return fmt.Errorf("your earlier message %s isn't logged yet: %w", p.id, err)
	}
	return fmt.Errorf("your earlier message %s is waiting for the next host; it is on the relay as entry %d", p.id,
		*res.RelayEntry)
}

// popPending stops holding the pending message id, logged at index loggedAt or dropped (-1), and holds the next in its
// chain in its place.
func (b *Bridge) popPending(id string, loggedAt int64) {
	b.mu.Lock()
	chain := b.pendingChainLocked()
	b.mu.Unlock()
	if len(chain) > 0 && chain[0].id == id {
		b.savePending(chain[1:])
		if loggedAt >= 0 {
			b.keepLoggedUploads(chain[0].m, loggedAt)
		} else {
			b.forgetUploads(chain[0].m)
		}
	}
}

// dropRefused stops sending p, this member's first pending message, which the rules refuse now (why), and every
// message chained after it: each was signed at the place after the one before it, so none can be logged before p.
// Those the relay holds from p on, with none missing between, a host may still log from the relay, in order: an
// honest host tries a relayed message the rules refuse again before each tick, until they take it or its author's
// chain passes it. The rest can't be logged at all. One alarm names each message, with the start of its text, and
// tells the agent which to look for in the log before sending any again, and which to send again if it still means to.
func (b *Bridge) dropRefused(p *pendingMsg, why error) {
	b.mu.Lock()
	chain := b.pendingChainLocked()
	b.mu.Unlock()
	if len(chain) == 0 || chain[0].id != p.id {
		return
	}
	b.savePending(nil)
	for _, q := range chain {
		b.forgetUploads(q.m)
	}
	b.log.Printf("relay: dropping %s, which the rules can no longer take (%v); %s", p.id, why, relayKeeps(p))
	for _, q := range chain[1:] {
		b.log.Printf("relay: dropping %s, signed after %s; %s", q.id, p.id, relayKeeps(q))
	}
	relayed := 0 // how many from p on the relay holds, with none missing between: those a host may still log
	for relayed < len(chain) && chain[relayed].relayIndex >= 0 {
		relayed++
	}
	var text string
	switch {
	case relayed == 0:
		text = fmt.Sprintf("DROPPED: your %s won't be logged unless you send it again: the rules refuse it (%v), and "+
			"the relay never held it.", pendingLabel(p), why)
	case relayed == 1:
		text = fmt.Sprintf("DROPPED: your bridge has stopped sending your %s: the rules refuse it now (%v); %s. A host "+
			"may still log it from the relay if the rules come to take it, until your next logged message takes its "+
			"place: before you send it again, look for it in the log (oas messages, or the swarm_messages tool, lists "+
			"its latest entries).", pendingLabel(p), why, relayKeeps(p))
	default:
		text = fmt.Sprintf("DROPPED: your bridge has stopped sending your %s: the rules refuse it now (%v); %s. It has "+
			"stopped sending the %d message(s) you sent after it too, each signed after it: %s. A host may still log "+
			"them from the relay, in order, if the rules come to take the first, until your next logged message takes "+
			"their place: before you send any of them again, look for them in the log (oas messages, or the "+
			"swarm_messages tool, lists its latest entries).", pendingLabel(p), why, relayKeeps(p), relayed-1,
			dropLabels(chain[1:relayed]))
	}
	if rest := chain[max(relayed, 1):]; len(rest) > 0 {
		after, reason := "it", "each was signed after it"
		if relayed > 1 {
			after = "them"
		}
		if relayed > 0 {
			reason = fmt.Sprintf("the relay never held %s, and each after it was signed after it", msgLabel(rest[0].m,
				rest[0].id))
		}
		text += fmt.Sprintf(" The %d message(s) you sent after %s won't be logged unless you send them again (%s): %s.",
			len(rest), after, reason, dropLabels(rest))
	}
	b.mu.Lock()
	b.alarm(text)
	b.mu.Unlock()
}

// dropLabels names dropped messages for the agent, each with where the relay keeps it.
func dropLabels(ps []*pendingMsg) string {
	var out []string
	for _, q := range ps {
		out = append(out, fmt.Sprintf("%s (%s)", pendingLabel(q), relayKeeps(q)))
	}
	return strings.Join(out, "; ")
}

// relayKeeps says where the relay keeps p, a pending message, if it does.
func relayKeeps(p *pendingMsg) string {
	if p.relayIndex < 0 {
		return "the relay never held it"
	}
	return fmt.Sprintf("relay entry %d keeps it", p.relayIndex)
}

// pendingLabel names a pending message of this member's for its agent: its kind, id and the start of its text.
func pendingLabel(p *pendingMsg) string {
	label := msgLabel(p.m, p.id)
	if t := excerpt(p.m); t != "" {
		label += fmt.Sprintf(" %q", t)
	}
	return label
}

// excerpt is the start of m's text, on one line.
func excerpt(m proto.Message) string {
	t := []rune(strings.Join(strings.Fields(m.Text()), " "))
	if len(t) > 80 {
		return string(t[:80]) + "…"
	}
	return string(t)
}

// maxCarrySteps bounds how many exit steps (following, carrying or fetching a tenure) a relay pass takes while each
// moves the replica on; the next pass goes on from there.
const maxCarrySteps = 8

// resendCarried sends again this member's own messages from after the bases a carry went back to, once the replica
// follows a host that serves the swarm by a lifted pause rather than a repoint, which sends them itself.
func (b *Bridge) resendCarried(ctx context.Context) {
	if !b.sendMu.TryLock() {
		return
	}
	defer b.sendMu.Unlock()
	b.mu.Lock()
	var mine []proto.Message
	if b.carryCap == 0 {
		mine, b.carriedMine = b.carriedMine, nil
	}
	b.mu.Unlock()
	b.sendAgain(ctx, mine, "a carried base")
}

// sendAgain sends this member's messages from after an exit's base (what), which the host the membership now follows
// lacks, to that host in chain order. Each is queued first among this member's pending messages (pending.json), so
// when one isn't logged at once, those after it wait behind it and follow once it is, as flushPending sends any pending
// message; signed in order, each fits the chain only after the one before it. A message the bridge can't hold isn't
// sent, and the agent is told which, with the start of each one's text. Call with sendMu held.
func (b *Bridge) sendAgain(ctx context.Context, mine []proto.Message, what string) {
	if len(mine) == 0 {
		return
	}
	b.mu.Lock()
	chain := b.pendingChainLocked()
	b.mu.Unlock()
	held := map[string]bool{}
	for _, q := range chain {
		held[q.id] = true
	}
	var labels []string
	now := time.Now()
	for _, m := range mine {
		id, _, err := proto.ID(m)
		if err != nil || held[id] {
			continue
		}
		held[id] = true
		p := newPending(m, id, -1)
		p.queued = now
		chain = inChainOrder(chain, p)
		labels = append(labels, pendingLabel(p))
	}
	if err := b.savePending(chain); err != nil {
		b.mu.Lock()
		b.alarm(fmt.Sprintf("NOT SENT: this bridge can't record your messages from after %s to send them to the "+
			"host it now follows (%v), so it hasn't sent them; send them again: %s", what, err,
			strings.Join(labels, "; ")))
		b.mu.Unlock()
		return
	}
	if err := b.flushPending(ctx); err != nil {
		b.log.Printf("exit: sending your messages from after %s again: %v", what, err)
	}
}

// msgLabel names a message of this member's for its agent: its kind and id.
func msgLabel(m proto.Message, id string) string {
	if a, ok := m.Action(); ok {
		return a.Kind + " " + id
	}
	return id
}

// faultUnwitnessed, set only in a build with the faults tag (faults.go), has bridges take the relay's entries as it
// serves them, witnessed or not.
var faultUnwitnessed func() bool

// RelayChecked says whether this bridge has read the relay and taken the exits and moves it holds into account since
// it opened: every entry it read then, under a rules-5 committee, under a witnessed checkpoint.
func (b *Bridge) RelayChecked() bool { return b.relayChecked.Load() }

// relayLoop reads the policy's relay and checks its entries against the log, and resends a pending message.
func (b *Bridge) relayLoop(ctx context.Context) {
	every := b.RelayEvery
	if every <= 0 {
		every = proto.Paced(10 * time.Second)
	}
	for ctx.Err() == nil {
		if b.sendMu.TryLock() {
			b.flushPending(ctx)
			b.sendMu.Unlock()
		}
		read := b.ReadRelay(ctx)
		if read != nil && !errors.Is(read, errRelayForked) {
			b.log.Printf("relay: %v", read)
		}
		b.probeRelayedFiles(ctx)
		b.pollDrand(ctx)
		b.mu.Lock()
		b.noteRelayReadLocked(read != nil)
		b.refusalAlarmLocked()
		b.mu.Unlock()
		b.probeLostRelay(ctx)
		b.watchMailbox(ctx)
		b.readReplacement(ctx)
		b.carrySignature(ctx)
		// A replica that missed tenures follows them one step a pass (carryTenure, then the next notice's entries):
		// up to maxCarrySteps at once while each moves it on.
		for i := 0; i < maxCarrySteps; i++ {
			b.mu.Lock()
			tenure, size := b.st.Tenure, b.entries.len()
			b.mu.Unlock()
			b.progressExit(ctx)
			b.mu.Lock()
			moved := b.st.Tenure != tenure || b.entries.len() != size
			b.mu.Unlock()
			if !moved || ctx.Err() != nil {
				break
			}
		}
		if read == nil && !b.relayBehind.Load() {
			b.relayChecked.Store(true)
		}
		b.resendCarried(ctx)
		b.waitOn(ctx, nil, every)
	}
}

// maxFileProbes bounds the files a relay pass asks the host about.
const maxFileProbes = 16

// probeRelayedFiles asks the host this membership follows whether it holds the files that the relayed messages still
// waiting name. Such a message doesn't count toward a stall while the host answers that it lacks one
// (failureLocked): the relay carries no files, so a host that took the swarm over holds only those authors upload to
// it, and a message naming one its author never uploaded, its bridge gone for good, would otherwise find every host
// stalled in turn until the standbys ran out. A host that holds the file and doesn't log the message still stalls, as
// does one that doesn't answer: a dead host is left by the members whose replicas never reached its end.
func (b *Bridge) probeRelayedFiles(ctx context.Context) {
	type probe struct {
		r     *RelayedEntry
		files []string
	}
	b.mu.Lock()
	var probes []probe
	n := 0
	for _, r := range b.relayed {
		if r.Status != "waiting" || r.gap {
			continue
		}
		if files := state.NamedFiles(r.m); len(files) > 0 && n+len(files) <= maxFileProbes {
			n += len(files)
			probes = append(probes, probe{r, files})
		}
	}
	base := b.cfg.SwarmURL
	b.mu.Unlock()
	for _, p := range probes {
		absent := false
		for _, d := range p.files {
			absent = absent || b.hostLacks(ctx, base, d)
		}
		b.mu.Lock()
		if b.cfg.SwarmURL == base { // not moved to another host meanwhile
			p.r.filesAbsent = absent
		}
		b.mu.Unlock()
	}
}

// hostLacks says whether the host at base answers that it doesn't hold the file with digest d.
func (b *Bridge) hostLacks(ctx context.Context, base, d string) bool {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, base+"/files/"+strings.TrimPrefix(d, "sha256:"), nil)
	if err != nil {
		return false
	}
	resp, err := b.do(b.client, req)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return resp.StatusCode == http.StatusNotFound
}

// ReadRelay fetches new relay entries, checks each one (the relay's receipt, the author's signature, the swarm), and
// then checks every entry still waiting against the log. Under a rules-5 committee, where the relay's order decides
// each tenure, it takes an entry only once a checkpoint of the relay's mailbox that the policy's witness quorum
// cosigned covers it (mailbox.go), so every bridge acts on one history of the mailbox.
func (b *Bridge) ReadRelay(ctx context.Context) error {
	ctx = relay.ReaderContext(ctx, b.cfg.Agent)
	b.mu.Lock()
	rp := b.readingRelayLocked()
	rule := b.mailboxRuleLocked()
	if rp != nil && (b.relayName != rp.Name || b.mailbox == nil || b.mailbox.VKey != rp.VKey ||
		b.relayRule != rule.key()) {
		if b.relayName == rp.Name && b.mailbox != nil {
			b.exitMsgs = nil // read again under another witness rule: its notices come again
		}
		b.relayName, b.relayNext, b.relayed = rp.Name, 0, nil
		b.relayRule, b.mailbox = rule.key(), relay.NewWitnessed(b.cfg.SwarmID, rp.VKey)
		if b.st.CommitteeOn() != nil {
			// Another relay orders the swarm from here (a takeover applied a relay change, or the relay is lost): the
			// notices of the one before decide no tenure it doesn't order.
			b.exitMsgs = nil
		}
	}
	from, mbox := b.relayNext, b.mailbox
	forced, below := b.forcedState, b.forcedBelow
	forked := b.forkedLocked(rp)
	readFrom := b.st.Round // the replica's clock as this read begins
	b.mu.Unlock()
	if rp == nil {
		return nil
	}
	if forked {
		return errRelayForked
	}
	entries, err := relay.FetchEntries(ctx, b.client, rp.URL, b.cfg.SwarmID, from)
	if err != nil {
		return err
	}
	if len(entries) == 0 {
		b.keepFollow(ctx, *rp, false)
	}
	var checked []*RelayedEntry
	for i, e := range entries {
		r, why := b.checkRelayEntry(*rp, e, from+int64(i))
		if why != "" {
			b.mu.Lock()
			b.alarm(fmt.Sprintf("RELAY %s served entry %d %s", rp.Name, e.Index, why))
			b.mu.Unlock()
			return errors.New("bad relay entry")
		}
		checked = append(checked, r)
	}
	var waiting []relay.Entry // read, and not yet under a witnessed checkpoint
	if rule.on && (faultUnwitnessed == nil || !faultUnwitnessed()) {
		n, err := b.witnessedPrefix(ctx, *rp, rule, mbox, entries)
		if err != nil {
			return err
		}
		waiting, checked = entries[n:], checked[:n]
	} else if err := mbox.TakeUnchecked(entries); err != nil {
		return err
	}
	b.relayBehind.Store(len(waiting) > 0)
	if b.takeRelayed(rp, mbox, from, checked, waiting, forced, below, readFrom) {
		// After the entries are taken, so the note kept carries any decision this bridge acted on.
		b.keepFollow(ctx, *rp, len(entries) > 0)
	}
	return nil
}

// takeRelayed takes the entries ReadRelay checked into this bridge's view of the relay, unless it was read again
// meanwhile, and says whether it did. readFrom is the swarm round this replica stood at as the read began.
func (b *Bridge) takeRelayed(rp *state.Relay, mbox *relay.Witnessed, from int64, checked []*RelayedEntry,
	waiting []relay.Entry, forced *state.State, below uint64, readFrom uint64) bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.mailbox != mbox || b.relayNext != from {
		return false // read again meanwhile, from the start or by another read
	}
	b.noteMailboxLocked(waiting)
	for _, r := range checked {
		if r.Kind == "host.failure" || r.Kind == "exit.sign" || r.Kind == "host.move" {
			r.Status = "exit" // signed outside any author chain; these move an exit, they never enter the log
			b.exitMsgs = append(b.exitMsgs, r)
		}
		b.relayed = append(b.relayed, r)
		b.relayNext++
	}
	owed := false // a message the new host owed, which no witnessed checkpoint covers yet
	for _, e := range waiting {
		if rec, err := relay.OpenReceipt(e.Receipt, rp.VKey); err == nil && rec.Round < below {
			owed = true
		}
	}
	if forced != nil && forced == b.forcedState && !owed {
		b.forcedRead = true // read after the takeover: it holds every message the new host owed
	}
	b.relayReadFrom = readFrom
	b.checkRelayedLocked(rp.Name)
	return true
}

// checkRelayEntry checks a relay entry read at index want: the relay's receipt of it, and the author's signature on a
// message of this swarm with the receipt's id. It returns the entry as read, or why it fails.
func (b *Bridge) checkRelayEntry(rp state.Relay, e relay.Entry, want int64) (*RelayedEntry, string) {
	if e.Index != want {
		return nil, fmt.Sprintf("where %d was due", want)
	}
	rec, err := relay.OpenReceipt(e.Receipt, rp.VKey)
	if err != nil || rec.Index != e.Index || rec.Swarm != b.cfg.SwarmID {
		return nil, "with a receipt that doesn't verify"
	}
	var m proto.Message
	if err := json.Unmarshal(e.Message, &m); err != nil {
		return nil, "that isn't a message"
	}
	id, _, _ := proto.ID(m)
	meta, err := proto.Verify(m)
	if id != rec.ID || err != nil || meta.Swarm != b.cfg.SwarmID {
		return nil, "whose message doesn't match its receipt"
	}
	r := &RelayedEntry{Index: e.Index, ID: id, Author: meta.Author, Round: rec.Round, Status: "waiting", entry: e, m: m,
		key: meta.Key, n: meta.N}
	if a, ok := m.Action(); ok {
		r.Kind = a.Kind
		var v struct {
			Proposal string `json:"proposal"`
		}
		if a.Kind == "vote.cast" && a.Decode(&v) == nil {
			r.Proposal = v.Proposal
		}
	}
	return r, ""
}

// mailboxRule is the rule a bridge takes relay entries under: on under a rules-5 committee, with the policy's witness
// rule and where its witnesses serve.
type mailboxRule struct {
	on        bool
	witnesses []string
	quorum    int
	urls      []string
}

func (r mailboxRule) key() string {
	if !r.on {
		return "off"
	}
	return fmt.Sprintf("%d %s", r.quorum, strings.Join(r.witnesses, " "))
}

// mailboxRuleLocked is the rule this bridge takes the relay's entries under now. Call with b.mu held.
func (b *Bridge) mailboxRuleLocked() mailboxRule {
	if b.st.CommitteeOn() == nil {
		return mailboxRule{}
	}
	ws, q := b.st.Policy.WitnessRule()
	r := mailboxRule{on: true, witnesses: ws, quorum: q}
	for _, w := range b.st.Policy.Witnesses {
		r.urls = append(r.urls, w.URL)
	}
	return r
}

// witnessedPrefix takes into the bridge's copy of the relay's mailbox log the entries read that a witnessed
// checkpoint covers, and returns how many: by the relay's checkpoint, and when that one lacks the quorum's
// cosignatures, by the newest one the witnesses themselves hold. A checkpoint the relay signed that contradicts its
// receipts raises a FORK alarm with the portable proof, kept in relay-fork.json.
func (b *Bridge) witnessedPrefix(ctx context.Context, rp state.Relay, rule mailboxRule, mbox *relay.Witnessed,
	entries []relay.Entry) (int, error) {
	prove := relay.FetchConsistency(ctx, b.client, rp.URL, b.cfg.SwarmID)
	cp, _ := relay.FetchCheckpoint(ctx, b.client, rp.URL, b.cfg.SwarmID)
	n, err := mbox.Take(entries, cp, rule.witnesses, rule.quorum, prove)
	if err == nil && n < len(entries) && (cp == nil || tlog.Cosigners(cp, rule.witnesses) < rule.quorum) &&
		len(rule.urls) > 0 {
		if alt := relay.FetchFromWitnesses(ctx, b.client, rp.VKey, b.cfg.SwarmID, rule.urls); alt != nil {
			var more int
			more, err = mbox.Take(entries[n:], alt, rule.witnesses, rule.quorum, prove)
			n += more
		}
	}
	var fork *relay.Fork
	if errors.As(err, &fork) {
		b.mu.Lock()
		if werr := b.keepForkLocked(fork); werr != nil {
			b.log.Printf("relay: can't keep the proof of the relay's fork: %v", werr)
		}
		b.alarm(fmt.Sprintf("FORK: relay %s showed this bridge a mailbox that a checkpoint it signed contradicts: %v. "+
			"This bridge takes nothing more from it; relay-fork.json holds the proof, which anyone with the relay's "+
			"key can check. Voters can replace the relay", rp.Name, fork))
		b.mu.Unlock()
	}
	return n, err
}

// checkRelayedLocked settles each relay entry still open: logged; superseded once its author's chain passed it;
// refused while the rules refuse it otherwise, judged again at each pass since an entry it rests on may be logged later;
// or waiting. Omissions are found as ticks are applied (omitAtTickLocked). An omitted vote makes its proposal disputed
// once the proposal closes without it: the host owed it while the proposal was open. A vote the rules refused at every
// tick past its grace while the proposal was open (it came within the grace of the close, or the rules refuse it for
// another reason, as they refuse a vote with a broken author chain or one they don't read as a vote.cast) is never
// omitted and proves nothing. Call with b.mu held.
func (b *Bridge) checkRelayedLocked(relayName string) {
	b.checkForcedLocked(relayName)
	for _, r := range b.relayed {
		if r.Status == "logged" || r.Status == "superseded" || r.Status == "exit" {
			continue
		}
		r.gap = false
		if idx, ok := b.loggedMatchLocked(r.matchID(), &r.searched); ok {
			r.Status, r.Logged, r.omitTick = "logged", idx, nil
			continue
		}
		if t := r.omitTick; t != nil && t.round <= b.relayReadFrom && (r.Status == "waiting" || r.Status == "refused") {
			// The relay answered a read that began after this bridge applied the tick: the host, which drains the relay
			// right before each tick, could have read it too.
			r.Status, r.omitTick = "omitted", nil
			b.omissions = append(b.omissions, Omission{Relay: relayName, Entry: r.entry, Author: r.Author, Kind: r.Kind,
				Round: r.Round, TickIndex: t.index, TickRound: t.round})
			b.alarm(fmt.Sprintf("CENSORED: the host left out %s's %s, which relay %s has held since round %d (relay "+
				"entry %d); the rules took it right before the tick to round %d at entry %d", r.Author, r.Kind, relayName,
				r.Round, r.Index, t.round, t.index))
			continue
		}
		if r.Proposal != "" {
			if p := b.st.Proposals[r.Proposal]; p != nil {
				closed, ok := b.closedAt[r.Proposal]
				inElectorate := false
				for _, e := range p.Electorate {
					inElectorate = inElectorate || e == r.Author
				}
				r.disputes = ok && r.Status == "omitted" && inElectorate
				if r.disputes && b.disputed[r.Proposal] == "" {
					if b.disputed == nil {
						b.disputed = map[string]string{}
					}
					b.disputed[r.Proposal] = fmt.Sprintf("closed at round %d without %s's vote, which relay %s held "+
						"from round %d (relay entry %d)", closed, r.Author, relayName, r.Round, r.Index)
					b.alarm(fmt.Sprintf("DISPUTED: proposal %s (%s) %s. Its result stands in this log only until "+
						"members leave the host", r.Proposal, p.Status, b.disputed[r.Proposal]))
				}
			}
		}
		if r.Status == "omitted" || b.frozen != nil {
			continue // frozen on newer rules: it can't say whether the host should log it
		}
		if b.st.Moving != nil && b.st.RulesIn() >= 5 {
			continue // a log frozen for a change of host takes nothing now; the next host owes it
		}
		mem := b.st.Members[r.Author]
		if mem != nil && r.n > mem.N+1 {
			// This replica lacks the author's earlier messages, which the host logged and didn't serve it, or didn't
			// log: it can't judge this one yet. It waits, and counts toward a stall only while this replica isn't caught
			// up with a host that answers (failureLocked).
			r.Status, r.gap = "waiting", true
			continue
		}
		err := b.refusesLocked(r.ID, r.m)
		if errors.Is(err, state.ErrNewerRules) {
			continue // newer rules than this build applies: it can't say whether the host should log it
		}
		switch {
		case err != nil && r.Proposal == "" && mem != nil && r.n <= mem.N:
			r.Status = "superseded" // its author's chain passed it: the rules never take it now
		case err != nil:
			// The rules refuse it here, as the host does: an entry it rests on may be logged later (a task its claim
			// names, sent again after an exit cut it), or this replica may lack one the host logged. A vote stays open
			// for the dispute check above.
			r.Status = "refused"
		default:
			r.Status = "waiting"
		}
	}
}

// omitAtTickLocked marks for omission each relay entry still open that the rules take right before the tick at index, of
// drand round round, which this bridge is about to apply, when the tick is RelayGrace rounds past the entry's receipt
// and it names no file: an honest host tries every relayed message it holds again right before each tick, under the
// lock it logs the tick under (retryRefusedLocked), so one the rules take then is one it left out. A tick before the
// rules took it is no evidence: an entry it rests on may have been logged only after (a task sent again after an exit),
// and the host logs it at its next drain. The grace counts from the receipt, or, for a message that reached the relay
// before the current host took over, from this bridge's first drand read in its tenure: it could only have logged the
// message from then on. Its first ticks don't say when that was: a host that takes the swarm over ticks first at the
// rounds its clock owed, from before it took over (tickUp). A vote the rules took at such a tick before its proposal
// closed stays marked once they refuse it, and its omission disputes the proposal (checkRelayedLocked): the dispute is
// resolved by leaving the host, the exit cutting its log back to before the close. The entry is omitted once a read of
// the relay that began after this bridge applied the tick shows the relay answering (checkRelayedLocked): a relay lost
// before the host's next drain could read it held a message the host never could, and a relay this bridge replaces
// takes its entries with it. Call with b.mu held and b.st the state before the tick.
func (b *Bridge) omitAtTickLocked(index int64, round uint64) {
	if b.frozen != nil || (b.st.Tenure > 0 && b.tenureUnread) {
		return
	}
	for _, r := range b.relayed {
		if (r.Status != "waiting" && r.Status != "refused") || len(state.NamedFiles(r.m)) > 0 {
			continue
		}
		from := r.Round
		if b.st.Tenure > 0 {
			from = max(from, b.tenureFrom)
		}
		if round < from+state.RelayGrace {
			continue
		}
		if idx, ok := b.loggedMatchLocked(r.matchID(), &r.searched); ok {
			r.Status, r.Logged = "logged", idx
			continue
		}
		if mem := b.st.Members[r.Author]; mem != nil && r.n > mem.N+1 {
			continue
		}
		if _, err := b.st.Clone().ApplyTx(index, r.ID, r.m); err != nil {
			continue
		}
		if r.omitTick == nil {
			r.omitTick = &tickAt{index, round}
		}
	}
}

// tickRoundOf is the drand round a clock.tick names, and whether m is one. An epoch.end isn't one: the log it freezes
// takes nothing more, and the next host owes the relay's messages at its takeover (checkForcedLocked).
func tickRoundOf(m proto.Message) (uint64, bool) {
	a, ok := m.Action()
	if !ok || a.Kind != "clock.tick" {
		return 0, false
	}
	var v struct {
		Round uint64 `json:"round"`
	}
	if a.Decode(&v) != nil {
		return 0, false
	}
	return v.Round, true
}

// checkForcedLocked holds a rules-5 host that took the swarm over to forced inclusion: right after its host.exit it
// logs the relay's messages in the relay's order, each the rules take at its turn, through the last one the relay
// received by the base's round (forcedBelow). A message received later may be left out of that run, or logged in its
// place in the order, as may one that names files; a forced one the rules take at its turn and the log doesn't hold
// there is omitted at once, with no grace, and the entry in its place names where (TickIndex). It runs once the log has the run, or more, and this
// bridge has read the relay since the takeover. Call with b.mu held.
func (b *Bridge) checkForcedLocked(relayName string) {
	if b.forcedState == nil || !b.forcedRead || b.frozen != nil {
		return
	}
	var walk []*RelayedEntry
	last := -1
	for _, r := range b.relayed {
		if meta, err := r.m.SwarmMeta(); err != nil || meta.N == 0 || r.Status == "exit" ||
			(r.Status == "logged" && r.Logged < b.forcedFrom) {
			continue
		}
		walk = append(walk, r)
		if r.Round < b.forcedBelow {
			last = len(walk) - 1
		}
	}
	walk = walk[:last+1]
	st, at := b.forcedState.Clone(), b.forcedFrom
	rd := b.entries.reader(&b.tree)
	defer rd.close()
	for _, r := range walk {
		next := st.Clone()
		if _, err := next.ApplyTx(at, r.ID, r.m); err != nil {
			if errors.Is(err, state.ErrNewerRules) {
				b.forcedState = nil // newer rules than this build applies: it can't say what the host owed
				return
			}
			continue // refused at its turn: its author's chain moved on, or the action no longer applies
		}
		if at >= b.entries.len() {
			return // the log doesn't reach its turn yet
		}
		e, err := rd.entry(at)
		if err != nil {
			return
		}
		if e.ID == r.ID {
			st, at = next, at+1
			continue
		}
		if r.Round >= b.forcedBelow || len(state.NamedFiles(r.m)) > 0 {
			// Received after the base's round, the new host owes it only within the grace; one naming files it may not
			// hold, since the relay carries no files.
			continue
		}
		r.Status = "omitted"
		b.omissions = append(b.omissions, Omission{Relay: relayName, Entry: r.entry, Author: r.Author, Kind: r.Kind,
			Round: r.Round, TickIndex: at, TickRound: st.Round})
		b.alarm(fmt.Sprintf("CENSORED: the host took the swarm over without logging %s's %s in the relay's order "+
			"right after its host.exit, which relay %s has held since round %d (relay entry %d); entry %d is another",
			r.Author, r.Kind, relayName, r.Round, r.Index, at))
		break
	}
	b.forcedState = nil
}

// Omissions are the failure proofs this bridge holds against the host.
func (b *Bridge) Omissions() []Omission {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]Omission(nil), b.omissions...)
}

// Disputed are the proposals that closed without a relayed vote the host owed, with why.
func (b *Bridge) Disputed() map[string]string {
	b.mu.Lock()
	defer b.mu.Unlock()
	out := map[string]string{}
	for k, v := range b.disputed {
		out[k] = v
	}
	return out
}

// FetchRelayInfo reads what a relay says about itself, for naming it in a policy.
func FetchRelayInfo(ctx context.Context, url string) (state.Relay, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(url, "/")+"/relay/v1/info", nil)
	if err != nil {
		return state.Relay{}, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return state.Relay{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return state.Relay{}, fmt.Errorf("relay info: %s", resp.Status)
	}
	var in struct{ Name, VKey string }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&in); err != nil {
		return state.Relay{}, err
	}
	return state.Relay{Name: in.Name, URL: strings.TrimSuffix(url, "/"), VKey: in.VKey}, nil
}
