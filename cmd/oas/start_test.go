package main

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// membershipFolder writes a membership folder a bridge can open, for a swarm no host serves.
func membershipFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if _, err := bridge.LoadKey(dir, true); err != nil {
		t.Fatal(err)
	}
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: "http://127.0.0.1:1/s/none", Agent: "amber",
		Harness: "none", Autonomy: "watch", Workspace: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	return dir
}

// serve runs b's socket API until the test ends.
func serve(t *testing.T, b *bridge.Bridge) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); b.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done; b.Close() })
}

// A bridge that holds the folder but doesn't answer yet, as one replaying a long log, is waited for: starting a
// second used to happen whenever the first took over 2 s to answer.
func TestStartBridgeWaitsForTheOneHoldingTheFolder(t *testing.T) {
	dir := membershipFolder(t)
	var spawns atomic.Int32
	defer func(f func(string) error) { spawnBridge = f }(spawnBridge)
	spawnBridge = func(string) error { spawns.Add(1); return nil }
	b, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	time.AfterFunc(4*time.Second, func() { serve(t, b) }) // its replay ends and it answers
	if err := startBridge(dir); err != nil {
		t.Fatal(err)
	}
	if n := spawns.Load(); n != 0 {
		t.Fatalf("started %d more bridges while one held the folder", n)
	}
}

// With no bridge on the folder, startBridge starts one and waits for it to answer.
func TestStartBridgeStartsOne(t *testing.T) {
	dir := membershipFolder(t)
	var spawns atomic.Int32
	defer func(f func(string) error) { spawnBridge = f }(spawnBridge)
	spawnBridge = func(dir string) error {
		spawns.Add(1)
		b, err := bridge.Open(dir)
		if err != nil {
			return err
		}
		serve(t, b)
		return nil
	}
	if err := startBridge(dir); err != nil {
		t.Fatal(err)
	}
	if err := startBridge(dir); err != nil {
		t.Fatal(err)
	}
	if n := spawns.Load(); n != 1 {
		t.Fatalf("started %d bridges, want 1", n)
	}
}
