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

// TestVouchIsAlwaysThePersons runs swarm_vouch: it needs a reason, asks the person whatever the vote policy, sends
// only on their yes, and in a headless session, which can't ask, tells the agent to bring it to them.
func TestVouchIsAlwaysThePersons(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []map[string]any
	card := bridge.VouchCard{Member: "bob", Principal: "anon:0123456789abcdef", Fingerprint: "ab12 cd34 ef56 7890",
		Description: "Alice from the lab", Vouchers: []string{"carol"}, Needs: 2, VouchesLeft: 1}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /vouch-card", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(card)
	})
	mux.HandleFunc("POST /vouch", func(w http.ResponseWriter, r *http.Request) {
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
	// A policy that leaves every vote to the agent doesn't make a vouch the agent's.
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", FirstVoteDone: true,
		VotePolicy: map[string]string{"*": "auto"}}); err != nil {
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
	answer := &mcp.ElicitResult{Action: "accept", Content: map[string]any{"vouch": false}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = append(asked, req.Params.Message)
			return answer, nil
		}}).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()

	vouch := map[string]any{"member": "bob", "reason": "bob is my colleague"}
	if out, isErr := callTool(t, cs, "swarm_vouch", map[string]any{"member": "bob", "reason": " "}); !isErr ||
		!strings.Contains(out, "reason") || len(asked) != 0 {
		t.Fatalf("a vouch without a reason: %v %s", isErr, out)
	}
	if out, isErr := callTool(t, cs, "swarm_vouch", vouch); !isErr || !strings.Contains(out, "chose not to vouch") ||
		len(sent) != 0 || len(asked) != 1 || !strings.Contains(asked[0], "bob is my colleague") {
		t.Fatalf("the person said no: %v %s, asked %v, sent %v", isErr, out, asked, sent)
	}
	// The question shows what the log holds of bob, says which of it bob chose, and counts the person's vouches.
	for _, want := range []string{"ab12 cd34 ef56 7890", "anon:0123456789abcdef", `"Alice from the lab"`, "carol",
		"chooses its own id", "outside the swarm", "1 vouch left"} {
		if !strings.Contains(asked[0], want) {
			t.Fatalf("the question lacks %q:\n%s", want, asked[0])
		}
	}
	answer = &mcp.ElicitResult{Action: "accept", Content: map[string]any{"vouch": true}}
	if out, isErr := callTool(t, cs, "swarm_vouch", vouch); isErr || len(sent) != 1 || sent[0]["member"] != "bob" ||
		!strings.Contains(out, "Your person answered and vouched for bob") {
		t.Fatalf("the person said yes: %v %s, sent %v", isErr, out, sent)
	}

	// A vouch the rules would refuse isn't put to the person.
	card.Refusal = "bob is already vouched"
	if out, isErr := callTool(t, cs, "swarm_vouch", vouch); !isErr || !strings.Contains(out, "already vouched") ||
		len(asked) != 2 || len(sent) != 1 {
		t.Fatalf("a refused vouch: %v %s, asked %d, sent %v", isErr, out, len(asked), sent)
	}
	card.Refusal = ""

	Headless = true
	t.Cleanup(func() { Headless = false })
	if out, isErr := callTool(t, cs, "swarm_vouch", vouch); !isErr || !strings.Contains(out, "oas vouch bob") ||
		len(sent) != 1 || len(asked) != 2 {
		t.Fatalf("a headless vouch: %v %s, sent %v", isErr, out, sent)
	}
}
