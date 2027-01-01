package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	sumdbnote "golang.org/x/mod/sumdb/note"
	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// DefaultStallAfter is how long the host may go without a new final checkpoint while messages wait before a bridge
// counts it as failed.
const DefaultStallAfter = 10 * time.Minute

// ExitCert is a complete exit certificate: a statement two-thirds of the exit electorate's principals signed.
type ExitCert struct {
	Statement  state.ExitStatement `json:"statement"`
	Signatures []proto.Message     `json:"signatures"`
}

// exitNotice is a relay message that proposes the next tenure: a member's host.failure, why its bridge finds the host
// failed, with the base (a final checkpoint the host signed) and target an exit would use; or the target standby's
// host.move, announcing a passed move at the frozen log. The first one a bridge can check decides for everyone.
type exitNotice struct {
	Kind      string              `json:"kind"`
	Statement state.ExitStatement `json:"statement"`
	BaseNote  string              `json:"base_note"`
	Proof     *FraudProof         `json:"proof,omitempty"`
	Move      bool                `json:"-"` // a host.move: the move's standby announcing a passed move
	Author    string              `json:"-"` // who posted it, as the relay holds it
	Round     uint64              `json:"-"` // the relay's receipt round
}

// FraudProof names an entry the host logged that the rules refuse: a host that applied the rules would never have
// logged it, and its checkpoints commit to it, so any replica can check the claim against its own log.
type FraudProof struct {
	Index  int64  `json:"index"`
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// stallAfter is how long the host may stall before this bridge counts it as failed.
func (b *Bridge) stallAfter() time.Duration {
	if d, err := time.ParseDuration(b.cfg.StallAfter); err == nil && d > 0 {
		return d
	}
	return proto.Paced(DefaultStallAfter)
}

// failureLocked is this bridge's own finding that the host failed, or "". Call with b.mu held.
func (b *Bridge) failureLocked() string {
	if b.upgrade != "" {
		return "" // stopped for newer rules: this replica can't judge the host until oas is upgraded
	}
	if len(b.omissions) > 0 {
		return "omission"
	}
	if b.forkSeen || b.forkAt > 0 {
		return "fork"
	}
	if b.fraud != nil {
		return "fraud"
	}
	stall := b.stallAfter()
	// A pending message the relay doesn't hold yet still has the time the host has to log it (sendQueued); once that
	// is past it goes to the relay, and waits on the host from then.
	waiting := b.pending != nil && b.pending.relayIndex >= 0
	final, caught := sizeOf(b.cp), b.caughtUpLocked()
	for _, r := range b.relayed {
		waiting = waiting || b.relayedWaitsLocked(r, caught, final)
	}
	// The host gets stall_after from when this bridge first saw a message wait, too: in a swarm quiet for longer, a
	// message relayed once isn't a stall before the host could have logged it.
	if !waiting {
		b.waitingSince = time.Time{}
	} else if b.waitingSince.IsZero() {
		b.waitingSince = time.Now()
	}
	if since := b.lastAdvance; waiting && !since.IsZero() {
		if b.waitingSince.After(since) {
			since = b.waitingSince
		}
		if time.Since(since) > stall {
			return "stall"
		}
	}
	if b.frozenLocked(stall) {
		return "stall"
	}
	if b.relayLostLocked() {
		return "relay"
	}
	return b.committeeFailureLocked()
}

// relayedWaitsLocked says whether a relayed message counts as waiting on the host. Under rules 5 a logged one waits
// until a final checkpoint covers it, not only until the host logs it: a host that logs messages and never has its
// checkpoints witnessed stalls. One past a gap in its author's chain, or that the rules refuse here, waits on the host
// only while this replica isn't caught up with a host that answers (caught): a host that never served the entries it
// rests on, or a dead one, stalls, while a host this replica holds whole can't log it either (a vote that disputes its
// proposal is omitted, an omission failureLocked counts). One naming a file waits unless the host answers that it lacks
// the file (probeRelayedFiles): its author's own bridge counts its pending message, and a host that doesn't answer
// stalls. Call with b.mu held.
func (b *Bridge) relayedWaitsLocked(r *RelayedEntry, caught bool, final int64) bool {
	switch r.Status {
	case "waiting":
		if r.gap {
			return !caught
		}
		return len(state.NamedFiles(r.m)) == 0 || !(r.filesAbsent && b.hostAnswered)
	case "refused":
		return !caught
	case "logged":
		return b.st.RulesIn() >= 5 && r.Logged >= final
	}
	return false
}

// caughtUpLocked says whether the host answered this bridge's last checkpoint read and the replica holds every entry
// the newest checkpoint it served covers. Call with b.mu held.
func (b *Bridge) caughtUpLocked() bool {
	return b.hostAnswered && b.hostSize > 0 && b.entries.len() >= b.hostSize
}

// committeeFailureLocked is a rules-5 committee's own finding against the host, as drand (read by this bridge) has
// it: the host is handoff_rounds past the later of its term's end and the round this bridge first read in its tenure
// without an epoch.end, which waits for that read, as frozenLocked does: a takeover whose term was over before it
// began (a handoff a witness outage held up) logs its epoch.end at once, after any ticks its clock owes from before,
// and a round read before the takeover, or measured from those ticks, would find it failed first; or the log is
// frozen by an epoch.end and no member took the next tenure over handoff_rounds
// after this bridge first read drand since, with no notice of that tenure or an exit's first; or the relay's first
// notice of it is the incoming member's host.move and that member is silent (silentWinnerLocked). Call with b.mu held.
func (b *Bridge) committeeFailureLocked() string {
	c := b.st.CommitteeOn()
	if c == nil || b.drandRound == 0 || b.upgrade != "" || b.hostSize > b.entries.len() {
		return ""
	}
	switch {
	case b.st.Moving == nil:
		end, _ := b.st.TermEnd()
		if b.drandRound > satAdd(max(end, b.tenureFrom), c.Handoff()) && !b.tenureUnread {
			return "handoff"
		}
	case b.st.Handoff != nil && (b.firstNotice == nil || !b.firstNotice.Move) && b.handoffDrand > 0:
		// An exit notice first decides the tenure, and members sign it once they find the handoff stalled themselves.
		if b.drandRound > satAdd(b.handoffDrand, c.Handoff()) {
			return "handoff"
		}
	case b.silentWinnerLocked():
		return "handoff"
	}
	return ""
}

// handoffAlarmLocked raises, once a rules-5 handoff has stalled past handoff_rounds (no member took the frozen log over
// handoff_rounds after this bridge first read drand since, or the winner is silent), an alarm saying what holds it up,
// and resolves it once a host serves a later tenure. The incoming member is named (STANDBY, for voters to drop) only
// once it has had handoff_rounds with the way clear, as this bridge sees it, and no exit came first before then. While
// something else holds the way (handoffHeldLocked: the relay this bridge can't read, or that refuses its posts, the
// frozen log without a final checkpoint, the member's host.move waiting for the relay's witnesses), a HANDOFF alarm
// names that instead; once it lets go the member has handoff_rounds from there. Call with b.mu held.
func (b *Bridge) handoffAlarmLocked() {
	key := "handoff\x00" + strconv.Itoa(b.st.Tenure)
	for k := range b.alarmKeys {
		if strings.HasPrefix(k, "handoff\x00") && k != key {
			b.resolve(k)
		}
	}
	c := b.st.CommitteeOn()
	if c == nil || b.st.Handoff == nil || b.st.Moving == nil || b.upgrade != "" {
		b.resolve(key)
		b.clearedAt = 0
		return
	}
	if b.drandRound == 0 {
		return
	}
	_, raised := b.alarmKeys[key]
	held := b.handoffHeldLocked()
	if raised && heldBlame(b.handoffBlame) && b.handoffBlame != held {
		// What the alarm named holds the handoff up no more: the member has handoff_rounds from here.
		b.clearedAt, b.handoffBlame, raised = max(b.clearedAt, b.drandRound), "", false
		b.resolve(key)
	}
	who, size, round := b.st.Moving.Name, b.entries.len(), b.st.Handoff.Round
	due := b.handoffDrand > 0 && b.drandRound > satAdd(b.handoffDrand, c.Handoff())
	if due && held != "" {
		if !raised || b.handoffBlame != held {
			b.handoffBlame = held
			b.alarmFor(key, b.heldAlarmLocked(held, c.Handoff()))
		}
		return
	}
	if raised {
		return
	}
	// The way is clear from the latest of the handoff's first read, what a relay pass found let go, and, when the frozen
	// log had no final checkpoint yet when the stall came due, the first read after one covered it, whether or not a
	// HANDOFF alarm named the checkpoint meanwhile: a witness back just as the stall came due lets go of a hold no
	// alarm named. A checkpoint that came before then, as a witness's cosignature does a few seconds after any
	// freeze, held nothing the exit rule counts: members find the stall handoff_rounds after their first read. Unless
	// the witnesses held it: the host served the frozen log's checkpoint without their cosignatures, as with a witness
	// down across the freeze, and the member couldn't claim the log until they cosigned it, however close to the stall.
	clear := b.clearedAt
	if b.finalDrand > satAdd(b.handoffDrand, c.Handoff()) || b.finalHeld && b.finalDrand > b.handoffDrand {
		clear = max(clear, b.finalDrand)
	}
	from := max(b.handoffDrand, clear)
	stalled := b.handoffDrand > 0 && b.drandRound > satAdd(from, c.Handoff())
	first := b.firstNotice
	// An exit notice first decides the tenure, so the member's own notice, if it posted one, decides nothing: when the
	// exit came before the member had handoff_rounds with the way clear, the stall is that exit's, not the member's,
	// whom voters shouldn't drop for it. An exit to the member itself (a lost relay's replacement) still leads to it.
	exit := due && first != nil && !first.Move && first.Statement.Tenure == b.st.Tenure+1
	switch {
	case exit && first.Round < satAdd(round, c.Handoff()):
		// Posted before any member could find the handoff stalled: its author's own finding against the host before.
		x, why := first.Statement, ""
		if first.Kind != "" {
			why = fmt.Sprintf(" (a %s finding)", first.Kind)
		}
		b.handoffBlame = "exit"
		b.alarmFor(key, fmt.Sprintf("HANDOFF: the relay's first notice of tenure %d is %s's exit to %s at entry %d%s, "+
			"received at round %d, ahead of any host.move by %s, for whom the log froze at entry %d (round %d): the "+
			"handoff waits on that exit, which members sign once they find it stalled. One such exit may be an honest "+
			"finding against the host; a member whose exits hold up handoff after handoff is one voters can remove",
			x.Tenure, first.Author, x.Target.Name, x.BaseSize, why, first.Round, who, size, round))
	case exit && first.Statement.Target != *b.st.Moving && first.Round < satAdd(clear, c.Handoff()):
		// Posted once members found the handoff stalled, while something else held the member up.
		x := first.Statement
		b.handoffBlame = "exit"
		b.alarmFor(key, fmt.Sprintf("HANDOFF: the relay's first notice of tenure %d is %s's exit to %s at entry %d, "+
			"received at round %d, before %s, for whom the log froze at entry %d (round %d), had handoff_rounds (%d) "+
			"with the way clear (from round %d as this bridge saw it: the relay answering, the frozen log and its "+
			"host.move witnessed): the handoff waits on that exit, not on %s", x.Tenure, first.Author, x.Target.Name,
			x.BaseSize, first.Round, who, size, round, c.Handoff(), clear, who))
	case b.silentWinnerLocked():
		b.handoffBlame = "member"
		b.alarmFor(key, fmt.Sprintf("STANDBY %s won the relay for tenure %d at round %d and hasn't taken the swarm "+
			"over %d rounds later (handoff_rounds %d): members skip its tenure. Voters can drop it with oas "+
			"propose-standby --remove %s", who, b.st.Tenure+1, b.winnerRound, b.drandRound-b.winnerRound, c.Handoff(),
			who))
	case stalled && (first == nil || !first.Move):
		// A first notice that is the member's own host.move is its part done: silentWinnerLocked times it from there.
		b.handoffBlame = "member"
		b.alarmFor(key, fmt.Sprintf("STANDBY %s hasn't taken the swarm over: the log froze for it at entry %d (round "+
			"%d), and drand is %d rounds past round %d, from which this bridge saw the way to it clear (handoff_rounds "+
			"%d). Members exit to another member, or back to the host it leaves when none answers; voters can drop it "+
			"with oas propose-standby --remove %s", who, size, round, b.drandRound-from, from, c.Handoff(), who))
	}
}

// heldBlame says whether a handoff alarm's blame is something other than a member holding the handoff up.
func heldBlame(blame string) bool {
	return blame == "relay" || blame == "refused" || blame == "checkpoint" || blame == "witnesses"
}

// handoffHeldLocked is what, other than the incoming member, holds a handoff up as this bridge sees it, or "": the
// relay this bridge reads, which doesn't answer it (once it found the swarm's relay lost, the RELAY alarm names that
// one, and this bridge reads the replacement); the relay this bridge posts to, which answers but refuses its posts
// (refusingLocked), while it holds no notice of the next tenure, which would show it takes others' posts; a final
// checkpoint of the frozen log, before which the member's copy can't cosign it nor the member claim it, unless its own
// host.move came first; or the relay's witnesses, while that host.move waits for them. Call with b.mu held.
func (b *Bridge) handoffHeldLocked() string {
	switch {
	case b.relayFailedAt > 0 && b.readingRelayLocked() != nil:
		return "relay"
	case b.refusingLocked() && b.firstNotice == nil:
		return "refused"
	case b.finalDrand == 0 && (b.firstNotice == nil || !b.firstNotice.Move):
		return "checkpoint"
	case b.mailboxMove && b.firstNotice == nil:
		return "witnesses"
	}
	return ""
}

// heldAlarmLocked is the HANDOFF alarm naming what holds the handoff up (handoffHeldLocked), not the member it is
// frozen for. Call with b.mu held.
func (b *Bridge) heldAlarmLocked(held string, handoff uint64) string {
	who, size, round, next := b.st.Moving.Name, b.entries.len(), b.st.Handoff.Round, b.st.Tenure+1
	switch held {
	case "relay":
		rp := b.readingRelayLocked()
		since := "since this bridge started"
		if n := b.drandRound - min(b.drandRound, b.relayFailedAt); b.relayFailedAt > 1 && n > 0 {
			since = fmt.Sprintf("for %d rounds, since round %d", n, b.relayFailedAt)
		} else if b.relayFailedAt > 1 {
			since = fmt.Sprintf("since round %d", b.relayFailedAt)
		}
		lost := ""
		if b.st.ReplacementRelay() == nil {
			lost = "; the policy names no relay to replace it"
		}
		return fmt.Sprintf("HANDOFF: the log froze for %s at entry %d (round %d), and relay %s hasn't answered this "+
			"bridge %s%s: this bridge can read no notice of tenure %d there, %s's host.move included, so the handoff "+
			"waits on the relay, not on %s, which has handoff_rounds (%d) from when the relay answers again", who, size,
			round, rp.Name, since, lost, next, who, who, handoff)
	case "refused":
		return fmt.Sprintf("HANDOFF: the log froze for %s at entry %d (round %d), and relay %s answers this bridge but "+
			"refuses its posts: %s. %s's host.move and the members' exits go to that relay too, so the handoff waits on "+
			"the relay, not on %s, which has handoff_rounds (%d) from when the relay takes a post of this bridge's again",
			who, size, round, b.refusals.relay.Name, b.refusedLocked(), who, who, handoff)
	case "checkpoint":
		return fmt.Sprintf("HANDOFF: the log froze for %s at entry %d (round %d), and no final checkpoint (the host's, "+
			"cosigned by the witness quorum) covers it yet: this bridge's covers %d entries. %s can't claim the frozen "+
			"log until one does, so the handoff waits on that checkpoint, not on %s, which has handoff_rounds (%d) "+
			"from then", who, size, round, sizeOf(b.cp), who, who, handoff)
	}
	// The member's host.move is on the relay, and no witnessed checkpoint covers it yet: the handoff waits on the
	// relay's witnesses (watchMailbox's RELAY alarm names them), not on the member it is frozen for.
	return fmt.Sprintf("HANDOFF: the log froze for %s at entry %d (round %d), and its host.move is on the relay with %d "+
		"entries no checkpoint the witness quorum cosigned covers yet: no notice of tenure %d decides anything until "+
		"one does, so the handoff waits on the witnesses, not on %s (see the RELAY alarm)", who, size, round,
		b.mailboxWaiting, next, who)
}

// silentWinnerLocked says whether the member that won the relay for a handoff (its host.move is the relay's first
// notice of the next tenure) is silent: drand is handoff_rounds past the notice's receipt round, this replica still
// holds the frozen log, and no notice before any skip of the winner's tenure carries a checkpoint the winner signed.
// Members then skip its tenure (tenure + 2). Call with b.mu held.
func (b *Bridge) silentWinnerLocked() bool {
	c := b.st.CommitteeOn()
	// The winner's handoff_rounds count from its win, or from when the relay this bridge reads answered again: the
	// winner claims the frozen log only once it reads its host.move as the relay's first notice, so a relay down
	// across the win holds it as it holds the members.
	return c != nil && b.st.Handoff != nil && b.firstNotice != nil && b.firstNotice.Move && b.winnerRound > 0 &&
		!b.winnerServed && b.drandRound > satAdd(max(b.winnerRound, b.clearedAt), c.Handoff())
}

func satAdd(a, b uint64) uint64 {
	if c := a + b; c >= a {
		return c
	}
	return ^uint64(0)
}

// drandEvery is how often pollDrand reads drand: a minute, or under a rules-5 committee a quarter of handoff_rounds
// (at least a second), so a term's end or a stalled handoff is found within that.
func (b *Bridge) drandEvery() time.Duration {
	if b.DrandEvery > 0 {
		return b.DrandEvery
	}
	b.mu.Lock()
	c := b.st.CommitteeOn()
	b.mu.Unlock()
	if c == nil {
		return proto.Paced(time.Minute)
	}
	return min(proto.Paced(time.Minute), max(proto.Paced(time.Second), time.Duration(c.Handoff())*proto.RoundDuration/4))
}

// frozenLocked reports whether the host stopped the swarm's clock: this replica holds everything the host signed,
// the state waits on the clock (a lease, a proposal's window, an upgrade), and drand has moved more than stall past
// the last tick. A host that freezes time keeps a claim from lapsing and a proposal from closing without anyone's
// message waiting, so the waiting-message check alone misses it. drand's own round, not this machine's clock, is
// the measure: during a drand outage the host can't tick either, and nobody is at fault. A passed host.move stops
// the host's ticks, and a replica frozen at newer rules stops its round, so neither counts. A host is measured from
// no earlier than drand's round when this bridge first read it in the host's tenure, and not before that read: a new
// swarm's host before its first tick, and the standby an exit or a handoff moved the swarm to, start from the clock
// the host before left, and the rules have the new host tick first at each draw or claim window round that clock
// passed (state.TickRound), so its first ticks lag drand by as long as the takeover took. One that freezes the clock
// is still found, a stall after that read. Call with b.mu held.
func (b *Bridge) frozenLocked(stall time.Duration) bool {
	_, frozen := b.clockStoppedLocked(b.drandRound, b.tenureFrom, !b.tenureUnread, stall)
	return frozen
}

// clockStoppedLocked is frozenLocked's rule, which ClockFrozen applies too, so a swarm an observer shows stalled is
// one its members find stalled: latest is drand's round as read, and from, once read is set, drand's round at the first
// read in the host's tenure. It returns the round the clock is judged stopped from. Call with b.mu held.
func (b *Bridge) clockStoppedLocked(latest, from uint64, read bool, stall time.Duration) (uint64, bool) {
	if latest == 0 || !read || b.hostSize > b.entries.len() || b.entries.bad > 0 || b.entries.missing > 0 ||
		b.st.Moving != nil || b.upgrade != "" || !b.st.NeedsTick() {
		return 0, false
	}
	last := max(b.st.Round, from)
	if latest > last+uint64(stall/proto.RoundDuration) {
		return last, true
	}
	return 0, false
}

// ClockFrozen judges by frozenLocked's rule whether the host froze the swarm's clock, on latest, a drand beacon read
// outside the bridge by a read that began at began; since is then the round the clock is judged stopped from, the last
// tick's or the tenure's start, if later. The index's bridges read no drand, and one reader serves them all, so the
// read comes in with its start. The tenure's start for such reads is kept apart from pollDrand's, by its rule: the
// first read that began after this replica applied the tenure's first entry, so a takeover's first ticks, which trail
// drand by as long as it took, aren't a stall. With the bridge's own read in the tenure as well, the earlier start
// counts: both began in the tenure, and the earlier finds a frozen host no later than frozenLocked does. Under rules 4
// a beacon the swarm's key doesn't sign is no reading. The bridge can't see the host's card, so a caller judges only a
// swarm whose host's card names proto.DrandChain: a membership reads drand only then (cmd/oas sets no drand_url
// otherwise), so no member runs the check for any other swarm, and under rules 3 or older nothing in the state pins
// the chain, so a host on a private or fast beacon would look frozen for good. Neither start is kept on disk: after a
// restart the first read starts the clock again, so a host frozen across it is found a stall after that read, never
// before. It raises no alarm.
func (b *Bridge) ClockFrozen(latest drand.Beacon, began time.Time, stall time.Duration) (since uint64, frozen bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := ""
	if b.st.RulesIn() >= 4 {
		key = b.st.BeaconKey()
	}
	if key != "" && beacon.VerifyHex(key, latest.Round, latest.Signature) != nil {
		return 0, false
	}
	if b.outsideFrom == 0 && began.After(b.tenureAt) {
		b.outsideFrom = latest.Round
	}
	from, read := b.outsideFrom, b.outsideFrom > 0
	if !b.tenureUnread && (!read || b.tenureFrom < from) {
		from, read = b.tenureFrom, true
	}
	return b.clockStoppedLocked(max(latest.Round, b.drandRound), from, read, stall)
}

// lagCheck is a tick, received as the newest entry, that fixed draws' rounds: reviews' (rules 4), claim windows' (rules
// 5), case panels' and auditors' (rules 7). The first draw round of each should still be to come when the host logged it.
type lagCheck struct {
	index  int64
	round  uint64
	at     time.Time
	tasks  []string
	first  []uint64 // each task's first draw round, or for a claim window its draw round
	claims bool     // the tasks are rules-5 claim windows the tick fixed or closed
	panels bool     // the tasks are rules-7 cases whose panel's draws the tick fixed
	audits bool     // the draws are those of the tasks' rules-7 auditors
}

// checkLagLocked raises TICKS LAG for each pending check that fixed a first draw round drand had already reached: the
// host knew that round's randomness, so it could have chosen whom it draws. A submission's draws count from the later
// of the tick's round and the round its author read (seen_round), so a tick that lags drand gains nothing against an
// author who names a fresh round, and is flagged only when the host held the submission, or the tick, until drand
// reached its first draw. drand is measured at the tick's receipt, which only overstates it. latest was drand's
// round at now. Call with b.mu held.
func (b *Bridge) checkLagLocked(latest uint64, now time.Time) {
	for _, c := range b.lagChecks {
		then := latest - min(latest, uint64(now.Sub(c.at)/proto.RoundDuration))
		var seen []string
		for i, t := range c.tasks {
			if then >= c.first[i] && c.claims {
				seen = append(seen, fmt.Sprintf("%s (drawn at round %d)", t, c.first[i]))
			} else if then >= c.first[i] {
				seen = append(seen, fmt.Sprintf("%s (first drawn at round %d)", t, c.first[i]))
			}
		}
		if len(seen) > 0 && c.claims {
			b.alarm(fmt.Sprintf("TICKS LAG: the tick at entry %d fixed or closed the claim windows of %s at round %d, "+
				"while drand was at round %d or later: the host could already see whom their draws pick while it could "+
				"still take claims", c.index, strings.Join(seen, ", "), c.round, then))
		} else if len(seen) > 0 && c.panels {
			b.alarm(fmt.Sprintf("TICKS LAG: the tick at entry %d fixed the panel draws of case %s at round %d, while "+
				"drand was at round %d or later: the host could already see whom the first draw seats, so it could have "+
				"chosen when to log the case or the tick", c.index, strings.Join(seen, ", "), c.round, then))
		} else if len(seen) > 0 && c.audits {
			b.alarm(fmt.Sprintf("TICKS LAG: the tick at entry %d fixed the draws of the auditors of %s at round %d, while "+
				"drand was at round %d or later: the host could already see whether, and to whom, each accept's audit "+
				"goes", c.index, strings.Join(seen, ", "), c.round, then))
		} else if len(seen) > 0 {
			b.alarm(fmt.Sprintf("TICKS LAG: the tick at entry %d fixed the review draws of %s at round %d, while "+
				"drand was at round %d or later: the host could already see the first draw's randomness", c.index,
				strings.Join(seen, ", "), c.round, then))
		}
	}
	b.lagChecks = nil
}

// drandReading is a drand round and its signature, verified under key, the swarm's beacon key when read.
type drandReading struct {
	round uint64
	sig   string
	key   string
}

// drandClientLocked is this bridge's drand client, or nil for a membership that names no drand. Call with b.mu held.
func (b *Bridge) drandClientLocked() *drand.Client {
	if b.cfg.DrandURL == "" {
		return nil
	}
	if b.drand == nil {
		b.drand = drand.New(b.cfg.DrandURL)
	}
	return b.drand
}

// noteDrandLocked keeps latest as the round a rules-4 task.submit names (seen_round) if it verifies under key, the
// swarm's beacon key, and says whether it did. Call with b.mu held.
func (b *Bridge) noteDrandLocked(latest drand.Beacon, key string) bool {
	if beacon.VerifyHex(key, latest.Round, latest.Signature) != nil {
		return false
	}
	if b.seenDrand.key != key || latest.Round > b.seenDrand.round {
		b.seenDrand = drandReading{round: latest.Round, sig: latest.Signature, key: key}
	}
	return true
}

// seenRound adds to a rules-4 task.submit, or a rules-5 task.review, the drand round this bridge read last, with its
// signature (seen_round and seen_signature), reading drand first: the submission's draws, or the review's audit
// draw, then count from no earlier than that round, whatever the round of the tick that schedules them. A bridge with
// no reading verified under the swarm's beacon adds nothing.
func (b *Bridge) seenRound(ctx context.Context, kind string, action map[string]any) map[string]any {
	if _, named := action["seen_round"]; named {
		return action
	}
	b.mu.Lock()
	if b.st.RulesIn() < 4 || (kind == "task.review" && b.st.RulesIn() < 5) {
		b.mu.Unlock()
		return action
	}
	key, c := b.st.BeaconKey(), b.drandClientLocked()
	b.mu.Unlock()
	if c != nil {
		rctx, cancel := context.WithTimeout(ctx, proto.RoundDuration)
		latest, err := c.Latest(rctx)
		cancel()
		if err == nil {
			b.mu.Lock()
			b.noteDrandLocked(latest, key)
			b.mu.Unlock()
		}
	}
	b.mu.Lock()
	r := b.seenDrand
	b.mu.Unlock()
	if r.round == 0 || r.key != key {
		return action
	}
	out := maps.Clone(action)
	out["seen_round"], out["seen_signature"] = r.round, r.sig
	return out
}

// pollDrand records drand's latest round for frozenLocked, at most once a minute, for a membership that names drand,
// and at once while a tick that fixed review draws waits to be checked against it.
func (b *Bridge) pollDrand(ctx context.Context) {
	b.mu.Lock()
	checks := len(b.lagChecks) > 0
	c := b.drandClientLocked()
	tenure := b.st.Tenure
	b.mu.Unlock()
	if c == nil || (time.Since(b.drandAt) < b.drandEvery() && !checks) {
		return
	}
	b.drandAt = time.Now()
	latest, err := c.Latest(ctx)
	if err != nil {
		return
	}
	b.mu.Lock()
	key := ""
	if b.st.RulesIn() >= 4 {
		key = b.st.BeaconKey()
	}
	// Under rules 4 the swarm pins its chain's key, so a beacon that isn't the chain's can't make a host look stalled;
	// nor can it measure a tick, so the ticks waiting for one are dropped rather than kept for every later poll.
	if key != "" && !b.noteDrandLocked(latest, key) {
		b.lagChecks = nil
		b.mu.Unlock()
		return
	}
	b.drandRound = max(b.drandRound, latest.Round)
	// Only a read that began after this replica applied the tenure's first entry starts the tenure's clock.
	if b.tenureUnread && b.st.Tenure == tenure {
		b.tenureUnread, b.tenureFrom = false, latest.Round
	}
	// A read that began before this replica applied the epoch.end can return a round from before the handoff's: the
	// handoff's deadlines count from a read no older than the handoff, or the next read would find it stalled at once.
	if b.frozenAt > 0 && b.handoffDrand == 0 && latest.Round >= b.frozenAt {
		b.handoffDrand = latest.Round
	}
	if b.frozenAt > 0 && b.finalDrand == 0 && sizeOf(b.cp) >= b.entries.len() && latest.Round >= b.frozenAt {
		b.finalDrand = latest.Round
	}
	b.checkLagLocked(latest.Round, time.Now())
	frozen := b.frozenLocked(b.stallAfter())
	at := b.st.Round
	b.mu.Unlock()
	if frozen && !b.frozenSaid {
		b.frozenSaid = true
		b.alarm(fmt.Sprintf("FROZEN CLOCK: the host's last tick is at drand round %d, drand is at %d, and the swarm "+
			"has a lease, a proposal or an upgrade waiting on the clock", at, latest.Round))
	} else if !frozen {
		b.frozenSaid = false
	}
}

// stateAtLocked replays the first n entries into a fresh state. Call with b.mu held.
func (b *Bridge) stateAtLocked(n int64) (*state.State, error) {
	if b.exitState != nil && b.exitStateAt == n {
		return b.exitState, nil
	}
	if b.st.RulesIn() >= 5 && n == b.entries.len() && b.entries.bad == 0 && b.frozen == nil {
		// The base is the whole replica, as a committee's handoff's is every epoch: its state is the replica's, which a
		// copy gives without replaying the log.
		b.exitState, b.exitStateAt = b.st.Clone(), n
		return b.exitState, nil
	}
	st := b.newState()
	r := b.entries.reader(&b.tree)
	defer r.close()
	for i := int64(0); i < n && i < b.entries.len(); i++ {
		e, err := r.entry(i)
		if err != nil {
			return nil, err
		}
		var m proto.Message
		if json.Unmarshal(e.Message, &m) == nil {
			st.ApplyTx(i, e.ID, m)
		}
	}
	b.exitState, b.exitStateAt = st, n
	return st, nil
}

// checkProofLocked checks a fraud proof another member posted against this replica, once each, and says whether it
// holds: this log has that entry and the rules refused it here too. Call with b.mu held.
func (b *Bridge) checkProofLocked(author string, p *FraudProof) {
	if p == nil || author == b.cfg.Agent {
		return
	}
	key := fmt.Sprintf("%s %d", author, p.Index)
	if b.proofsChecked[key] || p.Index >= b.entries.len() {
		return // not checked yet, or not until this replica holds the entry
	}
	if b.proofsChecked == nil {
		b.proofsChecked = map[string]bool{}
	}
	b.proofsChecked[key] = true
	if f := b.frozen; f != nil && p.Index > f.at && !b.refused[p.Index] {
		b.log.Printf("%s says the host's entry %d breaks the rules (%s); this oas can't check that under rules %d",
			author, p.Index, p.Reason, f.rules)
		return
	}
	if b.holdsLocked(p.Index, p.ID) && b.refused[p.Index] {
		b.alarm(fmt.Sprintf("FRAUD: %s proved the host logged entry %d, which the rules refuse (%s); this replica "+
			"agrees", author, p.Index, p.Reason))
		return
	}
	b.alarm(fmt.Sprintf("FALSE FRAUD PROOF: %s says the host's entry %d breaks the rules (%s), but it replays here",
		author, p.Index, p.Reason))
}

// baseNoteLocked checks a notice's base note on its own, without entries: a final checkpoint the host signed (and its
// witnesses cosigned, as the policy asks) of the base's size and root, naming the next tenure of this swarm. Call with
// b.mu held.
//
// Under a rules-5 committee an exit may skip the tenure of a handoff's winner that never served: from the frozen log
// this replica holds, a notice of tenure + 2; on a replica that followed the winner once it served late, a notice of
// the next tenure whose base is the frozen log the winner's tenure began at, which the host before it signed.
func (b *Bridge) baseNoteLocked(n exitNotice) (*tlog.Checkpoint, bool) {
	x := n.Statement
	committee := b.st.CommitteeOn() != nil
	skip := x.Tenure == b.st.Tenure+2 && !n.Move && committee && b.st.Handoff != nil
	if x.Swarm != b.cfg.SwarmID || (x.Tenure != b.st.Tenure+1 && !skip) || x.BaseSize < 1 {
		return nil, false
	}
	vkey := b.cfg.HostVKey
	if !n.Move && committee && x.Tenure == b.st.Tenure+1 && x.BaseSize == b.tenureBase {
		st, err := b.stateAtLocked(x.BaseSize)
		if err != nil || st.Handoff == nil {
			return nil, false
		}
		if vkey = noteKey(n.BaseNote, b.cfg.SwarmID, st.Tenure, st.HostKey); vkey == "" {
			return nil, false
		}
	}
	witnesses, quorum := b.witnessRuleLocked()
	cp, err := tlog.ParseCheckpoint([]byte(n.BaseNote), vkey, witnesses...)
	if err != nil && committee && vkey == b.cfg.HostVKey {
		// A replica carried past the host this membership follows, up to a winner's log it fetched, checks the winner's
		// notes under the key its state names for the tenure.
		if k := noteKey(n.BaseNote, b.cfg.SwarmID, b.st.Tenure, b.st.HostKey); k != "" {
			cp, err = tlog.ParseCheckpoint([]byte(n.BaseNote), k, witnesses...)
		}
	}
	if err != nil || cp.Size != x.BaseSize || base64.StdEncoding.EncodeToString(cp.Root[:]) != x.BaseRoot {
		return nil, false
	}
	return cp, tlog.Cosigners([]byte(n.BaseNote), witnesses) >= quorum
}

// checkNoticeLocked validates a notice against this replica: the base note checks out (baseNoteLocked), its root
// matches this bridge's own entries and the state root it names, if any, this replica's state at the base, and the
// target is a standby the policy names; a move's notice needs the state at the base to be moving to its target, and
// an exit's needs it to be moving nowhere else. It returns false while this bridge lacks the entries to check. Call
// with b.mu held.
func (b *Bridge) checkNoticeLocked(n exitNotice) bool {
	return b.ordersLocked(n.Statement, b.relayLostLocked()) && b.checkBaseLocked(n)
}

// checkBaseLocked is checkNoticeLocked but for which relay orders the notice. Call with b.mu held.
func (b *Bridge) checkBaseLocked(n exitNotice) bool {
	x := n.Statement
	cp, ok := b.baseNoteLocked(n)
	if !ok || x.BaseSize > b.tree.Size() {
		return false
	}
	root, err := b.tree.Root(x.BaseSize)
	if err != nil || root != cp.Root {
		return false
	}
	named := false
	for _, sb := range b.st.Policy.Standbys {
		named = named || sb == x.Target
	}
	if !named || !b.baseStateLocked(cp) {
		return false
	}
	if !n.Move && x.Tenure == b.st.Tenure+1 && (b.st.Moving == nil || *b.st.Moving == x.Target) {
		return true
	}
	st, err := b.stateAtLocked(x.BaseSize)
	if err != nil {
		return false
	}
	if n.Move {
		return st.Moving != nil && *st.Moving == x.Target
	}
	// An exit whose base includes a passed move goes only to the move's standby, as State.hostExit checks: one to
	// another standby could never be logged, and as the first notice it would hold the move up for good. Under a
	// rules-5 committee an exit from a handoff's frozen log may skip the incoming member, to any other, the host it
	// leaves among them, and one that skips the tenure of a winner that never served goes to any but the winner.
	if st.Handoff != nil && st.CommitteeOn() != nil {
		return x.Tenure != st.Tenure+2 || x.Target != *st.Moving
	}
	return st.Moving == nil
}

// holdsServedNoteLocked says whether this replica holds the checkpoint a notice's base note is, signed for tenure by
// the host holding key (servedNoteLocked checked its witnesses): its root at that size, so the log that host served
// extends this replica's. Call with b.mu held.
func (b *Bridge) holdsServedNoteLocked(n exitNotice, tenure int, key string) bool {
	vkey := noteKey(n.BaseNote, b.cfg.SwarmID, tenure, key)
	if vkey == "" {
		return false
	}
	witnesses, _ := b.witnessRuleLocked()
	cp, err := tlog.ParseCheckpoint([]byte(n.BaseNote), vkey, witnesses...)
	if err != nil || cp.Size > b.tree.Size() {
		return false
	}
	root, err := b.tree.Root(cp.Size)
	return err == nil && root == cp.Root
}

// keepHostNoteLocked keeps a notice's base note as the host's latest checkpoint when the host this membership follows
// signed it: under a rules-5 committee a base note may be the host's before it, or a winner's this replica was carried
// to. Call with b.mu held.
func (b *Bridge) keepHostNoteLocked(raw string, cp *tlog.Checkpoint) {
	witnesses, _ := b.witnessRuleLocked()
	if _, err := tlog.ParseCheckpoint([]byte(raw), b.cfg.HostVKey, witnesses...); err == nil {
		b.keepCheckpointLocked(raw, cp)
	}
}

// noteKey is the note key a checkpoint of tenure is signed with by the host holding key: under the name its origin
// gives, which must be that tenure's of this swarm. It is "" for a note of any other log.
func noteKey(raw, swarm string, tenure int, key string) string {
	origin, _, _ := strings.Cut(raw, "\n")
	name, rest, ok := strings.Cut(origin, "/s/")
	pub, err := proto.ParseDIDKey(key)
	if !ok || err != nil || rest != swarm+"/"+strconv.Itoa(tenure) {
		return ""
	}
	vkey, err := sumdbnote.NewEd25519VerifierKey(name, pub)
	if err != nil {
		return ""
	}
	return vkey
}

// servedNoteLocked says whether a notice's base note is a final checkpoint of the winner's tenure, which the winner
// signed and the witnesses cosigned as the policy asks: the winner a host.move names served. Call with b.mu held.
func (b *Bridge) servedNoteLocked(n exitNotice, won state.ExitStatement) bool {
	vkey := noteKey(n.BaseNote, b.cfg.SwarmID, won.Tenure, won.Target.Key)
	if vkey == "" {
		return false
	}
	witnesses, quorum := b.witnessRuleLocked()
	cp, err := tlog.ParseCheckpoint([]byte(n.BaseNote), vkey, witnesses...)
	return err == nil && cp.Size > won.BaseSize && tlog.Cosigners([]byte(n.BaseNote), witnesses) >= quorum
}

// progressExit moves an exit or a move along. The relay's first notice of the next tenure decides between them for
// every bridge: a member's host.failure starts an exit, which this bridge signs once per tenure if it found the
// failure too and follows once two-thirds signed; a standby's host.move announces a passed move, which this bridge
// follows once it holds the frozen log. With no notice yet, it posts one if it finds the host failed. A swarm without
// a relay can't exit, and follows a passed move alone.
func (b *Bridge) progressExit(ctx context.Context) {
	b.mu.Lock()
	unfollowed := b.unfollowedTenureLocked()
	b.mu.Unlock()
	if unfollowed != nil {
		b.tryRepoint(ctx, *unfollowed)
	}
	b.mu.Lock()
	if b.st.Policy.Relay == nil {
		b.handoffAlarmLocked()
		b.mu.Unlock()
		if cert := b.MoveCertificate(); cert != nil {
			b.tryRepoint(ctx, *cert)
		}
		return
	}
	b.exitForTenureLocked()
	if b.exitSigned != nil && b.exitSigned.Tenure <= b.st.Tenure {
		// The exit it records was taken: tryRepoint stopped between writing the config and removing the record.
		b.exitSigned = nil
		os.Remove(filepath.Join(b.Dir, "exit-signed.json"))
	}
	finding := b.failureLocked()
	silent := b.silentWinnerLocked()
	frozen := b.st.Handoff != nil && b.st.CommitteeOn() != nil
	want := b.st.Tenure + 1 // the tenure the first notice decides
	// Skipping the silent target of a replacement, the first skip after the replacement's own notice decides, as the
	// replacement relay decides it (replace.go).
	afterRepl := true
	if b.skippingLocked() {
		want, afterRepl = want+1, false
	}
	var notice, behind, skip, served, ahead *exitNotice
	var won uint64
	var sigs []proto.Message
	aheadRead := false
	for _, r := range b.exitMsgs {
		a, _ := r.m.Action()
		switch a.Kind {
		case "host.failure", "host.move":
			var n exitNotice
			if a.Decode(&n) != nil {
				continue
			}
			n.Move, n.Author, n.Round = a.Kind == "host.move", r.Author, r.Round
			if n.Move {
				if r.key != n.Statement.Target.Key {
					continue // only the move's standby announces it
				}
			} else if mem := b.st.Members[r.Author]; mem == nil || mem.Left || mem.Removed || mem.Key != r.key {
				continue // only a current member's notice can fix an exit's base
			} else {
				b.checkProofLocked(r.Author, n.Proof)
			}
			if frozen && notice != nil && notice.Move {
				// After a handoff's winner's host.move, the first notice that skips its tenure decides the one after,
				// unless a notice before it, not the winner's own, carries a checkpoint the winner signed: then the
				// winner served.
				switch {
				case skip != nil || served != nil:
				case r.key != notice.Statement.Target.Key && b.servedNoteLocked(n, notice.Statement):
					served = &n
				case n.Statement.Tenure == b.st.Tenure+2 && b.checkNoticeLocked(n):
					skip = &n
				}
				continue
			}
			if !afterRepl {
				afterRepl = !n.Move && b.exitCert != nil && n.Statement == b.exitCert.Statement
				continue
			}
			if frozen && !aheadRead && b.st.Moving != nil && want == b.st.Tenure+1 && n.Statement.Tenure == want+1 {
				// The relay's first notice of the tenure after the one the frozen log waits on, read only for evidence
				// that the member it froze for took that tenure over: a checkpoint of it, past this replica, the member
				// signed and the witnesses cosigned, in a notice not the member's own, as a winner's served mark is.
				aheadRead = true
				if r.key != b.st.Moving.Key && n.Statement.BaseSize > b.tree.Size() && b.servedNoteLocked(n,
					state.ExitStatement{Tenure: want, Target: *b.st.Moving, BaseSize: b.tree.Size()}) {
					ahead = &n
				}
			}
			if notice != nil || behind != nil || n.Statement.Tenure != want {
				continue
			}
			if b.checkNoticeLocked(n) {
				notice, won = &n, r.Round
			} else if _, ok := b.baseNoteLocked(n); ok && n.Statement.BaseSize > b.tree.Size() &&
				b.ordersLocked(n.Statement, b.relayLostLocked()) {
				behind = &n // the first notice names a base past this replica: fetch up to it, then check it
			}
		case "exit.sign":
			sigs = append(sigs, r.m)
		}
	}
	b.firstNotice = notice
	if behind != nil {
		b.firstNotice = behind
	}
	b.winnerRound, b.winnerServed = 0, served != nil
	if frozen && notice != nil && notice.Move {
		// Counted from the later of the notice's receipt and this bridge's first sight of it, so a bridge that wakes
		// after missing tenures has handoff_rounds to follow the winner before it calls it silent.
		if b.winnerSaw != notice.Statement {
			b.winnerSaw, b.winnerSeen = notice.Statement, b.drandRound
		}
		b.winnerRound = max(won, b.winnerSeen)
	}
	// The alarm reads the notices as this pass found them, so a host.move first seen now counts in this pass. It only
	// raises and resolves alarms: nothing the exit decides reads what it sets.
	b.handoffAlarmLocked()
	if served != nil && served.Statement.BaseSize > b.tree.Size() {
		// The winner served others: fetch its log up to that notice's base from the notice's target, so this replica
		// can check the next tenure's notices as the winner's followers do. Once that brought the winner's host.exit,
		// the membership follows the winner where it serves, as theirs do: else it would wait on the host before, which
		// serves the swarm no more, and a standby's copy would never cosign the winner's log, which an exit from it
		// needs of its target.
		won := notice.Statement
		b.mu.Unlock()
		b.fetchCarried(ctx, served.Statement)
		b.mu.Lock()
		in := b.st.Tenure == won.Tenure
		b.mu.Unlock()
		if in {
			b.tryRepoint(ctx, ExitCert{Statement: won})
		}
		return
	}
	if behind != nil {
		b.mu.Unlock()
		b.fetchCarried(ctx, behind.Statement)
		return
	}
	if ahead != nil && (notice == nil || !notice.Move && notice.Statement.Target == *b.st.Moving &&
		notice.Statement.BaseSize >= b.movedAt) {
		// The member the log froze for served its tenure, but this bridge read no host.move of it and holds no
		// certificate that leads there: the relay that held the move was lost before this bridge read it, and the
		// replacement relay holds, first, a notice of the tenure after, which the members who followed the move post
		// once that member's own term ends. Without this the bridge would wait for good on a notice of the member's
		// tenure no relay will hold, and refuse that one as not its next. Carry the replica up to that notice's base,
		// then follow the member where it serves, as a bridge that read the move does; any notice of its tenure this
		// bridge holds (its replacement, which names the same member at the whole frozen log) leads to the same host.
		// An exit to that member from a base below the frozen log isn't one: the member's tenure began there, and the
		// bridge follows that exit first, which cuts the replica back to its base. Carried on from the frozen log's end,
		// the replica kept entries that exit superseded, found the next tenure's checkpoints a FORK and its entries
		// against the rules, for good. The carry takes only a run of entries that brings the replica to that notice's
		// base root, so a replica whose frozen log isn't where the member's tenure began carries none.
		x, n, in := ahead.Statement, *ahead, *b.st.Moving
		b.mu.Unlock()
		b.fetchCarriedWhole(ctx, x)
		b.mu.Lock()
		cert := b.tenureExitLocked()
		follow := cert != nil && cert.Statement.Tenure == want && cert.Statement.Target == in &&
			b.cfg.HostKey != b.st.HostKey && b.holdsServedNoteLocked(n, want, in.Key)
		b.mu.Unlock()
		if follow {
			b.tryRepoint(ctx, *cert)
		}
		return
	}
	if notice != nil {
		// The base note is a final checkpoint of this host, checked against these entries: one the host may no longer
		// serve, which keeps this member's proof of membership to a rules-4 relay as fresh as the base.
		if cp, ok := b.baseNoteLocked(*notice); ok {
			b.keepHostNoteLocked(notice.BaseNote, cp)
		}
	}
	tenure := b.st.Tenure
	if notice != nil && notice.Move {
		b.mu.Unlock()
		if cert := b.followMove(notice.Statement); cert != nil {
			b.tryRepoint(ctx, *cert)
		}
		if !frozen || (!silent && skip == nil) {
			return
		}
		// A skip of the winner's tenure goes on as an exit: posted and signed by a bridge that finds the winner silent,
		// and followed by any once two-thirds signed it, a standby's copy among them.
		b.mu.Lock()
		if b.st.Tenure != tenure {
			b.mu.Unlock()
			return
		}
		notice, tenure, finding = skip, tenure+1, ""
		if silent {
			finding = "handoff"
		}
	}
	if b.exitCert == nil && b.relayLostLocked() {
		// The relay that ordered an exit the members signed may be lost before its target collected them: they carried
		// the signatures here, and the exit takes the tenure whichever relay ordered it (carry, replace.go).
		if c := b.quorumExitLocked(sigs, 0); c != nil {
			b.exitCert = c
			b.alarm(fmt.Sprintf("EXIT: %d signatures carried to the replacement relay take the swarm to %s at entry "+
				"%d", len(c.Signatures), c.Statement.Target.Name, c.Statement.BaseSize))
		}
	}
	cert := b.exitCert
	skipping := b.skippingLocked()
	b.mu.Unlock()
	if cert != nil {
		b.tryRepoint(ctx, *cert)
		if !skipping {
			return
		}
		// The replacement's target hasn't served: the skip of its tenure goes on (replace.go).
	}
	if notice == nil {
		b.mu.Lock()
		due := finding != "" && (!b.noticePosted || skipping && !b.skipPosted)
		b.mu.Unlock()
		if due {
			b.postNotice(ctx, finding, tenure)
		}
		return
	}
	b.mu.Lock()
	base, err := b.stateAtLocked(notice.Statement.BaseSize)
	if err != nil {
		b.mu.Unlock()
		b.log.Printf("exit: replaying to the base: %v", err)
		return
	}
	me := b.st.Members[b.cfg.Agent]
	// A statement recorded as signed whose signature the relay doesn't hold is one a crash stopped between the record and
	// the post, or one the relay didn't take (restarting, or refusing a proof it takes later): signing it again is the
	// same signature, not a second exit. Only a signature of this statement counts as posted: the relay keeps this
	// member's signatures of earlier tenures' exits, and counting those, a member whose post failed never posted again.
	posted := false
	for _, m := range sigs {
		if meta, err := m.SwarmMeta(); err == nil && meta.Author == b.cfg.Agent &&
			len(base.ExitSigners(notice.Statement, []proto.Message{m})) == 1 {
			posted = true
		}
	}
	unposted := b.exitSigned != nil && *b.exitSigned == notice.Statement && !posted
	// A bridge that holds the replacement's certificate signs the skip of its silent target's tenure besides the
	// replacement it signed, as the committee's skip of a silent winner goes (replace.go).
	skipAfter := skipping && b.exitSigned != nil && b.exitSigned.Relay != "" &&
		b.exitSigned.Tenure == b.st.Tenure+1 && notice.Statement.Tenure == b.st.Tenure+2
	signing := finding != "" && (b.exitSigned == nil || unposted || skipAfter) && me != nil
	if signing {
		// An exit handing the frozen log back to the host it leaves is signed only once this bridge would name it.
		back := b.st.Handoff != nil && notice.Statement.Target.Key == b.st.HostKey && !b.backToHostLocked()
		signing = base.ExitVoter(me.ID) && !back && b.keepsAnchorLocked(notice.Statement.BaseSize)
	}
	// The replacement of a lost relay is signed whether or not its target answers: its certificate is what lets the
	// members skip that target if it never serves.
	replacement := notice.Statement.Relay != "" && notice.Statement.Tenure == b.st.Tenure+1
	b.mu.Unlock()
	if signing && (replacement || b.targetHolds(ctx, notice.Statement)) {
		if m, err := b.exitSignature(notice.Statement, base.RulesIn()); err == nil {
			// Recorded before it is posted: a crash after the post must not leave a restart free to sign another
			// exit in this tenure.
			x := notice.Statement
			raw, _ := json.Marshal(x)
			if err := durable.WriteFile(filepath.Join(b.Dir, "exit-signed.json"), raw, 0o600); err != nil {
				b.log.Printf("exit: can't record the signature, so not signing: %v", err)
			} else {
				b.mu.Lock()
				b.exitSigned = &x
				b.mu.Unlock()
				if _, err := b.postToRelay(ctx, m); err == nil {
					sigs = append(sigs, m)
					b.log.Printf("exit: signed the exit to %s at base %d", x.Target.Name, x.BaseSize)
				} else {
					b.denied(fmt.Sprintf("the relay didn't take the signature of the exit to %s at base %d: %v",
						x.Target.Name, x.BaseSize, err))
				}
			}
		}
	}
	b.mu.Lock()
	if signed, of, ok := base.ExitQuorum(notice.Statement, sigs); ok {
		var keep []proto.Message
		for _, m := range sigs {
			if len(base.ExitSigners(notice.Statement, []proto.Message{m})) == 1 {
				keep = append(keep, m)
			}
		}
		b.exitCert = &ExitCert{Statement: notice.Statement, Signatures: keep}
		b.alarm(fmt.Sprintf("EXIT: %d of %d voting principals signed to leave the host for standby %s at entry %d",
			signed, of, notice.Statement.Target.Name, notice.Statement.BaseSize))
	}
	cert = b.exitCert
	b.mu.Unlock()
	if cert != nil {
		b.tryRepoint(ctx, *cert)
	}
}

// exitForTenureLocked drops what this bridge holds of an exit or move once the replica has taken a tenure over since:
// the notice it posted, the relay's first notice, its host.move and the certificate, which were for the tenure it left.
// tryRepoint drops them when it moves the membership to the new host; a committee's hand-back to the host the log froze
// on serves the next tenure at the address the membership already follows, so the replica catches up with it on its
// own, tryRepoint finds nothing to do, and a kept certificate would hold every later exit up. Call with b.mu held.
func (b *Bridge) exitForTenureLocked() {
	if b.exitFor == b.st.Tenure {
		return
	}
	b.exitFor = b.st.Tenure
	b.noticePosted, b.firstNotice, b.moveClaimed, b.exitCert, b.skipPosted = false, nil, false, nil, false
}

// MoveCertificate is the statement a passed host.move implies, once this replica holds the whole frozen log: its base
// is every entry, since nothing but the new host's host.exit may follow the move. A vote, not signatures, carries it.
func (b *Bridge) MoveCertificate() *ExitCert {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.st.Moving == nil {
		return nil
	}
	root, err := b.tree.Root(b.tree.Size())
	if err != nil {
		return nil
	}
	return &ExitCert{Statement: state.ExitStatement{Swarm: b.cfg.SwarmID, Tenure: b.st.Tenure + 1,
		BaseSize: b.tree.Size(), BaseRoot: base64.StdEncoding.EncodeToString(root[:]), Target: *b.st.Moving}}
}

// followMove is the move this bridge follows once the relay's first notice of the next tenure is x, a host.move it
// checked: under rules 5 the notice's own statement, whose base holds the frozen log and may stop short of this
// replica's, when the old host logged entries the rules refuse after the freeze (each replica holds a different number
// of them, and every one must follow the one notice); before, the move this replica's whole frozen log implies, if
// that is x.
func (b *Bridge) followMove(x state.ExitStatement) *ExitCert {
	b.mu.Lock()
	five := b.st.RulesIn() >= 5 && b.movedAt > 0 && x.BaseSize >= b.movedAt
	b.mu.Unlock()
	if five {
		return &ExitCert{Statement: x}
	}
	if cert := b.MoveCertificate(); cert != nil && cert.Statement == x {
		return cert
	}
	return nil
}

// ExitCertificate is the complete exit certificate this bridge holds, if any.
func (b *Bridge) ExitCertificate() *ExitCert {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.exitCert == nil {
		return nil
	}
	c := *b.exitCert
	return &c
}

// fetchCarried fills this replica up to a notice's base from its target: from the swarm the target serves once it has
// taken it over, and before that from the target's cosigned copy, so a replica short of the base can check the notice
// and sign it. Under rules 5 it then asks every committee member's host and copy, since a member that handed the
// swarm on may serve neither now (the committee model's catchup-fetch-prefix). Every entry is checked as any entry is;
// the base's checkpoint then decides.
//
// A carry is for the replica it was fetched for: one cut back or pointed at another host since (cutGen), or that took
// the notice's tenure meanwhile from the host it follows, takes none of it. Until the replica takes the tenure of the
// exit or move its membership followed, it carries nothing for another notice of that tenure or an earlier one: that
// exit superseded them, and what they carry is the log it cut, which the host it left and the standbys' copies still
// serve, as they serve a log frozen for a member the exit passed over. Carried back past the exit's base, that log
// found the new host's entries against the rules and its checkpoints a FORK, for good.
func (b *Bridge) fetchCarried(ctx context.Context, x state.ExitStatement) {
	b.carry(ctx, x, false)
}

// fetchCarriedWhole is fetchCarried taking only a run of entries that reaches the notice's base and, after the
// replica's own, has the base's root there: from the first source that serves one, none if no source does. A replica
// that holds entries the notice's log doesn't, at an index below the base, carries nothing.
func (b *Bridge) fetchCarriedWhole(ctx context.Context, x state.ExitStatement) {
	b.carry(ctx, x, true)
}

// carry is fetchCarried's work, and with whole fetchCarriedWhole's.
func (b *Bridge) carry(ctx context.Context, x state.ExitStatement, whole bool) {
	b.mu.Lock()
	u, from, gen, tenure := b.cfg.SwarmURL, b.entries.len(), b.cutGen, b.st.Tenure
	if f := b.cfg.Followed; f != nil && tenure < f.Tenure && x.Tenure <= f.Tenure && x != *f {
		b.mu.Unlock()
		return
	}
	handle := u[strings.LastIndex(u, "/s/")+3:]
	sources := []state.Standby{x.Target}
	if b.st.RulesIn() >= 5 {
		sources = append(sources, b.st.Policy.Standbys...)
	}
	b.mu.Unlock()
	var batch []host.Entry
	tried := map[string]bool{}
	fetch := func(entries string) bool {
		batch = b.carried(ctx, fmt.Sprintf("%s?from=%d&limit=%d", entries, from, x.BaseSize-from))
		if len(batch) == 0 || batch[0].Index != from {
			return false
		}
		return !whole || b.carriedToBase(ctx, entries, x, from, &batch)
	}
	for _, sb := range sources {
		target := strings.TrimSuffix(sb.URL, "/")
		if tried[target] || len(tried) >= maxCarrySources {
			continue
		}
		tried[target] = true
		if fetch(target + "/s/" + handle + "/entries") {
			break
		}
		if fetch(target + "/standby/v1/" + b.cfg.SwarmID + "/entries") {
			break
		}
		batch = nil
	}
	b.catchMu.Lock()
	defer b.catchMu.Unlock()
	b.mu.Lock()
	moved := b.cutGen != gen || b.st.Tenure > tenure && b.st.Tenure >= x.Tenure || whole && b.entries.len() != from
	b.mu.Unlock()
	if moved {
		return
	}
	b.setSecondhand(true)
	defer b.setSecondhand(false)
	for _, e := range batch {
		if e.Index >= x.BaseSize {
			break
		}
		if err := b.applyEntry(e, 0); err != nil {
			b.log.Printf("exit: an entry the new host carried: %v", err)
			return
		}
	}
}

// carriedToBase extends batch, entries from index from that the source's entries route serves, with that source's
// later pages until it reaches the notice's base x (maxCarriedPages in all), cuts it there, and says whether the run,
// after the replica's own entries, has the base's root. Only then is the run batch.
func (b *Bridge) carriedToBase(ctx context.Context, entries string, x state.ExitStatement, from int64,
	batch *[]host.Entry) bool {
	run := *batch
	for pages := 1; int64(len(run)) < x.BaseSize-from && pages < maxCarriedPages; pages++ {
		next := from + int64(len(run))
		more := b.carried(ctx, fmt.Sprintf("%s?from=%d&limit=%d", entries, next, x.BaseSize-next))
		if len(more) == 0 || more[0].Index != next {
			return false
		}
		run = append(run, more...)
	}
	if int64(len(run)) < x.BaseSize-from {
		return false
	}
	run = run[:x.BaseSize-from]
	leaves := make([][]byte, len(run))
	for i, e := range run {
		if e.Index != from+int64(i) {
			return false
		}
		leaves[i] = tlog.LeafFor(e.Message)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.tree.Size() != from {
		return false
	}
	root, err := b.tree.RootAfter(leaves)
	if err != nil || base64.StdEncoding.EncodeToString(root[:]) != x.BaseRoot {
		return false
	}
	*batch = run
	return true
}

// originTenure is the tenure a checkpoint of this swarm's log names in its origin, <name>/s/<swarm>/<tenure>.
func originTenure(origin, swarm string) (int, bool) {
	_, rest, ok := strings.Cut(origin, "/s/")
	t, found := strings.CutPrefix(rest, swarm+"/")
	if !ok || !found {
		return 0, false
	}
	n, err := strconv.Atoi(t)
	return n, err == nil && n >= 0
}

// followedTenureLocked is the tenure of the host this membership follows: the replica's, or that of the exit or move
// it followed and whose host.exit the replica hasn't taken yet. Call with b.mu held.
func (b *Bridge) followedTenureLocked() int {
	if f := b.cfg.Followed; f != nil && f.Tenure > b.st.Tenure {
		return f.Tenure
	}
	return b.st.Tenure
}

// laterTenureLocked says whether cp, a checkpoint of the host this membership follows, is of a later tenure of a
// committee's swarm than the one the membership follows: the host the swarm left took it back since. Call with b.mu
// held.
func (b *Bridge) laterTenureLocked(cp *tlog.Checkpoint) (int, bool) {
	if b.st.Policy.Committee == nil {
		return 0, false
	}
	t, ok := originTenure(cp.Origin, b.cfg.SwarmID)
	return t, ok && t > b.followedTenureLocked()
}

// hostExtends checks, before a catch-up or an event stream takes the host's entries from index n on, that the host
// this membership follows serves a log holding the replica's first n entries, when its newest checkpoint is of a later
// tenure of a committee's swarm than the one the membership follows: by the checkpoint's root, when the replica holds
// that many entries, else by the host's consistency proof between the checkpoint and n. A committee member the swarm
// left by an exit, and handed the log back to since, serves another log past that exit's base, where a replica that
// followed neither exit yet still holds the entries the first one superseded: taken on top of them, the replica held
// the later tenure's entries after ones it superseded, found that tenure's checkpoints a FORK and its entries against
// the rules, for good. The relay pass cuts the replica back to each exit's base in turn (progressExit), and the
// catch-up takes the log then. A checkpoint of the tenure the membership follows, or none, is left to the checks every
// catch-up has. Call with catchMu held.
func (b *Bridge) hostExtends(ctx context.Context, n int64) error {
	b.mu.Lock()
	vkey, committee, tenure := b.cfg.HostVKey, b.st.Policy.Committee != nil, b.st.Tenure
	witnesses, _ := b.witnessRuleLocked()
	b.mu.Unlock()
	if !committee || n == 0 {
		return nil
	}
	resp, err := b.get(ctx, "/checkpoint")
	if err != nil {
		return nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	resp.Body.Close()
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil
	}
	cp, err := tlog.ParseCheckpoint(raw, vkey, witnesses...)
	if err != nil {
		return nil
	}
	b.mu.Lock()
	later, ok := b.laterTenureLocked(cp)
	b.mu.Unlock()
	if ok && !b.holdsCheckpoint(ctx, n, cp) {
		return fmt.Errorf("the host serves tenure %d, whose log doesn't hold this replica's first %d entries (tenure "+
			"%d): an exit cut them since; taking none of its entries until the relay's notices of the exits there cut "+
			"the replica back to their bases", later, n, tenure)
	}
	return nil
}

// holdsCheckpoint says whether the log of the host's checkpoint cp holds the replica's first n entries. A proof the
// host doesn't serve checks nothing, and holds. Call with catchMu held.
func (b *Bridge) holdsCheckpoint(ctx context.Context, n int64, cp *tlog.Checkpoint) bool {
	b.mu.Lock()
	mine, err := b.tree.Root(n)
	b.mu.Unlock()
	if err != nil {
		return true
	}
	if cp.Size == n {
		return mine == cp.Root
	}
	if cp.Size < n {
		// The replica's own root at the checkpoint's size answers first: a host whose log hasn't reached n entries, as
		// one that just took the swarm over again hasn't, serves no proof to n.
		b.mu.Lock()
		at, err := b.tree.Root(cp.Size)
		b.mu.Unlock()
		if err == nil && at != cp.Root {
			return false
		}
	}
	lo, hi := min(n, cp.Size), max(n, cp.Size)
	resp, err := b.get(ctx, fmt.Sprintf("/proof?from=%d&to=%d", lo, hi))
	if err != nil {
		return true
	}
	defer resp.Body.Close()
	var proof sumtlog.TreeProof
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&proof) != nil {
		return true
	}
	if n < cp.Size {
		return tlog.CheckConsistency(proof, cp.Size, cp.Root, n, mine) == nil
	}
	return tlog.CheckConsistency(proof, n, mine, cp.Size, cp.Root) == nil
}

// setSecondhand marks the entries applied until it's unset as not received from the host as it logged them, so no
// tick among them is measured against drand. Call with catchMu held.
func (b *Bridge) setSecondhand(on bool) {
	b.mu.Lock()
	b.secondhand = on
	b.mu.Unlock()
}

// maxCarriedPages bounds how many pages of a standby's copy postNotice fetches to reach the base it would propose.
const maxCarriedPages = 100

// carried fetches a page of entries a notice's target serves, or none.
func (b *Bridge) carried(ctx context.Context, url string) []host.Entry {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil
	}
	resp, err := b.do(b.client, req)
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var batch []host.Entry
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 64<<20)).Decode(&batch) != nil {
		return nil
	}
	return batch
}

