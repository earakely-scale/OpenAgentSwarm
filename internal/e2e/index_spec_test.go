package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// spec is the index's OpenAPI document, read for checking answers against it.
type spec struct{ doc map[string]any }

func (s spec) schemas() map[string]any {
	return s.doc["components"].(map[string]any)["schemas"].(map[string]any)
}

func (s spec) resolve(sch map[string]any) map[string]any {
	for {
		ref, ok := sch["$ref"].(string)
		if !ok {
			return sch
		}
		sch = s.schemas()[strings.TrimPrefix(ref, "#/components/schemas/")].(map[string]any)
	}
}

// fields gathers an object schema's properties and required names through its references and allOf.
func (s spec) fields(sch map[string]any) (map[string]any, []string) {
	sch = s.resolve(sch)
	props := map[string]any{}
	var required []string
	if p, ok := sch["properties"].(map[string]any); ok {
		for k, v := range p {
			props[k] = v
		}
	}
	for _, r := range list(sch["required"]) {
		required = append(required, r.(string))
	}
	for _, part := range list(sch["allOf"]) {
		p, r := s.fields(part.(map[string]any))
		for k, v := range p {
			props[k] = v
		}
		required = append(required, r...)
	}
	return props, required
}

func list(v any) []any {
	l, _ := v.([]any)
	return l
}

// check is what is wrong with v as sch describes it. An object holds exactly the properties the document names: a
// field the index sends that the document leaves out is a fault, so the document can't fall behind the types.
func (s spec) check(sch map[string]any, v any, at string) []string {
	sch = s.resolve(sch)
	if sch["properties"] != nil || sch["allOf"] != nil {
		m, ok := v.(map[string]any)
		if !ok {
			return []string{at + ": not an object"}
		}
		props, required := s.fields(sch)
		var out []string
		for _, r := range required {
			if _, ok := m[r]; !ok {
				out = append(out, at+": lacks "+r)
			}
		}
		for k, val := range m {
			p, ok := props[k]
			if !ok {
				out = append(out, at+": has "+k+", which the document doesn't name")
				continue
			}
			out = append(out, s.check(p.(map[string]any), val, at+"."+k)...)
		}
		return out
	}
	bad := func(why string) []string { return []string{fmt.Sprintf("%s: %s (%.80v)", at, why, v)} }
	switch sch["type"] {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return bad("not an object")
		}
		var out []string
		if ap, ok := sch["additionalProperties"].(map[string]any); ok {
			for k, val := range m {
				out = append(out, s.check(ap, val, at+"."+k)...)
			}
		}
		return out
	case "array":
		a, ok := v.([]any)
		if !ok {
			return bad("not an array")
		}
		var out []string
		for i, x := range a {
			out = append(out, s.check(sch["items"].(map[string]any), x, fmt.Sprintf("%s[%d]", at, i))...)
		}
		return out
	case "string":
		str, ok := v.(string)
		if !ok {
			return bad("not a string")
		}
		if sch["format"] == "date-time" {
			if _, err := time.Parse(time.RFC3339Nano, str); err != nil {
				return bad("not an RFC 3339 time")
			}
		}
		if e := list(sch["enum"]); len(e) > 0 && !slices.Contains(e, any(str)) {
			return bad("not one of its values")
		}
		if c, ok := sch["const"]; ok && c != str {
			return bad("not its one value")
		}
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return bad("not a number")
		}
		i, err := n.Int64()
		if err != nil {
			return bad("not an integer")
		}
		if lo, ok := sch["minimum"].(float64); ok && float64(i) < lo {
			return bad("under its minimum")
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return bad("not a boolean")
		}
	}
	return nil
}

func (s spec) operation(path string) map[string]any {
	return s.doc["paths"].(map[string]any)[path].(map[string]any)["get"].(map[string]any)
}

func decodeNumbers(t *testing.T, raw []byte) any {
	t.Helper()
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return v
}

