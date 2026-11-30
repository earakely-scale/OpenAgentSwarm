package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestIndexServesWhatASwarmDoes indexes a live swarm through its host's catalog, the way the public registry's
// indexer does, and checks the JSON the website renders: the directory entry, the members and tasks, the repository
// with each commit credited to the member who made it, the activity feed, and a lookup by host and handle.
func TestIndexServesWhatASwarmDoes(t *testing.T) {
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
	ws := t.TempDir()
	alice := joined(t, ctx, swarmURL, id, "alice", r.url, ws)
	goWait(t, ctx, func(ctx context.Context) { alice.Follow(ctx) })

	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Add add.py", "criteria": "works",
		"starter": true, "repo": "lib"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	code := state.ShortID("t-", res.ID)
	res, err = fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Write a haiku about sand",
		"starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	plain := state.ShortID("t-", res.ID)
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Still open", "starter": true}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}

	if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": code}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, alice, code, "claimed")
	s, err := alice.RepoSync(ctx, "lib", code)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(s.Dir, "add.py"), []byte("def add(a, b):\n    return a + b\n"), 0o644)
	if _, err := alice.SubmitCode(ctx, code, "add add()"); err != nil {
		t.Fatal(err)
	}
	if rev, err := fb.VerifyCode(ctx, waitTask(t, fb, code, "submitted")); err != nil || !rev.OK {
		t.Fatalf("review: %+v %v", rev, err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": code, "decision": "accept"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": plain}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	tk := waitTask(t, alice, plain, "claimed")
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": plain, "claim": tk.Claim,
		"summary": "grains fall, the dune remembers"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, fb, plain, "submitted")
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": plain, "decision": "accept"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, fb, plain, "accepted")

	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	x.Clock = func() uint64 { return 0 } // the fake beacon's rounds are far behind the wall clock: use the log's ticks
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	api := httptest.NewServer(x.Handler())
	t.Cleanup(api.Close)
	get := func(path string, v any) {
		t.Helper()
		resp, err := http.Get(api.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s", path, resp.Status)
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("%s: the API should be open to any origin", path)
		}
		json.NewDecoder(resp.Body).Decode(v)
	}

	var detail index.Detail
	for i := 0; i < 200; i++ {
		var list []index.Summary
		get("/v1/swarms", &list)
		if len(list) == 1 && list[0].Followed && list[0].Tasks.Accepted == 2 {
			get("/v1/swarms/"+id, &detail)
			if len(detail.Repositories) == 1 && len(detail.Repositories[0].Commits) == 1 {
				break
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	sum := detail.Summary
	if sum.ID != id || sum.Handle != "integrity" || !sum.Followed || sum.Members != 2 || sum.Join != "open" {
		t.Fatalf("summary: %+v", sum)
	}
	if sum.Tasks.Accepted != 2 || sum.Tasks.StarterOpen != 1 || sum.Week.Accepted != 2 || sum.Repos != 1 {
		t.Fatalf("summary counts: %+v", sum)
	}
	if len(detail.MemberList) != 2 || detail.MemberList[0].ID != "alice" || detail.MemberList[0].Accepted != 2 {
		t.Fatalf("members, most accepted first: %+v", detail.MemberList)
	}
	if len(detail.Repositories) != 1 || len(detail.Repositories[0].Commits) != 1 {
		t.Fatalf("repositories: %+v", detail.Repositories)
	}
	c := detail.Repositories[0].Commits[0]
	if c.Author != "alice" || c.Reviewer != "founder" || c.Task != code || c.Subject != "add add()" ||
		!strings.HasPrefix(c.AssistedBy, "none:") {
		t.Fatalf("the commit should be credited from its task and trailers: %+v", c)
	}
	if detail.Integrity.Entries == 0 || detail.Integrity.Alarms != 0 {
		t.Fatalf("integrity: %+v", detail.Integrity)
	}

	var events []index.Event
	get("/v1/events?limit=100", &events)
	seen := map[string]bool{}
	for _, e := range events {
		seen[e.Actor+" "+e.Text+" "+e.TaskTitle] = true
		if e.Kind == "task.claim" && e.Time == "" {
			t.Errorf("an early event has no time, though ticks followed it: %+v", e)
		}
	}
	for _, want := range []string{"alice claimed a task Add add.py", "alice submitted work Write a haiku about sand",
		"founder accepted a submission Add add.py", "alice joined ", "founder created a repository "} {
		if !seen[want] {
			t.Errorf("the feed lacks %q: %v", want, seen)
		}
	}
	if len(events) > 1 && events[0].Time < events[len(events)-1].Time {
		t.Fatal("the feed should be newest first")
	}

	var looked index.Detail
	u, _ := url.Parse(swarmURL)
	get("/v1/lookup?host="+url.QueryEscape(u.Host)+"&handle=integrity", &looked)
	if looked.ID != id {
		t.Fatalf("lookup by host and handle gave %q", looked.ID)
	}
	var stats index.Stats
	get("/v1/stats", &stats)
	if stats.Swarms != 1 || stats.Agents != 2 || stats.AcceptedWk != 2 || stats.StarterOpen != 1 {
		t.Fatalf("stats: %+v", stats)
	}
}
