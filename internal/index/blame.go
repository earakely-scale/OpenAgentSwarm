package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Bounds on line provenance.
const (
	// MaxBlameBytes is the largest file whose lines are credited; MaxBlameLines how many of a file's lines are, from
	// its first.
	MaxBlameBytes = 1 << 20
	MaxBlameLines = 10000
	// BlameTimeout bounds git's work on one file.
	BlameTimeout = 10 * time.Second
	// MaxCreditCommits is how many commits of a ref's history are credited to the accepted changes that brought them.
	MaxCreditCommits = 20000
	// OwnersTimeout bounds one count of who holds a repository's lines at its head; a count it cuts short goes on from
	// the files it counted.
	OwnersTimeout = 10 * time.Minute
	maxBlameOut   = 4 << 20
	maxBlameBody  = 2000
	creditsKept   = 8
	// maxFileRuns and maxHeldRuns bound the runs of lines the count keeps, for one file and for one repository, so a
	// declaration's lines can be credited: past them a file's lines are counted but not kept in runs.
	maxFileRuns = 4096
	maxHeldRuns = 1 << 19
)

// Blame is who wrote each line of a file at a reviewed commit: its lines in runs, each run the commit that last
// changed it, each commit the accepted change that brought it into the repository.
type Blame struct {
	Repo string `json:"repo"`
	Path string `json:"path"`
	Ref  string `json:"ref"`
	Head string `json:"head"`
	// Lines are the file's; Blamed how many of them, from the first, the ranges cover.
	Lines   int           `json:"lines"`
	Blamed  int           `json:"blamed"`
	Skipped string        `json:"skipped,omitempty"`
	Ranges  [][]int       `json:"ranges"`
	Commits []BlameCommit `json:"commits"`
	Changes []BlameChange `json:"changes"`
}

// BlameCommit is a commit that last changed some of a file's lines.
type BlameCommit struct {
	SHA        string `json:"sha"`
	Subject    string `json:"subject"`
	Body       string `json:"body,omitempty"`
	AssistedBy string `json:"assisted_by,omitempty"`
	Time       string `json:"time,omitempty"`
	Path       string `json:"path,omitempty"`
	Lines      int    `json:"lines"`
	Change     *int   `json:"change,omitempty"`
}

// BlameChange is an accepted change some of a file's lines came with: its task, worker and reviewer.
type BlameChange struct {
	Task     string `json:"task"`
	Title    string `json:"title,omitempty"`
	Author   string `json:"author,omitempty"`
	Harness  string `json:"harness,omitempty"`
	Reviewer string `json:"reviewer,omitempty"`
	// ReviewerHarness is the reviewer's harness.
	ReviewerHarness string `json:"reviewer_harness,omitempty"`
	Submitted       string `json:"submitted,omitempty"`
	Accepted        string `json:"accepted,omitempty"`
	Base            string `json:"base,omitempty"`
	Head            string `json:"head"`
	Dropped         bool   `json:"dropped,omitempty"`
	Lines           int    `json:"lines"`
}

// blamed is what git says of a file at a commit, before its commits are credited to changes: what the index keeps.
type blamed struct {
	Lines   int          `json:"lines"`
	Blamed  int          `json:"blamed"`
	Skipped string       `json:"skipped,omitempty"`
	Ranges  [][]int      `json:"ranges"`
	Commits []blameRawCo `json:"commits"`
}

type blameRawCo struct {
	SHA        string `json:"sha"`
	Subject    string `json:"subject"`
	Body       string `json:"body,omitempty"`
	AssistedBy string `json:"assisted_by,omitempty"`
	Time       string `json:"time,omitempty"`
	Path       string `json:"path,omitempty"`
	Lines      int    `json:"lines"`
}

// provenance holds what line provenance keeps beside the code views' cache: each swarm's one blame slot, the commits
// of recent refs credited to changes, and each repository's count of who holds its head's lines.
type provenance struct {
	mu      sync.Mutex
	slots   map[string]chan struct{}
	credits map[string]map[string]int
	order   []string
	owners  map[string]*ownersRun
}

