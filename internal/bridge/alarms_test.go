package bridge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestConditionAlarmsResolve checks that an alarm about a condition leaves the open alarms once it ends, stays in the
// history, and that a finding never leaves: a repository step's alarm resolves once a reset drops the step.
func TestConditionAlarmsResolve(t *testing.T) {
	st := state.New()
	st.Repos = map[string]*state.Repo{"lib": {Name: "lib", Steps: []state.RepoStep{{Head: "h1"}, {Head: "h2"}}}}
	b := &Bridge{st: st}
	b.alarm("FORK: a finding")
	b.alarmFor("repo\x00lib\x00h2", "REPO lib: step 2 doesn't rebuild")
	b.alarmFor("unwitnessed", "UNWITNESSED: no cosignature")
	b.resolveRepairedLocked()
	if open := b.openAlarmsLocked(); len(open) != 3 {
		t.Fatalf("nothing has ended yet: %v", open)
	}
	b.resolve("unwitnessed")
	st.Repos["lib"].Steps = st.Repos["lib"].Steps[:1] // a reset dropped step 2
	b.resolveRepairedLocked()
	open := b.openAlarmsLocked()
	if len(open) != 1 || !strings.Contains(open[0], "FORK") || len(b.alarms) != 3 {
		t.Fatalf("open %v, history %v", open, b.alarms)
	}
}

// TestStandbyAlarmsLeaveWithTheStandby checks that a standby's alarm resolves once the policy no longer names it,
// and that an alarm raised again for the same condition replaces the older one rather than orphaning it.
func TestStandbyAlarmsLeaveWithTheStandby(t *testing.T) {
	b := &Bridge{st: state.New()}
	b.alarmFor("unkept\x00sb1", "STANDBY sb1 keeps no copy")
	b.alarmFor("unkept\x00sb1", "STANDBY sb1 keeps no copy (raised again)")
	if open := b.openAlarmsLocked(); len(open) != 1 || !strings.Contains(open[0], "again") {
		t.Fatalf("raised twice: %v", open)
	}
	b.standbys = map[string]*StandbyCheck{"sb1": {Name: "sb1", unkept: true}}
	b.CheckStandbys(context.Background()) // the policy names no standby now
	if open := b.openAlarmsLocked(); len(open) != 0 {
		t.Fatalf("a standby the policy dropped still alarms: %v", open)
	}
	if b.standbys["sb1"] != nil {
		t.Fatal("a dropped standby's check stays, so it wouldn't alarm if the policy named it again")
	}
}

// TestAFindingIsRaisedOnce checks that a finding still open isn't raised again, as replaying the log after an exit
// would, while one raised after its condition resolved is.
func TestAFindingIsRaisedOnce(t *testing.T) {
	b := &Bridge{st: state.New()}
	b.alarm("entry 9 breaks the rules")
	b.alarm("entry 9 breaks the rules")
	if len(b.alarms) != 1 {
		t.Fatalf("an open finding raised twice: %v", b.alarms)
	}
	b.alarmFor("unwitnessed", "UNWITNESSED: no cosignature")
	b.resolve("unwitnessed")
	b.alarmFor("unwitnessed", "UNWITNESSED: no cosignature")
	if open := b.openAlarmsLocked(); len(b.alarms) != 3 || len(open) != 2 {
		t.Fatalf("a condition that came back: history %v, open %v", b.alarms, open)
	}
}

// TestTheFounderHearsOfTheFirstJoin checks that the founder's agent is told when the first member joins, and only
// then.
func TestTheFounderHearsOfTheFirstJoin(t *testing.T) {
	st := state.New()
	st.Founder = "founder"
	st.Members["founder"] = &state.Member{ID: "founder"}
	st.Members["alice"] = &state.Member{ID: "alice"}
	b := &Bridge{st: st, cfg: Config{Agent: "founder"}}
	b.noteEffect(3, proto.Message{}, state.Effect{Kind: "member.join", Author: "alice"})
	if len(b.inbox) != 1 || !strings.Contains(b.inbox[0].why, "first member joined") {
		t.Fatalf("the first join: %+v", b.inbox)
	}
	st.Members["bob"] = &state.Member{ID: "bob"}
	b.noteEffect(4, proto.Message{}, state.Effect{Kind: "member.join", Author: "bob"})
	if len(b.inbox) != 1 {
		t.Fatalf("a later join was announced too: %+v", b.inbox)
	}
	alice := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	alice.noteEffect(4, proto.Message{}, state.Effect{Kind: "member.join", Author: "bob"})
	if len(alice.inbox) != 0 {
		t.Fatalf("a member who isn't the founder was told: %+v", alice.inbox)
	}
}

