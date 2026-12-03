package index

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// provRepo is a working repository whose .git folder the tests read as a mirror.
type provRepo struct {
	t   *testing.T
	dir string
}

func newProvRepo(t *testing.T) *provRepo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("needs git")
	}
	p := &provRepo{t, t.TempDir()}
	p.git("init", "-q", "-b", "main")
	return p
}

func (p *provRepo) git(args ...string) string { return run(p.t, p.dir, args...) }

// commit writes files ("" removes one) and commits them with msg, answering the commit.
func (p *provRepo) commit(msg string, files map[string]string) string {
	p.t.Helper()
	for path, text := range files {
		full := filepath.Join(p.dir, filepath.FromSlash(path))
		if text == "" {
			os.Remove(full)
			continue
		}
		os.MkdirAll(filepath.Dir(full), 0o755)
		if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
			p.t.Fatal(err)
		}
	}
	p.git("add", "-A")
	p.git("commit", "-q", "--allow-empty", "-m", msg)
	return p.git("rev-parse", "HEAD")
}

func (p *provRepo) mirror() string { return filepath.Join(p.dir, ".git") }

// lines is a file's text from its lines.
func lines(ls ...string) string { return strings.Join(ls, "\n") + "\n" }

// provSwarm is a swarm's state and thread log naming each step's task, worker and reviewer.
type provSwarm struct {
	st    *state.State
	l     threadLog
	entry int64
}

func newProvSwarm() *provSwarm {
	s := &provSwarm{st: &state.State{SwarmID: "s", Tasks: map[string]*state.Task{}, Members: map[string]*state.Member{},
		Repos: map[string]*state.Repo{"lib": {Name: "lib", Steps: []state.RepoStep{}}}}}
	s.l.init()
	for _, m := range []struct{ id, h string }{{"alice", "claude-code"}, {"bob", "codex"}, {"carol", "hermes"}} {
		s.st.Members[m.id] = &state.Member{ID: m.id, Harness: m.h}
	}
	return s
}

// accept logs a task submitted by worker and accepted by reviewer as the repository's next step from base to head.
func (s *provSwarm) accept(task, title, worker, reviewer, base, head string) {
	thread := "th-" + task
	s.entry += 10
	sub, rev := s.entry, s.entry+1
	s.st.Tasks[task] = &state.Task{ID: task, Title: title, Status: "accepted", Thread: thread, Reviewer: reviewer,
		Submission: &state.Submitted{By: worker, Entry: sub}}
	s.l.threads[thread] = append(s.l.threads[thread],
		&Post{Index: sub, Kind: "task.submit", Actor: worker, Time: roundTime(uint64(sub) * 10)},
		&Post{Index: rev, Kind: "task.review", Decision: "accept", Actor: reviewer, Time: roundTime(uint64(rev) * 10)})
	s.l.ticks = append(s.l.ticks, tickMark{index: rev, round: uint64(sub) * 10}, tickMark{index: rev + 1, round: uint64(rev) * 10})
	r := s.st.Repos["lib"]
	r.Steps = append(r.Steps, state.RepoStep{Base: base, Head: head, Task: task, Entry: sub})
	r.Head = head
}

func (s *provSwarm) changes() []BlameChange { return changesOf(s.st, &s.l, s.st.Repos["lib"]) }

// who is each line's task and commit subject, as a reader of the answer sees it.
func who(t *testing.T, b Blame) []string {
	t.Helper()
	var out []string
	next := 1
	for _, rg := range b.Ranges {
		if rg[0] != next || rg[1] < 1 {
			t.Fatalf("runs must cover the file in order: %v", b.Ranges)
		}
		next += rg[1]
		co := b.Commits[rg[2]]
		task := "none"
		if co.Change != nil {
			ch := b.Changes[*co.Change]
			task = ch.Task + "/" + ch.Author
		}
		for range rg[1] {
			out = append(out, task+" "+co.Subject)
		}
	}
	if next-1 != b.Blamed {
		t.Fatalf("runs cover %d lines of %d blamed", next-1, b.Blamed)
	}
	return out
}

