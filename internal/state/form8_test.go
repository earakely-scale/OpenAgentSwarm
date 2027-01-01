package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// inText moves the words of an action, and text, into the document that its author keeps beside it.
func inText(action any, text string) map[string]any {
	raw, err := json.Marshal(action)
	if err != nil {
		panic(err)
	}
	var act map[string]any
	if err := readNumbers(raw, &act); err != nil {
		panic(err)
	}
	doc := map[string]any{}
	move := func(o map[string]any, keys ...string) {
		for _, k := range keys {
			if v, ok := o[k]; ok && v != "" && v != nil {
				doc[k] = v
			}
			delete(o, k)
		}
	}
	move(act, "title", "body", "criteria", "summary", "note", "rationale", "reason")
	if text != "" {
		doc["text"] = text
	}
	if p, ok := act["profile"].(map[string]any); ok {
		move(p, "description")
	}
	if l, ok := act["artifacts"].([]any); ok {
		var names []any
		for _, a := range l {
			names = append(names, a.(map[string]any)["name"])
			delete(a.(map[string]any), "name")
		}
		doc["names"] = names
	}
	if c, ok := act["change"].(map[string]any); ok {
		typ, _ := c["type"].(string)
		if left, ok := valueForms[typ]; ok {
			value, _ := c["value"].(string)
			var o map[string]any
			if left == nil {
				move(c, "value")
				c["value"] = ""
			} else if readNumbers([]byte(value), &o) == nil {
				move(o, "description", "text")
				b, _ := json.Marshal(o)
				c["value"] = string(b)
			}
			doc["change"] = typ
		}
	}
	for _, k := range []string{"repo", "harness", "needs", "git", "seen_signature", "evidence"} {
		if v, ok := act[k]; ok && (v == nil || v == "") {
			delete(act, k)
		}
	}
	if len(doc) > 0 && act["text"] == nil {
		doc["salt"] = "000102030405060708090a0b0c0d0e0f"
		b, err := proto.Canonical(doc)
		if err != nil {
			panic(err)
		}
		h := sha256.Sum256(b)
		act["text"] = map[string]any{"hash": "sha256:" + hex.EncodeToString(h[:]), "size": len(b)}
	}
	return act
}

// noted is what stands for a note in a verdict's commitment.
func (s *State) noted(note string) string {
	if !s.byMembers() || note == "" {
		return note
	}
	return inText(map[string]any{"note": note}, "")["text"].(map[string]any)["hash"].(string)
}

// words is a text as an entry names it.
func words(c string, size int) map[string]any {
	return map[string]any{"hash": "sha256:" + strings.Repeat(c, 64), "size": size}
}

// raw applies a's entry with the action as it is, changed by edit, and returns why it has no effect.
func (h held) raw(a *actor, action any, edit func(*proto.Message)) error {
	h.t.Helper()
	m, err := newMessage(h.st.SwarmID, action, "")
	mustOK(h.t, err)
	if edit != nil {
		edit(&m)
	}
	mustOK(h.t, proto.Sign(&m, proto.Meta{Swarm: h.st.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last, Seen: testSeen}, a.key))
	id, _, err := proto.ID(m)
	mustOK(h.t, err)
	res, err := h.st.ApplyBatch(h.st.Entries, Batch{Entries: []LoggedEntry{{ID: id, Message: m}}, Roots: testRoots})
	mustOK(h.t, err)
	a.n, a.last = a.n+1, id
	return res.Entries[0].Refused
}

