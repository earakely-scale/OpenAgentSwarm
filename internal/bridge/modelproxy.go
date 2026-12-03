package bridge

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
)

// modelKeyVars are the environment variables that hold model credentials or endpoints, subscription logins
// included. With a model proxy a harness gets none of them from the bridge's environment: the worker hands it the
// proxy instead.
var modelKeyVars = []string{"LITELLM_API_KEY", "LITELLM_BASE_URL", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_BASE_URL", "OPENAI_API_KEY", "OPENAI_BASE_URL", "CLAUDE_CODE_OAUTH_TOKEN", "CODEX_API_KEY"}

// modelProxy gives a harness the model endpoint without its key: it listens on loopback, takes only requests that
// carry its own token, and forwards them to the endpoint with the key the bridge holds, streaming the answers back.
// The agent can read the token, which works only here, but not the key.
type modelProxy struct {
	URL   string // http://127.0.0.1:<port>
	Token string
}

func startModelProxy(base, key string) (*modelProxy, error) {
	target, err := url.Parse(strings.TrimSuffix(base, "/"))
	if err != nil || target.Scheme == "" || target.Host == "" {
		return nil, fmt.Errorf("the model endpoint %q isn't a URL", base)
	}
	raw := make([]byte, 24)
	rand.Read(raw)
	token := "oas-" + hex.EncodeToString(raw)
	rp := &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = target.Host
			r.Out.Header.Del("X-Api-Key")
			r.Out.Header.Set("Authorization", "Bearer "+key)
		},
		FlushInterval: -1, // stream each event as it comes
		// Connections of its own: closing the default transport's idle connections, which an httptest server does
		// whenever it closes, mustn't reach a stream in flight.
		Transport: http.DefaultTransport.(*http.Transport).Clone(),
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, err
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		if got == "" {
			got = r.Header.Get("X-Api-Key")
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			http.Error(w, "this is a swarm member's model proxy: it takes only its own token", http.StatusUnauthorized)
			return
		}
		// Full duplex: otherwise, once the answer starts, the server drains and closes a request body the proxy may still
		// be forwarding, and the proxy's transport then drops the endpoint's connection mid-answer.
		http.NewResponseController(w).EnableFullDuplex()
		rp.ServeHTTP(w, r)
	})}
	go srv.Serve(ln)
	return &modelProxy{URL: "http://" + ln.Addr().String(), Token: token}, nil
}

// harnessEnv is the environment a harness runs in: the bridge's, marked as an agent's session. With a model proxy
// it holds no model key or endpoint of the bridge's, only the proxy's address and token; without one (the harness
// signs in on its own) it is passed through.
func harnessEnv(proxy *modelProxy) []string {
	if proxy == nil {
		return append(os.Environ(), "OAS_AGENT_SESSION=1")
	}
	var env []string
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		keep := true
		for _, v := range modelKeyVars {
			keep = keep && name != v
		}
		if keep {
			env = append(env, kv)
		}
	}
	return append(env, "OAS_AGENT_SESSION=1", // its shell commands can't pass for the person
		"ANTHROPIC_BASE_URL="+proxy.URL, "ANTHROPIC_AUTH_TOKEN="+proxy.Token, "OAS_MODEL_TOKEN="+proxy.Token)
}

// modelProxyLocked starts the model proxy once, for a bridge whose environment names a model endpoint and key
// (LITELLM_BASE_URL, LITELLM_API_KEY), and returns it, or nil when there is none. Call with turnMu held.
func (b *Bridge) modelProxyLocked() (*modelProxy, error) {
	if b.proxy != nil {
		return b.proxy, nil
	}
	base, key := os.Getenv("LITELLM_BASE_URL"), os.Getenv("LITELLM_API_KEY")
	if base == "" || key == "" {
		return nil, nil
	}
	p, err := startModelProxy(base, key)
	if err != nil {
		return nil, err
	}
	b.proxy = p
	return p, nil
}
