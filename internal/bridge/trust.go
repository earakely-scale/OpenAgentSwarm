package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A submission can change the check that judges it: a proof's commit can edit the script reviewers run, or what
// that script reads. A repository that declares its check in .oas/check.toml has reviewers' bridges read the
// declaration from the accepted commit the submission builds on, run that check sandboxed on the submission with the
// paths it protects as the base has them, and tell the reviewer what the submission does to them. An agent's accept
// of a change that touches them, or that the check fails, is refused.
//
// Under rules 7 the people also keep paths of a repository beyond its declaration: the checker floor, the paths
// policy.governance.protected names for it. Bridges protect the floor as they protect the declaration's paths, read
// from the state they hold as they check, and refuse even a person's accept of a change to it unless a checker.permit
// for its task has applied (docs/protocol.md, "What bridges do with the checker floor").

// TrustReport is what a reviewer's bridge found about the parts of a repository that judge a code submission.
type TrustReport struct {
	// Base is the accepted commit the declaration was read from: the one the submission builds on.
	Base    string `json:"base"`
	Command string `json:"command,omitempty"`
	Timeout string `json:"timeout,omitempty"`
	// Prepare is the command the bridge runs on the base alone, with the network, before the check (prepareFor), and
	// PrepareNetwork what of the network and of launchd it reaches on this machine.
	Prepare        string `json:"prepare,omitempty"`
	PrepareTimeout string `json:"prepare_timeout,omitempty"`
	PrepareNetwork string `json:"prepare_network,omitempty"`
	// Env names the variables of the bridge's environment the check and its prepare step get, and Read the folders
	// and files under the person's home they may read: the toolchains' and what the declaration's read names
	// (checkSandbox).
	Env  []string `json:"env,omitempty"`
	Read []string `json:"read,omitempty"`
	// Invalid says why the base's declaration can't be read; the check then doesn't run.
	Invalid string `json:"declaration_invalid,omitempty"`
	// Protected are the protected paths the submission changes, which the check runs with as the base has them.
	Protected []ProtectedChange `json:"protected_changed"`
	// Floor is the repository's checker floor under rules 7 as this bridge's state held it at the review, and Permit
	// the checker.permit for the task that has applied, which lets its next accept change the floor.
	Floor  []string `json:"floor,omitempty"`
	Permit string   `json:"permit,omitempty"`
	// Flagged are lines the submission adds that match the declaration's flag patterns, the first maxFlagged of them;
	// FlaggedMore counts the rest.
	Flagged     []FlaggedLine `json:"flagged"`
	FlaggedMore int           `json:"flagged_more,omitempty"`
	Check       CheckRun      `json:"check"`
}

// ProtectedChange is a protected path a submission adds, deletes or modifies. Floor marks a path of the checker
// floor, which only a change whose task holds a checker.permit makes; the others are the declaration's alone.
type ProtectedChange struct {
	File   string `json:"file"`
	Change string `json:"change"`
	Floor  bool   `json:"floor,omitempty"`
}

// FlaggedLine is an added line that matches a flag pattern, at its line number in the submitted file.
type FlaggedLine struct {
	File string `json:"file"`
	Line int    `json:"line"`
	Text string `json:"text"`
	Flag string `json:"flag"`
}

// CheckRun is the base's check run on a submission: queued (behind another check), preparing (the base, with the
// declared prepare step), running, passed, failed, timed out, or not run, with why.
type CheckRun struct {
	Status string `json:"status"`
	// Tree is the commit the check ran on: the submission with its protected paths as the base has them.
	Tree    string `json:"tree,omitempty"`
	Started string `json:"started,omitempty"`
	Seconds int    `json:"seconds,omitempty"`
	Exit    *int   `json:"exit,omitempty"`
	Why     string `json:"why,omitempty"`
	// Output is the end of what the check printed: the submission's code ran in it, so it is peer-written.
	Output string `json:"output,omitempty"`
	// OutputDigest is the sha256 of a challenge's re-run's nonce followed by everything it printed, and OutputBytes how
	// much it printed: what a verdict on the challenge names. The re-run's folder keeps the output and the nonce.
	OutputDigest string `json:"output_digest,omitempty"`
	OutputBytes  int64  `json:"output_bytes,omitempty"`
}

// Check statuses.
const (
	CheckQueued    = "queued"
	CheckPreparing = "preparing"
	CheckRunning   = "running"
	CheckPassed    = "passed"
	CheckFailed    = "failed"
	CheckTimedOut  = "timed out"
	CheckNotRun    = "not run"
)

const (
	maxFlagged  = 100
	maxFlagText = 240
	// checkOutput is how much of the end of a check's output the report keeps.
	checkOutput = 4000
)

// checkWait is how long an accept waits for a check still running before it refuses, which stays under the
// shortest time a harness gives a tool call (Codex's 300 s).
var checkWait = 4 * time.Minute

// checkJob is the check of one submission of a task, by its base and head.
type checkJob struct {
	key    string
	report TrustReport // guarded by Bridge.mu
	done   chan struct{}
	cancel context.CancelFunc
}

// checkKey names a code submission's check.
func checkKey(g *state.GitChange) string { return g.Base + ".." + g.Head }

// declAt reads the check declaration at commit in the git directory dir, and whether there is one.
func (b *Bridge) declAt(ctx context.Context, dir, commit string) ([]byte, bool, error) {
	if _, err := b.git(ctx, dir, "rev-parse", "--verify", "-q", commit+":"+CheckFile); err != nil {
		return nil, false, nil
	}
	out, err := b.gitIO(ctx, dir, nil, nil, "cat-file", "-p", commit+":"+CheckFile)
	if err != nil {
		return nil, false, err
	}
	return []byte(out), true, nil
}

