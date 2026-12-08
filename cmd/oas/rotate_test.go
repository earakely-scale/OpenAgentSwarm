package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// TestRotateKeyIsThePersons runs oas rotate-key against a fake bridge: outside a terminal, as an agent's shell runs
// it, it is refused and sends nothing; the person at a terminal rotates their agent's key, or recovers another
// agent's into a file named relative to where they are.
func TestRotateKeyIsThePersons(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-r")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []map[string]string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /rotate-key", func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in)
		w.Write([]byte(`{"key":"did:key:z6Mknew","done":true}`))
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
	atTerminal(t, false)
	if err := runMember("rotate-key", []string{"--dir", dir}); err == nil ||
		!strings.Contains(err.Error(), "the person's own decision") || len(sent) != 0 {
		t.Fatalf("a rotation without a terminal: %v, sent %v", err, sent)
	}
	if err := runMember("rotate-key", []string{"--dir", dir, "--member", "amber-laptop"}); err == nil ||
		len(sent) != 0 {
		t.Fatalf("a recovery without a terminal: %v, sent %v", err, sent)
	}
	atTerminal(t, true)
	if err := runMember("rotate-key", []string{"--dir", dir, "--out", "k"}); err == nil || len(sent) != 0 {
		t.Fatalf("--out without --member: %v, sent %v", err, sent)
	}
	if err := runMember("rotate-key", []string{"--dir", dir}); err != nil || len(sent) != 1 || sent[0]["member"] != "" {
		t.Fatalf("the person's rotation: %v, sent %v", err, sent)
	}
	wd, _ := os.Getwd()
	if err := runMember("rotate-key", []string{"--dir", dir, "--member", "amber-laptop", "--out", "laptop.key"}); err != nil ||
		len(sent) != 2 || sent[1]["member"] != "amber-laptop" || sent[1]["out"] != filepath.Join(wd, "laptop.key") {
		t.Fatalf("the person's recovery: %v, sent %v", err, sent)
	}
}
