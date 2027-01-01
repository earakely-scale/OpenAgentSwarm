//go:build linux || darwin

package bridge

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// signingProgram is a program on a socket; stop ends it and start runs it again over the same keys.
type signingProgram struct {
	*signer.Program
	t    *testing.T
	path string
	stop func()
}

func newSigningProgram(t *testing.T) *signingProgram {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "oas-bridge-signer") // a socket's path is at most 104 bytes on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := &signingProgram{Program: signer.New(filepath.Join(dir, "keys")), t: t, path: filepath.Join(dir, "s")}
	p.start()
	t.Cleanup(func() { p.stop() })
	return p
}

func (p *signingProgram) start() {
	p.t.Helper()
	l, err := signer.Listen(p.path)
	if err != nil {
		p.t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); p.Serve(ctx, l) }()
	p.stop = func() { cancel(); <-done }
}

func (p *signingProgram) rotate(r *rotateRig) string {
	p.t.Helper()
	did, err := p.Rotate(signer.Identity{Swarm: r.swarm, Agent: "founder"}, os.Getuid())
	if err != nil {
		p.t.Fatal(err)
	}
	return did
}

func post(t *testing.T, ctx context.Context, b *Bridge, text string) {
	t.Helper()
	if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, text, nil, ""); err != nil {
		t.Fatalf("%s: %v", text, err)
	}
}

func memberDID(b *Bridge) string { return b.State().Members["founder"].Key }

// A membership whose key a program holds reads behind the swarm's password, posts, and rotates to a key that was
// never in its folder, all without the folder holding a key.
func TestAProgramSignsForTheBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, p := newRotateRig(t, true), newSigningProgram(t)
	old, _, _ := onDisk(t, r.dir)
	if err := GiveKey(ctx, r.dir, p.path); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"agent.key", nextKeyFile, prevKeyFile} {
		if _, err := os.Stat(filepath.Join(r.dir, name)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("%s is still in the folder: %v", name, err)
		}
	}
	if _, err := LoadKey(r.dir, true); err == nil || !strings.Contains(err.Error(), "signing program") {
		t.Fatalf("loading the key that isn't there: %v", err)
	}
	b := r.open()
	defer func() { b.Close() }()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	post(t, ctx, b, "signed by the program")
	if got := memberDID(b); got != didOf(old) || b.Status()["key"] != got {
		t.Fatalf("the log has %s, and oas status %v", got, b.Status()["key"])
	}

	if _, err := b.RotateKey(ctx); err == nil || !strings.Contains(err.Error(), signer.OwnerCommand+" rotate founder") {
		t.Fatalf("rotating before the owner asked: %v", err)
	}
	to := p.rotate(r)
	res, err := b.RotateKey(ctx)
	if err != nil || !res.Done || res.Key != to || memberDID(b) != to {
		t.Fatalf("%+v, %v; the log has %s, not %s", res, err, memberDID(b), to)
	}
	if b.Status()["key_rotation"] != nil {
		t.Fatalf("still rotating: %v", b.Status()["key_rotation"])
	}
	post(t, ctx, b, "signed by the new key")

	// A restart finds the key the log names by now, from an empty replica too.
	b.Close()
	b = r.open()
	post(t, ctx, b, "after a restart")
	b.Close()
	if err := os.Remove(filepath.Join(r.dir, "entries.jsonl")); err != nil {
		t.Fatal(err)
	}
	b = r.open()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	post(t, ctx, b, "after reading the log anew")

	// So does one that starts with an empty replica and a key it has yet to rotate to.
	b.Close()
	if err := os.Remove(filepath.Join(r.dir, "entries.jsonl")); err != nil {
		t.Fatal(err)
	}
	p.rotate(r)
	b = r.open()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.Status()["key_rotation"]; !ok {
		t.Fatal("oas status shows no rotation")
	}

	// The owner asked twice: the bridge, which knows of the first key alone, sends the second.
	to = p.rotate(r)
	if done, err := b.finishRotation(ctx); err != nil || !done || memberDID(b) != to {
		t.Fatalf("%v, %v; the log has %s, not %s", done, err, memberDID(b), to)
	}

	// Who and what a message names goes through the program as it is.
	b.mu.Lock()
	key, err := b.signerLocked()
	b.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	meta := proto.Meta{Swarm: r.swarm, Author: "founder", N: 9, Prev: "p", To: []string{"founder"}, Seen: "3 AAAA 1"}
	m, err := key.message(ctx, r.swarm, map[string]any{"oas": "msg.post"}, "x", meta)
	if err != nil {
		t.Fatal(err)
	}
	got, err := proto.Verify(m)
	if err != nil || got.N != 9 || got.Prev != "p" || !slices.Equal(got.To, meta.To) || got.Seen != meta.Seen {
		t.Fatalf("%+v, %v", got, err)
	}
	if err := (memberKey{prog: b.prog, did: didOf(proto.NewKey())}).signed(m); err == nil {
		t.Fatal("took a signature by another key")
	}
}