func (x *Index) prov() *provenance {
	x.provOnce.Do(func() {
		x.provR = &provenance{slots: map[string]chan struct{}{}, credits: map[string]map[string]int{},
			owners: map[string]*ownersRun{}}
	})
	return x.provR
}

// slot waits for the swarm's one blame slot: a swarm's files are blamed one at a time, the count of its heads among
// them, so no swarm keeps git busy for the others.
func (p *provenance) slot(ctx context.Context, swarm string) (func(), error) {
	p.mu.Lock()
	ch := p.slots[swarm]
	if ch == nil {
		ch = make(chan struct{}, 1)
		p.slots[swarm] = ch
	}
	p.mu.Unlock()
	select {
	case ch <- struct{}{}:
		return func() { <-ch }, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// changesOf lists a repository's accepted changes as provenance credits them: those on its head in the order they
// were accepted, then those a voted reset dropped, each with its task's title, its worker and reviewer from the task's
// thread, and when it was submitted and accepted. Under the index's lock.
func changesOf(st *state.State, l *threadLog, r *state.Repo) []BlameChange {
	out := make([]BlameChange, 0, len(r.Steps))
	add := func(s state.RepoStep, dropped bool) {
		ch := BlameChange{Task: s.Task, Base: s.Base, Head: s.Head, Dropped: dropped, Submitted: l.timeAt(s.Entry)}
		if tk := st.Tasks[s.Task]; tk != nil {
			ch.Title = clip(tk.Title, 200)
			for _, p := range l.threads[tk.Thread] {
				switch {
				case p.Index == s.Entry && p.Kind == "task.submit":
					ch.Author = p.Actor
				case p.Index > s.Entry && p.Kind == "task.review" && p.Decision == "accept" && ch.Reviewer == "":
					ch.Reviewer, ch.Accepted = p.Actor, p.Time
				}
			}
			// A long thread keeps its latest posts: the task's own record names the worker and reviewer of its
			// latest accept.
			if ch.Author == "" && tk.Submission != nil && tk.Submission.Entry == s.Entry {
				ch.Author = tk.Submission.By
			}
			if ch.Reviewer == "" && !dropped && tk.Status == "accepted" {
				ch.Reviewer = tk.Reviewer
			}
			if ch.Accepted == "" {
				ch.Accepted = acceptedAt(l, tk.Thread, s.Entry)
			}
		}
		if m := st.Members[ch.Author]; m != nil {
			ch.Harness = m.Harness
		}
		if m := st.Members[ch.Reviewer]; m != nil {
			ch.ReviewerHarness = m.Harness
		}
		out = append(out, ch)
	}
	for _, s := range r.Steps {
		add(s, false)
	}
	for _, reset := range r.Resets {
		for _, s := range reset.Dropped {
			add(s, true)
		}
	}
	return out
}

// changes is a followed swarm's accepted changes to one repository, as changesOf lists them.
func (x *Index) changes(id, repo string) ([]BlameChange, bool) {
	var out []BlameChange
	_, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		r := st.Repos[repo]
		if r == nil {
			return false
		}
		out = changesOf(st, l, r)
		return true
	})
	return out, ok
}

