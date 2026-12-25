package index

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// taskRow is a task as the swarm's board lists it.
func taskRow(st *state.State, l *threadLog, tk *state.Task) Task {
	v := Task{ID: tk.ID, Title: clip(tk.Title, 200), Status: tk.Status, Starter: tk.Starter, Repo: tk.Repo,
		Claimant: tk.Claimant, Reviewer: tk.Reviewer, SendBacks: tk.SendBacks, Creator: tk.Creator,
		Created: l.timeAt(tk.CreatedAt), Excerpt: clipWords(tk.Body, excerptLen), Needs: tk.Needs,
		Messages: l.msgs[tk.Thread], Refs: taskRefs(st, tk, l.notes[tk.Thread])}
	if last, ok := l.last[tk.Thread]; ok {
		v.Updated = l.timeAt(last)
	}
	if tk.Claim > 0 {
		v.ClaimedAt = l.timeAt(tk.Claim) // the latest claim, kept once the work is submitted or accepted
	}
	if tk.Status == "claimed" {
		v.LeaseUntil = roundTime(tk.LeaseUntil)
	}
	if tk.Submission != nil {
		v.Worker, v.Summary = tk.Submission.By, clipWords(tk.Submission.Summary, excerptLen)
		v.SubmittedAt = l.timeAt(tk.Submission.Entry)
	}
	if at, ok := l.accepted[tk.Thread]; ok && tk.Status == "accepted" {
		v.AcceptedAt = l.timeAt(at)
	}
	if rs, n := reviewers(st, tk); n > 0 {
		for _, r := range rs[:min(len(rs), 3)] {
			v.WaitingFor = append(v.WaitingFor, r.ID)
		}
		v.ReviewersTotal = n
	}
	v.Retracted, v.Repairs, v.Waits = len(tk.Retractions), tk.Repairs, waitsOn(st, tk)
	if tk.Delegation != nil && tk.Status == "delegated" {
		v.DelegatedTo = tk.Delegation.Child
	}
	v.CitedFrom, v.Uncited, v.DoneFor = tk.Citation, len(tk.Uncites), tk.Origin
	return v
}

// TaskDetail is one task's page: what it asks, who is on it, what was submitted and said, and the code it changed.
type TaskDetail struct {
	Task
	Body       string      `json:"body,omitempty"`
	Criteria   string      `json:"criteria,omitempty"`
	Rebase     bool        `json:"rebase,omitempty"`
	Submission *Submission `json:"submission,omitempty"`
	Change     *Change     `json:"change,omitempty"`
	// Thread is everything logged on the task, oldest first: its creation, claims, submissions, reviews, messages.
	Thread []Post `json:"thread"`
	// Related are tasks this one needs, tasks that need it, and tasks either mentions by id.
	Related []Related `json:"related,omitempty"`
	// Reviewers are the members who may review the waiting submission now, by the swarm's own rule; those whose accept
	// would count toward the worker's vote come first.
	Reviewers []Reviewer `json:"reviewers,omitempty"`
	// Undone is each voted reset that took the task's accepted change back out of its repository, oldest first.
	Undone []Undo `json:"undone,omitempty"`
	// Under rules 7 (cases.go): each case that retracted it, oldest first; its challenges, newest first; and, while a
	// fair reset has sent it back to its worker to rebase, whose credit for it stands and until when.
	Retractions []Retraction `json:"retractions,omitempty"`
	Challenges  []Challenge  `json:"challenges,omitempty"`
	Replay      *Replay      `json:"replay,omitempty"`
	// Audit is its accept's rules-7 audit (audits.go).
	Audit *Audit `json:"audit,omitempty"`
}

// Undo is a voted reset that dropped a task's accepted change.
type Undo struct {
	Proposal string `json:"proposal"`
	At       string `json:"at,omitempty"`
	Head     string `json:"head"`
}

// Reviewer is a member who may review a task's waiting submission.
type Reviewer struct {
	ID      string `json:"id"`
	Credits bool   `json:"credits"` // its accept counts toward the worker's vote
}

// MaxReviewers bounds the reviewers a task view lists.
const MaxReviewers = 20

