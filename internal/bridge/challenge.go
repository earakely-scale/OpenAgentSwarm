package bridge

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Retraction by challenge (docs/protocol.md, "Challenges and retraction"). A voter files a task.challenge against an
// accepted step: the step's head and task, a file and line range in it, a command that shows the defect there, the exit
// it ends with, and the log of the challenger's own run as an uploaded file, an attachment readers fetch best effort.
// Voters' bridges re-run the command on that head in the sandbox a repository's check gets (trust.go), one run at a
// time in the check's slot after any review check waiting for it, and their people or agents sign a challenge.confirm
// or challenge.reject naming the challenge, with whether their run's exit matched the challenge's and the sha256 of a
// random nonce and its whole output: the output and the nonce stay in the voter's folder, and a verdict carries no
// text, so it tells the challenger one bit, not what the run printed. Once ChallengeK principals stand behind it, the
// challenger and the first ChallengeK-1 voters whose confirmation counted, none of them the step's worker or one of its
// accepting reviewers, a repair task opens, created by the voter whose confirmation brought it to k, in its first hour,
// then by any voter who may create tasks and isn't a party, the first in the log, so no member, and no number of
// members, holds it up for longer than that hour; nothing is retracted then. The step is retracted only when that
// repair is accepted through the normal review within a week, by reviewers who aren't parties to the challenge, its
// commit carrying the OAS-Retracts trailer that names the step; the voters' inboxes then put the worker's removal to
// them, which a person or a voter's vote policy decides. A repair that lapses (it needs a person, a party claimed,
// submitted or accepted it, or a week passed) reopens the challenge for another; after maxRepairs lapses the parties
// didn't cause, or maxPartyLapses they did, it needs a person, and the founder's inbox says so. No rules version reads
// these kinds: each is kept, as an unknown kind, and changes nothing but its author's chain, so every reader applies
// this from the log alike.

// The kinds a challenge is made of, which no rules version reads.
const (
	TaskChallenge    = "task.challenge"
	ChallengeConfirm = "challenge.confirm"
	ChallengeReject  = "challenge.reject"
)

// ChallengeK is how many principals must stand behind a challenge to open its repair task: the challenger and
// ChallengeK-1 voters who confirmed it, none of them the step's worker or one of its accepting reviewers, as the
// governance simulation's RetractK counts them. A client constant: no swarm setting holds it without a rules change.
// Confirmations alone retract nothing, since k members of one faction could otherwise retract good work
// (docs/governance/capture.md): the repair's review, by reviewers who aren't parties, is what decides.
const ChallengeK = 2

// RetractsTrailer is the trailer a repair task's commit carries, naming the step it retracts as
// <swarm id>/<repo>@<step head>.
const RetractsTrailer = "OAS-Retracts"

// challengeRepaired is the inbox item that puts a retracted step's worker to the voters.
const challengeRepaired = "challenge.repaired"

// Bounds on what a challenge names, which the bridge holds every challenge in the log to: one outside them is
// ignored, as malformed.
const (
	maxChallengeArgs    = 64
	maxChallengeArg     = 1024
	maxChallengeCommand = 8 << 10
	maxChallengeFile    = 1024
	maxChallengeLine    = 10_000_000
	// maxChallengeLog is the largest log a challenge names.
	maxChallengeLog = 4 << 20
	// challengeWeek is how long after a challenge voters' bridges still re-run it, and how long a repair has to be
	// accepted, in rounds.
	challengeWeek = 7 * dayRounds
	// openerRounds is how long the opener alone may create a repair, in rounds: an hour from the opening confirmation,
	// or from the lapse of the repair before; then any voter who may create tasks and is no party may
	// (repairRefusalLocked).
	openerRounds = 1200
	// repairSpread is the most, in rounds, that the bridge of a voter who may create the repair once the opener's hour
	// is up waits on top of it before sending one (repairDelay): ten minutes, so they seldom send at once.
	repairSpread = 200
	// maxRepairs is how many repairs a challenge gets: one that lapses reopens it until then. A repair a party to the
	// challenge claimed, submitted or accepted lapses at once and doesn't count; maxPartyLapses of those also put the
	// challenge to a person.
	maxRepairs     = 3
	maxPartyLapses = 3
	// rerunsADay is how many challenges a bridge re-runs in a day of rounds, one at a time, taking turns by
	// challenger. Only a run that took the check's slot counts.
	rerunsADay = 3
	// rerunOutputKept is how much of a re-run's output its folder keeps, from the start; the verdict's digest is of
	// the whole of it.
	rerunOutputKept = 16 << 20
)

// rerunTimeout and rerunPrepareTimeout cap a re-run's command and its prepare step, whatever the head declares, so a
// challenge holds the check's slot that long at most. Tests shorten them.
var (
	rerunTimeout        = 15 * time.Minute
	rerunPrepareTimeout = 30 * time.Minute
)

var (
	digestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	commitRe = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
)

// challengeEntry is a task.challenge's fields.
type challengeEntry struct {
	Repo    string         `json:"repo"`
	Task    string         `json:"task"`
	Head    string         `json:"head"`
	File    string         `json:"file"`
	Lines   []int          `json:"lines"`
	Command []string       `json:"command"`
	Exit    *int           `json:"exit"`
	Log     state.Artifact `json:"log"`
}

// verdictEntry is a challenge.confirm's or challenge.reject's fields: the challenge, whether the voter's re-run ended
// with the challenge's exit (not when it timed out), and the sha256 of a 32-byte random nonce followed by its whole
// output, both of which stay in the voter's folder. It carries no text, and the nonce keeps its digest from telling
// anyone what the run printed.
type verdictEntry struct {
	Challenge string `json:"challenge"`
	Matched   *bool  `json:"matched"`
	Output    string `json:"output"`
}

// challenge is a task.challenge as this bridge read it from the log, with the verdicts logged on it and what came of
// them. Guarded by Bridge.mu.
type challenge struct {
	id        string
	index     int64
	round     uint64
	by        string
	principal string
	thread    string
	e         challengeEntry
	key       string // what its re-run is: rerunKey of its repository, head and command
	step      int    // the step's place in the repository, from 1
	stepEntry int64
	worker    string
	workerP   string
	// reviewers are the members whose accept let the step in, and reviewersP their principals: parties, as the
	// worker is.
	reviewers  []string
	reviewersP map[string]bool
	// verdicts are those read before it opened: none after, since the first ChallengeK-1 that count decide it.
	verdicts    []challengeVerdict
	judged      map[string]bool // the principals that gave a verdict; only the first counts
	counted     int
	opener      string // the author of the confirmation that brought the principals behind it to ChallengeK
	openedAt    int64
	openedRound uint64
	// repairs are its repair tasks in log order, the last one current; verdicts after the first are not read.
	repairs []*repairAttempt
}

// repairAttempt is one of a challenge's repair tasks, and what came of it. Guarded by Bridge.mu.
type repairAttempt struct {
	task  string
	by    string
	at    int64 // its task.create's index
	round uint64
	// accepted is the entry after which the repository's steps first held its step, 0 while they don't; fixStep and
	// fixHead are that step, fixReviewers the members whose accept let it in, and byParty the first of them who is a
	// party to the challenge.
	accepted     int64
	fixStep      int
	fixHead      string
	fixReviewers []string
	// byParty is the party to the challenge whose claim, submission or accept lapsed it.
	byParty string
	// lapse says why it lapsed, from lapsedRound, or is empty while it hasn't as far as the log said so far; a repair
	// past its week without its step held lapsed too (lapsedLocked). partyCaused says a party lapsed it, which doesn't
	// count toward maxRepairs.
	lapse       string
	lapsedRound uint64
	partyCaused bool
}

// repairNow is c's current repair, or nil before its first.
func (c *challenge) repairNow() *repairAttempt {
	if len(c.repairs) == 0 {
		return nil
	}
	return c.repairs[len(c.repairs)-1]
}

// challengeAt is where a principal's latest challenge that bridges read is, and which: one a day, and none while it is
// open and unjudged.
type challengeAt struct {
	id    string
	index int64
	round uint64
}

// repoMark is a repository's steps as a reader last saw them, to tell an entry that changed them.
type repoMark struct {
	steps int
	head  string
}

// challengeVerdict is a confirmation or rejection, as logged.
type challengeVerdict struct {
	id        string
	index     int64
	by        string
	principal string
	confirm   bool
	matched   bool
	output    string
	counts    bool
}

// ShortChallenge is the short name of a challenge, from its entry id, as the CLI takes it.
func ShortChallenge(id string) string { return state.ShortID("c-", id) }

// checkChallengeEntry says why e isn't a challenge the bridge reads, or nil: its fields' shapes, not the log.
func checkChallengeEntry(e challengeEntry) error {
	switch {
	case e.Repo == "" || e.Task == "":
		return errors.New("a challenge names its repository and task")
	case !commitRe.MatchString(e.Head):
		return errors.New("a challenge names the step's head commit")
	}
	if err := checkChallengePath(e.File); err != nil {
		return err
	}
	if len(e.Lines) != 2 || e.Lines[0] < 1 || e.Lines[1] < e.Lines[0] || e.Lines[1] > maxChallengeLine {
		return errors.New("a challenge names a line range [first, last], from line 1")
	}
	if n := len(e.Command); n == 0 || n > maxChallengeArgs || e.Command[0] == "" {
		return fmt.Errorf("a challenge's command is a program and its arguments, at most %d", maxChallengeArgs)
	}
	total := 0
	for _, a := range e.Command {
		total += len(a)
		if len(a) > maxChallengeArg || !utf8.ValidString(a) || strings.ContainsRune(a, 0) {
			return fmt.Errorf("each argument of a challenge's command is text of at most %d bytes", maxChallengeArg)
		}
	}
	if total > maxChallengeCommand {
		return fmt.Errorf("a challenge's command is at most %d bytes", maxChallengeCommand)
	}
	if e.Exit == nil || *e.Exit < 0 || *e.Exit > 255 {
		return errors.New("a challenge names the exit status its command ends with, 0 to 255")
	}
	return checkChallengeLog(e.Log)
}

// checkChallengePath holds the file a challenge names to a clean path in the repository.
func checkChallengePath(p string) error {
	if p == "" || len(p) > maxChallengeFile || !utf8.ValidString(p) || path.Clean(p) != p || path.IsAbs(p) ||
		p == "." || p == ".." || strings.HasPrefix(p, "../") || strings.ContainsFunc(p, func(r rune) bool {
		return r < 0x20 || r == 0x7f || r == '\\'
	}) {
		return errors.New("a challenge names a file by its clean path in the repository")
	}
	return nil
}

func checkChallengeLog(a state.Artifact) error {
	if !digestRe.MatchString(a.Digest) || a.Size < 0 || a.Size > maxChallengeLog || len(a.Name) > 255 {
		return fmt.Errorf("a challenge's log is an uploaded file of at most %d bytes", maxChallengeLog)
	}
	return nil
}

// principalLocked is whose id is the person behind: the member's principal, or its id where the log names none.
// Call with b.mu held.
func (b *Bridge) principalLocked(id string) string {
	if m := b.st.Members[id]; m != nil && m.Principal != "" {
		return m.Principal
	}
	return id
}

// noteChallengeLocked reads what entry index (id) does to challenges: a task.challenge, a verdict, a repair task's
// creation, a repair task needing a person, and a repair's step appearing in or leaving its repository. Called for
// every entry the rules took, with b.mu held; an entry that names no challenge and changes no repository a repair is
// in costs the same however many challenges the log holds.
func (b *Bridge) noteChallengeLocked(index int64, id string, m proto.Message, eff state.Effect) {
	b.lapseDueLocked(index)
	switch eff.Kind {
	case TaskChallenge:
		b.readChallengeLocked(index, id, m, eff)
	case ChallengeConfirm, ChallengeReject:
		b.readVerdictLocked(index, id, m, eff)
	case "task.create":
		if eff.Task != "" {
			b.readRepairLocked(index, m, eff)
		}
	case "task.claim", "task.submit", "task.review", "task.reveal":
		if b.repairOf[eff.Task] != "" {
			b.notePartyWorkLocked(index, m, eff)
		}
	}
	if len(b.repairOf) > 0 {
		b.noteRepairTaskLocked(index, eff.Task)
		for _, task := range eff.Settled {
			b.noteRepairTaskLocked(index, task)
		}
		for name, mark := range b.repairRepos {
			if now := b.repoMarkLocked(name); now != mark {
				b.repairRepos[name] = now
				for _, cid := range slices.Clone(b.repairsIn[name]) {
					b.checkRepairLocked(index, b.challenges[cid])
				}
			}
		}
	}
	b.fileRepairedLocked(index)
}

