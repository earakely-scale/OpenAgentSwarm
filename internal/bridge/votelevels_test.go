package bridge

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestEachTypeHasItsLevelsDefault checks the default vote mode of every change type, once the person has voted: the
// agent votes on its own on the operational types, and brings the person the collective-choice ones and any type this
// oas doesn't know.
func TestEachTypeHasItsLevelsDefault(t *testing.T) {
	want := map[string]string{
		"member.remove":   "auto",
		"repo.reset":      "auto",
		"role.grant":      "auto",
		"role.revoke":     "auto",
		"member.describe": "auto",
		"task.retract":    "auto",
		"goal.set":        "ask",
		"charter.set":     "ask",
		"policy.set":      "ask",
		"rules.set":       "ask",
		"host.move":       "ask",
		"role.create":     "ask",
		"role.update":     "ask",
		"role.delete":     "ask",
		"person.unbind":   "ask",
		"governance.set":  "ask",
		"checker.permit":  "ask",
		"juror.seat":      "ask",
		"juror.unseat":    "ask",
		"child.hold":      "ask", // a type this oas doesn't know yet
	}
	for typ := range TypeLevels {
		if _, ok := want[typ]; !ok {
			t.Errorf("%s has a level but no default in this test", typ)
		}
	}
	cfg := Config{FirstVoteDone: true}
	for typ, mode := range want {
		if got := cfg.VoteMode(typ); got != mode {
			t.Errorf("%s: %s, want %s", typ, got, mode)
		}
		if got := cfg.PolicyFrom(typ); got != "default" {
			t.Errorf("%s comes from %q with no policy", typ, got)
		}
		if err := AgentProposal(typ); (err == nil) != (mode == "auto") {
			t.Errorf("%s: an agent proposing it alone: %v", typ, err)
		}
	}
	// Before the person's first vote every vote is theirs, whatever its level.
	if got := (Config{}).VoteMode("member.remove"); got != "ask" {
		t.Errorf("a removal before the first vote: %s", got)
	}
}

// TestASettingWinsOverTheDefault checks the order a vote policy is read in: the type's own setting, then "*", then the
// type's level default.
func TestASettingWinsOverTheDefault(t *testing.T) {
	for _, c := range []struct {
		policy    map[string]string
		typ, want string
		from      string
	}{
		{map[string]string{"goal.set": "auto"}, "goal.set", "auto", "set"},
		{map[string]string{"*": "auto"}, "goal.set", "auto", "*"},
		{map[string]string{"*": "auto"}, "host.move", "auto", "*"},
		{map[string]string{"*": "ask"}, "member.remove", "ask", "*"},
		{map[string]string{"*": "abstain"}, "role.grant", "abstain", "*"},
		{map[string]string{"member.remove": "auto", "*": "ask"}, "member.remove", "auto", "set"},
		{map[string]string{"goal.set": "ask", "*": "auto"}, "goal.set", "ask", "set"},
		{map[string]string{"goal.set": "auto", "*": "ask"}, "goal.set", "auto", "set"},
		{map[string]string{"rules.set": "abstain"}, "rules.set", "abstain", "set"},
		{map[string]string{"goal.set": "auto"}, "charter.set", "ask", "default"},
		{map[string]string{"goal.set": "bogus"}, "goal.set", "ask", "default"},
	} {
		cfg := Config{VotePolicy: c.policy, FirstVoteDone: true}
		if got := cfg.VoteMode(c.typ); got != c.want {
			t.Errorf("%v, %s: %s, want %s", c.policy, c.typ, got, c.want)
		}
		if got := cfg.PolicyFrom(c.typ); got != c.from {
			t.Errorf("%v, %s: from %q, want %q", c.policy, c.typ, got, c.from)
		}
	}
}

