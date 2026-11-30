package e2e

import (
	"context"
	"crypto/rand"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestPoisonedRepositoryIsVotedOut runs the recovery a voted reset exists for, through real bridges and a ticking
// host. A member who earned a vote honestly turns rogue and accepts junk without the bundle check, which also hands
// the junk's author a vote. A voter's bridge finds the step won't rebuild on its own, swarm_repos names the reset, the
// honest majority passes it, and the head moves back, the junk task opens again, the farmed vote is revoked, and work
// resumes.
func TestPoisonedRepositoryIsVotedOut(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: fakeDrand(t), AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000})
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	ws := map[string]string{}
	bridges := map[string]*bridge.Bridge{}
	for _, name := range []string{"alice", "bob", "rogue", "mallory"} {
		ws[name] = t.TempDir()
		bridges[name] = joined(t, ctx, url, id, name, r.url, ws[name])
	}
	alice := bridges["alice"]
	serveCtx, stopServe := context.WithCancel(ctx)
	defer stopServe()
	goWait(t, serveCtx, func(ctx context.Context) { alice.Serve(ctx) }) // the daemon: follower, socket API and background repository check
	for _, name := range []string{"bob", "rogue", "mallory"} {
		go bridges[name].Follow(ctx)
	}

	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	var tasks []string
	for i := 0; i < 5; i++ {
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": fmt.Sprintf("module %d", i),
			"criteria": "works", "starter": true, "repo": "lib"}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		tasks = append(tasks, state.ShortID("t-", res.ID))
	}
	claim := func(b *bridge.Bridge, task string) *state.Task {
		t.Helper()
		if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		return waitTask(t, b, task, "claimed")
	}
	landHonestly := func(name, task string) string {
		t.Helper()
		b := bridges[name]
		claim(b, task)
		s, err := b.RepoSync(ctx, "lib", task)
		if err != nil {
			t.Fatal(err)
		}
		os.WriteFile(filepath.Join(s.Dir, name+"_"+task+".py"), []byte("X = 1\n"), 0o644)
		if _, err := b.SubmitCode(ctx, task, "add "+name+"'s module"); err != nil {
			t.Fatal(err)
		}
		rev, err := fb.VerifyCode(ctx, waitTask(t, fb, task, "submitted"))
		if err != nil || !rev.OK {
			t.Fatalf("honest change by %s: %+v %v", name, rev, err)
		}
		if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil,
			""); err != nil {
			t.Fatal(err)
		}
		return waitTask(t, fb, task, "accepted").Submission.Git.Head
	}
	landHonestly("alice", tasks[0])
	landHonestly("bob", tasks[1])
	good := landHonestly("rogue", tasks[2])
	waitTask(t, bridges["rogue"], tasks[2], "accepted")

	// Mallory submits junk, and the rogue voter accepts it with a hand-signed review, skipping its bridge's check.
	mallory := bridges["mallory"]
	junkTask := claim(mallory, tasks[3])
	junk := filepath.Join(ws["mallory"], "junk.bundle")
	noise := make([]byte, 512)
	rand.Read(noise)
	os.WriteFile(junk, noise, 0o644)
	art, err := mallory.Upload(ctx, junk)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mallory.Send(ctx, map[string]any{"oas": "task.submit", "task": junkTask.ID, "claim": junkTask.Claim,
		"summary": "trust me", "artifacts": []state.Artifact{art},
		"git": state.GitChange{Base: good, Head: strings.Repeat("ab", 20), Bundle: art.Digest}}, "", nil,
		junkTask.Thread); err != nil {
		t.Fatal(err)
	}
	waitTask(t, bridges["rogue"], junkTask.ID, "submitted")
	if _, err := bridges["rogue"].Send(ctx, map[string]any{"oas": "task.review", "task": junkTask.ID,
		"decision": "accept"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, fb, junkTask.ID, "accepted")
	if st := fb.State(); !st.IsVoter("mallory") {
		t.Fatal("setup: the rogue's accept should have handed mallory a vote")
	}

	// Alice's bridge finds the broken step in the background, before anyone asks.
	waitAlarm(t, alice, "REPO lib: step 4 (task "+junkTask.ID+", accepted by rogue)")
	client := bridge.NewClient(alice.Dir)
	var repos []map[string]any
	if err := client.Call(ctx, "/repos", nil, &repos); err != nil {
		t.Fatal(err)
	}
	broken, _ := repos[0]["broken"].(map[string]any)
	if broken == nil || broken["step"] != float64(4) || broken["reviewer"] != "rogue" || repos[0]["rebuilt"] != false {
		t.Fatalf("swarm_repos should name the broken step: %+v", repos)
	}

	// The honest majority votes it out over the rogue and the vote it farmed.
	proposed, err := alice.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "repo.reset", "value": "lib@3"}, "rationale": "step 4 doesn't rebuild"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := state.ShortID("p-", proposed.ID)
	for name, choice := range map[string]string{"alice": "yes", "bob": "yes", "rogue": "no", "mallory": "no"} {
		if _, err := bridges[name].Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": choice},
			"", nil, ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	var st *state.State
	for i := 0; i < 200; i++ {
		if st = fb.State(); st.Proposals[pid].Status != "open" {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if p := st.Proposals[pid]; p.Status != "applied" {
		t.Fatalf("the reset didn't pass: %+v", p)
	}
	repo := st.Repos["lib"]
	if repo.Head != good || len(repo.Steps) != 3 || len(repo.Resets) != 1 {
		t.Fatalf("the head should be back at step 3: %+v", repo)
	}
	if tk := st.Tasks[junkTask.ID]; tk.Status != "open" || st.IsVoter("mallory") {
		t.Fatalf("the junk task should be open and mallory's farmed vote gone: %+v, mallory %+v", tk,
			st.Members["mallory"])
	}
	note := false
	for i := 0; i < 100 && !note; i++ {
		for _, it := range mallory.Inbox(false) {
			note = note || strings.Contains(it.Why, "a vote reset lib past your accepted change")
		}
		time.Sleep(50 * time.Millisecond)
	}
	if !note {
		t.Fatal("mallory wasn't told her change was dropped")
	}
	var after []map[string]any
	if err := client.Call(ctx, "/repos", nil, &after); err != nil {
		t.Fatal(err)
	}
	if repos = after; repos[0]["broken"] != nil || repos[0]["rebuilt"] != true || repos[0]["resets"] == nil {
		t.Fatalf("after the reset alice's bridge should rebuild the repository: %+v", repos)
	}
	n := 0
	for _, a := range alarms(alice) {
		if strings.Contains(a, "REPO lib") {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("want one alarm for the broken step, got %d: %q", n, alarms(alice))
	}

	// Work resumes: the reopened task lands honestly, and a newcomer rebuilds the repository.
	head := landHonestly("bob", junkTask.ID)
	late := joined(t, ctx, url, id, "latecomer", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { late.Follow(ctx) })
	// The junk task was accepted once before the reset, so wait for the latecomer to reach the final head.
	for i := 0; i < 200; i++ {
		if r := late.State().Repos["lib"]; r != nil && r.Head == head {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	res, err := late.RepoSync(ctx, "lib", "")
	if err != nil {
		t.Fatal(err)
	}
	if got := gitIn(t, res.Dir, "rev-parse", "HEAD"); got != head || res.Steps != 4 {
		t.Fatalf("latecomer's clone is at %s after %d steps, want %s after 4", got, res.Steps, head)
	}
}