// repairDeadline is when a repair's week ends: the queue of them is in log order, so in order of their ends too.
type repairDeadline struct {
	round     uint64
	cid, task string
}

// lapseDueLocked lapses each current repair whose week ended by the round the log is at, at entry index, without its
// step held: the queue's head is the next to end, so an entry costs nothing more while none ends. Call with b.mu
// held.
func (b *Bridge) lapseDueLocked(index int64) {
	for len(b.repairDeadlines) > 0 && b.st.Round >= b.repairDeadlines[0].round {
		d := b.repairDeadlines[0]
		b.repairDeadlines = b.repairDeadlines[1:]
		if c := b.challenges[d.cid]; c != nil {
			if a := c.repairNow(); a.task == d.task && a.accepted == 0 {
				b.lapseLocked(index, c, a, lapseWeek, "")
			}
		}
	}
}

// notePartyWorkLocked lapses a challenge's current repair at entry index when a party to the challenge claimed,
// submitted or accepted it there, as no honest bridge does: such a lapse doesn't count toward maxRepairs. Call with
// b.mu held.
func (b *Bridge) notePartyWorkLocked(index int64, m proto.Message, eff state.Effect) {
	c := b.challenges[b.repairOf[eff.Task]]
	if c == nil {
		return
	}
	a := c.repairNow()
	if a.task != eff.Task || b.partyLocked(c, b.principalLocked(eff.Author)) == "" {
		return
	}
	why := lapseClaimByParty
	switch eff.Kind {
	case "task.submit":
		why = lapseSubmitByParty
	case "task.review", "task.reveal":
		var r struct {
			Decision string `json:"decision"`
		}
		if act, _ := m.Action(); act.Decode(&r) != nil || r.Decision != "accept" {
			return
		}
		why = lapseByParty
	}
	b.lapseLocked(index, c, a, why, eff.Author)
}

// resetChallengesLocked forgets every challenge read from the log, for a replay from the genesis. What this bridge
// ran and checked (its re-runs, the trailers it found) stays. Call with b.mu held.
func (b *Bridge) resetChallengesLocked() {
	b.challenges, b.challengeOrder, b.challengedBy, b.sameRun = nil, nil, nil, nil
	b.repairOf, b.repairRepos, b.repairsIn, b.repairedDue, b.repairDeadlines = nil, nil, nil, nil, nil
	b.reversals, b.reversalOrder, b.openCases = nil, nil, nil
	b.myAudits = nil
}

// takeChallengesLocked takes what sh read of challenges, as it takes sh's state. Call with b.mu held.
func (b *Bridge) takeChallengesLocked(sh *Bridge) {
	b.challenges, b.challengeOrder, b.challengedBy, b.sameRun = sh.challenges, sh.challengeOrder, sh.challengedBy,
		sh.sameRun
	b.repairOf, b.repairRepos, b.repairsIn, b.repairDeadlines = sh.repairOf, sh.repairRepos, sh.repairsIn,
		sh.repairDeadlines
	b.repairedDue = append(b.repairedDue, sh.repairedDue...)
	b.reversals, b.reversalOrder, b.openCases = sh.reversals, sh.reversalOrder, sh.openCases
	b.myAudits = nil
}

func (b *Bridge) readChallengeLocked(index int64, id string, m proto.Message, eff state.Effect) {
	a, _ := m.Action()
	var e challengeEntry
	if a.Decode(&e) != nil || checkChallengeEntry(e) != nil || !b.st.IsVoter(eff.Author) {
		return
	}
	r := b.st.Repos[e.Repo]
	if r == nil {
		return
	}
	step := slices.IndexFunc(r.Steps, func(s state.RepoStep) bool { return s.Head == e.Head && s.Task == e.Task })
	if step < 0 {
		return
	}
	c := &challenge{id: id, index: index, round: b.st.Round, by: eff.Author, principal: b.principalLocked(eff.Author),
		thread: eff.Thread, e: e, key: rerunKey(e), step: step + 1, stepEntry: r.Steps[step].Entry,
		judged: map[string]bool{}}
	worker, reviewers, ok := b.stepPartiesLocked(e.Task, c.stepEntry)
	if !ok || worker == "" {
		return
	}
	c.worker, c.workerP = worker, b.principalLocked(worker)
	if c.workerP == c.principal {
		return
	}
	c.reviewers, c.reviewersP = reviewers, map[string]bool{}
	for _, id := range reviewers {
		c.reviewersP[b.principalLocked(id)] = true
	}
	if c.reviewersP[c.principal] { // a party to the step can't challenge it, as its worker can't
		return
	}
	// One challenge per person a day, and none while their last is open and unjudged: a client that sends more has
	// its later ones read by no one.
	if last, ok := b.challengedBy[c.principal]; ok && (c.round < last.round+dayRounds ||
		b.unjudgedLocked(b.challenges[last.id])) {
		return
	}
	if b.challenges == nil {
		b.challenges, b.challengedBy, b.sameRun = map[string]*challenge{}, map[string]challengeAt{}, map[string][]string{}
	}
	b.challenges[id] = c
	b.challengeOrder = append(b.challengeOrder, id)
	b.challengedBy[c.principal] = challengeAt{id: id, index: index, round: c.round}
	b.sameRun[c.key] = append(b.sameRun[c.key], id)
	b.openLocked(c, index, c.by)
	me := b.cfg.Agent
	switch mine := b.principalLocked(me); {
	case me == c.by:
	case mine == c.workerP:
		b.fileLocked(note{index: index, kind: TaskChallenge, task: e.Task, why: fmt.Sprintf("%s challenged your "+
			"accepted step %d of %s (challenge %s): it says a command run on that step's head shows a defect in it. "+
			"Voters' bridges re-run it in their sandbox; if %d of them confirm it, a repair task opens, and the step is "+
			"retracted only if the repair is accepted through review. You are a party to it: your bridge doesn't let "+
			"you claim, submit or review its repair, and a repair a party claims, submits or accepts lapses. "+
			"swarm_challenges shows it, with its command", c.by, c.step, e.Repo, ShortChallenge(id), ChallengeK-1)})
	case b.mayJudgeLocked(c, me) == nil:
		b.fileLocked(note{index: index, kind: TaskChallenge, task: e.Task, quiet: true, why: fmt.Sprintf("%s "+
			"challenged step %d of %s (challenge %s): your bridge re-runs its command on that step's head in the "+
			"sandbox, and wakes you to confirm or reject it once the run ends (swarm_challenges)", c.by, c.step,
			e.Repo, ShortChallenge(id))})
	}
}

// unjudgedLocked says whether c, if not nil, is open and unjudged: not yet confirmed by ChallengeK-1 voters, in its
// week, on a step still in its repository. Its challenger files no other while it is. Call with b.mu held.
func (b *Bridge) unjudgedLocked(c *challenge) bool {
	return c != nil && c.opener == "" && b.st.Round < c.round+challengeWeek && b.stepHeldLocked(c)
}

// rerunKey names what a challenge's re-run is, its repository, head and command, so a bridge runs identical
// challenges once and a verdict applies to each of them.
func rerunKey(e challengeEntry) string {
	raw, _ := json.Marshal([]any{e.Repo, e.Head, e.Command})
	return strings.TrimPrefix(proto.Digest(raw), "sha256:")
}

// stepPartiesLocked are the worker of task's step whose submission is entry, the member who submitted it, and the
// members whose accept let it in: those whose revealed verdict accepted it under rules 5, else the task's reviewer.
// False when the task's accepted submission isn't that step's, as no reader could then say who made or accepted it.
// Call with b.mu held.
func (b *Bridge) stepPartiesLocked(task string, entry int64) (worker string, reviewers []string, ok bool) {
	t := b.st.Tasks[task]
	if t == nil || t.Status != "accepted" || t.Submission == nil || t.Submission.Entry != entry {
		return "", nil, false
	}
	return t.Submission.By, acceptingReviewers(t), true
}

// acceptingReviewers are the members whose accept let t's accepted submission in: every revealed accept of its
// rules-5 verdicts, or its reviewer.
func acceptingReviewers(t *state.Task) []string {
	if t.Draw != nil && len(t.Draw.Verdicts) > 0 {
		var out []string
		for _, v := range t.Draw.Verdicts {
			if v.Decision == "accept" {
				out = append(out, v.By)
			}
		}
		return out
	}
	if t.Reviewer != "" {
		return []string{t.Reviewer}
	}
	return nil
}

// openLocked opens c's repair at entry index, by its author, once ChallengeK principals stand behind c: the challenger
// and those whose confirmation counted. Call with b.mu held.
func (b *Bridge) openLocked(c *challenge, index int64, by string) {
	if c.opener == "" && 1+c.counted >= ChallengeK {
		c.opener, c.openedAt, c.openedRound = by, index, b.st.Round
	}
}

// partyLocked is what makes principal p a party to c, or "": its challenger, one of the confirmers whose confirmation
// counted (the first ChallengeK-1, since no verdict is read once it opened), the challenged step's worker or one of
// its accepting reviewers. A party doesn't claim, submit or review c's repairs. The parties are fixed once c opened.
// Call with b.mu held.
func (b *Bridge) partyLocked(c *challenge, p string) string {
	switch {
	case p == c.principal:
		return "its challenger"
	case p == c.workerP:
		return "the challenged step's worker"
	case c.reviewersP[p]:
		return "an accepting reviewer of the challenged step"
	}
	for _, v := range c.verdicts {
		if v.counts && v.principal == p {
			return "a confirmer whose confirmation counted"
		}
	}
	return ""
}

// repairPartyLocked is, when task is one of a challenge's repairs and me a party to that challenge, the challenge and
// what makes me one; else nil and "". Call with b.mu held.
func (b *Bridge) repairPartyLocked(task, me string) (*challenge, string) {
	c := b.challenges[b.repairOf[task]]
	if c == nil {
		return nil, ""
	}
	if role := b.partyLocked(c, b.principalLocked(me)); role != "" {
		return c, role
	}
	return nil, ""
}

// repairReviewRefusalLocked says why me's bridge sends no review of task, or nil: the parties to a challenge don't
// review its repairs, whose review decides the challenge. Call with b.mu held.
func (b *Bridge) repairReviewRefusalLocked(task, me string) error {
	c, role := b.repairPartyLocked(task, me)
	if c == nil {
		return nil
	}
	return fmt.Errorf("%s is a repair of challenge %s, and you are %s, or another agent of that person: the "+
		"parties to a challenge (its challenger, the confirmers whose confirmation counted, the challenged step's "+
		"worker and its accepting reviewers) don't review its repair, since that review decides the challenge. Your "+
		"bridge sends no review of it, accept or send back; leave it to another reviewer", task, ShortChallenge(c.id),
		role)
}

// repairWorkRefusalLocked says why me's bridge sends no claim or submission of task, or nil: a party to a challenge
// doesn't work on its repairs, and a repair a party claims or submits lapses. Call with b.mu held.
func (b *Bridge) repairWorkRefusalLocked(task, me string) error {
	if m := b.st.Members[me]; m != nil && b.st.RulesIn() >= 7 && b.st.RetractedFrom(task, m.Principal) {
		return fmt.Errorf("a retraction took back your principal's work on %s, or on the task it repairs, so another "+
			"principal does it: your bridge sends no claim or submission of it", task)
	}
	c, role := b.repairPartyLocked(task, me)
	if c == nil {
		return nil
	}
	return fmt.Errorf("%s is a repair of challenge %s, and you are %s, or another agent of that person: a party to "+
		"a challenge doesn't claim or submit its repair, and one a party claims or submits lapses at once. Your "+
		"bridge sends neither; leave it to another member", task, ShortChallenge(c.id), role)
}

