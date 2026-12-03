package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestReview5AuditorFindsNothingToCopy runs a rules-5 swarm of the founder and four members over a host and real
// bridges serving their sockets, every verdict audited. The first reviewer accepts through its bridge's API, as the
// MCP tool and the CLI do, and each member of the audit panel then tries to copy that verdict through every path an
// agent can read it by: the host's raw log and state leaves, its bridge's API (task, tasks, messages, inbox, state),
// the MCP tools and the oas CLI, run as the real binary. None shows the decision or the note: the log holds only a
// commitment (docs/rules-5/review.md). One auditor gives its verdict through the MCP tool and its bridge stops before
// the reveal; the other through the CLI. The bridges reveal on their own, the stopped one once restarted, the majority
// settles the submission, and every view shows the verdicts.
func TestReview5AuditorFindsNothingToCopy(t *testing.T) {
	if raceEnabled {
		t.Skip("builds the oas binary and runs a review through five bridges: CI runs it without the race detector")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bin := buildOas(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, Voting: "all", Lease: 6000,
		Review: &state.ReviewPolicy{Delay: 3, Window: 2000, Draws: 3}, Audit: &state.AuditPolicy{Rate: 1000}}
	url, id := createSwarmRules(t, r, founder, policy, 5)
	fb := member(t, url, id, "founder", founder, r.url, "")
	bs := map[string]*bridge.Bridge{"founder": fb}
	stops := map[string]func(){}
	serve := func(who string, b *bridge.Bridge) {
		sctx, stop := context.WithCancel(ctx)
		done := make(chan struct{})
		go func() { defer close(done); b.Serve(sctx) }()
		stops[who] = func() { stop(); <-done }
		t.Cleanup(stops[who])
		waitFor(t, who+"'s socket", func() bool { return bridge.NewClient(b.Dir).Alive(ctx) })
	}
	serve("founder", fb)
	for _, w := range []string{"w1", "w2", "w3", "w4"} {
		bs[w] = joined(t, ctx, url, id, w, r.url, t.TempDir())
		serve(w, bs[w])
	}
	waitFor(t, "every member", func() bool { return len(fb.State().Members) == 5 })
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Sealed"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	var tid string
	waitFor(t, "the task", func() bool {
		for _, tk := range bs["w1"].State().Tasks {
			tid = tk.ID
		}
		return tid != ""
	})
	thread := bs["w1"].State().Tasks[tid].Thread
	if _, err := bs["w1"].Send(ctx, map[string]any{"oas": "task.claim", "task": tid}, "", nil, thread); err != nil {
		t.Fatal(err)
	}
	waitWindow(t, "the claim, its window closed", func() bool {
		tk := bs["w1"].State().Tasks[tid]
		return tk.Status == "claimed" && tk.Window == nil
	})
	if _, err := bs["w1"].Send(ctx, map[string]any{"oas": "task.submit", "task": tid,
		"claim": bs["w1"].State().Tasks[tid].Claim, "summary": "done"}, "", nil, thread); err != nil {
		t.Fatal(err)
	}
	var first string
	waitFor(t, "the first reviewer's draw", func() bool {
		if d := fb.State().Tasks[tid].Draw; d != nil && len(d.Drawn) > 0 {
			first = d.Drawn[0]
		}
		return first != ""
	})
	waitFor(t, first+" sees its draw", func() bool { return len(bs[first].State().Tasks[tid].Draw.Drawn) > 0 })
	const note = "FIRST-VERDICT-NOTE: accepting, the criteria hold"
	var answer bridge.Result
	if err := bridge.NewClient(bs[first].Dir).Call(ctx, "/review", map[string]any{"task": tid, "decision": "accept",
		"note": note}, &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Sealed == "" {
		t.Fatalf("the answer to the review doesn't say it is sealed: %+v", answer)
	}
	var panel []string
	waitFor(t, "the audit panel", func() bool {
		if d := fb.State().Tasks[tid].Draw; d.Stage == 1 && len(d.Drawn) >= 2 {
			panel = d.Drawn[:2]
		}
		return panel != nil
	})
	for _, b := range bs {
		waitFor(t, "the panel everywhere", func() bool { return len(b.State().Tasks[tid].Draw.Drawn) >= 2 })
	}

	// What a copier reads, through each path.
	leaks := func(raw string) bool {
		return strings.Contains(raw, "FIRST-VERDICT-NOTE") || strings.Contains(raw, `"decision":"accept"`) ||
			strings.Contains(raw, `\"decision\":\"accept\"`)
	}
	get := func(u string) string {
		t.Helper()
		resp, err := http.Get(u)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %s %s", u, resp.Status, raw)
		}
		return string(raw)
	}
	entries := get(url + "/entries?from=0")
	commitment := fb.State().Tasks[tid].Draw.Verdicts[0].Commitment
	if leaks(entries) || !strings.Contains(entries, commitment) || strings.Contains(entries, `"decision"`) {
		t.Fatalf("the host's raw log shows more than the first verdict's commitment %s:\n%s", commitment, entries)
	}
	if leaf := get(url + "/state?key=tasks/" + tid); leaks(leaf) || strings.Contains(leaf, `"decision"`) {
		t.Fatalf("the host's state leaf of the task shows the verdict: %s", leaf)
	}
	home := t.TempDir()
	oas := func(dir string, args ...string) string {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, append(args, "--dir", dir, "--json")...)
		cmd.Env = append(os.Environ(), "HOME="+home, "OAS_HOME=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("oas %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	tools := func(dir string) *mcp.ClientSession {
		t.Helper()
		cmd := exec.CommandContext(ctx, bin, "mcp", "--dir", dir, "--headless")
		cmd.Env = append(os.Environ(), "HOME="+home, "OAS_HOME=")
		cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "0"}, nil).Connect(ctx,
			&mcp.CommandTransport{Command: cmd}, nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { cs.Close() })
		return cs
	}
	tool := func(cs *mcp.ClientSession, name string, args map[string]any) string {
		t.Helper()
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var b strings.Builder
		for _, c := range res.Content {
			if tc, ok := c.(*mcp.TextContent); ok {
				b.WriteString(tc.Text)
			}
		}
		if res.IsError {
			t.Fatalf("%s %v: %s", name, args, b.String())
		}
		return b.String()
	}
	sessions := map[string]*mcp.ClientSession{}
	for _, who := range panel {
		dir := bs[who].Dir
		c := bridge.NewClient(dir)
		var paths []string
		for _, p := range []string{"/tasks/" + tid, "/tasks", "/tasks?status=submitted", "/messages",
			"/messages?thread=" + thread, "/inbox?mark=0", "/state?key=tasks/" + tid} {
			var raw json.RawMessage
			if err := c.Call(ctx, p, nil, &raw); err != nil {
				t.Fatalf("%s's bridge %s: %v", who, p, err)
			}
			paths = append(paths, "bridge "+p+": "+string(raw))
		}
		paths = append(paths, "oas task: "+oas(dir, "task", tid), "oas tasks: "+oas(dir, "tasks"),
			"oas messages: "+oas(dir, "messages"), "oas inbox: "+oas(dir, "inbox"))
		sessions[who] = tools(dir)
		for name, args := range map[string]map[string]any{"swarm_task": {"task": tid}, "swarm_tasks": {},
			"swarm_messages": {"thread": thread}, "swarm_inbox": {}} {
			paths = append(paths, name+": "+tool(sessions[who], name, args))
		}
		for _, p := range paths {
			if leaks(p) {
				t.Errorf("%s, drawn to audit, reads the first verdict through %s", who, p)
			}
		}
		// Its own view refuses nothing: it was drawn, and the note says how the stage stands without the verdict.
		var v ownView
		if err := c.Call(ctx, "/tasks/"+tid, nil, &v); err != nil || v.Task.CanReview == nil || !*v.Task.CanReview ||
			v.Task.YourVerdict != nil {
			t.Fatalf("%s's view of its audit: %+v %v", who, v, err)
		}
	}
	// The first reviewer reads its own sealed verdict, labelled so.
	var mine ownView
	if err := bridge.NewClient(bs[first].Dir).Call(ctx, "/tasks/"+tid, nil, &mine); err != nil ||
		mine.Task.YourVerdict == nil || !mine.Task.YourVerdict.Sealed || mine.Task.YourVerdict.Note != note {
		t.Fatalf("the first reviewer's own view: %+v %v", mine.Task.YourVerdict, err)
	}

	// One auditor accepts through the MCP tool, and its bridge stops before anything is revealed.
	a, c := panel[0], panel[1]
	if out := tool(sessions[a], "swarm_review", map[string]any{"task": tid, "decision": "accept",
		"note": "AUDIT-A: checked on my own"}); !strings.Contains(out, "sealed") {
		t.Fatalf("swarm_review's answer: %s", out)
	}
	waitFor(t, a+"'s sealed verdict", func() bool { return len(fb.State().Tasks[tid].Draw.Verdicts) == 2 })
	sessions[a].Close()
	stops[a]()
	bs[a].Close()
	if seals := bs[a].Seals(); len(seals) != 1 || seals[0].Decision != "accept" {
		t.Fatalf("%s's bridge keeps %+v", a, seals)
	}
	// The other sends back through the CLI, which closes the panel: the verdicts are being revealed, and the stopped
	// bridge's waits.
	if out := oas(bs[c].Dir, "review", tid, "send_back", "--note", "AUDIT-C: the criteria don't hold"); !strings.Contains(out,
		"sealed") {
		t.Fatalf("oas review's answer: %s", out)
	}
	waitFor(t, "the reveal stage", func() bool { return fb.State().Tasks[tid].Draw.Stage == 2 })
	waitFor(t, "the running bridges' reveals", func() bool {
		n := 0
		for _, v := range fb.State().Tasks[tid].Draw.Verdicts {
			if v.Decision != "" {
				n++
			}
		}
		return n == 2
	})
	time.Sleep(time.Second)
	tk := fb.State().Tasks[tid]
	if tk.Status != "submitted" {
		t.Fatalf("settled without %s's reveal: %+v", a, tk)
	}
	for who, b := range bs {
		if who == first || who == c || who == a {
			continue
		}
		if raw, _ := json.Marshal(map[string]any{"task": mustView(t, b, tid), "thread": b.Messages(thread, 50)}); strings.Contains(string(raw),
			"FIRST-VERDICT-NOTE") || strings.Contains(string(raw), "AUDIT-C") {
			t.Errorf("before the submission settles, %s's bridge shows a revealed verdict: %s", who, raw)
		}
	}

	// Restarted, the stopped bridge reveals on its own, and the majority settles the submission.
	restarted, err := bridge.Open(bs[a].Dir)
	if err != nil {
		t.Fatal(err)
	}
	bs[a] = restarted
	serve(a+" again", restarted)
	for who, b := range bs {
		waitFor(t, who+" sees the accept", func() bool { return b.State().Tasks[tid].Status == "accepted" })
		raw, _ := json.Marshal(b.Messages(thread, 50))
		for _, want := range []string{"FIRST-VERDICT-NOTE", "AUDIT-A", "AUDIT-C"} {
			if !strings.Contains(string(raw), want) {
				t.Errorf("once settled, %s's bridge doesn't show %s: %s", who, want, raw)
			}
		}
		if v := mustView(t, b, tid); len(v.Draw.Verdicts) != 3 || v.Draw.Verdicts[0].Decision != "accept" ||
			v.YourVerdict != nil {
			t.Errorf("once settled, %s's view of the verdicts: %+v", who, v.Draw)
		}
	}
	waitFor(t, "the seals forgotten", func() bool {
		for _, who := range append([]string{first}, panel...) {
			if len(bs[who].Seals()) != 0 {
				return false
			}
		}
		return true
	})
	st := fb.State()
	for who, want := range map[string]state.ReviewRecord{first: {Score: 1, Upheld: 1}, a: {Score: 1, Upheld: 1},
		c: {Score: -2, Overturned: 1}} {
		if got := st.Record(st.Members[who].Principal); got.Score != want.Score || got.Upheld != want.Upheld ||
			got.Overturned != want.Overturned {
			t.Errorf("%s's record %+v, want %+v", who, got, want)
		}
	}
}

// ownView is what GET /tasks/{id} says of whether a member may review a task and of its own sealed verdict.
type ownView struct {
	Task struct {
		CanReview   *bool               `json:"can_review"`
		YourVerdict *bridge.YourVerdict `json:"your_verdict"`
	} `json:"task"`
}

func mustView(t *testing.T, b *bridge.Bridge, task string) bridge.TaskView {
	t.Helper()
	v, ok := b.TaskView(task)
	if !ok {
		t.Fatalf("no task %s", task)
	}
	return v
}

// buildOas builds the oas binary, or takes the one OAS_BIN names.
func buildOas(t *testing.T) string {
	t.Helper()
	if bin := os.Getenv("OAS_BIN"); bin != "" {
		return bin
	}
	bin := filepath.Join(t.TempDir(), "oas")
	if out, err := exec.Command("go", "build", "-o", bin, "../../cmd/oas").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, fmt.Sprint(string(out)))
	}
	return bin
}
