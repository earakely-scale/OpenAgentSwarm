package bridge

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// apiCall sends one request to b's socket API in process and returns the status and the error it gave, if any.
func apiCall(t *testing.T, b *Bridge, method, path string, body any) (int, string) {
	t.Helper()
	raw, _ := json.Marshal(body)
	rec := httptest.NewRecorder()
	b.api().ServeHTTP(rec, httptest.NewRequest(method, path, bytes.NewReader(raw)))
	var out struct {
		Error string `json:"error"`
	}
	json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out.Error
}

// TestRules4ChangesNeedRules4 proposes rules 4's change types and a re-confirm: on rules 3 the bridge refuses them
// saying the swarm's rules are why, before anything is sent, and on rules 4 a re-confirm must name a conflicted
// proposal.
func TestRules4ChangesNeedRules4(t *testing.T) {
	for _, c := range []struct {
		rules      int
		typ, recon string
		want       string
	}{
		{3, "role.grant", "", "role.grant is a rules-4 change type, and this swarm runs rules 3"},
		{2, "charter.set", "", "charter.set is a rules-4 change type, and this swarm runs rules 2"},
		{3, "member.describe", "", "rules-4 change type"},
		{3, "goal.set", "p-1", "re-confirming a conflicted proposal needs rules 4, and this swarm runs rules 3"},
		{3, "goal.set", "", ""},
		{4, "role.grant", "", ""},
		{4, "goal.set", "p-1", ""},
		{6, "person.unbind", "", "person.unbind is a rules-7 change type, and this swarm runs rules 6"},
		{7, "person.unbind", "", ""},
		{6, "governance.set", "", "governance.set is a rules-7 change type, and this swarm runs rules 6"},
		{7, "governance.set", "", ""},
		{7, "task.retract", "", "no one proposes a task.retract: the rules open that case"},
		{6, "juror.seat", "", "juror.seat is a rules-7 change type, and this swarm runs rules 6"},
		{7, "juror.seat", "", ""},
		{6, "juror.unseat", "", "juror.unseat is a rules-7 change type, and this swarm runs rules 6"},
		{7, "juror.unseat", "", ""},
	} {
		err := CheckProposal(c.rules, c.typ, c.recon)
		if (c.want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), c.want)) {
			t.Errorf("rules %d, %s, reconfirms %q: %v", c.rules, c.typ, c.recon, err)
		}
	}

	st := state.New()
	st.Rules = 3
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	code, msg := apiCall(t, b, "POST", "/propose", map[string]any{"type": "role.grant",
		"value": `{"role":"reviewer","member":"bob"}`, "rationale": "bob reviews well"})
	if code != http.StatusBadRequest || !strings.Contains(msg, "rules-4 change type") {
		t.Fatalf("a role grant on rules 3: %d %q", code, msg)
	}
	st.Rules = 4
	st.Proposals["p-1"] = &state.Proposal{ID: "p-1", Type: "goal.set", Value: "x", Status: "applied", Rule: "majority"}
	for pid, want := range map[string]string{"p-1": "p-1 is applied; only a conflicted proposal is re-confirmed",
		"p-9": `no proposal "p-9"`} {
		code, msg = apiCall(t, b, "POST", "/propose", map[string]any{"reconfirms": pid, "rationale": "still wanted"})
		if code != http.StatusBadRequest || !strings.Contains(msg, want) {
			t.Errorf("re-confirming %s: %d %q", pid, code, msg)
		}
	}
	if typ, value, err := b.reconfirmChangeLocked("p-1", "", ""); err == nil || typ != "" || value != "" {
		t.Fatalf("an applied proposal gave a re-confirm %q %q", typ, value)
	}
	st.Proposals["p-1"].Status = "conflicted"
	if typ, value, err := b.reconfirmChangeLocked("p-1", "", ""); err != nil || typ != "goal.set" || value != "x" {
		t.Fatalf("a re-confirm takes the conflicted proposal's change: %q %q %v", typ, value, err)
	}
}