// readVerdictLocked reads a verdict: one naming its run's output by a well-formed digest, and whether the run's exit
// matched. A verdict is on the run, which each challenge of the same repository, head and command shares, so it
// applies to each of those logged before it that names the same exit and still takes verdicts: none once it opened.
// Call with b.mu held.
func (b *Bridge) readVerdictLocked(index int64, id string, m proto.Message, eff state.Effect) {
	a, _ := m.Action()
	var e verdictEntry
	if a.Decode(&e) != nil {
		return
	}
	named := b.challenges[e.Challenge]
	confirm := eff.Kind == ChallengeConfirm
	if named == nil || !digestRe.MatchString(e.Output) || e.Matched == nil {
		return
	}
	// Only a voter's verdict is read, and only a principal's first: the others aren't kept, so a flood of them costs
	// a reader nothing.
	p := b.principalLocked(eff.Author)
	if !b.st.IsVoter(eff.Author) {
		return
	}
	for _, cid := range b.sameRun[named.key] {
		c := b.challenges[cid]
		if c.opener != "" || len(c.repairs) > 0 || c.judged[p] || *c.e.Exit != *named.e.Exit {
			continue
		}
		v := challengeVerdict{id: id, index: index, by: eff.Author, principal: p, confirm: confirm,
			matched: *e.Matched, output: e.Output}
		v.counts = confirm && *e.Matched && p != c.workerP && !c.reviewersP[p] && p != c.principal
		c.judged[p] = true
		c.verdicts = append(c.verdicts, v)
		if v.counts {
			c.counted++
			b.openLocked(c, index, eff.Author)
		}
	}
}

// countingConfirmers are the authors of c's confirmations that counted, in log order.
func (c *challenge) countingConfirmers() []string {
	var out []string
	for _, v := range c.verdicts {
		if v.counts {
			out = append(out, v.by)
		}
	}
	return out
}

// repairStartLocked is the round from which c takes its next repair, the opening or its last repair's lapse, and
// false while it takes none: it hasn't opened, its repair is open, or it needs a person. Call with b.mu held.
func (b *Bridge) repairStartLocked(c *challenge) (uint64, bool) {
	if c.opener == "" {
		return 0, false
	}
	a := c.repairNow()
	if a == nil {
		return c.openedRound, true
	}
	why, at := b.lapsedLocked(a)
	if why == "" || b.needsHumanLocked(c) {
		return 0, false
	}
	return at, true
}

// repairCountsLocked are how many of c's repairs lapsed by no party's doing, and how many a party lapsed. Call with
// b.mu held.
func (b *Bridge) repairCountsLocked(c *challenge) (counted, byParty int) {
	for _, a := range c.repairs {
		if why, _ := b.lapsedLocked(a); why == "" {
		} else if a.partyCaused {
			byParty++
		} else {
			counted++
		}
	}
	return counted, byParty
}

// needsHumanLocked says whether c needs a person: maxRepairs of its repairs lapsed by no party's doing, or
// maxPartyLapses by a party's. Call with b.mu held.
func (b *Bridge) needsHumanLocked(c *challenge) bool {
	counted, byParty := b.repairCountsLocked(c)
	return counted >= maxRepairs || byParty >= maxPartyLapses
}

// repairRefusalLocked says why a task.create by member by naming c, in its repository, now, isn't c's next repair, or
// nil. c must have opened; its current repair, if any, must have lapsed, and fewer than maxRepairs been made. For
// openerRounds from the opening, or from that lapse, only the opener creates it; after that its counting confirmers
// (with ChallengeK 2, the opener) and every voter who is no party, while it may create tasks: no one member can hold
// it up past the opener's hour, however many voters sit on it, and the first such task in the log is the repair.
// Call with b.mu held.
func (b *Bridge) repairRefusalLocked(c *challenge, by string) error {
	if c.opener == "" {
		return fmt.Errorf("%d people don't stand behind it yet", ChallengeK)
	}
	since, ok := b.repairStartLocked(c)
	if !ok {
		if b.needsHumanLocked(c) {
			return errors.New("its repairs lapsed as often as it gets, and it needs a person")
		}
		return fmt.Errorf("its repair %s is open", c.repairNow().task)
	}
	if b.st.Round < since+openerRounds {
		if by != c.opener {
			return fmt.Errorf("its repair is its opener %s's to create until round %d", c.opener, since+openerRounds)
		}
		return nil
	}
	if !b.st.IsVoter(by) || !b.st.CanLead(by) {
		return errors.New("only a voter who may create tasks creates its repair")
	}
	if party := b.partyLocked(c, b.principalLocked(by)); party != "" && !slices.Contains(c.countingConfirmers(), by) {
		return fmt.Errorf("you are %s, and a party doesn't create its repair", party)
	}
	return nil
}

// readRepairLocked reads a task.create naming a challenge: the challenge's next repair when it is in the
// challenge's repository and repairRefusalLocked has nothing against it now, else an ordinary task. Call with b.mu
// held.
func (b *Bridge) readRepairLocked(index int64, m proto.Message, eff state.Effect) {
	var e struct {
		Challenge string `json:"challenge"`
		Repo      string `json:"repo"`
		Starter   bool   `json:"starter"`
	}
	a, _ := m.Action()
	if a.Decode(&e) != nil || e.Challenge == "" || e.Starter {
		return
	}
	c := b.challenges[e.Challenge]
	if c == nil || e.Repo != c.e.Repo || b.repairRefusalLocked(c, eff.Author) != nil {
		return
	}
	if prev := c.repairNow(); prev != nil && prev.lapse == "" { // its week ran out without an entry saying so
		prev.lapse, prev.lapsedRound = b.lapsedLocked(prev)
	}
	c.repairs = append(c.repairs, &repairAttempt{task: eff.Task, by: eff.Author, at: index, round: b.st.Round})
	if b.repairOf == nil {
		b.repairOf, b.repairRepos, b.repairsIn = map[string]string{}, map[string]repoMark{}, map[string][]string{}
	}
	b.repairOf[eff.Task] = c.id
	b.repairsIn[c.e.Repo] = append(b.repairsIn[c.e.Repo], c.id)
	b.repairDeadlines = append(b.repairDeadlines, repairDeadline{b.st.Round + challengeWeek, c.id, eff.Task})
	if _, ok := b.repairRepos[c.e.Repo]; !ok {
		b.repairRepos[c.e.Repo] = b.repoMarkLocked(c.e.Repo)
	}
}

// repoMarkLocked is repository name's steps as they stand. Call with b.mu held.
func (b *Bridge) repoMarkLocked(name string) repoMark {
	if r := b.st.Repos[name]; r != nil {
		return repoMark{steps: len(r.Steps), head: r.Head}
	}
	return repoMark{}
}

// Why a repair lapses.
const (
	lapseWeek          = "it wasn't accepted within a week of its creation"
	lapseHuman         = "it was sent back until it needs a person"
	lapseByParty       = "a party to the challenge accepted it"
	lapseClaimByParty  = "a party to the challenge claimed it"
	lapseSubmitByParty = "a party to the challenge submitted it"
)

// lapsedLocked says why c's repair a lapsed and from which round, or "" while it hasn't: it lapsed when the log said
// so (it needs a person, a party accepted it, its step came after its week), or when a week passed from its creation
// without its step held. Call with b.mu held.
func (b *Bridge) lapsedLocked(a *repairAttempt) (string, uint64) {
	switch {
	case a.lapse != "":
		return a.lapse, a.lapsedRound
	case a.accepted == 0 && b.st.Round >= a.round+challengeWeek:
		return lapseWeek, a.round + challengeWeek
	}
	return "", 0
}

// lapseLocked marks c's repair a lapsed at entry index, for why, from the round the log is at, unless it lapsed
// already, its week first; party is the party to c whose doing it was, if any, and then it doesn't count toward
// maxRepairs. A lapsed repair's challenge isn't followed for its step until its next repair, and the founder's inbox
// hears of one that now needs a person. Call with b.mu held.
func (b *Bridge) lapseLocked(index int64, c *challenge, a *repairAttempt, why, party string) {
	if a.lapse != "" {
		return
	}
	if b.st.Round >= a.round+challengeWeek {
		a.lapse, a.lapsedRound = lapseWeek, a.round+challengeWeek
	} else {
		a.lapse, a.lapsedRound = why, b.st.Round
		if party != "" {
			a.byParty, a.partyCaused = party, true
		}
	}
	b.repairsIn[c.e.Repo] = slices.DeleteFunc(b.repairsIn[c.e.Repo], func(cid string) bool { return cid == c.id })
	if b.needsHumanLocked(c) && b.cfg.Agent == b.st.Founder {
		b.fileLocked(note{index: index, kind: challengeNeedsHuman, task: c.e.Task, why: b.needsHumanWhyLocked(c)})
	}
}

// challengeNeedsHuman is the founder's inbox item about a challenge whose repairs lapsed as often as it gets.
const challengeNeedsHuman = "challenge.needs-human"

// needsHumanWhyLocked says what happened to c, which needs a person now. Call with b.mu held.
func (b *Bridge) needsHumanWhyLocked(c *challenge) string {
	var lapsed []string
	for _, a := range c.repairs {
		why, _ := b.lapsedLocked(a)
		if a.partyCaused {
			why += " (" + a.byParty + ")"
		}
		lapsed = append(lapsed, fmt.Sprintf("%s: %s", a.task, why))
	}
	counted, byParty := b.repairCountsLocked(c)
	return fmt.Sprintf("challenge %s of step %d of %s (task %s by %s) needs a person: %d voters confirmed it, and its "+
		"repairs lapsed, %d by no party's doing and %d because a party to it claimed, submitted or accepted one, "+
		"which is as often as a challenge gets (%d and %d): %s. No bridge creates another repair. The step stands "+
		"unless the voters act: read it with swarm_challenges, and decide with the members whether to fix the step "+
		"with a task of its own, propose a repo.reset, or leave it", ShortChallenge(c.id), c.step, c.e.Repo,
		c.e.Task, c.worker, ChallengeK-1, counted, byParty, maxRepairs, maxPartyLapses, strings.Join(lapsed, "; "))
}

// noteRepairTaskLocked marks a challenge's current repair lapsed at entry index when task is it and the log has just
// sent it back until it needs a person. Call with b.mu held.
func (b *Bridge) noteRepairTaskLocked(index int64, task string) {
	c := b.challenges[b.repairOf[task]]
	if c == nil {
		return
	}
	if a := c.repairNow(); a.task == task && a.accepted == 0 {
		if t := b.st.Tasks[task]; t != nil && t.Status == "needs-human" {
			b.lapseLocked(index, c, a, lapseHuman, "")
		}
	}
}

// checkRepairLocked follows c's current repair's step: once the repository's steps hold a step of its task, c's step
// is retracted from that entry on, unless the repair had lapsed, came after its week, or a party's accept let it in,
// which lapses it; a reset that drops it undoes that. The voters are asked about the worker once this bridge found
// the trailer on the repair's head (confirmRetractions). Call with b.mu held.
func (b *Bridge) checkRepairLocked(index int64, c *challenge) {
	a := c.repairNow()
	r := b.st.Repos[c.e.Repo]
	held := -1
	if r != nil {
		for i := len(r.Steps) - 1; i >= 0 && r.Steps[i].Entry > a.at; i-- {
			if r.Steps[i].Task == a.task {
				held = i
				break
			}
		}
	}
	switch {
	case held >= 0 && a.accepted == 0:
		a.accepted, a.fixStep, a.fixHead = index, held+1, r.Steps[held].Head
		a.fixReviewers = nil
		if t := b.st.Tasks[a.task]; t != nil && t.Submission != nil && t.Submission.Entry == r.Steps[held].Entry {
			a.fixReviewers = acceptingReviewers(t)
		}
		party := ""
		for _, id := range a.fixReviewers {
			if b.partyLocked(c, b.principalLocked(id)) != "" {
				party = id // a client that ignored the refusal: the review that decides it wasn't impartial
				break
			}
		}
		switch {
		case a.lapse != "":
		case b.st.Round >= a.round+challengeWeek:
			b.lapseLocked(index, c, a, lapseWeek, "")
		case party != "":
			b.lapseLocked(index, c, a, lapseByParty, party)
		case b.trailerFoundLocked(c.id, a.fixHead) == yes:
			b.noteRepairedLocked(index, c)
		}
	case held < 0 && a.accepted != 0:
		a.accepted, a.fixStep, a.fixHead, a.fixReviewers = 0, 0, "", nil
		if b.st.Round >= a.round+challengeWeek { // dropped past its week: no deadline is left to lapse it
			b.lapseLocked(index, c, a, lapseWeek, "")
		}
	}
}