// history makes a repository through four tasks after a commit no task names: one writes a file, one changes two of
// its lines in two commits, one renames it and changes a line, and one merges a branch into its change.
func history(t *testing.T) (*provRepo, *provSwarm, []string) {
	p, s := newProvRepo(t), newProvSwarm()
	seed := p.commit("seed the readme", map[string]string{"README.md": lines("# lib", "seeded")})
	h1 := p.commit("Write Old.lean", map[string]string{"Pkg/Old.lean": lines("one", "two", "three", "four", "five", "six"),
		"notes.md": lines("alice's notes")})
	s.accept("t-1", "Write the basics", "alice", "bob", seed, h1)
	p.commit("Sharpen line two", map[string]string{"Pkg/Old.lean": lines("one", "TWO", "three", "four", "five", "six")})
	h2 := p.commit("Sharpen line three", map[string]string{"Pkg/Old.lean": lines("one", "TWO", "THREE", "four", "five", "six")})
	s.accept("t-2", "Sharpen two lines", "bob", "carol", h1, h2)
	p.git("mv", "Pkg/Old.lean", "Pkg/New.lean")
	h3 := p.commit("Rename to New.lean", map[string]string{"Pkg/New.lean": lines("one", "TWO", "THREE", "four", "FIVE", "six")})
	s.accept("t-3", "Rename the module", "carol", "alice", h2, h3)
	p.git("checkout", "-q", "-b", "side")
	p.commit("Add seven on a branch", map[string]string{"Pkg/New.lean": lines("one", "TWO", "THREE", "four", "FIVE", "six", "seven")})
	p.git("checkout", "-q", "main")
	p.commit("Add a header line", map[string]string{"README.md": lines("# lib", "seeded", "more")})
	p.git("merge", "-q", "--no-ff", "-m", "Merge the branch", "side")
	h4 := p.git("rev-parse", "HEAD")
	s.accept("t-4", "Grow the file", "alice", "carol", h3, h4)
	return p, s, []string{seed, h1, h2, h3, h4}
}

func TestBlameCreditsEachLineToItsTask(t *testing.T) {
	p, s, c := history(t)
	x := &Index{}
	ctx := context.Background()
	head := c[4]
	b, err := x.blameIn(ctx, "s", p.mirror(), "lib", head, head, "Pkg/New.lean", s.changes())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"t-1/alice Write Old.lean", "t-2/bob Sharpen line two", "t-2/bob Sharpen line three", "t-1/alice Write Old.lean",
		"t-3/carol Rename to New.lean", "t-1/alice Write Old.lean", "t-4/alice Add seven on a branch",
	}
	if got := who(t, b); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if b.Lines != 7 || b.Blamed != 7 || b.Skipped != "" || b.Ref != head || b.Path != "Pkg/New.lean" {
		t.Errorf("answer: %+v", b)
	}
	var order []string
	for _, ch := range b.Changes {
		order = append(order, fmt.Sprintf("%s:%d", ch.Task, ch.Lines))
	}
	if strings.Join(order, " ") != "t-1:3 t-2:2 t-3:1 t-4:1" {
		t.Errorf("the changes, as accepted, with their lines: %v", order)
	}
	t2 := b.Changes[1]
	if t2.Title != "Sharpen two lines" || t2.Author != "bob" || t2.Harness != "codex" || t2.Reviewer != "carol" || t2.ReviewerHarness != "hermes" ||
		t2.Base != c[1] || t2.Head != c[2] || t2.Submitted == "" || t2.Accepted == "" || t2.Submitted >= t2.Accepted {
		t.Errorf("a change names its task, worker, harness, reviewer and times: %+v", t2)
	}
	for _, co := range b.Commits {
		before := strings.HasPrefix(co.Subject, "Write") || strings.HasPrefix(co.Subject, "Sharpen")
		if before && co.Path != "Pkg/Old.lean" {
			t.Errorf("a commit from before the rename names the file as it was: %+v", co)
		}
		if !before && co.Path != "" {
			t.Errorf("a commit of the file as it is named now names no other path: %+v", co)
		}
		if co.Time == "" || co.Lines < 1 {
			t.Errorf("a commit has its time and lines: %+v", co)
		}
	}

	r, err := x.blameIn(ctx, "s", p.mirror(), "lib", head, head, "README.md", s.changes())
	if err != nil {
		t.Fatal(err)
	}
	if got := who(t, r); strings.Join(got, "|") != "none seed the readme|none seed the readme|t-4/alice Add a header line" {
		t.Errorf("a commit no task names is credited to none: %v", got)
	}

	old, err := x.blameIn(ctx, "s", p.mirror(), "lib", head, c[2], "Pkg/Old.lean", s.changes())
	if err != nil {
		t.Fatal(err)
	}
	if got := who(t, old); got[1] != "t-2/bob Sharpen line two" || got[4] != "t-1/alice Write Old.lean" || old.Ref != c[2] {
		t.Errorf("a file at an older commit: %v", got)
	}
}