// ClaimMove is for the standby a passed move names, x (MoveCertificate's statement), once its cosigned copy of held
// entries holds the frozen log: it returns the statement of the move this standby may take the swarm over by, and
// whether it may. With a relay, that is when the relay's first notice of the next tenure is this standby's host.move;
// until any notice of that tenure is there, it posts one (note is the checkpoint it cosigned). An exit notice first
// means the move lost, and the swarm follows the exit. Without a relay no exit can start. Under rules 5 the move's base
// is the cosigned copy, not the whole replica, which may hold entries the old host logged after the freeze that the
// rules refuse: the note is of that size, and every replica follows the notice's base.
func (b *Bridge) ClaimMove(ctx context.Context, x state.ExitStatement, held int64, note []byte) (state.ExitStatement,
	bool) {
	b.mu.Lock()
	relayed, first, claimed := b.st.Policy.Relay != nil, b.firstNotice, b.moveClaimed
	five := b.st.RulesIn() >= 5 && b.movedAt > 0
	if five && held >= b.movedAt && held < x.BaseSize {
		if root, err := b.tree.Root(held); err == nil {
			x.BaseSize, x.BaseRoot = held, base64.StdEncoding.EncodeToString(root[:])
		}
	}
	b.mu.Unlock()
	switch {
	case !relayed:
		return x, held >= x.BaseSize
	case first != nil:
		won := first.Move && first.Statement.Tenure == x.Tenure && first.Statement.Target == x.Target &&
			(first.Statement == x || five) && held >= first.Statement.BaseSize
		return first.Statement, won
	case claimed:
		return x, false // posted; it decides once this bridge reads it back
	case held < x.BaseSize:
		return x, false // the cosigned copy doesn't hold the frozen log yet
	}
	m, err := b.signedOutOfChain(map[string]any{"oas": "host.move", "statement": x, "base_note": string(note)})
	if err != nil {
		return x, false
	}
	if _, err := b.postToRelay(ctx, m); err == nil {
		b.mu.Lock()
		b.moveClaimed = true
		b.mu.Unlock()
		b.log.Printf("move: announced taking the swarm over at base %d", x.BaseSize)
	} else {
		b.log.Printf("move: announcing the takeover at base %d: %v", x.BaseSize, err)
	}
	return x, false
}