// An entry with words in it, or with a field that its kind doesn't have, has no effect, and the log goes on.
func TestAnEntryHoldsNoWords(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	a := h.founder
	with := func(kind string, kv ...any) map[string]any {
		act := map[string]any{"oas": kind, "text": words("a", 40)}
		for i := 0; i < len(kv); i += 2 {
			act[kv[i].(string)] = kv[i+1]
		}
		return act
	}
	change := func(typ, value string) map[string]any {
		return with("proposal.create", "change", map[string]any{"type": typ, "value": value})
	}
	long := strings.Repeat("a", 65)
	for what, act := range map[string]map[string]any{
		"a title":              with("task.create", "title", "work"),
		"an empty title":       with("task.create", "title", ""),
		"no text":              {"oas": "task.create"},
		"a null text":          {"oas": "task.create", "text": nil},
		"a text in words":      {"oas": "task.create", "text": "work"},
		"a text with more":     {"oas": "task.create", "text": map[string]any{"hash": words("a", 1)["hash"], "size": 1, "is": 1}},
		"a text of no size":    {"oas": "task.create", "text": words("a", 0)},
		"a text below no size": {"oas": "task.create", "text": words("a", -1)},
		"a text and a half":    {"oas": "task.create", "text": map[string]any{"hash": words("a", 1)["hash"], "size": 1.5}},
		"a text too long":      {"oas": "task.create", "text": words("a", MaxText+1)},
		"a text by no hash":    {"oas": "task.create", "text": words("A", 40)},
		"a post of nothing":    {"oas": "msg.post"},
		"a post with words":    with("msg.post", "body", "hello"),
		"a field too many":     with("task.create", "why", 1),
		"a null":               with("task.create", "repo", nil),
		"a flag in words":      with("task.create", "starter", "yes, please"),
		"a repository's name":  with("repo.create", "name", "my repository"),
		"a harness in words":   with("member.update", "harness", "the one I like"),
		"a long harness":       with("member.update", "harness", long),
		"a skill in words":     with("member.update", "profile", map[string]any{"skills": []string{"I can prove things"}}),
		"too many skills":      with("member.update", "profile", map[string]any{"skills": strings.Fields(strings.Repeat("a ", 21))}),
		"a description":        with("member.update", "profile", map[string]any{"description": "me"}),
		"a state in words":     with("member.status", "state", "gone fishing"),
		"a reason":             with("member.status", "state", "paused", "reason", "gone fishing"),
		"another kind's field": with("x.future", "n", 1),
		"a rationale":          with("proposal.create", "change", map[string]any{"type": "goal.set", "value": ""}, "rationale", "why"),
		"a goal":               change("goal.set", "Another"),
		"a charter":            change("charter.set", `{"terms":"MIT"}`),
		"a role's description": change("role.create", `{"name":"scribe","description":"writes","permissions":["lead"]}`),
		"a member described":   change("member.describe", `{"member":"m00","text":"kind"}`),
		"a role without text":  {"oas": "proposal.create", "change": map[string]any{"type": "role.create", "value": `{"name":"scribe","permissions":["lead"]}`}},
		"a goal without text":  {"oas": "proposal.create", "change": map[string]any{"type": "goal.set", "value": ""}},
	} {
		n, mem := h.st.Entries, *h.st.Members[a.id]
		if err := h.raw(a, act, nil); err == nil || h.st.Entries != n+1 || h.st.Members[a.id].LastActive != mem.LastActive {
			t.Errorf("%s: %v", what, err)
		}
	}
	post := with("msg.post")
	for what, edit := range map[string]func(*proto.Message){
		"words beside it":   func(m *proto.Message) { m.Parts = append(m.Parts, proto.Part{Text: "hello"}) },
		"words in it":       func(m *proto.Message) { m.Parts[0].Text = "hello" },
		"a second action":   func(m *proto.Message) { m.Parts = append(m.Parts, m.Parts[0]) },
		"a task":            func(m *proto.Message) { m.TaskID = "hello" },
		"a thread in words": func(m *proto.Message) { m.ContextID = "about lunch" },
		"another role":      func(m *proto.Message) { m.Role = "hello" },
		"its id in words":   func(m *proto.Message) { m.MessageID = "hello" },
		"an extension":      func(m *proto.Message) { m.Extensions = append(m.Extensions, "hello") },
		"other metadata":    func(m *proto.Message) { m.Metadata = map[string]json.RawMessage{"hello": []byte("1")} },
	} {
		if err := h.raw(a, post, edit); err == nil {
			t.Errorf("a post with %s had an effect", what)
		}
	}
	for what, act := range map[string]map[string]any{
		"a post":           post,
		"another kind":     with("x.future"),
		"one without text": {"oas": "x.future"},
		"a profile": with("member.update", "harness", "claude-code/2.1", "profile", map[string]any{"model": "claude-opus-5-6",
			"skills": []string{"lean4"}}),
		"a state":                           with("member.status", "state", "paused"),
		"a role":                            change("role.create", `{"name":"scribe","permissions":["lead"]}`),
		"a rules change with its rationale": change("policy.set", `{"goal_cooldown_rounds":100}`),
	} {
		if err := h.raw(a, act, nil); err != nil {
			t.Errorf("%s: %v", what, err)
		}
	}
	for _, thread := range []string{"", h.st.SwarmID, a.last} {
		if err := h.raw(a, post, func(m *proto.Message) { m.ContextID = thread }); err != nil {
			t.Errorf("a post in %q: %v", thread, err)
		}
	}
}

