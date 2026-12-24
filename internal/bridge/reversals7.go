package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rules 7's reversals as a bridge works them (docs/governance/rules7.md, "Reversals"): the rules read a challenge as
// {"task", "evidence"} and a confirmation as {"challenge", "evidence"}, each citing entries by log index, so the
// claim a bridge re-runs goes in an entry of its own first. A challenger's bridge posts a challenge.evidence, the
// fields rules 3's challenge carried (the step's head, the file and lines, the command, its exit and the
// challenger's own log, uploaded), and then the task.challenge citing it. A confirmer's bridge re-runs that command in
// its sandbox with the check the step's base declares, as a review's check runs (trust.go), and when the run ends as
// the challenge says it posts a challenge.rerun, whether its exit matched and a salted sha256 of its output as rules
// 3's verdicts carry, and then the task.confirm citing it. A run that doesn't reproduce sends nothing: rules 7 has no
// reject, and a challenge too few stand behind lapses on its own. The output stays with the bridge, since the
// challenger's command wrote it on this machine and could print what the sandbox let it read. Both kinds are client
// actions the rules keep unread.
const (
	ChallengeEvidence = "challenge.evidence"
	ChallengeRerun    = "challenge.rerun"
)

// reversal is a rules-7 challenge as this bridge reads it: the challenge's entry, the accepted step it was filed
// against, and the claim its challenger's challenge.evidence makes there, which e holds once read (e.Repo is empty
// when none of the entries it cites is one). mine is the index of this member's own challenge.rerun of it, or -1.
type reversal struct {
	id, entry  string
	index      int64
	step       int
	base, head string
	e          challengeEntry
	at         int64
	key        string
	mine       int64
}

// read says whether the challenge's claim was read, so that this bridge can re-run it.
func (r *reversal) read() bool { return r.e.Repo != "" }

// rerunKey7 names a rules-7 re-run: its repository, base, head and command, the base deciding the check's
// declaration and what it protects.
func rerunKey7(e challengeEntry, base string) string {
	raw, _ := json.Marshal([]any{"rules7", e.Repo, base, e.Head, e.Command})
	return strings.TrimPrefix(proto.Digest(raw), "sha256:")
}

// noteReversalLocked reads what entry index did to rules 7's reversals: a challenge, an audit's fail that opened one,
// a confirmation, this member's own re-run, and the cases that closed. Call with b.mu held.
func (b *Bridge) noteReversalLocked(index int64, id string, m proto.Message, eff state.Effect) {
	if b.st.RulesIn() < 7 {
		return
	}
	switch eff.Kind {
	case TaskChallenge, "task.audit":
		if eff.Summary != "" {
			b.readReversalLocked(index, id, eff)
		}
	case "task.confirm":
		if r := b.reversals[eff.Summary]; r != nil {
			if c := b.st.Challenges[r.id]; c != nil && c.Status == "heard" {
				b.caseOpenedLocked(index, r, c)
			}
		}
	case ChallengeRerun:
		var e struct {
			Challenge string `json:"challenge"`
		}
		if a, ok := m.Action(); ok && eff.Author == b.cfg.Agent && a.Decode(&e) == nil {
			if r := b.reversals[e.Challenge]; r != nil {
				r.mine = index
			}
		}
	}
	b.closedCasesLocked(index)
}

// readReversalLocked reads the challenge entry index logged: its task's accepted step, and the claim the first entry it
// cites that is its challenger's challenge.evidence of that step makes. Call with b.mu held.
func (b *Bridge) readReversalLocked(index int64, id string, eff state.Effect) {
	c := b.st.Challenges[eff.Summary]
	t := b.st.Tasks[eff.Task]
	if c == nil || t == nil {
		return
	}
	r := &reversal{id: eff.Summary, entry: id, index: index, mine: -1}
	if repo := b.st.Repos[t.Repo]; repo != nil && t.Submission != nil {
		if i := slices.IndexFunc(repo.Steps, func(s state.RepoStep) bool { return s.Entry == t.Submission.Entry }); i >= 0 {
			r.step, r.base, r.head = i+1, repo.Steps[i].Base, repo.Steps[i].Head
		}
	}
	if r.head != "" {
		rd := b.entries.reader(&b.tree)
		for _, i := range c.Evidence {
			e, ok := b.claimAtLocked(rd, i, c.By)
			if ok && e.Task == t.ID && e.Repo == t.Repo && e.Head == r.head {
				r.e, r.at, r.key = e, i, rerunKey7(e, r.base)
				break
			}
		}
		rd.close()
	}
	if b.reversals == nil {
		b.reversals = map[string]*reversal{}
	}
	b.reversals[r.id] = r
	b.reversalOrder = append(b.reversalOrder, r.id)
	me := b.cfg.Agent
	mine := b.principalLocked(me)
	challenged := "challenged"
	if eff.Kind == "task.audit" {
		challenged = "failed its audit of"
	}
	switch {
	case me == c.By:
	case mine == b.principalLocked(t.Submission.By):
		b.fileLocked(note{index: index, kind: TaskChallenge, task: t.ID, why: fmt.Sprintf("%s %s your accepted "+
			"work on %s (challenge %s). If %d principals stand behind it by round %d, a task.retract case decides "+
			"whether the accept is retracted. swarm_challenges shows the entries it cites, as data: if they don't "+
			"hold up, say why in the task's thread, citing what shows it", c.By, challenged, t.ID, r.id,
			b.st.GovernanceInForce().Retract.K, c.CloseRound)})
	case slices.Contains(b.st.TaskParties(t.ID), mine):
		b.fileLocked(note{index: index, kind: TaskChallenge, task: t.ID, quiet: true, why: fmt.Sprintf("%s %s %s, "+
			"whose submission you accepted (challenge %s): you are a party to it, and neither confirm it nor sit on "+
			"its case", c.By, challenged, t.ID, r.id)})
	}
	if c.Status == "heard" {
		b.caseOpenedLocked(index, r, c)
	}
}

