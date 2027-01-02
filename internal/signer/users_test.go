//go:build linux || darwin

package signer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Two users that needn't exist: the program runs as one, the agent as the other.
const programUser, agentUser = 61001, 61002

// TestAnotherUser has the kernel hold what the package promises: with the program running as a system user of its
// own, an agent's process has its work signed, and neither reads the key nor gets or approves what the program
// refuses it. It needs root, to run as two users: CI runs it with sudo on Linux and macOS.
func TestAnotherUser(t *testing.T) {
	switch os.Getenv("OAS_SIGNER_TEST") {
	case "program":
		programRole(t)
		return
	case "agent":
		agentRole(t)
		return
	}
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	dir, err := os.MkdirTemp("/tmp", "oas-signer")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	// Users the test makes up can reach neither the test binary nor the folders go test made, so they get copies.
	exe := filepath.Join(dir, "signer.test")
	copyFile(t, os.Args[0], exe)
	keys := filepath.Join(dir, "keys")
	sock := filepath.Join(dir, "run", "s")
	if err := errors.Join(os.Chmod(dir, 0o755), os.Mkdir(keys, 0o700), os.Mkdir(filepath.Dir(sock), 0o755)); err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(chownAll(keys, programUser), chownAll(filepath.Dir(sock), programUser)); err != nil {
		t.Fatal(err)
	}
	as := func(role string, uid uint32) *exec.Cmd {
		c := exec.Command(exe, "-test.run=^TestAnotherUser$", "-test.v")
		c.Dir = "/"
		c.Env = []string{"OAS_SIGNER_TEST=" + role, "OAS_SIGNER_KEYS=" + keys, "OAS_SIGNER_SOCK=" + sock, "PATH=/usr/bin:/bin", "HOME=/"}
		c.SysProcAttr = &syscall.SysProcAttr{Credential: &syscall.Credential{Uid: uid, Gid: uid}}
		c.Stderr = os.Stderr
		return c
	}
	program := as("program", programUser)
	program.Stdout = os.Stderr
	if err := program.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { program.Process.Kill(); program.Wait() })
	owner, ctx := Dial(sock), t.Context()
	var ws []Waiting
	for range 100 {
		if ws, err = owner.Waiting(ctx); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("the program doesn't answer: %v", err)
	}
	if len(ws) != 0 {
		t.Fatalf("something waits already: %+v", ws)
	}
	run := func(step string) {
		t.Helper()
		c := as("agent", agentUser)
		c.Env = append(c.Env, "OAS_SIGNER_STEP="+step)
		out, err := c.Output()
		t.Logf("%s:\n%s", step, out)
		if err != nil || !strings.Contains(string(out), "agent: done") {
			t.Fatalf("the agent's side: %v", err)
		}
	}
	run("give")
	hs, err := owner.Agents(ctx)
	if err != nil || len(hs) != 1 || hs[0].UID != agentUser || hs[0].Identity != alice || len(hs[0].Keys.Keys) != 1 {
		t.Fatalf("agents: %+v, %v", hs, err)
	}
	run("refused")
	if ws, err = owner.Waiting(ctx); err != nil || len(ws) != 2 || ws[0].Kind != "member.leave" || ws[0].OK {
		t.Fatalf("waiting: %+v, %v", ws, err)
	}
	// Root isn't the agent's user, so it has no signatures of its own either.
	e := entry(`{"oas":"msg.post"}`)
	e.Key = hs[0].Keys.Keys[0]
	refused(t, second(owner.Sign(ctx, e)))
	if err := owner.Approve(ctx, ws[0].ID); err != nil {
		t.Fatal(err)
	}
	run("approved")
	if _, err := owner.Rotate(ctx, alice, agentUser); err != nil {
		t.Fatal(err)
	}
	run("rotated")
}

func programRole(t *testing.T) {
	if os.Getuid() != programUser {
		t.Fatalf("runs as %d", os.Getuid())
	}
	l, err := Listen(os.Getenv("OAS_SIGNER_SOCK"))
	if err != nil {
		t.Fatal(err)
	}
	t.Fatal(New(os.Getenv("OAS_SIGNER_KEYS")).Serve(context.Background(), l))
}

func agentRole(t *testing.T) {
	if os.Getuid() != agentUser {
		t.Fatalf("runs as %d", os.Getuid())
	}
	keys, sock := os.Getenv("OAS_SIGNER_KEYS"), os.Getenv("OAS_SIGNER_SOCK")
	c, ctx := Dial(sock), t.Context()
	if os.Getenv("OAS_SIGNER_STEP") == "give" {
		if err := c.Add(ctx, alice, proto.NewKey()); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{keys, filepath.Join(keys, strconv.Itoa(agentUser), swarmA, "alice")} {
		if _, err := os.Open(path); !errors.Is(err, fs.ErrPermission) {
			t.Errorf("the agent opens %s: %v", path, err)
		}
	}
	if err := os.Remove(sock); !errors.Is(err, fs.ErrPermission) {
		t.Errorf("the agent removes the program's socket: %v", err)
	}
	held, err := c.Keys(ctx, alice)
	if err != nil || len(held.Keys) == 0 {
		t.Fatalf("the program holds %+v, %v", held, err)
	}
	entry := func(action string) Entry {
		e := entry(action)
		e.Key = held.Keys[0]
		return e
	}
	if _, err := c.Sign(ctx, entry(`{"oas":"msg.post"}`)); err != nil {
		t.Errorf("the agent's work isn't signed: %v", err)
	}
	leave := entry(`{"oas":"member.leave"}`)
	switch os.Getenv("OAS_SIGNER_STEP") {
	case "refused":
		r := refused(t, second(c.Sign(ctx, leave)))
		refused(t, c.Approve(ctx, r.ID))
		refused(t, second(c.Waiting(ctx)))
		refused(t, second(c.Rotate(ctx, alice, agentUser)))
		refused(t, second(c.Sign(ctx, entry(`{"oas":"member.key_rotate","key":"`+didOf(proto.NewKey())+`"}`))))
		refused(t, second(c.Sign(ctx, leave)))
		refused(t, second(c.Sign(ctx, entry(`{"oas":"log.sell"}`))))
	case "approved":
		other := leave
		other.Action = json.RawMessage(`{"oas":"member.leave","more":1}`)
		refused(t, second(c.Sign(ctx, other)))
		if _, err := c.Sign(ctx, leave); err != nil {
			t.Errorf("what the owner approved isn't signed: %v", err)
		}
		refused(t, second(c.Sign(ctx, leave)))
	case "rotated":
		if len(held.Keys) != 2 || held.RotateTo == "" {
			t.Fatalf("the program holds %+v", held)
		}
		if _, err := c.Sign(ctx, entry(`{"oas":"member.key_rotate","key":"`+held.RotateTo+`"}`)); err != nil {
			t.Errorf("the rotation isn't signed: %v", err)
		}
	}
	if !t.Failed() {
		fmt.Println("agent: done")
	}
}

func copyFile(t *testing.T, from, to string) {
	t.Helper()
	in, err := os.Open(from)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_EXCL, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	_, err = io.Copy(out, in)
	if err := errors.Join(err, out.Close()); err != nil {
		t.Fatal(err)
	}
}

func chownAll(dir string, uid int) error {
	return filepath.WalkDir(dir, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chown(path, uid, uid)
	})
}
