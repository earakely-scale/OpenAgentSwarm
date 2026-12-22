package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

func TestDoctorOnAStoppedBridge(t *testing.T) {
	dir := t.TempDir()
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", SwarmURL: "http://127.0.0.1:1/s/kit",
		Harness: "codex-that-isnt-installed"}); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, c := range doctor(dir) {
		got[c.Name] = c.Status
	}
	if got["bridge"] != "fail" || got["host"] != "fail" || got["harness"] != "ok" {
		t.Fatalf("a stopped bridge on an unreachable host: %v", got)
	}
	os.Remove(filepath.Join(dir, "config.json"))
	if cs := doctor(dir); len(cs) != 1 || cs[0].Status != "fail" {
		t.Fatalf("a folder without its config: %+v", cs)
	}
}

func TestAlarmSeverity(t *testing.T) {
	for alarm, want := range map[string]string{
		"FORK: the host signed size 3 with another root":         "fail",
		"CENSORED: the host left out alice's msg.post":           "fail",
		"UPGRADE: entry 9: this swarm runs newer rules":          "fail",
		"KEY: the swarm holds key did:key:z6Mk… for amber":       "fail",
		"STANDBY s keeps no copy of this swarm":                  "warn",
		"UNWITNESSED: the host has published checkpoints past 3": "warn",
		"EXIT: this membership now follows s":                    "ok",
		// Members reporting each other, fraud among the kinds, is the members' early warning, not a finding on the host.
		"REPORTS: 4 members were reported in the last 24 hours, more than the 3 that raise this (3, or a tenth of the " +
			"7 members active in the last 7 days): the swarm may not be governing itself. Read the reports in your " +
			"inbox and the entries they name": "warn",
		// A relay's refusal the alarm quotes doesn't make it a finding against the host.
		`HANDOFF: the log froze for s, and relay r answers this bridge but refuses its posts: it refused the last 3 ` +
			`with "401 Unauthorized the proof checkpoint doesn't verify \"under\" the host key" and took none since`: "warn",
		`RELAY r served entry 9 with a receipt that doesn't verify`: "fail",
		// The bench needing its people is for them to fix, whatever a juror's name says.
		`JURORS: absent: "fork-fraud" (2 cases in a row closed without its vote). The people must seat jurors, or ` +
			"replace the absent, by a juror.seat their persons sign": "warn",
		"SANDBOX: a sandboxed run's processes outlived every attempt to end them (a process of a check or prepare " +
			"step that started at 10:00:00 still ran after 1m0s of stopping and killing), so this bridge starts no " +
			"check, push or signed-in turn until it restarts: run oas stop, then oas start": "fail",
	} {
		if got := alarmSeverity(alarm); got != want {
			t.Errorf("%q: %s, want %s", alarm, got, want)
		}
	}
}

// TestDoctorReadsTheRunningBridge checks the checks that need a running bridge: an agent that can't vote before its
// person has, a goal awaiting acknowledgement, a failing harness, a key rotation not in the log yet, and alarms that
// resolved not counting as open.
func TestDoctorReadsTheRunningBridge(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", SwarmURL: "http://127.0.0.1:1/s/kit",
		Harness: "claude-code", Autonomy: "work"}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"entries": 40, "voter": true, "first_vote_done": false,
			"open_proposals": 1, "goal_pending": 3, "harness_failing": "the last 3 turns of claude-code failed",
			"key_rotation": map[string]any{"key": "did:key:z6Mknew"},
			"relay": map[string]any{"name": "relay-1", "url": "http://relay.example", "waiting": 0,
				"membership_proof": -1, "mailbox": map[string]any{"witnessed": 3, "waiting": 2,
					"waiting_since": "2026-11-30T12:00:00Z", "witnesses": []map[string]any{{"name": "w0",
						"state": "unknown", "follows": false}}}},
			"alarms": []string{"2026-11-30T12:00:00Z UNWITNESSED: no cosignature"}, "open_alarms": []string{}})
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	got := map[string]check{}
	for _, c := range doctor(dir) {
		got[c.Name] = c
	}
	for name, want := range map[string]string{"votes": "warn", "goal": "warn", "harness": "fail", "alarms": "ok",
		"key": "warn", "relay": "warn", "mailbox": "warn"} {
		if got[name].Status != want {
			t.Errorf("%s: %+v, want %s", name, got[name], want)
		}
	}
	if !strings.Contains(got["votes"].Detail, "1 proposal(s) are open") {
		t.Errorf("votes: %+v", got["votes"])
	}
	if mb := got["mailbox"]; !strings.Contains(mb.Detail, "2 entries wait for its witnesses") ||
		!strings.Contains(mb.Detail, "w0 doesn't know its log and doesn't read the relay's list") ||
		!strings.Contains(mb.Fix, "--log-list http://relay.example/witness/logs") {
		t.Errorf("mailbox: %+v", mb)
	}
}

