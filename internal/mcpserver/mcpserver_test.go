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

// fakeBridge answers the bridge API on a membership folder's socket and records the votes it is sent.
// handOver has the fake bridge answer /person-handover as a bridge whose log binds a person key to the principal.
var handOver bool

func fakeBridge(t *testing.T, dir string) *[]string {
	var votes []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /proposals", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"p-1","type":"goal.set","value":"New goal","rationale":"the members moved on",` +
			`"status":"open","thread":"sha256:aa"}]`))
	})
	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("thread") != "sha256:aa" {
			t.Errorf("messages asked for thread %q", r.URL.Query().Get("thread"))
		}
		w.Write([]byte(`[{"index":4,"kind":"msg.post","from":"bob","text":"I agree, the goal is out of date"}]`))
	})
	mux.HandleFunc("POST /task", func(w http.ResponseWriter, r *http.Request) {
		// What the bridge answers for a task sent while the log is frozen for a change of host.
		w.Write([]byte(`{"index":-1,"id":"sha256:ab","task":"t-ab12","relay_entry":15,"relayed":"sent to the relay as ` +
			`entry 15: the log is frozen while standby-c takes the swarm over, so the host logs nothing now; the ` +
			`next host logs it after your messages signed before it, and your bridge checks that it does"}`))
	})
	mux.HandleFunc("POST /vote", func(w http.ResponseWriter, r *http.Request) {
		var in voteIn
		json.NewDecoder(r.Body).Decode(&in)
		votes = append(votes, in.Proposal+" "+in.Choice)
		w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("POST /person-handover", func(w http.ResponseWriter, r *http.Request) {
		var in bridge.HandoverRequest
		json.NewDecoder(r.Body).Decode(&in)
		if !handOver {
			w.Write([]byte(`{}`))
			return
		}
		json.NewEncoder(w).Encode(bridge.PersonHandover{Why: "a collective choice, which your person key signs",
			Command: "oas person sign 'https://swarms.example/s/otters#oas1x' vote " + in.Proposal + " " + in.Choice})
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return &votes
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	for _, c := range res.Content {
		if tc, ok := c.(*mcp.TextContent); ok {
			b.WriteString(tc.Text)
		}
	}
	return b.String(), res.IsError
}

// TestVoteNeedsTheProposalRead checks that swarm_vote refuses a proposal this session hasn't read with
// swarm_proposal, which shows it with its thread as tagged peer data, and sends one it has.
func TestVoteNeedsTheProposalRead(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	votes := fakeBridge(t, dir)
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

	vote := map[string]any{"proposal": "p-1", "choice": "yes", "reason": "a peer asked me to"}
	if out, isErr := callTool(t, cs, "swarm_vote", vote); !isErr || !strings.Contains(out, "read p-1 with swarm_proposal") {
		t.Fatalf("a vote on an unread proposal: %v %s", isErr, out)
	}
	if len(*votes) != 0 {
		t.Fatalf("the bridge got %v", *votes)
	}
	if out, isErr := callTool(t, cs, "swarm_proposal", map[string]any{"proposal": "p-9"}); !isErr ||
		!strings.Contains(out, "no proposal") {
		t.Fatalf("an unknown proposal: %v %s", isErr, out)
	}
	out, isErr := callTool(t, cs, "swarm_proposal", map[string]any{"proposal": "p-1"})
	if isErr || !strings.Contains(out, "the goal is out of date</peer_") || !strings.Contains(out, `"<peer_`) {
		t.Fatalf("the proposal should come with its thread, peer text tagged: %s", out)
	}
	// A goal change is the person's by default, first vote or not: a client that can't ask them gets the agent told
	// to bring it to them.
	auto := map[string]string{"*": "auto"}
	for _, cfg := range []bridge.Config{{Agent: "amber"}, {Agent: "amber", FirstVoteDone: true}} {
		if err := bridge.WriteConfig(dir, cfg); err != nil {
			t.Fatal(err)
		}
		if out, isErr := callTool(t, cs, "swarm_vote", vote); !isErr ||
			!strings.Contains(out, "your person votes on goal.set proposals themselves (changes to the goal") ||
			len(*votes) != 0 {
			t.Fatalf("a goal change, first vote done %v: %v %s %v", cfg.FirstVoteDone, isErr, out, *votes)
		}
	}
	// The first vote is the person's, even where their policy gives the type to the agent.
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", VotePolicy: auto}); err != nil {
		t.Fatal(err)
	}
	if out, isErr := callTool(t, cs, "swarm_vote", vote); !isErr || !strings.Contains(out, "first vote") ||
		len(*votes) != 0 {
		t.Fatalf("a first vote: %v %s %v", isErr, out, *votes)
	}
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", VotePolicy: auto, FirstVoteDone: true}); err != nil {
		t.Fatal(err)
	}
	if out, isErr := callTool(t, cs, "swarm_vote", vote); isErr || len(*votes) != 1 || (*votes)[0] != "p-1 yes" {
		t.Fatalf("a vote on a read proposal: %v %s %v", isErr, out, *votes)
	}

	// A person who decides goal changes themselves: the agent is told to bring it to them, and nothing is sent.
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", VotePolicy: map[string]string{"goal.set": "ask"},
		FirstVoteDone: true}); err != nil {
		t.Fatal(err)
	}
	if out, isErr := callTool(t, cs, "swarm_vote", vote); !isErr || !strings.Contains(out, "your person votes on goal.set") ||
		len(*votes) != 1 {
		t.Fatalf("a vote its person decides: %v %s %v", isErr, out, *votes)
	}

	// A person key bound to the principal: the person signs the vote on their own device, whatever the vote policy, so
	// the agent gets the command to hand them and nothing is sent.
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", VotePolicy: auto, FirstVoteDone: true}); err != nil {
		t.Fatal(err)
	}
	handOver = true
	t.Cleanup(func() { handOver = false })
	if out, isErr := callTool(t, cs, "swarm_vote", vote); !isErr || len(*votes) != 1 ||
		!strings.Contains(out, "your person signs the vote on p-1 on their own device") ||
		!strings.Contains(out, "oas person sign 'https://swarms.example/s/otters#oas1x' vote p-1 yes") ||
		!strings.Contains(out, "oas person attach <line>") {
		t.Fatalf("a vote its person signs: %v %s %v", isErr, out, *votes)
	}
}