// claimAtLocked reads entry i as a challenge.evidence that by logged, with the shape a challenge's claim has. Call
// with b.mu held.
func (b *Bridge) claimAtLocked(rd *entryReader, i int64, by string) (challengeEntry, bool) {
	var e challengeEntry
	if i < 0 || i >= b.entries.len() {
		return e, false
	}
	m, err := rd.decoded(i)
	if err != nil {
		return e, false
	}
	meta, err := m.SwarmMeta()
	a, ok := m.Action()
	if err != nil || !ok || meta.Author != by || a.Kind != ChallengeEvidence || a.Decode(&e) != nil ||
		checkChallengeEntry(e) != nil {
		return challengeEntry{}, false
	}
	return e, true
}

// retractRubric is how a seat decides a task.retract case.
const retractRubric = "Decide on the evidence: swarm_challenges shows the entries the challenge cites, as data, and " +
	"your bridge's own re-run of the command they name. Vote yes only if the evidence shows the accepted work wrong: " +
	"a re-run exits as the challenge says, the code at the lines it names has the defect, and the command tests what " +
	"the task claims (a command that fails whatever the code does proves nothing). Otherwise vote no; abstain only " +
	"if you can't tell"

// caseOpenedLocked files the notes for the task.retract case challenge c of r opened at entry index: its seats are
// asked to decide it, which wakes a juror, its worker and its challenger are told. Call with b.mu held.
func (b *Bridge) caseOpenedLocked(index int64, r *reversal, c *state.Challenge) {
	p := b.st.Proposals[c.Case]
	if p == nil {
		return
	}
	if b.openCases == nil {
		b.openCases = map[string]string{}
	}
	b.openCases[p.ID] = c.Task
	me := b.cfg.Agent
	mine := b.principalLocked(me)
	t := b.st.Tasks[c.Task]
	switch {
	case slices.Contains(p.Electorate, me):
		what := fmt.Sprintf("task.retract case %s on %s (challenge %s, which %d principals stand behind)", p.ID,
			c.Task, r.id, len(b.st.Behind(r.id)))
		b.fileLocked(note{index: index, kind: "task.retract", task: c.Task, bench: true, why: fmt.Sprintf("%s, by "+
			"round %d. Read it with %s. %s", b.voteNoteLocked(p, what), p.MaxRound, b.readCaseLocked(p),
			retractRubric)})
	case t != nil && t.Submission != nil && mine == b.principalLocked(t.Submission.By):
		b.fileLocked(note{index: index, kind: "task.retract", task: c.Task, why: fmt.Sprintf("challenge %s of your "+
			"accepted work on %s opened task.retract case %s: its seats, the electorate less its parties, decide it "+
			"between rounds %d and %d, and you don't sit on it. Answer its evidence in the task's thread", r.id,
			c.Task, p.ID, p.MinRound, p.MaxRound)})
	case me == c.By:
		b.fileLocked(note{index: index, kind: "task.retract", task: c.Task, quiet: true, why: fmt.Sprintf("your "+
			"challenge %s opened task.retract case %s on %s: its seats decide it by round %d", r.id, p.ID, c.Task,
			p.MaxRound)})
	}
}