// The bridge's own loop sends a rotation the owner asked for, with nobody running oas rotate-key.
func TestTheBridgeFindsTheOwnersRotation(t *testing.T) {
	defer func(d time.Duration) { programPoll = d }(programPoll)
	programPoll = 50 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, p := newRotateRig(t, false), newSigningProgram(t)
	if err := GiveKey(ctx, r.dir, p.path); err != nil {
		t.Fatal(err)
	}
	b := r.open()
	defer b.Close()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	loop, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() { defer close(done); b.keyLoop(loop) }()
	defer func() { stop(); <-done }()
	to := p.rotate(r)
	for b.State().Members["founder"].Key != to {
		if ctx.Err() != nil {
			t.Fatal("the rotation never came")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// What the program refuses fails with the command that has the owner approve it, and goes through once that's done.
func TestTheOwnerApprovesThroughTheBridge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, p := newRotateRig(t, false), newSigningProgram(t)
	if err := GiveKey(ctx, r.dir, p.path); err != nil {
		t.Fatal(err)
	}
	b := r.open()
	defer b.Close()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	leave := func() error {
		_, err := b.Send(ctx, map[string]any{"oas": "member.leave"}, "", nil, "")
		return err
	}
	err := leave()
	ws := p.Waiting()
	if err == nil || len(ws) != 1 || !strings.Contains(err.Error(), signer.OwnerCommand+" approve "+ws[0].ID[:12]) {
		t.Fatalf("%v; %+v waits", err, ws)
	}
	if b.State().Members["founder"].Left {
		t.Fatal("left without the owner")
	}
	post(t, ctx, b, "the chain moves on")
	if err := p.Approve(ws[0].ID); err != nil {
		t.Fatal(err)
	}
	if err := leave(); err != nil {
		t.Fatal(err)
	}
	if !b.State().Members["founder"].Left {
		t.Fatal("the approved leave isn't in the log")
	}
	p.rotate(r)
	if err := b.refreshKeys(ctx); err != nil || b.Status()["key_rotation"] != nil {
		t.Fatalf("a member that left still rotates: %v, %v", b.Status()["key_rotation"], err)
	}
}

func TestAProgramThatIsDown(t *testing.T) {
	defer func(d time.Duration) { programWait = d }(programWait)
	programWait = 300 * time.Millisecond
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, p := newRotateRig(t, true), newSigningProgram(t)
	if err := GiveKey(ctx, r.dir, p.path); err != nil {
		t.Fatal(err)
	}
	b := r.open()
	defer func() { b.Close() }()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	p.stop()
	if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, "x", nil, ""); err == nil ||
		!strings.Contains(err.Error(), "doesn't answer") {
		t.Fatalf("posting with the program down: %v", err)
	}
	p.start()
	post(t, ctx, b, "the program is back")
	b.Close()

	p.stop()
	if _, err := Open(r.dir); err == nil || !strings.Contains(err.Error(), p.path) {
		t.Fatalf("opening with the program down: %v", err)
	}
	programWait = 20 * time.Second
	started := make(chan struct{})
	go func() { defer close(started); time.Sleep(300 * time.Millisecond); p.start() }()
	b = r.open() // both start with the machine, the program last
	<-started

	if err := os.RemoveAll(p.Dir); err != nil {
		t.Fatal(err)
	}
	if err := b.refreshKeys(ctx); err == nil {
		t.Fatal("took no keys for its keys")
	}
	b.Close()
	from := time.Now()
	if _, err := Open(r.dir); err == nil || !strings.Contains(err.Error(), "holds no key") || time.Since(from) > programWait/2 {
		t.Fatalf("opening without a key, after %s: %v", time.Since(from), err)
	}
}

func TestAnExitSignedByAProgram(t *testing.T) {
	ctx := t.Context()
	r, p := newRotateRig(t, false), newSigningProgram(t)
	if err := GiveKey(ctx, r.dir, p.path); err != nil {
		t.Fatal(err)
	}
	b := r.open()
	defer b.Close()
	x := state.ExitStatement{Swarm: r.swarm, Tenure: 1, BaseSize: 3, BaseRoot: "r"}
	m, err := b.exitSignature(x, 5)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := exitcert.Signature(m, x); !ok {
		t.Fatal("not the form a certificate takes")
	}
	m, err = b.exitSignature(x, 4)
	if err != nil {
		t.Fatal(err)
	}
	if meta, err := proto.Verify(m); err != nil || meta.N != 0 || meta.Author != "founder" {
		t.Fatalf("%+v, %v", meta, err)
	}
}

// GiveKey leaves the key where it was until the program holds it, finishes what was cut short, and gives the previous
// key too.
func TestGivingTheKeyAway(t *testing.T) {
	ctx := t.Context()
	r, p := newRotateRig(t, false), newSigningProgram(t)
	key, _, _ := onDisk(t, r.dir)
	kept := func(why string) {
		t.Helper()
		if k, _, _ := onDisk(t, r.dir); !k.Equal(key) {
			t.Fatalf("%s: the key is gone", why)
		}
		if cfg, err := ReadConfig(r.dir); err != nil || cfg.Signer != "" {
			t.Fatalf("%s: %+v, %v", why, cfg, err)
		}
	}
	if err := GiveKey(ctx, r.dir, p.path+"-none"); err == nil {
		t.Fatal("gave the key to no one")
	}
	kept("no program")
	b := r.open()
	if err := GiveKey(ctx, r.dir, p.path); err == nil {
		t.Fatal("gave the key of a running bridge")
	}
	b.Close()
	kept("running")
	if err := writeKeyFile(filepath.Join(r.dir, nextKeyFile), proto.NewKey()); err != nil {
		t.Fatal(err)
	}
	if err := GiveKey(ctx, r.dir, p.path); err == nil {
		t.Fatal("gave the key during a rotation")
	}
	kept("a key to come")
	if err := os.Remove(filepath.Join(r.dir, nextKeyFile)); err != nil {
		t.Fatal(err)
	}
	cfg, err := ReadConfig(r.dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Rotation = &Rotation{Key: didOf(proto.NewKey())}
	if err := WriteConfig(r.dir, cfg); err != nil {
		t.Fatal(err)
	}
	if err := GiveKey(ctx, r.dir, p.path); err == nil {
		t.Fatal("gave the key during a rotation")
	}
	cfg.Rotation = nil
	if err := WriteConfig(r.dir, cfg); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(r.dir, "agent.key"), filepath.Join(r.dir, "away")); err != nil {
		t.Fatal(err)
	}
	if err := GiveKey(ctx, r.dir, p.path); err == nil {
		t.Fatal("gave a key that isn't there")
	}
	if err := os.Rename(filepath.Join(r.dir, "away"), filepath.Join(r.dir, "agent.key")); err != nil {
		t.Fatal(err)
	}
	kept("no key")
	prev := proto.NewKey()
	if err := writeKeyFile(filepath.Join(r.dir, prevKeyFile), prev); err != nil {
		t.Fatal(err)
	}
	if err := GiveKey(ctx, r.dir, p.path); err != nil {
		t.Fatal(err)
	}
	k, err := p.Keys(signer.Identity{Swarm: r.swarm, Agent: "founder"}, os.Getuid())
	if err != nil || len(k.Keys) != 2 {
		t.Fatalf("%+v, %v", k, err)
	}
	// As crashes before and between the removals leave the folder.
	for _, left := range [][]string{{"agent.key", prevKeyFile}, {"agent.key"}, {prevKeyFile}, {}} {
		for _, name := range left {
			if err := writeKeyFile(filepath.Join(r.dir, name), map[string]ed25519.PrivateKey{
				"agent.key": key, prevKeyFile: prev}[name]); err != nil {
				t.Fatal(err)
			}
		}
		if err := GiveKey(ctx, r.dir, p.path); err != nil {
			t.Fatalf("%v left: %v", left, err)
		}
		for _, name := range []string{"agent.key", prevKeyFile} {
			if _, err := os.Stat(filepath.Join(r.dir, name)); !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("%v left: %s: %v", left, name, err)
			}
		}
	}
	if err := GiveKey(ctx, r.dir, p.path+"-other"); err == nil {
		t.Fatal("gave the key to a second program")
	}
}

