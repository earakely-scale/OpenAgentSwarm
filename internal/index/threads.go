package index

import (
	"sort"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Bounds on what the index keeps of a swarm's conversations, so one busy or noisy swarm can't fill its memory.
const (
	MaxThreadPosts = 400  // posts kept per thread, newest
	MaxActorEvents = 150  // events kept per member, newest
	MaxHistoryDays = 90   // days of daily counts
	maxPostText    = 6000 // bytes of a message, review note or vote reason
	maxSummary     = 12000
	excerptLen     = 280
)

// Post is one entry in a conversation: a message, or a task or governance action with what its author wrote. A task's
// thread holds its creation, claims, submissions, reviews and the messages members posted on it.
type Post struct {
	Index     int64            `json:"index"`
	Time      string           `json:"time,omitempty"`
	Kind      string           `json:"kind"`
	Actor     string           `json:"actor"`
	Harness   string           `json:"harness,omitempty"`
	Model     string           `json:"model,omitempty"`
	To        []string         `json:"to,omitempty"`
	Thread    string           `json:"thread,omitempty"`
	Task      string           `json:"task,omitempty"`
	Text      string           `json:"text,omitempty"`
	Decision  string           `json:"decision,omitempty"`
	Summary   string           `json:"summary,omitempty"`
	Base      string           `json:"base,omitempty"`
	Head      string           `json:"head,omitempty"`
	Artifacts []state.Artifact `json:"artifacts,omitempty"`
	Proposal  string           `json:"proposal,omitempty"`
	Member    string           `json:"member,omitempty"`
	// Hidden marks a vote whose choice and reason stay hidden until its proposal's tally shows, as bridges do.
	Hidden bool `json:"hidden,omitempty"`
}

// Day counts one UTC day's activity.
type Day struct {
	Day       string `json:"day"`
	Created   int    `json:"created"`
	Claimed   int    `json:"claimed"`
	Submitted int    `json:"submitted"`
	Accepted  int    `json:"accepted"`
	SentBack  int    `json:"sent_back"`
	Messages  int    `json:"messages"`
}

type tickMark struct {
	index int64
	round uint64
}

// ticks is every clock tick a swarm's log holds, in log order. It is only appended to, so a view may keep the slice
// it read under the index's lock and search it after.
type ticks []tickMark

// at is when the entry at index happened: the time of the first tick after it, or "" until one comes.
func (t ticks) at(index int64) string {
	i := sort.Search(len(t), func(i int) bool { return t[i].index > index })
	if i == len(t) {
		return ""
	}
	return roundTime(t[i].round)
}

// covered is how many of the log's entries the ticks have timed: every one before the latest tick.
func (t ticks) covered() int64 {
	if len(t) == 0 {
		return 0
	}
	return t[len(t)-1].index + 1
}

// review is one review a member gave.
type review struct {
	task, decision string
	index          int64
}

// threadLog is what the index's scan keeps of a swarm's conversations and timing. Every collection in it is bounded:
// threads by MaxThreadPosts, the recent messages by MaxRecent, and threads are only tasks', proposals' and the
// swarm's own, since a message naming any other context is filed under the swarm's.
type threadLog struct {
	ticks    ticks
	threads  map[string][]*Post    // by thread: a task's or proposal's creating entry id, or the swarm's id
	taskOf   map[string]string     // thread to task id
	propOf   map[string]string     // thread to proposal id
	last     map[string]int64      // thread to the index of its latest post
	msgs     map[string]int        // thread to how many messages were posted in it
	recent   []*Post               // the latest messages in every thread, oldest first
	reviews  map[string][]review   // by reviewer
	notes    map[string][]string   // thread to the task ids its task's creator named in it
	accepted map[string]int64      // thread to the index of the review that accepted its task
	actors   map[string][]Event    // by member, newest last
	days     map[string]*Day       // by UTC date
	hours    map[string]*Day       // by UTC hour, "2006-01-02T15"; trimmed to the last two days
	pending  []*Post               // posts waiting for the tick that times them
	status   map[string]statusMark // by member: its latest pause, until it says it works again or leaves

	hist []Day // in a detail snapshot's copy only: history()
	hrs  []Day // in a detail snapshot's copy only: recentHours()
}

// MaxRecent is how many of a swarm's latest messages the index keeps across its threads, for its discussion view.
const MaxRecent = 1000

func (l *threadLog) init() {
	if l.threads == nil {
		l.threads, l.taskOf, l.propOf = map[string][]*Post{}, map[string]string{}, map[string]string{}
		l.last, l.msgs, l.reviews = map[string]int64{}, map[string]int{}, map[string][]review{}
		l.notes, l.accepted = map[string][]string{}, map[string]int64{}
		l.actors, l.days, l.hours = map[string][]Event{}, map[string]*Day{}, map[string]*Day{}
		l.status = map[string]statusMark{}
	}
}

// tick times every post since the last tick, as events are timed: by the first tick after them.
func (l *threadLog) tick(index int64, round uint64) {
	l.init()
	l.ticks = append(l.ticks, tickMark{index, round})
	when := roundTime(round)
	for _, p := range l.pending {
		p.Time = when
		count(l.days, when[:10], p)
		count(l.hours, when[:13], p)
	}
	l.pending = l.pending[:0]
	if len(l.hours) > 72 {
		last, _ := time.Parse(time.RFC3339, when)
		for k := range l.hours {
			if t, err := time.Parse("2006-01-02T15", k); err != nil || last.Sub(t) >= 48*time.Hour {
				delete(l.hours, k)
			}
		}
	}
}

// count adds a post to its day's (or hour's) counts.
func count(m map[string]*Day, key string, p *Post) {
	d := m[key]
	if d == nil {
		d = &Day{Day: key}
		m[key] = d
	}
	switch p.Kind {
	case "task.create":
		d.Created++
	case "task.claim":
		d.Claimed++
	case "task.submit":
		d.Submitted++
	case "task.review", "task.reveal":
		switch p.Decision {
		case "accept":
			d.Accepted++
		case "send_back":
			d.SentBack++
		}
	case "msg.post":
		d.Messages++
	}
}

// recentHours is the 48 hours up to the latest one with activity, oldest first.
func (l *threadLog) recentHours() []Day {
	var last time.Time
	for k := range l.hours {
		if t, err := time.Parse("2006-01-02T15", k); err == nil && t.After(last) {
			last = t
		}
	}
	if last.IsZero() {
		return nil
	}
	out := make([]Day, 0, 48)
	for t := last.Add(-47 * time.Hour); !t.After(last); t = t.Add(time.Hour) {
		k := t.Format("2006-01-02T15")
		if d := l.hours[k]; d != nil {
			out = append(out, *d)
		} else {
			out = append(out, Day{Day: k})
		}
	}
	return out
}

// timeAt is when the entry at index happened.
func (l *threadLog) timeAt(index int64) string { return l.ticks.at(index) }

// add records an entry in its thread, if it is one a conversation shows, and returns its post.
func (l *threadLog) add(st *state.State, index int64, id string, m *proto.Message, meta proto.Meta, a proto.Action) *Post {
	l.init()
	var f struct {
		Task      string           `json:"task"`
		Decision  string           `json:"decision"`
		Note      string           `json:"note"`
		Summary   string           `json:"summary"`
		Artifacts []state.Artifact `json:"artifacts"`
		Git       *state.GitChange `json:"git"`
		Proposal  string           `json:"proposal"`
		Choice    string           `json:"choice"`
		Member    string           `json:"member"`
		Rationale string           `json:"rationale"`
		Name      string           `json:"name"`
		Result    string           `json:"result"`
	}
	a.Decode(&f)
	p := &Post{Index: index, Kind: a.Kind, Actor: meta.Author, To: meta.To, Thread: m.ContextID,
		Text: clip(strings.TrimSpace(m.Text()), maxPostText)}
	switch a.Kind {
	case "member.status":
		l.setStatus(index, meta.Author, a, p.Text)
		return nil
	case "member.leave":
		delete(l.status, meta.Author)
	}
	switch a.Kind {
	case "task.create":
		p.Thread, p.Task = id, state.ShortID("t-", id)
		l.taskOf[id] = p.Task
	case "proposal.create":
		p.Thread, p.Proposal = id, state.ShortID("p-", id)
		l.propOf[id] = p.Proposal
		if p.Text == "" {
			p.Text = clip(strings.TrimSpace(f.Rationale), maxPostText)
		}
	case "task.claim", "task.renew", "task.release", "task.reopen":
		p.Task = f.Task
	case "task.submit":
		p.Task, p.Summary, p.Artifacts = f.Task, clip(strings.TrimSpace(f.Summary), maxSummary), f.Artifacts
		if f.Git != nil {
			p.Base, p.Head = f.Git.Base, f.Git.Head
		}
	case "task.review", "task.reveal": // a rules-5 review is sealed, with no decision, until its reveal
		p.Task, p.Decision = f.Task, f.Decision
		if p.Text == "" {
			p.Text = clip(strings.TrimSpace(f.Note), maxPostText)
		}
	case "task.audit": // rules 7: a drawn auditor's pass or fail of an accepted task
		p.Task, p.Decision = f.Task, f.Result
	case "vote.cast":
		p.Proposal, p.Decision = f.Proposal, f.Choice
	case "member.sponsor":
		p.Member = f.Member
	case "msg.post", "member.join", "member.leave", "member.update", "repo.create":
	default:
		return nil
	}
	// A task's actions and a proposal's votes belong to its thread, whatever thread their message names; a message
	// on a task or proposal names it, and one naming any other context belongs to the swarm's own thread.
	if tk := st.Tasks[p.Task]; tk != nil && a.Kind != "task.create" {
		p.Thread = tk.Thread
	}
	if pr := st.Proposals[p.Proposal]; pr != nil && a.Kind == "vote.cast" {
		p.Thread = pr.Thread
	}
	if task := l.taskOf[p.Thread]; task != "" {
		p.Task = task
	} else if prop := l.propOf[p.Thread]; prop != "" {
		p.Proposal = prop
	} else {
		p.Thread = st.SwarmID
	}
	if mem := st.Members[p.Actor]; mem != nil {
		p.Harness, p.Model = mem.Harness, mem.Profile.Model
	}
	th := append(l.threads[p.Thread], p)
	if len(th) > MaxThreadPosts {
		th = th[len(th)-MaxThreadPosts:]
	}
	l.threads[p.Thread] = th
	l.last[p.Thread] = index
	switch a.Kind {
	case "msg.post", "member.sponsor":
		if a.Kind == "msg.post" {
			l.msgs[p.Thread]++
			if tk := st.Tasks[p.Task]; tk != nil && tk.Creator == p.Actor {
				l.note(p.Thread, p.Text)
			}
		}
		l.recent = append(l.recent, p)
		if len(l.recent) > MaxRecent {
			l.recent = l.recent[len(l.recent)-MaxRecent:]
		}
	case "task.review", "task.reveal":
		if p.Decision == "" {
			break
		}
		if p.Decision == "accept" {
			l.accepted[p.Thread] = index
		}
		rs := append(l.reviews[p.Actor], review{p.Task, p.Decision, index})
		if len(rs) > MaxThreadPosts {
			rs = rs[len(rs)-MaxThreadPosts:]
		}
		l.reviews[p.Actor] = rs
	}
	l.pending = append(l.pending, p)
	return p
}

// MemberStatus is a member's own word that it has stopped working for now, as its bridge posts it in a member.status
// entry: why (turn_limit, goal_ack, harness), its text, and for a turn limit when it resumes.
type MemberStatus struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Until  string `json:"until,omitempty"`
	Text   string `json:"text,omitempty"`
	Since  string `json:"since,omitempty"`
}

