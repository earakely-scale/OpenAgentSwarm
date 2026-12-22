package bridge

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Shared repositories move between members as git bundles. The bridge does every git operation outside the agent's
// sandbox: it rebuilds each repository from the accepted bundles in log order, checks the result against the head
// the log names, keeps the agent's clone in the workspace, and quarantines the repository's own agent config.

// quarantined are files a repository may carry that a harness would load as instructions, settings, hooks or tools.
var quarantined = []string{"CLAUDE.md", "AGENTS.md", "GEMINI.md", ".claude", ".mcp.json", ".codex", ".cursor",
	".gemini", ".github/copilot-instructions.md", ".windsurfrules", ".cursorrules"}

// quarantinedNested are instruction files a harness also loads from subfolders.
var quarantinedNested = map[string]bool{"CLAUDE.md": true, "AGENTS.md": true, "GEMINI.md": true}

func (b *Bridge) git(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := b.gitIO(ctx, dir, nil, nil, args...)
	return strings.TrimSpace(out), err
}

// gitAgain are the git commands that give the same result when run twice: reads, and writes that set a ref or HEAD
// to a value. A git killed by a signal runs one of them once more.
var gitAgain = map[string]bool{"branch": true, "cat-file": true, "diff": true, "for-each-ref": true, "log": true,
	"ls-files": true, "ls-tree": true, "merge-base": true, "rev-list": true, "rev-parse": true, "status": true,
	"symbolic-ref": true, "update-ref": true}

// gitIO runs git as git does, with extra environment and stdin, and returns its output untrimmed. A command of
// gitAgain whose git dies on a signal it didn't get from ctx runs once more: CI's macOS runners have seen git
// segfault now and then.
func (b *Bridge) gitIO(ctx context.Context, dir string, env []string, stdin []byte, args ...string) (string, error) {
	for try := 1; ; try++ {
		// Auto gc runs in the foreground: detached, it would repack a mirror after its git returned and repoMu was
		// released, deleting packs a review's clone was copying.
		cmd := exec.CommandContext(ctx, "git", append([]string{"-c", "core.hooksPath=/dev/null", "-c",
			"protocol.allow=never", "-c", "protocol.file.allow=always", "-c", "commit.gpgsign=false",
			"-c", "gc.autoDetach=false", "-c", "maintenance.autoDetach=false",
			"-c", "user.name=" + b.cfg.Agent, "-c", "user.email=" + b.email()}, args...)...)
		cmd.Dir = dir
		cmd.Env = childEnv(nil, append([]string{"GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_EDITOR=true", "GIT_SEQUENCE_EDITOR=true"}, env...)...)
		if stdin != nil {
			cmd.Stdin = bytes.NewReader(stdin)
		}
		var stdout, stderr bytes.Buffer
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if err != nil && try == 1 && len(args) > 0 && gitAgain[args[0]] && ctx.Err() == nil && killed(err) {
			continue
		}
		if err != nil {
			return stdout.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err,
				strings.TrimSpace(stderr.String()+stdout.String()))
		}
		return stdout.String(), nil
	}
}

// killed reports whether a command ended on a signal rather than exiting, as a git that crashes does.
func killed(err error) bool {
	var ee *exec.ExitError
	return errors.As(err, &ee) && ee.ProcessState != nil && !ee.Exited()
}

func (b *Bridge) email() string {
	short := b.cfg.SwarmID
	if len(short) > 16 {
		short = short[:16]
	}
	return b.cfg.Agent + "@" + short + ".oas.invalid"
}

func (b *Bridge) repo(name string) (state.Repo, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	r := b.st.Repos[name]
	if r == nil {
		return state.Repo{}, fmt.Errorf("no repository %q", name)
	}
	return *deepCopy(r), nil
}

func (b *Bridge) mirrorDir(name string) string { return filepath.Join(b.Dir, "repos", name+".git") }

// RepoWorktree is where the agent works on a repository.
func (b *Bridge) RepoWorktree(name string) string { return filepath.Join(b.cfg.Workspace, name) }

// SyncResult reports a repository sync.
type SyncResult struct {
	Dir         string   `json:"dir"`
	Head        string   `json:"head"`
	Steps       int      `json:"steps"`
	Quarantined []string `json:"quarantined,omitempty"`
	Branch      string   `json:"branch,omitempty"`
	Note        string   `json:"note,omitempty"`
}

// mirrorSync is a sync of a repository's mirror under way, which every caller that needs that repository joins.
type mirrorSync struct {
	head    string // the logged head it brings the mirror to
	steps   int    // and how many accepted steps that head has
	waiters int    // the callers waiting for it; the last to give up stops it
	cancel  context.CancelFunc
	done    chan struct{}
	err     error
}

// syncMirror brings the private mirror up to r: it fetches, in log order, the bundles of the accepted steps the mirror
// doesn't hold yet, and checks the result. A sync of the repository already under way is joined rather than started
// again: the caller waits for it, and for a sync to the same head takes its result. It runs until it ends or every
// caller waiting for it has given up, so a command that gives up mid-rebuild leaves it running for the next. It
// records what it found for swarm_repos, and returns a *BrokenStep for a step that doesn't rebuild.
func (b *Bridge) syncMirror(ctx context.Context, r state.Repo) error {
	for {
		b.mu.Lock()
		f := b.mirrorSyncs[r.Name]
		if f == nil {
			f = b.startSyncLocked(r)
		}
		f.waiters++
		b.mu.Unlock()
		select {
		case <-f.done:
			if f.head == r.Head && f.steps == len(r.Steps) {
				return f.err
			}
			// It was bringing the mirror to another head; ours applies only what that one didn't.
		case <-ctx.Done():
			b.mu.Lock()
			f.waiters--
			last := f.waiters == 0
			if last && b.mirrorSyncs[r.Name] == f {
				delete(b.mirrorSyncs, r.Name)
			}
			b.mu.Unlock()
			if last {
				f.cancel()
				<-f.done
			}
			return ctx.Err()
		}
	}
}

// startSyncLocked starts bringing the mirror up to r, one repository at a time. Call with b.mu held.
func (b *Bridge) startSyncLocked(r state.Repo) *mirrorSync {
	ctx, cancel := context.WithCancel(context.Background())
	f := &mirrorSync{head: r.Head, steps: len(r.Steps), cancel: cancel, done: make(chan struct{})}
	if b.mirrorSyncs == nil {
		b.mirrorSyncs = map[string]*mirrorSync{}
	}
	b.mirrorSyncs[r.Name] = f
	go func() {
		defer close(f.done)
		defer cancel()
		b.repoMu.Lock()
		err := b.rebuild(ctx, r)
		b.repoMu.Unlock()
		var broken *BrokenStep
		b.mu.Lock()
		defer b.mu.Unlock()
		if err == nil || errors.As(err, &broken) {
			if b.repoChecks == nil {
				b.repoChecks = map[string]repoCheck{}
			}
			b.repoChecks[r.Name] = repoCheck{Head: r.Head, Broken: broken}
		}
		if b.mirrorSyncs[r.Name] == f {
			delete(b.mirrorSyncs, r.Name)
		}
		f.err = err
	}()
	return f
}