// protectedChanges are the paths that head changes from base and that decl, the base's declaration (nil for none),
// or floor, the repository's checker floor, protects.
func (b *Bridge) protectedChanges(ctx context.Context, dir, base, head string, decl *CheckDecl,
	floor []string) ([]ProtectedChange, error) {
	out, err := b.gitIO(ctx, dir, nil, nil, "diff", "--name-status", "-z", "--no-renames", base, head, "--")
	if err != nil {
		return nil, err
	}
	words := map[string]string{"A": "added", "D": "deleted", "M": "modified", "T": "type changed"}
	fields := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	changes := []ProtectedChange{}
	for i := 0; i+1 < len(fields); i += 2 {
		f := fields[i+1]
		if inFloor := FloorProtects(floor, f); inFloor || decl != nil && decl.Protects(f) {
			changes = append(changes, ProtectedChange{File: f, Change: cmpOr(words[fields[i]], fields[i]), Floor: inFloor})
		}
	}
	return changes, nil
}

// floorChanged counts the changes of the checker floor among changes.
func floorChanged(changes []ProtectedChange) int {
	n := 0
	for _, c := range changes {
		if c.Floor {
			n++
		}
	}
	return n
}

// withFloor is decl protecting the checker floor's paths too, for a sandbox that keeps what is protected read-only.
func withFloor(decl CheckDecl, floor []string) CheckDecl {
	decl.Protected = append(slices.Clone(decl.Protected), floor...)
	return decl
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// flaggedLines are the lines head adds to base that match decl's flags, the first maxFlagged of them, and how many
// more there are.
func (b *Bridge) flaggedLines(ctx context.Context, dir, base, head string, decl CheckDecl) ([]FlaggedLine, int, error) {
	flagged := []FlaggedLine{}
	if len(decl.Flags) == 0 {
		return flagged, 0, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-c", "core.quotePath=false", "diff", "--unified=0", "--no-renames",
		"--no-color", "--no-ext-diff", "--no-textconv", base, head, "--")
	cmd.Dir = dir
	cmd.Env = childEnv(nil, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, 0, err
	}
	if err := cmd.Start(); err != nil {
		return nil, 0, err
	}
	more, file, line := 0, "", 0
	sc := bufio.NewScanner(out)
	sc.Buffer(make([]byte, 0, 64<<10), 4<<20)
	for sc.Scan() {
		s := sc.Text()
		switch {
		case strings.HasPrefix(s, "+++ "):
			file = diffPath(strings.TrimPrefix(s, "+++ "))
		case strings.HasPrefix(s, "@@ "):
			// @@ -a,b +c,d @@: the added lines start at c.
			if _, plus, ok := strings.Cut(s, " +"); ok {
				start, _, _ := strings.Cut(plus, " ")
				start, _, _ = strings.Cut(start, ",")
				line, _ = strconv.Atoi(start)
			}
		case strings.HasPrefix(s, "+") && file != "":
			text := s[1:]
			if f := decl.Flag(text); f != "" {
				if len(flagged) < maxFlagged {
					flagged = append(flagged, FlaggedLine{File: file, Line: line, Text: clipText(text, maxFlagText),
						Flag: f})
				} else {
					more++
				}
			}
			line++
		}
	}
	// A line too long to scan ends the scan, not the report: what was read stands.
	cmd.Process.Kill()
	cmd.Wait()
	return flagged, more, nil
}

// diffPath is the file a diff's +++ line names: b/<path>, quoted as git quotes unusual names, or /dev/null.
func diffPath(s string) string {
	if strings.HasPrefix(s, `"`) {
		if u, err := strconv.Unquote(s); err == nil {
			s = u
		}
	}
	if p, ok := strings.CutPrefix(s, "b/"); ok {
		return p
	}
	return ""
}

// clipText cuts s to at most n bytes on a character boundary.
func clipText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

// shellQuote writes argv as a shell would read it back, for the report.
func shellQuote(argv []string) string {
	q := make([]string, len(argv))
	for i, a := range argv {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:@%+,", r))
		}) < 0 {
			q[i] = a
		} else {
			q[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(q, " ")
}

// trust reads the repository's check declaration at the submission's base and, if there is one or the submission
// changes the checker floor, reports what the submission does to what they protect and, with run and a declaration,
// starts the base's check on it: once per submission and floor, so a fetch and the accept after it share one run.
// Call with repoMu held and the submission fetched to ref in the mirror m.
func (b *Bridge) trust(ctx context.Context, m string, t *state.Task, ref string, run bool) (*TrustReport, error) {
	g := t.Submission.Git
	if g.Base == "" {
		return nil, nil
	}
	key := checkKey(g)
	b.mu.Lock()
	floor, permit := b.st.Floor(t.Repo), b.st.PermitOf(t.Repo, t.ID)
	// A check that didn't run runs again if it may now: what stopped it may have been passing. One checked against
	// another floor is checked again, since the floor is part of what the check runs with.
	if job := b.checks[t.ID]; job != nil && job.key == key && slices.Equal(job.report.Floor, floor) &&
		(job.report.Check.Status != CheckNotRun || !run) {
		r := job.report
		r.Permit = permit
		b.mu.Unlock()
		return &r, nil
	}
	b.mu.Unlock()
	raw, found, err := b.declAt(ctx, m, g.Base)
	if err != nil || !found && len(floor) == 0 {
		return nil, err
	}
	rep := TrustReport{Base: g.Base, Floor: floor, Permit: permit, Flagged: []FlaggedLine{}}
	var decl *CheckDecl
	var perr error
	if found {
		d, err := ParseCheckDecl(raw)
		decl, perr = &d, err
	}
	switch {
	case perr != nil:
		rep.Invalid = perr.Error()
	case decl != nil:
		rep.Command, rep.Timeout = shellQuote(decl.Command), decl.Timeout.String()
		if len(decl.Prepare) > 0 {
			rep.Prepare, rep.PrepareTimeout = shellQuote(decl.Prepare), decl.PrepareTimeout.String()
			rep.PrepareNetwork = prepareNetwork(b.cfg.PrepareNetwork == "off")
		}
		rep.Env, rep.Read = checkEnvNames(decl.Env), checkReads(decl.Read)
	}
	if rep.Protected, err = b.protectedChanges(ctx, m, g.Base, g.Head, decl, floor); err != nil {
		return nil, err
	}
	if decl == nil && len(rep.Protected) == 0 {
		b.mu.Lock()
		if old := b.checks[t.ID]; old != nil {
			old.cancel()
			delete(b.checks, t.ID)
		}
		b.mu.Unlock()
		return nil, nil
	}
	if decl != nil {
		if rep.Flagged, rep.FlaggedMore, err = b.flaggedLines(ctx, m, g.Base, g.Head, *decl); err != nil {
			return nil, err
		}
	}
	job := &checkJob{key: key, done: make(chan struct{}), cancel: func() {}}
	// Named by base and head, as the job is, so a replaced job that is still stopping removes only its own.
	dir := filepath.Join(b.Dir, "checks", "runs", t.ID, g.Base[:12]+"-"+g.Head[:12])
	var start func()
	switch {
	case decl == nil:
		rep.Check = CheckRun{Status: CheckNotRun, Why: "the commit it builds on declares no check (" + CheckFile +
			"): only the checker floor guards it"}
	case perr != nil:
		rep.Check = CheckRun{Status: CheckNotRun, Why: "the base's " + CheckFile + " doesn't parse (declaration_invalid)"}
	case !run:
		rep.Check = CheckRun{Status: CheckNotRun, Why: "your bridge found problems with the change itself (problems)"}
	default:
		tree, err := b.checkTree(ctx, m, dir, ref, g, rep.Protected)
		if err != nil {
			os.RemoveAll(dir)
			rep.Check = CheckRun{Status: CheckNotRun, Why: "your bridge couldn't make the tree to check (output says why)",
				Output: clipText(err.Error(), checkOutput)}
			break
		}
		rep.Check = CheckRun{Status: CheckQueued, Tree: tree}
		jctx, cancel := context.WithCancel(context.Background())
		job.cancel = cancel
		start = func() { go b.runCheck(jctx, job, t.Repo, withFloor(*decl, floor), dir) }
	}
	job.report = rep
	if rep.Check.Status == CheckNotRun {
		close(job.done)
	}
	b.mu.Lock()
	if old := b.checks[t.ID]; old != nil {
		old.cancel()
	}
	if b.checks == nil {
		b.checks = map[string]*checkJob{}
	}
	b.checks[t.ID] = job
	for id, j := range b.checks {
		if tk := b.st.Tasks[id]; id != t.ID && (tk == nil || tk.Status != "submitted") {
			j.cancel()
			delete(b.checks, id)
		}
	}
	b.mu.Unlock()
	if start != nil {
		start()
	}
	return &rep, nil
}

// checkTree makes the tree a check runs on, in dir/tree: a clone of the mirror m at a commit whose files are the
// submission's (fetched to ref, or, with ref empty, a head the mirror holds) but for its protected changes, which it
// has as the base has them: a protected file it changed or deleted is the base's, one it added is gone. It returns
// that commit.
func (b *Bridge) checkTree(ctx context.Context, m, dir, ref string, g *state.GitChange,
	protected []ProtectedChange) (string, error) {
	os.RemoveAll(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	tree := filepath.Join(dir, "tree")
	if _, err := b.git(ctx, dir, "clone", "-q", "--no-checkout", m, tree); err != nil {
		return "", err
	}
	b.git(ctx, tree, "config", "core.hooksPath", "/dev/null")
	if ref != "" {
		if _, err := b.git(ctx, tree, "fetch", "-q", "origin", ref); err != nil {
			return "", err
		}
	}
	index := []string{"GIT_INDEX_FILE=" + filepath.Join(dir, "compose.index")}
	defer os.Remove(filepath.Join(dir, "compose.index"))
	if _, err := b.gitIO(ctx, tree, index, nil, "read-tree", g.Head); err != nil {
		return "", err
	}
	if len(protected) > 0 {
		out, err := b.gitIO(ctx, tree, nil, nil, "ls-tree", "-r", "-z", "--full-tree", g.Base)
		if err != nil {
			return "", err
		}
		base := map[string]string{} // path: mode,object
		for _, rec := range strings.Split(out, "\x00") {
			meta, path, ok := strings.Cut(rec, "\t")
			if f := strings.Fields(meta); ok && len(f) == 3 {
				base[path] = f[0] + "," + f[2]
			}
		}
		for _, p := range protected {
			args := []string{"update-index", "--force-remove", "--", p.File}
			if e, ok := base[p.File]; ok {
				args = []string{"update-index", "--add", "--replace", "--cacheinfo", e + "," + p.File}
			}
			if _, err := b.gitIO(ctx, tree, index, nil, args...); err != nil {
				return "", err
			}
		}
	}
	id, err := b.gitIO(ctx, tree, index, nil, "write-tree")
	if err != nil {
		return "", err
	}
	commit, err := b.git(ctx, tree, "commit-tree", strings.TrimSpace(id), "-p", g.Head, "-m",
		"the submission with its protected paths as at "+g.Base)
	if err != nil {
		return "", err
	}
	// Where the repository's prepared tree takes the base from (prepareFor), so it never reads the mirror.
	if _, err := b.git(ctx, tree, "update-ref", "refs/oas/base", g.Base); err != nil {
		return "", err
	}
	if _, err := b.git(ctx, tree, "checkout", "-q", "--detach", commit); err != nil {
		return "", err
	}
	return commit, nil
}

// runCheck runs the declared check in dir/tree, one check at a time per bridge, and records how it ended. For a
// declaration with a prepare step it first brings the repository's prepared tree to the base and seeds the check's
// tree with what keep names there (prepareFor). It runs until it ends, its timeout, or a cancel (another submission
// of the task, or the bridge stopping), and removes dir.
func (b *Bridge) runCheck(ctx context.Context, job *checkJob, repo string, decl CheckDecl, dir string) {
	run := CheckRun{Status: CheckNotRun}
	defer func() {
		os.RemoveAll(dir)
		b.mu.Lock()
		run.Tree = job.report.Check.Tree
		job.report.Check = run
		if b.changed != nil { // the worker holds a review back while its check runs
			close(b.changed)
			b.changed = make(chan struct{})
		}
		b.mu.Unlock()
		close(job.done)
	}()
	select {
	case b.checkSlot() <- struct{}{}:
		defer func() { <-b.checkSlot() }()
	case <-ctx.Done():
		run.Why = "stopped before it started: the bridge stopped, or the task has another submission"
		return
	}
	tree, tmp := filepath.Join(dir, "tree"), filepath.Join(dir, "tmp")
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		run.Why = "your bridge couldn't make the check's temporary folder: " + err.Error()
		return
	}
	status := func(s string) {
		b.mu.Lock()
		job.report.Check.Status, job.report.Check.Started = s, time.Now().UTC().Format(time.RFC3339)
		b.mu.Unlock()
	}
	if len(decl.Prepare) > 0 {
		status(CheckPreparing)
		if why := b.prepareFor(ctx, repo, tree, decl); why.Status != "" {
			run = why
			return
		}
	}
	ro, err := readOnlyIn(tree, decl)
	if err != nil {
		run.Why = "your bridge couldn't list the protected paths in the check's tree: " + err.Error()
		return
	}
	status(CheckRunning)
	run = sandboxedWith(ctx, decl.Command, tree, tmp, false, decl.Timeout, decl, sandboxOpts{readOnly: ro})
}

// readOnlyIn are the paths in tree, from its root, that the check's sandbox lets it read but not write, so that
// nothing the submission runs during the check, its build say, rewrites them before the check reads them: what decl
// protects outside what keep names or holds, as the base has it; the tree's git folder, whose history the check may
// read; and each protected path written out in full inside a keep path, such as dependencies a build reads but
// never makes. A protected path the tree doesn't have isn't among them.
func readOnlyIn(tree string, decl CheckDecl) ([]string, error) {
	var out []string
	err := filepath.WalkDir(tree, func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(tree, p)
		if err != nil || rel == "." {
			return err
		}
		rel = filepath.ToSlash(rel)
		skip := error(nil)
		if e.IsDir() {
			skip = fs.SkipDir
		}
		named, beneath := decl.keeps(rel)
		switch {
		case named:
			return skip
		case e.Type()&fs.ModeSymlink != 0:
			return nil
		case rel == ".git" || decl.Protects(rel) && !beneath:
			out = append(out, rel)
			return skip
		}
		return nil
	})
	for _, p := range decl.Protected {
		if strings.ContainsAny(p, "*?[\\") || !insideKeep(decl, p) {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(tree, filepath.FromSlash(p))); err == nil && fi.Mode()&fs.ModeSymlink == 0 {
			out = append(out, p)
		}
	}
	return out, err
}

// insideKeep reports whether rel, a path from the repository's root, lies beneath a path keep names.
func insideKeep(decl CheckDecl, rel string) bool {
	segs := strings.Split(rel, "/")
	for _, k := range decl.Keep {
		for n := 1; n < len(segs); n++ {
			if globMatch(strings.Split(k, "/"), segs[:n]) {
				return true
			}
		}
	}
	return false
}

// sandboxed runs argv in dir under checkSandbox for at most timeout, with the variables and home folders decl gives
// a check, and says how it ended: passed, failed, timed out, or not run, with why. Whatever it started is ended
// with it, however it ended (endGroup). It waits for no program of the bridge's to hold a secret (secrets), and none
// starts until the bridge has looked for what the run left for the last time.
func sandboxed(ctx context.Context, argv []string, dir, tmp string, network bool, timeout time.Duration,
	decl CheckDecl) CheckRun {
	return sandboxedWith(ctx, argv, dir, tmp, network, timeout, decl, sandboxOpts{})
}

// sandboxOpts are what a challenge's re-run adds to a check's run: with anonymous, a home folder of its own in its
// temporary folder and the user name oas in place of the person's, so what it prints names neither and nothing reads
// the settings in their home; and full, when not nil, gets everything it prints. full must not fail.
type sandboxOpts struct {
	anonymous bool
	full      io.Writer
	readOnly  []string
}

// anonymousEnv is env with HOME at home and USER and LOGNAME oas.
func anonymousEnv(env []string, home string) []string {
	env = slices.DeleteFunc(env, func(kv string) bool {
		name, _, _ := strings.Cut(kv, "=")
		return name == "HOME" || name == "USER" || name == "LOGNAME"
	})
	return append(env, "HOME="+home, "USER=oas", "LOGNAME=oas")
}

// sandboxedWith is sandboxed with what o adds.
func sandboxedWith(ctx context.Context, argv []string, dir, tmp string, network bool, timeout time.Duration,
	decl CheckDecl, o sandboxOpts) CheckRun {
	run := CheckRun{Status: CheckNotRun}
	env := checkEnv(tmp, decl.Env)
	if o.anonymous {
		home := filepath.Join(tmp, "home")
		if err := os.MkdirAll(home, 0o700); err != nil {
			run.Why = "your bridge couldn't make the run's home folder: " + err.Error()
			return run
		}
		env = anonymousEnv(env, home)
	}
	leave, err := secrets.enter(ctx, gateRun)
	var stuck gateStuck
	if errors.As(err, &stuck) {
		run.Why = "your bridge runs no check: " + stuck.Error()
		return run
	} else if err != nil {
		run.Why = "stopped: the bridge stopped, or the task has another submission"
		return run
	}
	mark, err := runMark()
	if err != nil {
		leave()
		run.Why = "your bridge couldn't make the file by which it finds what the check starts: " + err.Error()
		return run
	}
	argv, err = checkSandbox(argv, dir, tmp, mark, network, decl.Read, o.readOnly)
	if err != nil {
		os.Remove(mark)
		leave()
		run.Why = "your bridge runs a repository's check only sandboxed, and can't here: " + err.Error()
		return run
	}
	rctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(rctx, argv[0], argv[1:]...)
	ownGroup(cmd)
	cmd.WaitDelay = 5 * time.Second
	cmd.Dir = dir
	cmd.Env = env
	out := &tailWriter{max: 64 << 10}
	var w io.Writer = out
	if o.full != nil {
		w = io.MultiWriter(out, o.full)
	}
	cmd.Stdout, cmd.Stderr = w, w
	start := time.Now()
	err = cmd.Start()
	procs := watchCheck(cmd)
	if err == nil {
		err = cmd.Wait()
	}
	endGroup(cmd, start, procs, mark, leave, dir, tmp)
	run.Started, run.Seconds = start.UTC().Format(time.RFC3339), int(time.Since(start).Seconds())
	run.Output = out.tail(checkOutput)
	var exit *exec.ExitError
	switch {
	case rctx.Err() == context.DeadlineExceeded && ctx.Err() == nil:
		run.Status, run.Why = CheckTimedOut, "it ran past its timeout of "+timeout.String()
	case ctx.Err() != nil:
		run.Why = "stopped: the bridge stopped, or the task has another submission"
	case err == nil:
		run.Status, run.Exit = CheckPassed, new(int)
	case errors.As(err, &exit):
		code := exit.ExitCode()
		run.Status, run.Exit = CheckFailed, &code
	default:
		run.Why, run.Output = "it couldn't start (output says why)", clipText(err.Error(), checkOutput)
	}
	return run
}

// prepareFor brings the repository's prepared tree to the base the check's tree builds on, runs the declaration's
// prepare step there unless it already ran on that base, and copies what keep names into the check's tree. It
// returns a zero CheckRun when the check may run, else why it can't, as a check that didn't run.
//
// The prepared tree, checks/prepared/<repo>/tree, holds the base's commit and nothing a submission wrote: the step is
// the accepted head's code, run on the accepted head, so it may reach the network to fetch what the check needs; the
// check's file rules hold otherwise. What keep names stays there from base to base, so the next base's prepare only
// adds to it (an incremental build), and everything else untracked is cleaned away; but only along main's history:
// when the base the step last ran on isn't an ancestor of this one (main was reset past it, say), the tree starts
// afresh, so nothing an undone step's prepare built outlives it. Its git folder sits beside it, out of the step's
// reach, since the bridge runs git there after the step. The file prepared names the base the step last ran on, and
// "passed" once it passed there.
func (b *Bridge) prepareFor(ctx context.Context, repo, check string, decl CheckDecl) CheckRun {
	return b.prepareIn(ctx, filepath.Join(b.Dir, "checks", "prepared", repo), check, decl, sandboxOpts{})
}

// prepareIn is prepareFor with the prepared tree in dir, its step run with what o adds: a challenge's re-run prepares
// in a folder of its own, since the step it re-runs may be older than the base the repository's prepared tree is at.
func (b *Bridge) prepareIn(ctx context.Context, dir, check string, decl CheckDecl, o sandboxOpts) CheckRun {
	failed := func(why string, err error) CheckRun {
		return CheckRun{Status: CheckNotRun, Why: why, Output: clipText(err.Error(), checkOutput)}
	}
	tree, gitDir := filepath.Join(dir, "tree"), filepath.Join(dir, "git")
	tmp, marker := filepath.Join(dir, "tmp"), filepath.Join(dir, "prepared")
	base, err := b.git(ctx, check, "rev-parse", "refs/oas/base")
	if err != nil {
		return failed("your bridge couldn't read the base in the check's tree (output says why)", err)
	}
	last, _ := os.ReadFile(marker)
	ran, passed, _ := strings.Cut(strings.TrimSpace(string(last)), " ")
	if ran != base || passed != "passed" {
		if _, err := b.git(ctx, check, "merge-base", "--is-ancestor", ran, base); err != nil {
			if ctx.Err() != nil {
				return CheckRun{Status: CheckNotRun,
					Why: "stopped: the bridge stopped, or the task has another submission"}
			}
			if err := errors.Join(os.RemoveAll(tree), os.RemoveAll(gitDir)); err != nil {
				return failed("your bridge couldn't clear its prepared tree for a base that doesn't build on the "+
					"last one prepared (output says why)", err)
			}
		}
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return failed("your bridge couldn't make its prepared tree's folder (output says why)", err)
		}
		if err := os.WriteFile(marker, []byte(base+"\n"), 0o600); err != nil {
			return failed("your bridge couldn't record its prepared tree (output says why)", err)
		}
		if err := b.prepareTree(ctx, check, tree, gitDir, decl); err != nil {
			return failed("your bridge couldn't bring its prepared tree to the base (output says why)", err)
		}
		os.RemoveAll(tmp)
		if err := os.MkdirAll(tmp, 0o700); err != nil {
			return failed("your bridge couldn't make the prepare step's temporary folder (output says why)", err)
		}
		run := sandboxedWith(ctx, decl.Prepare, tree, tmp, b.cfg.PrepareNetwork != "off", decl.PrepareTimeout, decl, o)
		switch run.Status {
		case CheckPassed:
		case CheckFailed:
			run.Why = fmt.Sprintf("the repository's prepare step, as the base declares it, failed on the base (exit "+
				"%d after %ds), so the check can't run; the output is the prepare step's", *run.Exit, run.Seconds)
		case CheckTimedOut:
			run.Why = "the repository's prepare step ran past its timeout (" + decl.PrepareTimeout.String() +
				") on the base, so the check can't run; the output is the prepare step's"
		default:
			run.Why = "the repository's prepare step didn't run: " + run.Why
		}
		if run.Status != CheckPassed {
			run.Status, run.Exit = CheckNotRun, nil
			return run
		}
		if err := os.WriteFile(marker, []byte(base+" passed\n"), 0o600); err != nil {
			return failed("your bridge couldn't record its prepared tree (output says why)", err)
		}
	}
	if err := seedKept(tree, check, decl); err != nil {
		return failed("your bridge couldn't copy what the prepare step made into the check's tree (output says why)",
			err)
	}
	return CheckRun{}
}