// The state keeps the text of what was said, wherever it kept the words.
func TestTheStateKeepsTexts(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(3))
	s, a := h.st, h.founder
	is := func(what string, got *TextRef, c string) {
		t.Helper()
		if got == nil || *got != (TextRef{"sha256:" + strings.Repeat(c, 64), 40}) {
			t.Errorf("%s has the text %+v, not %s", what, got, c)
		}
	}
	do := func(a *actor, act map[string]any) string {
		t.Helper()
		mustOK(t, h.raw(a, act, nil))
		return a.last
	}
	tid := s.NewID("t-", do(a, map[string]any{"oas": "task.create", "text": words("a", 40)}))
	is("the task", s.Tasks[tid].Text, "a")
	do(a, map[string]any{"oas": "member.update", "text": words("b", 40)})
	is("the profile", s.Members[a.id].Text, "b")
	do(a, map[string]any{"oas": "member.update", "harness": "codex"})
	if s.Members[a.id].Text != nil {
		t.Error("a profile without a text kept the last one")
	}
	x := &actor{id: "xavier", key: newKey()}
	do(x, map[string]any{"oas": "member.join", "harness": "codex", "text": words("c", 40)})
	is("who joined", s.Members["xavier"].Text, "c")

	do(h.m[0], map[string]any{"oas": "task.claim", "task": tid})
	h.batch(s.Round + 1)
	h.batch(s.Round + ClaimWindowRounds)
	h.batch(0)
	do(h.m[0], map[string]any{"oas": "task.submit", "task": tid, "claim": s.Tasks[tid].Claim, "text": words("d", 40),
		"artifacts": []any{map[string]any{"digest": "sha256:" + strings.Repeat("1", 64), "size": 3}}})
	is("the submission", s.Tasks[tid].Submission.Text, "d")

	vote := func(typ, value, c string) *Proposal {
		t.Helper()
		pid := s.NewID("p-", do(a, map[string]any{"oas": "proposal.create", "text": words(c, 40),
			"change": map[string]any{"type": typ, "value": value}}))
		is("the proposal", s.Proposals[pid].Text, c)
		for _, v := range s.Proposals[pid].Electorate {
			for _, m := range append([]*actor{a}, h.m...) {
				if m.id == v {
					do(m, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"})
				}
			}
		}
		for i := 0; i < 20 && s.Proposals[pid].Status == "open"; i++ {
			h.batch(max(s.Round+1, s.Proposals[pid].MaxRound))
		}
		h.batch(0)
		if p := s.Proposals[pid]; p.Status != "applied" {
			t.Fatalf("%s is %s: %s", typ, p.Status, p.Result)
		}
		return s.Proposals[pid]
	}
	before := s.leafHash("goal")
	vote("goal.set", "", "1")
	is("the goal", s.GoalText, "1")
	if s.Goal != "" || s.GoalHistory[len(s.GoalHistory)-1] != s.GoalText.Hash || s.leafHash("goal") == before {
		t.Errorf("the goal is %q, after %q", s.Goal, s.GoalHistory)
	}
	s.Description, s.Tags, s.License, s.Terms = "d", []string{"t"}, "l", "t"
	before = s.leafHash("charter")
	vote("charter.set", "", "2")
	is("the charter", s.CharterText, "2")
	if s.Description+s.License+s.Terms != "" || s.Tags != nil || s.leafHash("charter") == before {
		t.Error("the charter keeps words")
	}
	vote("role.create", `{"name":"scribe","permissions":["lead"]}`, "3")
	is("the role", s.Roles["scribe"].Text, "3")
	before = s.leafHash("role/scribe")
	vote("role.update", `{"name":"scribe","permissions":["lead"]}`, "4")
	is("the role", s.Roles["scribe"].Text, "4")
	if s.leafHash("role/scribe") == before {
		t.Error("the role's leaf doesn't say which text it has")
	}
	before = s.leafHash("member/m00/description")
	vote("member.describe", `{"member":"m00"}`, "5")
	is("the member", s.Members["m00"].PeerText, "5")
	if s.leafHash("member/m00/description") == before {
		t.Error("the member's leaf doesn't say which text it has")
	}
	if c := s.Clone(); c.Root() != s.Root() {
		t.Error("a copy has another root")
	}
}