// TestAnExitAheadOfAHandoffIsNotTheIncomingMembers checks the alarm a stalled handoff raises: with no notice of the
// next tenure, the incoming member's own, or an exit posted once the handoff stalled, it names that member, for voters
// to drop; with a member's exit notice first, posted before anyone could find the handoff stalled, which holds the
// handoff up whatever the incoming member does, it names the exit's author instead, with the finding the exit gave and
// when it came: as in a soak, where a member's bridge found the host's clock frozen just before the term ended, one
// such exit can be honest, so the alarm doesn't send voters after its author for it.
func TestAnExitAheadOfAHandoffIsNotTheIncomingMembers(t *testing.T) {
	sbs := []state.Standby{{Name: "sb-a"}, {Name: "sb-b"}, {Name: "sb-c"}}
	stalled := func(first *exitNotice) []string {
		st := state.New()
		st.Rules, st.Tenure = 5, 1
		st.Policy.Standbys, st.Policy.Committee = sbs, &state.Committee{EpochRounds: 100, HandoffRounds: 10}
		st.Moving, st.Handoff = &sbs[1], &state.Handoff{Round: 150, From: "did:key:host"}
		b := &Bridge{st: st, drandRound: 200, handoffDrand: 151, finalDrand: 151, firstNotice: first}
		b.handoffAlarmLocked()
		return b.openAlarmsLocked()
	}
	if open := stalled(nil); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") {
		t.Fatalf("a stall with no notice: %v", open)
	}
	exit := &exitNotice{Kind: "stall", Author: "mallory", Round: 140, Statement: state.ExitStatement{Tenure: 2,
		BaseSize: 9, Target: sbs[2]}}
	open := stalled(exit)
	if len(open) != 1 || strings.Contains(open[0], "STANDBY sb-b") ||
		!strings.Contains(open[0], "mallory's exit to sb-c at entry 9 (a stall finding), received at round 140") ||
		!strings.Contains(open[0], "may be an honest finding") || strings.Contains(open[0], "If mallory posts") {
		t.Fatalf("a stall behind mallory's exit notice: %v", open)
	}
	// A member's exit notice posted once the handoff stalled, as every member posts one, came after the fact.
	exit.Round = 162
	if open := stalled(exit); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") {
		t.Fatalf("a stall behind an exit notice posted once it stalled: %v", open)
	}
}

// frozenForSBB is a bridge whose replica holds a rules-5 handoff's log frozen for sb-b at round 150, first read since
// at 151 with a final checkpoint covering it, under handoff_rounds 10 and relay-2: the handoff is stalled from 162.
func frozenForSBB() *Bridge {
	sbs := []state.Standby{{Name: "sb-a"}, {Name: "sb-b"}, {Name: "sb-c"}}
	st := state.New()
	st.Rules, st.Tenure = 5, 1
	st.Policy.Standbys, st.Policy.Committee = sbs, &state.Committee{EpochRounds: 100, HandoffRounds: 10}
	st.Policy.Relay = &state.Relay{Name: "relay-2", URL: "https://relay-2.example"}
	st.Moving, st.Handoff = &sbs[1], &state.Handoff{Round: 150, From: "did:key:host"}
	return &Bridge{st: st, drandRound: 151, handoffDrand: 151, finalDrand: 151}
}

// alarmsAt sets drand's round, has the bridge read the relay (failed or not) as a relay pass does, then checks the
// handoff, and returns the open alarms.
func alarmsAt(b *Bridge, round uint64, failed bool) []string {
	b.drandRound = round
	b.noteRelayReadLocked(failed)
	b.handoffAlarmLocked()
	return b.openAlarmsLocked()
}

