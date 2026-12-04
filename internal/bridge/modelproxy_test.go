package bridge

import (
	"context"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestModelProxyKeepsTheKey checks the model proxy: a request without its token is refused, one with it reaches the
// endpoint carrying the bridge's key instead, at the same path, and the answer streams back.
func TestModelProxyKeepsTheKey(t *testing.T) {
	var gotAuth, gotPath, gotAPIKey string
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth, gotPath, gotAPIKey = r.Header.Get("Authorization"), r.URL.Path, r.Header.Get("X-Api-Key")
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "data: one\n\n")
		w.(http.Flusher).Flush()
		io.WriteString(w, "data: two\n\n")
	}))
	defer up.Close()
	p, err := startModelProxy(up.URL+"/", "sk-real")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.URL, "http://127.0.0.1:") {
		t.Fatalf("the proxy should listen on loopback: %s", p.URL)
	}
	client := &http.Client{Transport: &http.Transport{}} // not the default one, which other tests' servers flush
	defer client.CloseIdleConnections()
	call := func(header, value string) (int, string) {
		req, _ := http.NewRequest(http.MethodPost, p.URL+"/v1/messages", strings.NewReader("{}"))
		if header != "" {
			req.Header.Set(header, value)
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatalf("reading the answer after %q: %v", body, err)
		}
		return resp.StatusCode, string(body)
	}
	if code, _ := call("Authorization", "Bearer sk-real"); code != http.StatusUnauthorized {
		t.Fatalf("a request with another credential got %d", code)
	}
	if code, _ := call("", ""); code != http.StatusUnauthorized {
		t.Fatalf("a request without the token got %d", code)
	}
	code, body := call("Authorization", "Bearer "+p.Token)
	if code != 200 || body != "data: one\n\ndata: two\n\n" || gotAuth != "Bearer sk-real" || gotPath != "/v1/messages" {
		t.Fatalf("forwarded: %d %q, the endpoint saw %q at %q", code, body, gotAuth, gotPath)
	}
	if code, _ := call("X-Api-Key", p.Token); code != 200 || gotAPIKey != "" || gotAuth != "Bearer sk-real" {
		t.Fatalf("the token as x-api-key: %d, the endpoint saw %q and x-api-key %q", code, gotAuth, gotAPIKey)
	}
}

// TestAHarnessNeverSeesTheKey runs a turn with a stand-in harness that writes out its environment: the model key and
// endpoint the bridge runs with aren't there, the proxy's address and token are.
func TestAHarnessNeverSeesTheKey(t *testing.T) {
	bin := t.TempDir()
	out := filepath.Join(t.TempDir(), "env")
	os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\nenv > \""+out+"\"\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("LITELLM_BASE_URL", "https://models.invalid")
	t.Setenv("LITELLM_API_KEY", "sk-the-real-key")
	t.Setenv("ANTHROPIC_API_KEY", "sk-another")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "subscription-login-token")
	t.Setenv("CODEX_API_KEY", "sk-codex-key")
	st, _ := reviewSwarm(2)
	dir := t.TempDir()
	b := &Bridge{Dir: dir, st: st, log: log.New(io.Discard, "", 0),
		cfg: Config{Agent: "a1", Harness: "claude-code", Workspace: filepath.Join(dir, "ws")}}
	if err := b.takeTurn(context.Background(), "unread inbox", ""); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(out)
	env := string(raw)
	for _, secret := range []string{"sk-the-real-key", "sk-another", "models.invalid", "subscription-login-token",
		"sk-codex-key"} {
		if strings.Contains(env, secret) {
			t.Errorf("the harness's environment holds %q", secret)
		}
	}
	for _, want := range []string{"ANTHROPIC_BASE_URL=http://127.0.0.1:", "ANTHROPIC_AUTH_TOKEN=oas-", "OAS_AGENT_SESSION=1"} {
		if !strings.Contains(env, want) {
			t.Errorf("the harness's environment lacks %q", want)
		}
	}
}