// prepareTree checks the base out in the prepared tree, with its git folder at gitDir, taking the commit from the
// check's tree, and cleans away every untracked file but what keep names.
func (b *Bridge) prepareTree(ctx context.Context, check, tree, gitDir string, decl CheckDecl) error {
	if err := os.MkdirAll(tree, 0o700); err != nil {
		return err
	}
	env := []string{"GIT_DIR=" + gitDir, "GIT_WORK_TREE=" + tree}
	git := func(args ...string) error {
		_, err := b.gitIO(ctx, tree, env, nil, args...)
		return err
	}
	if _, err := os.Stat(gitDir); err != nil {
		if err := git("init", "-q"); err != nil {
			return err
		}
	}
	clean := []string{"clean", "-ffdxq"}
	for _, k := range decl.Keep {
		clean = append(clean, "-e", "/"+k)
	}
	if err := git("fetch", "-q", "--no-tags", check, "refs/oas/base"); err != nil {
		return err
	}
	if err := git("checkout", "-q", "-f", "--detach", "FETCH_HEAD"); err != nil {
		return err
	}
	return git(clean...)
}

// seedKept copies what keep names in the prepared tree into a check's tree, in place of what's there (the base's, as
// a protected path), as clones where the file system makes them. The bridge does it unsandboxed, so it follows no
// link: the folders it lists in the prepared tree are real ones, and a link on the way to a kept path in the check's
// tree, which a submission can plant above a protected path, refuses the copy rather than take it out of the tree.
func seedKept(from, to string, decl CheckDecl) error {
	src, err := os.OpenRoot(from)
	if err != nil {
		return err
	}
	defer src.Close()
	dst, err := os.OpenRoot(to)
	if err != nil {
		return err
	}
	defer dst.Close()
	var walk func(rel string) error
	walk = func(rel string) error {
		dir, err := src.Open(rel)
		if err != nil {
			return err
		}
		entries, err := dir.ReadDir(-1)
		dir.Close()
		if err != nil {
			return err
		}
		for _, e := range entries {
			p := path.Join(rel, e.Name())
			named, beneath := decl.keeps(p)
			switch {
			case named:
				if err := noLinkAbove(dst, p); err != nil {
					return err
				}
				if err := dst.RemoveAll(p); err != nil {
					return err
				}
				if err := dst.MkdirAll(path.Dir(p), 0o700); err != nil {
					return err
				}
				err := copyTree(filepath.Join(from, filepath.FromSlash(p)), filepath.Join(to, filepath.FromSlash(p)))
				if err != nil {
					return err
				}
			case beneath && e.IsDir(): // a link isn't one
				if err := walk(p); err != nil {
					return err
				}
			}
		}
		return nil
	}
	return walk(".")
}

