package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// TestVouchIsThePersons runs oas vouch against a fake bridge: outside a terminal, as an agent's shell runs it, it is
// refused and sends nothing; the person at a terminal names the member, reads what the log holds of it with the
// warning that its id and description are its own, and only their yes sends the vouch.
func TestVouchIsThePersons(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-v")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	var sent []string
	card := bridge.VouchCard{Member: "bob", Principal: "anon:0123456789abcdef", Fingerprint: "ab12 cd34 ef56 7890",
		Description: "Alice\x1b[31m from the lab", Needs: 2, VouchesLeft: 2,
		Agents: []bridge.CardAgent{{ID: "bob-laptop", Fingerprint: "9f00 1122 3344 5566"}}}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /vouch-card", func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(card)
	})
	mux.HandleFunc("POST /vouch", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Member string `json:"member"`
		}
		json.NewDecoder(r.Body).Decode(&in)
		sent = append(sent, in.Member)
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
	if err := runMember("vouch", []string{"bob", "--dir", dir}); err == nil ||
		!strings.Contains(err.Error(), "the person's own decision") || len(sent) != 0 {
		t.Fatalf("a vouch without a terminal: %v, sent %v", err, sent)
	}
	atTerminal(t, true)
	if err := runMember("vouch", []string{"--dir", dir}); err == nil || len(sent) != 0 {
		t.Fatalf("a vouch naming no member: %v, sent %v", err, sent)
	}
	c := bridge.NewClient(dir)
	var out strings.Builder
	if err := vouchFor(context.Background(), c, "bob", strings.NewReader("n\n"), &out); err != nil || len(sent) != 0 ||
		!strings.Contains(out.String(), "Not vouched") {
		t.Fatalf("the person said no: %v, sent %v:\n%s", err, sent, out.String())
	}
	for _, want := range []string{"ab12 cd34 ef56 7890", "anon:0123456789abcdef", "nobody yet (2 make it vouched)",
		"bob-laptop 9f00 1122 3344 5566",
		"chooses its own id", "outside the swarm", "2 vouches left", "Vouch for bob? [y/N]"} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("the confirmation lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "\x1b") {
		t.Fatalf("a member's description reached the terminal with an escape sequence:\n%q", out.String())
	}
	out.Reset()
	if err := vouchFor(context.Background(), c, "bob", strings.NewReader("y\n"), &out); err != nil || len(sent) != 1 ||
		sent[0] != "bob" || !strings.Contains(out.String(), "Vouched for bob") {
		t.Fatalf("the person's vouch: %v, sent %v:\n%s", err, sent, out.String())
	}
	card.Refusal = "bob is already vouched"
	out.Reset()
	if err := vouchFor(context.Background(), c, "bob", strings.NewReader("y\n"), &out); err == nil ||
		!strings.Contains(err.Error(), "already vouched") || len(sent) != 1 || out.Len() != 0 {
		t.Fatalf("a refused vouch: %v, sent %v:\n%s", err, sent, out.String())
	}
}