// A bridge frozen on rules its oas doesn't apply fails the rules check with its own message and the fix.
func TestDoctorFailsABridgeOnOlderRules(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", SwarmURL: "http://127.0.0.1:1/s/kit",
		Harness: "none", Autonomy: "watch"}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	msg := "rules v4 unknown: state checked to entry 41 (the swarm moved to rules 4 there)"
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"entries": 60, "rules": 4, "rules_supported": 3,
			"frozen": map[string]any{"rules": 4, "state_checked_to": 41, "message": msg}})
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	for _, c := range doctor(dir) {
		if c.Name == "rules" {
			if c.Status != "fail" || c.Detail != msg || !strings.Contains(c.Fix, "upgrade oas") {
				t.Fatalf("rules: %+v", c)
			}
			return
		}
	}
	t.Fatal("doctor ran no rules check")
}

// A bridge whose state came from a witnessed snapshot says so in doctor until its history is verified.
func TestDoctorSaysTheStateIsFromASnapshot(t *testing.T) {
	dir, err := os.MkdirTemp("", "oas-d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", SwarmURL: "http://127.0.0.1:1/s/kit",
		Harness: "none", Autonomy: "watch"}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	msg := "state from a witnessed snapshot at entry 19900; history being verified (42%)"
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]any{"entries": 20000, "rules": 4, "rules_supported": 4,
			"fast_start": map[string]any{"entry": 19900, "percent": 42, "message": msg}})
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	for _, c := range doctor(dir) {
		if c.Name == "state" {
			if c.Status != "wait" || !strings.HasPrefix(c.Detail, msg) || !strings.Contains(c.Detail, "witnesses") {
				t.Fatalf("state: %+v", c)
			}
			return
		}
	}
	t.Fatal("doctor said nothing of the snapshot")
}

// A worker's Claude Code turns need the sandbox, which on Linux needs bubblewrap and socat and doesn't run on native
// Windows: doctor fails without it.
func TestDoctorWantsTheSandboxForHeadlessClaudeCode(t *testing.T) {
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "claude"), []byte("#!/bin/sh\n"), 0o755)
	t.Setenv("PATH", bin)
	work := bridge.Config{Harness: "claude-code", Autonomy: "work"}
	c := harnessCheck(work)
	if runtime.GOOS == "linux" {
		if c.Status != "fail" || !strings.Contains(c.Detail, "bwrap and socat") {
			t.Fatalf("no bubblewrap or socat on Linux: %+v", c)
		}
		for _, b := range []string{"bwrap", "socat"} {
			os.WriteFile(filepath.Join(bin, b), []byte("#!/bin/sh\n"), 0o755)
		}
		c = harnessCheck(work)
	}
	if c.Status != "ok" {
		t.Fatalf("with the sandbox's tools: %+v", c)
	}
	if c := harnessCheck(bridge.Config{Harness: "claude-code", Autonomy: "assist"}); c.Status != "ok" {
		t.Fatalf("an assist membership runs no headless turns: %+v", c)
	}
	goos = "windows"
	t.Cleanup(func() { goos = runtime.GOOS })
	if c := harnessCheck(work); c.Status != "fail" || !strings.Contains(c.Detail, "native Windows") || !strings.Contains(c.Fix, "WSL2") {
		t.Fatalf("Claude Code's sandbox doesn't run on native Windows: %+v", c)
	}
}