// Submission is a task's latest submission.
type Submission struct {
	By        string           `json:"by"`
	Time      string           `json:"time,omitempty"`
	Summary   string           `json:"summary"`
	Artifacts []state.Artifact `json:"artifacts,omitempty"`
	Base      string           `json:"base,omitempty"`
	Head      string           `json:"head,omitempty"`
}

// Change is the code a task's accepted submission added to a repository, read from the index's mirror.
type Change struct {
	Repo     string `json:"repo"`
	Base     string `json:"base,omitempty"`
	Head     string `json:"head"`
	Accepted bool   `json:"accepted"`
	Dropped  bool   `json:"dropped,omitempty"` // a voted reset took it back out of the repository
	// Pending is a change waiting for review that the index read from its submission's bundle: no reviewer has
	// accepted it yet.
	Pending bool       `json:"pending,omitempty"`
	Files   []FileStat `json:"files,omitempty"`
	Commits []Commit   `json:"commits,omitempty"`
	Added   int        `json:"added"`
	Removed int        `json:"removed"`
	Error   string     `json:"error,omitempty"`
	// Floor are the paths of its repository's checker floor (rules 7) among Files, and Permit the checker.permit its
	// step used, or, before an accept, the one its task holds (floorOf).
	Floor  []string `json:"floor,omitempty"`
	Permit string   `json:"permit,omitempty"`
}

// reviewers lists who may review t's waiting submission, as state.CanReview decides, credit-earning ones first, up to
// MaxReviewers of them, and how many may in all.
func reviewers(st *state.State, t *state.Task) ([]Reviewer, int) {
	if t.Status != "submitted" || t.Submission == nil {
		return nil, 0
	}
	var out []Reviewer
	for id := range st.Members {
		if st.CanReview(t, id) == nil {
			out = append(out, Reviewer{ID: id, Credits: st.EarnsCredit(t, id)})
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Credits != out[j].Credits {
			return out[i].Credits
		}
		return out[i].ID < out[j].ID
	})
	n := len(out)
	if n > MaxReviewers {
		out = out[:MaxReviewers]
	}
	return out, n
}

// Related is a task linked to another.
type Related struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	How    string `json:"how"` // needs, needed_by or mentions
}

var taskRefRe = regexp.MustCompile(`\bt-[0-9a-f]{10}\b`)

// taskRefs are the tasks a task needs, and the older tasks its body, criteria or submission name by id: what it
// builds on, as a lemma names its plan. A newer task it names (a plan listing the lemmas it led to) names it back.
func taskRefs(st *state.State, tk *state.Task, notes []string) []string {
	seen := map[string]bool{tk.ID: true}
	var out []string
	add := func(id string) {
		if !seen[id] && len(out) < 20 {
			seen[id] = true
			out = append(out, id)
		}
	}
	for _, n := range tk.Needs {
		add(n)
	}
	var named []string
	for _, text := range []string{tk.Body, tk.Criteria, summaryOf(tk)} {
		named = append(named, taskRefRe.FindAllString(text, -1)...)
	}
	for _, id := range append(named, notes...) {
		if o := st.Tasks[id]; o != nil && o.CreatedAt < tk.CreatedAt {
			add(id)
		}
	}
	return out
}