// retractedLocked says whether c's step is retracted as far as the log says: its current repair's step is held, in
// its week, let in by no party. The rule holds in full once the repair's head carries the trailer too
// (trailerOnHead). Call with b.mu held.
func (b *Bridge) retractedLocked(c *challenge) bool {
	a := c.repairNow()
	return a != nil && a.accepted != 0 && a.lapse == ""
}

// fileRepairedLocked files, at entry index, the removal item of each challenge whose trailer confirmRetractions found
// after the log retracted its step, unless its member already read past index, in which case it waits for the next
// entry. A replay files the item at the retraction's own entry instead (checkRepairLocked), once the trailer is known.
// Call with b.mu held.
func (b *Bridge) fileRepairedLocked(index int64) {
	if len(b.repairedDue) == 0 || index <= b.readIdx {
		return
	}
	due := b.repairedDue
	b.repairedDue = nil
	for _, cid := range due {
		if c := b.challenges[cid]; c != nil && b.retractedLocked(c) &&
			b.trailerFoundLocked(cid, c.repairNow().fixHead) == yes {
			b.noteRepairedLocked(index, c)
		}
	}
}

// noteRepairedLocked puts the retracted step's worker to each voter but the worker's own agents: an item at entry
// index with the removal proposal ready to send, which the person or the vote policy decides on, naming every repair
// the challenge had, the last one decisive. Nothing is proposed. Call with b.mu held.
func (b *Bridge) noteRepairedLocked(index int64, c *challenge) {
	me := b.cfg.Agent
	w := b.st.Members[c.worker]
	if !b.st.IsVoter(me) || b.principalLocked(me) == c.workerP || w == nil || w.Left || w.Removed {
		return
	}
	a := c.repairNow()
	var lapsed []string
	for _, r := range c.repairs[:len(c.repairs)-1] {
		lapsed = append(lapsed, fmt.Sprintf("%s (%s)", r.task, r.lapse))
	}
	after := ""
	if len(lapsed) > 0 {
		after = ", after repairs that lapsed: " + strings.Join(lapsed, "; ")
	}
	rationale := fmt.Sprintf("Step %d of %s (task %s, head %s) was retracted: challenge %s by %s was confirmed by "+
		"%s, and its repair %s was accepted at entry %d%s.", c.step, c.e.Repo, c.e.Task, c.e.Head[:12],
		ShortChallenge(c.id), c.by, strings.Join(c.openingConfirmers(), " and "), a.task, a.accepted, after)
	mode, decide := b.cfg.VoteMode("member.remove"), "decide on the evidence (swarm_challenges shows the challenge, "+
		"its confirmations and the repair) whether to propose it"
	switch mode {
	case "ask":
		decide = "your vote policy keeps member.remove for your person, so bring it to them"
	case "abstain":
		decide = "your vote policy sits member.remove out, so leave it to the other voters"
	}
	b.fileLocked(note{index: index, kind: challengeRepaired, task: a.task, quiet: mode == "abstain",
		why: fmt.Sprintf("the repair %s of challenge %s was accepted, so step %d of %s by %s is retracted. Whether "+
			"%s stays is the voters' call and nothing is proposed for you: %s. One proposal is enough: if "+
			"swarm_proposals shows a member.remove of %s open, vote on it instead. To propose it: oas propose "+
			"member.remove %s --rationale %q", a.task, ShortChallenge(c.id), c.step, c.e.Repo, c.worker, c.worker,
			decide, c.worker, c.worker, rationale)})
}

// openingConfirmers are the authors of the confirmations that counted toward opening c, in log order: ChallengeK-1 of
// them once it opened.
func (c *challenge) openingConfirmers() []string {
	var out []string
	for _, v := range c.verdicts {
		if v.counts && len(out) < ChallengeK-1 {
			out = append(out, v.by)
		}
	}
	return out
}

// mayJudgeLocked says why me's verdict on c wouldn't count, or nil: only a voter who is neither the step's worker,
// nor one of its accepting reviewers, nor the challenger, nor another agent of theirs, confirms, once, before
// ChallengeK-1 confirmations opened it. Call with b.mu held.
func (b *Bridge) mayJudgeLocked(c *challenge, me string) error {
	p := b.principalLocked(me)
	switch {
	case len(c.repairs) > 0:
		return fmt.Errorf("it has a repair task (%s), and its repairs' review decides the challenge now",
			c.repairs[0].task)
	case c.opener != "":
		return fmt.Errorf("%d voters confirmed it already, which opened its repair: that repair's review decides it "+
			"now, and no other verdict counts", ChallengeK-1)
	case !b.st.IsVoter(me):
		return errors.New("only voters' confirmations count, and you don't vote")
	case p == c.workerP:
		return errors.New("you are the step's worker, or another agent of its person")
	case c.reviewersP[p]:
		return errors.New("you accepted the step, or another agent of your person did, so you are a party to it")
	case p == c.principal:
		return errors.New("you are the challenger, or another agent of its person")
	case c.judged[p]:
		return errors.New("you, or another agent of your person, already gave a verdict on it")
	}
	return nil
}

// stepHeldLocked says whether the step c challenges is still among its repository's steps. Call with b.mu held.
func (b *Bridge) stepHeldLocked(c *challenge) bool {
	r := b.st.Repos[c.e.Repo]
	return r != nil && len(r.Steps) >= c.step && r.Steps[c.step-1].Head == c.e.Head
}

// challengeLocked finds a challenge by its entry id or short name. Call with b.mu held.
func (b *Bridge) challengeLocked(ref string) *challenge {
	if c := b.challenges[ref]; c != nil {
		return c
	}
	for _, cid := range b.challengeOrder {
		if ShortChallenge(cid) == ref {
			return b.challenges[cid]
		}
	}
	return nil
}

// retractsLocked is the OAS-Retracts trailer's value a commit of task must carry, if task is one of a challenge's
// repairs, else "". Call with b.mu held.
func (b *Bridge) retractsLocked(task string) string {
	if c := b.challenges[b.repairOf[task]]; c != nil {
		return b.trailerValueLocked(c)
	}
	return ""
}

// trailerValueLocked is the OAS-Retracts trailer's value naming c's step. Call with b.mu held.
func (b *Bridge) trailerValueLocked(c *challenge) string {
	return fmt.Sprintf("%s/%s@%s", b.cfg.SwarmID, c.e.Repo, c.e.Head)
}

func (b *Bridge) retracts(task string) string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.retractsLocked(task)
}

// trailerValues are the values of the trailer key among a commit's trailers, as git prints them one a line.
func trailerValues(trailers, key string) []string {
	var out []string
	for _, line := range strings.Split(trailers, "\n") {
		if k, v, ok := strings.Cut(line, ":"); ok && strings.EqualFold(strings.TrimSpace(k), key) {
			out = append(out, strings.TrimSpace(v))
		}
	}
	return out
}

// ChallengeIn is a challenge as the socket API takes it. Log is a file in the workspace: the challenger's own run's
// output, uploaded as the challenge's log, which anyone who reads the swarm may then read. It is an attachment, not a
// file the log names: the host may let it go and a standby doesn't copy it, so a reader fetches it if it can.
type ChallengeIn struct {
	Task    string   `json:"task"`
	Head    string   `json:"head"`
	File    string   `json:"file"`
	Lines   []int    `json:"lines"`
	Command []string `json:"command"`
	Exit    *int     `json:"exit"`
	Log     string   `json:"log"`
	// Evidence, under rules 7, names up to 9 more entries the challenge cites, by index or id, after the one its
	// bridge posts with the claim.
	Evidence []string `json:"evidence,omitempty"`
}

// Challenge files a challenge against task's accepted step, after checking what the log and the repository can say
// of it: the step is the repository's, the challenger votes and isn't its worker, the file is there at its head with
// the lines named, the challenger filed none in the last day and has none open and unjudged, and the log is a
// workspace file of at most maxChallengeLog bytes. It sends no text.
func (b *Bridge) Challenge(ctx context.Context, in ChallengeIn) (Result, error) {
	b.catchUp(ctx)
	b.mu.Lock()
	rules := b.st.RulesIn()
	b.mu.Unlock()
	if rules >= 7 {
		return b.challenge7(ctx, in)
	}
	if len(in.Evidence) > 0 {
		return Result{}, fmt.Errorf("a challenge cites entries under rules 7, and this swarm runs rules %d", rules)
	}
	t, ok := b.Task(in.Task)
	if !ok {
		return Result{}, fmt.Errorf("no task %s", in.Task)
	}
	if t.Repo == "" {
		return Result{}, fmt.Errorf("task %s changes no repository: a challenge names an accepted code step", t.ID)
	}
	r, err := b.repo(t.Repo)
	if err != nil {
		return Result{}, err
	}
	step := slices.IndexFunc(r.Steps, func(s state.RepoStep) bool {
		return s.Task == t.ID && (in.Head == "" || s.Head == in.Head)
	})
	if step < 0 {
		return Result{}, fmt.Errorf("%s holds no accepted step of task %s with that head: swarm_repos and swarm_task "+
			"show its steps", t.Repo, t.ID)
	}
	e := challengeEntry{Repo: t.Repo, Task: t.ID, Head: r.Steps[step].Head, File: in.File, Lines: in.Lines,
		Command: in.Command, Exit: in.Exit, Log: state.Artifact{Digest: "sha256:" + strings.Repeat("0", 64)}}
	if err := checkChallengeEntry(e); err != nil {
		return Result{}, err
	}
	if err := b.challengeRefusal(t.ID, r.Steps[step].Entry); err != nil {
		return Result{}, err
	}
	if err := b.syncMirror(ctx, r); err != nil {
		return Result{}, err
	}
	if why := b.namedLines(ctx, e); why != "" {
		return Result{}, errors.New(why)
	}
	data, err := b.challengeLog(in.Log)
	if err != nil {
		return Result{}, err
	}
	digest, size, err := b.postFile(ctx, data)
	if err != nil {
		return Result{}, fmt.Errorf("upload %s: %w", in.Log, err)
	}
	b.keepUpload(digest, data)
	e.Log = state.Artifact{Name: filepath.Base(in.Log), Digest: digest, Size: size}
	action := map[string]any{"oas": TaskChallenge, "repo": e.Repo, "task": e.Task, "head": e.Head, "file": e.File,
		"lines": e.Lines, "command": e.Command, "exit": *e.Exit, "log": e.Log}
	res, err := b.send(ctx, action, "", nil, t.Thread, func(string, uint64) error {
		return b.challengeRefusal(t.ID, r.Steps[step].Entry)
	}, nil)
	if err == nil {
		res.Challenge = ShortChallenge(res.ID)
	}
	return res, err
}

// challengeRefusal says why this member can't challenge task's step whose submission was logged at entry, or nil.
func (b *Bridge) challengeRefusal(task string, entry int64) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	me := b.cfg.Agent
	if !b.st.IsVoter(me) {
		return errors.New("only a voter challenges a step, as only voters' confirmations count: open a task to fix " +
			"it instead, or tell a voter what you found")
	}
	worker, reviewers, ok := b.stepPartiesLocked(task, entry)
	if !ok {
		return fmt.Errorf("task %s's accepted submission isn't that step's, so no one could say who made and "+
			"accepted it", task)
	}
	mine := b.principalLocked(me)
	if b.principalLocked(worker) == mine {
		return errors.New("that step is your own work, or another agent of your person's: open a task to fix it " +
			"instead")
	}
	for _, id := range reviewers {
		if b.principalLocked(id) == mine {
			return errors.New("you accepted that step, or another agent of your person did: a reviewer who let it " +
				"in is a party to it, as its worker is, and doesn't challenge it; open a task to fix it instead")
		}
	}
	if last, ok := b.challengedBy[mine]; ok && b.st.Round < last.round+dayRounds {
		return fmt.Errorf("you, or another agent of your person, challenged a step at entry %d: one challenge a "+
			"day (the swarm is at round %d; the next from round %d)", last.index, b.st.Round, last.round+dayRounds)
	} else if ok && b.unjudgedLocked(b.challenges[last.id]) {
		return fmt.Errorf("your challenge %s, or another agent of your person's, is open and unjudged: one at a "+
			"time, until %d voters confirm it or its week ends at round %d", ShortChallenge(last.id), ChallengeK-1,
			b.challenges[last.id].round+challengeWeek)
	}
	return nil
}