// TestARelayThatDoesntAnswerHoldsAHandoffUp checks the alarm a handoff raises when it stalls while this bridge can't
// read the swarm's relay, as in a soak where the only relay was down across a handoff: a HANDOFF alarm naming the relay
// and since when it hasn't answered, not a STANDBY alarm with advice to drop the member, which can't post its host.move
// there either. Once the relay answers, the member has handoff_rounds from then, and only then is named. A relay that
// came back in the pass that found the handoff stalled, and one this bridge found lost (the RELAY alarm names it), give
// the member handoff_rounds from then too.
func TestARelayThatDoesntAnswerHoldsAHandoffUp(t *testing.T) {
	b := frozenForSBB()
	alarmsAt(b, 140, true)
	open := alarmsAt(b, 200, true)
	if len(open) != 1 || !strings.Contains(open[0], "HANDOFF: the log froze for sb-b") ||
		!strings.Contains(open[0], "relay relay-2 hasn't answered this bridge for 60 rounds, since round 140; the "+
			"policy names no relay to replace it") || strings.Contains(open[0], "STANDBY") ||
		strings.Contains(open[0], "--remove") {
		t.Fatalf("a stall while the relay doesn't answer: %q", open)
	}
	if open := alarmsAt(b, 205, false); len(open) != 0 {
		t.Fatalf("the relay answers again: %q", open)
	}
	if open := alarmsAt(b, 215, false); len(open) != 0 {
		t.Fatalf("handoff_rounds haven't passed since the relay answered: %q", open)
	}
	if open := alarmsAt(b, 216, false); len(open) != 1 ||
		!strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") ||
		!strings.Contains(open[0], "11 rounds past round 205") {
		t.Fatalf("handoff_rounds after the relay answered: %q", open)
	}

	// The relay is back in the very pass that finds the handoff stalled.
	b = frozenForSBB()
	alarmsAt(b, 140, true)
	if open := alarmsAt(b, 170, false); len(open) != 0 {
		t.Fatalf("the relay answered in the pass the stall was found: %q", open)
	}
	if open := alarmsAt(b, 181, false); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken") {
		t.Fatalf("handoff_rounds after that: %q", open)
	}

	// With a replacement relay, this bridge finds the relay lost and reads the replacement: the RELAY alarm names the
	// relay, and the member has handoff_rounds from there, unless the replacement doesn't answer either.
	for _, answers := range []bool{true, false} {
		b = frozenForSBB()
		b.st.Policy.BackupRelay = &state.Relay{Name: "relay-3", URL: "https://relay-3.example"}
		alarmsAt(b, 158, true)
		if open := alarmsAt(b, 165, true); len(open) != 1 || !strings.Contains(open[0], "relay relay-2 hasn't "+
			"answered") || strings.Contains(open[0], "names no relay to replace it") {
			t.Fatalf("a stall before the relay is found lost: %q", open)
		}
		if open := alarmsAt(b, 170, true); len(open) != 1 || !strings.Contains(open[0], "RELAY relay-2 hasn't "+
			"answered for 10 rounds while the log is frozen for sb-b: this bridge reads relay-3") {
			t.Fatalf("the relay found lost: %q", open)
		}
		alarmsAt(b, 175, !answers)
		all := strings.Join(alarmsAt(b, 181, !answers), "\n")
		if answers && !strings.Contains(all, "STANDBY sb-b") || !answers && (strings.Contains(all, "STANDBY") ||
			!strings.Contains(all, "relay relay-3 hasn't answered this bridge since round 175:")) {
			t.Fatalf("handoff_rounds after the relay was found lost, the replacement answering %v: %q", answers, all)
		}
	}
}

// TestAnUnwitnessedFrozenLogHoldsAHandoffUp checks the alarm a handoff raises when it stalls before a final checkpoint
// covers the frozen log, as in a soak where the witness was down across an epoch's end: the incoming member's copy
// cosigns only final checkpoints, so it can't claim the log, and the alarm names the checkpoint, not the member. Once
// one covers it, the member has handoff_rounds from then; an exit the members posted meanwhile, once they found the
// handoff stalled, is what it waits on after that, and the member isn't named however long it does.
func TestAnUnwitnessedFrozenLogHoldsAHandoffUp(t *testing.T) {
	for _, exit := range []bool{false, true} {
		b := frozenForSBB()
		b.finalDrand = 0
		open := alarmsAt(b, 165, false)
		if len(open) != 1 || !strings.Contains(open[0], "HANDOFF: the log froze for sb-b") ||
			!strings.Contains(open[0], "no final checkpoint (the host's, cosigned by the witness quorum) covers it") ||
			strings.Contains(open[0], "STANDBY") || strings.Contains(open[0], "--remove") {
			t.Fatalf("a stall before a final checkpoint covers the frozen log: %q", open)
		}
		if exit {
			// Every member posts an exit once it finds the handoff stalled; the first decides the tenure.
			b.firstNotice = &exitNotice{Kind: "handoff", Author: "alice", Round: 163,
				Statement: state.ExitStatement{Tenure: 2, BaseSize: 9, Target: b.st.Policy.Standbys[2]}}
		}
		b.finalDrand = 170
		open = alarmsAt(b, 172, false)
		if !exit && len(open) != 0 {
			t.Fatalf("a final checkpoint covers the frozen log: %q", open)
		}
		if exit && (len(open) != 1 || !strings.Contains(open[0], "alice's exit to sb-c at entry 9, received at round "+
			"163, before sb-b") || !strings.Contains(open[0], "waits on that exit, not on sb-b")) {
			t.Fatalf("an exit posted while the frozen log wasn't witnessed: %q", open)
		}
		open = alarmsAt(b, 183, false)
		named := len(open) == 1 && strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over")
		if named == exit {
			t.Fatalf("handoff_rounds after a final checkpoint covered the frozen log, an exit first %v: %q", exit, open)
		}
	}
}

