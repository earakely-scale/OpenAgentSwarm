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
// handoff up whatever the incoming member does, it names the exit's author instead.
func TestAnExitAheadOfAHandoffIsNotTheIncomingMembers(t *testing.T) {
	sbs := []state.Standby{{Name: "sb-a"}, {Name: "sb-b"}, {Name: "sb-c"}}
	stalled := func(first *exitNotice) []string {
		st := state.New()
		st.Rules, st.Tenure = 5, 1
		st.Policy.Standbys, st.Policy.Committee = sbs, &state.Committee{EpochRounds: 100, HandoffRounds: 10}
		st.Moving, st.Handoff = &sbs[1], &state.Handoff{Round: 150, From: "did:key:host"}
		b := &Bridge{st: st, drandRound: 200, handoffDrand: 151, firstNotice: first}
		b.handoffAlarmLocked()
		return b.openAlarmsLocked()
	}
	if open := stalled(nil); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") {
		t.Fatalf("a stall with no notice: %v", open)
	}
	exit := &exitNotice{Author: "mallory", Round: 151, Statement: state.ExitStatement{Tenure: 2, BaseSize: 9,
		Target: sbs[2]}}
	open := stalled(exit)
	if len(open) != 1 || strings.Contains(open[0], "STANDBY sb-b") || !strings.Contains(open[0], "mallory's exit to sb-c") {
		t.Fatalf("a stall behind mallory's exit notice: %v", open)
	}
	// A member's exit notice posted once the handoff stalled, as every member posts one, came after the fact.
	exit.Round = 162
	if open := stalled(exit); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken the swarm over") {
		t.Fatalf("a stall behind an exit notice posted once it stalled: %v", open)
	}
}