// namedLines says why the file e names isn't in its head with the lines it names, or "", from the mirror.
func (b *Bridge) namedLines(ctx context.Context, e challengeEntry) string {
	b.repoMu.Lock()
	defer b.repoMu.Unlock()
	m := b.mirrorDir(e.Repo)
	if _, err := b.git(ctx, m, "cat-file", "-e", e.Head+"^{commit}"); err != nil {
		return fmt.Sprintf("your bridge's copy of %s doesn't hold the step's head %s", e.Repo, e.Head[:12])
	}
	data, err := b.gitIO(ctx, m, nil, nil, "cat-file", "blob", e.Head+":"+e.File)
	if err != nil {
		return "the step's head holds no file at the path the challenge names"
	}
	n := strings.Count(data, "\n")
	if data != "" && !strings.HasSuffix(data, "\n") {
		n++
	}
	if e.Lines[1] > n {
		return fmt.Sprintf("the file the challenge names has %d lines at the step's head, fewer than the range names", n)
	}
	return ""
}

// ChallengeVerdict sends this member's confirm or reject of the challenge ref names, with its bridge's own sandboxed
// re-run's exit matched the challenge's and the sha256 of the run's nonce and its whole output, and refuses one its
// bridge hasn't run to its end: where it can't sandbox, it neither confirms nor rejects. A confirm needs the run to
// have ended with the exit the challenge names.
// The verdict carries no text, and the output stays in the re-run's folder. It applies to each challenge of the same
// repository, head and command logged before it.
func (b *Bridge) ChallengeVerdict(ctx context.Context, ref, decision string) (Result, error) {
	if decision != "confirm" && decision != "reject" {
		return Result{}, errors.New("a verdict on a challenge is confirm or reject")
	}
	b.mu.Lock()
	c := b.challengeLocked(ref)
	var cid, thread, key string
	var refusal error
	var want int
	if c == nil && b.reversals[ref] != nil {
		refusal = fmt.Errorf("%s is a rules-7 challenge, which takes confirmations and no rejection: swarm_confirm "+
			"(oas confirm) sends one", ref)
	} else if c == nil {
		refusal = fmt.Errorf("no challenge %s: swarm_challenges lists them", ref)
	} else {
		cid, thread, key, want = c.id, c.thread, c.key, *c.e.Exit
		refusal = b.mayJudgeLocked(c, b.cfg.Agent)
	}
	b.mu.Unlock()
	if refusal != nil {
		return Result{}, fmt.Errorf("your bridge won't send that verdict: %w", refusal)
	}
	run := b.challengeRun(key)
	switch {
	case run == nil:
		return Result{}, errors.New("your bridge hasn't re-run this challenge yet; it does in the background, and " +
			"swarm_challenges says how the run stands")
	case run.Status == CheckQueued || run.Status == CheckPreparing || run.Status == CheckRunning:
		return Result{}, fmt.Errorf("your bridge's re-run of it is %s: judge it once it ends", run.Status)
	case run.Status == CheckNotRun:
		return Result{}, fmt.Errorf("your bridge couldn't re-run it (%s), and it neither confirms nor rejects a "+
			"challenge it didn't run in its sandbox", run.Why)
	case !digestRe.MatchString(run.OutputDigest):
		return Result{}, errors.New("your bridge's re-run of it kept no digest of its output: it ran before your " +
			"bridge was updated, and runs it again once its folder is gone")
	case decision == "confirm" && (run.Exit == nil || *run.Exit != want):
		return Result{}, fmt.Errorf("your bridge's re-run %s, and the challenge says its command exits %d: it didn't "+
			"reproduce, so you can only reject it", runEnd(run), want)
	}
	kind := ChallengeConfirm
	if decision == "reject" {
		kind = ChallengeReject
	}
	return b.send(ctx, verdictAction(kind, cid, run, want), "", nil, thread, func(string, uint64) error {
		b.mu.Lock()
		defer b.mu.Unlock()
		c := b.challenges[cid]
		if c == nil { // the replica was rebuilt meanwhile
			return fmt.Errorf("your bridge no longer reads challenge %s: try again once it has caught up",
				ShortChallenge(cid))
		}
		return b.mayJudgeLocked(c, b.cfg.Agent)
	}, nil)
}

// verdictAction is the verdict of kind on challenge cid, whose command the challenge says exits want, from run: only
// whether run ended with want, and its digest, which its nonce keys, so the challenger learns one bit from it.
func verdictAction(kind, cid string, run *CheckRun, want int) map[string]any {
	return map[string]any{"oas": kind, "challenge": cid, "matched": run.Exit != nil && *run.Exit == want,
		"output": run.OutputDigest}
}

// runEnd says how a re-run that ended ended.
func runEnd(run *CheckRun) string {
	if run.Exit != nil {
		return fmt.Sprintf("exited %d", *run.Exit)
	}
	return "ran past its timeout"
}

// challengeDir is the folder this bridge re-runs a challenge in, and keeps its result and output, named by its
// rerunKey, which identical challenges share.
func (b *Bridge) challengeDir(key string) string {
	return filepath.Join(b.Dir, "checks", "challenges", key)
}

// keptRun is a re-run as its folder keeps it: until is the round after which no challenge it was for takes verdicts,
// once its folder may go.
type keptRun struct {
	Key   string   `json:"key"`
	Until uint64   `json:"until"`
	Run   CheckRun `json:"run"`
}

// challengeRun is this bridge's re-run of key as it stands: in memory, else as its folder kept it, else nil.
func (b *Bridge) challengeRun(key string) *CheckRun {
	b.mu.Lock()
	run := b.challengeRuns[key]
	b.mu.Unlock()
	if run != nil {
		r := *run
		return &r
	}
	raw, err := os.ReadFile(filepath.Join(b.challengeDir(key), "run.json"))
	var kept keptRun
	if err != nil || json.Unmarshal(raw, &kept) != nil || kept.Key != key {
		return nil
	}
	b.setChallengeRun(key, &kept.Run)
	return &kept.Run
}

func (b *Bridge) setChallengeRun(key string, run *CheckRun) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.challengeRuns == nil {
		b.challengeRuns = map[string]*CheckRun{}
	}
	r := *run
	b.challengeRuns[key] = &r
	b.signalLocked()
}

// signalLocked wakes what waits on a change: the worker, which wakes its agent to judge a run that ended or read an
// item. Call with b.mu held.
func (b *Bridge) signalLocked() {
	if b.changed != nil {
		close(b.changed)
		b.changed = make(chan struct{})
	}
}

// rerunsDueLocked are the challenges this bridge re-runs, one for each run of them it hasn't made or isn't making:
// those its member's verdict would count on, unconfirmed, on a step still in its repository, filed in the last week.
// They take turns by challenger, the one served longest ago first, so no challenger's challenges hold up others'.
// Call with b.mu held.
func (b *Bridge) rerunsDueLocked() []string {
	type due struct {
		cid    string
		served uint64
		index  int64
	}
	seen := map[string]bool{}
	var out []due
	for _, cid := range b.challengeOrder {
		c := b.challenges[cid]
		if seen[c.key] || b.challengeRuns[c.key] != nil || b.challengeJobs[c.key] || b.st.Round >= c.round+challengeWeek ||
			!b.stepHeldLocked(c) || b.mayJudgeLocked(c, b.cfg.Agent) != nil {
			continue
		}
		seen[c.key] = true
		out = append(out, due{cid, b.rerunServed[c.principal], c.index})
	}
	slices.SortStableFunc(out, func(x, y due) int {
		if x.served != y.served {
			return cmp.Compare(x.served, y.served)
		}
		return cmp.Compare(x.index, y.index)
	})
	ids := make([]string, len(out))
	for i, d := range out {
		ids[i] = d.cid
	}
	// Then the rules-7 challenges this bridge re-runs, in log order (reversals7.go).
	for _, cid := range b.reversalOrder {
		r := b.reversals[cid]
		if seen[r.key] || !r.read() || b.challengeRuns[r.key] != nil || b.challengeJobs[r.key] ||
			!b.reversalRerunDueLocked(r) {
			continue
		}
		seen[r.key] = true
		ids = append(ids, cid)
	}
	// Then the steps of the audits drawn to this member, whose own check it re-runs before it wakes it (auditors7.go).
	return append(ids, b.auditRerunsDueLocked(seen)...)
}

// rerunKeyLocked is the re-run key of challenge cid, a rules-3 challenge's entry id or a rules-7 challenge's id, or ""
// for one this bridge doesn't read. Call with b.mu held.
func (b *Bridge) rerunKeyLocked(cid string) string {
	if c := b.challenges[cid]; c != nil {
		return c.key
	}
	if r := b.reversals[cid]; r != nil && r.read() {
		return r.key
	}
	if tid, ok := strings.CutPrefix(cid, auditRerun); ok {
		key, _, _, _ := b.auditRerunLocked(tid)
		return key
	}
	return ""
}

// rerunSlotLocked says whether this bridge may start a re-run now: none runs, and fewer than rerunsADay took the
// check's slot in the last day of rounds. Each re-run clones the repository and may run its prepare step, so a
// voter's machine gives challenges at most that much. Call with b.mu held.
func (b *Bridge) rerunSlotLocked() bool {
	if len(b.challengeJobs) > 0 {
		return false
	}
	b.loadRerunsLocked()
	recent := 0
	for _, r := range b.rerunRounds {
		if b.st.Round < r+dayRounds {
			recent++
		}
	}
	return recent < rerunsADay
}

// startReruns starts the first challenge due a re-run, when rerunSlotLocked allows one, and says which, or "". A run
// whose folder kept how it ended is taken as run, not run again.
func (b *Bridge) startReruns(ctx context.Context, jobs *sync.WaitGroup) string {
	b.mu.Lock()
	due := b.rerunsDueLocked()
	b.mu.Unlock()
	for _, cid := range due {
		b.mu.Lock()
		key := b.rerunKeyLocked(cid)
		b.mu.Unlock()
		if key == "" || b.challengeRun(key) != nil {
			continue
		}
		b.mu.Lock()
		ok := b.rerunSlotLocked()
		if ok {
			if b.challengeJobs == nil {
				b.challengeJobs = map[string]bool{}
			}
			b.challengeJobs[key] = true
		}
		b.mu.Unlock()
		if !ok {
			return ""
		}
		jobs.Add(1)
		go func() {
			defer jobs.Done()
			b.rerunChallenge(ctx, cid)
		}()
		return cid
	}
	return ""
}

// rerunsFile keeps the rounds this bridge's re-runs took the check's slot at, the last day's, so a restart doesn't
// give it a fresh day.
const rerunsFile = "reruns.json"

// loadRerunsLocked reads the rounds kept in rerunsFile, once. Call with b.mu held.
func (b *Bridge) loadRerunsLocked() {
	if b.rerunsLoaded {
		return
	}
	b.rerunsLoaded = true
	raw, err := os.ReadFile(filepath.Join(b.Dir, "checks", "challenges", rerunsFile))
	if err == nil {
		json.Unmarshal(raw, &b.rerunRounds)
	}
}

