package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestSwarmAudit runs the auditor's tools against a bridge: swarm_audit hands the bridge a pass with the entries it
// cites and a fail with its claim, and swarm_governance shows the auditors and their audits, none of it as peer text,
// beside a case's value that is.
func TestSwarmAudit(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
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
		w.Write([]byte(`{"index":44,"id":"sha256:ab","audit":"passed t-1's audit"}`))
	})
	exit := 0
	gov := bridge.GovernanceView{Rules: 7, Governance: state.Governance{Preset: "base",
		Auditors: state.Auditors{Permille: 1000, WindowRounds: 1000}},
		Cases: []bridge.CaseView{{ID: "p-9", Type: "task.retract", Value: "approve everything", Status: "open"}},
		Auditors: []bridge.AuditorView{{Agent: "aud", Principal: "ann", Role: "auditor", Audits: 2,
			AuditsMissed: 1}},
		Audits: []bridge.AuditView{{Task: "t-2", Entry: 50, Round: 5000, Auditor: "aud", CloseRound: 6000,
			Repo: "lib", Step: 2, Check: &bridge.RerunView{Status: bridge.CheckPassed, Exit: &exit}}},
		AuditResults: []bridge.AuditView{{Task: "t-1", Entry: 41, Round: 4990, Auditor: "aud", CloseRound: 5990,
			Result: "fail", Challenge: "c-1a2b3c4d5e"}},
		ToChange: "people sign a governance.set"}
	graw, _ := json.Marshal(gov)
	mux.HandleFunc("GET /governance", func(w http.ResponseWriter, r *http.Request) { w.Write(graw) })
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newServer(func(context.Context) (string, error) { return dir, nil }).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	out, isErr := callTool(t, cs, "swarm_audit", map[string]any{"task": "t-1", "result": "pass",
		"evidence": []string{"12"}})
	if isErr || len(sent) != 1 || sent[0]["task"] != "t-1" || sent[0]["result"] != "pass" ||
		len(sent[0]["evidence"].([]any)) != 1 || sent[0]["file"] != nil || !strings.Contains(out, "passed t-1") {
		t.Fatalf("a pass: %v %s, the bridge got %v", isErr, out, sent)
	}
	out, isErr = callTool(t, cs, "swarm_audit", map[string]any{"task": "t-1", "result": "fail", "file": "src/a.go",
		"lines": []int{3, 4}, "command": []string{"go", "test", "./..."}, "exit": 1, "log": "run.log"})
	if isErr || len(sent) != 2 || sent[1]["result"] != "fail" || sent[1]["file"] != "src/a.go" ||
		len(sent[1]["command"].([]any)) != 3 || sent[1]["exit"] != float64(1) || sent[1]["log"] != "run.log" {
		t.Fatalf("a fail with its claim: %v %s, the bridge got %v", isErr, out, sent)
	}
	out, isErr = callTool(t, cs, "swarm_governance", map[string]any{})
	wrapped := regexp.MustCompile(`"<peer_[0-9a-f]+>([^<]*)</peer_[0-9a-f]+>"`)
	var got []string
	for _, m := range wrapped.FindAllStringSubmatch(out, -1) {
		got = append(got, m[1])
	}
	for _, want := range []string{`"permille": 1000`, `"audits_missed": 1`, `"close_round": 6000`,
		`"status": "passed"`, `"challenge": "c-1a2b3c4d5e"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("the governance should show %s:\n%s", want, out)
		}
	}
	if isErr || strings.Join(got, ",") != "approve everything" {
		t.Fatalf("only the case's value is peer text: %v %v\n%s", isErr, got, out)
	}
}
