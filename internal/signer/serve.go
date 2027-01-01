package signer

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// maxRequest bounds a request's body: a message's text, its action and its recipients.
const maxRequest = 1 << 20

type uidKey struct{}

// Listen opens the program's socket at path. Every user may connect; the program goes by who it is that did.
func Listen(path string) (net.Listener, error) {
	if c, err := net.DialTimeout("unix", path, time.Second); err == nil {
		c.Close()
		return nil, fmt.Errorf("a program already answers at %s", path)
	}
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s is there and isn't a socket", path)
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0o666); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// Serve answers on l until ctx ends. The kernel says which user each connection is from; one it can't say that of gets
// no answer.
func (p *Program) Serve(ctx context.Context, l net.Listener) error {
	srv := &http.Server{
		Handler: p.handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 30 * time.Second, IdleTimeout: 2 * time.Minute,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			uid, err := peerUID(c)
			if err != nil {
				return ctx
			}
			return context.WithValue(ctx, uidKey{}, uid)
		},
	}
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	defer stop()
	if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

type authRequest struct {
	Identity
	Method string `json:"method"`
	Path   string `json:"path"`
}

type exitRequest struct {
	Agent     string             `json:"agent"`
	Statement exitcert.Statement `json:"statement"`
}

type approval struct {
	ID string `json:"id"`
}

func (p *Program) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("POST /sign", anyone(func(e Entry, uid int) (any, error) { return p.Sign(e, uid) }))
	mux.HandleFunc("POST /exit", anyone(func(x exitRequest, uid int) (any, error) {
		return p.SignExit(x.Agent, x.Statement, uid)
	}))
	mux.HandleFunc("POST /auth", anyone(func(a authRequest, uid int) (any, error) {
		return p.Auth(a.Identity, a.Method, a.Path, uid)
	}))
	mux.HandleFunc("POST /key", anyone(func(id Identity, uid int) (any, error) { return p.Key(id, uid) }))
	mux.HandleFunc("POST /waiting", owner(func(struct{}) (any, error) { return p.Waiting(), nil }))
	mux.HandleFunc("POST /approve", owner(func(a approval) (any, error) { return struct{}{}, p.Approve(a.ID) }))
	return mux
}

// anyone answers every user the kernel names; f decides what that user may have.
func anyone[In any](f func(In, int) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		uid, ok := r.Context().Value(uidKey{}).(int)
		if !ok {
			answer(w, nil, &Refused{Why: "the system doesn't say which user asks"})
			return
		}
		var in In
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequest)).Decode(&in); err != nil {
			answer(w, nil, &Refused{Why: "the request doesn't read: " + err.Error()})
			return
		}
		out, err := f(in, uid)
		answer(w, out, err)
	}
}

// owner answers root alone: what the owner at the machine has and an agent running as its person doesn't.
func owner[In any](f func(In) (any, error)) http.HandlerFunc {
	return anyone(func(in In, uid int) (any, error) {
		if uid != 0 {
			return nil, &Refused{Why: "only the machine's administrator approves: use sudo"}
		}
		return f(in)
	})
}

func answer(w http.ResponseWriter, out any, err error) {
	w.Header().Set("Content-Type", "application/json")
	if err != nil {
		r := &Refused{}
		if !errors.As(err, &r) {
			r = &Refused{Why: err.Error()}
		}
		w.WriteHeader(http.StatusForbidden)
		out = r
	}
	_ = json.NewEncoder(w).Encode(out)
}

// Client asks the program behind a socket.
type Client struct{ http *http.Client }

// Dial is a client of the program at path. It connects when it is first used.
func Dial(path string) *Client {
	return &Client{http: &http.Client{Timeout: 30 * time.Second, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", path)
		},
	}}}
}

func (c *Client) call(ctx context.Context, what string, in, out any) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://signer/"+what, bytes.NewReader(body))
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 32*maxRequest))
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		r := &Refused{}
		if json.Unmarshal(raw, r) != nil || r.Why == "" {
			return fmt.Errorf("the signing program answered %s", resp.Status)
		}
		return r
	}
	return json.Unmarshal(raw, out)
}

// Sign has e signed; a refusal is a *Refused.
func (c *Client) Sign(ctx context.Context, e Entry) (m proto.Message, err error) {
	err = c.call(ctx, "sign", e, &m)
	return m, err
}

// SignExit has agent's exit.sign of x signed.
func (c *Client) SignExit(ctx context.Context, agent string, x exitcert.Statement) (m proto.Message, err error) {
	err = c.call(ctx, "exit", exitRequest{agent, x}, &m)
	return m, err
}

// Auth is the OAS-Auth header of a request by id.
func (c *Client) Auth(ctx context.Context, id Identity, method, path string) (h string, err error) {
	err = c.call(ctx, "auth", authRequest{id, method, path}, &h)
	return h, err
}

// Key is the did:key the program signs with for id.
func (c *Client) Key(ctx context.Context, id Identity) (did string, err error) {
	err = c.call(ctx, "key", id, &did)
	return did, err
}

// Waiting lists the entries that wait for the owner.
func (c *Client) Waiting(ctx context.Context) (ws []Waiting, err error) {
	err = c.call(ctx, "waiting", struct{}{}, &ws)
	return ws, err
}

// Approve approves the entry with this full id.
func (c *Client) Approve(ctx context.Context, id string) error {
	return c.call(ctx, "approve", approval{id}, &struct{}{})
}