// TestDoctorSaysWhatTheSessionReaches checks the network line: what a headless turn's commands may reach, and a
// failure for domains the harness can't keep to, as in a config.json edited by hand.
func TestDoctorSaysWhatTheSessionReaches(t *testing.T) {
	for _, c := range []struct {
		cfg            bridge.Config
		status, detail string
	}{
		{bridge.Config{Harness: "claude-code", Autonomy: "work"}, "ok", "none for headless turns' commands"},
		{bridge.Config{Harness: "claude-code", Autonomy: "work", SandboxDomains: []string{"github.com",
			"release.lean-lang.org"}}, "ok", "headless turns' commands reach only github.com, release.lean-lang.org"},
		{bridge.Config{Harness: "codex", Autonomy: "work", SandboxDomains: []string{"github.com"}}, "fail",
			"sandbox_domains: Codex's sandbox allows all network or none"},
		{bridge.Config{Harness: "claude-code", Autonomy: "assist", SandboxDomains: []string{"github.com"}}, "", ""},
	} {
		dir := t.TempDir()
		c.cfg.Agent, c.cfg.SwarmURL = "amber", "http://127.0.0.1:1/s/kit"
		if err := bridge.WriteConfig(dir, c.cfg); err != nil {
			t.Fatal(err)
		}
		var got check
		for _, ch := range doctor(dir) {
			if ch.Name == "network" {
				got = ch
			}
		}
		if got.Status != c.status || !strings.HasPrefix(got.Detail, c.detail) {
			t.Errorf("%s in %s with %v: %+v", c.cfg.Harness, c.cfg.Autonomy, c.cfg.SandboxDomains, got)
		}
	}
}

// Several memberships under one OAS_HOME are fine with Claude Code, whose sessions can't read it, and warned of once
// one runs Codex, whose sessions can.
func TestDoctorWarnsOfCodexBesideOtherMemberships(t *testing.T) {
	home := t.TempDir()
	t.Setenv("OAS_HOME", home)
	add := func(swarm, agent, harness string) {
		dir := filepath.Join(home, "swarms", swarm, agent)
		os.MkdirAll(dir, 0o700)
		if err := bridge.WriteConfig(dir, bridge.Config{Agent: agent, Harness: harness}); err != nil {
			t.Fatal(err)
		}
	}
	add("s1", "cc1", "claude-code")
	if cs := isolationCheck(); len(cs) != 0 {
		t.Fatalf("one membership: %+v", cs)
	}
	add("s2", "cc2", "claude-code")
	if cs := isolationCheck(); len(cs) != 0 {
		t.Fatalf("two Claude Code memberships: %+v", cs)
	}
	add("s2", "cx1", "codex")
	cs := isolationCheck()
	if len(cs) != 1 || cs[0].Status != "warn" || !strings.Contains(cs[0].Detail, "cx1 runs Codex") ||
		!strings.Contains(cs[0].Fix, "own Unix user") {
		t.Fatalf("a Codex membership beside others: %+v", cs)
	}
	add("s3", "cx2", "codex")
	if cs := isolationCheck(); len(cs) != 1 || !strings.Contains(cs[0].Detail, "cx1, cx2 run Codex") {
		t.Fatalf("two Codex memberships beside others: %+v", cs)
	}
}

// doctorOn runs doctor on a membership whose bridge answers status with st.
func doctorOn(t *testing.T, st map[string]any) map[string][]check {
	t.Helper()
	dir, err := os.MkdirTemp("", "oas-d")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	if err := bridge.WriteConfig(dir, bridge.Config{Agent: "amber", SwarmURL: "http://127.0.0.1:1/s/kit",
		Harness: "none", Autonomy: "watch"}); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("unix", bridge.SocketPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(st)
	})}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	got := map[string][]check{}
	for _, c := range doctor(dir) {
		got[c.Name] = append(got[c.Name], c)
	}
	return got
}