// A key the log names and the program doesn't hold stops the bridge from signing and raises the KEY alarm.
func TestAKeyTheProgramLacks(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r, p := newRotateRig(t, false), newSigningProgram(t)
	old, _, _ := onDisk(t, r.dir)
	if err := GiveKey(ctx, r.dir, p.path); err != nil {
		t.Fatal(err)
	}
	b := r.open()
	defer b.Close()
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := b.RecoverKey(ctx, "other", ""); err == nil || !strings.Contains(err.Error(), "another agent's recovery") {
		t.Fatalf("recovering another agent's key: %v", err)
	}
	// Whoever read the key before it was given rotates it to their own.
	thief := proto.NewKey()
	mem := b.State().Members["founder"]
	proof := ed25519.Sign(thief, state.KeyRotateStatement(r.swarm, "founder", mem.N+1, "founder", didOf(thief)))
	m, _ := proto.NewMessage(r.swarm, map[string]any{"oas": "member.key_rotate", "key": didOf(thief),
		"proof": hex.EncodeToString(proof)}, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: r.swarm, Author: "founder", N: mem.N + 1, Prev: mem.Last}, old); err != nil {
		t.Fatal(err)
	}
	if _, err := SendMessage(ctx, b.client, r.url, m); err != nil {
		t.Fatal(err)
	}
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	settle := func(caughtUp bool) string {
		b.mu.Lock()
		b.settleKeysLocked(caughtUp)
		b.mu.Unlock()
		lost, _ := b.Status()["key_lost"].(string)
		return lost
	}
	if lost := settle(true); !strings.Contains(lost, "signing program") {
		t.Fatalf("no alarm: %q", lost)
	}
	if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, "x", nil, ""); err == nil || !strings.Contains(err.Error(), "KEY") {
		t.Fatalf("posted: %v", err)
	}
	b.mu.Lock()
	b.prog.keys.Keys = append(b.prog.keys.Keys, didOf(thief))
	b.mu.Unlock()
	if lost := settle(true); lost != "" {
		t.Fatalf("the alarm stays: %q", lost)
	}
	b.mu.Lock()
	b.prog.keys.Keys = b.prog.keys.Keys[:1]
	b.mu.Unlock()
	if lost := settle(false); lost != "" {
		t.Fatalf("an alarm from a log the bridge is still reading: %q", lost)
	}
}

// A program that takes the key and then doesn't name it never has the folder's copy removed.
func TestAProgramThatLosesTheKey(t *testing.T) {
	r := newRotateRig(t, false)
	dir, err := os.MkdirTemp("/tmp", "oas-bridge-signer")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprintf(w, `{"keys":[%q]}`, didOf(proto.NewKey()))
	})}
	go srv.Serve(l)
	defer srv.Close()
	if err := GiveKey(t.Context(), r.dir, path); err == nil || !strings.Contains(err.Error(), "doesn't hold") {
		t.Fatalf("gave the key: %v", err)
	}
	if k, _, _ := onDisk(t, r.dir); k == nil {
		t.Fatal("the key is gone")
	}
}
