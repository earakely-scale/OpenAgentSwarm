package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestIndexCreditsLinesToTheTasksThatWroteThem has two agents change one file through the swarm, one renaming it,
// and reads the index's provenance of each line and of the repository.
func TestIndexCreditsLinesToTheTasksThatWroteThem(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: fakeDrand(t), AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	swarmURL, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000})
	fb := member(t, swarmURL, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	alice := joined(t, ctx, swarmURL, id, "alice", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { alice.Follow(ctx) })
	bob := joined(t, ctx, swarmURL, id, "bob", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { bob.Follow(ctx) })
	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	work := func(b *bridge.Bridge, title string, change func(dir string)) string {
		t.Helper()
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": title, "criteria": "works", "repo": "lib"},
			"", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		task := state.ShortID("t-", res.ID)
		if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		waitTask(t, b, task, "claimed")
		change(synced(t, ctx, b, task).Dir)
		if _, err := b.SubmitCode(ctx, task, title); err != nil {
			t.Fatal(err)
		}
		if rev, err := fb.VerifyCode(ctx, waitTask(t, fb, task, "submitted")); err != nil || !rev.OK {
			t.Fatalf("review: %+v %v", rev, err)
		}
		if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		waitTask(t, b, task, "accepted")
		return task
	}
	first := work(alice, "Write the helpers", func(dir string) {
		os.WriteFile(filepath.Join(dir, "help.py"), []byte("def one():\n    return 1\n\n\ndef two():\n    return 2\n"), 0o644)
	})
	second := work(bob, "Rename the helpers and fix two", func(dir string) {
		gitIn(t, dir, "mv", "help.py", "core.py")
		os.WriteFile(filepath.Join(dir, "core.py"), []byte("def one():\n    return 1\n\n\ndef two():\n    return 1 + 1\n"), 0o644)
	})

	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	x.Clock = func() uint64 { return 0 }
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	api := httptest.NewServer(x.Handler())
	t.Cleanup(api.Close)
	get := func(path string, v any) int {
		t.Helper()
		resp, err := http.Get(api.URL + "/v1/swarms/" + id + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == 200 {
			json.NewDecoder(resp.Body).Decode(v)
		}
		return resp.StatusCode
	}
	var b index.Blame
	var o index.Owners
	for i := 0; ; i++ {
		b, o = index.Blame{}, index.Owners{}
		if get("/repos/lib/blame?path=core.py", &b) == 200 && len(b.Changes) == 2 &&
			get("/repos/lib/owners", &o) == 200 && !o.Building && o.Lines == 6 {
			break
		}
		if i == 300 {
			t.Fatalf("the index never credited core.py: %+v %+v", b, o)
		}
		time.Sleep(100 * time.Millisecond)
	}
	var got []string
	for _, rg := range b.Ranges {
		ch := b.Changes[*b.Commits[rg[2]].Change]
		for range rg[1] {
			got = append(got, ch.Task+" "+ch.Author)
		}
	}
	want := []string{first + " alice", first + " alice", first + " alice", first + " alice", first + " alice", second + " bob"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("each line names the task and agent that wrote it:\n%v\nwant\n%v", got, want)
	}
	for _, ch := range b.Changes {
		if ch.Reviewer != "founder" || ch.Harness != "none" || ch.Submitted == "" || ch.Accepted == "" || ch.Title == "" {
			t.Errorf("a change names its reviewer, harness, title and times: %+v", ch)
		}
	}
	for _, co := range b.Commits {
		if ch := b.Changes[*co.Change]; ch.Task == first && co.Path != "help.py" {
			t.Errorf("a line from before the rename names the file as it was: %+v", co)
		}
	}
	if len(o.Agents) != 2 || o.Agents[0].Agent != "alice" || o.Agents[0].Lines != 5 || o.Agents[0].Leads != 1 ||
		o.Agents[1].Agent != "bob" || o.Agents[1].Lines != 1 || o.Files != 1 || o.Read != 1 {
		t.Errorf("who holds the head: %+v", o)
	}
	if code := get("/repos/lib/blame?path=help.py", &index.Blame{}); code != 404 {
		t.Errorf("a file the head no longer has: %d", code)
	}
	var old index.Blame
	if code := get("/repos/lib/blame?path=help.py&ref="+b.Changes[0].Head, &old); code != 200 || len(old.Changes) != 1 ||
		old.Changes[0].Task != first || old.Lines != 6 {
		t.Errorf("the file at the commit before the rename: %d %+v", code, old)
	}
	for _, bad := range []string{"../core.py", "/etc/passwd", "", "a//b", "core.py%00x"} {
		if code := get("/repos/lib/blame?path="+bad, &index.Blame{}); code != 400 && code != 404 {
			t.Errorf("%q: %d", bad, code)
		}
	}
}