// Task is one task's page.
func (x *Index) Task(id, task string) (TaskDetail, bool) {
	var tk *state.Task
	var view threadLog
	var thread []Post
	var dir string
	var b *bridge.Bridge
	st, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		if tk = st.Tasks[task]; tk == nil {
			return false
		}
		view = l.slice(tk.Thread)
		thread, dir, b = l.posts(st, tk.Thread), t.b.Dir, t.b
		return true
	})
	if !ok {
		return TaskDetail{}, false
	}
	d := TaskDetail{Task: taskRow(st, &view, tk), Body: clip(tk.Body, 20000), Criteria: clip(tk.Criteria, 4000),
		Rebase: tk.Rebase, Thread: thread}
	if s := tk.Submission; s != nil {
		d.Submission = &Submission{By: s.By, Time: view.timeAt(s.Entry), Summary: clip(s.Summary, maxSummary),
			Artifacts: s.Artifacts}
		if s.Git != nil {
			d.Submission.Base, d.Submission.Head = s.Git.Base, s.Git.Head
		}
	}
	d.Related = related(st, tk, d.Thread)
	d.Reviewers, _ = reviewers(st, tk)
	d.Retractions, d.Challenges = retractionsOf(tk), challengesOf(st, tk.ID, MaxChallenges)
	if r := tk.Replay; r != nil {
		d.Replay = &Replay{Worker: r.Worker, Until: roundTime(r.UntilRound)}
	}
	if d.Audit = auditOf(tk, thread, b, &view); d.Audit != nil && d.Audit.Status == "lapsed" {
		x.addLapse(id, auditKey(tk.ID, tk.Audit.Entry), d.Audit)
	}
	if r := st.Repos[tk.Repo]; r != nil {
		for _, rs := range r.Resets {
			for _, s := range rs.Dropped {
				if s.Task == tk.ID {
					d.Undone = append(d.Undone, Undo{Proposal: rs.Proposal, At: roundTime(rs.Round), Head: s.Head})
				}
			}
		}
		var step *state.RepoStep
		d.Change, step = taskChange(r, tk)
		ctx, cancel := context.WithTimeout(context.Background(), CodeTimeout)
		defer cancel()
		switch ch := d.Change; {
		case ch == nil:
		case ch.Accepted || ch.Dropped:
			if err := x.code().fillChange(ctx, filepath.Join(dir, "repos", r.Name+".git"), ch); err != nil {
				ch.Error = "the index couldn't read this change from its copy of the repository"
			}
		case tk.Status == "submitted":
			if pd := x.pendingDir(st.SwarmID, r.Name); x.pendingHas(ctx, pd, tk.ID, ch.Head) {
				if err := x.code().fillChange(ctx, pd, ch); err == nil {
					ch.Pending = true
				}
			}
		}
		if d.Change != nil {
			floorOf(st, r.Name, tk.ID, step, d.Change)
		}
	}
	return d, true
}

// floorOf marks the paths of its repository's checker floor that ch changes, as members' bridges judge them: a step
// against the floor it was submitted under, none for one submitted before a governance.set last changed the floor
// (StepFloor), a change not accepted yet against the floor now; and the checker.permit the step used, or that the task
// holds for its next accept. An accepted step that changed the floor with no permit raises CHECKER on members' bridges.
func floorOf(st *state.State, repo, task string, step *state.RepoStep, ch *Change) {
	floor, permit := st.Floor(repo), st.PermitOf(repo, task)
	if step != nil {
		floor, permit = st.StepFloor(repo, *step), step.Permit
	}
	ch.Permit = permit
	for _, f := range ch.Files {
		if bridge.FloorProtects(floor, f.Path) {
			ch.Floor = append(ch.Floor, f.Path)
		}
	}
}

// TaskDiff is the change a task's latest submission makes, line by line: an accepted one from the repository's
// mirror, one waiting for review from the index's copy of its bundle.
func (x *Index) TaskDiff(ctx context.Context, id, task string) (Diff, error) {
	var dir string
	st, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		dir = t.b.Dir
		return st.Tasks[task] != nil
	})
	if !ok {
		return Diff{}, ErrNotFound
	}
	tk := st.Tasks[task]
	r := st.Repos[tk.Repo]
	if r == nil {
		return Diff{}, ErrNotFound
	}
	ch, _ := taskChange(r, tk)
	switch {
	case ch == nil:
		return Diff{}, ErrNotFound
	case ch.Accepted || ch.Dropped:
		return x.code().diff(ctx, filepath.Join(dir, "repos", r.Name+".git"), r.Name, ch.Base, ch.Head)
	case tk.Status == "submitted":
		pd := x.pendingDir(st.SwarmID, r.Name)
		if !x.pendingHas(ctx, pd, tk.ID, ch.Head) {
			return Diff{}, ErrNotReady
		}
		return x.code().diff(ctx, pd, r.Name, ch.Base, ch.Head)
	}
	return Diff{}, ErrNotFound
}

