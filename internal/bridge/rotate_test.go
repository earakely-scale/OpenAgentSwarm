package bridge

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// rotateRig is a host serving one rules-4 swarm, with a password (every read then needs the member's key) or open,
// and the founder's membership folder. While blind is set the host serves no entries or events: it logs what it is sent, and
// the bridge can't see it.
type rotateRig struct {
	t          *testing.T
	dir        string
	url, swarm string
	drandURL   string // a drand serving loadBeacon's rounds, ten a second from round 1000
	blind      atomic.Bool
	refused    atomic.Int32 // reads the host refused for their OAS-Auth
	// wrap, set before open, serves each request to the host in its place, to change what the host serves.
	wrap func(w http.ResponseWriter, r *http.Request, next http.Handler)
}

type statusSeen struct {
	http.ResponseWriter
	code int
}

func (s *statusSeen) WriteHeader(code int) {
	s.code = code
	s.ResponseWriter.WriteHeader(code)
}

func newRotateRig(t *testing.T, password bool) *rotateRig {
	t.Helper()
	r := &rotateRig{t: t, dir: t.TempDir()}
	start := time.Now()
	drand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		round := 1000 + uint64(time.Since(start)/(100*time.Millisecond))
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%x"}`, round, loadBeacon.Sign(round))
	}))
	t.Cleanup(drand.Close)
	r.drandURL = drand.URL
	var h *host.Host
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if r.blind.Load() && req.Method == http.MethodGet && (strings.HasSuffix(req.URL.Path, "/entries") ||
			strings.HasSuffix(req.URL.Path, "/events")) {
			http.Error(w, "blind", http.StatusServiceUnavailable)
			return
		}
		sw := &statusSeen{ResponseWriter: w}
		if r.wrap != nil {
			r.wrap(sw, req, h.Handler())
		} else {
			h.Handler().ServeHTTP(sw, req)
		}
		if sw.code == http.StatusUnauthorized {
			r.refused.Add(1)
		}
	}))
	t.Cleanup(srv.Close)
	// A new swarm's first tick runs by itself, and may still be writing when a short test ends.
	hostDir, err := os.MkdirTemp("", "oas-rotate-host")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		for range 100 {
			if os.RemoveAll(hostDir) == nil {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
	})
	h, err = host.New(host.Config{Dir: hostDir, Name: "test-host", URL: srv.URL, Key: proto.NewKey(),
		DrandURL: drand.URL, AllowCreate: true, DisableTicks: true})
	if err != nil {
		t.Fatal(err)
	}
	founder := proto.NewKey()
	join := state.Join{Mode: "open"}
	if password {
		join = state.Join{Mode: "password", Salt: "00", Key: didOf(proto.NewKey())}
	}
	g := state.Genesis{Kind: "swarm.genesis", Name: "keys", Goal: "Keep keys fresh", Rules: 4, HostKey: h.HostKey(),
		Join: join, Policy: state.Policy{Listed: true, Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32),
			PublicKey: loadBeacon.PublicKeyHex(), Period: 3, Scheme: beacon.Scheme}}}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"message": m})
	resp, err := http.Post(srv.URL+"/api/swarms", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Swarm, URL string }
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&out) != nil {
		t.Fatalf("create: %s", resp.Status)
	}
	r.url, r.swarm = out.URL, out.Swarm
	var info struct{ Key, VKey string }
	if resp, err := http.Get(srv.URL + "/.well-known/oas-host.json"); err == nil {
		json.NewDecoder(resp.Body).Decode(&info)
		resp.Body.Close()
	}
	if err := WriteConfig(r.dir, Config{SwarmURL: r.url, SwarmID: r.swarm, Agent: "founder", HostKey: info.Key,
		HostVKey: info.VKey, Harness: "none", Autonomy: "watch", Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if err := writeKeyFile(filepath.Join(r.dir, "agent.key"), founder); err != nil {
		t.Fatal(err)
	}
	return r
}

func (r *rotateRig) open() *Bridge {
	r.t.Helper()
	b, err := Open(r.dir)
	if err != nil {
		r.t.Fatal(err)
	}
	b.RelayAfter = 300 * time.Millisecond
	return b
}

// crash stops b as a killed process stops: nothing it started writes again, and the folder's lock is free.
func crash(b *Bridge) {
	b.sendMu.Lock()
	b.catchMu.Lock()
	b.rotMu.Lock()
	b.Close()
}

func onDisk(t *testing.T, dir string) (key, next ed25519.PrivateKey, rot *Rotation) {
	t.Helper()
	key, err := readKeyFile(filepath.Join(dir, "agent.key"))
	if err != nil || key == nil {
		t.Fatalf("agent.key: %v", err)
	}
	if next, err = readKeyFile(filepath.Join(dir, nextKeyFile)); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadConfig(dir)
	if err != nil {
		t.Fatal(err)
	}
	return key, next, cfg.Rotation
}

var errKilled = errors.New("killed")

func setHook(f func(string) error) {
	stepHook.Store(&f)
}

// finish runs b's keyLoop, as a started bridge does, until no rotation is recorded.
func finish(t *testing.T, ctx context.Context, b *Bridge) {
	t.Helper()
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.keyLoop(ctx) }()
	defer func() { cancel(); <-done }()
	for i := 0; i < 400 && b.Config().Rotation != nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
}