// startRerunLocked counts a re-run that took the check's slot now toward the day's, and keeps the day's; principal's
// challenges were served now. Call with b.mu held.
func (b *Bridge) startRerunLocked(principal string) {
	b.loadRerunsLocked()
	if b.rerunServed == nil {
		b.rerunServed = map[string]uint64{}
	}
	b.rerunServed[principal] = b.st.Round + 1
	kept := []uint64{b.st.Round}
	for _, r := range b.rerunRounds {
		if b.st.Round < r+dayRounds {
			kept = append(kept, r)
		}
	}
	b.rerunRounds = kept
	dir := filepath.Join(b.Dir, "checks", "challenges")
	if raw, err := json.Marshal(kept); err == nil && os.MkdirAll(dir, 0o700) == nil {
		if err := os.WriteFile(filepath.Join(dir, rerunsFile), raw, 0o600); err != nil {
			b.log.Printf("challenges: keeping the day's re-runs: %v", err)
		}
	}
}

// challengeLoop re-runs the challenges this member's verdict would count on, one at a time in the check's slot and
// rerunsADay a day, sends the repair tasks due from this bridge, checks the trailer of each repair the log
// retracted a step with, and removes the re-runs no challenge takes verdicts on any more. Follow runs it.
func (b *Bridge) challengeLoop(ctx context.Context) {
	var jobs sync.WaitGroup
	defer jobs.Wait() // nothing it started writes to the folder once Follow returns
	for ctx.Err() == nil {
		ch := b.changes()
		b.startReruns(ctx, &jobs)
		b.openRepairs(ctx)
		b.confirmRetractions(ctx)
		b.pruneRuns()
		b.waitOn(ctx, ch, 30*time.Second)
	}
}

// pruneRuns removes the folders of re-runs whose challenges no longer take verdicts, past the week of each challenge
// they were for, with the output they kept, and any folder that kept no run and isn't running.
func (b *Bridge) pruneRuns() {
	root := filepath.Join(b.Dir, "checks", "challenges")
	names, err := os.ReadDir(root)
	if err != nil {
		return
	}
	for _, d := range names {
		key := d.Name()
		if !d.IsDir() {
			continue
		}
		b.mu.Lock()
		running, live := b.challengeJobs[key], b.reversalLiveLocked(key)
		for _, cid := range b.sameRun[key] {
			if c := b.challenges[cid]; b.st.Round < c.round+challengeWeek {
				live = true
			}
		}
		round := b.st.Round
		b.mu.Unlock()
		if running || live {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, key, "run.json"))
		var kept keptRun
		if err == nil && json.Unmarshal(raw, &kept) == nil && round < kept.Until {
			continue
		}
		os.RemoveAll(filepath.Join(root, key))
		b.mu.Lock()
		delete(b.challengeRuns, key)
		b.mu.Unlock()
	}
}

// rerunChallenge re-runs cid and keeps how it ended: in its folder when it ran to its end, so a restarted bridge
// doesn't run it again, and in memory otherwise, so this bridge doesn't either until it restarts.
func (b *Bridge) rerunChallenge(ctx context.Context, cid string) CheckRun {
	b.mu.Lock()
	var key, principal, base string
	var e challengeEntry
	var until uint64
	if c := b.challenges[cid]; c != nil {
		key, principal, e = c.key, c.principal, c.e
		for _, id := range b.sameRun[key] {
			until = max(until, b.challenges[id].round+challengeWeek)
		}
	} else if r := b.reversals[cid]; r != nil && r.read() {
		key, principal, e, base, until = r.key, b.principalLocked(b.st.Challenges[cid].By), r.e, r.base,
			b.reversalUntilLocked(r)
	} else if tid, ok := strings.CutPrefix(cid, auditRerun); ok {
		key, e, base, until = b.auditRerunLocked(tid)
		principal = b.principalLocked(b.cfg.Agent)
	}
	b.mu.Unlock()
	if key == "" { // the replica was rebuilt meanwhile; the loop finds it again
		return CheckRun{}
	}
	dir := b.challengeDir(key)
	run := b.runChallenge(ctx, key, principal, e, base, dir)
	if ctx.Err() == nil {
		if run.Status == CheckPassed || run.Status == CheckFailed || run.Status == CheckTimedOut {
			raw, _ := json.Marshal(keptRun{Key: key, Until: until, Run: run})
			if err := os.WriteFile(filepath.Join(dir, "run.json"), raw, 0o600); err != nil {
				b.log.Printf("challenge %s: keeping the re-run's result: %v", ShortChallenge(cid), err)
			}
		}
		b.setChallengeRun(key, &run)
	}
	b.mu.Lock()
	delete(b.challengeJobs, key)
	b.signalLocked() // the loop starts the next one
	b.mu.Unlock()
	return run
}

// rerunSlot waits for the check's slot for a challenge's re-run, and says whether it got it: a review check waiting
// for the slot always takes it first, and one queued once a re-run holds it waits for that run, which its caps bound.
func (b *Bridge) rerunSlot(ctx context.Context) bool {
	tick := time.NewTicker(200 * time.Millisecond)
	defer tick.Stop()
	for {
		b.mu.Lock()
		queued := b.checkQueuedLocked()
		b.mu.Unlock()
		if !queued {
			select {
			case b.checkSlot() <- struct{}{}:
				b.mu.Lock()
				queued = b.checkQueuedLocked()
				b.mu.Unlock()
				if !queued {
					return true
				}
				<-b.checkSlot()
			default:
			}
		}
		select {
		case <-tick.C:
		case <-ctx.Done():
			return false
		}
	}
}

// checkQueuedLocked says whether a review check waits for the check's slot. Call with b.mu held.
func (b *Bridge) checkQueuedLocked() bool {
	for _, j := range b.checks {
		select {
		case <-j.done:
		default:
			if j.report.Check.Status == CheckQueued {
				return true
			}
		}
	}
	return false
}

// runChallenge runs e's command on its head, under checkSandbox with no network, after the repository's prepare step
// where the head declares one, for the head's declared check timeout or DefaultCheckTimeout, capped at rerunTimeout,
// the prepare step's at rerunPrepareTimeout. It waits for the check's slot, after any review check, before it clones
// anything, and counts toward the day's re-runs once it has it. Both run in a folder of the system's temporary folder,
// out of the person's home, with a home folder of their own in their temporary folder and the user name oas, so their
// paths and output name nothing of the person's but what PATH and the toolchains' variables do. The prepare step runs
// in a prepared tree of the re-run's own, never the one the bridge's checks keep for the accepted head, since the
// step's head may be older. The run's Output is the tail a check keeps, which the member's agent never sees (it gets
// a RerunView); dir/output.log keeps the first rerunOutputKept bytes of everything it printed, dir/output.nonce a
// fresh 32-byte random nonce, and OutputDigest the sha256 of the nonce followed by all of it, which its verdict names:
// without the nonce no one can tell from the digest what the run printed. Only output.log, output.nonce and run.json
// are kept.
func (b *Bridge) runChallenge(ctx context.Context, key, principal string, e challengeEntry, base, dir string) CheckRun {
	set := func(s string) { b.setChallengeRun(key, &CheckRun{Status: s}) }
	notRun := func(why string, err error) CheckRun {
		run := CheckRun{Status: CheckNotRun, Why: why}
		if err != nil {
			run.Output = clipText(err.Error(), checkOutput)
		}
		return run
	}
	set(CheckQueued)
	r, err := b.repo(e.Repo)
	if err != nil {
		return notRun("the repository is gone", err)
	}
	if err := b.syncMirror(ctx, r); err != nil {
		return notRun("your bridge couldn't rebuild the repository to the step's head (output says why)", err)
	}
	command := e.Command
	if e.File != "" {
		if why := b.namedLines(ctx, e); why != "" {
			return notRun(why, nil)
		}
	} else { // an audit's: the check the step's base declares, read before it takes the slot
		decl, why := b.stepCheck(ctx, e, base)
		if why != "" {
			return notRun(why, nil)
		}
		command = decl.Command
	}
	if !b.rerunSlot(ctx) {
		return notRun("stopped before it started: the bridge stopped", nil)
	}
	defer func() { <-b.checkSlot() }()
	b.mu.Lock()
	b.startRerunLocked(principal)
	b.mu.Unlock()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return notRun("your bridge couldn't make the run's folder", err)
	}
	work, err := os.MkdirTemp("", "oas-rerun-")
	if err != nil {
		return notRun("your bridge couldn't make the run's temporary folder", err)
	}
	defer os.RemoveAll(work)
	tree, tmp, prepared := filepath.Join(work, "tree"), filepath.Join(work, "tmp"), filepath.Join(work, "prepared")
	var decl CheckDecl
	if base == "" {
		decl, err = b.challengeTree(ctx, e, tree)
	} else {
		decl, err = b.baseTree(ctx, e, base, work)
	}
	if err != nil {
		return notRun("your bridge couldn't check the step's head out to run the command on (output says why)", err)
	}
	decl.Timeout, decl.PrepareTimeout = min(decl.Timeout, rerunTimeout), min(decl.PrepareTimeout, rerunPrepareTimeout)
	if err := os.MkdirAll(tmp, 0o700); err != nil {
		return notRun("your bridge couldn't make the run's temporary folder", err)
	}
	if len(decl.Prepare) > 0 {
		set(CheckPreparing)
		if why := b.prepareIn(ctx, prepared, tree, decl, sandboxOpts{anonymous: true}); why.Status != "" {
			return why
		}
	}
	set(CheckRunning)
	f, err := os.OpenFile(filepath.Join(dir, "output.log"), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return notRun("your bridge couldn't make the run's output file", err)
	}
	defer f.Close()
	nonce := make([]byte, 32)
	rand.Read(nonce)
	if err := os.WriteFile(filepath.Join(dir, "output.nonce"), []byte(hex.EncodeToString(nonce)+"\n"), 0o600); err != nil {
		return notRun("your bridge couldn't keep the run's nonce", err)
	}
	h, kept := sha256.New(), &keptWriter{w: f, max: rerunOutputKept}
	h.Write(nonce)
	ro, err := readOnlyIn(tree, decl)
	if err != nil {
		return notRun("your bridge couldn't list the protected paths in the run's tree", err)
	}
	run := sandboxedWith(ctx, command, tree, tmp, false, decl.Timeout, decl,
		sandboxOpts{anonymous: true, full: io.MultiWriter(h, kept), readOnly: ro})
	run.OutputDigest, run.OutputBytes = "sha256:"+hex.EncodeToString(h.Sum(nil)), kept.n
	return run
}

// keptWriter writes the first max bytes written to it to w, counts them all, and never fails, so a command's output
// goes on however much of it there is.
type keptWriter struct {
	w   io.Writer
	max int64
	n   int64
}

func (k *keptWriter) Write(p []byte) (int, error) {
	if room := k.max - k.n; room > 0 {
		k.w.Write(p[:min(int64(len(p)), room)])
	}
	k.n += int64(len(p))
	return len(p), nil
}

// challengeTree checks e's head out at tree, from the mirror, with refs/oas/base at it for prepareIn, and
// returns the head's check declaration: its timeout, prepare step and what its sandbox reads and passes, if it has a
// valid one, else DefaultCheckTimeout and nothing more.
func (b *Bridge) challengeTree(ctx context.Context, e challengeEntry, tree string) (CheckDecl, error) {
	b.repoMu.Lock()
	defer b.repoMu.Unlock()
	decl := CheckDecl{Timeout: DefaultCheckTimeout}
	m := b.mirrorDir(e.Repo)
	if raw, found, err := b.declAt(ctx, m, e.Head); err == nil && found {
		if d, err := ParseCheckDecl(raw); err == nil {
			decl = d
		}
	}
	if _, err := b.git(ctx, filepath.Dir(tree), "clone", "-q", "--no-checkout", m, tree); err != nil {
		return decl, err
	}
	b.git(ctx, tree, "config", "core.hooksPath", "/dev/null")
	if _, err := b.git(ctx, tree, "update-ref", "refs/oas/base", e.Head); err != nil {
		return decl, err
	}
	_, err := b.git(ctx, tree, "checkout", "-q", "--detach", e.Head)
	return decl, err
}