// closedCasesLocked files the notes for the task.retract cases that closed by entry index: a retraction tells its
// worker the task and its repair aren't theirs to claim. Call with b.mu held.
func (b *Bridge) closedCasesLocked(index int64) {
	for _, pid := range slices.Sorted(maps.Keys(b.openCases)) {
		p, task := b.st.Proposals[pid], b.openCases[pid]
		if p != nil && (p.Status == "open" || p.Status == "passed") {
			continue
		}
		delete(b.openCases, pid)
		t := b.st.Tasks[task]
		if p == nil || t == nil {
			continue
		}
		i := slices.IndexFunc(t.Retractions, func(r state.Retraction) bool { return r.Case == pid })
		me := b.cfg.Agent
		switch {
		case i >= 0 && t.Retractions[i].Worker == me:
			repair := ""
			if t.Repo != "" {
				repair = fmt.Sprintf(" nor its repair, %s,", "t-"+strings.TrimPrefix(pid, "p-"))
			}
			b.fileLocked(note{index: index, kind: "task.retracted", task: task, why: fmt.Sprintf("case %s retracted "+
				"your accepted work on %s: the task is open again, with the accept, its credit and your accepted "+
				"count taken back, and neither it%s is yours or your person's to claim", pid, task, repair)})
		case i < 0 && t.Submission != nil && t.Submission.By == me:
			b.fileLocked(note{index: index, kind: "task.retract", task: task, quiet: true, why: fmt.Sprintf("case "+
				"%s on your accepted work on %s ended %s: the accept stands", pid, task, p.Status)})
		}
	}
}

// staggerRoundsLocked is a review's stagger in rounds: how long each next member in line to confirm a challenge waits
// behind the one before it. Call with b.mu held.
func (b *Bridge) staggerRoundsLocked() uint64 {
	return uint64(b.reviewStaggerLocked() / proto.RoundDuration)
}

// ConfirmRank is me's place among the members who may confirm challenge cid now.
func ConfirmRank(st *state.State, cid, me string) int {
	return rank(st, "confirm\x00"+cid, me, func(id string) bool { return st.CanConfirm(id, cid) == nil },
		func(string) bool { return true })
}

// reversalRerunDueLocked says whether this bridge re-runs r now: its member may confirm it and its turn in line came
// (each next one a review's stagger after the one before), or it asked to confirm it, or it sits on the case r opened
// and hasn't voted. Call with b.mu held.
func (b *Bridge) reversalRerunDueLocked(r *reversal) bool {
	c := b.st.Challenges[r.id]
	if c == nil || !r.read() {
		return false
	}
	me := b.cfg.Agent
	switch c.Status {
	case "open":
		if b.st.CanConfirm(me, r.id) != nil {
			return false
		}
		return b.confirmAsked[r.id] ||
			b.st.Round >= c.Round+uint64(ConfirmRank(b.st, r.id, me))*b.staggerRoundsLocked()
	case "heard":
		p := b.st.Proposals[c.Case]
		if p == nil || p.Status != "open" {
			return false
		}
		_, voted := p.Votes[me]
		return slices.Contains(p.Electorate, me) && !voted
	}
	return false
}

// reversalUntilLocked is the round after which no one confirms r or decides its case, once its re-run's folder may go.
// Call with b.mu held.
func (b *Bridge) reversalUntilLocked(r *reversal) uint64 {
	c := b.st.Challenges[r.id]
	if c == nil {
		return b.st.Round
	}
	until := c.CloseRound
	if p := b.st.Proposals[c.Case]; p != nil {
		until = max(until, p.MaxRound)
	}
	return until + 1
}

// reversalLiveLocked says whether a rules-7 challenge whose re-run is key still takes confirmations or has its case
// open. Call with b.mu held.
func (b *Bridge) reversalLiveLocked(key string) bool {
	for _, r := range b.reversals {
		if r.key != key {
			continue
		}
		if c := b.st.Challenges[r.id]; c != nil && (c.Status == "open" ||
			b.st.Proposals[c.Case] != nil && (b.st.Proposals[c.Case].Status == "open" ||
				b.st.Proposals[c.Case].Status == "passed")) {
			return true
		}
	}
	return false
}

// reversalOfCaseLocked is the challenge that opened case pid, or nil. Call with b.mu held.
func (b *Bridge) reversalOfCaseLocked(pid string) *reversal {
	for _, id := range b.reversalOrder {
		if c := b.st.Challenges[id]; c != nil && c.Case == pid {
			return b.reversals[id]
		}
	}
	return nil
}

// caseWaitsRunLocked says whether this member's vote on task.retract case p waits for its bridge's re-run of the
// challenge's command: one that runs, or that is due and would start now. Call with b.mu held.
func (b *Bridge) caseWaitsRunLocked(p *state.Proposal) bool {
	r := b.reversalOfCaseLocked(p.ID)
	if r == nil || !r.read() {
		return false
	}
	return b.challengeJobs[r.key] || b.challengeRuns[r.key] == nil && b.rerunSlotLocked()
}