// TestAFinalCheckpointBeforeTheStallWasDueStillHeldTheHandoff checks a handoff whose frozen log a final checkpoint
// covered only after the epoch's end but before this bridge would find the stall, as in a soak where the witness came
// back just before: no HANDOFF alarm named the checkpoint, yet the member has handoff_rounds from the read that found
// it, not from the freeze. An exit the members posted meanwhile is what the handoff waits on, and the member isn't
// named.
func TestAFinalCheckpointBeforeTheStallWasDueStillHeldTheHandoff(t *testing.T) {
	for _, exit := range []bool{false, true} {
		b := frozenForSBB()
		b.finalDrand = 0
		if open := alarmsAt(b, 158, false); len(open) != 0 {
			t.Fatalf("before the stall is due: %q", open)
		}
		// The witness came back as the stall came due (handoffDrand 151 + 10), and this bridge's next read, at 162, was
		// its first with a final checkpoint covering the frozen log; no pass named the checkpoint meanwhile.
		b.finalDrand = 162
		if exit {
			b.firstNotice = &exitNotice{Kind: "handoff", Author: "alice", Round: 163,
				Statement: state.ExitStatement{Tenure: 2, BaseSize: 9, Target: b.st.Policy.Standbys[2]}}
		}
		open := alarmsAt(b, 165, false)
		if !exit && len(open) != 0 {
			t.Fatalf("handoff_rounds haven't passed since a final checkpoint covered the frozen log: %q", open)
		}
		if exit && (len(open) != 1 || !strings.Contains(open[0], "alice's exit to sb-c at entry 9, received at round "+
			"163, before sb-b") || !strings.Contains(open[0], "with the way clear (from round 162") ||
			!strings.Contains(open[0], "waits on that exit, not on sb-b")) {
			t.Fatalf("an exit posted before the member had handoff_rounds from the final checkpoint: %q", open)
		}
		open = alarmsAt(b, 173, false)
		named := len(open) == 1 && strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") &&
			strings.Contains(open[0], "past round 162,")
		if named == exit {
			t.Fatalf("handoff_rounds after the final checkpoint, an exit first %v: %q", exit, open)
		}
	}
}

// TestAnExitJustBeforeThisBridgesDeadlineStillNamesTheMember checks a handoff nothing held up: a final checkpoint
// covered the frozen log at this bridge's first read, and the incoming member, down in a soak, never took it. An exit
// another member posted once it found the handoff stalled, before this bridge's own deadline (its first read came a
// round after the freeze), doesn't make the alarm say the handoff waits on that exit: the member is named.
func TestAnExitJustBeforeThisBridgesDeadlineStillNamesTheMember(t *testing.T) {
	b := frozenForSBB()
	b.firstNotice = &exitNotice{Kind: "handoff", Author: "alice", Round: 160,
		Statement: state.ExitStatement{Tenure: 2, BaseSize: 9, Target: b.st.Policy.Standbys[2]}}
	open := alarmsAt(b, 165, false)
	if len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") {
		t.Fatalf("an exit after the stall was due, with nothing holding the member: %q", open)
	}
}

// TestAWinnerHeldByTheRelayIsntSilent checks a handoff whose winner posted its host.move just before the relay went
// down, as in a soak where the relay was down three minutes right after the win: the winner claims the frozen log only
// once it reads its move as the relay's first notice, so it has handoff_rounds from when the relay answers again, and
// isn't named (nor its tenure skipped) the moment it does.
func TestAWinnerHeldByTheRelayIsntSilent(t *testing.T) {
	b := frozenForSBB()
	b.firstNotice = &exitNotice{Move: true, Kind: "host.move", Author: "sb-b", Round: 152,
		Statement: state.ExitStatement{Tenure: 2, BaseSize: 9, Target: b.st.Policy.Standbys[1]}}
	b.winnerRound = 152
	alarmsAt(b, 153, true)
	alarmsAt(b, 170, true)
	if open := alarmsAt(b, 172, false); len(open) != 0 || b.silentWinnerLocked() {
		t.Fatalf("the relay answers again 20 rounds after the win: %q", open)
	}
	open := alarmsAt(b, 183, false)
	if len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b won the relay for tenure 2 at round 152") ||
		!b.silentWinnerLocked() {
		t.Fatalf("handoff_rounds after the relay answered, the winner silent: %q", open)
	}
}