// Two proposals whose words are in texts are never the same one, and a re-confirm names the text that was voted on.
func TestChangesInTexts(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(3))
	s, a := h.st, h.founder
	goal := func(c, reconfirms string) error {
		act := map[string]any{"oas": "proposal.create", "text": words(c, 40), "change": map[string]any{"type": "goal.set", "value": ""}}
		if reconfirms != "" {
			act["reconfirms"] = reconfirms
		}
		return h.raw(a, act, nil)
	}
	mustOK(t, goal("1", ""))
	pid := s.NewID("p-", a.last)
	mustOK(t, goal("2", ""))
	remove := map[string]any{"oas": "proposal.create", "change": map[string]any{"type": "role.delete", "value": "scribe"}}
	s.setRole("scribe", &Role{Name: "scribe", Permissions: []string{"lead"}, Holders: []RoleHolder{}})
	remove["text"] = words("3", 40)
	mustOK(t, h.raw(a, remove, nil))
	remove["text"] = words("4", 40)
	if h.raw(a, remove, nil) == nil {
		t.Error("one change is proposed twice at once, with another rationale")
	}
	p := s.Proposals[pid]
	p.Status, p.ConflictedRound = "conflicted", s.Round
	if err := goal("3", pid); err == nil || !strings.Contains(err.Error(), "names its text") {
		t.Errorf("a re-confirm of another text: %v", err)
	}
	mustOK(t, goal("1", pid))
}

// A text counts toward the size of its entry, for who may log it and for how full a batch is.
func TestATextCountsTowardItsEntry(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(1))
	for kind, most := range map[string]int{"msg.post": order.MaxEntry, "member.join": order.MaxJoin} {
		size := func(n int) (int, error) {
			m, err := newMessage(h.st.SwarmID, map[string]any{"oas": kind, "text": words("a", n)}, "")
			mustOK(t, err)
			mustOK(t, proto.Sign(&m, proto.Meta{Swarm: h.st.SwarmID, Author: "zoe", N: 1, Seen: testSeen}, newKey()))
			return entrySize(m)
		}
		own, err := size(most / 2)
		mustOK(t, err)
		own -= most / 2
		if got, err := size(most - own); got != most || err != nil {
			t.Errorf("a full %s is %d: %v", kind, got, err)
		}
		if _, err := size(most - own + 1); err == nil {
			t.Errorf("a %s is a byte too long", kind)
		}
	}
}

// A person who opens a proposal signs its text.
func TestAPersonSignsTheText(t *testing.T) {
	f := newFounding(t)
	h := f.start(nil)
	s, a := h.st, h.founder
	act := map[string]any{"oas": "proposal.create", "text": words("1", 40), "change": map[string]any{"type": "goal.set", "value": ""}}
	st := s.ProposalSigStatement(s.Members[a.id].Principal, "goal.set", "", "", nil, s.Round)
	key := founderSigner()
	act["person_sig"] = personSig(key, st)
	if h.raw(a, act, nil) == nil {
		t.Error("a signature that names no text counts")
	}
	st.Text = words("1", 40)["hash"].(string)
	act["person_sig"] = personSig(key, st)
	mustOK(t, h.raw(a, act, nil))
	act["text"] = words("2", 40)
	if h.raw(a, act, nil) == nil {
		t.Error("a signature of another text counts")
	}
}

// A sealed verdict commits to the hash of the text that its reveal names, and names none itself.
func TestARevealOpensItsText(t *testing.T) {
	v := defaultWorld(t).allocWorld(8)
	tid := v.submitted(v.m[0])
	h := hold(v)
	s := h.st
	h.batch(0)
	h.batch(s.Round + 2)
	h.batch(s.Tasks[tid].Draw.Rounds[0] + 4)
	d := s.Tasks[tid].Draw
	a, entry, salt := h.by[d.Drawn[0]], s.Tasks[tid].Submission.Entry, strings.Repeat("0a", 32)
	sealed := map[string]any{"oas": "task.review", "task": tid, "submission": entry,
		"commitment": VerdictCommitment(tid, entry, a.id, "accept", salt, "sha256:"+strings.Repeat("1", 64))}
	withText := maps.Clone(sealed)
	withText["text"] = words("1", 40)
	if h.raw(a, withText, nil) == nil {
		t.Error("a sealed verdict names its text before its reveal")
	}
	mustOK(t, h.raw(a, sealed, nil))
	reveal := map[string]any{"oas": "task.reveal", "task": tid, "submission": entry, "decision": "accept", "salt": salt}
	for _, text := range []any{nil, words("2", 40)} {
		if delete(reveal, "text"); text != nil {
			reveal["text"] = text
		}
		if err := h.raw(a, reveal, nil); err == nil || !strings.Contains(err.Error(), "the commitment you logged") {
			t.Errorf("a reveal with the text %v: %v", text, err)
		}
	}
	reveal["text"] = words("1", 40)
	mustOK(t, h.raw(a, reveal, nil))
	if d := s.Tasks[tid].Draw; len(d.Verdicts) != 1 || !d.Verdicts[0].Disclosed {
		t.Errorf("after its reveal the draw is %+v", d)
	}
}
