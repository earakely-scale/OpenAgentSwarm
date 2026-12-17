package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCLIWritesExactly creates a rules-6 swarm and joins it with the CLI, and replays the host's log with the genesis
// and the join as the CLI sent them: each is the entry the host logged, which writes swarm metadata as the rules read
// it, and rules 6, which reads every entry exactly, applies each.
func TestCLIWritesExactly(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("OAS_HOME", "")
	var mu sync.Mutex
	sent := map[string]proto.Message{} // by kind
	url, h := testHostBehind(t, host.Config{}, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				body, _ := io.ReadAll(r.Body)
				r.Body = io.NopCloser(bytes.NewReader(body))
				var in struct {
					Message json.RawMessage
					Params  struct{ Message json.RawMessage }
				}
				_ = json.Unmarshal(body, &in)
				var m proto.Message
				if raw := append(in.Message, in.Params.Message...); json.Unmarshal(raw, &m) == nil {
					if a, ok := m.Action(); ok {
						mu.Lock()
						sent[a.Kind] = m
						mu.Unlock()
					}
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	if out, err := captureStdout(t, func() error {
		return runCreate([]string{"--host", url, "--name", "exact", "--goal", "Write every entry exactly",
			"--agent", "founder", "--harness", "none", "--rules", "6", "--yes", "--no-start", "--policy",
			fmt.Sprintf(`{"beacon":{"chain_hash":%q,"public_key":%q,"period":3,"scheme":%q}}`, strings.Repeat("0a", 32),
				testBeacon.PublicKeyHex(), beacon.Scheme)})
	}); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	cfg, err := bridge.ReadConfig(membershipDir("exact", "founder"))
	if err != nil {
		t.Fatal(err)
	}
	waitFirstTicks(url, h.Dir())
	if out, err := captureStdout(t, func() error {
		return runJoin([]string{cfg.SwarmURL + "#" + cfg.SwarmID, "--agent", "alice", "--harness", "none", "--yes",
			"--no-start"})
	}); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	resp, err := http.Get(cfg.SwarmURL + "/entries?from=0&limit=500")
	if err != nil {
		t.Fatal(err)
	}
	var entries []host.Entry
	err = json.NewDecoder(resp.Body).Decode(&entries)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	st := state.New()
	checked := 0
	for i, e := range entries {
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			t.Fatal(err)
		}
		a, _ := m.Action()
		if as, ok := sent[a.Kind]; ok && (a.Kind == "swarm.genesis" || a.Kind == "member.join") {
			logged, _, _ := proto.ID(m)
			id, _, err := proto.ID(as)
			if err != nil || id != logged {
				t.Fatalf("the CLI's %s isn't the entry the host logged: %s, logged %s (%v)", a.Kind, id, logged, err)
			}
			m, checked = as, checked+1
		}
		id, _, _ := proto.ID(m)
		if _, err := st.ApplyTx(int64(i), id, m); err != nil {
			t.Fatalf("entry %d (%s): %v", i, a.Kind, err)
		}
	}
	if checked != 2 || st.RulesIn() != 6 || st.Round == 0 {
		t.Fatalf("checked %d of the CLI's genesis and join, on rules %d, at round %d", checked, st.RulesIn(), st.Round)
	}
}