// TestAFinalCheckpointSecondsAfterTheFreezeHoldsNothing checks the handoff of the fast-clock soaks' false HANDOFF: the
// frozen log's final checkpoint came a few rounds after this bridge's first read, as the witness cosigns any freeze, and
// the member the log froze for was down. Members find the stall handoff_rounds after their first read and exit; the
// alarm names the member, not the exit, since nothing held the member up when the stall came due.
func TestAFinalCheckpointSecondsAfterTheFreezeHoldsNothing(t *testing.T) {
	b := frozenForSBB()
	b.finalDrand = 154
	b.firstNotice = &exitNotice{Kind: "handoff", Author: "alice", Round: 162,
		Statement: state.ExitStatement{Tenure: 2, BaseSize: 9, Target: b.st.Policy.Standbys[2]}}
	open := alarmsAt(b, 165, false)
	if len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") {
		t.Fatalf("an exit after the stall was due, the final checkpoint long since there: %q", open)
	}
}

// TestAFinalCheckpointTheWitnessesHeldHoldsTheMember checks the handoff of the fast-clock soaks' false STANDBY: the
// witness was down across the freeze and back a few rounds before the stall was due, so the frozen log's final
// checkpoint came before then, but the host had served it without the witness's cosignature: the witness held it, and
// the member couldn't claim the log until then. A member's exit, posted once it found the stall, came first. The alarm
// names the exit, not the member, which had no handoff_rounds with the way clear. A checkpoint the witness cosigned at
// once (the case above) still holds nothing.
func TestAFinalCheckpointTheWitnessesHeldHoldsTheMember(t *testing.T) {
	exitFirst := func(held bool) *Bridge {
		b := frozenForSBB()
		b.finalDrand, b.finalHeld = 158, held
		b.firstNotice = &exitNotice{Kind: "stall", Author: "alice", Round: 160,
			Statement: state.ExitStatement{Tenure: 2, BaseSize: 9, Target: b.st.Policy.Standbys[2]}}
		return b
	}
	open := alarmsAt(exitFirst(true), 165, false)
	if len(open) != 1 || !strings.Contains(open[0], "HANDOFF: the relay's first notice of tenure 2 is alice's exit to "+
		"sb-c at entry 9, received at round 160, before sb-b") || !strings.Contains(open[0], "from round 158") ||
		!strings.Contains(open[0], "not on sb-b") || strings.Contains(open[0], "--remove") {
		t.Fatalf("an exit while the witness held the final checkpoint: %q", open)
	}
	if open := alarmsAt(exitFirst(false), 165, false); len(open) != 1 ||
		!strings.Contains(open[0], "STANDBY sb-b hasn't taken") {
		t.Fatalf("an exit after a final checkpoint the witness cosigned at once: %q", open)
	}
}

// postsAt sets drand's round and has the bridge note n of its posts to relay rp answered with status: taken (200) or,
// as a relay answers a post it refuses, status and why.
func postsAt(b *Bridge, round uint64, rp state.Relay, n, status int, why string) {
	b.drandRound = round
	for i := 0; i < n; i++ {
		var err error
		if status != http.StatusOK {
			err = fmt.Errorf("%d %s %s", status, http.StatusText(status), why)
		}
		b.noteRelayPostLocked(rp, status, true, err)
	}
}

// The relays' refusals in the soaks that froze while their relay answered every read.
const (
	staleBaseProof = "needs a membership proof: the proof is of the next tenure's log and doesn't show it extends " +
		"the base of 345 entries the tenure began with"
	unsignedProof = "needs a membership proof: the proof checkpoint doesn't verify under the swarm's host key: " +
		"checkpoint not signed by the host"
)