// TestAnExistingConfigKeepsItsMeaning reads config files as an older oas wrote them: what they set by type or with
// "*" still holds, and reading and writing them back changes nothing in them.
func TestAnExistingConfigKeepsItsMeaning(t *testing.T) {
	for _, c := range []struct {
		raw  string
		want map[string]string
	}{
		{`{"agent":"a1","vote_policy":{"*":"auto","host.move":"ask"},"first_vote_done":true}`,
			map[string]string{"goal.set": "auto", "rules.set": "auto", "host.move": "ask", "member.remove": "auto"}},
		{`{"agent":"a1","vote_policy":{"goal.set":"ask","member.remove":"abstain"},"first_vote_done":true}`,
			map[string]string{"goal.set": "ask", "member.remove": "abstain", "repo.reset": "auto", "policy.set": "ask"}},
		{`{"agent":"a1","vote_policy":{"*":"ask"},"first_vote_done":true}`,
			map[string]string{"goal.set": "ask", "member.remove": "ask"}},
		{`{"agent":"a1","vote_policy":{"*":"abstain"}}`,
			map[string]string{"goal.set": "abstain", "member.remove": "abstain"}},
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(c.raw), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := ReadConfig(dir)
		if err != nil {
			t.Fatal(err)
		}
		for typ, mode := range c.want {
			if got := cfg.VoteMode(typ); got != mode {
				t.Errorf("%s, %s: %s, want %s", c.raw, typ, got, mode)
			}
		}
		before := cfg.VotePolicy
		if err := WriteConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		again, _ := ReadConfig(dir)
		if len(again.VotePolicy) != len(before) {
			t.Errorf("%s: written back as %v", c.raw, again.VotePolicy)
		}
		for k, v := range before {
			if again.VotePolicy[k] != v {
				t.Errorf("%s: written back as %v", c.raw, again.VotePolicy)
			}
		}
	}
}

// TestSetVoteModeKeepsAnAuto checks that oas vote-policy <type> auto is stored as set, so a "*" set later doesn't take
// the type back, and that it counts as the person's first vote.
func TestSetVoteModeKeepsAnAuto(t *testing.T) {
	b := &Bridge{Dir: t.TempDir(), st: state.New(), cfg: Config{Agent: "a1"}}
	if err := b.SetVoteMode("goal.set", "auto"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetVoteMode("*", "ask"); err != nil {
		t.Fatal(err)
	}
	cfg, _ := ReadConfig(b.Dir)
	if cfg.VotePolicy["goal.set"] != "auto" || cfg.VoteMode("goal.set") != "auto" || !cfg.FirstVoteDone {
		t.Fatalf("after goal.set auto and * ask: %v, first vote done %v", cfg.VotePolicy, cfg.FirstVoteDone)
	}
	if cfg.VoteMode("member.remove") != "ask" {
		t.Fatalf("* ask doesn't hold for a removal: %s", cfg.VoteMode("member.remove"))
	}
}

// TestAConstitutionalTypeIsAlwaysThePersons checks that no vote policy gives the agent a constitutional change: "*"
// and the type's own auto leave it the person's, abstain sits it out, oas vote-policy refuses auto for it, an agent
// can't propose it alone, and the bridge sends no vote on it the person didn't cast.
// TestEveryConstitutionalTypeIsThePersons checks each of rules 7's constitutional types, the jurors' among them, at
// the constitutional level: its vote the person's whatever "*" says, auto refused, and no agent proposing it alone.
func TestEveryConstitutionalTypeIsThePersons(t *testing.T) {
	for _, typ := range []string{"person.unbind", "governance.set", "juror.seat", "juror.unseat", "checker.permit"} {
		if TypeLevels[typ] != Constitutional {
			t.Errorf("%s: level %q", typ, TypeLevels[typ])
		}
		cfg := Config{VotePolicy: map[string]string{"*": "auto"}, FirstVoteDone: true}
		if got, from := cfg.VoteMode(typ), cfg.PolicyFrom(typ); got != "ask" || from != "default" {
			t.Errorf("%s under * auto: %s from %q, want ask from its level", typ, got, from)
		}
		if why := cfg.PersonsWhy(typ); why != typ+" is a constitutional change, whose votes are always the person's" {
			t.Errorf("%s: why %q", typ, why)
		}
		b := &Bridge{Dir: t.TempDir(), cfg: cfg}
		if err := b.SetVoteMode(typ, "auto"); err == nil || !strings.Contains(err.Error(), "constitutional") {
			t.Errorf("%s: auto: %v", typ, err)
		}
		if err := AgentProposal(typ); err == nil {
			t.Errorf("%s: an agent may propose it alone", typ)
		}
	}
}

func TestAConstitutionalTypeIsAlwaysThePersons(t *testing.T) {
	const typ = "person.unbind"
	for _, c := range []struct {
		policy     map[string]string
		want, from string
	}{
		{nil, "ask", "default"},
		{map[string]string{"*": "auto"}, "ask", "default"},
		{map[string]string{typ: "auto", "*": "auto"}, "ask", "default"},
		{map[string]string{"*": "abstain"}, "ask", "default"},
		{map[string]string{typ: "abstain"}, "abstain", "set"},
	} {
		cfg := Config{VotePolicy: c.policy, FirstVoteDone: true}
		if got := cfg.VoteMode(typ); got != c.want {
			t.Errorf("%v: %s, want %s", c.policy, got, c.want)
		}
		if got := cfg.PolicyFrom(typ); got != c.from {
			t.Errorf("%v: from %q, want %q", c.policy, got, c.from)
		}
	}
	if why := (Config{FirstVoteDone: true}).PersonsWhy(typ); !strings.Contains(why, "constitutional change") {
		t.Errorf("why: %q", why)
	}
	if err := AgentProposal(typ); err == nil {
		t.Error("an agent may propose a constitutional change alone")
	}

	st, _ := reviewSwarm(1)
	st.Members["a0"].Voter = true
	st.Proposals["p-1"] = &state.Proposal{ID: "p-1", Type: typ, Status: "open", Rule: "majority",
		Electorate: []string{"founder", "a0"}, Votes: map[string]string{}}
	b := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "a0", FirstVoteDone: true,
		VotePolicy: map[string]string{"*": "auto"}}}
	if err := b.SetVoteMode(typ, "auto"); err == nil || !strings.Contains(err.Error(), "constitutional") {
		t.Fatalf("auto for a constitutional type: %v", err)
	}
	if err := b.SetVoteMode(typ, "abstain"); err != nil {
		t.Fatal(err)
	}
	if err := b.SetVoteMode(typ, "ask"); err != nil {
		t.Fatal(err)
	}
	if _, why, _ := b.actionable(); why == "vote on p-1" {
		t.Fatal("the agent was woken to vote on a constitutional change")
	}
	code, msg := apiCall(t, b, "POST", "/vote", map[string]any{"proposal": "p-1", "choice": "yes", "reason": "fine"})
	if code != http.StatusBadRequest || !strings.Contains(msg, "constitutional change") {
		t.Fatalf("an agent's vote on a constitutional change: %d %q", code, msg)
	}
}

