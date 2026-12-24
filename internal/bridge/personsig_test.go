package bridge

import (
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestPersonSigRedTeam is the bridge's half of the signing flow's red team: a signature line counts only for the
// statement this replica rebuilds, so one for another swarm, proposal, choice, change or round, one a day old, one by
// a key the log no longer binds, one carried by another principal's agent, and one on a closed proposal are refused,
// each saying why, and a good vote and a good proposal go with person_sig.
func TestPersonSigRedTeam(t *testing.T) {
	const swarm, alice, bob = "oas1redteam", "anon:aaaa", "anon:bbbb"
	key := persontest.Ed25519(persontest.Seed("bridge red team"))
	old := persontest.Ed25519(persontest.Seed("bridge red team, replaced"))
	other := persontest.Ed25519(persontest.Seed("bridge red team, someone else"))
	open := &state.Proposal{ID: "p-0123456789", Type: "goal.set", Value: "Prove it", Status: "open",
		Thread: "sha256:" + strings.Repeat("ab", 32), Electorate: []string{"a1", "b1"}}
	closed := &state.Proposal{ID: "p-9876543210", Type: "goal.set", Value: "Old", Status: "rejected",
		Thread: "sha256:" + strings.Repeat("cd", 32), Electorate: []string{"a1"}}
	second := &state.Proposal{ID: "p-1111111111", Type: "goal.set", Value: "Another", Status: "open",
		Thread: "sha256:" + strings.Repeat("ef", 32), Electorate: []string{"a1"}}
	st := &state.State{SwarmID: swarm, Rules: 6, Round: 100_000, Members: map[string]*state.Member{
		"a1": {ID: "a1", Principal: alice}, "a2": {ID: "a2", Principal: alice}, "b1": {ID: "b1", Principal: bob}},
		Proposals: map[string]*state.Proposal{open.ID: open, closed.ID: closed, second.ID: second}}
	bound := map[string]LoggedBinding{alice: {Key: key.Key.String(), Entry: "sha256:" + strings.Repeat("0", 64)}}
	ever := map[string]map[string]bool{alice: {key.Key.String(): true, old.Key.String(): true}}

	vote := func(by persontest.Signer, p *state.Proposal, choice string, round uint64) person.SigLine {
		st := person.VoteStatement(swarm, alice, p.ID, p.Thread, p.Type, p.Value, choice, round)
		return person.SigLine{Kind: person.KindVote, Swarm: swarm, Principal: alice, Proposal: p.ID, Choice: choice,
			Round: round, Sig: by.SignStatement(st)}
	}
	good := vote(key, open, "yes", 99_000)
	action, thread, err := personSigAction(st, "a1", bound, ever, good)
	if err != nil {
		t.Fatal(err)
	}
	if ps, _ := action["person_sig"].(person.PersonSig); action["oas"] != "vote.cast" || action["proposal"] != open.ID ||
		action["choice"] != "yes" || ps != good.PersonSig() || thread != open.Thread {
		t.Fatalf("the vote: %v, thread %s", action, thread)
	}
	if _, _, err := personSigAction(st, "a1", bound, ever, vote(key, open, "yes", st.Round-PersonSigRounds)); err != nil {
		t.Fatalf("a signature exactly a day old: %v", err)
	}

	retarget := func(l person.SigLine, f func(*person.SigLine)) person.SigLine { f(&l); return l }
	for _, c := range []struct {
		name  string
		agent string
		line  person.SigLine
		want  string
	}{
		{"another swarm", "a1", retarget(good, func(l *person.SigLine) { l.Swarm = "oas1elsewhere" }),
			"this signature is for swarm oas1elsewhere"},
		{"signed in another swarm", "a1", func() person.SigLine {
			st := person.VoteStatement("oas1elsewhere", alice, open.ID, open.Thread, open.Type, open.Value, "yes", 99_000)
			return retarget(good, func(l *person.SigLine) { l.Sig = key.SignStatement(st) })
		}(), "doesn't check against " + alice + "'s person key"},
		{"another proposal", "a1", retarget(good, func(l *person.SigLine) { l.Proposal = second.ID }),
			"doesn't check against"},
		{"another choice", "a1", retarget(good, func(l *person.SigLine) { l.Choice = "no" }), "doesn't check against"},
		{"another round", "a1", retarget(good, func(l *person.SigLine) { l.Round = 99_001 }), "doesn't check against"},
		{"a day and a round old", "a1", vote(key, open, "yes", st.Round-PersonSigRounds-1),
			"more than a day (28800 rounds) before the swarm's round"},
		{"a round ahead of the replica", "a1", vote(key, open, "yes", st.Round+1), "this replica is at round 100000"},
		{"a replaced key", "a1", vote(old, open, "yes", 99_000), "which the log no longer binds to " + alice +
			": the key has changed"},
		{"a key never bound", "a1", vote(other, open, "yes", 99_000), "doesn't check against"},
		{"a closed proposal", "a1", vote(key, closed, "yes", 99_000), "is rejected: its vote has closed"},
		{"no such proposal", "a1", retarget(good, func(l *person.SigLine) { l.Proposal = "p-ffffffffff" }),
			"no proposal p-ffffffffff"},
		{"another principal's agent", "b1", good, "this signature is for principal " + alice + ", and this agent's is " +
			bob},
		{"an agent without a seat", "a2", good, "a2 holds no seat in p-0123456789's electorate"},
		{"no member", "zz", good, "isn't a current member"},
	} {
		if _, _, err := personSigAction(st, c.agent, bound, ever, c.line); err == nil || !strings.Contains(err.Error(),
			c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if _, _, err := personSigAction(st, "b1", bound, ever, retarget(good, func(l *person.SigLine) { l.Principal = bob })); err == nil ||
		!strings.Contains(err.Error(), "the log binds no person key to "+bob) {
		t.Errorf("a principal with no key bound: %v", err)
	}

	propose := func(typ, value, rationale string, round uint64) person.SigLine {
		st := person.ProposalStatement(swarm, alice, typ, value, rationale, nil, round)
		return person.SigLine{Kind: person.KindProposal, Swarm: swarm, Principal: alice, Type: typ, Value: value,
			Rationale: rationale, Round: round, Sig: key.SignStatement(st)}
	}
	p := propose("goal.set", "Prove the conjecture", "The old goal is done", 99_500)
	action, thread, err = personSigAction(st, "a2", bound, ever, p)
	if err != nil {
		t.Fatal(err)
	}
	change, _ := action["change"].(map[string]string)
	if action["oas"] != "proposal.create" || change["type"] != "goal.set" || change["value"] != "Prove the conjecture" ||
		action["rationale"] != "The old goal is done" || thread != "" {
		t.Fatalf("the proposal: %v", action)
	}
	for _, c := range []struct {
		name string
		line person.SigLine
		want string
	}{
		{"another value", retarget(p, func(l *person.SigLine) { l.Value = "Prove another" }), "doesn't check against"},
		{"another rationale", retarget(p, func(l *person.SigLine) { l.Rationale = "Because" }), "doesn't check against"},
		{"another type", retarget(p, func(l *person.SigLine) { l.Type = "charter.set" }), "doesn't check against"},
		{"no rationale", propose("goal.set", "x", " ", 99_500), "a proposal needs a rationale"},
		{"a vote's signature as a proposal", func() person.SigLine {
			return retarget(p, func(l *person.SigLine) { l.Sig = good.Sig; l.Round = good.Round })
		}(), "doesn't check against"},
	} {
		if _, _, err := personSigAction(st, "a1", bound, ever, c.line); err == nil || !strings.Contains(err.Error(),
			c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// TestPersonSigRules7 checks that under rules 7 a line checks against the key the state binds, not the bridge's own
// reading of the log, and that a vote the person signed already is replaced only at a greater round, as the state
// takes it.
func TestPersonSigRules7(t *testing.T) {
	const swarm, alice = "oas1rules7", "anon:aaaa"
	key := persontest.Ed25519(persontest.Seed("bridge rules 7"))
	logged := persontest.Ed25519(persontest.Seed("bridge rules 7, the log's reading"))
	open := &state.Proposal{ID: "p-0123456789", Type: "person.unbind", Value: "anon:bbbb", Status: "open",
		Thread: "sha256:" + strings.Repeat("ab", 32), Electorate: []string{"a1"}, Votes: map[string]string{"a1": "no"},
		Signed: map[string]state.SignedVote{"a1": {Round: 99_000, Key: key.Key.Fingerprint()}}}
	st := &state.State{SwarmID: swarm, Rules: 7, Round: 100_000,
		Members:   map[string]*state.Member{"a1": {ID: "a1", Principal: alice}},
		People:    map[string]*state.Person{alice: {Key: key.Key.String()}},
		Proposals: map[string]*state.Proposal{open.ID: open}}
	bound := map[string]LoggedBinding{alice: {Key: logged.Key.String()}}
	vote := func(by persontest.Signer, round uint64) person.SigLine {
		st := person.VoteStatement(swarm, alice, open.ID, open.Thread, open.Type, open.Value, "yes", round)
		return person.SigLine{Kind: person.KindVote, Swarm: swarm, Principal: alice, Proposal: open.ID, Choice: "yes",
			Round: round, Sig: by.SignStatement(st)}
	}
	if _, _, err := personSigAction(st, "a1", bound, nil, vote(key, 99_001)); err != nil {
		t.Fatalf("a later signature by the state's key: %v", err)
	}
	for _, c := range []struct {
		name string
		line person.SigLine
		want string
	}{
		{"the log's key, which the state doesn't bind", vote(logged, 99_001), "doesn't check against"},
		{"the round of the counted vote", vote(key, 99_000), "replaces it only with a greater round"},
		{"an earlier round", vote(key, 98_000), "replaces it only with a greater round"},
	} {
		if _, _, err := personSigAction(st, "a1", bound, nil, c.line); err == nil || !strings.Contains(err.Error(),
			c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
}

// TestPersonSigEvidence checks a signed rules-7 case's evidence: the line's evidence goes into the statement the
// replica rebuilds, in the line's order, and into the proposal.create, so a line whose signature covers other evidence,
// or evidence in another order, is refused, as is evidence the rules would refuse; a reset citing none sends none.
func TestPersonSigEvidence(t *testing.T) {
	const swarm, alice = "oas1evidence", "anon:aaaa"
	key := persontest.Ed25519(persontest.Seed("bridge evidence"))
	st := &state.State{SwarmID: swarm, Rules: 7, Round: 100_000, Entries: 50,
		Members: map[string]*state.Member{"a1": {ID: "a1", Principal: alice}, "b1": {ID: "b1", Principal: "anon:bbbb"}},
		People:  map[string]*state.Person{alice: {Key: key.Key.String()}}}
	line := func(typ, value string, cited, signed []int64) person.SigLine {
		stmt := person.ProposalStatement(swarm, alice, typ, value, "It asked for keys", signed, 99_500)
		return person.SigLine{Kind: person.KindProposal, Swarm: swarm, Principal: alice, Type: typ, Value: value,
			Rationale: "It asked for keys", Evidence: cited, Round: 99_500, Sig: key.SignStatement(stmt)}
	}
	removal := func(cited, signed []int64) person.SigLine { return line("member.remove", "b1", cited, signed) }
	action, _, err := personSigAction(st, "a1", nil, nil, removal([]int64{12, 3}, []int64{12, 3}))
	if err != nil {
		t.Fatal(err)
	}
	if ev, _ := action["evidence"].([]int64); fmt.Sprint(ev) != "[12 3]" || action["person_sig"] == nil {
		t.Fatalf("the removal: %v", action)
	}
	action, _, err = personSigAction(st, "a1", nil, nil, line("repo.reset", "core@1", nil, nil))
	if _, cites := action["evidence"]; err != nil || cites {
		t.Fatalf("a reset citing none: %v, %v", action, err)
	}
	reset := line("repo.reset", "core@1", []int64{49}, []int64{49})
	if _, _, err := personSigAction(st, "a1", nil, nil, reset); err != nil {
		t.Fatalf("a reset citing the entry logged last: %v", err)
	}
	for _, c := range []struct {
		name string
		line person.SigLine
		want string
	}{
		{"signed in another order", removal([]int64{12, 3}, []int64{3, 12}), "doesn't check against"},
		{"signed with another entry", removal([]int64{12, 3}, []int64{12, 4}), "doesn't check against"},
		{"signed with an entry left out", removal([]int64{12, 3}, []int64{12}), "doesn't check against"},
		{"signed without its evidence", removal([]int64{12, 3}, nil), "doesn't check against"},
		{"a removal citing none", removal(nil, nil), "under rules 7 a member.remove names evidence"},
		{"an entry not logged yet", removal([]int64{50}, []int64{50}), "entry 50 isn't logged before this one"},
		{"eleven entries", removal([]int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, []int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10,
			11}), "evidence names 1 to 10 entries, not 11"},
		{"an entry twice", removal([]int64{3, 3}, []int64{3, 3}), "names entry 3 twice"},
		{"a goal citing evidence", line("goal.set", "x", []int64{3}, []int64{3}),
			"only a member.remove or a repo.reset cites evidence"},
	} {
		if _, _, err := personSigAction(st, "a1", nil, nil, c.line); err == nil || !strings.Contains(err.Error(),
			c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	st.Rules = 6
	bound := map[string]LoggedBinding{alice: {Key: key.Key.String()}}
	if _, _, err := personSigAction(st, "a1", bound, nil, removal([]int64{3}, []int64{3})); err == nil ||
		!strings.Contains(err.Error(), "this is a member.remove on rules 6") {
		t.Errorf("evidence before rules 7: %v", err)
	}
}

func TestShellJoin(t *testing.T) {
	got := shellJoin("oas", "person", "sign", "https://h.example/s/x#oas1abc", "vote", "p-1", "yes", "it's", "")
	want := `oas person sign 'https://h.example/s/x#oas1abc' vote p-1 yes 'it'\''s' ''`
	if got != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
}