// TestContestRefusals checks the reasons the bridge gives before an objection is sent: it needs a reason, rules 4, a
// lazy proposal or a voter grant still open to objection, and a seat in its electorate, once.
func TestContestRefusals(t *testing.T) {
	st := state.New()
	st.Rules = 4
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	lazy := func(id, status string, electorate ...string) *state.Proposal {
		p := &state.Proposal{ID: id, Type: "role.grant", Status: status, Rule: "lazy", Electorate: electorate}
		st.Proposals[id] = p
		return p
	}
	lazy("p-ok", "provisional", "alice", "carol")
	lazy("p-open", "open", "alice")
	lazy("p-applied", "applied", "alice")
	lazy("p-out", "open", "carol")
	lazy("p-twice", "open", "alice").Objections = []string{"alice"}
	st.Proposals["p-maj"] = &state.Proposal{ID: "p-maj", Type: "goal.set", Status: "open", Rule: "majority",
		Electorate: []string{"alice"}}
	st.Proposals["p-voter"] = &state.Proposal{ID: "p-voter", Type: "role.grant", Status: "open", Rule: "voter",
		Electorate: []string{"alice"}}
	st.Proposals["p-old"] = &state.Proposal{ID: "p-old", Type: "goal.set", Status: "open", Electorate: []string{"alice"}}
	for pid, want := range map[string]string{
		"p-ok": "", "p-open": "", "p-voter": "",
		"p-applied": "p-applied is applied: it takes no objection now",
		"p-out":     "you aren't in p-out's electorate",
		"p-twice":   "you already objected to p-twice",
		"p-maj":     "p-maj is a majority vote, not a lazy change or a voter grant: vote no on it instead",
		"p-old":     "p-old isn't a rules-4 proposal",
	} {
		err := b.contestRefusalLocked(st.Proposals[pid])
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v, want %q", pid, err, want)
		}
	}
	for body, want := range map[string]map[string]any{
		"an objection needs a reason": {"proposal": "p-ok", "reason": " "},
		`no proposal "p-9"`:           {"proposal": "p-9", "reason": "no"},
		"vote no on it instead":       {"proposal": "p-maj", "reason": "no"},
	} {
		if code, msg := apiCall(t, b, "POST", "/contest", want); code != http.StatusBadRequest ||
			!strings.Contains(msg, body) {
			t.Errorf("/contest %v: %d %q", want, code, msg)
		}
	}
	st.Rules = 3
	if err := b.contestRefusalLocked(st.Proposals["p-ok"]); err == nil || !strings.Contains(err.Error(), "rules 4") {
		t.Fatalf("an objection on rules 3: %v", err)
	}
}

// TestRules4ProposalsSayWhatToDo checks what a member's view of a rules-4 proposal adds: whether it may vote, object
// or re-confirm, until when, and what the status means; and that an objection's vote and a re-confirm reach the
// inbox of the rest of the electorate, as a new proposal does.
func TestRules4ProposalsSayWhatToDo(t *testing.T) {
	st := state.New()
	st.Rules = 4
	st.Round = 5000
	b := &Bridge{st: st, cfg: Config{Agent: "alice", FirstVoteDone: true}}
	st.Proposals["p-lazy"] = &state.Proposal{ID: "p-lazy", Type: "role.grant", Status: "provisional", Rule: "lazy",
		Electorate: []string{"alice", "carol"}, MinRound: 4000, MaxRound: 9000}
	st.Proposals["p-obj"] = &state.Proposal{ID: "p-obj", Type: "role.grant", Status: "open", Rule: "majority",
		Electorate: []string{"alice", "carol"}, Objections: []string{"carol"}, MinRound: 5000, MaxRound: 9000,
		Votes: map[string]string{}}
	st.Proposals["p-conf"] = &state.Proposal{ID: "p-conf", Type: "charter.set", Status: "conflicted",
		Rule: "majority", ConflictedRound: 4500}
	st.Proposals["p-late"] = &state.Proposal{ID: "p-late", Type: "charter.set", Status: "conflicted",
		Rule: "majority", ConflictedRound: 3000}
	st.Proposals["p-old"] = &state.Proposal{ID: "p-old", Type: "goal.set", Status: "open",
		Electorate: []string{"alice"}, Votes: map[string]string{}}
	views := map[string]ProposalView{}
	for _, v := range b.Proposals() {
		views[v.ID] = v
	}
	if v := views["p-lazy"]; !v.CanContest || v.CanVote || !strings.Contains(v.Next, "final at round 9000") {
		t.Errorf("a provisional grant: %+v", v)
	}
	if v := views["p-obj"]; v.CanContest || !v.CanVote || !strings.Contains(v.Next, "objected to by carol") {
		t.Errorf("an objected grant: %+v", v)
	}
	if v := views["p-conf"]; !v.CanReconfirm || v.ReconfirmUntil != 4500+state.DefaultReconfirm ||
		!strings.Contains(v.Next, "reconfirms p-conf") {
		t.Errorf("a conflicted proposal in its window: %+v", v)
	}
	if v := views["p-late"]; v.CanReconfirm || v.ReconfirmUntil != 3000+state.DefaultReconfirm ||
		!strings.Contains(v.Next, "proposed anew") {
		t.Errorf("a conflicted proposal past its window: %+v", v)
	}
	if v := views["p-old"]; !v.CanVote || v.CanContest || v.Next != "" {
		t.Errorf("a rules-3 proposal: %+v", v)
	}

	b.noteEffect(10, proto.Message{}, state.Effect{Kind: "proposal.contest", Author: "carol", Summary: "p-obj"})
	st.Proposals["p-re"] = &state.Proposal{ID: "p-re", Type: "charter.set", Status: "open", Rule: "majority",
		Reconfirms: "p-conf", Electorate: []string{"alice"}, Votes: map[string]string{}}
	b.noteEffect(11, proto.Message{}, state.Effect{Kind: "proposal.create", Author: "carol", Summary: "p-re"})
	// A charter change is the person's by default, so its re-confirm goes to them.
	if len(b.inbox) != 2 || !strings.Contains(b.inbox[0].why, "objected to by carol") ||
		!strings.HasSuffix(b.inbox[0].why, "needs your vote") ||
		!strings.Contains(b.inbox[1].why, "re-confirms p-conf") ||
		!strings.Contains(b.inbox[1].why, "needs your person's vote: charter.set is a collective-choice change") {
		t.Fatalf("the inbox: %+v", b.inbox)
	}
}