// TestARelayThatRefusesPostsHoldsAHandoffUp checks the alarm a handoff raises when it stalls while the relay answers
// this bridge's reads but refuses its posts, as in two soaks where a backup relay's bug refused every post with a 401:
// the incoming member's host.move, the members' messages and their exits alike. Every bridge named the incoming member
// (STANDBY ... voters can drop it), which was never down. The alarm names the relay and its refusal instead, with no
// advice to drop the member; once the relay takes a post, the member has handoff_rounds from then, and only then is
// named. A bridge that posted nothing before the stall learns of the refusals from its own exit notice, posted once the
// handoff stalled, and the alarm turns from the member to the relay at the third.
func TestARelayThatRefusesPostsHoldsAHandoffUp(t *testing.T) {
	// The first soak: the backup relay, the swarm's since it replaced a lost one, refused every post from the round the
	// log froze, the members' messages among them.
	b := frozenForSBB()
	rp := *b.st.Policy.Relay
	alarmsAt(b, 151, false)
	postsAt(b, 152, rp, 1, http.StatusUnauthorized, staleBaseProof)
	postsAt(b, 155, rp, 2, http.StatusUnauthorized, staleBaseProof)
	open := alarmsAt(b, 200, false)
	if len(open) != 1 || !strings.Contains(open[0], "HANDOFF: the log froze for sb-b at entry 0 (round 150), and "+
		"relay relay-2 answers this bridge but refuses its posts: it refused the last 3, posted since round 152, with "+
		`"401 Unauthorized `+staleBaseProof+`" and took none since`) ||
		!strings.Contains(open[0], "the handoff waits on the relay, not on sb-b") || strings.Contains(open[0], "--remove") {
		t.Fatalf("a stall while the relay refuses this bridge's posts: %q", open)
	}
	postsAt(b, 203, rp, 4, http.StatusUnauthorized, staleBaseProof)
	if open := alarmsAt(b, 203, false); len(open) != 1 || !strings.Contains(open[0], "refuses its posts") {
		t.Fatalf("the relay goes on refusing: %q", open)
	}
	postsAt(b, 205, rp, 1, http.StatusOK, "")
	if open := alarmsAt(b, 205, false); len(open) != 0 {
		t.Fatalf("the relay took a post: %q", open)
	}
	if open := alarmsAt(b, 215, false); len(open) != 0 {
		t.Fatalf("handoff_rounds haven't passed since the relay took a post: %q", open)
	}
	if open := alarmsAt(b, 216, false); len(open) != 1 ||
		!strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") ||
		!strings.Contains(open[0], "11 rounds past round 205") {
		t.Fatalf("handoff_rounds after the relay took a post: %q", open)
	}
	for _, a := range b.alarms[:len(b.alarms)-1] {
		if strings.Contains(a, "STANDBY") {
			t.Fatalf("the member was named while the relay refused this bridge's posts: %q", a)
		}
	}

	// A bridge that posted nothing before the stall: its exit notice, posted every relay pass from the stall, is
	// refused, and the third refusal turns the alarm from the member to the relay.
	b = frozenForSBB()
	if open := alarmsAt(b, 162, false); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken") {
		t.Fatalf("a stall before this bridge posted anything: %q", open)
	}
	for i, round := range []uint64{162, 165, 168} {
		postsAt(b, round, rp, 1, http.StatusUnauthorized, staleBaseProof)
		open := alarmsAt(b, round+1, false)
		if refusing := i == 2; len(open) != 1 || strings.Contains(open[0], "STANDBY") != !refusing ||
			strings.Contains(open[0], "refuses its posts") != refusing {
			t.Fatalf("after %d refused exit notices: %q", i+1, open)
		}
	}

	// The second soak: the relay was lost at the freeze, and the backup that replaced it refused every member's
	// replacement exit (and sb-b's host.move); the alarm names the backup and its refusal, not sb-b.
	b = frozenForSBB()
	b.st.Policy.BackupRelay = &state.Relay{Name: "relay-3", URL: "https://relay-3.example"}
	alarmsAt(b, 140, true)
	if open := alarmsAt(b, 158, true); len(open) != 1 || !strings.Contains(open[0], "RELAY relay-2 hasn't answered") {
		t.Fatalf("the relay found lost at the freeze: %q", open)
	}
	for _, round := range []uint64{158, 161, 164} {
		postsAt(b, round, *b.st.Policy.BackupRelay, 1, http.StatusUnauthorized, unsignedProof)
		alarmsAt(b, round, false)
	}
	all := strings.Join(alarmsAt(b, 170, false), "\n")
	if strings.Contains(all, "STANDBY") || !strings.Contains(all, "relay relay-3 answers this bridge but refuses "+
		`its posts: it refused the last 3, posted since round 158, with "401 Unauthorized `+unsignedProof) {
		t.Fatalf("a stall while the replacement relay refuses this bridge's posts: %q", all)
	}
}