// credit names, for each commit of sha's history (MaxCreditCommits at most), the change that brought it, by its
// entry in changes: taking the changes in order, a change holds each commit its head reaches that neither its base
// nor any change before it does. A commit its base reaches that no change before it holds (one no task names) is -1.
func (x *Index) credit(ctx context.Context, mirror, sha string, changes []BlameChange) (map[string]int, error) {
	h := sha256.New()
	for _, ch := range changes {
		h.Write([]byte(ch.Base + " " + ch.Head + "\n"))
	}
	key := mirror + "\x00" + sha + "\x00" + hex.EncodeToString(h.Sum(nil))
	p := x.prov()
	p.mu.Lock()
	if m, ok := p.credits[key]; ok {
		p.mu.Unlock()
		return m, nil
	}
	p.mu.Unlock()
	raw, _, err := x.code().git(ctx, mirror, MaxCreditCommits*3*65, "rev-list", "--parents", "-n",
		strconv.Itoa(MaxCreditCommits), sha)
	if err != nil {
		return nil, err
	}
	parents := map[string][]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if f := strings.Fields(line); len(f) > 0 {
			parents[f[0]] = f[1:]
		}
	}
	owner := map[string]int{}
	walk := func(from string, k int) {
		stack := []string{from}
		for len(stack) > 0 {
			c := stack[len(stack)-1]
			stack = stack[:len(stack)-1]
			ps, known := parents[c]
			if _, owned := owner[c]; owned || !known {
				continue
			}
			owner[c] = k
			stack = append(stack, ps...)
		}
	}
	for i, ch := range changes {
		if ch.Base != "" {
			walk(ch.Base, -1)
		}
		walk(ch.Head, i)
	}
	p.mu.Lock()
	if _, ok := p.credits[key]; !ok {
		p.credits[key], p.order = owner, append(p.order, key)
		if len(p.order) > creditsKept {
			delete(p.credits, p.order[0])
			p.order = p.order[1:]
		}
	}
	p.mu.Unlock()
	return owner, nil
}

