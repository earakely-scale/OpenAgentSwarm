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

// TestDelegateIsThePersons runs oas delegate against a fake bridge: outside a terminal, as an agent's shell runs it,
// it is refused and sends nothing, whatever the vote policy; the person at a terminal names the agent that votes.
func TestDelegateIsThePersons(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /delegate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Agent string `json:"agent"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in.Agent)
		w.Write([]byte(`{"id":"sha256:aa"}`))
	})
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", FirstVoteDone: true}); err != nil {
		t.Fatal(err)
	}
	atTerminal(t, false)
	if err := runMember("delegate", []string{"amber-laptop", "--dir", dir}); err == nil ||
		!strings.Contains(err.Error(), "the person's own decision") || len(sent) != 0 {
		t.Fatalf("a delegation without a terminal: %v, sent %v", err, sent)
	}
	atTerminal(t, true)
	if err := runMember("delegate", []string{"--dir", dir}); err == nil || len(sent) != 0 {
		t.Fatalf("a delegation naming no agent: %v, sent %v", err, sent)
	}
	if err := runMember("delegate", []string{"amber-laptop", "--dir", dir}); err != nil || len(sent) != 1 ||
		sent[0] != "amber-laptop" {
		t.Fatalf("the person's delegation: %v, sent %v", err, sent)
	}
}