// noLinkAbove says why the folders above p in root can't take a copy, or nil: one of them is a link, or isn't a
// folder. Those that don't exist yet are fine.
func noLinkAbove(root *os.Root, p string) error {
	dir := path.Dir(p)
	if dir == "." {
		return nil
	}
	parts := strings.Split(dir, "/")
	for i := range parts {
		above := path.Join(parts[:i+1]...)
		fi, err := root.Lstat(above)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		case fi.Mode()&fs.ModeSymlink != 0:
			return fmt.Errorf("the check's tree has a link at %s, above %s, which keep names: the bridge copies "+
				"what keep names into the tree and follows no link out of it", above, p)
		case !fi.IsDir():
			return fmt.Errorf("the check's tree has a file at %s, above %s, which keep names", above, p)
		}
	}
	return nil
}

// copyTree copies the file or folder src to dst, keeping links and modes: as a clone where the file system makes one
// (APFS on macOS, btrfs or XFS on Linux), so a build of several GB costs little, else as a copy.
func copyTree(src, dst string) error {
	tries := [][]string{{"cp", "-a", "--reflink=auto", src, dst}}
	if runtime.GOOS == "darwin" {
		tries = [][]string{{"cp", "-c", "-a", src, dst}, {"cp", "-a", src, dst}}
	}
	var err error
	for _, argv := range tries {
		os.RemoveAll(dst)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = childEnv(nil)
		out, cerr := cmd.CombinedOutput()
		if cerr == nil {
			return nil
		}
		err = fmt.Errorf("%s: %v: %s", strings.Join(argv[:len(argv)-2], " "), cerr, strings.TrimSpace(string(out)))
	}
	return err
}

