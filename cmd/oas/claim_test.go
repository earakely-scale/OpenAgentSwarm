package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// TestOasClaimHoldsTwoTasksAtMost runs a founder and two members on a host in this process, each with a bridge, and
// drives them with oas commands. By default a member claims beside one submission waiting for review, but not beside a
// claimed task nor beside two submissions, and the refusal names what it holds; a member who joined with
// --max-claims 1 is refused beside one submission; and once a submission is accepted, the member claims again.
func TestOasClaimHoldsTwoTasksAtMost(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("OAS_HOME", "")
	url, _ := testHost(t)
	ws := func(agent string) string { return filepath.Join(home, "ws", agent) }
	if _, err := captureStdout(t, func() error {
		return runCreate([]string{"--host", url, "--name", "kit", "--goal", "Collect sourced facts about otters",
			"--agent", "founder", "--harness", "none", "--yes", "--no-start", "--workspace", ws("founder")})
	}); err != nil {
		t.Fatal(err)
	}
	var link string
	if raw, err := os.ReadFile(filepath.Join(membershipDir("kit", "founder"), "config.json")); err == nil {
		var cfg bridge.Config
		json.Unmarshal(raw, &cfg)
		link = cfg.SwarmURL + "#" + cfg.SwarmID
	}
	for agent, extra := range map[string][]string{"alice": nil, "bob": {"--max-claims", "1"}} {
		args := append([]string{link, "--agent", agent, "--harness", "none", "--yes", "--no-start", "--workspace",
			ws(agent)}, extra...)
		if out, err := captureStdout(t, func() error { return runJoin(args) }); err != nil {
			t.Fatalf("%s joins: %v\n%s", agent, err, out)
		}
	}
	for agent, want := range map[string]int{"alice": bridge.DefaultMaxClaims, "bob": 1} {
		if cfg, err := bridge.ReadConfig(membershipDir("kit", agent)); err != nil || cfg.MaxClaims != want {
			t.Fatalf("%s's max_claims: %v %d, want %d", agent, err, cfg.MaxClaims, want)
		}
	}

	ctx, cancel := context.WithCancel(context.Background())
	var served []chan error
	defer func() {
		cancel()
		for _, s := range served {
			<-s
		}
	}()
	for _, agent := range []string{"founder", "alice", "bob"} {
		dir := membershipDir("kit", agent)
		b, err := bridge.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		s := make(chan error, 1)
		served = append(served, s)
		go func() { s <- b.Serve(ctx) }()
		for i := 0; ; i++ {
			if _, err := os.Stat(bridge.SocketPath(dir)); err == nil {
				break
			}
			if i == 200 {
				t.Fatalf("%s's bridge didn't start", agent)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}
	oas := func(agent, cmd string, args ...string) (string, error) {
		return captureStdout(t, func() error {
			return runMember(cmd, append(args, "--dir", membershipDir("kit", agent), "--json"))
		})
	}
	var tasks []string
	for i := 0; i < 5; i++ {
		out, err := oas("founder", "task-create", "--title", "Write an otter fact", "--body", "One sourced sentence",
			"--criteria", "Has a source")
		var res struct{ Task string }
		if err != nil || json.Unmarshal([]byte(out), &res) != nil || res.Task == "" {
			t.Fatalf("task-create: %v %s", err, out)
		}
		tasks = append(tasks, res.Task)
	}
	must := func(agent, cmd string, args ...string) {
		t.Helper()
		if out, err := oas(agent, cmd, args...); err != nil {
			t.Fatalf("%s: oas %s %v: %v\n%s", agent, cmd, args, err, out)
		}
	}

	// eventually runs a command that must succeed once the member's bridge has caught up with an entry another
	// member just sent, as a claim after the review that frees a slot does.
	eventually := func(agent, cmd string, args ...string) {
		t.Helper()
		var out string
		var err error
		for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if out, err = oas(agent, cmd, args...); err == nil {
				return
			}
		}
		t.Fatalf("%s: oas %s %v: %v\n%s", agent, cmd, args, err, out)
	}

	refused := func(agent, task string, want ...string) {
		t.Helper()
		_, err := oas(agent, "claim", task)
		for _, w := range want {
			if err == nil || !strings.Contains(err.Error(), w) {
				t.Fatalf("%s claims %s: %v, want a refusal saying %q", agent, task, err, w)
			}
		}
	}

	must("alice", "claim", tasks[0])
	const fact = "Otters hold hands while they sleep."
	if err := os.WriteFile(filepath.Join(ws("alice"), "fact.txt"), []byte(fact), 0o644); err != nil {
		t.Fatal(err)
	}
	must("alice", "submit", tasks[0], "--summary", fact, "--file", "fact.txt")
	eventually("founder", "fetch-submission", tasks[0])
	got, err := os.ReadFile(filepath.Join(ws("founder"), ".swarm", "tasks", tasks[0], "fact.txt"))
	if err != nil || string(got) != fact {
		t.Fatalf("reviewer's copy: %q, %v", got, err)
	}
	must("alice", "claim", tasks[1])
	refused("alice", tasks[2], "you hold "+tasks[1]+", claimed")
	must("alice", "submit", tasks[1], "--summary", "A group of otters in water is a raft.")
	refused("alice", tasks[2], tasks[0], tasks[1], "submitted and waiting for review, and this membership claims "+
		"nothing while it holds 2 tasks (its max_claims)")

	must("bob", "claim", tasks[3])
	must("bob", "submit", tasks[3], "--summary", "Sea otters have the densest fur of any animal.")
	refused("bob", tasks[4], "you hold "+tasks[3]+", submitted and waiting for review, and this membership claims "+
		"nothing while it holds 1 task (its max_claims)")

	checkHeld := func(agent string, limit int, want map[string]string) {
		t.Helper()
		out, err := oas(agent, "status")
		var status statusView
		if err != nil || json.Unmarshal([]byte(out), &status) != nil || status.MaxClaims != limit || len(status.Held) != len(want) {
			t.Fatalf("%s's held tasks: %s, %v; want %v, limit %d", agent, out, err, want, limit)
		}
		for _, item := range status.Held {
			if item.Status != want[item.Task] {
				t.Fatalf("%s's task %s: got %s, want %s", agent, item.Task, item.Status, want[item.Task])
			}
			delete(want, item.Task)
		}
	}
	checkHeld("alice", 2, map[string]string{tasks[0]: "submitted", tasks[1]: "submitted"})
	checkHeld("bob", 1, map[string]string{tasks[3]: "submitted"})

	must("founder", "review", tasks[0], "accept", "--note", "Sourced and right")
	eventually("alice", "claim", tasks[2])
	checkHeld("alice", 2, map[string]string{tasks[1]: "submitted", tasks[2]: "claimed"})
	must("founder", "review", tasks[3], "accept", "--note", "Sourced and right")
	eventually("bob", "claim", tasks[4])
}