// TestAnIsolatedRefusalDoesntHoldAHandoffUp checks that the incoming member of a stalled handoff is still named when
// the relay takes this bridge's posts, or refused fewer than three in a row for their proofs: a single 401 is what a
// bridge back from an outage gets for a proof gone stale, which a soak saw while nothing held its handoffs up. A relay
// that refuses a post it took the proof of (403), as it refuses a member's exit notice that decides nothing past what
// it holds, takes the incoming member's proof too. Refusals in another tenure or by another relay, refusals of the
// posts themselves, and answers that ask to try again (or none at all: the relay's reads find that), don't count.
func TestAnIsolatedRefusalDoesntHoldAHandoffUp(t *testing.T) {
	stale := "needs a membership proof: the proof checkpoint is of the log sb-a/s/swarm/18, and the relay follows " +
		"the swarm's log sb-a/s/swarm/22"
	lateNotice := "not admitted: a notice of tenure 2, which the relay holds no decision of, is kept only when it " +
		"decides it, and this one doesn't: the relay follows tenure 1"
	other := state.Relay{Name: "relay-9", URL: "https://relay-9.example"}
	for _, c := range []struct {
		name  string
		posts func(b *Bridge, rp state.Relay)
	}{
		{"the relay takes them", func(b *Bridge, rp state.Relay) { postsAt(b, 152, rp, 3, http.StatusOK, "") }},
		{"one refusal", func(b *Bridge, rp state.Relay) { postsAt(b, 158, rp, 1, http.StatusUnauthorized, stale) }},
		{"two refusals, a post taken, two more", func(b *Bridge, rp state.Relay) {
			postsAt(b, 152, rp, 2, http.StatusConflict, "the relay hasn't taken this swarm up yet")
			postsAt(b, 155, rp, 1, http.StatusOK, "")
			postsAt(b, 158, rp, 2, http.StatusUnauthorized, stale)
		}},
		{"late exit notices the relay took the proofs of", func(b *Bridge, rp state.Relay) {
			postsAt(b, 152, rp, 5, http.StatusForbidden, lateNotice)
		}},
		{"two refusals, a late notice, two more", func(b *Bridge, rp state.Relay) {
			postsAt(b, 152, rp, 2, http.StatusUnauthorized, stale)
			postsAt(b, 155, rp, 1, http.StatusForbidden, lateNotice)
			postsAt(b, 158, rp, 2, http.StatusUnauthorized, stale)
		}},
		{"refusals of the posts themselves", func(b *Bridge, rp state.Relay) {
			for _, status := range []int{http.StatusBadRequest, http.StatusUnprocessableEntity,
				http.StatusPreconditionRequired, http.StatusInsufficientStorage, http.StatusInternalServerError} {
				postsAt(b, 152, rp, 2, status, "no")
			}
		}},
		{"refusals in the tenure before", func(b *Bridge, rp state.Relay) {
			b.st.Tenure = 0
			postsAt(b, 120, rp, 5, http.StatusUnauthorized, stale)
			b.st.Tenure = 1
			postsAt(b, 158, rp, 1, http.StatusUnauthorized, stale)
		}},
		{"refusals by another relay", func(b *Bridge, rp state.Relay) {
			postsAt(b, 152, other, 5, http.StatusUnauthorized, stale)
		}},
		{"no answer, or one to try again", func(b *Bridge, rp state.Relay) {
			for _, status := range []int{0, http.StatusTooManyRequests, http.StatusServiceUnavailable,
				http.StatusBadGateway, http.StatusGatewayTimeout, http.StatusRequestTimeout} {
				postsAt(b, 152, rp, 2, status, "try again")
			}
		}},
	} {
		b := frozenForSBB()
		alarmsAt(b, 151, false)
		c.posts(b, *b.st.Policy.Relay)
		if open := alarmsAt(b, 162, false); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken "+
			"the swarm over") || !strings.Contains(open[0], "--remove sb-b") {
			t.Fatalf("%s: a stall with the relay taking this bridge's posts: %q", c.name, open)
		}
	}
}

