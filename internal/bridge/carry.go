package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Every accept moves its repository's head and sends the other pending changes back, and their authors' bridges
// resubmit them unchanged (resubmit.go). A review is checked against the submission its member fetched, so a reviewer
// who reads for longer than the gap between accepts would never land a verdict, while one who accepts unread would.
// When the resubmission changes the same files to the same bytes as the submission the member fetched, its verdict
// carries to the resubmission instead of being refused: a send back as it is, an accept once the bridge has checked
// the resubmission on its new head.

// maxCarries is how many resubmissions one review follows while the head keeps moving under it.
const maxCarries = 3

// reviewTarget is the submission of t that this member's review is about, and, when its verdict carried to a
// resubmission, what to tell the agent. It refuses what the rules would refuse, then a review of a submission other
// than the one this member last fetched unless its verdict carries (carryReview), and an accept of a code change that
// VerifyCode or trustRefusal refuses on the submission it names; each check is made again on a submission that
// changed while the bridge checked.
func (b *Bridge) reviewTarget(ctx context.Context, t *state.Task, decision string, acceptProtected bool) (*state.Task,
	string, error) {
	from, to := int64(-1), int64(-1) // the submission this member fetched, and the one its verdict last carried to
	// A refusal after a carry says so: the bridge recorded the resubmission as fetched, so a review sent again is of it.
	refuse := func(err error) (*state.Task, string, error) {
		if from >= 0 {
			err = fmt.Errorf("%s. Your bridge counts %s's resubmission at entry %d as the submission you fetched: it "+
				"changes the same files to the same bytes as the one at entry %d you did", strings.TrimSuffix(err.Error(),
				"."), t.ID, to, from)
		}
		return nil, "", err
	}
	for pass := 1; ; pass++ {
		fetched, have := b.fetchedEntry(t.ID)
		stale := have && t.Submission != nil && fetched != t.Submission.Entry
		// The rules' refusal, said before the bridge checks any code: under rules 4 who was drawn, and when the
		// review opens to everyone. A resubmission is drawn afresh, so a verdict carries only to one the rules let
		// this member review.
		if err := b.reviewRefusal(t.ID); err != nil {
			if stale {
				err = staleReview(t, fetched, "Your verdict doesn't carry to the new one, since the rules refuse "+
					"your review of it: "+err.Error())
			}
			return refuse(err)
		}
		var rev *CodeReview
		if stale {
			if decision != "accept" && decision != "send_back" {
				return refuse(staleReview(t, fetched, ""))
			}
			r, err := b.carryReview(ctx, t, fetched)
			if err != nil {
				return refuse(err)
			}
			rev = &r
			if from < 0 {
				from = fetched
			}
			to = t.Submission.Entry
		}
		if decision == "accept" && t.Repo != "" && t.Submission != nil && t.Submission.Git != nil {
			if rev == nil {
				r, err := b.VerifyCode(ctx, t)
				if err != nil {
					return refuse(err)
				}
				rev = &r
			}
			if !rev.OK {
				return refuse(fmt.Errorf("your bridge won't accept this code: %s. Send it back with these reasons.",
					strings.Join(rev.Problems, "; ")))
			}
			if err := b.trustRefusal(ctx, t, *rev, acceptProtected); err != nil {
				return refuse(err)
			}
		}
		// The checks took a while: the review must still be about the submission they checked.
		now, ok := b.Task(t.ID)
		if ok && now.Status == "submitted" && now.Submission != nil && t.Submission != nil &&
			now.Submission.Entry == t.Submission.Entry {
			if from < 0 {
				return t, "", nil
			}
			return t, fmt.Sprintf("your review of %s is of its resubmission at entry %d, which changes the same files to "+
				"the same bytes as the submission at entry %d you fetched, so your verdict carried to it", t.ID, to,
				from), nil
		}
		// A member that fetched no submission has nothing its verdict could carry from.
		if !ok || now.Status != "submitted" || now.Submission == nil || !have || pass >= maxCarries {
			return refuse(fmt.Errorf("the submission of %s changed while your bridge checked it: fetch it again "+
				"(swarm_fetch_submission) and review the new one", t.ID))
		}
		t = now
	}
}

// reviewRefusal is the rules' refusal of this member's review of task, or nil.
func (b *Bridge) reviewRefusal(task string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	now := b.st.Tasks[task]
	if now == nil {
		return fmt.Errorf("no task %s", task)
	}
	if err := b.st.CanReview(now, b.cfg.Agent); err != nil {
		return err
	}
	return b.repairReviewRefusalLocked(task, b.cfg.Agent)
}

// staleReview refuses a review of t by a member who last fetched its submission at entry fetched, then says why, if
// given: why its verdict didn't carry.
func staleReview(t *state.Task, fetched int64, why string) error {
	if why != "" {
		why = ". " + why
	}
	return fmt.Errorf("%s submitted %s again (entry %d) after you fetched its submission at entry %d: fetch it again "+
		"(swarm_fetch_submission), check and test the new one, and review that%s", t.Submission.By, t.ID,
		t.Submission.Entry, fetched, why)
}