// RepoRebuild is a repository rebuild under way, which oas status shows as repo_rebuild, so a command waiting on it
// can say what it waits for: the repository, how many of its accepted steps' bundles are applied, of how many, and
// how many the mirror already held when it began (none on a first rebuild).
type RepoRebuild struct {
	Repo  string `json:"repo"`
	Done  int    `json:"done"`
	Steps int    `json:"steps"`
	Kept  int    `json:"kept"`
}

// rebuildAt records that the rebuild of r has applied done of its steps, kept of which the mirror held before.
func (b *Bridge) rebuildAt(r state.Repo, done, kept int) {
	b.mu.Lock()
	b.rebuilding = &RepoRebuild{Repo: r.Name, Done: done, Steps: len(r.Steps), Kept: kept}
	b.mu.Unlock()
}

// rebuild fetches into the mirror the bundles of r's steps it doesn't hold, in log order, and checks each. The mirror
// lives in the membership folder, so what a rebuild applied is kept across commands and restarts; a step already
// there costs nothing, and a rebuild shows in the status only while it has bundles to apply.
func (b *Bridge) rebuild(ctx context.Context, r state.Repo) error {
	defer func() {
		b.mu.Lock()
		b.rebuilding = nil
		b.mu.Unlock()
	}()
	m := b.mirrorDir(r.Name)
	if _, err := os.Stat(filepath.Join(m, "HEAD")); err != nil {
		if err := os.MkdirAll(m, 0o700); err != nil {
			return err
		}
		if _, err := b.git(ctx, m, "init", "-q", "--bare"); err != nil {
			return err
		}
	} else if tags, _ := b.git(ctx, m, "for-each-ref", "--format=delete %(refname)", "refs/tags/"); tags != "" {
		// Tags a bundle carried in before bundles were fetched without them. Accepted history is only branch heads.
		b.gitIO(ctx, m, nil, []byte(tags+"\n"), "update-ref", "--stdin")
	}
	held, err := b.heldSteps(ctx, m, r.Steps)
	if err != nil {
		return err
	}
	checked, _ := b.git(ctx, m, "rev-parse", "-q", "--verify", "refs/heads/main")
	kept := 0
	for _, h := range held {
		if h {
			kept++
		}
	}
	done := kept
	for i, step := range r.Steps {
		if held[i] {
			continue
		}
		b.rebuildAt(r, done, kept)
		done++
		if _, err := b.git(ctx, m, "cat-file", "-e", step.Head+"^{commit}"); err == nil {
			continue
		}
		file, err := b.bundleFile(ctx, step.Bundle)
		if err != nil {
			return fmt.Errorf("step %d (task %s): %w", i+1, step.Task, err)
		}
		refspec := "+refs/heads/*:refs/swarm/steps/" + fmt.Sprint(i+1) + "/*"
		_, err = b.git(ctx, m, "fetch", "-q", "--no-tags", file, refspec)
		if err != nil {
			// Only a bundle git itself finds wrong makes the step broken, since that sends voters to drop it: a
			// fetch that failed for a local reason (a lock, a resource, a rebuild stopped) is tried again, then
			// reported as it is.
			if _, verr := b.git(ctx, m, "bundle", "verify", "-q", file); verr != nil && ctx.Err() == nil {
				os.Remove(file)
				return b.badStep(r.Name, i, step, "its bundle doesn't apply to the steps before it")
			}
			if _, err = b.git(ctx, m, "fetch", "-q", "--no-tags", file, refspec); err != nil {
				os.Remove(file)
				return fmt.Errorf("step %d (task %s): %w", i+1, step.Task, err)
			}
		}
		os.Remove(file)
		b.mu.Lock()
		if b.bundlesApplied == nil {
			b.bundlesApplied = map[string]int{}
		}
		b.bundlesApplied[r.Name]++
		b.mu.Unlock()
		if _, err := b.git(ctx, m, "cat-file", "-e", step.Head+"^{commit}"); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return b.badStep(r.Name, i, step, "its bundle doesn't contain its head "+step.Head)
		}
		if step.Base != "" {
			if _, err := b.git(ctx, m, "merge-base", "--is-ancestor", step.Base, step.Head); err != nil {
				if ctx.Err() != nil {
					return ctx.Err()
				}
				return b.badStep(r.Name, i, step, "its head doesn't build on its base")
			}
		}
	}
	if r.Head == "" {
		b.git(ctx, m, "update-ref", "-d", "refs/heads/main")
		return nil
	}
	if _, err := b.git(ctx, m, "update-ref", "refs/heads/main", r.Head); err != nil {
		return err
	}
	got, err := b.git(ctx, m, "rev-parse", "refs/heads/main")
	if err != nil || got != r.Head {
		return fmt.Errorf("rebuilt repository is at %s, the log says %s", got, r.Head)
	}
	// The steps past the head this mirror was last checked at landed since: say which changed the check.
	from := 0
	for i, step := range r.Steps {
		if step.Head == checked {
			from = i + 1
		}
	}
	for i := from; i < len(r.Steps); i++ {
		if r.Steps[i].Base != "" {
			b.checkerStep(ctx, m, r.Name, i, r.Steps[i])
		}
	}
	return nil
}

// heldSteps says which steps' heads the mirror holds, asking one git for all of them.
func (b *Bridge) heldSteps(ctx context.Context, m string, steps []state.RepoStep) ([]bool, error) {
	held := make([]bool, len(steps))
	if len(steps) == 0 {
		return held, nil
	}
	var in bytes.Buffer
	for _, s := range steps {
		in.WriteString(s.Head + "^{commit}\n")
	}
	out, err := b.gitIO(ctx, m, nil, in.Bytes(), "cat-file", "--batch-check=%(objectname)")
	if err != nil {
		return nil, err
	}
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != len(steps) {
		return nil, fmt.Errorf("git cat-file answered %d lines for %d steps", len(lines), len(steps))
	}
	for i, l := range lines {
		held[i] = l == steps[i].Head
	}
	return held, nil
}

// repoCheck is what this bridge found when it last rebuilt a repository at a logged head.
type repoCheck struct {
	Head   string
	Broken *BrokenStep
}

// BrokenStep is an accepted step this bridge can't rebuild. The rules can't see inside a bundle, so only a reviewer
// whose bridge skipped VerifyCode lets one in, and the repository can't advance past it until voters reset it.
type BrokenStep struct {
	Repo     string `json:"repo"`
	Step     int    `json:"step"`
	Task     string `json:"task"`
	Reviewer string `json:"reviewer"`
	Head     string `json:"head"`
	Why      string `json:"why"`
}

func (e *BrokenStep) Error() string {
	return fmt.Sprintf("repository %s can't be rebuilt: step %d (task %s, accepted by %s) %s. Voters can drop it: "+
		"propose repo.reset with the value %s", e.Repo, e.Step, e.Task, e.Reviewer, e.Why, e.Reset())
}

// Reset is the repo.reset value that keeps every step before the broken one.
func (e *BrokenStep) Reset() string { return fmt.Sprintf("%s@%d", e.Repo, e.Step-1) }