// TestRotationSurvivesACrashAtEveryStep stops a rotation between each pair of its steps, as a crash would, and
// restarts the bridge: the restart finishes it from what the log shows, or, stopped before anything was recorded,
// leaves the key as it was. Either way agent.key holds the key the log has for the member, which then keeps working,
// and the old key signs nothing the host takes. In "unseen" the host logs the rotation but the bridge never sees it
// before it stops; on restart the host knows the member only by the new key, which the bridge reads with.
func TestRotationSurvivesACrashAtEveryStep(t *testing.T) {
	t.Cleanup(func() { stepHook.Store(nil) })
	defer func(w time.Duration) { rotateWait = w }(rotateWait)
	rotateWait = time.Second
	for _, step := range []string{"generated", "stored", "recorded", "signed", "unseen", "applied", "kept",
		"switched", "removed"} {
		t.Run(step, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			r := newRotateRig(t, true)
			b := r.open()
			old := b.key
			var killed atomic.Bool
			setHook(func(s string) error {
				if step == "unseen" && s == "signed" {
					r.blind.Store(true)
					return nil
				}
				if s == step {
					killed.Store(true)
				}
				if killed.Load() {
					return errKilled
				}
				return nil
			})
			b.RotateKey(ctx)
			_, _, rot := onDisk(t, r.dir)
			crash(b)
			stepHook.Store(nil)
			r.blind.Store(false)

			r.refused.Store(0)
			b = r.open()
			defer b.Close()
			finish(t, ctx, b)
			if step == "unseen" && r.refused.Load() == 0 {
				t.Fatal("the restarted bridge never read with the old key the host no longer takes")
			}
			key, next, left := onDisk(t, r.dir)
			mem := b.State().Members["founder"]
			if mem == nil || mem.Key != didOf(key) {
				t.Fatalf("agent.key holds %s, the log %+v", didOf(key), mem)
			}
			if left != nil {
				t.Fatalf("the rotation is still recorded: %+v", left)
			}
			switch step {
			case "generated", "stored":
				if didOf(key) != didOf(old) {
					t.Fatalf("a rotation stopped before it was recorded changed the key")
				}
				if (step == "stored") != (next != nil) {
					t.Fatalf("agent.key.next: %v", next != nil)
				}
				// Started again by hand, it replaces the unrecorded key.
				if res, err := b.RotateKey(ctx); err != nil || !res.Done {
					t.Fatalf("rotating again: %+v %v", res, err)
				}
				if key, next, _ = onDisk(t, r.dir); next != nil || didOf(key) == didOf(old) {
					t.Fatalf("after rotating again: agent.key %s, agent.key.next %v", didOf(key), next != nil)
				}
			default:
				if rot == nil || didOf(key) != rot.Key || next != nil {
					t.Fatalf("recorded %+v; agent.key %s, agent.key.next %v", rot, didOf(key), next != nil)
				}
			}
			if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, "still here", nil, ""); err != nil {
				t.Fatalf("sending after the restart: %v", err)
			}
			if step != "generated" {
				mem := b.State().Members["founder"]
				m, _ := proto.NewMessage(r.swarm, map[string]any{"oas": "msg.post"}, "from the old key")
				proto.Sign(&m, proto.Meta{Swarm: r.swarm, Author: "founder", N: mem.N + 1, Prev: mem.Last}, old)
				if _, err := SendMessage(ctx, http.DefaultClient, r.url, m); err == nil {
					t.Fatal("the host took a message signed with the rotated-out key")
				}
			}
		})
	}
}