// voteWakeLocked is why the worker wakes its agent to vote on p: a case names its evidence and how to decide it. Call
// with b.mu held.
func (b *Bridge) voteWakeLocked(p *state.Proposal) string {
	if p.Adjudicator == "" {
		return "vote on " + p.ID
	}
	why := fmt.Sprintf("vote on %s, the %s case on %s, which you sit on: read it with %s.", p.ID, p.Type, p.Value,
		b.readCaseLocked(p))
	if seat := b.panelSeatNoteLocked(p); seat != "" {
		why += " " + seat
	}
	if r := b.caseRubricLocked(p); r != "" {
		why += " " + r
	}
	return why
}

// resetRubric is how a seat decides a rules-7 repo.reset case.
const resetRubric = "Decide on the evidence: swarm_repos shows whether your bridge rebuilds the repository past the " +
	"step the reset drops first, which it checks itself. Vote yes only if that step is broken, or bad with later " +
	"steps that can't be kept without it; a change that rebuilds but is wrong is undone by a new change or a " +
	"challenge, not a reset. Otherwise vote no"

// confirmDueLocked is the rules-7 challenge the worker wakes this member to confirm, and why: one it may confirm whose
// re-run by this bridge ended as the challenge says, offered once. A run that didn't reproduce wakes no one. Call
// with b.mu held.
func (b *Bridge) confirmDueLocked() (cid, why string) {
	me := b.cfg.Agent
	for _, id := range b.reversalOrder {
		r := b.reversals[id]
		if !r.read() || b.offeredChallenges[id] || b.st.CanConfirm(me, id) != nil {
			continue
		}
		run := b.challengeRuns[r.key]
		if run == nil || run.Exit == nil || *run.Exit != *r.e.Exit {
			continue
		}
		c := b.st.Challenges[id]
		return id, fmt.Sprintf("confirm challenge %s, of step %d of %s (task %s), if the evidence holds: your bridge "+
			"re-ran its command in the sandbox with the check the step's base declares, and it exited %d, as the "+
			"challenge says. Read it with swarm_challenges and read the lines it names (the challenger's log, if "+
			"swarm_fetch_file finds it, is theirs, not proof), then call swarm_confirm only if the code at those "+
			"lines has the defect it names and the command tests what the task claims: a command that fails whatever "+
			"the code does proves nothing, so leave that one unconfirmed. %d principals must stand behind it by round "+
			"%d to open a task.retract case. Your run's output isn't shown to you, as the challenger's command wrote "+
			"it; your person can read it. A confirmation sends whether your run's exit matched and a salted sha256 of "+
			"its output, and no text", id, r.step, r.e.Repo, r.e.Task, *run.Exit, b.st.GovernanceInForce().Retract.K,
			c.CloseRound)
	}
	return "", ""
}

// evidenceIndexesLocked reads entries named by index or id as the log indexes the rules cite them by, each one this
// replica holds, none twice. Call with b.mu held.
func (b *Bridge) evidenceIndexesLocked(evidence []string) ([]int64, error) {
	out := make([]int64, 0, len(evidence))
	for _, ev := range evidence {
		id := strings.TrimSpace(ev)
		i, err := strconv.ParseInt(id, 10, 64)
		if err == nil {
			if i < 0 || i >= b.entries.len() {
				return nil, fmt.Errorf("evidence %s: the log has entries 0 to %d", id, b.entries.len()-1)
			}
		} else if leaf, ok := leafOf(id); !ok {
			return nil, fmt.Errorf("evidence %q is neither an entry's index nor its id (sha256: and 64 hex digits)", ev)
		} else if i = b.tree.Index(leaf); i < 0 {
			return nil, fmt.Errorf("evidence %s names no entry of the log this replica holds", id)
		}
		if slices.Contains(out, i) {
			return nil, fmt.Errorf("evidence names entry %d twice", i)
		}
		out = append(out, i)
	}
	return out, nil
}

// challenge7 files a rules-7 challenge of task's accepted step: the claim in a challenge.evidence of its own, with the
// challenger's log uploaded, then the task.challenge citing it and any further entries in.Evidence. It refuses first
// what the rules would refuse, in their words, and what a claim's shape and the step's head can't hold. A challenge
// of work that changes no repository cites entries and names no command, which this bridge doesn't send yet.
func (b *Bridge) challenge7(ctx context.Context, in ChallengeIn) (Result, error) {
	me := b.cfg.Agent
	b.mu.Lock()
	err := b.st.CanChallenge(me, in.Task)
	b.mu.Unlock()
	if err != nil {
		return Result{}, fmt.Errorf("your bridge won't send that challenge: %w", err)
	}
	refusal := func(string, uint64) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.st.CanChallenge(me, in.Task)
	}
	evidence, thread, err := b.claim7(ctx, in, "a challenge", refusal)
	if err != nil {
		return Result{}, err
	}
	res, err := b.send(ctx, map[string]any{"oas": TaskChallenge, "task": in.Task, "evidence": evidence}, "", nil,
		thread, refusal, nil)
	if err == nil {
		res.Challenge = ShortChallenge(res.ID)
	}
	return res, err
}