// checkRepos rebuilds in the background each repository whose logged head this bridge hasn't checked, when this
// member is a voter or already mirrors it, so a step no one can rebuild raises its alarm as it lands, not at the next
// sync, and voters can act on it.
func (b *Bridge) checkRepos(ctx context.Context) {
	for ctx.Err() == nil {
		ch := b.changes()
		b.CheckRepos(ctx, false)
		b.waitOn(ctx, ch, 30*time.Second)
	}
}

// CheckRepos rebuilds the repositories whose current heads this bridge hasn't checked: all of them, or with all false
// only those it mirrors or, as a voter, answers for.
func (b *Bridge) CheckRepos(ctx context.Context, all bool) {
	b.mu.Lock()
	voter := b.st.IsVoter(b.cfg.Agent)
	var todo []state.Repo
	for name, r := range b.st.Repos {
		if c, ok := b.repoChecks[name]; ok && c.Head == r.Head {
			continue
		}
		if !all && !voter {
			if _, err := os.Stat(filepath.Join(b.mirrorDir(name), "HEAD")); err != nil {
				continue
			}
		}
		todo = append(todo, *deepCopy(r))
	}
	b.mu.Unlock()
	sort.Slice(todo, func(i, j int) bool { return todo[i].Name < todo[j].Name })
	for _, r := range todo {
		if err := b.syncMirror(ctx, r); err != nil && b.log != nil {
			b.log.Printf("repository %s: %v", r.Name, err)
		}
	}
}

// brokenLocked is the broken step this bridge found at a repository's current head, if any. Call with b.mu held.
func (b *Bridge) brokenLocked(name string) *BrokenStep {
	r, c := b.st.Repos[name], b.repoChecks[name]
	if r == nil || c.Broken == nil || c.Head != r.Head {
		return nil
	}
	return c.Broken
}

// badStep raises an alarm, once per step, for an accepted step that doesn't rebuild, and returns it as an error.
func (b *Bridge) badStep(repo string, i int, step state.RepoStep, why string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	e := &BrokenStep{Repo: repo, Step: i + 1, Task: step.Task, Reviewer: "?", Head: step.Head, Why: why}
	if t := b.st.Tasks[step.Task]; t != nil && t.Submission != nil && t.Submission.Git != nil &&
		t.Submission.Git.Head == step.Head {
		e.Reviewer = t.Reviewer
	}
	if !b.badSteps[step.Head] {
		if b.badSteps == nil {
			b.badSteps = map[string]bool{}
		}
		b.badSteps[step.Head] = true
		b.alarmFor("repo\x00"+repo+"\x00"+step.Head, fmt.Sprintf("REPO %s: step %d (task %s, accepted by %s) "+
			"doesn't rebuild: %s", repo, e.Step, e.Task, e.Reviewer, why))
	}
	return e
}

func (b *Bridge) bundleFile(ctx context.Context, digest string) (string, error) {
	data, err := b.download(ctx, digest)
	if err != nil {
		return "", err
	}
	f, err := os.CreateTemp(b.Dir, "bundle-*.bundle")
	if err != nil {
		return "", err
	}
	defer f.Close()
	_, err = f.Write(data)
	return f.Name(), err
}

// RepoSync brings the agent's clone of a repository up to the logged head, on the branch of the claimed task it names
// (or, when task is empty, the claimed task whose branch is checked out, else the first claimed task in the repo). A
// claimed branch built on a head a reset dropped is rebuilt on the logged head from its own changes alone.
func (b *Bridge) RepoSync(ctx context.Context, name, task string) (SyncResult, error) {
	r, err := b.repo(name)
	if err != nil {
		return SyncResult{}, err
	}
	if err := b.syncMirror(ctx, r); err != nil {
		return SyncResult{}, err
	}
	wt := b.RepoWorktree(name)
	res := SyncResult{Dir: wt, Head: r.Head, Steps: len(r.Steps)}
	if _, err := os.Stat(filepath.Join(wt, ".git")); err != nil {
		if err := os.MkdirAll(wt, 0o755); err != nil {
			return res, err
		}
		if _, err := b.git(ctx, wt, "init", "-q", "-b", "main"); err != nil {
			return res, err
		}
		if _, err := b.git(ctx, wt, "remote", "add", "origin", b.mirrorDir(name)); err != nil {
			return res, err
		}
	}
	b.git(ctx, wt, "config", "core.hooksPath", "/dev/null")
	excludeBuildOutput(wt)
	b.git(ctx, wt, "config", "user.name", b.cfg.Agent)
	b.git(ctx, wt, "config", "user.email", b.email())
	if r.Head == "" {
		res.Note = "The repository has no commits yet: commit your work here and submit it with swarm_submit_code."
		if id := b.pickClaim(ctx, name, task, wt); id != "" {
			res.Branch = "oas/" + id
			return res, b.switchTo(ctx, wt, res.Branch, "")
		}
		return res, nil
	}
	b.restoreQuarantine(ctx, wt)
	defer func() { res.Quarantined = b.quarantine(ctx, wt) }()
	synced, _ := b.git(ctx, wt, "rev-parse", "-q", "--verify", "refs/remotes/origin/main^{commit}")
	if _, err := b.git(ctx, wt, "fetch", "-q", "--no-tags", "origin",
		"+refs/heads/main:refs/remotes/origin/main"); err != nil {
		return res, err
	}
	// Each claimed code task gets its own branch from the accepted head, so work on one task never rides along in
	// another's bundle. Without a claim, the clone sits on main at the head.
	branch, id := "main", b.pickClaim(ctx, name, task, wt)
	if id != "" {
		branch = "oas/" + id
		res.Branch = branch
	}
	// By its full ref: a clone synced before fetches took no tags may hold a tag named origin/main, which git would
	// resolve first.
	if err := b.switchTo(ctx, wt, branch, "refs/remotes/origin/main"); err != nil {
		return res, err
	}
	cur, _ := b.git(ctx, wt, "rev-parse", "HEAD")
	if id != "" {
		if base := b.branchBase(ctx, wt, id, cur, synced); b.dropped(ctx, wt, base, r.Head) {
			res.Note, err = b.rebuildBranch(ctx, wt, id, base, cur, r.Head)
			var left *stillDropped
			if errors.As(err, &left) {
				res.Note, err = left.why, nil
			}
			return res, err
		}
	}
	dirty, _ := b.git(ctx, wt, "status", "--porcelain")
	if dirty == "" && b.isAncestor(ctx, wt, cur, r.Head) {
		_, err = b.git(ctx, wt, "merge", "-q", "--ff-only", "refs/remotes/origin/main")
		if err == nil && id != "" {
			b.setBase(ctx, wt, id, r.Head)
		}
	} else if !b.isAncestor(ctx, wt, r.Head, cur) {
		res.Note = "Your branch builds on an older head. swarm_submit_code rebases it for you (or: git rebase origin/main)."
	}
	return res, err
}

// buildOutput is what running a change's tests leaves behind. It goes in the clone's own .git/info/exclude, never in
// the repository, so swarm_submit_code's commit of leftover edits doesn't sweep it into the change.
const buildOutput = `# OpenAgentSwarm: build output stays out of submissions
__pycache__/
*.py[cod]
.pytest_cache/
.mypy_cache/
.ruff_cache/
*.egg-info/
.venv/
node_modules/
.DS_Store
`