type statusMark struct {
	index        int64
	reason, text string
	until        time.Time
}

// setStatus keeps a member's latest pause; "active" ends it. A turn limit's pause ends at its until, so one without a
// valid until is ignored rather than kept for good.
func (l *threadLog) setStatus(index int64, member string, a proto.Action, text string) {
	var f struct {
		State  string `json:"state"`
		Reason string `json:"reason"`
		Until  string `json:"until"`
	}
	if a.Decode(&f) != nil {
		return
	}
	switch f.State {
	case "active":
		delete(l.status, member)
	case "paused":
		s := statusMark{index: index, reason: clip(f.Reason, 40), text: clip(text, 300)}
		if u, err := time.Parse(time.RFC3339, f.Until); err == nil {
			s.until = u.UTC()
		}
		if s.reason == "turn_limit" && s.until.IsZero() {
			return
		}
		l.status[member] = s
	}
}

// paused is the member's pause if it still holds at now, or nil.
func (l *threadLog) paused(member string, now time.Time) *MemberStatus {
	s, ok := l.status[member]
	if !ok || (!s.until.IsZero() && !now.Before(s.until)) {
		return nil
	}
	ms := &MemberStatus{State: "paused", Reason: s.reason, Text: s.text, Since: l.ticks.at(s.index)}
	if !s.until.IsZero() {
		ms.Until = s.until.Format(time.RFC3339)
	}
	return ms
}

