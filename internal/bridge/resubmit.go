package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// An accept that moves a repository's head sends every other submission built on the old head back to its worker.
// Most such changes touch other files and merge as they are, so the worker's own bridge merges the submitted commit
// onto the new head and submits it again, signed with the member's key, with no model turn; so too, merging the change
// alone, when a reset moved the head back past its base, as a rules-7 reset does to each later step it returns. A
// conflict, a repository a reset emptied, a change that isn't one commit on its base, or the daily limit leaves it to
// the agent, as before. The bridge runs no tests: reviewers check and test a resubmission as they would any submission.

// MaxAutoResubmits is how many times a day the bridge resubmits one task on its own, so members whose changes keep
// landing first can't send a change around forever.
const MaxAutoResubmits = 5

// dayRounds is a day of drand quicknet rounds, the clock the limit counts in.
const dayRounds = 24 * 1200

// ResubmitNote ends the summary of a submission the bridge sent again on its own.
const ResubmitNote = "(Resubmitted onto the new head by the bridge, unchanged.)"

// AutoResubmitted reports whether a submission's summary marks it as one the bridge sent again on its own.
func AutoResubmitted(summary string) bool { return strings.HasSuffix(summary, ResubmitNote) }

// resubmitDue is a code task of this member's that a moved head sent back, while the bridge resubmits it.
type resubmitDue struct {
	at    int64 // the entry that sent it back, whose task.rebase item stays hidden meanwhile
	sent  bool  // the resubmission was delivered and waits to be logged
	tries int   // attempts that failed for another reason than the head moving again
}

// unmergeable is why a sent-back change can't go on as it is, which only the agent can resolve.
type unmergeable struct{ why string }

func (e *unmergeable) Error() string { return e.why }

// dueResubmitLocked records that t, this member's submission, went back to it at entry index. Call with b.mu held.
func (b *Bridge) dueResubmitLocked(index int64, t *state.Task) {
	if !b.cfg.Resubmits() || t.Submission == nil || t.Submission.Git == nil || t.Submission.By != b.cfg.Agent {
		return
	}
	if b.resubmits == nil {
		b.resubmits = map[string]*resubmitDue{}
	}
	b.resubmits[t.ID] = &resubmitDue{at: index}
}

// noteOwnSubmitLocked follows this member's submission of task, by its bridge or its agent: the items that asked for
// it are settled, and one the bridge made counts toward its daily limit. Call with b.mu held.
func (b *Bridge) noteOwnSubmitLocked(task string) {
	_, due := b.resubmits[task]
	delete(b.resubmits, task)
	t := b.st.Tasks[task]
	auto := t != nil && t.Submission != nil && AutoResubmitted(t.Submission.Summary)
	if auto {
		if b.autoSubmits == nil {
			b.autoSubmits = map[string][]uint64{}
		}
		b.autoSubmits[task] = append(b.autoSubmits[task], b.st.Round)
	}
	if auto || due {
		b.dropRebaseItemsLocked(task)
	}
}

func (b *Bridge) dropRebaseItemsLocked(task string) {
	kept := b.inbox[:0]
	for _, n := range b.inbox {
		if n.kind != "task.rebase" || n.task != task {
			kept = append(kept, n)
		}
	}
	b.inbox = kept
}

// resubmittedTodayLocked counts the bridge's own resubmissions of task in the last day of rounds. Call with b.mu held.
func (b *Bridge) resubmittedTodayLocked(task string) int {
	n := 0
	for _, r := range b.autoSubmits[task] {
		if r+dayRounds > b.st.Round {
			n++
		}
	}
	return n
}

// resubmitLoop resubmits, as they come due, this member's code changes that a moved head sent back.
func (b *Bridge) resubmitLoop(ctx context.Context) {
	for ctx.Err() == nil {
		ch := b.changes()
		for _, id := range b.dueResubmits() {
			b.resubmit(ctx, id)
		}
		b.waitOn(ctx, ch, 30*time.Second)
	}
}