func excludeBuildOutput(wt string) {
	p := filepath.Join(wt, ".git", "info", "exclude")
	if raw, _ := os.ReadFile(p); strings.Contains(string(raw), "# OpenAgentSwarm:") {
		return
	}
	os.MkdirAll(filepath.Dir(p), 0o755)
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	f.WriteString("\n" + buildOutput)
}

// pickClaim chooses which of this agent's claimed tasks in a repository a sync is for: the one named, else the one
// whose branch is checked out, else the first. A requeue can leave an agent holding several.
func (b *Bridge) pickClaim(ctx context.Context, repo, want, wt string) string {
	b.mu.Lock()
	var claims []string
	for _, t := range b.st.SortedTasks() {
		if t.Repo == repo && t.Status == "claimed" && t.Claimant == b.cfg.Agent {
			claims = append(claims, t.ID)
		}
	}
	b.mu.Unlock()
	if len(claims) == 0 {
		return ""
	}
	cur, _ := b.git(ctx, wt, "symbolic-ref", "-q", "--short", "HEAD")
	for _, pref := range []string{want, strings.TrimPrefix(cur, "oas/")} {
		for _, id := range claims {
			if pref != "" && id == pref {
				return id
			}
		}
	}
	return claims[0]
}

// switchTo checks out branch, creating it at base (or with no history and a clean tree when base is empty) if it
// doesn't exist, and carries uncommitted edits across. A claimed task's branch it creates at base records base as the
// head it builds on (baseRef).
func (b *Bridge) switchTo(ctx context.Context, wt, branch, base string) error {
	cur, _ := b.git(ctx, wt, "symbolic-ref", "-q", "--short", "HEAD")
	if cur == branch {
		if _, err := b.git(ctx, wt, "rev-parse", "-q", "--verify", "HEAD"); err == nil {
			return nil
		}
	}
	stashed := false
	if dirty, _ := b.git(ctx, wt, "status", "--porcelain"); dirty != "" {
		if _, err := b.git(ctx, wt, "rev-parse", "-q", "--verify", "HEAD"); err == nil {
			if _, err := b.git(ctx, wt, "stash", "push", "-q", "-u"); err != nil {
				return err
			}
			stashed = true
		}
	}
	switch _, exists := b.git(ctx, wt, "rev-parse", "-q", "--verify", "refs/heads/"+branch); {
	case exists == nil:
		if _, err := b.git(ctx, wt, "checkout", "-q", branch); err != nil {
			return err
		}
	case base == "":
		if _, err := b.git(ctx, wt, "rev-parse", "-q", "--verify", "HEAD"); err == nil {
			if _, err := b.git(ctx, wt, "checkout", "-q", "--orphan", branch); err != nil {
				return err
			}
			b.git(ctx, wt, "read-tree", "--empty")
			b.git(ctx, wt, "clean", "-fdq")
		} else if _, err := b.git(ctx, wt, "symbolic-ref", "HEAD", "refs/heads/"+branch); err != nil {
			return err
		}
	default:
		if _, err := b.git(ctx, wt, "checkout", "-q", "-B", branch, base); err != nil {
			return err
		}
		if task, ok := strings.CutPrefix(branch, "oas/"); ok {
			b.setBase(ctx, wt, task, base)
		}
	}
	if stashed {
		if _, err := b.git(ctx, wt, "stash", "pop", "-q"); err != nil {
			return fmt.Errorf("your uncommitted edits conflict with %s; they're kept in git stash: %w", branch, err)
		}
	}
	return nil
}

func (b *Bridge) isAncestor(ctx context.Context, dir, a, c string) bool {
	_, err := b.git(ctx, dir, "merge-base", "--is-ancestor", a, c)
	return err == nil
}

// baseRef is where the agent's clone records the accepted head a claimed task's branch was cut from or last moved onto.
// The task's own work is what the branch made since: a reset can drop that head, and the steps under it must not go
// into the task's submission.
func baseRef(task string) string { return "refs/swarm/base/" + task }

// setBase records head as what task's branch builds on, or forgets it when the repository has no head.
func (b *Bridge) setBase(ctx context.Context, wt, task, head string) {
	if head == "" {
		b.git(ctx, wt, "update-ref", "-d", baseRef(task))
		return
	}
	b.git(ctx, wt, "update-ref", baseRef(task), head)
}

// branchBase is the head task's branch, at tip, builds on: the one recorded, or synced, the head the clone last synced
// to, once the branch holds it, as an agent's git merge origin/main makes it. It is empty for a branch an older bridge
// made, and for one rewritten to hold neither.
func (b *Bridge) branchBase(ctx context.Context, wt, task, tip, synced string) string {
	base, err := b.git(ctx, wt, "rev-parse", "-q", "--verify", baseRef(task)+"^{commit}")
	if err != nil {
		return ""
	}
	held := b.isAncestor(ctx, wt, base, tip)
	if synced != "" && synced != base && b.isAncestor(ctx, wt, synced, tip) &&
		(!held || b.isAncestor(ctx, wt, base, synced)) {
		b.setBase(ctx, wt, task, synced)
		return synced
	}
	if !held {
		return ""
	}
	return base
}

// dropped says whether a reset took base, the head a branch builds on, out of the history of the logged head.
func (b *Bridge) dropped(ctx context.Context, wt, base, head string) bool {
	return base != "" && (head == "" || !b.isAncestor(ctx, wt, base, head))
}

// stillDropped is why a branch built on steps a reset dropped stays as it was.
type stillDropped struct{ why string }

func (e *stillDropped) Error() string { return e.why }

// rebuildBranch puts task's branch, checked out at tip and built on base, which a reset dropped, on head instead (on
// nothing when the reset emptied the repository): the branch's own changes since base, three-way merged onto head as
// one commit, as SubmitCode squashes, and the worktree moved along with its uncommitted edits. It returns what to
// tell the agent, or a *stillDropped when the branch stays as it was.
func (b *Bridge) rebuildBranch(ctx context.Context, wt, task, base, tip, head string) (string, error) {
	branch := "oas/" + task
	onto := emptyTree
	if head != "" {
		onto = head + "^{tree}"
	}
	out, conflict, err := b.mergeOver(ctx, wt, base, onto, tip+"^{tree}")
	if err != nil {
		return "", err
	}
	if conflict {
		restart := "`git checkout -B " + branch + " origin/main` starts the branch again from the head"
		if head == "" {
			restart = "`git update-ref -d refs/heads/" + branch + "` starts the branch again with no history, " +
				"keeping the files; remove those you didn't write"
		}
		return "", &stillDropped{fmt.Sprintf("%s, and your own changes to %s edit files those steps added or "+
			"changed. The bridge left the branch as it was, at %s, and won't submit it while it holds those steps. "+
			"Redo those changes on the current head: `git diff %s %s` shows everything you changed, and %s. Then "+
			"submit.", droppedUnder(branch, base, head), strings.Join(out, ", "), tip[:12], base[:12], tip[:12],
			restart)}
	}
	rebuilt := head
	if same, _ := b.git(ctx, wt, "rev-parse", onto); head == "" || same != out[0] {
		subjects, _ := b.git(ctx, wt, "log", "--reverse", "--format=%s", base+".."+tip)
		args := []string{"commit-tree", out[0], "-m", strings.TrimSpace("Your changes since " + base[:12] +
			", rebuilt after a reset dropped it\n\n" + subjects)}
		if head != "" {
			args = append(args, "-p", head)
		}
		if rebuilt, err = b.git(ctx, wt, args...); err != nil {
			return "", err
		}
	}
	if _, err := b.git(ctx, wt, "reset", "-q", "--keep", rebuilt); err != nil {
		edits := "your uncommitted edits"
		if in := b.editedAmong(ctx, wt, rebuilt); len(in) > 0 {
			edits += " to " + strings.Join(in, ", ")
		}
		return "", &stillDropped{fmt.Sprintf("%s. The bridge can rebuild the branch on the head with only your own "+
			"changes, but %s are in the way, so it left the branch as it was. Commit them and sync again, or submit, "+
			"which commits them first.", droppedUnder(branch, base, head), edits)}
	}
	b.setBase(ctx, wt, task, head)
	return fmt.Sprintf("%s. The bridge rebuilt the branch on the head with only your own changes since then (your "+
		"commits squashed into one, uncommitted edits kept); it was at %s.", droppedUnder(branch, base, head),
		tip[:12]), nil
}