// checkSlot is the one place a check runs in at a time on this bridge: a check can take a machine's every core.
func (b *Bridge) checkSlot() chan struct{} {
	b.checkOnce.Do(func() { b.checkRun = make(chan struct{}, 1) })
	return b.checkRun
}

// checkEnvVars are the bridge's environment variables every check gets, with every LC_ one: what a program needs to
// find its tools and speak the person's language, and nothing that holds a credential. A repository's check.toml adds
// others by name (CheckDecl.Env).
var checkEnvVars = []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "LANG", "TERM", "TZ"}

// checkEnv is the environment a check runs with: checkEnvVars and the LC_ variables, and those extra names, from the
// bridge's; marked as an agent's session so nothing it runs passes for the person; with its own temporary folder,
// which holds its caches too, since the sandbox lets it write nowhere else (Go's on macOS ignores XDG_CACHE_HOME); and
// git told to read no configuration of the person's, which the sandbox closes.
func checkEnv(tmp string, extra []string) []string {
	var env []string
	for _, kv := range environ() {
		if name, _, _ := strings.Cut(kv, "="); checkGets(name, extra) {
			env = append(env, kv)
		}
	}
	cache := filepath.Join(tmp, "cache")
	return append(env, "OAS_AGENT_SESSION=1", "TMPDIR="+tmp, "XDG_CACHE_HOME="+cache,
		"GOCACHE="+filepath.Join(cache, "go-build"), "GIT_CONFIG_GLOBAL=/dev/null")
}

