package main

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
)

// TestJoinKeepsTheKeyWhenTheAnswerIsLost joins through a proxy that passes the join to the host, which logs it, and
// answers with a gateway error page. Join keeps the agent key the host now knows, and join run again finishes that
// membership rather than sending a second join. A join the host refuses still takes back what it made.
func TestJoinKeepsTheKeyWhenTheAnswerIsLost(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	home := t.TempDir()
	t.Setenv("OAS_HOME", home)
	managedSettings(t, "")
	link := testSwarm(t, "otter-facts")
	swarmURL, id, _ := strings.Cut(link, "#")
	target, _ := url.Parse(swarmURL)
	target.Path = ""
	rp := httputil.NewSingleHostReverseProxy(target)
	var lose atomic.Bool
	lose.Store(true)
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/a2a") && lose.CompareAndSwap(true, false) {
			rp.ServeHTTP(httptest.NewRecorder(), r)
			http.Error(w, "Bad Gateway", http.StatusBadGateway)
			return
		}
		rp.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)
	joins := func() int {
		t.Helper()
		resp, err := http.Get(swarmURL + "/entries")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return strings.Count(string(raw), `"member.join"`)
	}
	join := func() error {
		_, err := captureStdout(t, func() error {
			return runJoin([]string{proxy.URL + "/s/otter-facts#" + id, "--yes", "--no-start", "--harness", "none",
				"--agent", "amber"})
		})
		return err
	}
	dir := membershipDir("otter-facts", "amber")

	if err := join(); err == nil || !strings.Contains(err.Error(), "run the same oas join again") {
		t.Fatalf("a join whose answer was lost: %v, want it to say to run it again", err)
	}
	if n := joins(); n != 1 {
		t.Fatalf("the host logged %d joins, want 1: the proxy didn't pass the join on", n)
	}
	key, err := os.ReadFile(filepath.Join(dir, "agent.key"))
	if err != nil {
		t.Fatalf("the key of a join the host logged is gone: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); !os.IsNotExist(err) {
		t.Fatalf("a join whose answer was lost wrote a config: %v", err)
	}

	if err := join(); err != nil {
		t.Fatalf("join run again after a lost answer: %v", err)
	}
	if n := joins(); n != 1 {
		t.Errorf("join run again sent another join: the host logged %d", n)
	}
	if now, err := os.ReadFile(filepath.Join(dir, "agent.key")); err != nil || !bytes.Equal(now, key) {
		t.Errorf("join run again changed the key: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "config.json")); err != nil {
		t.Errorf("join run again didn't finish the membership: %v", err)
	}

	other := t.TempDir()
	t.Setenv("OAS_HOME", other)
	err = join()
	if err == nil || !strings.Contains(err.Error(), `agent id "amber" is taken`) {
		t.Fatalf("a join under an id another key holds: %v, want refused", err)
	}
	if _, err := os.Stat(filepath.Join(other, "swarms")); !os.IsNotExist(err) {
		t.Errorf("a refused join left what it made: %v", err)
	}
}