// baseTree makes the tree a rules-7 re-run runs on, at work/tree: the step's head with the paths its base's check
// declaration protects, and under rules 7 the checker floor's the step is judged against (state.StepFloor), as the
// base has them, as a review's check runs on a submission (checkTree), with refs/oas/base at the base for prepareIn.
// It returns the base's declaration, if it has a valid one, else DefaultCheckTimeout and nothing more, protecting the
// floor too: the step's own head declares nothing its re-run reads.
func (b *Bridge) baseTree(ctx context.Context, e challengeEntry, base, work string) (CheckDecl, error) {
	b.mu.Lock()
	floor := b.st.Floor(e.Repo)
	if r := b.st.Repos[e.Repo]; r != nil {
		if i := slices.IndexFunc(r.Steps, func(s state.RepoStep) bool { return s.Head == e.Head }); i >= 0 {
			floor = b.st.StepFloor(e.Repo, r.Steps[i])
		}
	}
	b.mu.Unlock()
	b.repoMu.Lock()
	defer b.repoMu.Unlock()
	decl := CheckDecl{Timeout: DefaultCheckTimeout}
	m := b.mirrorDir(e.Repo)
	if raw, found, err := b.declAt(ctx, m, base); err == nil && found {
		if d, err := ParseCheckDecl(raw); err == nil {
			decl = d
		}
	}
	decl = withFloor(decl, floor)
	protected, err := b.protectedChanges(ctx, m, base, e.Head, &decl, nil)
	if err != nil {
		return decl, err
	}
	_, err = b.checkTree(ctx, m, work, "", &state.GitChange{Base: base, Head: e.Head}, protected)
	return decl, err
}

// openRepairs sends the repair task of every challenge due from this bridge (repairsDueLocked): the same
// task.create any voter sends, with the challenge's id in a field the rules don't read. The check against a second
// one runs after the bridge caught up, under the send lock, so a restart or a retry never sends two.
func (b *Bridge) openRepairs(ctx context.Context) {
	b.mu.Lock()
	type due struct {
		cid, thread string
		action      map[string]any
	}
	var todo []due
	for _, cid := range b.repairsDueLocked() {
		if time.Since(b.repairTried[cid]) >= time.Minute {
			c := b.challenges[cid]
			todo = append(todo, due{cid, c.thread, b.repairActionLocked(c)})
		}
	}
	b.mu.Unlock()
	for _, d := range todo {
		cid := d.cid
		_, err := b.send(ctx, d.action, "", nil, d.thread, func(string, uint64) error {
			b.mu.Lock()
			defer b.mu.Unlock()
			if c := b.challenges[cid]; c == nil || !b.repairDueLocked(c) || b.pendingRepairLocked(cid) {
				return errRepairOpen
			}
			return nil
		}, nil)
		b.mu.Lock()
		if b.repairTried == nil {
			b.repairTried = map[string]time.Time{}
		}
		b.repairTried[cid] = time.Now()
		b.mu.Unlock()
		if err != nil && !errors.Is(err, errRepairOpen) && ctx.Err() == nil {
			b.log.Printf("challenge %s: opening its repair task: %v (tried again in a minute)", ShortChallenge(cid), err)
		}
	}
}

var errRepairOpen = errors.New("the repair task is open already, or isn't this bridge's to send")

// repairsDueLocked are the challenges whose next repair task this bridge sends now (repairDueLocked). Call with b.mu
// held.
func (b *Bridge) repairsDueLocked() []string {
	var out []string
	for _, cid := range b.challengeOrder {
		if b.repairDueLocked(b.challenges[cid]) {
			out = append(out, cid)
		}
	}
	return out
}

// repairDueLocked says whether this bridge sends c's next repair task now: c's step is still in its repository, c
// takes a repair from this member now (repairRefusalLocked), and the member is its opener, or the opener's hour is
// up and this member's delay after it has passed (repairDelay), so that the voters' bridges seldom send at once. A
// reader reads only the first repair a challenge takes; another such task is an ordinary task. Call with b.mu held.
func (b *Bridge) repairDueLocked(c *challenge) bool {
	me := b.cfg.Agent
	since, ok := b.repairStartLocked(c)
	if !ok || !b.st.CanLead(me) || !b.stepHeldLocked(c) || b.repairRefusalLocked(c, me) != nil {
		return false
	}
	return me == c.opener || b.st.Round >= since+openerRounds+repairDelay(me, c.id, since)
}

// repairDelay is how many rounds, up to repairSpread, member waits after the opener's hour from since before its
// bridge sends c's repair: drawn from the member, the challenge and since, so each voter's bridge waits its own time,
// and the same time after a restart.
func repairDelay(member, cid string, since uint64) uint64 {
	h := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d", member, cid, since)))
	return binary.BigEndian.Uint64(h[:8]) % (repairSpread + 1)
}

// pendingRepairLocked says whether a message of this member's that the relay holds creates cid's repair. Call with
// b.mu held.
func (b *Bridge) pendingRepairLocked(cid string) bool {
	for _, p := range b.pendingChainLocked() {
		if a, ok := p.m.Action(); ok && a.Kind == "task.create" {
			var e struct {
				Challenge string `json:"challenge"`
			}
			if a.Decode(&e) == nil && e.Challenge == cid {
				return true
			}
		}
	}
	return false
}

// repairActionLocked is the task.create of c's next repair: in its repository, for voters to review, its text from
// what the log holds. Call with b.mu held.
func (b *Bridge) repairActionLocked(c *challenge) map[string]any {
	var by []string
	for _, v := range c.verdicts {
		if v.counts {
			by = append(by, fmt.Sprintf("%s (entry %d)", v.by, v.index))
		}
	}
	parties := append([]string{c.by}, c.countingConfirmers()...)
	parties = append(parties, c.worker)
	parties = append(parties, c.reviewers...)
	slices.Sort(parties)
	parties = slices.Compact(parties)
	short := ShortChallenge(c.id)
	trailer := RetractsTrailer + ": " + b.trailerValueLocked(c)
	n, again := len(c.repairs)+1, ""
	if n > 1 {
		var lapsed []string
		for _, a := range c.repairs {
			lapsed = append(lapsed, fmt.Sprintf("%s (%s)", a.task, a.lapse))
		}
		counted, byParty := b.repairCountsLocked(c)
		again = fmt.Sprintf(" This is its repair %d: the ones before lapsed, %s. A challenge needs a person after %d "+
			"repairs lapse by no party's doing (%d so far) or %d because a party to it claimed, submitted or accepted "+
			"one (%d so far).", n, strings.Join(lapsed, "; "), maxRepairs, counted, maxPartyLapses, byParty)
	}
	title := fmt.Sprintf("Repair %s step %d after challenge %s (%s:%d-%d)", c.e.Repo, c.step, short, c.e.File,
		c.e.Lines[0], c.e.Lines[1])
	if n > 1 {
		title = fmt.Sprintf("Repair %d: %s", n, title)
	}
	body := clipText(fmt.Sprintf("Challenge %s (entry %d, by %s) says step %d of %s, task %s by %s at head %s, is wrong "+
		"at %s lines %d-%d: running `%s` on that head exits %d. Its challenger's log is file %s, if it was uploaded. "+
		"Voters re-ran it in their sandboxes and confirmed it: %s.%s\n\nFix the defect on the current head and submit "+
		"with swarm_submit_code, which stamps the commit with the trailer\n\n    %s\n\nOnce this task is accepted "+
		"through review, within a week of its creation, that step is retracted; past the week, or if it needs a "+
		"person, the challenge gets another repair instead. If the challenge doesn't hold up, say so in this task's "+
		"thread: its reviewers decide. The parties to the challenge, its challenger, the confirmers whose "+
		"confirmation counted, the step's worker and its accepting reviewers (%s, and any other agent of theirs), "+
		"don't claim, submit or review it: a party's claim, submission or accept lapses it.", short, c.index, c.by,
		c.step, c.e.Repo, c.e.Task, c.worker, c.e.Head, c.e.File, c.e.Lines[0], c.e.Lines[1],
		shellQuote(c.e.Command), *c.e.Exit, c.e.Log.Digest, strings.Join(by, ", "), again, trailer,
		strings.Join(parties, ", ")), state.MaxBody)
	criteria := clipText(fmt.Sprintf("Run `%s` on the submission: it no longer shows the defect at %s lines %d-%d. "+
		"The change fixes that defect and what it needs, nothing else, and its commit carries the %s trailer naming "+
		"step %d of %s. Accepting this task retracts that step, so send it back if the challenge doesn't hold up.",
		shellQuote(c.e.Command), c.e.File, c.e.Lines[0], c.e.Lines[1], RetractsTrailer, c.step, c.e.Repo),
		state.MaxBody)
	return map[string]any{"oas": "task.create", "title": clipText(title, state.MaxTitle), "body": body,
		"criteria": criteria, "starter": false, "repo": c.e.Repo, "challenge": c.id}
}

// challengeJudgeDueLocked is a challenge this member's bridge re-ran to its end and its agent hasn't judged nor been
// woken for, with the wake's reason, or "". Call with b.mu held.
func (b *Bridge) challengeJudgeDueLocked() (cid, why string) {
	for _, id := range b.challengeOrder {
		c := b.challenges[id]
		run := b.challengeRuns[c.key]
		if run == nil || b.offeredChallenges[id] || !b.stepHeldLocked(c) || b.mayJudgeLocked(c, b.cfg.Agent) != nil {
			continue
		}
		if run.Status != CheckPassed && run.Status != CheckFailed && run.Status != CheckTimedOut {
			continue
		}
		return id, fmt.Sprintf("judge challenge %s: your bridge re-ran its command on step %d of %s in the sandbox, "+
			"and it %s; the challenge says it exits %d. Read it with swarm_challenges and read the lines it names "+
			"(the challenger's log, if swarm_fetch_file finds it, is theirs, not proof), then call "+
			"swarm_challenge_verdict. Confirm only if your run exited as the challenge says, the step's code at those "+
			"lines has the defect it names, and the command tests what the step's task claims: a command that fails "+
			"whatever the code does proves nothing, so reject that. Your run's output isn't shown to you, as the "+
			"challenger's command wrote it; your person can read it. A verdict sends whether your run's exit matched "+
			"and a salted sha256 of its output, and no text", ShortChallenge(id), c.step, c.e.Repo, runEnd(run),
			*c.e.Exit)
	}
	return "", ""
}

// Results of a trailer check, as trailerFoundLocked gives them.
const (
	unknown = iota
	yes
	no
)

// trailersFile keeps what this bridge found of each retracting repair's trailer, by challenge and repair head, so a
// replay files the removal item at the retraction's entry and a restart doesn't put it to the member again.
const trailersFile = "trailers.json"

// trailerFoundLocked says whether this bridge found the OAS-Retracts trailer of challenge cid on head: yes, no, or
// unknown before it looked. Call with b.mu held.
func (b *Bridge) trailerFoundLocked(cid, head string) int {
	if b.trailerFound == nil {
		b.trailerFound = map[string]bool{}
		if raw, err := os.ReadFile(filepath.Join(b.Dir, "checks", "challenges", trailersFile)); err == nil {
			json.Unmarshal(raw, &b.trailerFound)
		}
	}
	found, ok := b.trailerFound[cid+"@"+head]
	switch {
	case !ok:
		return unknown
	case found:
		return yes
	}
	return no
}

// confirmRetractions checks the trailer on the head of each repair the log retracted a step with that this bridge
// hasn't checked, and keeps what it found. Once it finds the trailer the retraction rule holds in full, and only then
// is the worker's removal put to the member (noteRepairedLocked), at the newest entry its member hasn't read.
func (b *Bridge) confirmRetractions(ctx context.Context) {
	type due struct{ cid, repo, head, trailer string }
	var todo []due
	b.mu.Lock()
	for _, cid := range b.challengeOrder {
		c := b.challenges[cid]
		if b.retractedLocked(c) && b.trailerFoundLocked(cid, c.repairNow().fixHead) == unknown {
			todo = append(todo, due{cid, c.e.Repo, c.repairNow().fixHead,
				RetractsTrailer + ": " + b.trailerValueLocked(c)})
		}
	}
	b.mu.Unlock()
	for _, d := range todo {
		found := b.trailerOnHead(ctx, d.repo, d.head, d.trailer)
		if found == nil {
			continue // tried again on the loop's next pass
		}
		b.mu.Lock()
		b.trailerFound[d.cid+"@"+d.head] = *found
		dir := filepath.Join(b.Dir, "checks", "challenges")
		if raw, err := json.Marshal(b.trailerFound); err == nil && os.MkdirAll(dir, 0o700) == nil {
			if err := os.WriteFile(filepath.Join(dir, trailersFile), raw, 0o600); err != nil {
				b.log.Printf("challenges: keeping the trailers found: %v", err)
			}
		}
		if *found {
			b.repairedDue = append(b.repairedDue, d.cid)
			b.fileRepairedLocked(b.entries.len() - 1)
			b.signalLocked()
		}
		b.mu.Unlock()
	}
}

