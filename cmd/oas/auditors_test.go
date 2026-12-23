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

// TestAuditCommand runs oas audit against a fake bridge: a pass with the entries --evidence cites, a code step's fail
// with its claim and its command after --, a fail citing entries alone, and the usage for what isn't one of those;
// and the text forms of an auditor's status, of the auditors in the governance and of an audited task in the list.
func TestAuditCommand(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-a7")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("POST /audit", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in)
		w.Write([]byte(`{"index":44,"id":"sha256:ab","audit":"you passed the audit of t-1"}`))
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })

	for _, args := range [][]string{
		{"t-1", "pass", "--evidence", "12"},
		{"t-1", "fail", "src/a.go:3-4", "--exit", "1", "--log", "run.log", "--", "go", "test", "--evidence"},
		{"t-2", "fail", "--evidence", "30", "--evidence", "sha256:ef"},
	} {
		if err := runMember("audit", append([]string{"--dir", dir}, args...)); err != nil {
			t.Fatalf("oas audit %v: %v", args, err)
		}
	}
	for _, args := range [][]string{
		{"t-1"},
		{"t-1", "maybe"},
		{"t-1", "pass", "src/a.go:3-4", "--exit", "1", "--log", "run.log", "--", "go", "test"},
		{"t-1", "fail", "src/a.go:3-4", "--exit", "1", "--log", "run.log"},
		{"t-1", "fail", "--exit", "1"},
	} {
		if err := runMember("audit", append([]string{"--dir", dir}, args...)); err == nil ||
			!strings.Contains(err.Error(), "usage: oas audit") {
			t.Errorf("oas audit %v: %v", args, err)
		}
	}
	if len(sent) != 3 {
		t.Fatalf("the bridge got %v", sent)
	}
	ev := func(m map[string]any) int { e, _ := m["evidence"].([]any); return len(e) }
	cmd, _ := sent[1]["command"].([]any)
	lines, _ := sent[1]["lines"].([]any)
	if sent[0]["task"] != "t-1" || sent[0]["result"] != "pass" || ev(sent[0]) != 1 || sent[0]["file"] != "" ||
		sent[1]["result"] != "fail" || sent[1]["file"] != "src/a.go" || len(lines) != 2 || len(cmd) != 3 ||
		cmd[2] != "--evidence" || sent[1]["exit"] != float64(1) || !strings.HasSuffix(sent[1]["log"].(string), "run.log") ||
		sent[2]["task"] != "t-2" || sent[2]["result"] != "fail" || ev(sent[2]) != 2 || sent[2]["file"] != "" {
		t.Fatalf("the bridge got %v", sent)
	}

	var b bytes.Buffer
	if !printText(&b, "status", []byte(`{"name":"sw","goal":"g","rules":7,"agent":"aud","member":true,`+
		`"auditor":{"role":"auditor","agent":"aud","audits":2,"audits_missed":1,"mode":"auditor mode: …",`+
		`"open":[{"task":"t-1","entry":41,"round":4990,"auditor":"aud","close_round":7000,"repo":"lib","step":1,`+
		`"check":{"status":"passed","exit":0,"matched":true}},{"task":"t-3","entry":60,"round":5000,`+
		`"auditor":"aud","close_round":7100}]}}`)) {
		t.Fatal("no text form of the status")
	}
	for _, w := range []string{"auditor    role auditor through aud: audits 2 answered, 1 missed; auditor mode: …",
		"AUDIT      t-1 (accepted at entry 41): oas audit t-1 pass|fail before round 7000; your bridge's re-run of " +
			"step 1's check passed, exit 0",
		"AUDIT      t-3 (accepted at entry 60): oas audit t-3 pass|fail before round 7100; it changes no repository"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
	b.Reset()
	if !printText(&b, "governance", []byte(`{"rules":7,"governance":{"preset":"base","auditors":{"permille":250,`+
		`"window_rounds":1000}},"auditors":[{"agent":"aud","principal":"anon:ann","role":"auditor","audits":2,`+
		`"audits_missed":1},{"agent":"ive","principal":"anon:ive","role":"auditor","audits":0,"audits_missed":0,`+
		`"inert":"its principal is held by case p-9"}],"audits":[{"task":"t-1","entry":41,"round":4990,`+
		`"auditor":"aud","close_round":5990}],"audit_results":[{"task":"t-0","entry":30,"round":3000,"auditor":"aud",`+
		`"close_round":4000,"result":"fail","challenge":"c-1a2b3c4d5e"}],"to_change":"people sign it"}`)) {
		t.Fatal("no text form of the governance")
	}
	for _, w := range []string{"auditors: 250 per mille of accepted tasks drawn an auditor, each answered within 1000",
		"auditor aud (anon:ann, role auditor): audits 2 answered, 1 missed",
		"auditor ive (anon:ive, role auditor): audits 0 answered, 0 missed; inert: its principal is held by case p-9",
		"audit of t-1 (entry 41) drawn to aud at round 4990, closes round 5990",
		"audit of t-0 by aud: fail, opened challenge c-1a2b3c4d5e"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
	b.Reset()
	if !printText(&b, "tasks", []byte(`[{"id":"t-1","title":"add","status":"accepted","creator":"al",`+
		`"audit":{"entry":41,"round":4990,"auditor":"aud","close_round":7000}},{"id":"t-0","title":"sub",`+
		`"status":"accepted","creator":"al","audit":{"entry":30,"auditor":"aud","result":"fail",`+
		`"challenge":"c-1a2b3c4d5e"}},{"id":"t-4","title":"mul","status":"accepted","creator":"al",`+
		`"audit":{"entry":70}}]`)) {
		t.Fatal("no text form of the tasks")
	}
	for _, w := range []string{"[audit by aud before round 7000]", "[audit fail by aud, challenge c-1a2b3c4d5e]",
		"[audit to draw]"} {
		if !strings.Contains(b.String(), w) {
			t.Errorf("missing %q in:\n%s", w, b.String())
		}
	}
}