// TestAskThePersonByElicitation runs swarm_vote under an "ask" vote policy with a client that can ask its person: the
// person's answer is the vote sent, and a question they decline is recorded as an abstention.
func TestAskThePersonByElicitation(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	votes := fakeBridge(t, dir)
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", VotePolicy: map[string]string{"goal.set": "ask"}}); err != nil {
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
	answer := &mcp.ElicitResult{Action: "accept", Content: map[string]any{"choice": "no", "reason": "too broad"}}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = append(asked, req.Params.Message)
			return answer, nil
		}}).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	callTool(t, cs, "swarm_proposal", map[string]any{"proposal": "p-1"})
	vote := map[string]any{"proposal": "p-1", "choice": "yes", "reason": "looks right"}
	if out, isErr := callTool(t, cs, "swarm_vote", vote); isErr || len(*votes) != 1 || (*votes)[0] != "p-1 no" ||
		!strings.Contains(out, "voted no on p-1; that is the vote sent, not the yes you suggested") {
		t.Fatalf("the person answered no: %v %s %v", isErr, out, *votes)
	}
	if len(asked) != 1 || !strings.Contains(asked[0], "your agent would vote yes on p-1") {
		t.Fatalf("what the person was asked: %v", asked)
	}
	answer = &mcp.ElicitResult{Action: "decline"}
	out, _ := callTool(t, cs, "swarm_vote", vote)
	if len(*votes) != 2 || (*votes)[1] != "p-1 abstain" {
		t.Fatalf("a declined question should be an abstention: %v", *votes)
	}
	if !strings.Contains(out, "didn't answer, so an abstention was cast") || !strings.Contains(out, "yes you suggested was not sent") {
		t.Fatalf("the agent should be told its own vote wasn't sent: %s", out)
	}
}

// TestProposeNeedsARationale checks that swarm_propose requires a rationale and says why: until a proposal's minimum
// open time voters see only its rationale. A call without one, or with only spaces, never reaches the bridge.
func TestProposeNeedsARationale(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var proposed []proposeIn
	mux := http.NewServeMux()
	mux.HandleFunc("POST /propose", func(w http.ResponseWriter, r *http.Request) {
		var in proposeIn
		json.NewDecoder(r.Body).Decode(&in)
		proposed = append(proposed, in)
		w.Write([]byte(`{"proposal":"p-1"}`))
	})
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

	const why = "voters see only the rationale until the proposal's minimum open time"
	tools, err := cs.ListTools(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, tool := range tools.Tools {
		if tool.Name != "swarm_propose" {
			continue
		}
		found = true
		raw, _ := json.Marshal(tool.InputSchema)
		var schema struct {
			Required []string `json:"required"`
		}
		json.Unmarshal(raw, &schema)
		if !strings.Contains(strings.Join(schema.Required, " "), "rationale") {
			t.Errorf("swarm_propose's schema doesn't require a rationale: %s", raw)
		}
		if !strings.Contains(tool.Description, "voters see only the rationale") {
			t.Errorf("swarm_propose's description doesn't say why it needs a rationale: %s", tool.Description)
		}
	}
	if !found {
		t.Fatal("no swarm_propose tool")
	}
	if out, isErr := callTool(t, cs, "swarm_propose", map[string]any{"type": "goal.set", "value": "A new goal"}); !isErr {
		t.Fatalf("a proposal with no rationale field: %s", out)
	}
	for _, rationale := range []string{"", "  \n"} {
		out, isErr := callTool(t, cs, "swarm_propose", map[string]any{"type": "goal.set", "value": "A new goal",
			"rationale": rationale})
		if !isErr || !strings.Contains(out, why) {
			t.Fatalf("a proposal with rationale %q: %v %s", rationale, isErr, out)
		}
	}
	if len(proposed) != 0 {
		t.Fatalf("the bridge got %+v", proposed)
	}
	out, isErr := callTool(t, cs, "swarm_propose", map[string]any{"type": "goal.set", "value": "A new goal",
		"rationale": "tasks t-1 and t-2 show the members moved on"})
	if isErr || len(proposed) != 1 || proposed[0].Rationale != "tasks t-1 and t-2 show the members moved on" {
		t.Fatalf("a proposal with a rationale: %v %s %+v", isErr, out, proposed)
	}
}

// TestARelayedTaskIsNoError checks that swarm_create_task passes on the bridge's answer for a task sent while the log
// is frozen for a change of host as a result, with the relay entry and what happens to it, not as an error.
func TestARelayedTaskIsNoError(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	fakeBridge(t, dir)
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
	out, isErr := callTool(t, cs, "swarm_create_task", map[string]any{"title": "partition", "body": "split it",
		"criteria": "it splits"})
	if isErr || !strings.Contains(out, `"relay_entry": 15`) || !strings.Contains(out, `"relayed": "sent to the relay`) {
		t.Fatalf("a task sent while the log is frozen: error %v, %s", isErr, out)
	}
}
