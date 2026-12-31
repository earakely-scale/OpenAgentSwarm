package host

import (
	"crypto/ed25519"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Whatever a member's file holds, a browser that opens its address downloads it.
func TestAMembersFileIsServedAsADownload(t *testing.T) {
	h, err := New(Config{Dir: t.TempDir(), Name: "files.example", URL: "http://files.example", Key: proto.NewKey(),
		DrandURL: "http://127.0.0.1:1", AllowCreate: true, DisableTicks: true, MaxFile: 1 << 20})
	if err != nil {
		t.Fatal(err)
	}
	key := proto.NewKey()
	g, err := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "files", Goal: "Share files",
		Join: state.Join{Mode: "open"}, HostKey: h.HostKey(), Rules: 3, Policy: state.Policy{Voting: "all"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, key); err != nil {
		t.Fatal(err)
	}
	if _, err := h.Create(g); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h.Handler())
	defer srv.Close()
	do := func(method, path, body, rng string, key ed25519.PrivateKey) (*http.Response, string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		if key != nil {
			req.Header.Set("OAS-Auth", AuthHeader("founder", key, method, path, time.Now()))
		}
		if rng != "" {
			req.Header.Set("Range", rng)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, string(data)
	}
	for name, body := range map[string]string{
		"a page":   "<!DOCTYPE html><html><script>alert(1)</script></html>",
		"an image": `<?xml version="1.0"?><svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`,
		"text":     "plain text\n",
		"nothing":  "",
	} {
		if resp, msg := do(http.MethodPost, "/s/files/files", body, "", key); resp.StatusCode != http.StatusOK {
			t.Fatalf("upload of %s: %s %s", name, resp.Status, msg)
		}
		path := "/s/files/files/" + strings.TrimPrefix(proto.Digest([]byte(body)), "sha256:")
		for _, r := range []struct {
			method, rng, want string
			status            int
		}{
			{http.MethodGet, "", body, http.StatusOK},
			{http.MethodHead, "", "", http.StatusOK},
			{http.MethodGet, "bytes=0-3", body[:min(4, len(body))], http.StatusPartialContent},
		} {
			if r.rng != "" && body == "" {
				continue
			}
			resp, got := do(r.method, path, "", r.rng, nil)
			if resp.StatusCode != r.status || got != r.want {
				t.Errorf("%s, %s %s: %s, %q", name, r.method, r.rng, resp.Status, got)
			}
			for k, want := range map[string]string{
				"Content-Type":            "application/octet-stream",
				"Content-Disposition":     "attachment",
				"X-Content-Type-Options":  "nosniff",
				"Content-Security-Policy": "default-src 'none'; sandbox",
			} {
				if v := resp.Header.Get(k); v != want {
					t.Errorf("%s, %s %s: %s is %q, want %q", name, r.method, r.rng, k, v, want)
				}
			}
		}
	}
}