func TestBlameReadsAResetsDroppedChangesApart(t *testing.T) {
	p, s, c := history(t)
	r := s.st.Repos["lib"]
	r.Resets = []state.RepoReset{{Kept: 2, From: c[4], Dropped: append([]state.RepoStep{}, r.Steps[2:]...)}}
	r.Steps, r.Head = r.Steps[:2], c[2]
	for _, task := range []string{"t-3", "t-4"} {
		s.st.Tasks[task].Status, s.st.Tasks[task].Submission, s.st.Tasks[task].Reviewer = "open", nil, ""
	}
	x := &Index{}
	ctx := context.Background()
	b, err := x.blameIn(ctx, "s", p.mirror(), "lib", c[2], c[4], "Pkg/New.lean", s.changes())
	if err != nil {
		t.Fatal(err)
	}
	for _, ch := range b.Changes {
		if dropped := ch.Task == "t-3" || ch.Task == "t-4"; ch.Dropped != dropped {
			t.Errorf("%s dropped: %v", ch.Task, ch.Dropped)
		}
		if ch.Task == "t-4" && (ch.Author != "alice" || ch.Reviewer != "carol") {
			t.Errorf("a dropped change keeps its worker and reviewer from its thread: %+v", ch)
		}
	}
	if len(b.Changes) != 4 {
		t.Errorf("at the dropped head, its lines name the changes a reset dropped: %+v", b.Changes)
	}
}

func TestBlameStaysWithinItsBounds(t *testing.T) {
	p, s := newProvRepo(t), newProvSwarm()
	var long strings.Builder
	for i := range MaxBlameLines + 50 {
		fmt.Fprintf(&long, "line %d\n", i)
	}
	big := strings.Repeat("x", MaxBlameBytes) + "\n"
	h := p.commit("Add files", map[string]string{"long.txt": long.String(), "big.txt": big, "bin.dat": "a\x00b\n",
		"empty.txt": "", "none.txt": "no newline at the end"})
	os.WriteFile(filepath.Join(p.dir, "empty.txt"), nil, 0o644)
	p.git("add", "empty.txt")
	p.git("commit", "-q", "-m", "Add an empty file")
	h = p.git("rev-parse", "HEAD")
	s.accept("t-1", "Files", "alice", "bob", "", h)
	x := &Index{}
	ctx := context.Background()
	at := func(path string) Blame {
		t.Helper()
		b, err := x.blameIn(ctx, "s", p.mirror(), "lib", h, h, path, s.changes())
		if err != nil {
			t.Fatal(path, err)
		}
		return b
	}
	if b := at("long.txt"); b.Lines != MaxBlameLines+50 || b.Blamed != MaxBlameLines || len(who(t, b)) != MaxBlameLines {
		t.Errorf("a long file is credited as far as MaxBlameLines: %d of %d", b.Blamed, b.Lines)
	}
	if b := at("big.txt"); b.Skipped != "large" || len(b.Ranges) != 0 {
		t.Errorf("a file over MaxBlameBytes is skipped: %+v", b.Skipped)
	}
	if b := at("bin.dat"); b.Skipped != "binary" || len(b.Ranges) != 0 {
		t.Errorf("a binary file is skipped: %+v", b.Skipped)
	}
	if b := at("empty.txt"); b.Lines != 0 || len(b.Ranges) != 0 || len(b.Commits) != 0 {
		t.Errorf("an empty file has no lines to credit: %+v", b)
	}
	if b := at("none.txt"); b.Lines != 1 || len(who(t, b)) != 1 {
		t.Errorf("a last line without a newline counts: %+v", b)
	}
	if _, err := x.blameIn(ctx, "s", p.mirror(), "lib", h, h, "nope.txt", s.changes()); err != ErrNotFound {
		t.Errorf("a path the commit hasn't: %v", err)
	}
}