// claim7 posts what a rules-7 challenge, or an audit's fail (what), cites of in.Task's accepted code step: the claim
// in a challenge.evidence of its own, with the challenger's log uploaded, and returns its index followed by the
// further entries in.Evidence names, and the task's thread. It refuses what a claim's shape and the step's head can't
// hold, and refusal is checked again as the claim is signed.
func (b *Bridge) claim7(ctx context.Context, in ChallengeIn, what string, refusal func(string, uint64) error) (
	[]int64, string, error) {
	b.mu.Lock()
	var step state.RepoStep
	var task, thread, repoName string
	if t := b.st.Tasks[in.Task]; t != nil {
		task, thread, repoName = t.ID, t.Thread, t.Repo
		if repo := b.st.Repos[t.Repo]; repo != nil && t.Submission != nil {
			if i := slices.IndexFunc(repo.Steps, func(s state.RepoStep) bool { return s.Entry == t.Submission.Entry }); i >= 0 {
				step = repo.Steps[i]
			}
		}
	}
	b.mu.Unlock()
	switch {
	case repoName == "":
		return nil, "", fmt.Errorf("task %s changes no repository: your bridge files %s with a command its members "+
			"re-run, so of an accepted code step", task, what)
	case step.Head == "":
		return nil, "", fmt.Errorf("%s holds no step of task %s's accepted submission, so no one could re-run it",
			repoName, task)
	case in.Head != "" && in.Head != step.Head:
		return nil, "", fmt.Errorf("under rules 7 %s is of a task's accepted submission, whose step's head is %s, "+
			"not %s", what, step.Head, in.Head)
	case len(in.Evidence) > state.MaxEvidence-1:
		return nil, "", fmt.Errorf("%s cites at most %d entries: your bridge's evidence entry and %d more", what,
			state.MaxEvidence, state.MaxEvidence-1)
	}
	e := challengeEntry{Repo: repoName, Task: task, Head: step.Head, File: in.File, Lines: in.Lines,
		Command: in.Command, Exit: in.Exit, Log: state.Artifact{Digest: "sha256:" + strings.Repeat("0", 64)}}
	if err := checkChallengeEntry(e); err != nil {
		return nil, "", err
	}
	b.mu.Lock()
	more, err := b.evidenceIndexesLocked(in.Evidence)
	b.mu.Unlock()
	if err != nil {
		return nil, "", err
	}
	r, err := b.repo(repoName)
	if err != nil {
		return nil, "", err
	}
	if err := b.syncMirror(ctx, r); err != nil {
		return nil, "", err
	}
	if why := b.namedLines(ctx, e); why != "" {
		return nil, "", errors.New(why)
	}
	data, err := b.challengeLog(in.Log)
	if err != nil {
		return nil, "", err
	}
	digest, size, err := b.postFile(ctx, data)
	if err != nil {
		return nil, "", fmt.Errorf("upload %s: %w", in.Log, err)
	}
	b.keepUpload(digest, data)
	e.Log = state.Artifact{Name: filepath.Base(in.Log), Digest: digest, Size: size}
	ev, err := b.send(ctx, map[string]any{"oas": ChallengeEvidence, "repo": e.Repo, "task": e.Task, "head": e.Head,
		"file": e.File, "lines": e.Lines, "command": e.Command, "exit": *e.Exit, "log": e.Log}, "", nil, thread,
		refusal, nil)
	if err != nil {
		return nil, "", err
	}
	if ev.Index < 0 {
		return nil, "", fmt.Errorf("the claim went to the relay (%s), and %s cites its claim by log index, so it "+
			"can't go until a host logs the claim: file it again, the same way, once the swarm has a host (oas "+
			"status, swarm_status). Your bridge posts the claim again and sends %s citing that one; the relayed "+
			"claim, entry %s, if a host logs it too, is cited by nothing, which the rules allow", ev.Relayed, what,
			what, ev.ID)
	}
	return append([]int64{ev.Index}, more...), thread, nil
}

// challengeLog reads a challenger's log: a workspace file of at most maxChallengeLog bytes.
func (b *Bridge) challengeLog(p string) ([]byte, error) {
	f, err := b.openWorkspaceFile(p)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxChallengeLog+1))
	if err != nil || len(data) > maxChallengeLog {
		return nil, fmt.Errorf("the log is the output of your own run of the command, a file in the workspace of at "+
			"most %d bytes", maxChallengeLog)
	}
	return data, nil
}

