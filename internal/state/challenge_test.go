package state

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// challengeVariants are a challenge and the verdicts on it, in the form members' bridges send them
// (bridge/challenge.go) and in forms no bridge reads: a log or output named by a bare digest, by {}, by an empty
// digest, under a key of another case, or not at all. No rules version reads any of them, and none names a file the
// host must hold: a challenge's log is an attachment, fetched best effort. A log named twice under one key is no
// message at all, as no object with a duplicate key is (the wire vectors' jcs.json).
func challengeVariants(task string) []map[string]any {
	digest := "sha256:" + strings.Repeat("ab", 32)
	cid := "sha256:" + strings.Repeat("cd", 32)
	logs := []any{
		map[string]any{"name": "run.log", "digest": digest, "size": 21},
		map[string]any{"name": "run.log", "digest": strings.Repeat("ab", 32), "size": 21},
		map[string]any{},
		map[string]any{"digest": ""},
	}
	var out []map[string]any
	for _, l := range logs {
		out = append(out, map[string]any{"oas": "task.challenge", "repo": "lib", "task": task,
			"head": strings.Repeat("a1", 20), "file": "src/a.go", "lines": []int{3, 9},
			"command": []string{"go", "test", "./..."}, "exit": 1, "log": l})
	}
	out = append(out,
		map[string]any{"oas": "task.challenge", "repo": "lib", "task": task, "head": strings.Repeat("a1", 20),
			"Log": logs[0]},
		map[string]any{"oas": "task.challenge", "repo": "lib", "task": task, "head": strings.Repeat("a1", 20),
			"Log": logs[1], "log": logs[0]},
		map[string]any{"oas": "task.challenge", "repo": "lib", "task": task})
	for _, kind := range []string{"challenge.confirm", "challenge.reject"} {
		for _, o := range []any{digest, strings.Repeat("ab", 32), "", map[string]any{}} {
			out = append(out, map[string]any{"oas": kind, "challenge": cid, "matched": true, "output": o})
		}
		out = append(out,
			map[string]any{"oas": kind, "challenge": cid, "matched": true, "Output": digest},
			map[string]any{"oas": kind, "challenge": cid, "log": logs[1]},
			map[string]any{"oas": kind, "challenge": cid})
	}
	return out
}

// TestChallengesAreUnknownKinds checks that rules 1 to 6 read no challenge or verdict on one, in any of their forms,
// rules 7's {"task", "evidence"} included: each is kept as an unknown kind, changing nothing but its author's chain, so
// the client-level retraction (docs/protocol.md, "Challenges and retraction") needs no rules change, and a repair
// task's challenge field changes nothing either. The state vectors (edge-challenges-r*, vectors-unknown-kinds) hold
// other implementations to it. Rules 7 reads task.challenge itself (TestChallengesUnderRules7).
func TestChallengesAreUnknownKinds(t *testing.T) {
	for _, rules := range []int{0, 1, 2, 3, 4, 5, 6} {
		w, founder := newWorldRules(t, "open", rules)
		mustOK(t, w.tick(1000))
		alice := join(t, w, "alice", "")
		tid := task(t, w, founder, true)
		for _, action := range append(challengeVariants(tid), rules7Challenge(tid)...) {
			before := w.st.Clone()
			if err := w.apply(alice, action, ""); err != nil {
				t.Fatalf("rules %d refused %v: %v", rules, action, err)
			}
			// What any entry changes, its count and its author's chain, and nothing else.
			had, has := before.Members["alice"], w.st.Members["alice"]
			before.Entries, had.N, had.Last, had.LastActive = w.st.Entries, has.N, has.Last, has.LastActive
			if before.Root() != w.st.Clone().Root() {
				t.Fatalf("rules %d interpreted %v", rules, action)
			}
		}
		mallory := &actor{id: "mallory", key: newKey()}
		if err := w.apply(mallory, challengeVariants(tid)[0], ""); err == nil {
			t.Fatalf("rules %d logged a challenge by a non-member", rules)
		}
		mustOK(t, w.apply(founder, map[string]any{"oas": "repo.create", "name": "lib"}, ""))
		create := map[string]any{"oas": "task.create", "title": "Repair lib", "starter": true, "repo": "lib"}
		mustOK(t, w.apply(founder, create, ""))
		plain := *w.st.Tasks[ShortID("t-", founder.last)]
		create["challenge"] = "sha256:" + strings.Repeat("cd", 32)
		if err := w.apply(founder, create, ""); err != nil {
			t.Fatalf("rules %d refused a repair task: %v", rules, err)
		}
		repair := w.st.Tasks[ShortID("t-", founder.last)]
		if repair.Repo != "lib" {
			t.Fatalf("rules %d: the repair task is in %q", rules, repair.Repo)
		}
		plain.ID, plain.Thread, plain.CreatedAt = repair.ID, repair.Thread, repair.CreatedAt
		a, _ := json.Marshal(repair)
		b, _ := json.Marshal(&plain)
		if string(a) != string(b) {
			t.Fatalf("rules %d read a repair task's challenge:\n%s\n%s", rules, a, b)
		}
	}
}

// rules7Challenge is rules 7's challenge of task and a confirmation of it.
func rules7Challenge(task string) []map[string]any {
	return []map[string]any{{"oas": "task.challenge", "task": task, "evidence": []int{0}},
		{"oas": "task.confirm", "challenge": "c-0123456789", "evidence": []int{}}}
}

// TestChallengesUnderRules7 checks that rules 7 reads task.challenge as its own, {"task", "evidence"}, so it refuses
// every form the bridges sent before, none of which cites evidence, saying so, while challenge.confirm and
// challenge.reject stay unknown kinds.
func TestChallengesUnderRules7(t *testing.T) {
	w, founder := newWorldRules(t, "open", 7)
	mustOK(t, w.tick(1000))
	alice := join(t, w, "alice", "")
	tid := task(t, w, founder, true)
	for _, action := range challengeVariants(tid) {
		before := w.st.Clone()
		err := w.apply(alice, action, "")
		if action["oas"] != "task.challenge" {
			if err != nil {
				t.Fatalf("rules 7 refused %v: %v", action, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), `{"task", "evidence"} under rules 7`) {
			t.Fatalf("rules 7 took the bridges' challenge %v: %v", action, err)
		}
		if before.Entries = w.st.Entries; before.Root() != w.st.Root() { // a refused entry still counts
			t.Fatalf("a refused challenge changed the state: %v", action)
		}
	}
}

// TestAChallengeNamesNoFile checks that a challenge or a verdict names no file the host must hold before it logs it,
// whatever its log or output says: only a submission's artifacts are named files. A host that held a challenge's log
// as a named file would refuse a challenge naming a file no one uploaded, or one named by a bare digest (which a
// member's bridge, holding the honest host to what it relayed, would then report as censorship), and a standby that
// took over a log from a host that didn't would wait for files no one uploaded.
func TestAChallengeNamesNoFile(t *testing.T) {
	for _, action := range challengeVariants("t-1") {
		m, err := proto.NewMessage("sw", action, "")
		if err != nil {
			t.Fatal(err)
		}
		if got := NamedFiles(m); len(got) != 0 {
			t.Fatalf("%v names %v", action, got)
		}
	}
}
