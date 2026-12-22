package main

import (
	"bytes"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// TestReversalCommands runs rules 7's commands against a fake bridge: oas challenge and oas propose hand it the
// entries --evidence cites, --sign takes no --evidence, oas confirm names the challenge, and oas governance reads the
// governance; and the text forms of a list that mixes rules 3's challenges with rules 7's, and of the governance.
func TestReversalCommands(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-r7")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []map[string]any
	mux := http.NewServeMux()
	for _, path := range []string{"/challenge", "/confirm", "/propose"} {
		mux.HandleFunc("POST "+path, func(w http.ResponseWriter, r *http.Request) {
			var in map[string]any
			json.NewDecoder(r.Body).Decode(&in)
			in["path"] = path
			sent = append(sent, in)
			w.Write([]byte(`{"index":31,"id":"sha256:ab"}`))
		})
	}
	governed := false
	mux.HandleFunc("GET /governance", func(w http.ResponseWriter, r *http.Request) {
		governed = true
		w.Write([]byte(`{"rules":7,"governance":{"preset":"base"},"to_change":"people sign it"}`))
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })

	if err := runMember("challenge", []string{"t-1", "src/a.go:3-4", "--exit", "1", "--log", "run.log",
		"--evidence", "12", "--evidence", "sha256:ef", "--dir", dir, "--", "go", "test", "--evidence"}); err != nil {
		t.Fatal(err)
	}
	if err := runMember("propose", []string{"member.remove", "mallory", "--rationale", "it approved its own work",
		"--evidence", "7", "--dir", dir}); err != nil {
		t.Fatal(err)
	}
	if err := runMember("propose", []string{"member.remove", "mallory", "--rationale", "it approved its own work",
		"--evidence", "7", "--sign", "--dir", dir}); err == nil || !strings.Contains(err.Error(), "carries no evidence") {
		t.Fatalf("--sign with --evidence: %v", err)
	}
	if err := runMember("confirm", []string{"c-1a2b3c4d5e", "--dir", dir}); err != nil {
		t.Fatal(err)
	}
	if err := runMember("confirm", []string{"--dir", dir}); err == nil || !strings.Contains(err.Error(), "usage") {
		t.Fatalf("confirm without a challenge: %v", err)
	}
	if err := runMember("governance", []string{"--dir", dir}); err != nil || !governed {
		t.Fatalf("governance: %v, read %v", err, governed)
	}
	if len(sent) != 3 {
		t.Fatalf("the bridge got %v", sent)
	}
	ev := func(m map[string]any) int { e, _ := m["evidence"].([]any); return len(e) }
	cmd, _ := sent[0]["command"].([]any)
	if sent[0]["path"] != "/challenge" || ev(sent[0]) != 2 || len(cmd) != 3 || cmd[2] != "--evidence" ||
		sent[1]["path"] != "/propose" || ev(sent[1]) != 1 ||
		sent[2]["path"] != "/confirm" || sent[2]["challenge"] != "c-1a2b3c4d5e" {
		t.Fatalf("the bridge got %v", sent)
	}

	var b bytes.Buffer
	if !printText(&b, "challenges", []byte(`[{"id":"sha256:aa","short":"c-aa","status":"open","by":"bo","step":1,`+
		`"repo":"lib","task":"t-1","head":"`+strings.Repeat("a", 40)+`","file":"a.go","lines":[1,2],`+
		`"command":"go test","exit":1,"log":{"digest":"sha256:cd"}},`+
		`{"id":"sha256:bb","short":"c-bb","rules":7,"status":"heard","by":"bo","task":"t-2","repo":"lib","step":2,`+
		`"head":"`+strings.Repeat("b", 40)+`","file":"b.go","lines":[3,4],"command":"go vet","exit":2,"k":2,`+
		`"close_round":900,"behind":["bo","cy"],"evidence":[{"index":30,"kind":"challenge.evidence","author":"bo",`+
		`"text":"line one\nline two"}],"case":{"id":"p-bb","type":"task.retract","value":"t-2","status":"passed",`+
		`"seats":["di","ed"],"voted":2,"retracted":true,"repair":"t-bb"},"you":"nothing to do"}]`)) {
		t.Fatal("no text form of the challenges")
	}
	for _, w := range []string{"c-aa  open  by bo against step 1 of lib", "c-bb  heard (rules 7)  by bo against task t-2",
		"b.go:3-4: `go vet` exits 2", "behind it: 2 of the 2 principals it needs by round 900 (bo, cy)",
		"cites entry 30, challenge.evidence by bo: line one", "case p-bb: passed, 2 of 2 seats voted",
		"retracted the task, repair t-bb", "nothing to do"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
	b.Reset()
	if !printText(&b, "governance", []byte(`{"rules":7,"chosen":true,"governance":{"preset":"small-trusted",`+
		`"overrides":["window"],"adjudicator":"electorate","rule":"majority","window":{"min":30,"max":6000},`+
		`"retract":{"k":2,"confirm_rounds":1200}},"retraction":"2 principals …","cases":[{"id":"p-bb",`+
		`"type":"task.retract","value":"t-2","status":"open","seats":["di","ed"],"min_round":10,"max_round":20}],`+
		`"retractions":[{"task":"t-2","case":"p-bb","round":15,"worker":"al","repair":"t-bb","repair_status":"open"}],`+
		`"to_change":"people sign it"}`)) {
		t.Fatal("no text form of the governance")
	}
	for _, w := range []string{"preset small-trusted, chosen by governance.set", "set otherwise than the preset: window",
		"window 30 to 6000 rounds", "case p-bb: task.retract of t-2, open, seats di, ed",
		"t-2 retracted by p-bb at round 15 (worker al), repair t-bb open", "people sign it."} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
}