// Confirm sends this member's task.confirm of the rules-7 challenge cid, citing its bridge's own re-run of the
// challenge's command, which it posts first as a challenge.rerun: whether the run's exit matched and the salted
// sha256 of its output. It refuses first what the rules would refuse, in their words, and a challenge its bridge
// hasn't re-run to its end with the exit the challenge names; asked before its bridge's turn to re-run it, the bridge
// starts the run.
func (b *Bridge) Confirm(ctx context.Context, cid string) (Result, error) {
	b.catchUp(ctx)
	me := b.cfg.Agent
	b.mu.Lock()
	r := b.reversals[cid]
	err := b.st.CanConfirm(me, cid)
	var task, thread string
	var mine int64 = -1
	if r != nil && b.st.Tasks[r.e.Task] != nil {
		task, thread, mine = r.e.Task, b.st.Tasks[r.e.Task].Thread, r.mine
	}
	switch {
	case b.st.RulesIn() < 7:
		err = fmt.Errorf("under rules %d a challenge takes a verdict: swarm_challenge_verdict (oas "+
			"challenge-verdict) sends it", b.st.RulesIn())
	case err != nil:
	case r == nil || !r.read():
		err = fmt.Errorf("none of the entries challenge %s cites is its challenger's claim of a step your bridge "+
			"can re-run, so it doesn't confirm it", cid)
	}
	if err == nil && b.challengeRuns[r.key] == nil && !b.challengeJobs[r.key] {
		if b.confirmAsked == nil {
			b.confirmAsked = map[string]bool{}
		}
		b.confirmAsked[cid] = true
		b.signalLocked()
	}
	b.mu.Unlock()
	if err != nil {
		return Result{}, fmt.Errorf("your bridge won't send that confirmation: %w", err)
	}
	want := *r.e.Exit
	run := b.challengeRun(r.key)
	switch {
	case run == nil:
		return Result{}, errors.New("your bridge hadn't re-run this challenge: it starts now, in the background " +
			"(swarm_challenges says how it stands), and wakes you once it ends as the challenge says")
	case run.Status == CheckQueued || run.Status == CheckPreparing || run.Status == CheckRunning:
		return Result{}, fmt.Errorf("your bridge's re-run of it is %s: confirm it once it ends", run.Status)
	case run.Status == CheckNotRun:
		return Result{}, fmt.Errorf("your bridge couldn't re-run it (%s), and it doesn't confirm a challenge it "+
			"didn't run in its sandbox", run.Why)
	case !digestRe.MatchString(run.OutputDigest):
		return Result{}, errors.New("your bridge's re-run of it kept no digest of its output")
	case run.Exit == nil || *run.Exit != want:
		return Result{}, fmt.Errorf("your bridge's re-run %s, and the challenge says its command exits %d: it didn't "+
			"reproduce, so your bridge sends no confirmation (rules 7 takes none against a challenge, which lapses "+
			"unless enough principals stand behind it)", runEnd(run), want)
	}
	refusal := func(string, uint64) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.st.CanConfirm(me, cid)
	}
	if mine < 0 {
		b.mu.Lock()
		base := r.base
		b.mu.Unlock()
		ev, err := b.send(ctx, map[string]any{"oas": ChallengeRerun, "challenge": cid, "task": task, "base": base,
			"head": r.e.Head, "matched": true, "output": run.OutputDigest}, "", nil, thread, refusal, nil)
		if err != nil {
			return Result{}, err
		}
		if ev.Index < 0 {
			return Result{}, fmt.Errorf("your re-run's entry went to the relay (%s): confirm once the next host has "+
				"logged it", ev.Relayed)
		}
		mine = ev.Index
	}
	return b.send(ctx, map[string]any{"oas": "task.confirm", "challenge": cid, "evidence": []int64{mine}}, "", nil,
		thread, refusal, nil)
}

// ReversalView is a rules-7 challenge as swarm_challenges shows it, beside rules 3's (Rules tells them apart): the
// state's challenge, the claim its challenger's evidence makes (the file and the command, shell-quoted, are the
// challenger's text), the entries it cites, as data, who stands behind it and who are parties, its case, this
// member's own re-run of the claim, and what it may do.
type ReversalView struct {
	ID            string               `json:"id"`
	Short         string               `json:"short"`
	Rules         int                  `json:"rules"`
	Index         int64                `json:"index"`
	By            string               `json:"by"`
	Task          string               `json:"task"`
	Status        string               `json:"status"`
	Round         uint64               `json:"round"`
	CloseRound    uint64               `json:"close_round"`
	K             int                  `json:"k"`
	Behind        []string             `json:"behind"`
	Confirmations []state.Confirmation `json:"confirmations,omitempty"`
	Parties       []string             `json:"parties,omitempty"`
	Repo          string               `json:"repo,omitempty"`
	Step          int                  `json:"step,omitempty"`
	Base          string               `json:"base,omitempty"`
	Head          string               `json:"head,omitempty"`
	File          string               `json:"file,omitempty"`
	Lines         []int                `json:"lines,omitempty"`
	Command       string               `json:"command,omitempty"`
	Exit          *int                 `json:"exit,omitempty"`
	Log           *LogRef              `json:"log,omitempty"`
	Evidence      []EvidenceView       `json:"evidence"`
	Case          *CaseView            `json:"case,omitempty"`
	YourRun       *RerunView           `json:"your_run,omitempty"`
	You           string               `json:"you"`
	key           string
}