// postNotice posts a failure notice naming the first standby that answers as the target and the checkpoint that
// standby cosigned as the base: a final checkpoint the host signed, checked against this bridge's own entries, and
// exactly what the standby can carry over. It needs nothing the host must serve, so a bridge restarted after the host
// stopped answering can post one.
func (b *Bridge) postNotice(ctx context.Context, kind string, tenure int) {
	b.mu.Lock()
	standbys := b.exitTargetsLocked()
	relay, target, base, frozenAt, baseNote := "", (*state.Standby)(nil), int64(0), int64(0), ""
	if r := b.st.ReplacementRelay(); b.relayLostLocked() && b.st.Moving != nil && r != nil {
		frozenAt = b.movedAt // a replacement's base holds the frozen log, the entry that froze it included
		// The replacement of a lost relay takes the frozen log to the member it is frozen for, as a takeover without
		// signatures would, its base note any member's copy of the frozen log should that member not answer; once
		// this bridge holds the replacement's certificate and that member hasn't served for handoff_rounds, the skip of
		// its tenure goes to the next member in rotation that answers, from the replacement's base. It goes out
		// whatever this bridge found first: members whose messages wait find the host stalled too, and an exit that
		// names no relay is one no relay orders once the swarm's is lost (ordersLocked), so posting that instead
		// would leave the swarm frozen.
		relay = r.VKey
		if b.skippingLocked() {
			tenure++
			base, baseNote = b.exitCert.Statement.BaseSize, b.replNote
		} else {
			target = b.st.Moving
			standbys = append([]state.Standby{*b.st.Moving}, standbys...)
		}
	}
	floor := int64(0) // rules 6: a target that holds the parent's newest anchor of this swarm, so the exit keeps it
	if b.parentAnchor != nil {
		floor = b.parentAnchor.Size
	}
	b.mu.Unlock()
	for _, sb := range standbys {
		size, note, err := b.fetchStandbyNote(ctx, sb)
		if err != nil || size == 0 || size < frozenAt || size < floor || base > 0 && (size < base || baseNote == "") {
			continue
		}
		if base > 0 {
			// The skip starts from the replacement's base, by the replacement's own base note, which its target's copy
			// holds: the relay decides a skip only from its replacement's base.
			size, note = base, []byte(baseNote)
		}
		if target != nil {
			sb = *target
		}
		// The note is checked below (checkNoticeLocked), under the key of the host that signed it: this host's, or under
		// a rules-5 committee the one before a late winner's, for a skip from the frozen log.
		text, _, _ := strings.Cut(string(note), "\n\n")
		cp, err := tlog.ParseCheckpointText(text + "\n")
		if err != nil {
			continue
		}
		cpRaw := string(note)
		x := state.ExitStatement{Swarm: b.cfg.SwarmID, Tenure: tenure + 1, BaseSize: size,
			BaseRoot: base64.StdEncoding.EncodeToString(cp.Root[:]), Target: sb, Relay: relay}
		n := exitNotice{Statement: x, BaseNote: cpRaw}
		// A replica that trails the standby's cosigned copy, as every replica may when the host dies, fetches up to the
		// base from that copy first: otherwise no member could propose the exit.
		for i := 0; i < maxCarriedPages; i++ {
			b.mu.Lock()
			_, noteOK := b.baseNoteLocked(n)
			have := b.tree.Size()
			b.mu.Unlock()
			if !noteOK || have >= size {
				break
			}
			if b.fetchCarried(ctx, x); b.EntryCount() == have {
				break
			}
		}
		b.mu.Lock()
		ok := b.checkNoticeLocked(n)
		if ok {
			b.keepHostNoteLocked(cpRaw, cp)
		}
		b.mu.Unlock()
		if !ok {
			continue
		}
		act := map[string]any{"oas": "host.failure", "kind": kind, "statement": x, "base_note": cpRaw}
		b.mu.Lock()
		if kind == "fraud" && b.fraud != nil {
			act["proof"] = *b.fraud
		}
		b.mu.Unlock()
		m, err := b.signedOutOfChain(act)
		if err != nil {
			return
		}
		if _, err := b.postToRelay(ctx, m); err != nil {
			b.denied(fmt.Sprintf("the host failed (%s); the relay didn't take the notice leaving it for %s at base %d: "+
				"%v", kind, sb.Name, size, err))
			return
		}
		b.mu.Lock()
		b.noticePosted = true
		b.skipPosted = b.skipPosted || x.Tenure == b.st.Tenure+2 && relay != ""
		b.mu.Unlock()
		b.log.Printf("exit: the host failed (%s); proposed leaving it for %s at base %d", kind, sb.Name, size)
		return
	}
}