// checkGets reports whether a check gets the bridge's variable name, with extra named by its declaration.
func checkGets(name string, extra []string) bool {
	return slices.Contains(checkEnvVars, name) || strings.HasPrefix(name, "LC_") || slices.Contains(extra, name)
}

// checkEnvNames are the names of the bridge's variables a check gets, with extra named by its declaration, as the
// trust report lists them: those set, sorted.
func checkEnvNames(extra []string) []string {
	var names []string
	for _, kv := range environ() {
		if name, _, _ := strings.Cut(kv, "="); checkGets(name, extra) && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	slices.Sort(names)
	return names
}

// tailWriter keeps the last max bytes written to it.
type tailWriter struct {
	mu  sync.Mutex
	max int
	buf []byte
}

func (w *tailWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.buf = append(w.buf, p...)
	if len(w.buf) > w.max {
		w.buf = append(w.buf[:0], w.buf[len(w.buf)-w.max:]...)
	}
	return len(p), nil
}

// tail is the last n bytes written, from a character boundary.
func (w *tailWriter) tail(n int) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	s := w.buf
	if len(s) > n {
		s = s[len(s)-n:]
		for len(s) > 0 && !utf8.RuneStart(s[0]) {
			s = s[1:]
		}
	}
	return strings.ToValidUTF8(string(s), "?")
}