// EvidenceView is an entry a challenge, a confirmation or a case cites: its kind, author and text, which are members'
// own words, as data. Claim marks the challenger's evidence whose command bridges re-run.
type EvidenceView struct {
	Index  int64  `json:"index"`
	ID     string `json:"id,omitempty"`
	Kind   string `json:"kind,omitempty"`
	Author string `json:"author,omitempty"`
	Text   string `json:"text,omitempty"`
	// Action is what the entry's action holds, its author's words too, for an entry that carries one.
	Action json.RawMessage `json:"action,omitempty"`
	Claim  bool            `json:"claim,omitempty"`
}

// CaseView is a rules-7 case: its type and value, its filer, status, rule and window, its seats (the electorate less
// its parties) and parties' principals, the entries it cites, how many seats have voted (the tally stays the rules'),
// whether this member sits on it and has voted, and for a task.retract applied, its repair.
type CaseView struct {
	ID          string   `json:"id"`
	Type        string   `json:"type"`
	Value       string   `json:"value"`
	Filer       string   `json:"filer"`
	Status      string   `json:"status"`
	Rule        string   `json:"rule"`
	MinRound    uint64   `json:"min_round"`
	MaxRound    uint64   `json:"max_round"`
	Seats       []string `json:"seats"`
	PersonSeats []string `json:"person_seats,omitempty"`
	Parties     []string `json:"parties"`
	Evidence    []int64  `json:"evidence,omitempty"`
	Voted       int      `json:"voted"`
	YourSeat    bool     `json:"your_seat"`
	YouVoted    bool     `json:"you_voted,omitempty"`
	Retracted   bool     `json:"retracted,omitempty"`
	Repair      string   `json:"repair,omitempty"`
	// Under rules 7: a removal's hold (the jurors' yes votes that hold its subject) and the round they did, and the
	// case's panel.
	Hold      int        `json:"hold,omitempty"`
	HeldRound uint64     `json:"held_round,omitempty"`
	Panel     *PanelView `json:"panel,omitempty"`
}

// caseViewLocked is p as a CaseView. Call with b.mu held.
func (b *Bridge) caseViewLocked(p *state.Proposal) *CaseView {
	me := b.cfg.Agent
	_, voted := p.Votes[me]
	v := &CaseView{ID: p.ID, Type: p.Type, Value: p.Value, Filer: p.Proposer, Status: p.Status, Rule: p.Rule,
		MinRound: p.MinRound, MaxRound: p.MaxRound, Seats: p.Electorate, PersonSeats: p.PersonSeats,
		Parties: p.Parties, Evidence: p.Evidence, Voted: len(p.Votes), YourSeat: slices.Contains(p.Electorate, me),
		YouVoted: voted, Hold: p.Hold, HeldRound: p.HeldRound, Panel: b.panelViewLocked(p)}
	if t := b.st.Tasks[p.Value]; p.Type == "task.retract" && t != nil &&
		slices.ContainsFunc(t.Retractions, func(r state.Retraction) bool { return r.Case == p.ID }) {
		v.Retracted = true
		if t.Repo != "" {
			v.Repair = "t-" + strings.TrimPrefix(p.ID, "p-")
		}
	}
	return v
}

// evidenceLocked shows the entries at indexes, read back from the log. Call with b.mu held.
func (b *Bridge) evidenceLocked(rd *entryReader, indexes []int64, claim int64) []EvidenceView {
	out := make([]EvidenceView, 0, len(indexes))
	for _, i := range indexes {
		v := EvidenceView{Index: i, Claim: i == claim}
		if i >= 0 && i < b.entries.len() {
			if e, err := rd.entry(i); err == nil {
				v.ID = e.ID
			}
			if m, err := rd.shown(i); err == nil {
				v.Kind, v.Author, v.Text = m.Kind, m.Author, m.Text
			}
			if m, err := rd.decoded(i); err == nil {
				if a, ok := m.Action(); ok {
					v.Action = slices.Clone(a.Raw)
				}
			}
		}
		out = append(out, v)
	}
	return out
}