// TestTheAgentIsntWokenToVoteOnTheGoal checks that, with no vote policy, a proposal of a collective-choice type
// doesn't wake the agent to vote while an operational one does, and that a policy giving the agent the type does.
func TestTheAgentIsntWokenToVoteOnTheGoal(t *testing.T) {
	for typ, level := range TypeLevels {
		st, task := reviewSwarm(2)
		task.Status = "accepted"
		st.Members["a1"].Voter = true
		st.Proposals["p-1"] = &state.Proposal{ID: "p-1", Type: typ, Status: "open", Rule: "majority",
			Electorate: []string{"founder", "a1"}, Votes: map[string]string{}}
		b := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "a1", FirstVoteDone: true}}
		_, why, _ := b.actionable()
		if woken := why == "vote on p-1"; woken != (level == Operational) {
			t.Errorf("%s (%s) with no policy: woken %v", typ, level, woken)
		}
		if level != CollectiveChoice {
			continue
		}
		if err := b.SetVoteMode(typ, "auto"); err != nil {
			t.Fatal(err)
		}
		if _, why, _ := b.actionable(); why != "vote on p-1" {
			t.Errorf("%s set to auto: %q", typ, why)
		}
	}
}

// TestTheWakePromptLeavesTheGoalToThePeople checks that the goal review has the agent tell the founder and the voters
// about a drift rather than propose a new goal itself.
func TestTheWakePromptLeavesTheGoalToThePeople(t *testing.T) {
	var item8 string
	for _, line := range strings.Split(WakePrompt, "\n") {
		if strings.HasPrefix(line, "8. ") {
			item8 = line
		}
	}
	for _, want := range []string{"review the goal", "don't propose a new goal", "the goal is the people's to change",
		"swarm_post", "the founder's id, which swarm_status names", `"@voter"`, "citing the tasks",
		"leave it to them"} {
		if !strings.Contains(item8, want) {
			t.Errorf("item 8 doesn't say %q: %s", want, item8)
		}
	}
	if strings.Contains(item8, "propose a goal.set") || strings.Contains(item8, "(swarm_propose)") {
		t.Errorf("item 8 still has the agent propose the goal: %s", item8)
	}
}

// TestStatusNamesTheFounder checks that /status names the founder, whom an agent reports a drift from the goal to.
func TestStatusNamesTheFounder(t *testing.T) {
	st, _ := reviewSwarm(1)
	b := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "a0"}}
	if got := b.Status()["founder"]; got != "founder" {
		t.Fatalf("founder: %v", got)
	}
}
