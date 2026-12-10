package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// TestContestIsGatedLikeAVote runs oas contest against a fake bridge: without --reason it sends nothing; an objection
// the vote policy keeps for the person is refused outside a terminal, naming oas contest; the person at a terminal
// objects as themselves, and once the policy leaves the type to the agent, so can a command without one.
func TestContestIsGatedLikeAVote(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-c")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []map[string]any
	mux := http.NewServeMux()
	mux.HandleFunc("GET /proposals", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"id":"p-1","type":"role.grant","status":"provisional","rule":"lazy"}]`))
	})
	mux.HandleFunc("POST /contest", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]any
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in)
		w.Write([]byte(`{"id":"sha256:aa"}`))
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

	atTerminal(t, true)
	if err := runMember("contest", []string{"p-1", "--dir", dir, "--reason", " "}); err == nil ||
		!strings.Contains(err.Error(), "an objection needs a reason") || len(sent) != 0 {
		t.Fatalf("an objection without a reason: %v, sent %v", err, sent)
	}
	atTerminal(t, false)
	if err := runMember("contest", []string{"p-1", "--dir", dir, "--reason", "bob hasn't reviewed anything"}); err == nil ||
		!strings.Contains(err.Error(), "oas contest") || !strings.Contains(err.Error(), "first vote") || len(sent) != 0 {
		t.Fatalf("an objection that is the person's, without a terminal: %v, sent %v", err, sent)
	}
	atTerminal(t, true)
	if err := runMember("contest", []string{"p-1", "--dir", dir, "--reason", "bob hasn't reviewed anything"}); err != nil ||
		len(sent) != 1 || sent[0]["person"] != true || sent[0]["proposal"] != "p-1" ||
		sent[0]["reason"] != "bob hasn't reviewed anything" {
		t.Fatalf("the person's objection: %v, sent %v", err, sent)
	}
	atTerminal(t, false)
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", FirstVoteDone: true}); err != nil {
		t.Fatal(err)
	}
	if err := runMember("contest", []string{"p-1", "--dir", dir, "--reason", "again"}); err != nil || len(sent) != 2 ||
		sent[1]["person"] != nil {
		t.Fatalf("the agent's objection, its policy auto: %v, sent %v", err, sent)
	}
}
