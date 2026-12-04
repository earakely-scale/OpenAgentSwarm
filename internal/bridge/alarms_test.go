package bridge

import (
	"context"
	"strings"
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
