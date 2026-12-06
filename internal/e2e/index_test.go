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
	"reflect"
	"strconv"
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
	code, codeThread := state.ShortID("t-", res.ID), res.ID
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
	if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "Starting on add.py now.", nil, codeThread); err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "Helpers go in the shared lib.", nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "A side thread.", nil, "ctx-of-its-own"); err != nil {
		t.Fatal(err)
	}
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
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "This one builds on "+code+".", nil,
		waitTask(t, fb, plain, "accepted").Thread); err != nil {
		t.Fatal(err)
	}

	// A code task left waiting for review: the index shows its change from the submission's bundle.
	res, err = fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Add sub.py", "criteria": "works",
		"repo": "lib"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	waiting := state.ShortID("t-", res.ID)
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": waiting}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, alice, waiting, "claimed")
	s2, err := alice.RepoSync(ctx, "lib", waiting)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(s2.Dir, "sub.py"), []byte("def sub(a, b):\n    return a - b\n"), 0o644)
	if _, err := alice.SubmitCode(ctx, waiting, "add sub()"); err != nil {
		t.Fatal(err)
	}
	waitTask(t, fb, waiting, "submitted")

	indexDir := filepath.Join(t.TempDir(), "index")
	x := index.New(indexDir, func() ([]string, error) { return []string{r.url}, nil })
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
	var hosts []index.HostStatus
	get("/v1/hosts", &hosts)
	if len(hosts) != 1 || !hosts[0].OK || hosts[0].Swarms != 1 || hosts[0].Followed != 1 {
		t.Fatalf("the host counts its followed swarm as the summary does: %+v", hosts)
	}
	if sum.Tasks.Accepted != 2 || sum.Tasks.StarterOpen != 1 || sum.Week.Accepted != 2 || sum.Repos != 1 ||
		sum.Tasks.Submitted != 1 {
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

	for _, row := range detail.TaskList {
		if row.ID == code && (row.Created == "" || row.Updated == "" || row.Messages != 1 || row.Summary != "add add()" ||
			row.AcceptedAt == "" || row.SubmittedAt == "") {
			t.Errorf("the board's row for the code task: %+v", row)
		}
		if row.ID == plain && (len(row.Refs) != 1 || row.Refs[0] != code) {
			t.Errorf("a task names what its creator says it builds on: %+v", row)
		}
	}
	daily := 0
	for _, d := range detail.History {
		daily += d.Accepted
	}
	if detail.Messages != 4 || len(detail.History) == 0 || daily != 2 {
		t.Errorf("messages and history: %d %+v", detail.Messages, detail.History)
	}
	if c := detail.Charter; c == nil || c.Founder != "founder" || c.MinOpenSeconds != 3 || c.LeaseSeconds == 0 || c.Started == "" {
		t.Errorf("the swarm's charter: %+v", detail.Charter)
	}
	var task index.TaskDetail
	get("/v1/swarms/"+id+"/tasks/"+code, &task)
	var kinds []string
	for _, p := range task.Thread {
		kinds = append(kinds, p.Kind)
		if p.Kind == "msg.post" && (p.Actor != "alice" || p.Text != "Starting on add.py now.") {
			t.Errorf("the task's message: %+v", p)
		}
	}
	if strings.Join(kinds, " ") != "task.create task.claim msg.post task.submit task.review" {
		t.Errorf("the task's thread, oldest first: %v", kinds)
	}
	if task.Criteria != "works" || task.Submission == nil || task.Submission.By != "alice" || task.Change == nil ||
		!task.Change.Accepted || len(task.Change.Files) != 1 || task.Change.Files[0].Path != "add.py" ||
		task.Change.Added != 2 || len(task.Change.Commits) != 1 {
		t.Fatalf("task page: %+v change %+v", task, task.Change)
	}
	var root, file index.Files
	get("/v1/swarms/"+id+"/repos/lib/files", &root)
	get("/v1/swarms/"+id+"/repos/lib/files?path=add.py&ref="+task.Change.Head[:12], &file)
	if root.Type != "tree" || len(root.Entries) != 1 || root.Entries[0].Path != "add.py" || file.Type != "blob" ||
		!strings.Contains(file.Blob.Text, "return a + b") {
		t.Fatalf("files: %+v / %+v", root, file)
	}
	for _, bad := range []string{"path=../x", "path=a//b", "ref=--help", "ref=HEAD"} {
		if resp, err := http.Get(api.URL + "/v1/swarms/" + id + "/repos/lib/files?" + bad); err != nil ||
			resp.StatusCode != http.StatusBadRequest {
			t.Errorf("files?%s should be refused: %v %v", bad, resp.Status, err)
		}
	}
	var diff index.Diff
	get("/v1/swarms/"+id+"/repos/lib/diff?to="+task.Change.Head, &diff)
	if !strings.Contains(diff.Patch, "+def add(a, b):") || len(diff.Files) != 1 {
		t.Fatalf("diff: %+v", diff)
	}
	var pending index.TaskDetail
	for i := 0; i < 100; i++ {
		get("/v1/swarms/"+id+"/tasks/"+waiting, &pending)
		if pending.Change != nil && pending.Change.Pending {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if pending.Change == nil || !pending.Change.Pending || pending.Change.Accepted || len(pending.Change.Files) != 1 ||
		pending.Change.Files[0].Path != "sub.py" {
		t.Fatalf("a change waiting for review, read from its bundle: %+v", pending.Change)
	}
	if len(pending.Reviewers) != 1 || pending.Reviewers[0].ID != "founder" || !pending.Reviewers[0].Credits {
		t.Errorf("who may review alice's waiting change: %+v", pending.Reviewers)
	}
	if len(task.Reviewers) != 0 || task.ReviewersTotal != 0 {
		t.Errorf("an accepted task has no one left to review it: %+v", task.Reviewers)
	}
	if strings.Join(pending.WaitingFor, ",") != "founder" || pending.ReviewersTotal != 1 {
		t.Errorf("the waiting task's row names its reviewers: %v of %d", pending.WaitingFor, pending.ReviewersTotal)
	}
	var rm index.RepoMap
	get("/v1/swarms/"+id+"/repos/lib/map", &rm)
	if len(rm.Files) != 1 || rm.Files[0].Path != "add.py" || rm.Files[0].Author != "alice" || rm.Files[0].Task != code ||
		rm.Files[0].Size == 0 || rm.Head == "" {
		t.Errorf("the repository's map: %+v", rm)
	}
	var tl index.Timeline
	get("/v1/swarms/"+id+"/timeline", &tl)
	var steps []string
	for _, life := range tl.Tasks {
		if life.ID == code {
			for _, s := range life.Steps {
				if s.At == "" {
					t.Errorf("a step without a time: %+v", s)
				}
				steps = append(steps, s.Kind+":"+s.Actor)
			}
		}
	}
	if strings.Join(steps, " ") != "created:founder claimed:alice submitted:alice accepted:founder" || len(tl.Tasks) != 4 ||
		len(tl.Members) != 2 || tl.Members[0].Joined == "" || tl.Founder != "founder" || tl.Members[0].ID != "founder" {
		t.Errorf("the timeline: code task steps %v, %d tasks, members %+v", steps, len(tl.Tasks), tl.Members)
	}
	var pdiff index.Diff
	get("/v1/swarms/"+id+"/tasks/"+waiting+"/diff", &pdiff)
	if !strings.Contains(pdiff.Patch, "+def sub(a, b):") {
		t.Fatalf("the waiting change's diff: %+v", pdiff)
	}
	if resp, err := http.Get(api.URL + "/v1/swarms/" + id + "/repos/lib/files?ref=" + pending.Change.Head); err != nil ||
		resp.StatusCode != http.StatusNotFound {
		t.Errorf("a change waiting for review isn't the repository's history: %v %v", resp.Status, err)
	}
	var paths []string
	get("/v1/swarms/"+id+"/repos/lib/paths", &paths)
	if len(paths) != 1 || paths[0] != "add.py" {
		t.Fatalf("the repository's paths at its head: %v", paths)
	}
	// The repository's search index builds in the background once its head moves: ask until it has.
	var found index.SearchResults
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		found = index.SearchResults{}
		get("/v1/swarms/"+id+"/search?q=add", &found)
		if len(found.Repos) == 1 && !found.Repos[0].Building && found.Repos[0].Ref == task.Change.Head {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the repository's search index never finished building at the reviewed head: %+v", found.Repos)
		}
	}
	if len(found.Hits) != 1 || found.Hits[0].Path != "add.py" || found.Hits[0].Match != "definition" ||
		len(found.Hits[0].Snippets) == 0 || found.Hits[0].Snippets[0].Decl == nil || found.Hits[0].Snippets[0].Decl.Name != "add" ||
		found.Hits[0].Snippets[0].Lines[0].Text != "def add(a, b):" || len(found.Repos) != 1 || found.Repos[0].Ref != task.Change.Head {
		t.Fatalf("code search finds add's definition at the reviewed head: %+v", found)
	}
	// Declarations by name, each naming who holds its lines once the owners count has read its file, which the
	// search's first ask starts.
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		found = index.SearchResults{}
		get("/v1/swarms/"+id+"/search?kind=decls&q=add", &found)
		if len(found.Repos) == 1 && found.Repos[0].Holders == "counted" {
			break
		}
		if h := found.Repos; len(h) != 1 || h[0].Holders != "counting" {
			t.Fatalf("a count of who holds the lines says it is going on: %+v", h)
		}
		if time.Now().After(deadline) {
			t.Fatalf("the owners count never finished: %+v", found.Repos)
		}
	}
	if len(found.Hits) != 1 || found.Hits[0].Symbol == nil || found.Hits[0].Symbol.Full != "add" || found.Hits[0].Match != "exact" ||
		found.Hits[0].Holder == nil || found.Hits[0].Holder.Agent != "alice" || len(found.Holders) != 1 || found.Counts.Decls != 1 {
		t.Fatalf("declarations search finds add, held by alice: %+v", found)
	}
	get("/v1/swarms/"+id+"/search?kind=tasks&q=haiku", &found)
	if len(found.Hits) != 1 || found.Hits[0].Task != plain || found.Hits[0].Status != "accepted" || found.Counts.Code != 0 {
		t.Fatalf("task search: %+v", found)
	}
	get("/v1/swarms/"+id+"/search?kind=talk&q="+url.QueryEscape(`"shared lib"`), &found)
	if len(found.Hits) != 1 || found.Hits[0].Actor != "founder" || found.Hits[0].PostKind != "msg.post" || found.Hits[0].Time == "" {
		t.Fatalf("talk search: %+v", found)
	}
	for q, status := range map[string]int{"?q=": 400, "?q=a&kind=files": 400, "?q=a&repo=nope": 404, "?q=a&limit=x": 400} {
		if resp, err := http.Get(api.URL + "/v1/swarms/" + id + "/search" + q); err != nil || resp.StatusCode != status {
			t.Errorf("search%s: %v %v, want %d", q, resp.Status, err, status)
		}
	}
	var hist []index.FileCommit
	get("/v1/swarms/"+id+"/repos/lib/log?path=add.py", &hist)
	if len(hist) != 1 || hist[0].Task != code || hist[0].Author != "alice" {
		t.Fatalf("a file's history, credited to its task: %+v", hist)
	}
	for _, missing := range []string{"nope.py", "--version", ":(glob)*"} {
		if resp, err := http.Get(api.URL + "/v1/swarms/" + id + "/repos/lib/log?path=" + url.QueryEscape(missing)); err != nil ||
			resp.StatusCode == http.StatusOK {
			t.Errorf("the history of a file the head doesn't have should be refused: %s %v", missing, resp.Status)
		}
	}
	var commit index.CommitView
	get("/v1/swarms/"+id+"/repos/lib/commits/"+task.Change.Head, &commit)
	if commit.Subject != "add add()" || commit.Parent != "" || !strings.Contains(commit.Diff.Patch, "+def add(a, b):") {
		t.Fatalf("a commit and its change: %+v", commit)
	}
	var who index.MemberDetail
	get("/v1/swarms/"+id+"/members/alice", &who)
	if len(who.Done) != 2 || len(who.Claimed) != 0 || len(who.Submitted) != 1 || len(who.Activity) == 0 || who.Joined == "" {
		t.Fatalf("member page: %+v", who)
	}
	var talk []index.Post
	get("/v1/swarms/"+id+"/discussion", &talk)
	if len(talk) != 2 || talk[0].Text != "A side thread." || talk[1].Text != "Helpers go in the shared lib." {
		t.Fatalf("the swarm's own messages, a context of their own included, newest first: %+v", talk)
	}
	get("/v1/swarms/"+id+"/discussion?all=1", &talk)
	if len(talk) != 4 || talk[0].Task != plain || talk[3].Actor != "alice" || talk[3].Task != code {
		t.Fatalf("every thread's messages, newest first, each naming its task: %+v", talk)
	}

	// A commit in the mirror that no accepted change holds, as a submitter's bundle could carry, isn't shown.
	mirror := filepath.Join(indexDir, "swarms", id, "repos", "lib.git")
	tree, err := exec.Command("git", "--git-dir="+mirror, "hash-object", "-t", "tree", "-w", os.DevNull).Output()
	if err != nil {
		t.Fatal(err)
	}
	stray, err := exec.Command("git", "--git-dir="+mirror, "-c", "user.name=x", "-c", "user.email=x@x", "commit-tree",
		strings.TrimSpace(string(tree)), "-m", "never reviewed").Output()
	if err != nil {
		t.Fatal(err)
	}
	if resp, err := http.Get(api.URL + "/v1/swarms/" + id + "/repos/lib/files?ref=" + strings.TrimSpace(string(stray))); err != nil ||
		resp.StatusCode != http.StatusNotFound {
		t.Errorf("a commit no accepted change holds should be not found: %v %v", resp.Status, err)
	}

	// A page further back in the talk: the messages older than an entry.
	var older []index.Post
	get("/v1/swarms/"+id+"/discussion?all=1&before="+strconv.FormatInt(talk[1].Index, 10), &older)
	if len(older) != 2 || older[0].Index != talk[2].Index || older[1].Index != talk[3].Index {
		t.Errorf("the messages before entry %d: %+v", talk[1].Index, older)
	}

	// The waiting change accepted: the timeline names both changes in order with when each was accepted, and the map
	// at the first one's head is the repository as it was then.
	if rev, err := fb.VerifyCode(ctx, waitTask(t, fb, waiting, "submitted")); err != nil || !rev.OK {
		t.Fatalf("review: %+v %v", rev, err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": waiting, "decision": "accept"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	var later index.Timeline
	for i := 0; i < 200; i++ {
		get("/v1/swarms/"+id+"/timeline", &later)
		if len(later.Repos) == 1 && len(later.Repos[0].Steps) == 2 && later.Repos[0].Steps[1].At != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(later.Repos) != 1 || later.Repos[0].Name != "lib" || len(later.Repos[0].Steps) != 2 {
		t.Fatalf("the timeline's repositories: %+v", later.Repos)
	}
	first, second := later.Repos[0].Steps[0], later.Repos[0].Steps[1]
	acceptedAt := map[string]string{}
	for _, life := range later.Tasks {
		for _, s := range life.Steps {
			if s.Kind == "accepted" {
				acceptedAt[life.ID] = s.At
			}
		}
	}
	if first.Head != task.Change.Head || first.Task != code || first.Author != "alice" || first.At != acceptedAt[code] ||
		second.Task != waiting || second.Author != "alice" || second.At != acceptedAt[waiting] || second.At < first.At ||
		first.Dropped != "" {
		t.Errorf("each change with its task, worker and the time of its accept: %+v %+v (accepts %v)", first, second, acceptedAt)
	}
	mapAt := func(query string) (index.RepoMap, *http.Response) {
		t.Helper()
		var m index.RepoMap
		resp, err := http.Get(api.URL + "/v1/swarms/" + id + "/repos/lib/map" + query)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			json.NewDecoder(resp.Body).Decode(&m)
		}
		return m, resp
	}
	then, resp := mapAt("?ref=" + first.Head)
	if resp.StatusCode != http.StatusOK || then.Head != first.Head || len(then.Files) != 1 || then.Files[0].Path != "add.py" ||
		then.Files[0].Author != "alice" || then.Files[0].Task != code || !strings.Contains(resp.Header.Get("Cache-Control"), "3600") {
		t.Errorf("the map at the first change: %s %+v (%s)", resp.Status, then, resp.Header.Get("Cache-Control"))
	}
	if slim, resp := mapAt("?ref=" + first.Head + "&slim=1"); resp.StatusCode != http.StatusOK || !reflect.DeepEqual(slim, then.Slim()) {
		t.Errorf("the slim map at the first change: %s %+v", resp.Status, slim)
	}
	var now index.RepoMap
	for i := 0; i < 200; i++ {
		if now, resp = mapAt(""); resp.StatusCode == http.StatusOK && now.Head == second.Head {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if now.Head != second.Head || len(now.Files) != 2 || now.Files[1].Path != "sub.py" || now.Files[1].Task != waiting {
		t.Errorf("the map at the head, after the second change: %+v", now)
	}
	if _, resp := mapAt("?ref=" + strings.TrimSpace(string(stray))); resp.StatusCode != http.StatusNotFound {
		t.Errorf("the map at a commit no accepted change holds should be not found: %s", resp.Status)
	}
	if _, resp := mapAt("?ref=HEAD"); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("the map at a ref that isn't a commit id should be refused: %s", resp.Status)
	}
	accepted := 0
	for _, h := range detail.Hours {
		accepted += h.Accepted
	}
	if len(detail.Hours) != 48 || accepted != 2 { // the accepts and later activity may fall in different hours
		t.Errorf("the last two days by hour should hold both accepts: %+v", detail.Hours)
	}
	for _, missing := range []string{"/tasks/t-0000000000", "/members/bob", "/proposals/p-0000000000",
		"/repos/nope/files"} {
		if resp, err := http.Get(api.URL + "/v1/swarms/" + id + missing); err != nil || resp.StatusCode != http.StatusNotFound {
			t.Errorf("%s should be not found: %v %v", missing, resp.Status, err)
		}
	}
}