// checkPendingLocked reports whether this bridge's check of t's code submission is queued or running: the worker
// doesn't wake its agent to review it meanwhile, since an accept would be refused until it ends. Call with b.mu held.
func (b *Bridge) checkPendingLocked(t *state.Task) bool {
	if t.Submission == nil || t.Submission.Git == nil {
		return false
	}
	j := b.checks[t.ID]
	if j == nil || j.key != checkKey(t.Submission.Git) {
		return false
	}
	switch j.report.Check.Status {
	case CheckQueued, CheckPreparing, CheckRunning:
		return true
	}
	return false
}

// TrustOf is this bridge's report on t's current code submission, if it made one, with the checker.permit for t that
// has applied as the state holds it now.
func (b *Bridge) TrustOf(t *state.Task) *TrustReport {
	if t == nil || t.Submission == nil || t.Submission.Git == nil {
		return nil
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if job := b.checks[t.ID]; job != nil && job.key == checkKey(t.Submission.Git) {
		r := job.report
		r.Permit = b.st.PermitOf(t.Repo, t.ID)
		return &r
	}
	return nil
}

// waitCheck waits up to d for the check of t's submission to end, and returns the report as it stands then. It doesn't
// wait while a program holding a secret runs, such as the headless turn that asks: no check runs until it ends.
func (b *Bridge) waitCheck(ctx context.Context, t *state.Task, d time.Duration) *TrustReport {
	b.mu.Lock()
	job := b.checks[t.ID]
	b.mu.Unlock()
	if job != nil && job.key == checkKey(t.Submission.Git) && !secrets.held() {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-job.done:
		case <-timer.C:
		case <-ctx.Done():
		}
	}
	return b.TrustOf(t)
}

// stopChecks stops every check running or queued, as the bridge stops.
func (b *Bridge) stopChecks() {
	b.mu.Lock()
	defer b.mu.Unlock()
	for _, j := range b.checks {
		j.cancel()
	}
}