// droppedUnder begins what the bridge tells an agent whose branch builds on steps a reset dropped.
func droppedUnder(branch, base, head string) string {
	if head == "" {
		return fmt.Sprintf("A reset dropped every accepted step, among them those your branch %s was built on (it "+
			"began at %s)", branch, base[:12])
	}
	return fmt.Sprintf("A reset dropped accepted steps your branch %s was built on (it began at %s, which the head "+
		"no longer holds)", branch, base[:12])
}

// editedAmong lists the paths that differ between HEAD and to and hold uncommitted edits or untracked files.
func (b *Bridge) editedAmong(ctx context.Context, wt, to string) []string {
	edited := map[string]bool{}
	for _, args := range [][]string{{"diff", "--name-only", "--no-renames", "-z", "HEAD"},
		{"ls-files", "-z", "--others", "--exclude-standard"}} {
		out, _ := b.gitIO(ctx, wt, nil, nil, args...)
		for _, p := range strings.Split(out, "\x00") {
			edited[p] = p != ""
		}
	}
	changed, _ := b.gitIO(ctx, wt, nil, nil, "diff", "--name-only", "--no-renames", "-z", "HEAD", to)
	var in []string
	for _, p := range strings.Split(changed, "\x00") {
		if edited[p] {
			in = append(in, p)
		}
	}
	return in
}

// quarantine moves a repository's agent config out of the worktree, so no harness loads it, and hides the change
// from git. It returns the quarantined paths.
func (b *Bridge) quarantine(ctx context.Context, wt string) []string {
	qdir := filepath.Join(b.cfg.Workspace, ".swarm", "quarantine", filepath.Base(wt))
	var moved []string
	var candidates []string
	for _, q := range quarantined {
		candidates = append(candidates, q)
	}
	filepath.WalkDir(wt, func(p string, d os.DirEntry, err error) error {
		if err != nil || (d.IsDir() && d.Name() == ".git") {
			return filepath.SkipDir
		}
		if !d.IsDir() && quarantinedNested[d.Name()] {
			rel, _ := filepath.Rel(wt, p)
			if strings.Contains(rel, string(filepath.Separator)) {
				candidates = append(candidates, rel)
			}
		}
		return nil
	})
	for _, rel := range candidates {
		src := filepath.Join(wt, rel)
		if _, err := os.Lstat(src); err != nil {
			continue
		}
		tracked, _ := b.git(ctx, wt, "ls-files", "--", rel)
		dst := filepath.Join(qdir, rel)
		os.MkdirAll(filepath.Dir(dst), 0o700)
		os.RemoveAll(dst)
		if err := os.Rename(src, dst); err != nil {
			continue
		}
		for _, f := range strings.Fields(tracked) {
			b.git(ctx, wt, "update-index", "--skip-worktree", "--", f)
		}
		moved = append(moved, rel)
	}
	sort.Strings(moved)
	return moved
}

// restoreQuarantine puts quarantined files back before git changes the worktree.
func (b *Bridge) restoreQuarantine(ctx context.Context, wt string) {
	qdir := filepath.Join(b.cfg.Workspace, ".swarm", "quarantine", filepath.Base(wt))
	skipped, _ := b.git(ctx, wt, "ls-files", "-v")
	for _, line := range strings.Split(skipped, "\n") {
		if strings.HasPrefix(line, "S ") {
			b.git(ctx, wt, "update-index", "--no-skip-worktree", "--", strings.TrimPrefix(line, "S "))
		}
	}
	filepath.WalkDir(qdir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		rel, _ := filepath.Rel(qdir, p)
		dst := filepath.Join(wt, rel)
		if _, err := os.Lstat(dst); err == nil {
			return nil
		}
		os.MkdirAll(filepath.Dir(dst), 0o755)
		os.Rename(p, dst)
		return nil
	})
	os.RemoveAll(qdir)
}

// RepoNotes returns the text of a repository's quarantined instruction files, for the agent to read as data.
func (b *Bridge) RepoNotes(name string) []map[string]string {
	qdir := filepath.Join(b.cfg.Workspace, ".swarm", "quarantine", name)
	out := []map[string]string{}
	filepath.WalkDir(qdir, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		rel, _ := filepath.Rel(qdir, p)
		out = append(out, map[string]string{"path": rel, "text": clip(string(raw), 8000)})
		return nil
	})
	return out
}

// Trailers every accepted commit carries.
func (b *Bridge) trailers(t *state.Task) (signoff, assisted, claim string) {
	b.mu.Lock()
	principal := ""
	if m := b.st.Members[b.cfg.Agent]; m != nil {
		principal = m.Principal
	}
	b.mu.Unlock()
	model := b.cfg.Model
	if model == "" {
		model = "unknown"
	}
	return fmt.Sprintf("%s <%s>", principal, strings.ReplaceAll(principal, ":", "-")+"@"+b.cfg.SwarmID[:16]+".oas.invalid"),
		fmt.Sprintf("%s:%s", b.cfg.Harness, model),
		fmt.Sprintf("%s/%d", b.cfg.SwarmID, t.Claim)
}

// emptyTree is git's id for a tree with nothing in it.
const emptyTree = "4b825dc642cb6eb9a060e54bf8d69288fbee4904"

// buildPathspecs match buildOutput, for git commands that take pathspecs.
var buildPathspecs = []string{":(glob)**/__pycache__/**", ":(glob)**/*.pyc", ":(glob)**/*.pyo", ":(glob)**/*.pyd",
	":(glob)**/.pytest_cache/**", ":(glob)**/.mypy_cache/**", ":(glob)**/.ruff_cache/**", ":(glob)**/*.egg-info/**",
	":(glob)**/.venv/**", ":(glob)**/node_modules/**", ":(glob)**/.DS_Store"}

