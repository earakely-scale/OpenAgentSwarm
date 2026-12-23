package mcpserver

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// TestAHeadlessSessionLeavesThePeoplesChangesToThem checks swarm_propose in a session the worker started, where no
// person is: a change to the goal, charter, policy, rules, host or roles is refused before anything is sent, a
// re-confirm of one too, and an operational change goes through; in an interactive session every type goes through.
func TestAHeadlessSessionLeavesThePeoplesChangesToThem(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []string
	mux := http.NewServeMux()
	mux.HandleFunc("GET /proposals", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"p-1","type":"goal.set","value":"x","status":"conflicted"},` +
			`{"id":"p-2","type":"member.remove","value":"bob","status":"conflicted"}]`))
	})
	mux.HandleFunc("POST /propose", func(w http.ResponseWriter, r *http.Request) {
		var in proposeIn
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in.Type+in.Reconfirms)
		w.Write([]byte(`{"ok":true}`))
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	connect := func() *mcp.ClientSession {
		st, ct := mcp.NewInMemoryTransports()
		ss, err := newServer(func(context.Context) (string, error) { return dir, nil }).Connect(context.Background(), st, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { ss.Close() })
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(), ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	propose := func(cs *mcp.ClientSession, typ, value, reconfirms string) (string, bool) {
		return callTool(t, cs, "swarm_propose", map[string]any{"type": typ, "value": value, "reconfirms": reconfirms,
			"rationale": "the accepted tasks t-1 and t-2 map reefs, not tide pools"})
	}

	Headless = true
	t.Cleanup(func() { Headless = false })
	cs := connect()
	for _, c := range []struct{ typ, value, reconfirms string }{
		{"goal.set", "Map every reef", ""},
		{"charter.set", `{"description":"reefs"}`, ""},
		{"policy.set", "{}", ""},
		{"host.move", "standby-c", ""},
		{"role.create", `{"name":"diver"}`, ""},
		{"", "", "p-1"},
	} {
		out, isErr := propose(cs, c.typ, c.value, c.reconfirms)
		if !isErr || !strings.Contains(out, "a change people decide, and no person is at this session") ||
			!strings.Contains(out, "@voter") {
			t.Errorf("headless, %s%s: %v %s", c.typ, c.reconfirms, isErr, out)
		}
	}
	if len(sent) != 0 {
		t.Fatalf("headless, the bridge got %v", sent)
	}
	for _, c := range []struct{ typ, value, reconfirms string }{
		{"member.remove", "bob", ""},
		{"repo.reset", "lib@3", ""},
		{"", "", "p-2"},
	} {
		if out, isErr := propose(cs, c.typ, c.value, c.reconfirms); isErr {
			t.Errorf("headless, %s%s: %s", c.typ, c.reconfirms, out)
		}
	}
	if strings.Join(sent, " ") != "member.remove repo.reset p-2" {
		t.Fatalf("headless, the bridge got %v", sent)
	}

	Headless = false
	sent = nil
	cs = connect()
	if out, isErr := propose(cs, "goal.set", "Map every reef", ""); isErr || strings.Join(sent, " ") != "goal.set" {
		t.Fatalf("a person's session proposing a goal: %v %s %v", isErr, out, sent)
	}
	if out, isErr := propose(cs, "", "", "p-1"); isErr || len(sent) != 2 {
		t.Fatalf("a person's session re-confirming a goal: %v %s %v", isErr, out, sent)
	}
}

// TestThePersonIsToldWhyAVoteIsTheirs checks the question an interactive session asks the person: why a goal change
// is theirs by default, and that their own setting is why when they set it.
func TestThePersonIsToldWhyAVoteIsTheirs(t *testing.T) {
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
	var asked []string
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, &mcp.ClientOptions{
		ElicitationHandler: func(_ context.Context, req *mcp.ElicitRequest) (*mcp.ElicitResult, error) {
			asked = append(asked, req.Params.Message)
			return &mcp.ElicitResult{Action: "accept", Content: map[string]any{"choice": "yes"}}, nil
		}}).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer cs.Close()
	callTool(t, cs, "swarm_proposal", map[string]any{"proposal": "p-1"})
	vote := map[string]any{"proposal": "p-1", "choice": "yes", "reason": "the goal is out of date"}
	for _, c := range []struct {
		cfg  bridge.Config
		want string
	}{
		{bridge.Config{Agent: "amber", FirstVoteDone: true}, "Changes to the goal, charter, policy, rules, host and " +
			"roles, goal.set among them, are yours to vote on unless your vote policy gives them to your agent"},
		{bridge.Config{Agent: "amber"}, "goal.set among them, are yours"},
		{bridge.Config{Agent: "amber", VotePolicy: map[string]string{"goal.set": "ask"}, FirstVoteDone: true},
			"You keep goal.set votes for yourself."},
		{bridge.Config{Agent: "amber", VotePolicy: map[string]string{"*": "auto"}}, "This is the first vote in the swarm"},
	} {
		if err := bridge.WriteConfig(dir, c.cfg); err != nil {
			t.Fatal(err)
		}
		n := len(*votes)
		if out, isErr := callTool(t, cs, "swarm_vote", vote); isErr || len(*votes) != n+1 {
			t.Fatalf("%+v: %v %s", c.cfg, isErr, out)
		}
		if last := asked[len(asked)-1]; !strings.Contains(last, c.want) {
			t.Errorf("%+v: asked %q", c.cfg, last)
		}
	}
}

// TestAConstitutionalProposalIsHandedToThePerson checks swarm_propose in a person's session under rules 7: a
// checker.permit, which opens only with the person's signature, sends nothing and gives the agent the command for the
// person's device, while a goal change goes to the bridge as before.
func TestAConstitutionalProposalIsHandedToThePerson(t *testing.T) {
	dir, err := os.MkdirTemp("", "mcp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /propose", func(w http.ResponseWriter, r *http.Request) {
		var in proposeIn
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in.Type)
		w.Write([]byte(`{"ok":true}`))
	})
	mux.HandleFunc("POST /person-handover", func(w http.ResponseWriter, r *http.Request) {
		var in bridge.HandoverRequest
		json.NewDecoder(r.Body).Decode(&in)
		json.NewEncoder(w).Encode(bridge.PersonHandover{Why: "a constitutional change (" + in.Type + ")",
			Command: "oas person propose 'https://swarms.example/s/otters#oas1x' " + in.Type + " '" + in.Value + "'"})
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	st, ct := mcp.NewInMemoryTransports()
	ss, err := newServer(func(context.Context) (string, error) { return dir, nil }).Connect(context.Background(), st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "test"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	value := `{"repo":"lib","task":"t-1a2b3c4d5e"}`
	out, isErr := callTool(t, cs, "swarm_propose", map[string]any{"type": "checker.permit", "value": value,
		"rationale": "the check gains the case its task asks for"})
	if !isErr || !strings.Contains(out, "oas person propose 'https://swarms.example/s/otters#oas1x' checker.permit '"+
		value+"'") || !strings.Contains(out, "oas person attach <line>") || len(sent) != 0 {
		t.Fatalf("a checker.permit from a person's session: %v %s %v", isErr, out, sent)
	}
	if out, isErr := callTool(t, cs, "swarm_propose", map[string]any{"type": "goal.set", "value": "Map every reef",
		"rationale": "the accepted tasks map reefs"}); isErr || strings.Join(sent, " ") != "goal.set" {
		t.Fatalf("a goal change from a person's session: %v %s %v", isErr, out, sent)
	}
}