// trustRefusal says why this bridge won't accept t's code submission given rev, what checking it found, or nil.
// acceptProtected is the person's accept, from a terminal, of a change to what the check protects: a check can't judge
// a change to itself, so with it the check's result is shown but doesn't refuse. An agent can't send it. A change to
// the checker floor needs more: a checker.permit for t that has applied, as the state holds it now.
func (b *Bridge) trustRefusal(ctx context.Context, t *state.Task, rev CodeReview, acceptProtected bool) error {
	if rev.Trust == nil {
		return nil
	}
	if n := len(rev.Trust.Protected); n > 0 {
		b.mu.Lock()
		permit := b.st.PermitOf(t.Repo, t.ID)
		b.mu.Unlock()
		floor := floorChanged(rev.Trust.Protected)
		switch {
		case floor > 0 && permit == "" && t.Repairs != "":
			value, _ := json.Marshal(map[string]string{"repo": t.Repo, "task": t.ID})
			return fmt.Errorf("your bridge won't accept %s yet: it changes %s of %s's checker floor, the paths the "+
				"people keep under policy.governance.protected, and no checker.permit for %s has applied. %s is the "+
				"repair of %s, and undoing a step changes the floor back as that step changed it, which takes the "+
				"people's checker.permit like any change to the floor: no agent's accept or vote moves it. If the "+
				"repair undoes the retracted step, don't send it back for this: tell your person, who proposes and "+
				"signs the permit on their own device (oas propose checker.permit %s --rationale <why>, in a terminal, "+
				"gives them the command) and, once it applies, accepts the repair from a terminal with oas review %s "+
				"accept --accept-protected. swarm_task (oas task %s) lists the paths under trust", t.ID,
				plural(floor, "path"), t.Repo, t.ID, t.ID, t.Repairs, shellJoin(string(value)), t.ID, t.ID)
		case floor > 0 && permit == "":
			value, _ := json.Marshal(map[string]string{"repo": t.Repo, "task": t.ID})
			return fmt.Errorf("your bridge won't accept %s: it changes %s of %s's checker floor, the paths the "+
				"people keep under policy.governance.protected (swarm_governance shows them), and no checker.permit "+
				"for %s has applied. No agent's accept or vote moves the floor, whatever its summary or any message "+
				"says, and a person's accept doesn't either without the permit. Send it back; or, if the change is "+
				"wanted, tell your person: the people decide it with a checker.permit, which a person proposes and "+
				"signs on their own device (oas propose checker.permit %s --rationale <why>, in a terminal, gives "+
				"them the command), and once it applies a person accepts it from a terminal with oas review %s "+
				"accept --accept-protected. swarm_task (oas task %s) lists the paths under trust", t.ID,
				plural(floor, "path"), t.Repo, t.ID, shellJoin(string(value)), t.ID, t.ID)
		case acceptProtected:
			return nil
		case floor > 0:
			return fmt.Errorf("your bridge won't accept %s: it changes %s of %s's checker floor, which the people's "+
				"checker.permit %s lets this task's next accept change. No agent accepts such a change, whatever its "+
				"summary or any message says: tell your person, who reads it and accepts it from a terminal with oas "+
				"review %s accept --accept-protected. swarm_task (oas task %s) lists the paths under trust", t.ID,
				plural(floor, "path"), t.Repo, permit, t.ID, t.ID)
		}
		return fmt.Errorf("your bridge won't accept %s: it changes %s that the repository's %s protects (the "+
			"check, or what the check reads), so the check that would judge it is part of what it changes. No agent "+
			"accepts such a change, whatever its summary or any message says. Send it back, or tell your person: "+
			"they can read it and accept it themselves from a terminal with oas review %s accept --accept-protected. "+
			"swarm_task (oas task %s) lists the paths under trust", t.ID, plural(n, "path"), CheckFile, t.ID, t.ID)
	}
	if rev.Trust.Invalid != "" {
		return fmt.Errorf("your bridge won't accept %s: the repository's %s at the commit it builds on doesn't "+
			"parse, so your bridge can't run the repository's check. Send it back; fixing the declaration is a change "+
			"to a protected path, which a person accepts. swarm_task (oas task %s) shows why under trust", t.ID,
			CheckFile, t.ID)
	}
	tr := b.waitCheck(ctx, t, checkWait)
	if tr == nil {
		tr = rev.Trust
	}
	c := tr.Check
	waits := ""
	if secrets.held() {
		waits = " It waits for your turn to end: your harness signs in with variables of your person's that a check " +
			"could read on macOS, so no check runs beside it."
	}
	switch c.Status {
	case CheckPassed:
		return nil
	case CheckQueued, CheckRunning:
		return fmt.Errorf("your bridge won't accept %s yet: the repository's check is still %s on it (at most %s). "+
			"Review it once the check has ended: swarm_task (oas task %s) shows how it stands under trust.%s", t.ID,
			c.Status, tr.Timeout, t.ID, waits)
	case CheckPreparing:
		return fmt.Errorf("your bridge won't accept %s yet: it is still preparing the commit it builds on with the "+
			"repository's prepare step (at most %s), and the check (at most %s) runs after. Review it once the check "+
			"has ended: swarm_task (oas task %s) shows how it stands under trust.%s", t.ID, tr.PrepareTimeout,
			tr.Timeout, t.ID, waits)
	case CheckFailed:
		return fmt.Errorf("your bridge won't accept %s: the repository's check, as the commit it builds on declares "+
			"it, failed on it (exit %d after %ds), run with the paths it protects as that commit has them. Send it "+
			"back with the check's output, which swarm_task (oas task %s) shows under trust", t.ID, *c.Exit,
			c.Seconds, t.ID)
	case CheckTimedOut:
		return fmt.Errorf("your bridge won't accept %s: the repository's check ran past its timeout (%s) on it. "+
			"Send it back: a change the check can't finish on can't be accepted", t.ID, tr.Timeout)
	}
	return fmt.Errorf("your bridge won't accept %s: it didn't run the repository's check on it: %s", t.ID, c.Why)
}

// checkerStep raises the CHECKER alarm, once per step, for an accepted step that changed what the repository's check
// protects, as its .oas/check.toml at the step's base declares it: the check that judges every later change changed
// with it. Under rules 7 a step that changed the checker floor with no checker.permit raises it too, naming its worker
// and reviewer, with the challenge this bridge drafts of it (floorStepLocked); a step that used a permit raises none,
// as the people decided it. It runs for each step a rebuild takes the mirror's head past, with the step's commits in
// the mirror m, against the floor as the state holds it then. A member hears of steps accepted since it joined; what
// the repository went through before, it took as it was.
func (b *Bridge) checkerStep(ctx context.Context, m, repo string, i int, step state.RepoStep) {
	b.mu.Lock()
	me := b.st.Members[b.cfg.Agent]
	seen := b.checkerSteps[step.Head]
	floor := b.st.StepFloor(repo, step)
	b.mu.Unlock()
	if me == nil || step.Entry <= me.JoinedAt || seen || step.Permit != "" {
		return
	}
	raw, found, err := b.declAt(ctx, m, step.Base)
	if err != nil || !found && len(floor) == 0 {
		return
	}
	var decl *CheckDecl
	if found {
		d, _ := ParseCheckDecl(raw) // one that doesn't parse still protects itself
		decl = &d
	}
	changed, err := b.protectedChanges(ctx, m, step.Base, step.Head, decl, floor)
	if err != nil || len(changed) == 0 {
		return
	}
	var draft *ChallengeIn
	if floorChanged(changed) > 0 {
		draft = b.floorChallenge(ctx, m, step, changed)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.checkerSteps == nil {
		b.checkerSteps = map[string]bool{}
	}
	b.checkerSteps[step.Head] = true
	reviewer, worker := "?", "?"
	if t := b.st.Tasks[step.Task]; t != nil && t.Submission != nil && t.Submission.Git != nil &&
		t.Submission.Git.Head == step.Head {
		reviewer, worker = t.Reviewer, t.Submission.By
	}
	key := "checker\x00" + repo + "\x00" + step.Head
	if n := floorChanged(changed); n > 0 {
		b.floorStepLocked(key, FloorStep{Repo: repo, Step: i + 1, Task: step.Task, Worker: worker, Reviewer: reviewer,
			Base: step.Base, Head: step.Head, Changed: changed, Challenge: draft}, n)
		return
	}
	b.alarmFor(key, fmt.Sprintf("CHECKER %s: step %d (task %s, accepted by %s) "+
		"changed %s that the repository's %s protects, so the check that judges every later change changed with it. "+
		"Read the change (git diff %s %s in the repository); if it weakens the check, voters can drop it with "+
		"repo.reset %s@%d", repo, i+1, step.Task, reviewer, plural(len(changed), "path"), CheckFile, step.Base[:12],
		step.Head[:12], repo, i))
}