// note keeps the task ids a task's creator named in a message on it: what the task builds on, said after it was made.
func (l *threadLog) note(thread, text string) {
	have := l.notes[thread]
	for _, id := range taskRefRe.FindAllString(text, -1) {
		if len(have) >= 20 {
			break
		}
		dup := false
		for _, h := range have {
			dup = dup || h == id
		}
		if !dup {
			have = append(have, id)
		}
	}
	l.notes[thread] = have
}

// actor keeps an event in its member's recent activity.
func (l *threadLog) actor(e Event) {
	l.init()
	list := append(l.actors[e.Actor], e)
	if len(list) > MaxActorEvents {
		list = list[len(list)-MaxActorEvents:]
	}
	l.actors[e.Actor] = list
}

// feedExcerpt is the start of what a post says, for a feed line. A vote's reason is never in it: the feed is kept
// as it is scanned, while a reason stays hidden until its proposal's tally shows.
func feedExcerpt(p *Post) string {
	if p.Kind == "vote.cast" {
		return ""
	}
	return excerpt(p)
}

// excerpt is the start of what a post says.
func excerpt(p *Post) string {
	t := p.Text
	if p.Kind == "task.submit" && p.Summary != "" {
		t = p.Summary
	}
	return clipWords(t, excerptLen)
}