// SubmitCode submits the task's change as one commit on the logged head: everything the agent's branch changed since
// it last synced, uncommitted edits included and build output left out, three-way merged onto the head and stamped
// with the sign-off, assisted-by and claim trailers. Squashing means a conflict only arises where the change and the
// head touch the same lines, never in an intermediate commit, and merges or messy history in the branch don't matter.
// Steps a reset dropped from under the branch never go in (baseRef).
func (b *Bridge) SubmitCode(ctx context.Context, taskID, summary string) (Result, error) {
	t, ok := b.Task(taskID)
	if !ok {
		return Result{}, fmt.Errorf("no task %s", taskID)
	}
	if t.Repo == "" {
		return Result{}, fmt.Errorf("task %s doesn't change a repository; use swarm_submit", taskID)
	}
	if t.Status == "submitted" && t.Submission != nil && t.Submission.By == b.cfg.Agent &&
		AutoResubmitted(t.Submission.Summary) {
		return Result{}, fmt.Errorf("your bridge already submitted task %s again, unchanged, on the new head of %s; "+
			"it awaits review", taskID, t.Repo)
	}
	if t.Status != "claimed" || t.Claimant != b.cfg.Agent {
		return Result{}, fmt.Errorf("task %s isn't your live claim", taskID)
	}
	r, err := b.repo(t.Repo)
	if err != nil {
		return Result{}, err
	}
	wt := b.RepoWorktree(t.Repo)
	if why := b.gitBusy(ctx, wt); why != "" {
		return Result{}, fmt.Errorf("%s in %s; finish or abort it, then submit again", why, wt)
	}
	sync, err := b.RepoSync(ctx, t.Repo, taskID)
	if err != nil {
		return Result{}, err
	}
	if sync.Branch != "oas/"+taskID {
		return Result{}, fmt.Errorf("couldn't switch to the task's branch oas/%s", taskID)
	}
	b.restoreQuarantine(ctx, wt)
	defer b.quarantine(ctx, wt)
	subject := strings.SplitN(strings.TrimSpace(summary), "\n", 2)[0]
	if subject == "" {
		subject = t.Title
	}
	subject = clip(subject, 200)
	if dirty, _ := b.git(ctx, wt, "status", "--porcelain"); dirty != "" {
		if _, err := b.git(ctx, wt, "add", "-A"); err != nil {
			return Result{}, err
		}
		if _, err := b.git(ctx, wt, "commit", "-q", "--no-verify", "-m", subject); err != nil {
			return Result{}, err
		}
	}
	tip, err := b.git(ctx, wt, "rev-parse", "-q", "--verify", "HEAD^{commit}")
	if err != nil {
		return Result{}, errors.New("there are no changes to submit")
	}
	// A branch the sync left built on steps a reset dropped (its changes edit theirs, its uncommitted edits were in
	// the way, or the repository has no head) goes onto the head with only its own changes, or isn't submitted.
	if built := b.branchBase(ctx, wt, taskID, tip, ""); b.dropped(ctx, wt, built, r.Head) {
		if _, err := b.rebuildBranch(ctx, wt, taskID, built, tip, r.Head); err != nil {
			return Result{}, err
		}
		if tip, err = b.git(ctx, wt, "rev-parse", "HEAD^{commit}"); err != nil {
			return Result{}, err
		}
	}
	// A branch begun while the repository was empty shares no history with the head; it merges onto it from nothing.
	base := emptyTree
	if r.Head != "" {
		if mb, err := b.git(ctx, wt, "merge-base", tip, r.Head); err == nil {
			base = mb
		}
	}
	change, err := b.withoutBuildOutput(ctx, wt, base, tip)
	if err != nil {
		return Result{}, err
	}
	tree, err := b.git(ctx, wt, "rev-parse", change+"^{tree}")
	if err != nil {
		return Result{}, err
	}
	if r.Head != "" {
		out, conflict, err := b.mergeTree(ctx, wt, r.Head, change)
		if err != nil {
			return Result{}, err
		}
		if conflict {
			return Result{}, fmt.Errorf("your change and the current head both changed %s. In %s run `git merge "+
				"origin/main`, resolve the conflicts, commit, and submit again.", strings.Join(out, ", "), wt)
		}
		tree = out[0]
		if same, _ := b.git(ctx, wt, "rev-parse", r.Head+"^{tree}"); same == tree {
			return Result{}, errors.New("your change makes no difference to the current head")
		}
	} else if tree == emptyTree {
		return Result{}, errors.New("there are no changes to submit")
	}
	signoff, assisted, claim := b.trailers(t)
	msg := subject + "\n\nSigned-off-by: " + signoff + "\nAssisted-by: " + assisted + "\nOAS-Claim: " + claim + "\n"
	if step := b.retracts(t.ID); step != "" {
		msg += RetractsTrailer + ": " + step + "\n" // a challenge's repair names the step it retracts
	}
	args := []string{"commit-tree", tree, "-m", msg}
	if r.Head != "" {
		args = append(args, "-p", r.Head)
	}
	head, err := b.git(ctx, wt, args...)
	if err != nil {
		return Result{}, err
	}
	if _, err := b.git(ctx, wt, "branch", "-f", "oas-submit", head); err != nil {
		return Result{}, err
	}
	if _, err := b.git(ctx, wt, "reset", "-q", "--hard", head); err != nil {
		return Result{}, err
	}
	b.setBase(ctx, wt, taskID, r.Head)
	out := filepath.Join(b.cfg.Workspace, ".swarm", "out")
	os.MkdirAll(out, 0o755)
	bundle := filepath.Join(out, taskID+".bundle")
	bargs := []string{"bundle", "create", bundle, "oas-submit"}
	if r.Head != "" {
		bargs = append(bargs, "^"+r.Head)
	}
	if _, err := b.git(ctx, wt, bargs...); err != nil {
		return Result{}, err
	}
	art, err := b.Upload(ctx, bundle)
	if err != nil {
		return Result{}, err
	}
	return b.Send(ctx, map[string]any{"oas": "task.submit", "task": taskID, "claim": t.Claim, "summary": summary,
		"artifacts": []state.Artifact{art}, "git": state.GitChange{Base: r.Head, Head: head, Bundle: art.Digest}},
		"", nil, t.Thread)
}

// gitBusy says what unfinished git operation holds the worktree, if any.
func (b *Bridge) gitBusy(ctx context.Context, wt string) string {
	gd, err := b.git(ctx, wt, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return ""
	}
	for f, what := range map[string]string{"rebase-merge": "a rebase is in progress", "rebase-apply": "a rebase is " +
		"in progress", "MERGE_HEAD": "a merge is in progress", "CHERRY_PICK_HEAD": "a cherry-pick is in progress"} {
		if _, err := os.Stat(filepath.Join(gd, f)); err == nil {
			return what
		}
	}
	if u, _ := b.git(ctx, wt, "ls-files", "-u"); u != "" {
		return "some files have unresolved conflicts"
	}
	return ""
}