func TestBlameTakesHostilePathsLiterally(t *testing.T) {
	p, s := newProvRepo(t), newProvSwarm()
	files := map[string]string{}
	names := []string{`q"uote.lean`, `back\slash.lean`, "-rf.lean", "*.lean", ":(top)x.lean", "ünï cødé.lean",
		"dir/[ab].lean", "constructor", "__proto__"}
	for _, n := range names {
		files[n] = lines("by "+n, "second")
	}
	files["dir/a.lean"] = lines("a")
	h := p.commit("Odd names", files)
	s.accept("t-1", "Odd names", "alice", "bob", "", h)
	p.git("mv", `q"uote.lean`, `moved "q\uote.lean`)
	h2 := p.commit("Move it", map[string]string{`moved "q\uote.lean`: lines("by "+`q"uote.lean`, "second", "third")})
	s.accept("t-2", "Move it", "bob", "alice", h, h2)
	x := &Index{}
	ctx := context.Background()
	for _, n := range names[1:] {
		b, err := x.blameIn(ctx, "s", p.mirror(), "lib", h2, h2, n, s.changes())
		if err != nil {
			t.Fatalf("%q: %v", n, err)
		}
		if got := who(t, b); len(got) != 2 || got[0] != "t-1/alice Odd names" {
			t.Errorf("%q: %v", n, got)
		}
	}
	b, err := x.blameIn(ctx, "s", p.mirror(), "lib", h2, h2, `moved "q\uote.lean`, s.changes())
	if err != nil {
		t.Fatal(err)
	}
	renamed := ""
	for _, co := range b.Commits {
		if co.Subject == "Odd names" {
			renamed = co.Path
		}
	}
	if got := who(t, b); len(got) != 3 || got[2] != "t-2/bob Move it" || renamed != `q"uote.lean` {
		t.Errorf("a renamed file with quotes in both names: %v %+v", got, b.Commits)
	}
	for _, bad := range []string{"dir", "dir/", "../x", "nope"} {
		if _, err := x.blameIn(ctx, "s", p.mirror(), "lib", h2, h2, bad, s.changes()); err != ErrNotFound {
			t.Errorf("%q: a path that is no file of the commit is not found, not %v", bad, err)
		}
	}
}

func TestBlameIsOneAtATimePerSwarm(t *testing.T) {
	p, s, c := history(t)
	x := &Index{}
	release, err := x.prov().slot(context.Background(), "s")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	_, err = x.blameIn(ctx, "s", p.mirror(), "lib", c[4], c[4], "Pkg/New.lean", s.changes())
	cancel()
	if err != context.DeadlineExceeded {
		t.Fatalf("while the swarm's slot is held, a blame waits for it: %v", err)
	}
	if _, err := x.blameIn(context.Background(), "other", p.mirror(), "lib", c[4], c[4], "Pkg/New.lean", s.changes()); err != nil {
		t.Fatalf("another swarm's blame doesn't wait: %v", err)
	}
	release()
	if _, err := x.blameIn(context.Background(), "s", p.mirror(), "lib", c[4], c[4], "Pkg/New.lean", s.changes()); err != nil {
		t.Fatal(err)
	}
}

func TestParseIncremental(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	out := a + " 1 3 2\nauthor x\nsummary s\nfilename \"q\\\"x.lean\"\n" + b + " 1 1 2\nsummary t\nprevious " + a +
		" f\nfilename f\n" + a + " 3 5 1\nfilename \"q\\\"x.lean\"\n"
	runs, shas, names := parseIncremental([]byte(out))
	if fmt.Sprint(runs) != "[[1 2 1] [3 3 0]]" || len(shas) != 2 || names[a] != `q"x.lean` || names[b] != "f" {
		t.Errorf("runs %v shas %v names %v", runs, shas, names)
	}
}