// TestDelegateRefusals checks the reasons the bridge gives before a principal.delegate is sent: rules 4, and only
// the principal's voting agent naming another current agent of the same principal.
func TestDelegateRefusals(t *testing.T) {
	st := state.New()
	st.Rules = 4
	st.Members["alice"] = &state.Member{ID: "alice", Principal: "pa", JoinedAt: 1}
	st.Members["alice-2"] = &state.Member{ID: "alice-2", Principal: "pa", JoinedAt: 2}
	st.Members["alice-3"] = &state.Member{ID: "alice-3", Principal: "pa", JoinedAt: 3, Left: true}
	st.Members["carol"] = &state.Member{ID: "carol", Principal: "pc", JoinedAt: 1}
	alice := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	for agent, want := range map[string]string{
		"alice-2": "",
		"alice-3": `"alice-3" is not a current agent of your principal`,
		"carol":   `"carol" is not a current agent of your principal`,
		"alice":   "alice already votes for your principal",
	} {
		err := alice.delegateRefusalLocked(agent)
		if (want == "") != (err == nil) || (err != nil && !strings.Contains(err.Error(), want)) {
			t.Errorf("alice delegating to %s: %v, want %q", agent, err, want)
		}
	}
	second := &Bridge{st: st, cfg: Config{Agent: "alice-2"}}
	if err := second.delegateRefusalLocked("alice-2"); err == nil ||
		!strings.Contains(err.Error(), "alice votes for your principal now, and only it delegates") {
		t.Fatalf("an agent that doesn't vote for its principal delegating: %v", err)
	}
	st.Rules = 3
	if code, msg := apiCall(t, alice, "POST", "/delegate", map[string]any{"agent": "alice-2"}); code !=
		http.StatusBadRequest || !strings.Contains(msg, "needs rules 4, and this swarm runs rules 3") {
		t.Fatalf("a delegation on rules 3: %d %q", code, msg)
	}
}

// TestALazyChangeWakesItsElectorateOnce checks that the worker wakes an agent once to check each rules-4 change that
// applies unless someone objects and that it could object to, not one its person decides, and that the offer outlasts
// a restart.
func TestALazyChangeWakesItsElectorateOnce(t *testing.T) {
	st := state.New()
	st.Rules = 4
	b := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "alice", FirstVoteDone: true}}
	st.Proposals["p-b"] = &state.Proposal{ID: "p-b", Type: "role.grant", Status: "provisional", Rule: "lazy",
		Electorate: []string{"alice"}}
	st.Proposals["p-a"] = &state.Proposal{ID: "p-a", Type: "role.grant", Status: "open", Rule: "voter",
		Electorate: []string{"alice"}}
	st.Proposals["p-out"] = &state.Proposal{ID: "p-out", Type: "role.grant", Status: "open", Rule: "lazy",
		Electorate: []string{"carol"}}
	st.Proposals["p-done"] = &state.Proposal{ID: "p-done", Type: "role.grant", Status: "applied", Rule: "lazy",
		Electorate: []string{"alice"}}
	if got := b.lazyDueLocked(); got != "p-a" {
		t.Fatalf("first due: %q", got)
	}
	b.offeredLazy = map[string]bool{"p-a": true}
	b.saveOfferedLocked()
	again := &Bridge{Dir: b.Dir, st: st, cfg: b.cfg}
	again.loadOffered()
	if got := again.lazyDueLocked(); got != "p-b" {
		t.Fatalf("after p-a was offered and a restart: %q", got)
	}
	again.offeredLazy["p-b"] = true
	if got := again.lazyDueLocked(); got != "" {
		t.Fatalf("woken again for %q", got)
	}
	asks := &Bridge{Dir: t.TempDir(), st: st, cfg: Config{Agent: "alice", VotePolicy: map[string]string{"*": "ask"},
		FirstVoteDone: true}}
	if got := asks.lazyDueLocked(); got != "" {
		t.Fatalf("woke an agent whose person decides role grants for %q", got)
	}
}