// dueResubmits lists the tasks the bridge has yet to resubmit, and forgets those no longer sent back to this member.
func (b *Bridge) dueResubmits() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var ids []string
	for id, due := range b.resubmits {
		if t := b.st.Tasks[id]; t == nil || t.Status != "claimed" || !t.Rebase || t.Claimant != b.cfg.Agent {
			delete(b.resubmits, id)
			b.dropRebaseItemsLocked(id)
			continue
		}
		if !due.sent {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

func (b *Bridge) resubmit(ctx context.Context, id string) {
	b.mu.Lock()
	n := b.resubmittedTodayLocked(id)
	b.mu.Unlock()
	if n >= MaxAutoResubmits {
		b.leaveToAgent(id, fmt.Sprintf("it resubmitted this task %d times in the last day, its limit", n))
		return
	}
	t, ok := b.Task(id)
	if !ok {
		return
	}
	before := b.repoHead(t.Repo)
	res, err := b.resubmitCode(ctx, id)
	var u *unmergeable
	switch {
	case err == nil:
		b.mu.Lock()
		if due := b.resubmits[id]; due != nil {
			due.sent = true
		}
		n = b.resubmittedTodayLocked(id)
		b.mu.Unlock()
		b.log.Printf("resubmitted %s onto the new head of %s, unchanged, at entry %d (%d of %d in the last day)", id,
			t.Repo, res.Index, n, MaxAutoResubmits)
	case errors.As(err, &u):
		b.leaveToAgent(id, u.why)
	case ctx.Err() != nil:
	case b.repoHead(t.Repo) != before:
		b.log.Printf("resubmitting %s: the head of %s moved meanwhile; trying again on the new one", id, t.Repo)
	default:
		tries := 0
		b.mu.Lock()
		if due := b.resubmits[id]; due != nil {
			due.tries++
			tries = due.tries
		}
		b.mu.Unlock()
		if tries >= 3 {
			b.leaveToAgent(id, "resubmitting failed: "+err.Error())
		} else {
			b.log.Printf("resubmitting %s: %v", id, err)
		}
	}
}

func (b *Bridge) repoHead(name string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	if r := b.st.Repos[name]; r != nil {
		return r.Head
	}
	return ""
}

// leaveToAgent stops the bridge resubmitting task, and shows the agent the item that sent it back, saying why.
func (b *Bridge) leaveToAgent(task, why string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	due := b.resubmits[task]
	if due == nil {
		return
	}
	delete(b.resubmits, task)
	for i := range b.inbox {
		if n := &b.inbox[i]; n.kind == "task.rebase" && n.task == task && n.index == due.at {
			n.why += ". Your bridge didn't resubmit it itself: " + why
		}
	}
	b.log.Printf("task %s goes back to the agent: %s", task, why)
	close(b.changed)
	b.changed = make(chan struct{})
}

// resubmitCode submits this member's code change on task again, on its repository's current head: the commit its
// submission made, merged three-way onto the head with its message and trailers as they were, and its summary ending
// in ResubmitNote. It is for a submission the head moved past, or back past its base. When the change can't go on as it
// is (a conflict, a reset that emptied the repository, a change that isn't one commit on its base) it returns an
// *unmergeable error.
func (b *Bridge) resubmitCode(ctx context.Context, taskID string) (Result, error) {
	t, ok := b.Task(taskID)
	if !ok {
		return Result{}, fmt.Errorf("no task %s", taskID)
	}
	if t.Repo == "" || t.Submission == nil || t.Submission.Git == nil || t.Submission.By != b.cfg.Agent ||
		t.Status != "claimed" || t.Claimant != b.cfg.Agent {
		return Result{}, &unmergeable{fmt.Sprintf("task %s isn't a code submission of yours that went back to you",
			taskID)}
	}
	r, err := b.repo(t.Repo)
	if err != nil {
		return Result{}, err
	}
	head, bundle, err := b.rebaseChange(ctx, t, r)
	if err != nil {
		return Result{}, err
	}
	art, err := b.Upload(ctx, bundle)
	if err != nil {
		return Result{}, err
	}
	return b.Send(ctx, map[string]any{"oas": "task.submit", "task": taskID, "claim": t.Claim,
		"summary": resubmitSummary(t.Submission.Summary), "artifacts": []state.Artifact{art},
		"git": state.GitChange{Base: r.Head, Head: head, Bundle: art.Digest}}, "", nil, t.Thread)
}

// rebaseChange makes the commit t's submission made again on r's head, merged from the base it was built on, and
// bundles it as SubmitCode does. It returns the new commit and the bundle's path in the workspace.
func (b *Bridge) rebaseChange(ctx context.Context, t *state.Task, r state.Repo) (string, string, error) {
	if r.Head == "" {
		return "", "", &unmergeable{"a reset left the repository with no commits"}
	}
	if err := b.syncMirror(ctx, r); err != nil {
		var broken *BrokenStep
		if errors.As(err, &broken) {
			return "", "", &unmergeable{err.Error()}
		}
		return "", "", err
	}
	b.repoMu.Lock()
	defer b.repoMu.Unlock()
	g, m := t.Submission.Git, b.mirrorDir(t.Repo)
	file, err := b.bundleFile(ctx, g.Bundle)
	if err != nil {
		return "", "", err
	}
	defer os.Remove(file)
	ref := "refs/swarm/resubmit/" + t.ID
	defer b.git(ctx, m, "update-ref", "-d", ref)
	if _, err := b.git(ctx, m, "fetch", "-q", "--no-tags", file, "+refs/heads/oas-submit:"+ref); err != nil {
		return "", "", &unmergeable{"its bundle isn't one swarm_submit_code makes: " + err.Error()}
	}
	if got, _ := b.git(ctx, m, "rev-parse", ref); got != g.Head {
		return "", "", &unmergeable{"its bundle's tip isn't the head it names"}
	}
	one := g.Head
	if g.Base != "" {
		one += " " + g.Base
	}
	if parents, _ := b.git(ctx, m, "rev-list", "--parents", "-n", "1", g.Head); parents != one {
		return "", "", &unmergeable{"it isn't one commit on the head it was built on"}
	}
	var merged []string
	var conflict bool
	if g.Base != "" && !b.isAncestor(ctx, m, g.Base, r.Head) {
		// A reset dropped the head it was built on, as it does a step a fair reset returns: its own change since that
		// head goes onto the new one, as rebuildBranch moves a branch, and not the dropped steps under it.
		merged, conflict, err = b.mergeOver(ctx, m, g.Base, r.Head+"^{tree}", g.Head+"^{tree}")
	} else {
		merged, conflict, err = b.mergeTree(ctx, m, r.Head, g.Head)
	}
	if err != nil {
		return "", "", err
	}
	if conflict {
		return "", "", &unmergeable{"the new head changed the same lines in " + strings.Join(merged, ", ")}
	}
	if same, _ := b.git(ctx, m, "rev-parse", r.Head+"^{tree}"); same == merged[0] {
		return "", "", &unmergeable{"the new head already holds the change"}
	}
	msg, err := b.gitIO(ctx, m, nil, nil, "log", "-1", "--format=%B", g.Head)
	if err != nil {
		return "", "", err
	}
	if !strings.Contains(msg, fmt.Sprintf("OAS-Claim: %s/%d", b.cfg.SwarmID, t.Claim)) {
		return "", "", &unmergeable{"its commit doesn't carry its claim's trailer"}
	}
	head, err := b.git(ctx, m, "commit-tree", merged[0], "-p", r.Head, "-m", msg)
	if err != nil {
		return "", "", err
	}
	const branch = "refs/heads/oas-submit" // the ref a reviewer's bridge fetches from the bundle
	if _, err := b.git(ctx, m, "update-ref", branch, head); err != nil {
		return "", "", err
	}
	defer b.git(ctx, m, "update-ref", "-d", branch)
	out := filepath.Join(b.cfg.Workspace, ".swarm", "out")
	if err := os.MkdirAll(out, 0o755); err != nil {
		return "", "", err
	}
	bundle := filepath.Join(out, t.ID+".bundle")
	if _, err := b.git(ctx, m, "bundle", "create", bundle, branch, "^"+r.Head); err != nil {
		return "", "", err
	}
	return head, bundle, nil
}

// resubmitSummary is a resubmission's summary: the submission's own, then ResubmitNote, within the rules' bound.
func resubmitSummary(s string) string {
	s = strings.TrimSpace(strings.TrimSuffix(s, ResubmitNote))
	if n := state.MaxBody - len(ResubmitNote) - len("…\n\n"); len(s) > n {
		for n > 0 && !utf8.RuneStart(s[n]) {
			n--
		}
		s = s[:n] + "…"
	}
	if s == "" {
		return ResubmitNote
	}
	return s + "\n\n" + ResubmitNote
}

// noteFetched records that this member fetched t's current submission to review it. fetched.json keeps it, so a
// review after a restart of the bridge is still checked against the submission it fetched.
func (b *Bridge) noteFetched(t *state.Task) {
	if t.Submission == nil {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fetched == nil {
		b.fetched = map[string]int64{}
	}
	b.fetched[t.ID] = t.Submission.Entry
	for id := range b.fetched {
		if cur := b.st.Tasks[id]; cur == nil || cur.Status == "accepted" {
			delete(b.fetched, id)
		}
	}
	if raw, err := json.Marshal(b.fetched); err == nil {
		if err := os.WriteFile(filepath.Join(b.Dir, "fetched.json"), raw, 0o600); err != nil {
			b.log.Printf("review: can't record the fetch of %s, so a restart forgets it: %v", t.ID, err)
		}
	}
}

func (b *Bridge) loadFetched() {
	raw, err := os.ReadFile(filepath.Join(b.Dir, "fetched.json"))
	if err != nil {
		return
	}
	var f map[string]int64
	if json.Unmarshal(raw, &f) == nil {
		b.fetched = f
	}
}

// fetchedEntry is the submission entry of task this member last fetched to review, if it fetched one.
func (b *Bridge) fetchedEntry(task string) (int64, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.fetched[task]
	return e, ok
}