// TestARelayThatRefusesPostsRaisesARelayAlarm checks the RELAY alarm a bridge raises while the relay it posts to
// refuses its posts, three in a row, and that it resolves once the relay takes one, or once a stalled handoff's alarm
// names the relay and its refusal in its place.
func TestARelayThatRefusesPostsRaisesARelayAlarm(t *testing.T) {
	b := frozenForSBB()
	b.st.Moving, b.st.Handoff = nil, nil
	rp := *b.st.Policy.Relay
	notTakenUp := "the relay hasn't taken this swarm up yet: send the follow note of the relay before"
	check := func(round uint64) []string {
		b.drandRound = round
		b.refusalAlarmLocked()
		return b.openAlarmsLocked()
	}
	postsAt(b, 120, rp, 2, http.StatusConflict, notTakenUp)
	if open := check(121); len(open) != 0 {
		t.Fatalf("two refusals: %q", open)
	}
	postsAt(b, 124, rp, 1, http.StatusConflict, notTakenUp)
	open := check(125)
	if len(open) != 1 || !strings.Contains(open[0], "RELAY relay-2 answers this bridge but refuses its posts: it "+
		`refused the last 3, posted since round 120, with "409 Conflict `+notTakenUp+`" and took none since`) {
		t.Fatalf("three refusals: %q", open)
	}
	postsAt(b, 128, rp, 5, http.StatusConflict, notTakenUp)
	if again := check(129); len(again) != 1 || again[0] != open[0] || len(b.alarms) != 1 {
		t.Fatalf("raised again while the relay goes on refusing: %q", b.alarms)
	}
	postsAt(b, 130, rp, 1, http.StatusOK, "")
	if open := check(131); len(open) != 0 {
		t.Fatalf("the relay took a post: %q", open)
	}
	postsAt(b, 140, rp, 3, http.StatusConflict, notTakenUp)
	check(141)
	b.st.Moving, b.st.Handoff = &b.st.Policy.Standbys[1], &state.Handoff{Round: 150, From: "did:key:host"}
	if open := check(151); len(open) != 1 || !strings.Contains(open[0], "RELAY relay-2 answers this bridge but "+
		"refuses its posts: it refused the last 3, posted since round 140") {
		t.Fatalf("the log froze for a handoff, not stalled yet: %q", open)
	}
	b.drandRound = 162
	b.handoffAlarmLocked()
	if open = check(162); len(open) != 1 || !strings.Contains(open[0], "HANDOFF: the log froze for sb-b") ||
		!strings.Contains(open[0], "relay relay-2 answers this bridge but refuses its posts") {
		t.Fatalf("the handoff alarm names the relay's refusals: %q", open)
	}
}

// TestPostRelayNotesTheRelaysAnswer checks that postRelay notes a relay's refusal of a post for its proof, its status
// and reason trimmed to a line; that an answer to try again isn't one; and that a refusal of a post whose proof the
// relay took (403) ends the run, as a post taken does.
func TestPostRelayNotesTheRelaysAnswer(t *testing.T) {
	var status atomic.Int32
	status.Store(http.StatusConflict)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "the relay hasn't taken\nthis swarm up "+strings.Repeat("x", 300), int(status.Load()))
	}))
	defer srv.Close()
	b := frozenForSBB()
	b.client, b.st.Policy.Relay.URL = srv.Client(), srv.URL
	rp := *b.st.Policy.Relay
	m := proto.Message{}
	var refusal error
	for i := 0; i < 3; i++ {
		if _, refusal = b.postRelay(context.Background(), rp, m, "id"); refusal == nil {
			t.Fatal("a refused post was taken")
		}
	}
	if b.refusingLocked() || b.refusals.posts != 0 {
		t.Fatalf("refusals of posts that carried no proof counted: %+v", b.refusals)
	}
	// This bridge's replica proves nothing; refusals of posts that carried its proof count.
	for i := 0; i < 3; i++ {
		b.noteRelayPostLocked(rp, http.StatusConflict, true, refusal)
	}
	r := b.refusals
	if !b.refusingLocked() || r.posts != 3 || r.relay != rp || !strings.HasPrefix(r.why, "409 Conflict the relay hasn't "+
		"taken this swarm up xxx") || len([]rune(r.why)) != 200 || !strings.HasSuffix(r.why, "…") {
		t.Fatalf("three refused posts: %+v", r)
	}
	status.Store(http.StatusServiceUnavailable)
	b.postRelay(context.Background(), rp, m, "id")
	if b.refusals.posts != 3 {
		t.Fatalf("a 503 counted: %+v", b.refusals)
	}
	status.Store(http.StatusForbidden)
	b.postRelay(context.Background(), rp, m, "id")
	if b.refusingLocked() || b.refusals.posts != 0 {
		t.Fatalf("a relay that took a post's proof and refused the post still refuses: %+v", b.refusals)
	}
	for status, refused := range map[int]bool{0: false, 200: false, 400: false, 401: true, 403: false, 404: false,
		408: false, 409: true, 422: false, 428: false, 429: false, 500: false, 502: false, 503: false, 504: false,
		507: false} {
		if refusedStatus(status) != refused {
			t.Errorf("refusedStatus(%d) = %v", status, !refused)
		}
	}
}