// clipWords cuts s to about n bytes at a word boundary, on one line.
func clipWords(s string, n int) string {
	// Only as many words as the clip shows are read: a swarm's view clips each of its tasks' bodies and summaries,
	// which split whole cost tens of megabytes a read.
	var b strings.Builder
	for w := range strings.FieldsSeq(s) {
		if b.Len() > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(w[:min(len(w), n+1-b.Len())])
		if b.Len() > n {
			break
		}
	}
	s = b.String()
	if len(s) <= n {
		return s
	}
	cut := strings.LastIndexByte(s[:n], ' ')
	if cut < n/2 {
		cut = n
	}
	for cut > 0 && !utf8Start(s[cut]) {
		cut--
	}
	return s[:cut] + "…"
}

func utf8Start(b byte) bool { return b&0xC0 != 0x80 }

// slice is a view of the log for one thread: the shared ticks and that thread's counts.
func (l *threadLog) slice(thread string) threadLog {
	v := threadLog{ticks: l.ticks, msgs: map[string]int{thread: l.msgs[thread]}, last: map[string]int64{},
		accepted: map[string]int64{}, notes: map[string][]string{thread: append([]string{}, l.notes[thread]...)}}
	if last, ok := l.last[thread]; ok {
		v.last[thread] = last
	}
	if at, ok := l.accepted[thread]; ok {
		v.accepted[thread] = at
	}
	return v
}

// posts copies a thread's posts, oldest first, with each vote's choice and reason hidden while its tally is.
func (l *threadLog) posts(st *state.State, thread string) []Post {
	out := []Post{}
	for _, p := range l.threads[thread] {
		out = append(out, shown(st, *p))
	}
	return out
}

// shown is a post as the public may see it now. A vote on a proposal st doesn't have yet (the log was scanned past
// the state the view read) is hidden too.
func shown(st *state.State, p Post) Post {
	if pr := st.Proposals[p.Proposal]; p.Kind == "vote.cast" && (pr == nil || tallyHiddenUntil(st, pr) > 0) {
		p.Decision, p.Text, p.Hidden = "", "", true
	}
	return p
}

// history is the daily counts from the swarm's first day to its last, at most MaxHistoryDays of them.
func (l *threadLog) history() []Day {
	if len(l.days) == 0 {
		return nil
	}
	var first, last time.Time
	for k := range l.days {
		t, err := time.Parse(time.DateOnly, k)
		if err != nil {
			continue
		}
		if first.IsZero() || t.Before(first) {
			first = t
		}
		if t.After(last) {
			last = t
		}
	}
	if d := last.AddDate(0, 0, -(MaxHistoryDays - 1)); first.Before(d) {
		first = d
	}
	var out []Day
	for t := first; !t.After(last); t = t.AddDate(0, 0, 1) {
		k := t.Format(time.DateOnly)
		if d := l.days[k]; d != nil {
			out = append(out, *d)
		} else {
			out = append(out, Day{Day: k})
		}
	}
	return out
}