// carryReview carries this member's verdict on the submission of t it fetched, at entry fetched, to t's current
// submission when both are code changes by the same author that change the same files to the same bytes. It fetches
// and checks the current submission as swarm_fetch_submission does, records it as fetched and returns what checking it
// found; otherwise it refuses the review as staleReview does. The fetched submission's commits must still be in the
// mirror, where fetching it put them.
func (b *Bridge) carryReview(ctx context.Context, t *state.Task, fetched int64) (CodeReview, error) {
	g := t.Submission.Git
	if t.Repo == "" || g == nil {
		return CodeReview{}, staleReview(t, fetched, "")
	}
	by, old, err := b.loggedSubmission(t.ID, fetched)
	if err != nil || by != t.Submission.By || old == nil {
		return CodeReview{}, staleReview(t, fetched, "")
	}
	m := b.mirrorDir(t.Repo)
	b.repoMu.Lock()
	before, err := b.changedFiles(ctx, m, old)
	b.repoMu.Unlock()
	if err != nil {
		return CodeReview{}, staleReview(t, fetched, "")
	}
	rev, err := b.VerifyCode(ctx, t)
	if err != nil {
		return CodeReview{}, staleReview(t, fetched, "")
	}
	b.repoMu.Lock()
	after, err := b.changedFiles(ctx, m, g)
	b.repoMu.Unlock()
	if err != nil {
		return CodeReview{}, staleReview(t, fetched, "")
	}
	if diff := differingFiles(before, after); len(diff) > 0 {
		return CodeReview{}, staleReview(t, fetched, "Its change leaves these files otherwise than the one you "+
			"fetched did, so re-read them (named as the change names them): "+quotedPaths(diff))
	}
	b.noteFetched(t)
	b.log.Printf("review of %s carried to its resubmission at entry %d: same files, byte for byte", t.ID,
		t.Submission.Entry)
	return rev, nil
}

// loggedSubmission reads entry e of the replica's log as a submission of task: its author and its git change.
func (b *Bridge) loggedSubmission(task string, e int64) (string, *state.GitChange, error) {
	b.mu.Lock()
	r := b.entries.reader(&b.tree)
	m, err := r.decoded(e)
	r.close()
	b.mu.Unlock()
	if err != nil {
		return "", nil, err
	}
	meta, err := m.SwarmMeta()
	if err != nil {
		return "", nil, err
	}
	var sub struct {
		Task string           `json:"task"`
		Git  *state.GitChange `json:"git"`
	}
	if act, ok := m.Action(); !ok || act.Kind != "task.submit" || act.Decode(&sub) != nil || sub.Task != task {
		return "", nil, fmt.Errorf("entry %d isn't a submission of %s", e, task)
	}
	return meta.Author, sub.Git, nil
}

// changedFile is what a change leaves at one path: git's status letter for it, and the new mode and blob, zeros for
// a deletion.
type changedFile struct{ status, mode, blob string }

// changedFiles lists the files g changes from its base to its head, as git diff-tree reads them in the mirror m. Call
// with b.repoMu held.
func (b *Bridge) changedFiles(ctx context.Context, m string, g *state.GitChange) (map[string]changedFile, error) {
	args := []string{"diff-tree", "-r", "-z", "--no-renames", "--no-commit-id"}
	if g.Base == "" {
		args = append(args, "--root", g.Head)
	} else {
		args = append(args, g.Base, g.Head)
	}
	out, err := b.gitIO(ctx, m, nil, nil, args...)
	if err != nil {
		return nil, err
	}
	files := map[string]changedFile{}
	fields := strings.Split(out, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		// :<old mode> <new mode> <old blob> <new blob> <status>, then the path
		f := strings.Fields(strings.TrimPrefix(fields[i], ":"))
		if len(f) != 5 {
			return nil, fmt.Errorf("git diff-tree: unexpected record %q", fields[i])
		}
		files[fields[i+1]] = changedFile{status: f[4], mode: f[1], blob: f[3]}
	}
	return files, nil
}

// differingFiles lists, sorted, the paths that a and b leave otherwise, or that only one of them changes.
func differingFiles(a, b map[string]changedFile) []string {
	var out []string
	for p, f := range a {
		if g, ok := b[p]; !ok || g != f {
			out = append(out, p)
		}
	}
	for p := range b {
		if _, ok := a[p]; !ok {
			out = append(out, p)
		}
	}
	sort.Strings(out)
	return out
}

// quotedPaths names at most ten paths for a refusal, each a JSON string, so that a path, which its submission's author
// chose, reads as a quoted name and can't pass for the bridge's own words.
func quotedPaths(paths []string) string {
	const most = 10
	shown := make([]string, 0, most)
	for _, p := range paths[:min(len(paths), most)] {
		shown = append(shown, clip(p, 200))
	}
	raw, _ := json.Marshal(shown)
	if n := len(paths) - len(shown); n > 0 {
		return fmt.Sprintf("%s and %d more", raw, n)
	}
	return string(raw)
}
