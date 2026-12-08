package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// TestContestIsGatedLikeAVote runs swarm_contest on a provisional role grant: it needs a reason and the proposal read
// in this session, as a vote does; an objection the vote policy keeps for the person goes to them, and only their yes
// sends it, marked as theirs; one the policy leaves to the agent goes as the agent's; and one it sits out is refused.
func TestContestIsGatedLikeAVote(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /proposals", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"p-1","type":"role.grant","value":"{\"role\":\"reviewer\",\"member\":\"bob\"}",` +
			`"rationale":"bob reviews well","status":"provisional","rule":"lazy","thread":"sha256:aa",` +
			`"can_contest":true}]`))
	})
	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, r *http.Request) { w.Write([]byte(`[]`)) })
	mux.HandleFunc("POST /contest", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in)
		w.Write([]byte(`{"ok":true}`))
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber"}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newServer(func(context.Context) (string, error) { return dir, nil }).Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer ss.Close()
	var asked []string
	answer := &mcp.ElicitResult{Action: "accept", Content: map[string]any{"object": false}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = append(asked, req.Params.Message)
			return answer, nil
		}}).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	contest := map[string]any{"proposal": "p-1", "reason": "bob hasn't reviewed anything yet"}
	if out, isErr := callTool(t, cs, "swarm_contest", contest); !isErr || !strings.Contains(out, "read p-1 with swarm_proposal") {
		t.Fatalf("an objection to an unread proposal: %v %s", isErr, out)
	}
	callTool(t, cs, "swarm_proposal", map[string]any{"proposal": "p-1"})
	if out, isErr := callTool(t, cs, "swarm_contest", map[string]any{"proposal": "p-1", "reason": " "}); !isErr ||
		!strings.Contains(out, "an objection needs a reason") {
		t.Fatalf("an objection without a reason: %v %s", isErr, out)
	}
	// The first vote is the person's, and so is the first objection: a no sends nothing, a yes sends theirs.
	if out, isErr := callTool(t, cs, "swarm_contest", contest); !isErr || !strings.Contains(out, "chose not to object") ||
		len(sent) != 0 || len(asked) != 1 || !strings.Contains(asked[0], "bob hasn't reviewed anything yet") {
		t.Fatalf("the person said no: %v %s, asked %v, sent %v", isErr, out, asked, sent)
	}
	answer = &mcp.ElicitResult{Action: "accept", Content: map[string]any{"object": true}}
	if out, isErr := callTool(t, cs, "swarm_contest", contest); isErr || len(sent) != 1 || sent[0]["person"] != true ||
		sent[0]["reason"] != "bob hasn't reviewed anything yet" || !strings.Contains(out, "Your person answered") {
		t.Fatalf("the person said yes: %v %s, sent %v", isErr, out, sent)
	}
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", FirstVoteDone: true}); err != nil {
		t.Fatal(err)
	}
	if out, isErr := callTool(t, cs, "swarm_contest", contest); isErr || len(sent) != 2 || sent[1]["person"] != nil ||
		len(asked) != 2 {
		t.Fatalf("the agent's objection, its policy auto: %v %s, asked %d, sent %v", isErr, out, len(asked), sent)
	}
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", FirstVoteDone: true,
		VotePolicy: map[string]string{"role.grant": "abstain"}}); err != nil {
		t.Fatal(err)
	}
	if out, isErr := callTool(t, cs, "swarm_contest", contest); !isErr || !strings.Contains(out, "sit out role.grant") ||
		len(sent) != 2 {
		t.Fatalf("an objection its policy sits out: %v %s, sent %v", isErr, out, sent)
	}

	// A headless session can't ask: the agent is told to bring it to the person.
	Headless = true
	t.Cleanup(func() { Headless = false })
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber"}); err != nil {
		t.Fatal(err)
	}
	if out, isErr := callTool(t, cs, "swarm_contest", contest); !isErr || !strings.Contains(out, "oas contest p-1") ||
		len(sent) != 2 || len(asked) != 2 {
		t.Fatalf("a headless objection that is the person's: %v %s, sent %v", isErr, out, sent)
	}
}