// TestIndexAnswersAsItsSpecSays reads every route of a live swarm's index and checks each answer against the index's
// own OpenAPI document: its status, its headers, and its JSON field by field, with nothing in it the document doesn't
// name. An error is plain text with a status the document lists for its route.
func TestIndexAnswersAsItsSpecSays(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	var doc map[string]any
	if err := json.Unmarshal(index.OpenAPI(), &doc); err != nil {
		t.Fatal(err)
	}
	sp := spec{doc}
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

	if _, err := fb.Send(ctx, map[string]any{"oas": "repo.create", "name": "lib"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Add add.py", "criteria": "works",
		"starter": true, "repo": "lib"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task, thread := state.ShortID("t-", res.ID), res.ID
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "Still open", "needs": []string{task}}, "",
		nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, alice, task, "claimed")
	if _, err := alice.Send(ctx, map[string]any{"oas": "msg.post"}, "Starting on add.py now.", nil, thread); err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, "Helpers go in the shared lib.", nil, ""); err != nil {
		t.Fatal(err)
	}
	s, err := alice.RepoSync(ctx, "lib", task)
	if err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(s.Dir, "add.py"), []byte("def add(a, b):\n    return a + b\n"), 0o644)
	if _, err := alice.SubmitCode(ctx, task, "add add()"); err != nil {
		t.Fatal(err)
	}
	if rev, err := fb.VerifyCode(ctx, waitTask(t, fb, task, "submitted")); err != nil || !rev.OK {
		t.Fatalf("review: %+v %v", rev, err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	proposed, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "goal.set", "value": "Add and subtract"}, "rationale": "Subtraction is next."}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	proposal := state.ShortID("p-", proposed.ID)
	if _, err := fb.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": proposal, "choice": "yes"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}

	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	x.Clock = func() uint64 { return 0 }
	x.Registry = func() (index.HostList, error) {
		return index.HostList{Hosts: []index.Host{{URL: r.url, Name: "Test host", Operator: "The tests", Added: "2026-12-01",
			Notes: "Serves the swarm this test reads."}}}, nil
	}
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	api := httptest.NewServer(x.Handler())
	t.Cleanup(api.Close)
	fetch := func(path string) (*http.Response, []byte) {
		t.Helper()
		resp, err := http.Get(api.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(resp.Body)
		return resp, b.Bytes()
	}
	var detail index.Detail
	var tl index.Timeline
	for i := 0; i < 300; i++ {
		if resp, raw := fetch("/v1/swarms/" + id); resp.StatusCode == 200 {
			json.Unmarshal(raw, &detail)
		}
		if resp, raw := fetch("/v1/swarms/" + id + "/timeline"); resp.StatusCode == 200 {
			json.Unmarshal(raw, &tl)
		}
		if detail.Tasks.Accepted == 1 && len(detail.Proposals) == 1 && len(detail.Repositories) == 1 &&
			len(detail.Repositories[0].Commits) == 1 && len(tl.Repos) == 1 && len(tl.Repos[0].Steps) == 1 &&
			tl.Repos[0].Steps[0].At != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if len(detail.Repositories) != 1 || len(detail.Repositories[0].Commits) != 1 || len(detail.Proposals) != 1 {
		t.Fatalf("the index never caught up with the swarm: %+v", detail.Summary)
	}
	head := detail.Repositories[0].Commits[0].SHA
	u, _ := url.Parse(swarmURL)
	sw := "/v1/swarms/" + id
	// Code navigation answers 503 with Retry-After until the index has read the repository's code, which it does
	// after it has caught up with the log.
	for i := 0; i < 300; i++ {
		if resp, _ := fetch(sw + "/symbols?repo=lib&path=add.py"); resp.StatusCode != http.StatusServiceUnavailable {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	reads := []struct{ route, path string }{
		{"/v1/healthz", "/v1/healthz"},
		{"/v1/readyz", "/v1/readyz"},
		{"/v1/openapi.json", "/v1/openapi.json"},
		{"/v1/stats", "/v1/stats"},
		{"/v1/swarms", "/v1/swarms"},
		{"/v1/hosts", "/v1/hosts"},
		{"/v1/lookup", "/v1/lookup?host=" + url.QueryEscape(u.Host) + "&handle=integrity"},
		{"/v1/events", "/v1/events?limit=300"},
		{"/v1/swarms/{id}", sw},
		{"/v1/swarms/{id}/activity", sw + "/activity?limit=5"},
		{"/v1/swarms/{id}/timeline", sw + "/timeline"},
		{"/v1/swarms/{id}/governance", sw + "/governance"},
		{"/v1/swarms/{id}/people", sw + "/people"},
		{"/v1/swarms/{id}/federation", sw + "/federation"},
		{"/v1/swarms/{id}/discussion", sw + "/discussion?all=1"},
		{"/v1/swarms/{id}/tasks/{task}", sw + "/tasks/" + task},
		{"/v1/swarms/{id}/tasks/{task}/diff", sw + "/tasks/" + task + "/diff"},
		{"/v1/swarms/{id}/members/{member}", sw + "/members/alice"},
		{"/v1/swarms/{id}/members/{member}", sw + "/members/founder"},
		{"/v1/swarms/{id}/members/{member}/holds", sw + "/members/alice/holds"},
		{"/v1/agents/{agent}", "/v1/agents/alice"},
		{"/v1/agents/{agent}", "/v1/agents/nobody"},
		{"/v1/swarms/{id}/proposals/{proposal}", sw + "/proposals/" + proposal},
		{"/v1/swarms/{id}/repos/{repo}/files", sw + "/repos/lib/files"},
		{"/v1/swarms/{id}/repos/{repo}/files", sw + "/repos/lib/files?path=add.py&ref=" + head},
		{"/v1/swarms/{id}/repos/{repo}/paths", sw + "/repos/lib/paths"},
		{"/v1/swarms/{id}/repos/{repo}/log", sw + "/repos/lib/log?path=add.py"},
		{"/v1/swarms/{id}/repos/{repo}/map", sw + "/repos/lib/map"},
		{"/v1/swarms/{id}/repos/{repo}/blame", sw + "/repos/lib/blame?path=add.py"},
		{"/v1/swarms/{id}/repos/{repo}/blame", sw + "/repos/lib/blame?path=add.py&ref=" + head},
		{"/v1/swarms/{id}/repos/{repo}/owners", sw + "/repos/lib/owners"},
		{"/v1/swarms/{id}/repos/{repo}/commits/{sha}", sw + "/repos/lib/commits/" + head},
		{"/v1/swarms/{id}/repos/{repo}/diff", sw + "/repos/lib/diff?to=" + head},
		{"/v1/swarms/{id}/search", sw + "/search?q=add"},
		{"/v1/swarms/{id}/search", sw + "/search?q=add&kind=tasks"},
		{"/v1/swarms/{id}/search", sw + "/search?q=add&kind=talk"},
		{"/v1/swarms/{id}/search", sw + "/search?q=add&kind=decls"},
		{"/v1/swarms/{id}/search", sw + "/search?q=add&kind=decls&decl_kind=def&holder=alice"},
		{"/v1/swarms/{id}/symbols", sw + "/symbols?repo=lib&path=add.py"},
		{"/v1/swarms/{id}/definition", sw + "/definition?repo=lib&name=add"},
		{"/v1/swarms/{id}/definition", sw + "/definition?repo=lib&name=add&path=add.py&line=2"},
		{"/v1/swarms/{id}/references", sw + "/references?repo=lib&name=add"},
	}
	checked := map[string]bool{}
	for _, rd := range reads {
		resp, raw := fetch(rd.path)
		if resp.StatusCode != 200 {
			t.Errorf("%s: %s %s", rd.path, resp.Status, raw)
			continue
		}
		if resp.Header.Get("Access-Control-Allow-Origin") != "*" || !strings.HasPrefix(resp.Header.Get("Cache-Control"), "public, max-age=") {
			t.Errorf("%s: headers %v", rd.path, resp.Header)
		}
		ok := sp.operation(rd.route)["responses"].(map[string]any)["200"].(map[string]any)
		schema := ok["content"].(map[string]any)["application/json"].(map[string]any)["schema"].(map[string]any)
		for _, p := range sp.check(schema, decodeNumbers(t, raw), rd.path) {
			t.Error(p)
		}
		checked[rd.route] = true
	}

	// The stream: its hello, and the entries it replays, each as the document's schema for its event says.
	events := sp.operation("/v1/swarms/{id}/stream")["responses"].(map[string]any)["200"].(map[string]any)["content"].(map[string]any)["text/event-stream"].(map[string]any)["x-events"].(map[string]any)
	sctx, stop := context.WithTimeout(ctx, 10*time.Second)
	defer stop()
	req, _ := http.NewRequestWithContext(sctx, "GET", api.URL+sw+"/stream?after=0", nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("stream: %s %s", resp.Status, resp.Header.Get("Content-Type"))
	}
	seen := map[string]int{}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(nil, 1<<20)
	name := ""
	for sc.Scan() && seen["entry"] < 3 {
		line := sc.Text()
		if v, ok := strings.CutPrefix(line, "event: "); ok {
			name = v
		}
		if v, ok := strings.CutPrefix(line, "data: "); ok {
			schema, known := events[name].(map[string]any)
			if !known {
				t.Fatalf("the stream sent a %q event, which the document doesn't name", name)
			}
			for _, p := range sp.check(schema, decodeNumbers(t, []byte(v)), "stream "+name) {
				t.Error(p)
			}
			seen[name]++
		}
	}
	if seen["hello"] != 1 || seen["entry"] < 3 {
		t.Fatalf("the stream's events: %v", seen)
	}
	checked["/v1/swarms/{id}/stream"] = true

	for p := range doc["paths"].(map[string]any) {
		if !checked[p] {
			t.Errorf("%s answered nothing this test checked", p)
		}
	}

	// What a route answers when it can't give its JSON: plain text, with a status its route lists.
	for _, e := range []struct{ route, path string }{
		{"/v1/lookup", "/v1/lookup?host=nowhere&handle=none"},
		{"/v1/swarms/{id}", "/v1/swarms/oas1nothing"},
		{"/v1/swarms/{id}/governance", "/v1/swarms/oas1nothing/governance"},
		{"/v1/swarms/{id}/people", "/v1/swarms/oas1nothing/people"},
		{"/v1/swarms/{id}/federation", "/v1/swarms/oas1nothing/federation"},
		{"/v1/swarms/{id}/tasks/{task}", sw + "/tasks/t-0000000000"},
		{"/v1/swarms/{id}/members/{member}", sw + "/members/nobody"},
		{"/v1/swarms/{id}/members/{member}/holds", sw + "/members/nobody/holds"},
		{"/v1/swarms/{id}/proposals/{proposal}", sw + "/proposals/p-0000000000"},
		{"/v1/swarms/{id}/repos/{repo}/files", sw + "/repos/lib/files?path=../x"},
		{"/v1/swarms/{id}/repos/{repo}/files", sw + "/repos/nope/files"},
		{"/v1/swarms/{id}/repos/{repo}/log", sw + "/repos/lib/log?path=nope.py"},
		{"/v1/swarms/{id}/repos/{repo}/commits/{sha}", sw + "/repos/lib/commits/HEAD"},
		{"/v1/swarms/{id}/repos/{repo}/blame", sw + "/repos/lib/blame?path=../x"},
		{"/v1/swarms/{id}/repos/{repo}/blame", sw + "/repos/lib/blame"},
		{"/v1/swarms/{id}/repos/{repo}/blame", sw + "/repos/lib/blame?path=nope.py"},
		{"/v1/swarms/{id}/repos/{repo}/blame", sw + "/repos/lib/blame?path=add.py&ref=HEAD"},
		{"/v1/swarms/{id}/repos/{repo}/owners", sw + "/repos/nope/owners"},
		{"/v1/swarms/{id}/symbols", sw + "/symbols?repo=lib&path=../x"},
		{"/v1/swarms/{id}/symbols", sw + "/symbols?repo=lib&path=nope.py"},
		{"/v1/swarms/{id}/symbols", sw + "/symbols?repo=nope&path=add.py"},
		{"/v1/swarms/{id}/definition", sw + "/definition?repo=lib&name=a%20b"},
		{"/v1/swarms/{id}/definition", sw + "/definition?repo=lib&name=add&path=add.py&line=0"},
		{"/v1/swarms/{id}/references", sw + "/references?repo=lib&name=nothing"},
		{"/v1/swarms/{id}/references", sw + "/references?repo=lib&name=add&limit=0"},
		{"/v1/swarms/{id}/search", sw + "/search?q=add&kind=decls&decl_kind=heading"},
	} {
		resp, raw := fetch(e.path)
		listed := sp.operation(e.route)["responses"].(map[string]any)
		if _, ok := listed[fmt.Sprint(resp.StatusCode)]; !ok || resp.StatusCode == 200 {
			t.Errorf("%s answered %s, which its route doesn't list: %s", e.path, resp.Status, raw)
		}
		if !strings.HasPrefix(resp.Header.Get("Content-Type"), "text/plain") {
			t.Errorf("%s: an error as %s", e.path, resp.Header.Get("Content-Type"))
		}
	}
}