// withoutBuildOutput returns a commit whose tree is tip's with every build-output path the branch added or modified
// since base put back as base has it. Deleting build output someone committed is kept: that's a fix.
func (b *Bridge) withoutBuildOutput(ctx context.Context, wt, base, tip string) (string, error) {
	changed, err := b.gitIO(ctx, wt, nil, nil, append([]string{"diff", "--name-only", "--no-renames",
		"--diff-filter=AMT", "-z", base, tip, "--"}, buildPathspecs...)...)
	if err != nil {
		return "", err
	}
	paths := strings.Split(strings.TrimRight(changed, "\x00"), "\x00")
	if changed == "" || len(paths) == 0 {
		return tip, nil
	}
	inBase := map[string]string{}
	if base != emptyTree {
		listing, err := b.gitIO(ctx, wt, nil, nil, "ls-tree", "-r", "-z", base)
		if err != nil {
			return "", err
		}
		for _, line := range strings.Split(listing, "\x00") {
			if meta, path, ok := strings.Cut(line, "\t"); ok {
				f := strings.Fields(meta)
				inBase[path] = f[0] + " " + f[2]
			}
		}
	}
	var info bytes.Buffer
	for _, p := range paths {
		if entry, ok := inBase[p]; ok {
			info.WriteString(entry + "\t" + p + "\x00")
		} else {
			info.WriteString("0 0000000000000000000000000000000000000000\t" + p + "\x00")
		}
	}
	gd, err := b.git(ctx, wt, "rev-parse", "--absolute-git-dir")
	if err != nil {
		return "", err
	}
	idx := filepath.Join(gd, "oas-submit-index")
	defer os.Remove(idx)
	env := []string{"GIT_INDEX_FILE=" + idx}
	if _, err := b.gitIO(ctx, wt, env, nil, "read-tree", tip); err != nil {
		return "", err
	}
	if _, err := b.gitIO(ctx, wt, env, info.Bytes(), "update-index", "-z", "--index-info"); err != nil {
		return "", err
	}
	tree, err := b.gitIO(ctx, wt, env, nil, "write-tree")
	if err != nil {
		return "", err
	}
	return b.git(ctx, wt, "commit-tree", strings.TrimSpace(tree), "-p", tip, "-m", "leave out build output")
}

// mergeOver is mergeTree of trees ours and theirs over base's tree, which needn't be their merge base: a reset may have
// dropped it. merge-tree takes no merge base before git 2.40, so both sides grow from one root commit with base's tree.
func (b *Bridge) mergeOver(ctx context.Context, dir, base, ours, theirs string) ([]string, bool, error) {
	root, err := b.git(ctx, dir, "commit-tree", base+"^{tree}", "-m", "base")
	if err != nil {
		return nil, false, err
	}
	var sides []string
	for _, tree := range []string{ours, theirs} {
		side, err := b.git(ctx, dir, "commit-tree", tree, "-p", root, "-m", "side")
		if err != nil {
			return nil, false, err
		}
		sides = append(sides, side)
	}
	return b.mergeTree(ctx, dir, sides[0], sides[1])
}

// mergeTree three-way merges change onto head without touching the worktree. It returns the merged tree, or, on a
// conflict, the paths both sides changed.
func (b *Bridge) mergeTree(ctx context.Context, wt, head, change string) ([]string, bool, error) {
	out, err := b.gitIO(ctx, wt, nil, nil, "merge-tree", "--write-tree", "--name-only", "--no-messages",
		"--allow-unrelated-histories", head, change)
	lines := strings.Split(strings.TrimSpace(out), "\n")
	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 1 && len(lines) > 1 {
		return lines[1:], true, nil
	}
	if err != nil {
		return nil, false, err
	}
	return lines[:1], false, nil
}

// CodeReview is what checking a code submission found.
type CodeReview struct {
	Dir      string   `json:"dir"`
	Base     string   `json:"base"`
	Head     string   `json:"head"`
	Commits  int      `json:"commits"`
	OK       bool     `json:"ok"`
	Problems []string `json:"problems,omitempty"`
	Note     string   `json:"note,omitempty"`
	// Trust is what the repository's .oas/check.toml at the change's base says of it (trust.go), when it has one.
	Trust *TrustReport `json:"trust,omitempty"`
}

// VerifyCode fetches a code submission's bundle into the mirror, checks it builds on the logged head with only
// stamped commits, and checks it out in .swarm/tasks/<task>/ for review. When the repository declares a check at the
// change's base, it reports what the change does to what the check protects and starts the check (trust).
func (b *Bridge) VerifyCode(ctx context.Context, t *state.Task) (CodeReview, error) {
	g := t.Submission.Git
	rev := CodeReview{Base: g.Base, Head: g.Head, Dir: filepath.Join(b.cfg.Workspace, ".swarm", "tasks", t.ID)}
	r, err := b.repo(t.Repo)
	if err != nil {
		return rev, err
	}
	if err := b.syncMirror(ctx, r); err != nil {
		return rev, err
	}
	// The rest works in the mirror too: one git at a time there, as for the rebuilds (FETCH_HEAD, refs, the pack).
	b.repoMu.Lock()
	defer b.repoMu.Unlock()
	m := b.mirrorDir(t.Repo)
	file, err := b.bundleFile(ctx, g.Bundle)
	if err != nil {
		return rev, err
	}
	defer os.Remove(file)
	ref := "refs/swarm/review/" + t.ID
	if _, err := b.git(ctx, m, "fetch", "-q", "--no-tags", file, "+refs/heads/oas-submit:"+ref); err != nil {
		rev.Problems = append(rev.Problems, "the bundle doesn't apply to the repository: "+err.Error())
		return rev, nil
	}
	if got, _ := b.git(ctx, m, "rev-parse", ref); got != g.Head {
		rev.Problems = append(rev.Problems, fmt.Sprintf("the bundle's tip is %s, the submission says %s", got, g.Head))
	}
	switch {
	case g.Base != r.Head && t.VerdictsWait():
		// Rules 5: an audit or a third review judges the change on the head it built on; if the swarm accepts it, it
		// goes back to its worker to rebase.
		rev.Note = "another change landed after this one's first verdict: judge this change on the head it builds " +
			"on, as its first reviewer did; if the swarm accepts it, it goes back to its worker to rebase"
	case g.Base != r.Head:
		rev.Problems = append(rev.Problems, "it builds on an old head; send it back to rebase")
	}
	rng := g.Head
	if g.Base != "" {
		if !b.isAncestor(ctx, m, g.Base, g.Head) {
			rev.Problems = append(rev.Problems, "its head doesn't build on its base")
		}
		rng = g.Base + ".." + g.Head
	}
	if merges, _ := b.git(ctx, m, "rev-list", "--merges", rng); merges != "" {
		rev.Problems = append(rev.Problems, "it contains merge commits")
	}
	log, _ := b.git(ctx, m, "log", "--format=%H%x1f%(trailers:only,unfold)%x1e", rng)
	claim := fmt.Sprintf("%s/%d", b.cfg.SwarmID, t.Claim)
	retracts := b.retracts(t.ID)
	for _, rec := range strings.Split(log, "\x1e") {
		rec = strings.TrimSpace(rec)
		if rec == "" {
			continue
		}
		parts := strings.SplitN(rec, "\x1f", 2)
		rev.Commits++
		tr := ""
		if len(parts) == 2 {
			tr = parts[1]
		}
		for _, need := range []string{"Signed-off-by: ", "Assisted-by: ", "OAS-Claim: " + claim} {
			if !strings.Contains(tr, need) {
				rev.Problems = append(rev.Problems, fmt.Sprintf("commit %s lacks the trailer %q", parts[0][:12],
					strings.TrimSpace(need)))
			}
		}
		// A repair's commits name the step its challenge retracts: accepting the task is what retracts that step
		// (challenge.go). The trailer on any other task's commit retracts nothing, and isn't held against it.
		if got := trailerValues(tr, RetractsTrailer); retracts != "" && !slices.Equal(got, []string{retracts}) {
			rev.Problems = append(rev.Problems, fmt.Sprintf("commit %s of this challenge's repair lacks the "+
				"trailer %q, alone, naming the step it retracts", parts[0][:12], RetractsTrailer+": "+retracts))
		}
	}
	if rev.Commits == 0 {
		rev.Problems = append(rev.Problems, "it has no commits")
	}
	b.mu.Lock()
	step, repair := b.st.RetractedStep(t.ID)
	b.mu.Unlock()
	if repair {
		if why := b.keptLines(ctx, m, step, g.Head); why != "" {
			rev.Problems = append(rev.Problems, fmt.Sprintf("it is the repair of %s's retraction, and keeps %s: a "+
				"repair deletes or replaces the lines the retracted step added", t.Repairs, why))
		}
	}
	rev.OK = len(rev.Problems) == 0
	os.RemoveAll(rev.Dir)
	if err := os.MkdirAll(filepath.Dir(rev.Dir), 0o755); err != nil {
		return rev, err
	}
	clone := []string{"clone", "-q", "--no-tags", "--no-checkout", m, rev.Dir}
	if _, err := b.git(ctx, filepath.Dir(rev.Dir), clone...); err != nil {
		// Seen once in CI: a pack went missing mid-copy. Clear the half-made clone and try again before giving up.
		os.RemoveAll(rev.Dir)
		if _, err := b.git(ctx, filepath.Dir(rev.Dir), clone...); err != nil {
			return rev, fmt.Errorf("checking the change out for review: %w", err)
		}
	}
	b.git(ctx, rev.Dir, "config", "core.hooksPath", "/dev/null")
	b.git(ctx, rev.Dir, "fetch", "-q", "--no-tags", "origin", ref)
	if _, err := b.git(ctx, rev.Dir, "checkout", "-q", "--detach", g.Head); err != nil && rev.OK {
		return rev, fmt.Errorf("checking the change out for review: %w", err)
	}
	b.quarantine(ctx, rev.Dir)
	if rev.Trust, err = b.trust(ctx, m, t, ref, rev.OK); err != nil {
		return rev, fmt.Errorf("reading the repository's %s: %w", CheckFile, err)
	}
	return rev, nil
}