func TestOwnersCountTheHeadAndOnlyWhatChangedSince(t *testing.T) {
	p, s, c := history(t)
	x := &Index{}
	ctx := context.Background()
	heads := s.st.Repos["lib"].Steps
	r := repoRef{mirror: p.mirror(), head: c[3]}
	for _, st := range heads {
		r.heads = append(r.heads, st.Head)
	}
	run := &ownersRun{files: map[string]*fileCount{}}
	if err := x.countHead(ctx, "s", r, s.changes(), run); err != nil {
		t.Fatal(err)
	}
	o := run.tally(Owners{Repo: "lib", Head: c[3]}, s.changes())
	if o.Building || o.Files != 3 || o.Read != 3 || o.Lines != 2+6+1 || o.Unknown != 2 {
		t.Errorf("the count of a head: %+v", o)
	}
	byAgent := map[string]OwnerShare{}
	for _, a := range o.Agents {
		byAgent[a.Agent] = a
	}
	if a := byAgent["alice"]; a.Lines != 4 || a.Files != 2 || a.Leads != 2 || a.Tasks != 1 || a.Harness != "claude-code" {
		t.Errorf("alice: %+v", a)
	}
	if b := byAgent["bob"]; b.Lines != 2 || b.Files != 1 || b.Leads != 0 || b.Tasks != 1 {
		t.Errorf("bob: %+v", b)
	}
	notes := run.files["notes.md"]

	r.head = c[4]
	if err := x.countHead(ctx, "s", r, s.changes(), run); err != nil {
		t.Fatal(err)
	}
	if run.files["notes.md"] != notes {
		t.Error("a file no commit since touched keeps its count")
	}
	o = run.tally(Owners{Repo: "lib", Head: c[4]}, s.changes())
	if o.Lines != 3+7+1 || o.Unknown != 2 {
		t.Errorf("after the head moved: %+v", o)
	}
	for _, a := range o.Agents {
		// Her one line of the readme's three leads it no more than the two seeded lines no task brought do.
		if a.Agent == "alice" && (a.Lines != 6 || a.Tasks != 2 || a.Files != 3 || a.Leads != 2) {
			t.Errorf("alice after t-4: %+v", a)
		}
	}
	if o := run.tally(Owners{Repo: "lib", Head: "f00d"}, s.changes()); !o.Building {
		t.Error("a count of another head than the one asked for is still building")
	}
}

func TestOwnersLeadOnlyWithMoreLinesThanAnyOther(t *testing.T) {
	changes := []BlameChange{{Task: "t-1", Author: "alice", Head: "h1"}, {Task: "t-2", Author: "bob", Head: "h2"},
		{Task: "t-3", Author: "carol", Head: "h3"}}
	run := &ownersRun{head: "h3", done: true, total: 4, files: map[string]*fileCount{
		"tie.txt":    {lines: map[string]int{"h1": 1, "h2": 1}},
		"seeded.md":  {lines: map[string]int{"": 2, "h1": 1}},
		"even.md":    {lines: map[string]int{"": 1, "h3": 1}},
		"alice.lean": {lines: map[string]int{"h1": 3, "h2": 1, "h3": 2}},
	}}
	o := run.tally(Owners{Head: "h3"}, changes)
	leads := map[string][2]int{}
	for _, a := range o.Agents {
		leads[a.Agent] = [2]int{a.Files, a.Leads}
	}
	want := map[string][2]int{"alice": {3, 1}, "bob": {2, 0}, "carol": {2, 0}}
	if !maps.Equal(leads, want) || o.Unknown != 3 {
		t.Errorf("files and leads by worker: %v, unknown %d; want %v and 3", leads, o.Unknown, want)
	}
}

func TestOwnersLeaveOutWhatTheyCantRead(t *testing.T) {
	p, s := newProvRepo(t), newProvSwarm()
	h := p.commit("Add", map[string]string{"a.txt": lines("a", "b"), "big.txt": strings.Repeat("x", MaxBlameBytes+1),
		"bin.dat": "\x00\x01"})
	os.Symlink("a.txt", filepath.Join(p.dir, "link"))
	p.git("add", "link")
	p.git("commit", "-q", "-m", "Link")
	h2 := p.git("rev-parse", "HEAD")
	s.accept("t-1", "Add", "alice", "bob", "", h)
	s.accept("t-2", "Link", "bob", "alice", h, h2)
	x := &Index{}
	r := repoRef{mirror: p.mirror(), head: h2, heads: []string{h, h2}}
	run := &ownersRun{files: map[string]*fileCount{}}
	if err := x.countHead(context.Background(), "s", r, s.changes(), run); err != nil {
		t.Fatal(err)
	}
	o := run.tally(Owners{Head: h2}, s.changes())
	if o.Files != 3 || o.Read != 1 || o.Large != 1 || o.Binary != 1 || o.Lines != 2 || len(o.Agents) != 1 {
		t.Errorf("binary, large and linked files are left out, and said to be: %+v", o)
	}
}