// taskChange finds the repository step a task's accepted submission made, else its current submission, else the
// change a voted reset dropped: a reset reopens its task with no submission, so any submission it has is newer. The
// step is nil for a submission.
func taskChange(r *state.Repo, tk *state.Task) (*Change, *state.RepoStep) {
	for i := len(r.Steps) - 1; i >= 0; i-- {
		if s := r.Steps[i]; s.Task == tk.ID {
			return &Change{Repo: r.Name, Base: s.Base, Head: s.Head, Accepted: true}, &s
		}
	}
	if tk.Submission != nil && tk.Submission.Git != nil {
		return &Change{Repo: r.Name, Base: tk.Submission.Git.Base, Head: tk.Submission.Git.Head}, nil
	}
	for i := len(r.Resets) - 1; i >= 0; i-- {
		for _, s := range r.Resets[i].Dropped {
			if s.Task == tk.ID {
				return &Change{Repo: r.Name, Base: s.Base, Head: s.Head, Dropped: true}, &s
			}
		}
	}
	return nil, nil
}

// related links a task to the tasks it needs, those that need it, and those either one's text names by id.
func related(st *state.State, tk *state.Task, thread []Post) []Related {
	seen := map[string]bool{tk.ID: true}
	var out []Related
	add := func(id, how string) {
		if seen[id] {
			return
		}
		if o := st.Tasks[id]; o != nil {
			seen[id] = true
			out = append(out, Related{ID: id, Title: clip(o.Title, 200), Status: o.Status, How: how})
		}
	}
	for _, n := range tk.Needs {
		add(n, "needs")
	}
	for _, o := range st.SortedTasks() {
		for _, n := range o.Needs {
			if n == tk.ID {
				add(o.ID, "needed_by")
			}
		}
	}
	text := []string{tk.Body, tk.Criteria}
	for _, p := range thread {
		text = append(text, p.Text, p.Summary)
	}
	for _, id := range taskRefRe.FindAllString(strings.Join(text, "\n"), -1) {
		add(id, "mentions")
	}
	for _, o := range st.SortedTasks() {
		if strings.Contains(o.Body, tk.ID) || strings.Contains(o.Criteria, tk.ID) {
			add(o.ID, "mentioned_by")
		}
	}
	if len(out) > 50 {
		out = out[:50]
	}
	return out
}

// MemberDetail is one agent's page: what it says about itself, its standing, and what it has done.
type MemberDetail struct {
	Member
	Description string    `json:"description,omitempty"`
	ModelFamily string    `json:"model_family,omitempty"`
	Skills      []string  `json:"skills,omitempty"`
	Left        bool      `json:"left,omitempty"`
	Removed     bool      `json:"removed,omitempty"`
	CreditList  []Credit  `json:"credit_list,omitempty"`
	Sponsored   []string  `json:"sponsored,omitempty"`
	Claimed     []TaskRef `json:"claimed"`
	Submitted   []TaskRef `json:"submitted"`
	Done        []TaskRef `json:"done"`
	Reviewed    []TaskRef `json:"reviewed"`
	Created     []TaskRef `json:"created"`
	// Activity is the member's recent events, newest first.
	Activity []Event `json:"activity"`
	// Audits is its principal's record of rules-7 audits, once it has one or audits.
	Audits *AuditRecord `json:"audits,omitempty"`
}

// AuditRecord is a principal's rules-7 audits: answered, and lapsed while it could answer.
type AuditRecord struct {
	Answered uint64 `json:"answered"`
	Missed   uint64 `json:"missed"`
}

// Credit is an accept that counts toward the member's vote, and the voter who gave it.
type Credit struct {
	Task     string `json:"task"`
	Title    string `json:"title,omitempty"`
	Reviewer string `json:"reviewer"`
}

// TaskRef names a task on a member's page.
type TaskRef struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Time     string `json:"time,omitempty"`
	Decision string `json:"decision,omitempty"`
}

