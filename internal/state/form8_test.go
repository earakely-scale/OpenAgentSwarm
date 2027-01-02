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
				c["value"] = compact(o)
			}
			doc["change"] = typ
		} else if value, _ := c["value"].(string); strings.HasPrefix(value, "{") {
			var o map[string]any
			if readNumbers([]byte(value), &o) == nil {
				c["value"] = compact(o)
			}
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

func compact(o map[string]any) string {
	b, err := proto.Canonical(o)
	if err != nil {
		panic(err)
	}
	return string(b)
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

// raw applies a's entry with the action as it is, changed by edit, and returns why it can't be logged or has no effect.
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
	if err != nil {
		return err
	}
	a.n, a.last = a.n+1, id
	return res.Entries[0].Refused
}

// An entry with words in it, or with a field that its kind doesn't have, can't be logged.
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
		"a null text":          {"oas": "task.create", "text": nil},
		"a text in words":      {"oas": "task.create", "text": "work"},
		"a text with more":     {"oas": "task.create", "text": map[string]any{"hash": words("a", 1)["hash"], "size": 1, "is": 1}},
		"a text of no size":    {"oas": "task.create", "text": words("a", 0)},
		"a text below no size": {"oas": "task.create", "text": words("a", -1)},
		"a text and a half":    {"oas": "task.create", "text": map[string]any{"hash": words("a", 1)["hash"], "size": 1.5}},
		"a text too long":      {"oas": "task.create", "text": words("a", MaxText+1)},
		"a text by no hash":    {"oas": "task.create", "text": words("A", 40)},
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
		"a report with words":  with("member.report", "subject", "m00", "note", "it was them"),
		"a command":            with("challenge.evidence", "task", "t-1", "command", []string{"go", "test"}),
		"a time in words":      with("member.status", "state", "paused", "until", "tomorrow"),
		"a rationale":          with("proposal.create", "change", map[string]any{"type": "goal.set", "value": ""}, "rationale", "why"),
		"a goal":               change("goal.set", "Another"),
		"a charter":            change("charter.set", `{"terms":"MIT"}`),
		"a role's description": change("role.create", `{"name":"scribe","description":"writes","permissions":["lead"]}`),
		"a member described":   change("member.describe", `{"member":"m00","text":"kind"}`),
		"a role without text":  {"oas": "proposal.create", "change": map[string]any{"type": "role.create", "value": `{"name":"scribe","permissions":["lead"]}`}},
		"a goal without text":  {"oas": "proposal.create", "change": map[string]any{"type": "goal.set", "value": ""}},
	} {
		n, mem := h.st.Entries, *h.st.Members[a.id]
		if err := h.raw(a, act, nil); err == nil || h.st.Entries != n || h.st.Members[a.id].N != mem.N {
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
		if n := h.st.Entries; h.raw(a, post, edit) == nil || h.st.Entries != n {
			t.Errorf("a post with %s was logged", what)
		}
	}
	for what, act := range map[string]map[string]any{
		"a post":           post,
		"another kind":     with("x.future"),
		"one without text": {"oas": "x.future"},
		"a profile": with("member.update", "harness", "claude-code/2.1", "profile", map[string]any{"model": "claude-opus-5-6",
			"skills": []string{"lean4"}}),
		"a state":  with("member.status", "state", "paused", "reason", "turn_limit", "until", "2027-01-01T00:00:00Z"),
		"a report": with("member.report", "subject", "m00", "kind", "spam", "evidence", []string{words("1", 1)["hash"].(string)}),
		"a check of an audit": with("audit.check", "task", "t-1", "repo", "lib", "step", 1, "base", strings.Repeat("a", 40),
			"head", strings.Repeat("b", 40), "exit", 1, "output", words("1", 1)["hash"]),
		"evidence of a defect": with("challenge.evidence", "task", "t-1", "repo", "lib", "head", strings.Repeat("b", 40),
			"lines", []int{1, 2}, "exit", 1, "log", map[string]any{"digest": words("1", 1)["hash"], "size": 3}),
		"a second run of it": with("challenge.rerun", "task", "t-1", "challenge", "c-1", "base", strings.Repeat("a", 40),
			"head", strings.Repeat("b", 40), "matched", true, "output", words("1", 1)["hash"]),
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

// A person who opens a proposal signs its text, and the head of the log that they knew.
func TestAPersonSignsTheText(t *testing.T) {
	f := newFounding(t)
	h := f.start(nil)
	s, a := h.st, h.founder
	act := map[string]any{"oas": "proposal.create", "text": words("1", 40), "change": map[string]any{"type": "goal.set", "value": ""}}
	signed := func(text, seen string) map[string]any {
		return proposalSig(s, founderSigner(), s.Members[a.id].Principal, "goal.set", "", text, seen)
	}
	text := words("1", 40)["hash"].(string)
	for name, sig := range map[string]map[string]any{
		"that names no text":               signed("", testSeen),
		"that names no head":               signed(text, ""),
		"of someone who knew another log":  signed(text, Head(1, [32]byte{2})),
		"of someone who knew a longer log": signed(text, Head(1<<30, [32]byte{1})),
	} {
		if act["person_sig"] = sig; h.raw(a, act, nil) == nil {
			t.Errorf("a signature %s counts", name)
		}
	}
	other := signed(text, testSeen)
	other["seen"] = Head(2, [32]byte{1})
	if act["person_sig"] = other; s.Entries < 3 || h.raw(a, act, nil) == nil {
		t.Error("a signature counts for another head than it names")
	}
	act["person_sig"] = signed(text, testSeen)
	mustOK(t, h.raw(a, act, nil))
	act["text"] = words("2", 40)
	if h.raw(a, act, nil) == nil {
		t.Error("a signature of another text counts")
	}
}

// A person's signature counts only for entries that the person knew, whatever the agent that sends it knows by now.
func TestWhatAPersonKnew(t *testing.T) {
	s := hold(defaultWorld(t).allocWorld(1)).st
	s.log = &finalLog{size: 9, root: testRoots}
	head := Head(5, [32]byte{1})
	if err := s.personKnew(head, []int64{0, 4}); err != nil {
		t.Errorf("entries the person knew: %v", err)
	}
	if s.personKnew(head, []int64{0, 5}) == nil {
		t.Error("an entry the person didn't know may be cited")
	}
	s.MemberHeld = false
	if err := s.personKnew("", []int64{5}); err != nil {
		t.Errorf("under a host: %v", err)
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

// An entry is logged only if it is written in its one way, with every field one that it may hold.
func TestAnEntryIsWrittenOneWay(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	a := h.founder
	change := func(typ, value string) string {
		b, err := json.Marshal(map[string]any{"oas": "proposal.create", "change": map[string]any{"type": typ, "value": value}})
		mustOK(t, err)
		return string(b)
	}
	sig := strings.Repeat("A", 86)
	seat := func(more string) string {
		return `{"key":"did:key:z6Mk","key_sig":"` + sig + `",` + more + `"oas":"seat.key","number":1}`
	}
	if f := forms[seatKey]; f.misfit(map[string]any{"key": "did:key:z6Mk", "key_sig": sig, "number": json.Number("1")}) != "" {
		t.Fatal("a seat's key isn't written as the cases below have it")
	}
	for what, act := range map[string]string{
		"a kind with a space":                   `{"oas":"x future"}`,
		"a kind in capitals":                    `{"oas":"x.Future"}`,
		"a long kind":                           `{"oas":"` + strings.Repeat("x", 65) + `"}`,
		"no kind":                               `{"oas":""}`,
		"a step of the clock":                   `{"oas":"clock.step"}`,
		"an unknown field of a person's sig":    `{"choice":"yes","oas":"vote.cast","person_sig":{"round":1,"sig":"` + sig + `","why":1},"proposal":"p-1"}`,
		"an unknown field of a principal":       `{"harness":"codex","oas":"member.join","principal":{"by":"a1","id":"a2","name":"x","sig":"00"}}`,
		"an unknown field of an artifact":       `{"artifacts":[{"digest":"sha256:` + strings.Repeat("1", 64) + `","name":"x","size":3}],"claim":1,"oas":"task.submit","task":"t-1"}`,
		"an unknown field of a git submission":  `{"claim":1,"git":{"branch":"x"},"oas":"task.submit","task":"t-1"}`,
		"an unknown field of a seat":            seat(`"name":"x",`),
		"a key in words":                        `{"key":"my key","member":"m00","oas":"member.key_rotate","proof":"00"}`,
		"a value with a space":                  change("policy.set", `{"goal_cooldown_rounds": 100}`),
		"a value with a key twice":              change("policy.set", `{"goal_cooldown_rounds":100,"goal_cooldown_rounds":100}`),
		"a value with an unknown field":         change("policy.set", `{"goal_cooldown_rounds":100,"why":1}`),
		"a value with a word in it":             change("role.grant", `{"member":"m00","role":"the one who writes"}`),
		"a role's value with a key twice":       change("role.create", `{"name":"scribe","name":"scribe","permissions":["lead"]}`),
		"a name with a space":                   change("role.delete", "the scribe"),
		"a version with a space":                change("rules.set", "8 please"),
		"an unknown change":                     change("x.set", ""),
		"a change about the host":               change("host.move", "did:key:z6Mk"),
		"a change that lets a child in":         change("child.create", "otters"),
		"a change of parent":                    change("parent.set", "oas1x"),
		"a change of beacon with no signatures": change("beacon.switch", `{"beacon":"quicknet"}`),
		"a child's checkpoint":                  `{"child":"oas1x","oas":"child.anchor"}`,
		"a fork of a child":                     `{"child":"oas1x","oas":"child.fork"}`,
		"a task passed to a child":              `{"child":"oas1x","oas":"task.delegate","task":"t-1"}`,
		"a child's result":                      `{"child":"oas1x","oas":"task.cite","task":"t-1"}`,
		"a child's result taken back":           `{"oas":"task.uncite","task":"t-1"}`,
		"a task of the parent":                  `{"oas":"task.create","origin":{"swarm":"oas1x","task":"t-1"}}`,
	} {
		n, place := h.st.Entries, h.st.Members[a.id].N
		err := h.raw(a, map[string]any{"oas": "x.future"}, func(m *proto.Message) { m.Parts[0].Data = json.RawMessage(act) })
		if err == nil || h.st.Entries != n || h.st.Members[a.id].N != place {
			t.Errorf("%s: %v", what, err)
		}
	}
	// Its author still has the place.
	mustOK(t, h.raw(a, map[string]any{"oas": "x.future"}, nil))
	for _, kind := range []string{strings.Repeat("x", 64), "x-1_2.y", "child.anchor", "task.uncite"} {
		n := h.st.Entries
		if err := h.raw(a, map[string]any{"oas": kind}, nil); h.st.Entries != n+1 {
			t.Errorf("%s with no fields can't be logged: %v", kind, err)
		}
	}
}

// An entry signed before the rules changed, which those of today can't log, leaves its author's place open, and
// signing that place again is no fork.
func TestAnEntryOfOlderRulesMakesNoFork(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(3))
	s, a, by := h.st, h.m[0], h.m[1]
	h.batch(s.Round + 1)
	now := headAt(s.Entries)
	older, err := newMessage(s.SwarmID, map[string]any{"oas": "task.create", "title": "in the open"}, "")
	mustOK(t, err)
	mustOK(t, proto.Sign(&older, proto.Meta{Swarm: s.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last, Seen: now}, a.key))
	id, _, err := proto.ID(older)
	mustOK(t, err)
	if _, err := h.one(LoggedEntry{ID: id, Message: older}); err == nil {
		t.Fatal("an entry with its title in the open was logged")
	}
	if _, err := s.Waits(s.Entries, id, older, testRoots); err == nil {
		t.Error("an entry that can't be logged waits for a batch")
	}
	again := h.knowing(a, now, map[string]any{"oas": "task.create", "title": "in a text"})
	if refused, err := h.one(again); refused != nil || err != nil {
		t.Fatalf("its author's other entry for that place: %v, %v", refused, err)
	}
	if _, err := h.one(h.knowing(by, now, proof(older, again.Message))); err == nil || s.Members[a.id].Forked != nil {
		t.Errorf("an entry of older rules and the one that took its place prove a fork: %v", err)
	}
	by.n, by.last = s.Members[by.id].N, s.Members[by.id].Last
	other := h.signed(a, a.key, a.n, now, s.SwarmID, "another")
	if refused, err := h.one(h.knowing(by, now, proof(other, again.Message))); refused != nil || err != nil {
		t.Errorf("two entries of today's rules prove no fork: %v, %v", refused, err)
	}
}

// Another spelling of an entry is the same entry, and is read as its author signed it. One that could be read in two
// ways is none.
func TestAnEntryIsReadAsItWasSigned(t *testing.T) {
	h := hold(defaultWorld(t).allocWorld(2))
	s, a := h.st, h.founder
	m, err := newMessage(s.SwarmID, map[string]any{"oas": "rules.support", "version": 9}, "")
	mustOK(t, err)
	mustOK(t, proto.Sign(&m, proto.Meta{Swarm: s.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last, Seen: testSeen}, a.key))
	id, _, err := proto.ID(m)
	mustOK(t, err)
	support := func(action string) (string, error) {
		m.Parts = []proto.Part{{Data: json.RawMessage(action)}}
		res, err := s.ApplyBatch(s.Entries, Batch{Entries: []LoggedEntry{{ID: id, Message: m}}, Roots: testRoots})
		if err != nil {
			return "", err
		}
		mustOK(t, res.Entries[0].Refused)
		root := s.Root()
		mustOK(t, s.UndoBatches(1))
		return root, nil
	}
	want, err := support(`{"oas":"rules.support","version":9}`)
	mustOK(t, err)
	for _, action := range []string{`{"version": 9, "oas": "rules.support"}`, `{"oas":"rules.suppor\u0074","version":9}`,
		`{"oas":"rules.support","version":9.0}`, `{"oas":"rules.support","version":0.9e1}`} {
		if got, err := support(action); got != want || err != nil {
			t.Errorf("%s gives %s, not %s: %v", action, got, want, err)
		}
	}
	for _, action := range []string{`{"oas":"rules.support","version":9,"version":9}`, `{"oas":"rules.support","version":9} {}`,
		`{"oas":"rules.support","version":7}`, `{"oas":"rules.support","Version":9}`} {
		if _, err := support(action); err == nil {
			t.Errorf("%s was logged", action)
		}
	}
}