// fastHistory makes a repository of many commits at once with git fast-import: each commit's files, by path,
// answering the commits.
func fastHistory(t *testing.T, commits []map[string]string) (string, []string) {
	t.Helper()
	p := newProvRepo(t)
	var in strings.Builder
	for i, files := range commits {
		fmt.Fprintf(&in, "commit refs/heads/main\nmark :%d\ncommitter a <a@a> %d +0000\ndata %d\nChange %d\n", i+1,
			1700000000+i*60, len(fmt.Sprintf("Change %d\n", i)), i)
		if i > 0 {
			fmt.Fprintf(&in, "from :%d\n", i)
		}
		for path, text := range files {
			fmt.Fprintf(&in, "M 100644 inline %s\ndata %d\n%s\n", path, len(text), text)
		}
	}
	marks := filepath.Join(t.TempDir(), "marks")
	cmd := exec.Command("git", "--git-dir="+p.mirror(), "fast-import", "--quiet", "--export-marks="+marks)
	cmd.Stdin = strings.NewReader(in.String())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fast-import: %v %s", err, out)
	}
	raw, _ := os.ReadFile(marks)
	shas := make([]string, len(commits))
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var n int
		var sha string
		fmt.Sscanf(line, ":%d %s", &n, &sha)
		shas[n-1] = sha
	}
	return p.mirror(), shas
}

// TestBlameHoldsUpAtScale credits a file of thousands of lines changed by hundreds of tasks, and counts a repository
// of a hundred files, within their bounds' time.
func TestBlameHoldsUpAtScale(t *testing.T) {
	s := newProvSwarm()
	text := make([]string, 4000)
	for i := range text {
		text[i] = fmt.Sprintf("theorem t%d : True := trivial", i)
	}
	first := map[string]string{"Big.lean": lines(text...)}
	for i := range 100 {
		first[fmt.Sprintf("src/F%03d.lean", i)] = lines("a", "b", "c")
	}
	commits := []map[string]string{first}
	for k := 1; k <= 200; k++ {
		for i := k; i < len(text); i += 200 {
			text[i] = fmt.Sprintf("theorem t%d : True := by trivial -- %d", i, k)
		}
		commits = append(commits, map[string]string{"Big.lean": lines(text...)})
	}
	mirror, shas := fastHistory(t, commits)
	prev := ""
	r := repoRef{mirror: mirror}
	for k, h := range shas {
		s.accept(fmt.Sprintf("t-%03d", k), fmt.Sprintf("Change %d", k), []string{"alice", "bob", "carol"}[k%3], "alice", prev, h)
		r.heads = append(r.heads, h)
		prev = h
	}
	r.head = prev
	x := &Index{}
	// The race detector slows this work some twentyfold; the bounds hold for the index as it runs.
	slow := time.Duration(1)
	if raceDetector {
		slow = 20
	}
	began := time.Now()
	b, err := x.blameIn(context.Background(), "s", mirror, "lib", prev, prev, "Big.lean", s.changes())
	took := time.Since(began)
	t.Logf("a 4,000-line file of 200 changes in %v", took)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Changes) != 201 || len(b.Ranges) < 3900 || b.Lines != 4000 || len(who(t, b)) != 4000 {
		t.Errorf("%d changes, %d runs", len(b.Changes), len(b.Ranges))
	}
	if took > slow*BlameTimeout/4 {
		t.Errorf("a 4,000-line file of 200 changes took %v", took)
	}
	began = time.Now()
	run := &ownersRun{files: map[string]*fileCount{}}
	if err := x.countHead(context.Background(), "s", r, s.changes(), run); err != nil {
		t.Fatal(err)
	}
	took = time.Since(began)
	t.Logf("101 files counted in %v", took)
	o := run.tally(Owners{Head: prev}, s.changes())
	if o.Read != 101 || o.Lines != 4000+300 || o.Unknown != 0 {
		t.Errorf("count: %+v", o)
	}
	if took > slow*30*time.Second {
		t.Errorf("counting 101 files took %v", took)
	}
}