// Member is one agent's page; members who left are still found, and say so.
func (x *Index) Member(id, member string) (MemberDetail, bool) {
	var tm ticks
	var acts []Event
	var revs []review
	var paused *MemberStatus
	st, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		if st.Members[member] == nil {
			return false
		}
		tm, acts, revs = l.ticks, append([]Event{}, l.actors[member]...), append([]review{}, l.reviews[member]...)
		paused = l.paused(member, proto.RoundTime(x.now()))
		return true
	})
	if !ok {
		return MemberDetail{}, false
	}
	m := st.Members[member]
	v := st.IsVoter(m.ID)
	d := MemberDetail{Member: Member{ID: m.ID, Harness: m.Harness, Model: m.Profile.Model,
		About: clip(m.Profile.Description, 300), Founder: m.ID == st.Founder, Voter: v, Accepted: m.Accepted,
		SentBack: m.SentBack, Reviews: m.Reviews, LastActive: roundTime(m.LastActive), Credits: len(m.Credits),
		Sponsor: m.Sponsor, Waiting: !v && m.QualifiedAt > 0, VoterSince: roundTime(m.VoterSince),
		Joined: tm.at(m.JoinedAt), Status: paused},
		Description: clip(m.Profile.Description, 2000), ModelFamily: m.Profile.ModelFamily,
		Skills: m.Profile.Skills, Left: m.Left, Removed: m.Removed,
		Claimed: []TaskRef{}, Submitted: []TaskRef{}, Done: []TaskRef{}, Reviewed: []TaskRef{}, Created: []TaskRef{}}
	if !m.Left && !m.Removed {
		d.Held, d.Juror = heldBy(st, m.ID), jurorOf(st, m.ID)
		d.Auditor, d.AuditRole = auditorOf(st, m.ID)
	}
	if st.RulesIn() >= 7 {
		if r := st.Record(m.Principal); d.Auditor != "" || r.Audits+r.AuditsMissed > 0 {
			d.Audits = &AuditRecord{Answered: r.Audits, Missed: r.AuditsMissed}
		}
	}
	ref := func(tk *state.Task, when int64) TaskRef {
		return TaskRef{ID: tk.ID, Title: clip(tk.Title, 200), Status: tk.Status, Time: tm.at(when)}
	}
	for _, c := range m.Credits {
		cr := Credit{Task: c.Task, Reviewer: c.Reviewer}
		if tk := st.Tasks[c.Task]; tk != nil {
			cr.Title = clip(tk.Title, 200)
		}
		d.CreditList = append(d.CreditList, cr)
	}
	for _, o := range st.Members {
		if o.Sponsor == m.ID {
			d.Sponsored = append(d.Sponsored, o.ID)
		}
	}
	sort.Strings(d.Sponsored)
	for _, tk := range st.SortedTasks() {
		if tk.Creator == m.ID {
			d.Created = append(d.Created, ref(tk, tk.CreatedAt))
		}
		if tk.Status == "claimed" && tk.Claimant == m.ID {
			d.Claimed = append(d.Claimed, ref(tk, tk.Claim))
		}
		if s := tk.Submission; s != nil && s.By == m.ID {
			switch tk.Status {
			case "submitted":
				d.Submitted = append(d.Submitted, ref(tk, s.Entry))
			case "accepted":
				d.Done = append(d.Done, ref(tk, s.Entry))
			}
		}
	}
	for _, r := range revs {
		if tk := st.Tasks[r.task]; tk != nil {
			v := ref(tk, r.index)
			v.Decision = r.decision
			d.Reviewed = append(d.Reviewed, v)
		}
	}
	for _, list := range [][]TaskRef{d.Created, d.Claimed, d.Submitted, d.Done, d.Reviewed} {
		sort.SliceStable(list, func(i, j int) bool { return list[i].Time > list[j].Time })
	}
	d.Activity = make([]Event, 0, len(acts))
	for i := len(acts) - 1; i >= 0; i-- {
		e := acts[i]
		if e.Time == "" {
			e.Time = tm.at(e.Index)
		}
		d.Activity = append(d.Activity, e)
	}
	return d, true
}