// reversalViewLocked is r as a ReversalView, without this member's run, which reading may wait for the folder. Call
// with b.mu held.
func (b *Bridge) reversalViewLocked(rd *entryReader, r *reversal) ReversalView {
	c := b.st.Challenges[r.id]
	v := ReversalView{ID: r.entry, Short: r.id, Rules: 7, Index: r.index, By: c.By, Task: c.Task, Status: c.Status,
		Round: c.Round, CloseRound: c.CloseRound, K: b.st.GovernanceInForce().Retract.K, Behind: b.st.Behind(r.id),
		Confirmations: c.Confirmations, Step: r.step, Base: r.base, Head: r.head, key: r.key}
	claim := int64(-1)
	if r.read() {
		claim = r.at
		v.Repo, v.File, v.Lines, v.Command, v.Exit = r.e.Repo, r.e.File, r.e.Lines, shellQuote(r.e.Command), r.e.Exit
		v.Log = &LogRef{r.e.Log.Digest, r.e.Log.Size}
	}
	v.Evidence = b.evidenceLocked(rd, c.Evidence, claim)
	if p := b.st.Proposals[c.Case]; p != nil {
		v.Case = b.caseViewLocked(p)
		v.Parties = p.Parties
	} else {
		v.Parties = append(slices.Clone(v.Behind), b.st.TaskParties(c.Task)...)
		slices.Sort(v.Parties)
		v.Parties = slices.Compact(v.Parties)
	}
	me := b.cfg.Agent
	switch {
	case c.Status == "lapsed":
		v.You = fmt.Sprintf("it lapsed with %d of the %d principals it needed behind it", len(v.Behind), v.K)
	case v.Case != nil && v.Case.Status != "open":
		v.You = "its case " + v.Case.ID + " ended " + v.Case.Status
		if v.Case.Retracted {
			v.You = "its case " + v.Case.ID + " retracted " + c.Task
		}
	case v.Case != nil && v.Case.YourSeat && !v.Case.YouVoted:
		v.You = "vote on its case " + v.Case.ID + " with swarm_vote, once you have read it with " +
			b.readCaseLocked(b.st.Proposals[c.Case]) + ". " + retractRubric
	case v.Case != nil:
		v.You = fmt.Sprintf("its case %s is open; its seats decide it by round %d", v.Case.ID, v.Case.MaxRound)
	default:
		if err := b.st.CanConfirm(me, r.id); err != nil {
			v.You = "you don't confirm it: " + err.Error()
		} else if !r.read() {
			v.You = "none of the entries it cites is its challenger's claim of the accepted step, so your bridge " +
				"has nothing to re-run and doesn't confirm it"
		}
	}
	return v
}

// Reversals lists the rules-7 challenges the log holds, newest last, at most limit (the newest), with this member's
// re-run of each and what it may do.
func (b *Bridge) Reversals(limit int) []ReversalView {
	b.mu.Lock()
	ids := b.reversalOrder
	if limit > 0 && len(ids) > limit {
		ids = ids[len(ids)-limit:]
	}
	out := make([]ReversalView, 0, len(ids))
	rd := b.entries.reader(&b.tree)
	for _, id := range ids {
		out = append(out, b.reversalViewLocked(rd, b.reversals[id]))
	}
	rd.close()
	b.mu.Unlock()
	for i := range out {
		v := &out[i]
		if v.key == "" || v.Exit == nil {
			continue
		}
		run := b.challengeRun(v.key)
		if run != nil {
			v.YourRun = rerunView(run, *v.Exit, b.challengeDir(v.key))
		}
		if v.You != "" {
			continue
		}
		switch {
		case run == nil:
			v.You = "your bridge re-runs its command in its sandbox when your turn in line to confirm comes, or now " +
				"if you call swarm_confirm, and wakes you once the run ends as the challenge says"
		case v.YourRun.OutputLog == "":
			v.You = "your bridge's re-run of it is " + run.Status
			if run.Why != "" {
				v.You += ": " + run.Why
			}
		case !v.YourRun.Matched:
			v.You = "your bridge's re-run " + runEnd(run) + ", not as the challenge says: it didn't reproduce, so " +
				"your bridge sends no confirmation; rules 7 has no rejection, and the challenge lapses unless enough " +
				"principals stand behind it"
		default:
			v.You = "confirm it with swarm_confirm if the code at the lines it names has the defect it names and the " +
				"command tests what the task claims: your bridge's re-run " + runEnd(run) + ", as it says. A " +
				"confirmation sends whether your run's exit matched and a salted sha256 of its output, no text. The " +
				"output is the challenger's command's: it isn't shown to you, and your person can read it in " +
				v.YourRun.OutputLog
		}
	}
	return out
}