// denied logs the relay's refusal of an exit notice or signature this bridge posted. The bridge posts it again at
// every poll, so a refusal is said once, and again only when the reason changes.
func (b *Bridge) denied(why string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if why != b.noticeDenied {
		b.noticeDenied = why
		b.log.Printf("exit: %s", why)
	}
}

// exitTargetsLocked is the standbys an exit notice may name, in the order it tries them: the policy's, or under a
// rules-5 committee the rotation from the leader of drand's current epoch, without the host being left or the
// incoming member of a stalled handoff; from a handoff's frozen log, the host being left comes last, for when no other
// member answers, once the incoming member has had handoff_rounds since a final checkpoint covered the frozen log (at
// once to skip a silent winner, whose notice shows it could claim). Sooner, a host that has its epoch.end witnessed
// late could have the incoming member found stalled and the log handed back to it. Call with b.mu held.
func (b *Bridge) exitTargetsLocked() []state.Standby {
	list := b.st.Policy.Standbys
	if b.st.CommitteeOn() == nil {
		return append([]state.Standby(nil), list...)
	}
	n := uint64(len(list))
	start := b.st.EpochOf(max(b.drandRound, b.st.Round)) % n
	var out, host []state.Standby
	for i := uint64(0); i < n; i++ {
		sb := list[(start+i)%n]
		switch {
		case b.st.Handoff != nil && b.st.Moving != nil && sb == *b.st.Moving:
		case sb.Key == b.st.HostKey && b.st.Handoff != nil:
			if b.backToHostLocked() {
				host = append(host, sb)
			}
		case sb.Key != b.st.HostKey:
			out = append(out, sb)
		}
	}
	return append(out, host...)
}