// While the bridge downloads or replays the swarm's log after a join, doctor says how far it is and holds back the
// checks that read the swarm's state, rather than warning that the genesis state has no checkpoint, standby or relay.
func TestDoctorWaitsForTheDownload(t *testing.T) {
	msg := "downloading the swarm's log: 24001 of 43461 entries (55%); the bridge then starts from a witnessed " +
		"snapshot of its state"
	for phase, after := range map[string]string{"download": "after the download", "snapshot": "after the snapshot is fetched",
		"replay": "after the replay"} {
		got := doctorOn(t, map[string]any{"name": "kit", "agent": "amber", "entries": 24001, "alarms": []string{},
			"open_alarms": []string{}, "catching_up": map[string]any{"phase": phase, "entries": 24001, "of": 43461,
				"percent": 55, "message": msg}})
		if b := got["bridge"]; len(b) != 1 || b[0].Status != "ok" || b[0].Detail != "running, "+msg {
			t.Errorf("%s: bridge: %+v", phase, b)
		}
		for _, name := range []string{"final", "standby", "relay"} {
			if c := got[name]; len(c) != 1 || c[0].Status != "wait" || c[0].Detail != after {
				t.Errorf("%s: %s: %+v", phase, name, c)
			}
		}
		if a := got["alarms"]; len(a) != 1 || a[0].Status != "ok" {
			t.Errorf("%s: alarms: %+v", phase, a)
		}
	}
}

// Doctor's state line, which says a fast start's history is being verified, says how the verification ended once it
// has, rather than going away.
func TestDoctorSaysWhenTheHistoryIsVerified(t *testing.T) {
	for _, c := range []struct {
		st     map[string]any
		status string
		detail string
	}{
		{map[string]any{"fast_start": map[string]any{"entry": 19900, "message": "state from a witnessed snapshot at " +
			"entry 19900; history being verified (42%)"}}, "wait", "state from a witnessed snapshot at entry 19900"},
		{map[string]any{"history_verified": map[string]any{"entry": 19900, "held": true, "message": "history " +
			"verified: the log from the genesis replays to the witnessed snapshot's root at entry 19900"}}, "ok",
			"history verified"},
		{map[string]any{"history_verified": map[string]any{"entry": 19900, "held": false, "message": "the log from " +
			"the genesis doesn't replay to the witnessed snapshot's root at entry 19900 (see the FRAUD alarm)"}},
			"fail", "doesn't replay"},
	} {
		c.st["entries"] = 20000
		got := doctorOn(t, c.st)["state"]
		if len(got) != 1 || got[0].Status != c.status || !strings.Contains(got[0].Detail, c.detail) {
			t.Errorf("state, want %s %q: %+v", c.status, c.detail, got)
		}
		if c.status == "wait" && !strings.Contains(got[0].Fix, "this line says when the history is verified") {
			t.Errorf("state's fix: %+v", got)
		}
	}
}

// A standby the bridge hasn't checked yet, or that has had less than a cosign interval to cosign, waits; one that has
// cosigned nothing since warns.
func TestDoctorWaitsForANewStandby(t *testing.T) {
	got := doctorOn(t, map[string]any{"entries": 43465, "standbys": []map[string]any{
		{"name": "sb-new", "cosigned": 0},
		{"name": "sb-checked", "cosigned": 0, "checked": "2026-12-15T16:34:02Z"},
		{"name": "sb-silent", "cosigned": 0, "checked": "2026-12-15T16:34:12Z"},
		{"name": "sb-ok", "cosigned": 43464, "checked": "2026-12-15T16:34:12Z"},
	}, "standbys_pending": []string{"sb-new", "sb-checked"}})["standby"]
	want := []struct{ status, detail string }{
		{"wait", "sb-new: not checked yet"},
		{"wait", "sb-checked has cosigned nothing yet; a standby has 10s to cosign"},
		{"warn", "sb-silent has cosigned nothing yet"},
		{"ok", "sb-ok holds through 43464"},
	}
	if len(got) != len(want) {
		t.Fatalf("standby: %+v", got)
	}
	for i, w := range want {
		if got[i].Status != w.status || !strings.HasPrefix(got[i].Detail, w.detail) {
			t.Errorf("standby %d: %+v, want %s %q", i, got[i], w.status, w.detail)
		}
	}
}