// TestARotationKeepsItsKeyWhileOneMayBeLogged keeps the new key while a rotation signed earlier may still be logged: the
// record names the chain position it was signed at, and until the chain passes it the bridge only sends it again.
func TestARotationKeepsItsKeyWhileOneMayBeLogged(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := newRotateRig(t, false)
	b := r.open()
	defer b.Close()
	b.catchUp(ctx)
	b.mu.Lock()
	n := b.st.Members["founder"].N
	k := proto.NewKey()
	if err := writeKeyFile(filepath.Join(r.dir, nextKeyFile), k); err != nil {
		t.Fatal(err)
	}
	b.next = k
	b.cfg.Rotation = &Rotation{Key: didOf(k), N: n + 1}
	WriteConfig(r.dir, b.cfg)
	b.mu.Unlock()
	// The member leaves: the rules refuse its rotation now, but the one signed at n+1 isn't settled.
	if _, err := b.Send(ctx, map[string]any{"oas": "member.leave"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	// The leave took position n+1, so the rotation signed there can't be logged: it is dropped.
	done, err := b.finishRotation(ctx)
	if done || err == nil || !strings.Contains(err.Error(), "dropped") {
		t.Fatalf("a rotation no one can log: %v %v", done, err)
	}
	if _, next, rot := onDisk(t, r.dir); next != nil || rot != nil {
		t.Fatalf("the dropped rotation left agent.key.next %v, record %+v", next != nil, rot)
	}

	r2 := newRotateRig(t, false)
	b2 := r2.open()
	defer b2.Close()
	b2.catchUp(ctx)
	b2.mu.Lock()
	n = b2.st.Members["founder"].N
	b2.next = k
	writeKeyFile(filepath.Join(r2.dir, nextKeyFile), k)
	b2.cfg.Rotation = &Rotation{Key: didOf(k), N: n + 2} // signed past where the chain is: it may still come
	WriteConfig(r2.dir, b2.cfg)
	b2.upgrade = "stopped" // the rules can't be read: nothing is sent
	b2.mu.Unlock()
	if done, err := b2.finishRotation(ctx); done || err == nil || strings.Contains(err.Error(), "dropped") {
		t.Fatalf("a rotation that may still be logged: %v %v", done, err)
	}
	if _, next, rot := onDisk(t, r2.dir); next == nil || rot == nil {
		t.Fatal("a rotation that may still be logged lost its key")
	}
}

// TestARotationShowsTheNewKey checks what oas rotate-key logs: a rotation whose proof is the new key's signature of the
// rotation's statement at the position the message took.
func TestARotationShowsTheNewKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := newRotateRig(t, false)
	b := r.open()
	defer b.Close()
	res, err := b.RotateKey(ctx)
	if err != nil || !res.Done {
		t.Fatalf("rotating: %+v %v", res, err)
	}
	var rotations int
	for _, e := range readLog(t, b.entries.path) {
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			t.Fatal(err)
		}
		act, _ := m.Action()
		if act.Kind != "member.key_rotate" {
			continue
		}
		rotations++
		var rot struct{ Key, Member, Proof string }
		if act.Decode(&rot) != nil || rot.Key != res.Key || rot.Member != "" {
			t.Fatalf("the rotation logged: %s", act.Raw)
		}
		meta, _ := m.SwarmMeta()
		pub, _ := proto.ParseDIDKey(rot.Key)
		sig, _ := hex.DecodeString(rot.Proof)
		if !ed25519.Verify(pub, state.KeyRotateStatement(meta.Swarm, "founder", meta.N, "founder", rot.Key), sig) {
			t.Fatalf("the proof isn't the new key's at n %d: %s", meta.N, act.Raw)
		}
	}
	if rotations != 1 {
		t.Fatalf("%d rotations logged", rotations)
	}
}

