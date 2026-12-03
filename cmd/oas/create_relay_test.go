package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCreateNamesABackupRelay checks that create refuses a backup relay the genesis would ignore or that replaces
// nothing before it reaches the host, and names one in the genesis's policy beside the relay.
func TestCreateNamesABackupRelay(t *testing.T) {
	t.Setenv("OAS_HOME", t.TempDir())
	base := []string{"--host", "http://127.0.0.1:1", "--name", "otters", "--goal", "Otters", "--yes"}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--relay", "http://127.0.0.1:2", "--backup-relay", "http://127.0.0.1:3"},
			"--backup-relay: rules 3 has no backup relay; add --rules 5"},
		{[]string{"--rules", "5", "--backup-relay", "http://127.0.0.1:3"}, "name the relay it replaces with --relay"},
		{[]string{"--rules", "5", "--relay", "http://127.0.0.1:3/", "--backup-relay", "http://127.0.0.1:3"},
			"the backup is the relay itself"},
	} {
		err := runCreate(append(append([]string{}, base...), c.args...))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("create %v: %v, want %q", c.args, err, c.want)
		}
	}

	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OAS_HOME", "")
	url, _ := testHost(t)
	open := func(name string) (*relay.Relay, string) {
		r, err := relay.Open(t.TempDir(), name, "http://127.0.0.1:1")
		if err != nil {
			t.Fatal(err)
		}
		srv := httptest.NewServer(r.Handler())
		t.Cleanup(srv.Close)
		return r, srv.URL
	}
	r1, u1 := open("relay-1")
	r2, u2 := open("relay-2")
	if _, err := captureStdout(t, func() error {
		return runCreate([]string{"--host", url, "--name", "kit", "--goal", "Collect sourced facts about otters",
			"--agent", "founder", "--harness", "none", "--yes", "--no-start", "--workspace",
			filepath.Join(home, "ws"), "--rules", "5", "--relay", u1, "--backup-relay", u2})
	}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(membershipDir("kit", "founder"), "config.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg bridge.Config
	json.Unmarshal(raw, &cfg)
	resp, err := http.Get(cfg.SwarmURL + "/entries?from=0&limit=1")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var entries []struct {
		Message proto.Message `json:"message"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil || len(entries) != 1 {
		t.Fatalf("the genesis: %v", err)
	}
	a, _ := entries[0].Message.Action()
	var g state.Genesis
	if err := a.Decode(&g); err != nil {
		t.Fatal(err)
	}
	if p := g.Policy; p.Relay == nil || p.Relay.VKey != r1.VKey() || p.BackupRelay == nil ||
		p.BackupRelay.VKey != r2.VKey() || p.BackupRelay.URL != u2 {
		t.Fatalf("the genesis's relays: %+v and %+v", p.Relay, p.BackupRelay)
	}
}