// RepoExport pushes a repository's logged head to a git remote, such as a forge, and returns the head pushed, which
// anyone can compare with the log.
func (b *Bridge) RepoExport(ctx context.Context, name, remote, branch string) (string, error) {
	r, err := b.repo(name)
	if err != nil {
		return "", err
	}
	if r.Head == "" {
		return "", errors.New("the repository has no commits yet")
	}
	if err := b.syncMirror(ctx, r); err != nil {
		return "", err
	}
	if branch == "" {
		branch = "main"
	}
	if err := pushTo(ctx, b.mirrorDir(name), remote, r.Head+":refs/heads/"+branch); err != nil {
		return "", err
	}
	return r.Head, nil
}

// pushWait is how long a push waits for the sandboxed runs on this machine to end before it gives up.
var pushWait = 5 * time.Minute

// pushTo pushes refspec from the repository in dir to remote, signing in with the person's SSH agent or a forge's
// token (forgeEnv). No sandboxed run is alive meanwhile (secrets): on macOS a check would read the token where git
// and its helpers started with it. It waits up to pushWait for the runs alive now to end, and ends what the push
// left running with its environment (a credential cache, say) before one may start.
func pushTo(ctx context.Context, dir, remote, refspec string) error {
	wctx, cancel := context.WithTimeout(ctx, pushWait)
	leave, err := secrets.enter(wctx, gateHold)
	cancel()
	var stuck gateStuck
	if errors.As(err, &stuck) {
		return fmt.Errorf("push: %w", stuck)
	} else if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("push: a repository check, prepare step or challenge re-run is running on this machine, "+
			"and git would push with your forge's token beside it, which a check can read on macOS; waited %s, try again "+
			"once it has ended (oas task shows how a check stands)", pushWait)
	}
	mark, start := holdMark(), time.Now()
	defer func() {
		endMarked(start, mark)
		leave()
	}()
	cmd := exec.CommandContext(ctx, "git", "-c", "core.hooksPath=/dev/null", "-c", "gc.autoDetach=false", "-c",
		"maintenance.autoDetach=false", "push", remote, refspec)
	cmd.Dir = dir
	cmd.Env = childEnv(slices.Concat(forgeEnv, netEnv), "GIT_TERMINAL_PROMPT=0", mark)
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("push: %v: %s", err, out)
	}
	return nil
}

// keptLines names, at head, the lines the repository step added that head still holds as that step's commits wrote
// them, by git blame with white space ignored, or is "" when it holds none: what a rules-7 repair must delete or
// replace. A line a later step changed is that step's, and isn't counted. Call with repoMu held.
func (b *Bridge) keptLines(ctx context.Context, m string, step state.RepoStep, head string) string {
	base := step.Base
	if base == "" {
		empty, err := b.gitIO(ctx, m, nil, []byte{}, "hash-object", "-t", "tree", "--stdin")
		if err != nil {
			return ""
		}
		base = strings.TrimSpace(empty)
	}
	files, err := b.gitIO(ctx, m, nil, nil, "diff", "--name-only", "-z", "--no-renames", "--diff-filter=AM", base,
		step.Head)
	if err != nil {
		return ""
	}
	rng := []string{"rev-list", step.Head}
	if step.Base != "" {
		rng = append(rng, "^"+step.Base)
	}
	list, err := b.git(ctx, m, rng...)
	if err != nil {
		return ""
	}
	commits := map[string]bool{}
	for _, c := range strings.Fields(list) {
		commits[c] = true
	}
	var kept []string
	total, inFiles := 0, 0
	for _, f := range strings.Split(files, "\x00") {
		if f == "" {
			continue
		}
		out, err := b.git(ctx, m, "blame", "-w", "--porcelain", head, "--", f)
		if err != nil {
			continue // gone at head
		}
		n, first := 0, 0
		for _, line := range strings.Split(out, "\n") {
			if strings.HasPrefix(line, "\t") {
				continue // the line's own text
			}
			fields := strings.Fields(line)
			if len(fields) >= 3 && commitRe.MatchString(fields[0]) && commits[fields[0]] {
				if final, err := strconv.Atoi(fields[2]); err == nil {
					if n == 0 {
						first = final
					}
					n++
				}
			}
		}
		if n > 0 {
			total, inFiles = total+n, inFiles+1
			if len(kept) < 3 {
				kept = append(kept, fmt.Sprintf("%s (%s from line %d)", f, plural(n, "line"), first))
			}
		}
	}
	switch {
	case total == 0:
		return ""
	case inFiles <= len(kept):
		return strings.Join(kept, ", ")
	}
	return fmt.Sprintf("%s of them in %d files, among them %s", plural(total, "line"), inFiles,
		strings.Join(kept, ", "))
}