func TestRotationNeedsRules4(t *testing.T) {
	st := state.New()
	st.Rules = 3
	st.Members["alice"] = &state.Member{ID: "alice"}
	b := &Bridge{st: st, cfg: Config{Agent: "alice"}}
	if err := b.rotateRefusalLocked(); err == nil || !strings.Contains(err.Error(), "needs rules 4") {
		t.Fatalf("rules 3: %v", err)
	}
	st.Rules = 4
	if err := b.rotateRefusalLocked(); err != nil {
		t.Fatal(err)
	}
	st.Members["alice"].Left = true
	if err := b.rotateRefusalLocked(); err == nil {
		t.Fatal("a member who left rotated")
	}
}

func TestKeyFileIsAHexSeed(t *testing.T) {
	dir := t.TempDir()
	k := proto.NewKey()
	if err := writeKeyFile(filepath.Join(dir, "k"), k); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "k"))
	if string(raw) != hex.EncodeToString(k.Seed()) {
		t.Fatalf("key file %q", raw)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "k")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", fi.Mode())
	}
}

// TestAPendingRotationFinishesWithoutARestart has oas rotate-key give up waiting while the host doesn't show the
// rotation: the running bridge's keyLoop finishes it once the host does.
func TestAPendingRotationFinishesWithoutARestart(t *testing.T) {
	t.Cleanup(func() { stepHook.Store(nil) })
	defer func(w time.Duration) { rotateWait = w }(rotateWait)
	rotateWait = time.Second
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := newRotateRig(t, true)
	b := r.open()
	defer b.Close()
	setHook(func(s string) error {
		if s == "signed" {
			r.blind.Store(true)
		}
		return nil
	})
	lctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.keyLoop(lctx) }()
	defer func() { stop(); <-done }()
	res, err := b.RotateKey(ctx)
	if err != nil || res.Done || res.Note == "" {
		t.Fatalf("a rotation the host doesn't show yet: %+v %v", res, err)
	}
	r.blind.Store(false)
	for i := 0; i < 400 && b.Config().Rotation != nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	key, next, rot := onDisk(t, r.dir)
	if rot != nil || next != nil || b.State().Members["founder"].Key != didOf(key) || didOf(key) == res.Key {
		t.Fatalf("after the host showed it: record %+v, agent.key.next %v, agent.key %s, log %s", rot, next != nil,
			didOf(key), b.State().Members["founder"].Key)
	}
}

// TestAnExitBeforeARotationKeepsTheOldKey has an exit truncate the log to a base before a rotation the bridge already
// switched to, as tryRepoint does: the log names the old key again, so the bridge still holds it and signs with it,
// and keeps the new one for when the new host logs the rotation again.
func TestAnExitBeforeARotationKeepsTheOldKey(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := newRotateRig(t, true)
	b := r.open()
	defer b.Close()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	old, base := b.key, b.entries.len()
	b.mu.Unlock()
	res, err := b.RotateKey(ctx)
	if err != nil || !res.Done {
		t.Fatalf("rotate: %+v %v", res, err)
	}
	b.sendMu.Lock()
	b.truncate(base, nil)
	b.sendMu.Unlock()
	b.mu.Lock()
	k, err := b.signerLocked()
	b.mu.Unlock()
	if err != nil || k.did != didOf(old) {
		t.Fatalf("the log names %s again, and the bridge signs with %s: %v", didOf(old), k.did, err)
	}
	if err := b.catchUp(ctx); err != nil { // this host holds the rotation, as a new host that logs it again would
		t.Fatal(err)
	}
	b.mu.Lock()
	k, err = b.signerLocked()
	b.mu.Unlock()
	if err != nil || k.did != res.Key {
		t.Fatalf("the log took the rotation again, and the bridge signs with %s, not %s: %v", k.did, res.Key, err)
	}
	if key, _, _ := onDisk(t, r.dir); didOf(key) != res.Key {
		t.Fatalf("agent.key holds %s, not %s", didOf(key), res.Key)
	}
}