var blameHead = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64}) (\d+) (\d+) (\d+)$`)

// parseIncremental reads `git blame --incremental`: each group of lines with its commit and the file's name there.
// It answers the runs in order of their first line, [first line, count, commit], and each commit's file name.
func parseIncremental(out []byte) ([][]int, []string, map[string]string) {
	type group struct{ start, n, commit int }
	var groups []group
	var shas []string
	at := map[string]int{}
	names := map[string]string{}
	cur := ""
	for _, line := range strings.Split(string(out), "\n") {
		if m := blameHead.FindStringSubmatch(line); m != nil {
			cur = m[1]
			i, ok := at[cur]
			if !ok {
				i = len(shas)
				at[cur] = i
				shas = append(shas, cur)
			}
			// A group whose last line no int holds is no file's, and adding it to a run would wrap.
			start, err1 := strconv.Atoi(m[3])
			n, err2 := strconv.Atoi(m[4])
			if err1 == nil && err2 == nil && start > 0 && n > 0 && start <= math.MaxInt-n {
				groups = append(groups, group{start, n, i})
			}
			continue
		}
		if name, ok := strings.CutPrefix(line, "filename "); ok && cur != "" {
			names[cur] = unquoteC(name)
		}
	}
	sort.Slice(groups, func(i, j int) bool { return groups[i].start < groups[j].start })
	var runs [][]int
	for _, g := range groups {
		if k := len(runs) - 1; k >= 0 && runs[k][2] == g.commit && runs[k][0]+runs[k][1] == g.start {
			runs[k][1] += g.n
			continue
		}
		runs = append(runs, []int{g.start, g.n, g.commit})
	}
	return runs, shas, names
}

// lineCount is how many lines a file's text has, its last one counted without a newline after it.
func lineCount(b []byte) int {
	n := bytes.Count(b, []byte("\n"))
	if len(b) > 0 && b[len(b)-1] != '\n' {
		n++
	}
	return n
}

// blame is what git says of a file at a commit already resolved: its runs and their commits with their messages, up to
// MaxBlameLines lines; a binary file, or one over MaxBlameBytes, is skipped. It waits for the swarm's blame slot.
func (x *Index) blame(ctx context.Context, swarm, mirror, sha, path string) (blamed, error) {
	c := x.code()
	key := "blame\x00" + mirror + "\x00" + sha + "\x00" + path
	var b blamed
	if c.get(key, &b) {
		return b, nil
	}
	release, err := x.prov().slot(ctx, swarm)
	if err != nil {
		return blamed{}, err
	}
	defer release()
	if c.get(key, &b) {
		return b, nil
	}
	ctx, cancel := context.WithTimeout(ctx, BlameTimeout)
	defer cancel()
	// A folder or a path the commit hasn't answers no blob.
	text, over, err := c.git(ctx, mirror, MaxBlameBytes, "cat-file", "blob", sha+":"+path)
	if err != nil {
		if ctx.Err() != nil {
			return blamed{}, ctx.Err()
		}
		return blamed{}, ErrNotFound
	}
	b = blamed{Ranges: [][]int{}, Commits: []blameRawCo{}}
	switch {
	case over:
		b.Skipped = "large"
	case bytes.IndexByte(text[:min(len(text), 8000)], 0) >= 0:
		b.Skipped = "binary"
	default:
		b.Lines = lineCount(text)
		b.Blamed = min(b.Lines, MaxBlameLines)
		runs, shas, names, err := c.blameRuns(ctx, mirror, sha, path, b.Blamed)
		if err != nil {
			return blamed{}, err
		}
		lines := make([]int, len(shas))
		for _, r := range runs {
			lines[r[2]] += r[1]
		}
		b.Ranges = runs
		if b.Commits, err = c.blameCommits(ctx, mirror, shas, lines); err != nil {
			return blamed{}, err
		}
		for i := range b.Commits {
			if n := names[b.Commits[i].SHA]; n != path {
				b.Commits[i].Path = n
			}
		}
	}
	c.put(key, b)
	return b, nil
}

// blameRuns runs git blame on a file's first n lines: its runs, its commits in the order it names them, and the
// file's name in each.
func (c *codeReader) blameRuns(ctx context.Context, mirror, sha, path string, n int) ([][]int, []string, map[string]string, error) {
	if n == 0 {
		return [][]int{}, nil, nil, nil
	}
	out, cut, err := c.git(ctx, mirror, maxBlameOut, "blame", "--incremental", "--no-textconv", "-L",
		"1,"+strconv.Itoa(n), sha, "--", path)
	if err != nil || cut {
		if ctx.Err() != nil {
			return nil, nil, nil, ctx.Err()
		}
		return nil, nil, nil, errors.New("git blame failed")
	}
	runs, shas, names := parseIncremental(out)
	return runs, shas, names, nil
}

// lineCounts is how many lines each text file at a commit has, from one git grep: a binary file, or an empty one,
// isn't named.
func (c *codeReader) lineCounts(ctx context.Context, mirror, sha string) (map[string]int, error) {
	out, _, err := c.git(ctx, mirror, 16<<20, "grep", "-z", "-I", "-c", "--no-color", "-e", "", sha)
	if err != nil && len(out) == 0 {
		return map[string]int{}, nil // git grep answers 1 when no file has a line
	}
	return parseLineCounts(out, sha), nil
}

// parseLineCounts reads `git grep -z -c` at a commit: each text file's lines.
func parseLineCounts(out []byte, sha string) map[string]int {
	counts := map[string]int{}
	grepRecords(out, sha, func(path, n string) {
		if v, err := strconv.Atoi(n); err == nil {
			counts[path] = v
		}
	})
	return counts
}

// blameCommits reads the messages of a blame's commits, in its order.
func (c *codeReader) blameCommits(ctx context.Context, mirror string, shas []string, lines []int) ([]blameRawCo, error) {
	out := make([]blameRawCo, len(shas))
	at := map[string]int{}
	for i, s := range shas {
		out[i] = blameRawCo{SHA: s, Lines: lines[i]}
		at[s] = i
	}
	for from := 0; from < len(shas); from += 500 {
		batch := shas[from:min(from+500, len(shas))]
		raw, _, err := c.git(ctx, mirror, 8<<20, append([]string{"log", "--no-walk=unsorted", "-z",
			"--format=%H%x00%s%x00%b%x00%(trailers:key=Assisted-by,valueonly,separator=%x2C)%x00%cI"}, batch...)...)
		if err != nil {
			return nil, err
		}
		f := strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
		for i := 0; i+4 < len(f); i += 5 {
			k, ok := at[strings.TrimSpace(f[i])]
			if !ok {
				continue
			}
			out[k].Subject, out[k].Body = clip(f[i+1], 300), clip(strings.TrimSpace(f[i+2]), maxBlameBody)
			out[k].AssistedBy, out[k].Time = clip(strings.TrimSpace(f[i+3]), 100), strings.TrimSpace(f[i+4])
		}
	}
	return out, nil
}

// Blame answers who wrote each line of a file at a reviewed commit, its repository's head by default.
func (x *Index) Blame(ctx context.Context, id, repo, ref, path string) (Blame, error) {
	r, ok := x.repo(id, repo)
	if !ok {
		return Blame{}, ErrNotFound
	}
	path, ok = cleanPath(path)
	if !ok || path == "" {
		return Blame{}, ErrBadRequest
	}
	sha, err := x.code().resolve(ctx, r, ref)
	if err != nil {
		return Blame{}, err
	}
	if sha == "" {
		return Blame{}, ErrNotFound
	}
	changes, ok := x.changes(id, repo)
	if !ok {
		return Blame{}, ErrNotFound
	}
	return x.blameIn(ctx, id, r.mirror, repo, r.head, sha, path, changes)
}

// blameIn is Blame at a resolved commit, its commits credited to the changes given.
func (x *Index) blameIn(ctx context.Context, swarm, mirror, repo, head, sha, path string, changes []BlameChange) (Blame, error) {
	b, err := x.blame(ctx, swarm, mirror, sha, path)
	if err != nil {
		return Blame{}, err
	}
	out := Blame{Repo: repo, Path: path, Ref: sha, Head: head, Lines: b.Lines, Blamed: b.Blamed, Skipped: b.Skipped,
		Ranges: b.Ranges, Commits: make([]BlameCommit, len(b.Commits)), Changes: []BlameChange{}}
	if len(b.Commits) == 0 {
		return out, nil
	}
	owner, err := x.credit(ctx, mirror, sha, changes)
	if err != nil {
		return Blame{}, err
	}
	used := map[int]bool{}
	for _, co := range b.Commits {
		if k, ok := owner[co.SHA]; ok && k >= 0 {
			used[k] = true
		}
	}
	// The changes in the order they were accepted, each commit naming its entry.
	pos := map[int]int{}
	for _, k := range slices.Sorted(maps.Keys(used)) {
		pos[k] = len(out.Changes)
		out.Changes = append(out.Changes, changes[k])
	}
	for i, co := range b.Commits {
		out.Commits[i] = BlameCommit{SHA: co.SHA, Subject: co.Subject, Body: co.Body, AssistedBy: co.AssistedBy,
			Time: co.Time, Path: co.Path, Lines: co.Lines}
		if k, ok := owner[co.SHA]; ok && k >= 0 {
			j := pos[k]
			out.Commits[i].Change = &j
			out.Changes[j].Lines += co.Lines
		}
	}
	return out, nil
}

// Owners is who holds a repository's lines at its reviewed head: each worker's lines and files, counted from each
// file's blame. Building says the count of the head isn't done, and the numbers are what is counted so far.
type Owners struct {
	Repo     string       `json:"repo"`
	Head     string       `json:"head"`
	Counted  string       `json:"counted,omitempty"`
	Building bool         `json:"building,omitempty"`
	Files    int          `json:"files"`
	Read     int          `json:"read"`
	Binary   int          `json:"binary"`
	Large    int          `json:"large"`
	Failed   int          `json:"failed"`
	Cut      int          `json:"cut"`
	Lines    int          `json:"lines"`
	Unknown  int          `json:"unknown"`
	Agents   []OwnerShare `json:"agents"`
	Capped   bool         `json:"capped,omitempty"`
}

// OwnerShare is one worker's part of a repository's head.
type OwnerShare struct {
	Agent   string `json:"agent"`
	Harness string `json:"harness,omitempty"`
	Lines   int    `json:"lines"`
	Files   int    `json:"files"`
	Leads   int    `json:"leads"`
	Tasks   int    `json:"tasks"`
}

// ownersRun is one repository's count: each file of the commit it counted, by the change head whose lines it holds.
type ownersRun struct {
	mu      sync.Mutex
	head    string // the commit counted, or being counted
	done    bool
	running bool
	retry   time.Time // a count that failed waits until then for the next
	capped  bool
	files   map[string]*fileCount
	total   int
	runs    int // the runs files keep, at most maxHeldRuns
	// gen counts changes to what the count holds (its head, files, totals and whether it is done), so holdings
	// memoized from one are added up again after (memo.go).
	gen uint64
}

type fileCount struct {
	skip  string // binary, large or failed
	cut   bool
	lines map[string]int // by the head of the change that brought them; "" for none
	runs  []heldRun      // the file's lines in order, by the change that brought them; nil past the bounds
}

// heldRun is lines from..from+n-1 of a file, from 1, brought by the change whose head it names, "" for none.
type heldRun struct {
	from, n int32
	head    string
}

// Owners answers who holds a repository's lines at its reviewed head, counting it when the head moved.
func (x *Index) Owners(ctx context.Context, id, repo string) (Owners, error) {
	r, ok := x.repo(id, repo)
	if !ok {
		return Owners{}, ErrNotFound
	}
	sha, err := x.code().resolve(ctx, r, "")
	if err != nil {
		return Owners{}, err
	}
	out := Owners{Repo: repo, Head: sha, Agents: []OwnerShare{}}
	if sha == "" {
		return out, nil
	}
	changes, ok := x.changes(id, repo)
	if !ok {
		return Owners{}, ErrNotFound
	}
	run := x.ownersRun(id, repo)
	x.countOwners(id, repo, run)
	return run.tally(out, changes), nil
}

// tally adds up a run's files into out, for the head out names: each worker's lines, by the changes given.
func (run *ownersRun) tally(out Owners, changes []BlameChange) Owners {
	byHead := map[string]BlameChange{}
	for _, ch := range changes {
		if _, seen := byHead[ch.Head]; !seen {
			byHead[ch.Head] = ch
		}
	}
	run.mu.Lock()
	defer run.mu.Unlock()
	out.Counted, out.Building, out.Capped, out.Files = run.head, run.head != out.Head || !run.done, run.capped, run.total
	type share struct {
		OwnerShare
		tasks map[string]bool
	}
	by := map[string]*share{}
	for _, f := range run.files {
		switch f.skip {
		case "binary":
			out.Binary++
			continue
		case "large":
			out.Large++
			continue
		case "failed":
			out.Failed++
			continue
		}
		out.Read++
		if f.cut {
			out.Cut++
		}
		per := map[string]int{}
		none := 0
		for hd, n := range f.lines {
			out.Lines += n
			ch, known := byHead[hd]
			if !known || ch.Author == "" {
				out.Unknown += n
				none += n
				continue
			}
			s := by[ch.Author]
			if s == nil {
				s = &share{OwnerShare: OwnerShare{Agent: ch.Author, Harness: ch.Harness}, tasks: map[string]bool{}}
				by[ch.Author] = s
			}
			s.Lines += n
			s.tasks[hd] = true
			per[ch.Author] += n
		}
		// A worker leads a file holding more of its lines than any other worker and than the lines no task brought: a
		// tie leads for no one.
		lead, most, next := "", 0, none
		for a, n := range per {
			by[a].Files++
			if n > most {
				lead, most, next = a, n, max(next, most)
			} else {
				next = max(next, n)
			}
		}
		if most > next {
			by[lead].Leads++
		}
	}
	for _, s := range by {
		s.Tasks = len(s.tasks)
		out.Agents = append(out.Agents, s.OwnerShare)
	}
	slices.SortFunc(out.Agents, func(a, b OwnerShare) int {
		if a.Lines != b.Lines {
			return b.Lines - a.Lines
		}
		return strings.Compare(a.Agent, b.Agent)
	})
	return out
}

func (x *Index) ownersRun(id, repo string) *ownersRun {
	p := x.prov()
	p.mu.Lock()
	defer p.mu.Unlock()
	key := id + "\x00" + repo
	run := p.owners[key]
	if run == nil {
		run = &ownersRun{files: map[string]*fileCount{}}
		p.owners[key] = run
	}
	return run
}

// countOwners starts counting a repository's head in the background when it isn't counted or being counted: the
// files the commits since the last count touched afresh, the rest as they were.
func (x *Index) countOwners(id, repo string, run *ownersRun) {
	r, ok := x.repo(id, repo)
	if !ok || r.head == "" {
		return
	}
	run.mu.Lock()
	if run.running || (run.head == r.head && run.done) || time.Now().Before(run.retry) {
		run.mu.Unlock()
		return
	}
	run.running = true
	run.mu.Unlock()
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), OwnersTimeout)
		defer cancel()
		for {
			r, ok := x.repo(id, repo)
			changes, known := x.changes(id, repo)
			run.mu.Lock()
			if !ok || !known || r.head == "" || (run.head == r.head && run.done) || ctx.Err() != nil {
				run.running = false
				run.mu.Unlock()
				return
			}
			run.mu.Unlock()
			if err := x.countHead(ctx, id, r, changes, run); err != nil && !errors.Is(err, context.DeadlineExceeded) {
				if !errors.Is(err, ErrNotReady) {
					x.Log.Printf("swarm %s repository %s: owners: %v", id, repo, err)
				}
				run.mu.Lock()
				run.running, run.retry = false, time.Now().Add(searchRetry)
				run.mu.Unlock()
				return
			}
		}
	}()
}

// countHead counts one head into run: the files at it, each file the commits since run's last head touched (every
// one when that head isn't in its history) blamed afresh. A file past the run's time is counted as failed.
func (x *Index) countHead(ctx context.Context, swarm string, r repoRef, changes []BlameChange, run *ownersRun) error {
	c := x.code()
	sha, err := c.resolve(ctx, r, "")
	if err != nil || sha == "" {
		return err
	}
	raw, over, err := c.git(ctx, r.mirror, 4<<20, "ls-tree", "-r", "-l", "-z", sha)
	if err != nil {
		return err
	}
	type file struct {
		path string
		size int64
	}
	var files []file
	capped := over
	for _, e := range strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00") {
		meta, path, ok := strings.Cut(e, "\t")
		f := strings.Fields(meta) // mode type object size
		if !ok || len(f) != 4 || f[1] != "blob" || f[0] == "120000" {
			continue
		}
		if len(files) >= MaxPaths {
			capped = true
			break
		}
		size, _ := strconv.ParseInt(f[3], 10, 64)
		files = append(files, file{path, size})
	}
	run.mu.Lock()
	prev, prevFiles := run.head, run.files
	run.mu.Unlock()
	// A file no commit since the last count touched holds the lines it held, from the changes it held them from.
	touched := map[string]bool{}
	fresh := prev == ""
	if !fresh && prev != sha {
		_, _, err := c.git(ctx, r.mirror, 100, "merge-base", "--is-ancestor", prev, sha)
		var log []byte
		cut := false
		if err == nil {
			log, cut, err = c.git(ctx, r.mirror, 8<<20, "log", "-z", logFormat, "--name-only", "--no-renames",
				prev+".."+sha)
		}
		fresh = err != nil || cut
		logNames(log, func(_, p string) {
			if p != "" {
				touched[p] = true
			}
		})
	}
	next := map[string]*fileCount{}
	var todo []file
	kept := 0
	for _, f := range files {
		if old := prevFiles[f.path]; old != nil && !fresh && !touched[f.path] && old.skip != "failed" {
			next[f.path] = old
			kept += len(old.runs)
			continue
		}
		if f.size > MaxBlameBytes {
			next[f.path] = &fileCount{skip: "large"}
			continue
		}
		todo = append(todo, f)
	}
	run.mu.Lock()
	run.head, run.done, run.files, run.total, run.capped, run.runs = sha, false, next, len(files), capped, kept
	run.gen++
	run.mu.Unlock()
	owner, err := x.credit(ctx, r.mirror, sha, changes)
	if err != nil {
		return err
	}
	counts, err := c.lineCounts(ctx, r.mirror, sha)
	if err != nil {
		return err
	}
	for _, f := range todo {
		fc := &fileCount{lines: map[string]int{}}
		n, text := counts[f.path]
		switch {
		case !text && f.size > 0:
			fc.skip = "binary"
		case n > 0:
			fc.cut = n > MaxBlameLines
			release, err := x.prov().slot(ctx, swarm)
			if err != nil {
				fc.skip = "failed"
				break
			}
			began := time.Now()
			bctx, cancel := context.WithTimeout(ctx, BlameTimeout)
			runs, shas, _, err := c.blameRuns(bctx, r.mirror, sha, f.path, min(n, MaxBlameLines))
			cancel()
			release()
			if rest := min(time.Since(began), x.OwnersRest); rest > 0 {
				select {
				case <-time.After(rest):
				case <-ctx.Done():
				}
			}
			if err != nil {
				fc.skip = "failed"
				break
			}
			for _, rg := range runs {
				hd := ""
				if k, ok := owner[shas[rg[2]]]; ok && k >= 0 {
					hd = changes[k].Head
				}
				fc.lines[hd] += rg[1]
				if l := len(fc.runs); l > 0 && fc.runs[l-1].head == hd && int(fc.runs[l-1].from+fc.runs[l-1].n) == rg[0] {
					fc.runs[l-1].n += int32(rg[1])
				} else {
					fc.runs = append(fc.runs, heldRun{int32(rg[0]), int32(rg[1]), hd})
				}
			}
		}
		run.mu.Lock()
		if len(fc.runs) > maxFileRuns || run.runs+len(fc.runs) > maxHeldRuns {
			fc.runs = nil
		}
		fc.runs = slices.Clip(fc.runs)
		run.runs += len(fc.runs)
		run.files[f.path] = fc
		run.gen++
		run.mu.Unlock()
	}
	run.mu.Lock()
	run.done = true
	run.gen++
	run.mu.Unlock()
	return ctx.Err()
}

// refreshOwners has every followed repository's head counted, in the background, as it moves.
func (x *Index) refreshOwners() {
	x.mu.Lock()
	type want struct{ id, repo string }
	var list []want
	for id, t := range x.swarms {
		if t.b == nil {
			continue
		}
		for name, r := range t.b.Shared().Repos {
			if r.Head != "" {
				list = append(list, want{id, name})
			}
		}
	}
	x.mu.Unlock()
	for _, w := range list {
		x.countOwners(w.id, w.repo, x.ownersRun(w.id, w.repo))
	}
}

// serveBlame answers GET /v1/swarms/{id}/repos/{repo}/blame.
func (x *Index) serveBlame(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
	defer cancel()
	q := r.URL.Query()
	v, err := x.Blame(ctx, r.PathValue("id"), r.PathValue("repo"), q.Get("ref"), q.Get("path"))
	age := 5
	if q.Get("ref") != "" {
		age = 3600
	}
	x.serveProvenance(w, v, err, age)
}

// serveOwners answers GET /v1/swarms/{id}/repos/{repo}/owners.
func (x *Index) serveOwners(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), CodeTimeout)
	defer cancel()
	v, err := x.Owners(ctx, r.PathValue("id"), r.PathValue("repo"))
	age := 30
	if v.Building {
		age = 5
	}
	x.serveProvenance(w, v, err, age)
}

func (x *Index) serveProvenance(w http.ResponseWriter, v any, err error, age int) {
	switch {
	case errors.Is(err, ErrNotReady):
		w.Header().Set("Retry-After", "5")
		http.Error(w, "the index is still rebuilding this repository at its latest change", http.StatusServiceUnavailable)
	case errors.Is(err, ErrNotFound):
		http.Error(w, "not in this index", http.StatusNotFound)
	case errors.Is(err, ErrBadRequest):
		http.Error(w, "a ref is a commit id in hex, and a path is a file's, with no empty, . or .. parts", http.StatusBadRequest)
	case errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled):
		w.Header().Set("Retry-After", "10")
		http.Error(w, "the index couldn't credit this file's lines in time", http.StatusServiceUnavailable)
	case err != nil:
		http.Error(w, "the index couldn't read the repository", http.StatusInternalServerError)
	default:
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Cache-Control", "public, max-age="+strconv.Itoa(age))
		json.NewEncoder(w).Encode(v)
	}
}