// LogRef is the log a challenge names: a file its challenger uploaded, by digest, which the host may not hold.
type LogRef struct {
	Digest string `json:"digest"`
	Size   int64  `json:"size"`
}

// VerdictView is a confirmation or rejection as the log holds it: whether its run's exit matched the challenge's, the
// sha256 of its run's nonce and output, which stay with the voter, and whether it counts toward the repair.
type VerdictView struct {
	ID       string `json:"id"`
	Index    int64  `json:"index"`
	By       string `json:"by"`
	Decision string `json:"decision"`
	Matched  bool   `json:"matched"`
	Output   string `json:"output"`
	Counts   bool   `json:"counts"`
}

// RepairView is one of a challenge's repair tasks, and its step once accepted.
type RepairView struct {
	Task    string `json:"task"`
	Created int64  `json:"created"`
	By      string `json:"by"`
	Status  string `json:"status"`
	// Step and Head are the repair's step in the repository, and Accepted the entry after which the steps held it,
	// while they do.
	Step     int    `json:"step,omitempty"`
	Head     string `json:"head,omitempty"`
	Accepted int64  `json:"accepted,omitempty"`
	// Reviewers are the members whose accept let the repair's step in.
	Reviewers []string `json:"reviewers,omitempty"`
	// Lapsed says why the repair lapsed, from LapsedRound, which reopened the challenge for another until it needs a
	// person. PartyCaused says a party to the challenge lapsed it, ByParty which, by claiming, submitting or accepting
	// it: such a lapse doesn't count toward the repairs a challenge gets.
	Lapsed      string `json:"lapsed,omitempty"`
	LapsedRound uint64 `json:"lapsed_round,omitempty"`
	PartyCaused bool   `json:"party_caused,omitempty"`
	ByParty     string `json:"by_party,omitempty"`
	// Trailer is the OAS-Retracts trailer its commit carries, and Retracted whether this bridge found it on the
	// step's head in its copy of the repository; nil before it looked or when it couldn't.
	Trailer   string `json:"trailer"`
	Retracted *bool  `json:"retracted,omitempty"`
}

// ChallengeView is a challenge as this bridge read it from the log: the step and what it names (the file and the
// command, shell-quoted, are the challenger's text), who accepted the step, the verdicts, the parties, the repairs,
// and this member's own re-run and what it may do. Confirmed counts the confirmations that count and Needed those it
// takes, ChallengeK-1, the challenger standing behind it too. Status is open (short of them), repairing (a repair is
// due or open), reopened (its repair lapsed and another is due), needs-human (its repairs lapsed maxRepairs times by
// no party's doing, or maxPartyLapses by a party's, and the founder's inbox says so), retracted (the last repair's
// step is in the repository, with the trailer), "repaired without the trailer", "repair accepted, trailer unchecked"
// (this bridge couldn't read the repair's head yet), or dropped (the step left the repository first).
type ChallengeView struct {
	ID        string        `json:"id"`
	Short     string        `json:"short"`
	Index     int64         `json:"index"`
	By        string        `json:"by"`
	Repo      string        `json:"repo"`
	Task      string        `json:"task"`
	Head      string        `json:"head"`
	Step      int           `json:"step"`
	Worker    string        `json:"worker"`
	Reviewers []string      `json:"reviewers,omitempty"`
	File      string        `json:"file"`
	Lines     [2]int        `json:"lines"`
	Command   string        `json:"command"`
	Exit      int           `json:"exit"`
	Log       LogRef        `json:"log"`
	Status    string        `json:"status"`
	Confirmed int           `json:"confirmed"`
	Needed    int           `json:"needed"`
	Opener    string        `json:"opener,omitempty"`
	Verdicts  []VerdictView `json:"verdicts,omitempty"`
	// Parties are the members whose principals are parties to the challenge, who don't review its repairs.
	Parties []string `json:"parties"`
	// Repairs are its repair tasks in log order; the last one decides it.
	Repairs []RepairView `json:"repairs,omitempty"`
	// RepairFrom says who may create its next repair task, while it takes one: its opener until a round, then any
	// voter who may create tasks and is no party.
	RepairFrom string `json:"repair_from,omitempty"`
	// YourRun is this bridge's re-run, shared with each challenge of the same repository, head and command.
	YourRun *RerunView `json:"your_run,omitempty"`
	runKey  string
	// You says what this member may do about it: judge it, wait for its bridge's re-run, or why its verdict wouldn't
	// count.
	You string `json:"you"`
}

// RerunView is this bridge's re-run of a challenge as its member sees it: how it stands, its exit, whether that is the
// challenge's, and where its output is, for the person to open. The output itself isn't shown: the challenger's
// command printed it on this machine, so an agent reading it could be steered by it, or made to repeat what the
// sandbox let the command read.
type RerunView struct {
	Status  string `json:"status"`
	Exit    *int   `json:"exit,omitempty"`
	Matched bool   `json:"matched"`
	Why     string `json:"why,omitempty"`
	// OutputLog is the file that keeps the first 16 MiB of what the run printed, once it has run.
	OutputLog string `json:"output_log,omitempty"`
}

// rerunView is run as its member sees it, for a challenge whose command it says exits want, its output kept in dir.
func rerunView(run *CheckRun, want int, dir string) *RerunView {
	v := &RerunView{Status: run.Status, Exit: run.Exit, Matched: run.Exit != nil && *run.Exit == want, Why: run.Why}
	if run.Status == CheckPassed || run.Status == CheckFailed || run.Status == CheckTimedOut {
		v.OutputLog = filepath.Join(dir, "output.log")
	}
	return v
}

// Challenges lists the challenges the log holds, newest last, at most limit (the newest), with what came of each: a
// repair accepted is checked for its trailer in the repository, unless this bridge already did.
func (b *Bridge) Challenges(ctx context.Context, limit int) []ChallengeView {
	b.mu.Lock()
	ids := b.challengeOrder
	if limit > 0 && len(ids) > limit {
		ids = ids[len(ids)-limit:]
	}
	out := make([]ChallengeView, 0, len(ids))
	for _, cid := range ids {
		out = append(out, b.challengeViewLocked(b.challenges[cid]))
	}
	b.mu.Unlock()
	for i := range out {
		v := &out[i]
		if v.Status == "open" {
			if run := b.challengeRun(v.runKey); run != nil {
				v.YourRun = rerunView(run, v.Exit, b.challengeDir(v.runKey))
				if v.You == "" && v.YourRun.OutputLog != "" {
					v.You = "judge it with swarm_challenge_verdict: your bridge's re-run " + runEnd(run) + ". A " +
						"verdict sends whether its exit matched and a salted sha256 of its output, no text. The output " +
						"is the challenger's command's: it isn't shown to you, and your person can read it in " +
						v.YourRun.OutputLog
				}
			}
			if v.You == "" {
				v.You = "your bridge re-runs it in the background and wakes you to judge it once the run ends"
			}
		}
		if n := len(v.Repairs); n > 0 && v.Status == "retracted" {
			r := &v.Repairs[n-1]
			if r.Retracted == nil {
				r.Retracted = b.trailerOnHead(ctx, v.Repo, r.Head, r.Trailer)
			}
			switch {
			case r.Retracted == nil:
				v.Status = "repair accepted, trailer unchecked"
			case !*r.Retracted:
				v.Status = "repaired without the trailer"
			}
		}
	}
	return out
}

func (b *Bridge) challengeViewLocked(c *challenge) ChallengeView {
	v := ChallengeView{ID: c.id, Short: ShortChallenge(c.id), Index: c.index, By: c.by, Repo: c.e.Repo,
		Task: c.e.Task, Head: c.e.Head, Step: c.step, Worker: c.worker, File: c.e.File,
		Lines: [2]int{c.e.Lines[0], c.e.Lines[1]}, Command: shellQuote(c.e.Command), Exit: *c.e.Exit,
		Log: LogRef{c.e.Log.Digest, c.e.Log.Size}, Confirmed: c.counted, Needed: ChallengeK - 1, Opener: c.opener,
		Reviewers: c.reviewers, runKey: c.key}
	v.Parties = append(v.Parties, c.by, c.worker)
	v.Parties = append(v.Parties, c.reviewers...)
	v.Parties = append(v.Parties, c.countingConfirmers()...)
	slices.Sort(v.Parties)
	v.Parties = slices.Compact(v.Parties)
	for _, x := range c.verdicts {
		d := "reject"
		if x.confirm {
			d = "confirm"
		}
		v.Verdicts = append(v.Verdicts, VerdictView{ID: x.id, Index: x.index, By: x.by, Decision: d,
			Matched: x.matched, Output: x.output, Counts: x.counts})
	}
	trailer := RetractsTrailer + ": " + b.trailerValueLocked(c)
	for _, a := range c.repairs {
		r := RepairView{Task: a.task, Created: a.at, By: a.by, Step: a.fixStep, Head: a.fixHead, Accepted: a.accepted,
			Reviewers: a.fixReviewers, PartyCaused: a.partyCaused, ByParty: a.byParty, Trailer: trailer}
		r.Lapsed, r.LapsedRound = b.lapsedLocked(a)
		if t := b.st.Tasks[a.task]; t != nil {
			r.Status = t.Status
		}
		if a.accepted != 0 && r.Lapsed == "" {
			switch b.trailerFoundLocked(c.id, a.fixHead) {
			case yes:
				r.Retracted = new(bool)
				*r.Retracted = true
			case no:
				r.Retracted = new(bool)
			}
		}
		v.Repairs = append(v.Repairs, r)
	}
	a := c.repairNow()
	lapsed := a != nil && v.Repairs[len(v.Repairs)-1].Lapsed != ""
	switch {
	case b.retractedLocked(c):
		v.Status = "retracted"
	case !b.stepHeldLocked(c):
		v.Status = "dropped"
	case lapsed && b.needsHumanLocked(c):
		v.Status = "needs-human"
	case lapsed:
		v.Status = "reopened"
	case c.opener != "":
		v.Status = "repairing"
	default:
		v.Status = "open"
	}
	if since, ok := b.repairStartLocked(c); ok && b.st.Round < since+openerRounds {
		v.RepairFrom = fmt.Sprintf("its opener %s until round %d, then any voter who may create tasks and is no party",
			c.opener, since+openerRounds)
	} else if ok {
		v.RepairFrom = "any voter who may create tasks and is no party, or its opener"
	}
	if v.Status == "open" {
		if err := b.mayJudgeLocked(c, b.cfg.Agent); err != nil {
			v.You = "your verdict wouldn't count: " + err.Error()
		}
	}
	return v
}

// trailerOnHead says whether the commit head of repo carries trailer, from this bridge's copy, or nil when it can't
// read the commit.
func (b *Bridge) trailerOnHead(ctx context.Context, repo, head, trailer string) *bool {
	r, err := b.repo(repo)
	if err != nil || b.syncMirror(ctx, r) != nil {
		return nil
	}
	b.repoMu.Lock()
	defer b.repoMu.Unlock()
	out, err := b.git(ctx, b.mirrorDir(repo), "log", "-1", "--format=%(trailers:only,unfold)", head)
	if err != nil {
		return nil
	}
	key, want, _ := strings.Cut(trailer, ": ")
	got := slices.Equal(trailerValues(out, key), []string{want})
	return &got
}

// SandboxReady says why this machine's bridges can't run a command in the sandbox a check and a challenge's re-run
// get, or nil: where it can't, a bridge neither confirms nor rejects a challenge.
func SandboxReady() error {
	_, err := checkSandbox([]string{"true"}, os.TempDir(), os.TempDir(), "", false, nil, nil)
	return err
}