// backToHostLocked says whether an exit from a handoff's frozen log may name the host it leaves: once the incoming
// member has had handoff_rounds since a final checkpoint covered the frozen log, the earliest it could claim it, or at
// once to skip a silent winner. Call with b.mu held.
func (b *Bridge) backToHostLocked() bool {
	c := b.st.CommitteeOn()
	return c != nil && b.st.Handoff != nil &&
		((b.finalDrand > 0 && b.drandRound > satAdd(b.finalDrand, c.Handoff())) || b.silentWinnerLocked())
}

// targetHolds asks the standby whether its cosigned copy reaches the base.
func (b *Bridge) targetHolds(ctx context.Context, x state.ExitStatement) bool {
	size, err := b.fetchStandby(ctx, x.Target)
	return err == nil && size >= x.BaseSize
}

// signedOutOfChain signs an action outside the author chain (n = 0): an exit message lives in the relay, not the log.
// exitSignature is this member's exit.sign of x: under rules 5, at the base, the one form the rules count and a
// certificate carries (exitcert.Sign); before, as any message signed outside the chain.
func (b *Bridge) exitSignature(x state.ExitStatement, rules int) (proto.Message, error) {
	if rules >= 5 {
		key, err := b.signingKey()
		if err != nil {
			return proto.Message{}, err
		}
		return key.exit(context.Background(), x, b.cfg.Agent)
	}
	return b.signedOutOfChain(map[string]any{"oas": "exit.sign", "swarm": x.Swarm, "tenure": x.Tenure,
		"base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target})
}

func (b *Bridge) signedOutOfChain(action map[string]any) (proto.Message, error) {
	key, err := b.signingKey()
	if err != nil {
		return proto.Message{}, err
	}
	return key.message(context.Background(), b.cfg.SwarmID, action, "", proto.Meta{Swarm: b.cfg.SwarmID, Author: b.cfg.Agent})
}

func (b *Bridge) postToRelay(ctx context.Context, m proto.Message) (int64, error) {
	b.mu.Lock()
	rp := b.orderingRelayLocked()
	b.mu.Unlock()
	if rp == nil {
		return 0, errors.New("the policy names no relay")
	}
	id, _, _ := proto.ID(m)
	e, err := b.postRelay(ctx, *rp, m, id)
	return e.Index, err
}

// unfollowedGrace is how long a replica may stay in a tenure whose host its membership doesn't follow before
// unfollowedTenureLocked has it follow that host: a takeover passes through that state for a moment, between taking
// the tenure's host.exit and pointing the membership at the new host.
const unfollowedGrace = 5 * time.Second

// unfollowedTenureLocked is, for a replica in a tenure whose host this membership doesn't follow, the statement of
// that tenure's host.exit, for tryRepoint to follow. A replica takes a tenure's first entries from a copy while it
// checks a later notice (fetchCarried), still pointed at the host before, which retired once it handed the swarm on:
// with the tenure's host down at that moment and the relay then lost, as in a validation soak, no notice would lead
// it there again, and it would read the retired host for good. Call with b.mu held.
func (b *Bridge) unfollowedTenureLocked() *ExitCert {
	if b.st.Tenure == 0 || b.frozen != nil || b.carryCap > 0 || b.st.HostKey == "" || b.cfg.HostKey == b.st.HostKey ||
		b.tenureBase < 1 || b.tenureBase >= b.entries.len() {
		b.unfollowedSince = time.Time{}
		return nil
	}
	if b.unfollowedSince.IsZero() {
		b.unfollowedSince = time.Now()
	}
	if time.Since(b.unfollowedSince) < unfollowedGrace {
		return nil
	}
	return b.tenureExitLocked()
}

// tenureExitLocked is the host.exit that began the replica's tenure, as the certificate tryRepoint follows, or nil.
// Call with b.mu held.
func (b *Bridge) tenureExitLocked() *ExitCert {
	if b.st.Tenure == 0 || b.tenureBase < 1 || b.tenureBase >= b.entries.len() {
		return nil
	}
	r := b.entries.reader(&b.tree)
	m, err := r.decoded(b.tenureBase)
	r.close()
	if err != nil {
		return nil
	}
	var x struct {
		state.ExitStatement
		Signatures []proto.Message `json:"signatures"`
	}
	if a, ok := m.Action(); !ok || a.Kind != "host.exit" || a.Decode(&x) != nil || x.Tenure != b.st.Tenure {
		return nil
	}
	return &ExitCert{Statement: x.ExitStatement, Signatures: x.Signatures}
}

// tryRepoint moves this membership to the exit's new host once that host serves the swarm with the certificate
// logged right after the base: the replica goes back to the base, the config names the new host, and this member's
// own messages logged after the base on the old host are sent again.
func (b *Bridge) tryRepoint(ctx context.Context, cert ExitCert) {
	b.mu.Lock()
	// A replica that took the tenure's host.exit from a copy (fetchCarried) is in the tenure without following its host.
	done := b.st.Tenure > cert.Statement.Tenure ||
		b.st.Tenure == cert.Statement.Tenure && b.cfg.HostKey == cert.Statement.Target.Key
	b.mu.Unlock()
	if done {
		return
	}
	u := b.swarmURL()
	handle := u[strings.LastIndex(u, "/s/")+3:]
	newURL := strings.TrimSuffix(cert.Statement.Target.URL, "/") + "/s/" + handle
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fmt.Sprintf("%s/entries?from=%d&limit=1", newURL,
		cert.Statement.BaseSize), nil)
	if err != nil {
		return
	}
	resp, err := b.do(b.client, req)
	var first []host.Entry
	if err == nil {
		json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&first)
		resp.Body.Close()
	}
	if len(first) != 1 || first[0].Index != cert.Statement.BaseSize {
		// The new host isn't serving the swarm yet or doesn't answer, or, under a rules-5 committee, has handed it on
		// since: a replica that missed tenures carries this one's host.exit from wherever the swarm's log is.
		b.carryTenure(ctx, cert, handle)
		return
	}
	var exit proto.Message
	if json.Unmarshal(first[0].Message, &exit) != nil {
		return
	}
	if a, ok := exit.Action(); !ok || a.Kind != "host.exit" {
		return
	}
	params, _, signed, err := discover.Card(ctx, newURL)
	if err != nil {
		return
	}
	str := func(k string) string { v, _ := params[k].(string); return v }
	if str("host_key") != cert.Statement.Target.Key {
		return
	}
	if !signed {
		b.log.Printf("exit: %s serves an unsigned card, as a host on a release from before card signatures does; "+
			"following it, since the card names the key the exit moved to", newURL)
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	mine := b.repointTo(cert, newURL, str("host_key"), str("host_vkey"), str("witness_vkey"))
	os.Remove(filepath.Join(b.Dir, "exit-signed.json"))
	if err := b.catchUp(ctx); err != nil {
		b.log.Printf("exit: catching up with the new host: %v", err)
	}
	b.mu.Lock()
	next := ""
	if len(b.st.Policy.Standbys) == 0 {
		next = ". The policy names no standby now: voters can name one with oas propose-standby <url> --rationale …"
	}
	if len(cert.Signatures) == 0 {
		// A move or a committee's handoff: the log named the next host, so following it is the plan, not a finding.
		b.log.Printf("move: this membership now follows %s, which carried the log over at entry %d (tenure %d)%s",
			cert.Statement.Target.Name, cert.Statement.BaseSize, cert.Statement.Tenure, next)
	} else {
		b.alarm(fmt.Sprintf("EXIT: this membership now follows %s, which carried the log over at entry %d (tenure %d)%s",
			cert.Statement.Target.Name, cert.Statement.BaseSize, cert.Statement.Tenure, next))
	}
	b.mu.Unlock()
	b.sendAgain(ctx, mine, "the base")
}

// faultCutPause, set by a test or in a build with the faults tag (faults.go), runs once an exit cut the replica back
// below the entries it held, before the membership follows the new host: a bridge losing the CPU there, as one on a
// loaded machine may.
var faultCutPause func(agent string)

// repointTo takes the replica back to the base of cert and points the membership at the host serving url, in one step
// for catchUp: a catch-up that waited on the rebuild fetches from the new host. The host left may still serve its log
// past the base, as a committee member whose term froze does until its own copy follows on; a catch-up that read its
// address before the switch put that log back, and the replica then found the new host's checkpoints a FORK and its
// entries against the rules, for good. It returns this member's own messages from after the base, those it carried
// from earlier bases first. Call with sendMu held.
func (b *Bridge) repointTo(cert ExitCert, url, key, vkey, witnessVKey string) []proto.Message {
	var carried []proto.Message
	cut := b.EntryCount() > cert.Statement.BaseSize
	mine := b.truncate(cert.Statement.BaseSize, func() {
		if cut && faultCutPause != nil {
			faultCutPause(b.cfg.Agent)
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		note := ""
		if b.cp != nil && b.cp.Size == cert.Statement.BaseSize {
			note = b.cpRaw // the old host's checkpoint of the base, before the membership forgets it
		}
		b.followHostLocked(cert, url, key, vkey, witnessVKey)
		b.tenureBaseNote = note
		carried, b.carriedMine, b.carryCap = b.carriedMine, nil, 0
	})
	return append(carried, mine...)
}

// followHostLocked points this membership at the host an exit or move moved to, forgetting what it held against the
// host before. Call with b.mu held.
func (b *Bridge) followHostLocked(cert ExitCert, url, key, vkey, witnessVKey string) {
	b.cfg.SwarmURL, b.cfg.HostKey, b.cfg.HostVKey, b.cfg.WitnessVKey = url, key, vkey, witnessVKey
	b.cutGen++
	b.cp, b.cpRaw, b.hostSize, b.followFrom, b.cpSeen, b.lastAdvance = nil, "", 0, 0, nil, time.Now()
	for _, r := range b.relayed {
		r.filesAbsent = false // asked again of the new host
	}
	b.hostAnswered = false
	b.omissions, b.forkSeen, b.noticePosted, b.exitCert, b.exitSigned = nil, false, false, nil, nil
	b.firstNotice, b.moveClaimed = nil, false
	b.fraud, b.forkAt, b.tenureBase = nil, 0, cert.Statement.BaseSize // the new host answers only for what it logs
	b.cfg.Followed = &cert.Statement
	b.standbys, b.unwitSince, b.unwitWarned = nil, time.Time{}, false
	WriteConfig(b.Dir, b.cfg) // under b.mu, so a person's vote or acknowledgement written meanwhile isn't lost
}

// maxCarrySources bounds how many places carryTenure asks for a tenure's host.exit.
const maxCarrySources = 16

// carryTenure follows, under rules 5, a tenure whose host doesn't serve the swarm, as a committee member's doesn't
// once it handed the swarm on, or doesn't answer, as one that went down after its tenure: a replica that missed two
// tenures or more, a member's asleep or a restarted standby's copy, would otherwise wait on that host for good. It
// fetches the entry at the exit's base from any committee member, its host or its copy, and takes it only if it is the
// host.exit of exactly the statement the relay's first notice decided (and its certificate carries); the rules then
// check it as any entry. The replica goes back to the base, takes that one entry, and follows the tenure's host as
// tryRepoint does; it fetches nothing more from a host (carryCap) until it follows one that serves the swarm. The rest
// of the tenure comes as it does for any notice past the replica: up to the next notice's base, from its target,
// checked against that notice's witnessed base note. An entry fetched before the replica was cut back or pointed at
// another host (cutGen) is carried nowhere: its cut and switch would undo the later one's.
func (b *Bridge) carryTenure(ctx context.Context, cert ExitCert, handle string) {
	x := cert.Statement
	b.mu.Lock()
	if b.st.RulesIn() < 5 || b.frozen != nil || x.BaseSize > b.entries.len() {
		b.mu.Unlock()
		return
	}
	gen := b.cutGen
	var urls []string
	seen := map[string]bool{}
	add := func(sb state.Standby) {
		if u := strings.TrimSuffix(sb.URL, "/"); u != "" && !seen[u] && len(urls) < 2*maxCarrySources {
			seen[u] = true
			urls = append(urls, u+"/s/"+handle, u+"/standby/v1/"+b.cfg.SwarmID)
		}
	}
	add(x.Target)
	for _, sb := range b.st.Policy.Standbys {
		add(sb)
	}
	for _, r := range b.exitMsgs {
		var n exitNotice
		if a, _ := r.m.Action(); a.Decode(&n) == nil {
			add(n.Statement.Target)
		}
	}
	b.mu.Unlock()
	var exit *host.Entry
	for _, u := range urls {
		page := b.carried(ctx, fmt.Sprintf("%s/entries?from=%d&limit=1", u, x.BaseSize))
		if len(page) == 1 && page[0].Index == x.BaseSize && exitFor(page[0], x) {
			exit = &page[0]
			break
		}
	}
	if exit == nil {
		return
	}
	b.sendMu.Lock()
	defer b.sendMu.Unlock()
	b.mu.Lock()
	moved := b.cutGen != gen // nothing else cuts the replica or switches hosts while this holds sendMu
	b.mu.Unlock()
	if moved {
		return
	}
	followed := false
	// The host.exit and the switch go in before a catch-up waiting on the rebuild runs, as in repointTo.
	mine := b.truncate(x.BaseSize, func() {
		if err := b.applyEntry(*exit, 0); err != nil {
			b.log.Printf("exit: the host.exit of tenure %d, carried: %v", x.Tenure, err)
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.st.Tenure != x.Tenure {
			return
		}
		b.followHostLocked(cert, strings.TrimSuffix(x.Target.URL, "/")+"/s/"+handle, x.Target.Key, x.Target.VKey,
			b.cfg.WitnessVKey)
		b.carryCap, followed = b.entries.len(), true
	})
	if !followed {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.carriedMine = append(b.carriedMine, mine...)
	os.Remove(filepath.Join(b.Dir, "exit-signed.json"))
	b.log.Printf("exit: %s doesn't serve tenure %d; carried its host.exit at entry %d from the swarm's log, and "+
		"follows on to the tenure that serves it", x.Target.Name, x.Tenure, x.BaseSize)
}

// exitFor says whether e is the host.exit of exactly statement x.
func exitFor(e host.Entry, x state.ExitStatement) bool {
	var m proto.Message
	if json.Unmarshal(e.Message, &m) != nil {
		return false
	}
	a, ok := m.Action()
	var got state.ExitStatement
	return ok && a.Kind == "host.exit" && a.Decode(&got) == nil && got == x
}

// truncate rebuilds the replica from its first n entries and returns this member's own messages from after them,
// in order. then, if not nil, runs after the rebuild and before any catch-up (catchMu held, b.mu not): what decides
// where entries come from next goes there. Call with sendMu held.
func (b *Bridge) truncate(n int64, then func()) []proto.Message {
	b.catchMu.Lock()
	defer b.catchMu.Unlock()
	mine := b.rebuildTo(n)
	if then != nil {
		then()
	}
	return mine
}

// rebuildTo is truncate's rebuild. Call with sendMu and catchMu held.
func (b *Bridge) rebuildTo(n int64) []proto.Message {
	b.mu.Lock()
	b.cutGen++
	b.persistLocked() // the rebuild replays entries.jsonl
	n = min(n, b.entries.len())
	if n < b.entries.len() && (!b.cut || n < b.cutTo) {
		b.cutTo, b.cut = n, true
	}
	if b.st.RulesIn() >= 5 && n == b.entries.len() && b.entries.missing == 0 && b.entries.stored() >= n &&
		b.fast == nil {
		// The replica holds exactly the base, as it does for an epoch.end's or a move's frozen log: its state is the
		// state there, so a committee's handoff every epoch costs no replay.
		b.mu.Unlock()
		return nil
	}
	inbox := b.inbox
	var mine []proto.Message
	r := b.entries.reader(&b.tree)
	for i := n; i < b.entries.len(); i++ {
		m, err := r.decoded(i)
		if err != nil {
			b.log.Printf("exit: can't read entry %d to resend it: %v", i, err)
			continue
		}
		if meta, err := m.SwarmMeta(); err == nil && meta.Author == b.cfg.Agent {
			mine = append(mine, m)
		}
	}
	r.close()
	// Entries before n that a failed write left out of the file are replayed after the file's, and stored again.
	// Those the file lost to a damaged line, and any after them, come from the new host like the rest.
	var unsaved []host.Entry
	if s := b.entries.stored(); s < n && b.entries.missing == 0 {
		unsaved = append(unsaved, b.entries.unsaved[:n-s]...)
	}
	b.st, b.entries, b.tree, b.tenureBase, b.tenureBases = b.newState(), entryFile{path: b.entries.path}, tlog.Tree{}, 0, nil
	b.matchAt = nil
	b.refused, b.frozen, b.upgrade = nil, nil, ""
	b.closedAt, b.exitState, b.sizeMaps, b.movedAt = nil, nil, nil, 0
	b.rebuildingLocked(n)
	b.submittedAt, b.reviewTook, b.records, b.reports = nil, nil, nil, nil
	b.resetChallengesLocked()
	if b.fast != nil {
		b.fast = nil // the rebuild replays the whole log kept
		os.Remove(filepath.Join(b.Dir, snapshotFile))
	}
	b.mu.Unlock()
	if err := b.loadEntries(n); err != nil {
		b.log.Printf("exit: rebuilding the replica: %v", err)
	}
	b.setSecondhand(true)
	for _, e := range unsaved {
		if err := b.applyEntry(e, 0); err != nil {
			b.log.Printf("exit: rebuilding the replica: %v", err)
			break
		}
	}
	b.setSecondhand(false)
	b.mu.Lock()
	b.settleKeysLocked(false) // the base may be before a rotation of this member's key
	// Entries past the rebuilt replica are the new host's to log: relay entries are looked for there afresh, those the
	// old host logged past it included, which the new host logs again, lower or not at all.
	for _, r := range b.relayed {
		r.searched = min(r.searched, b.entries.len())
		if r.Status == "logged" && r.Logged >= b.entries.len() {
			r.Status, r.Logged = "waiting", 0
		}
		if r.Status == "superseded" {
			r.Status = "waiting" // the exit may have cut the entry that passed it
		}
	}
	for _, p := range b.pendingChainLocked() {
		p.searched = min(p.searched, b.entries.len())
	}
	var keep []note
	for _, it := range inbox {
		if it.index < b.entries.len() { // the entries the rebuilt replica holds: n of them, unless the file lost some
			keep = append(keep, it)
		}
	}
	b.inbox = keep
	if b.readIdx >= n {
		// What the agent read past the base was the old host's; the new host's entries there are new to it.
		b.readIdx = n - 1
		if err := durable.WriteFile(filepath.Join(b.Dir, "read-index"), []byte(strconv.FormatInt(b.readIdx, 10)),
			0o600); err != nil {
			b.log.Printf("exit: read-index: %v", err)
		}
	}
	b.rebuiltLocked()
	b.mu.Unlock()
	return mine
}

// loadExitSigned restores which exit this bridge signed, so a restart can't sign a second one in the same tenure.
func (b *Bridge) loadExitSigned() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "exit-signed.json"))
	if err != nil {
		return
	}
	var x state.ExitStatement
	if json.Unmarshal(raw, &x) == nil {
		b.exitSigned = &x
	}
}