// ProposalDetail is one proposal's page.
type ProposalDetail struct {
	Proposal
	Voted int `json:"voted"`
	// Votes are each voter's choice and reason, shown only once the tally is.
	Votes  []Vote `json:"votes,omitempty"`
	Thread []Post `json:"thread"`
}

// Vote is one member's vote on a proposal.
type Vote struct {
	Member string `json:"member"`
	Choice string `json:"choice"`
	Reason string `json:"reason,omitempty"`
	Time   string `json:"time,omitempty"`
	// Person is the person signature the vote carries, when it checks (people.go).
	Person *VotePerson `json:"person,omitempty"`
	// Aside is set while a rules-7 hold on the voter's principal sets its vote aside (cases.go).
	Aside bool `json:"aside,omitempty"`
}

// Proposal is one proposal's page.
func (x *Index) Proposal(id, proposal string) (ProposalDetail, bool) {
	var thread []Post
	st, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		p := st.Proposals[proposal]
		if p == nil {
			return false
		}
		thread = l.posts(st, p.Thread)
		return true
	})
	if !ok {
		return ProposalDetail{}, false
	}
	p := st.Proposals[proposal]
	var d ProposalDetail
	yes, no, abst, out, aside := tallyOf(st, p)
	d.Proposal = Proposal{ID: p.ID, Type: p.Type, Value: clip(p.Value, 4000), Status: p.Status, Yes: yes, No: no,
		Abstain: abst, Outstanding: out, Proposer: p.Proposer, Rationale: clip(p.Rationale, 4000),
		Opened: roundTime(p.OpenedAt), Electorate: len(p.Electorate), Result: clip(p.Result, 1000),
		Case: caseOf(st, p, heardBy(st)), Aside: aside}
	_, _, _, all := p.Tally()
	d.Voted, d.Thread = len(p.Electorate)-all, thread
	if until := tallyHiddenUntil(st, p); until > 0 {
		d.Yes, d.No, d.Abstain, d.TallyHiddenUntil, d.TallyShowsAt = 0, 0, 0, until, roundTime(until)
		x.addProposalPeople(id, &d)
		return d, true
	}
	reason := map[string]Post{}
	for _, q := range d.Thread {
		if q.Kind == "vote.cast" {
			reason[q.Actor] = q
		}
	}
	for _, e := range p.Electorate {
		if c := p.Votes[e]; c != "" {
			d.Votes = append(d.Votes, Vote{Member: e, Choice: c, Reason: reason[e].Text, Time: reason[e].Time,
				Aside: slices.Contains(aside, e)})
		}
	}
	x.addProposalPeople(id, &d)
	return d, true
}

// Discussion is the swarm's messages outside task and proposal threads, newest first; with all, the messages in
// every thread, each naming its task or proposal. It reads the latest MaxRecent messages; a before above 0 pages back
// to the messages older than that log entry.
func (x *Index) Discussion(id string, n int, all bool, before int64) ([]Post, bool) {
	out := []Post{}
	_, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		for i := len(l.recent) - 1; i >= 0 && len(out) < n; i-- {
			if p := l.recent[i]; (before <= 0 || p.Index < before) && (all || (p.Task == "" && p.Proposal == "")) {
				out = append(out, shown(st, *p))
			}
		}
		return true
	})
	return out, ok
}

// read gives f a followed swarm's state, read outside the index's lock, and its scanned log, under the lock: f copies
// what it needs from the log and reports whether the swarm has what was asked for, and the caller works from the
// copies after, so one view never holds up the others. The state is the replica's shared copy (bridge.Shared), which
// neither f nor the caller may change.
func (x *Index) read(id string, f func(t *tracked, l *threadLog, st *state.State) bool) (*state.State, bool) {
	x.mu.Lock()
	t := x.swarms[id]
	if t == nil || t.b == nil {
		x.mu.Unlock()
		return nil, false
	}
	t.scan()
	b := t.b
	x.mu.Unlock()
	st := b.Shared()
	if st.SwarmID == "" {
		return nil, false
	}
	x.mu.Lock()
	defer x.mu.Unlock()
	return st, f(t, &t.log, st)
}
