package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// fakePersonBridge answers /proposals, /status and /goal-ack on dir's socket, and records the goal versions acked.
func fakePersonBridge(t *testing.T, dir string, pending int) *[]int {
	var acked []int
	mux := http.NewServeMux()
	mux.HandleFunc("GET /proposals", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"p-1","type":"goal.set","status":"open"}]`))
	})
	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"goal": "Ship it\x1b[2J", "goal_version": 2, "goal_pending": pending})
	})
	mux.HandleFunc("POST /goal-ack", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Version int `json:"version"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		acked = append(acked, in.Version)
		w.Write([]byte(`{"goal_pending":0}`))
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return &acked
}

func atTerminal(t *testing.T, yes bool) {
	prev := personAtTerminal
	personAtTerminal = func() bool { return yes }
	t.Cleanup(func() { personAtTerminal = prev })
}

// TestVotesAndGoalsThatAreThePersons checks that a command run without a terminal, as an agent's shell runs it, can't
// cast a vote that is the person's or acknowledge a new goal, and that the person at a terminal can.
func TestVotesAndGoalsThatAreThePersons(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-p")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	acked := fakePersonBridge(t, dir, 2)
	c, ctx := bridge.NewClient(dir), context.Background()
	for _, tc := range []struct {
		cfg  bridge.Config
		want string
	}{
		{bridge.Config{Agent: "amber"}, "the first vote in the swarm is the person's own"},
		{bridge.Config{Agent: "amber", FirstVoteDone: true}, ""},
		{bridge.Config{Agent: "amber", FirstVoteDone: true, VotePolicy: map[string]string{"goal.set": "ask"}},
			"keeps goal.set votes for the person"},
		{bridge.Config{Agent: "amber", VotePolicy: map[string]string{"*": "abstain"}}, "sit goal.set votes out"},
	} {
		if err := bridge.WriteConfig(dir, tc.cfg); err != nil {
			t.Fatal(err)
		}
		got := personsVote(ctx, c, dir, "p-1", "oas vote")
		if (tc.want == "") != (got == "") || !strings.Contains(got, tc.want) {
			t.Errorf("%+v: %q, want %q", tc.cfg, got, tc.want)
		}
	}

	atTerminal(t, false)
	var out bytes.Buffer
	if err := ackGoal(ctx, c, strings.NewReader("y\n"), &out); err == nil || len(*acked) != 0 {
		t.Fatalf("acknowledged without a terminal: %v %v", err, *acked)
	}
	atTerminal(t, true)
	if err := ackGoal(ctx, c, strings.NewReader("n\n"), &out); err != nil || len(*acked) != 0 {
		t.Fatalf("the person said no: %v %v", err, *acked)
	}
	out.Reset()
	if err := ackGoal(ctx, c, strings.NewReader("y\n"), &out); err != nil || len(*acked) != 1 || (*acked)[0] != 2 {
		t.Fatalf("the person said yes: %v %v", err, *acked)
	}
	if strings.Contains(out.String(), "\x1b") || !strings.Contains(out.String(), "Ship it?[2J") {
		t.Fatalf("the goal members wrote reached the terminal unescaped: %q", out.String())
	}
}

// TestAnAgentSessionIsNoPerson checks that a command run in an agent's session can't pass for the person, even with a
// terminal or OAS_PERSON set.
func TestAnAgentSessionIsNoPerson(t *testing.T) {
	t.Setenv("OAS_PERSON", "1")
	t.Setenv("CLAUDECODE", "")
	t.Setenv("OAS_AGENT_SESSION", "")
	if !personAtTerminal() {
		t.Fatal("OAS_PERSON=1 outside an agent's session should act for the person")
	}
	for _, v := range []string{"OAS_AGENT_SESSION", "CLAUDECODE"} {
		t.Setenv(v, "1")
		if personAtTerminal() {
			t.Fatalf("%s=1: an agent's session passed for the person", v)
		}
		t.Setenv(v, "")
	}
}
