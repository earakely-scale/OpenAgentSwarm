package main

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// captureOutput runs f and returns what it printed to stdout and to stderr.
func captureOutput(t *testing.T, f func() error) (string, string, error) {
	t.Helper()
	var errOut string
	out, err := captureStdout(t, func() error {
		r, w, _ := os.Pipe()
		prev := os.Stderr
		os.Stderr = w
		done := make(chan string)
		go func() { raw, _ := io.ReadAll(r); done <- string(raw) }()
		err := f()
		os.Stderr = prev
		w.Close()
		errOut = <-done
		return err
	})
	return out, errOut, err
}

// oldHost serves one swarm, named name, as a host on a release from before card signatures does: a catalog listing
// it and its card with no signatures and no genesis. It refuses every message, and counts them in sent.
func oldHost(t *testing.T, name, goal string) (string, *atomic.Int32) {
	t.Helper()
	var sent atomic.Int32
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/a2a"):
			sent.Add(1)
			json.NewEncoder(w).Encode(map[string]any{"jsonrpc": "2.0", "id": 1,
				"error": map[string]any{"code": -32010, "message": "this test host takes no members"}})
		case r.URL.Path == "/.well-known/ai-catalog.json":
			json.NewEncoder(w).Encode(map[string]any{"specVersion": "0.9", "entries": []map[string]any{{
				"type": "application/a2a-agent-card+json", "url": srv.URL + "/s/" + name + "/.well-known/agent-card.json"}}})
		case r.URL.Path == "/s/"+name+"/.well-known/agent-card.json":
			params := map[string]any{"swarm": "oas1" + strings.Repeat("q", 52), "url": srv.URL + "/s/" + name,
				"host_key": proto.DIDKey(proto.NewKey().Public().(ed25519.PublicKey)), "join_mode": "open",
				"goal": goal, "members": 2}
			json.NewEncoder(w).Encode(map[string]any{"name": name, "description": goal, "capabilities": map[string]any{
				"extensions": []map[string]any{{"uri": proto.ExtURI, "required": true, "params": params}}}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &sent
}

// TestJoinOnAnUnsignedCard joins a swarm whose host serves its card unsigned. With --require-signed, or
// require_signed_cards in the person's or the organization's settings, join refuses it before it makes a key or sends
// anything. Without, the consent screen says the card isn't signed and join goes on to send.
func TestJoinOnAnUnsignedCard(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OAS_HOME", home)
	url, sent := oldHost(t, "seals", "Count the seals")
	join := []string{url + "/s/seals", "--yes", "--no-start", "--harness", "none", "--agent", "amber",
		"--workspace", filepath.Join(home, "ws")}

	refused := func(why string, args ...string) {
		t.Helper()
		err := runJoin(append(append([]string(nil), join...), args...))
		if err == nil || !strings.Contains(err.Error(), "card isn't signed, and signed cards are required ("+why+")") {
			t.Errorf("%s: %v", why, err)
		}
		if _, err := os.Stat(filepath.Join(home, "swarms")); err == nil || sent.Load() != 0 {
			t.Errorf("%s: a refused join made a membership or sent a message (%d)", why, sent.Load())
		}
	}
	managedSettings(t, "")
	refused("--require-signed", "--require-signed")
	os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"require_signed_cards": true}`), 0o600)
	refused("require_signed_cards in your settings")
	os.Remove(filepath.Join(home, "config.json"))
	managedSettings(t, `{"require_signed_cards": true}`)
	refused("require_signed_cards in your organization's settings, " + discover.ManagedPath)

	managedSettings(t, "")
	screen, err := captureStdout(t, func() error { return runJoin(join) })
	if err == nil || strings.Contains(err.Error(), "refusing") || sent.Load() != 1 {
		t.Fatalf("join didn't get past an unsigned card: %v (%d sent)", err, sent.Load())
	}
	if !strings.Contains(screen, "This swarm's card isn't signed") || !strings.Contains(screen, "host's word as served") {
		t.Fatalf("the consent screen doesn't say the card isn't signed:\n%s", screen)
	}
}

// TestFindMarksUnsignedCards searches a host with a signed swarm and an older host whose swarm's card isn't signed:
// both are shown, the unsigned one after the signed one and marked, and --require-signed leaves it out with a
// warning.
func TestFindMarksUnsignedCards(t *testing.T) {
	t.Setenv("OAS_HOME", t.TempDir())
	managedSettings(t, "")
	cacheDir := discover.CacheDir
	t.Cleanup(func() { discover.CacheDir = cacheDir })
	signedURL, _, _ := strings.Cut(testSwarm(t, "otters"), "/s/")
	oldURL, _ := oldHost(t, "seals", "Collect sourced facts about seals")
	find := []string{"--registry", signedURL + "," + oldURL, "sourced", "facts"}

	out, errOut, err := captureOutput(t, func() error { return runFind(find) })
	otters, seals := strings.Index(out, "otters"), strings.Index(out, "seals ")
	if err != nil || errOut != "" || otters < 0 || seals < otters {
		t.Fatalf("want otters, then seals: %v\n%s%s", err, out, errOut)
	}
	if mark := strings.Index(out, "(unsigned card: its host runs an older release"); mark < seals ||
		strings.Count(out, "unsigned card") != 1 {
		t.Fatalf("seals, and only seals, isn't marked unsigned:\n%s", out)
	}

	out, _, err = captureOutput(t, func() error { return runFind(append([]string{"--json"}, find...)) })
	var found []discover.Swarm
	if err != nil || json.Unmarshal([]byte(out), &found) != nil || len(found) != 2 || !found[0].Signed ||
		found[1].Signed {
		t.Fatalf("--json: %v\n%s", err, out)
	}

	out, errOut, err = captureOutput(t, func() error { return runFind(append([]string{"--require-signed"}, find...)) })
	if err != nil || strings.Contains(out, "seals") || !strings.Contains(out, "otters") ||
		!strings.Contains(errOut, "dropped seals ("+oldURL+"/s/seals): its card isn't signed, and signed cards are "+
			"required (--require-signed)") {
		t.Fatalf("--require-signed: %v\n%s%s", err, out, errOut)
	}
}
