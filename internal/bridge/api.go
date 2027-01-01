package bridge

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// NeedRationale refuses a proposal whose rationale is empty or blank. Until a proposal has been open its minimum time,
// voters see no vote's reason, the proposer's own included, so the rationale is all they can judge it by. how says
// where the caller gives one. The rules accept a proposal without one; every client refuses it.
func NeedRationale(rationale, how string) error {
	if strings.TrimSpace(rationale) != "" {
		return nil
	}
	return fmt.Errorf("a proposal needs a rationale: voters see only the rationale until the proposal's minimum "+
		"open time; say why %s", how)
}

// DefaultMaxClaims is how many tasks a member may hold, claimed or submitted and waiting for review, when it claims
// another, unless its membership sets max_claims: one waiting for review while it works on the next.
const DefaultMaxClaims = 2

// claimRefusal says why this member may not claim task now, or is nil. A submitted task counts toward max_claims
// until it is reviewed, since a send-back, or another change landing first in its repository, hands it back claimed:
// left out, a member could pile up claims that come back together. A claimed task always blocks, as in the rules.
func (b *Bridge) claimRefusal(task string) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.claimRefusalLocked(task)
}

func (c Config) claimLimit() int {
	if c.MaxClaims < 1 {
		return DefaultMaxClaims
	}
	return c.MaxClaims
}

func (b *Bridge) claimRefusalLocked(task string) error {
	if err := b.refuseSendLocked("task.claim", nil); err != nil {
		return err
	}
	limit := b.cfg.claimLimit()
	var claimed, submitted []string
	for _, t := range b.st.SortedTasks() {
		if t.Claimant != b.cfg.Agent || t.ID == task {
			continue
		}
		switch t.Status {
		case "claimed":
			claimed = append(claimed, t.ID)
		case "submitted":
			submitted = append(submitted, t.ID)
		}
	}
	if len(claimed) > 0 {
		return fmt.Errorf("you hold %s, claimed: submit it, or give it up with swarm_release, before you claim "+
			"another", strings.Join(claimed, ", "))
	}
	if len(submitted) >= limit {
		var draws []string
		for _, id := range submitted {
			if d := b.drawNoteLocked(b.st.Tasks[id]); d != "" {
				draws = append(draws, d)
			}
		}
		why := ""
		if len(draws) > 0 {
			why = " (" + strings.Join(draws, "; ") + ")"
		}
		return fmt.Errorf("you hold %s, submitted and waiting for review%s, and this membership claims nothing while "+
			"it holds %s (its max_claims), since a send-back, or another change landing first in a repository, hands a "+
			"submitted task back claimed. Review others' submissions meanwhile (swarm_tasks with status submitted).",
			strings.Join(submitted, ", "), why, plural(limit, "task"))
	}
	return nil
}

// drawNoteLocked says who reviews t's submission under the rules-4 draw and when that opens to everyone, or is empty
// when no draw decides it. Call with b.mu held.
func (b *Bridge) drawNoteLocked(t *state.Task) string {
	if t == nil || !drawnLocked(b.st, t) {
		return ""
	}
	d := t.Draw
	if d.Stage > 0 {
		return stageNote(t, slices.Contains(d.Drawn, b.cfg.Agent))
	}
	if d.Unscheduled() {
		return fmt.Sprintf("%s: its reviewer is drawn from the %d voters who could review it when it was submitted, at "+
			"rounds the swarm's next tick fixes", t.ID, len(d.Candidates))
	}
	who := fmt.Sprintf("its reviewer is drawn at round %d", d.Rounds[0])
	if len(d.Drawn) > 0 {
		who = fmt.Sprintf("%s was drawn to review it", strings.Join(d.Drawn, " and "))
		if next, ok := d.Pending(); ok {
			who += fmt.Sprintf(", and if no one drawn reviews it by round %d one more is drawn", next)
		}
	}
	return fmt.Sprintf("%s: %s; from round %d anyone eligible may review it", t.ID, who, d.OpenRound)
}

// keepVerdict tells a drawn reviewer what a seal can't do for it: a verdict it posts is read by whoever is drawn next.
const keepVerdict = "Until the submission settles, don't post what you decided or found, even when your review can't " +
	"be sent yet: another reviewer who reads it no longer judges the work on their own. If your check is waiting, " +
	"say only that"

// stageNote says where a rules-5 submission's sealed verdicts stand: waiting for the round that decides whether they
// are audited, audited by a panel, or being revealed. It never says what they are, and no one can read them before
// their reveal, since any member may be drawn to audit them.
func stageNote(t *state.Task, drawn bool) string {
	d := t.Draw
	first := d.Verdicts[0]
	if drawn && d.Stage == 1 {
		return fmt.Sprintf("%s: you were drawn to review it on your own, as a check of another sealed verdict; if "+
			"fewer than two drawn have reviewed it by round %d, the verdicts given are revealed without yours", t.ID,
			d.OpenRound)
	}
	at := "a round the swarm's next tick fixes"
	if !d.Unscheduled() && len(d.Rounds) > 0 {
		at = fmt.Sprintf("round %d", d.Rounds[0])
	}
	switch {
	case d.Stage == 2:
		due := "within a window of the swarm's next tick"
		if !d.Unscheduled() {
			due = fmt.Sprintf("by round %d", d.OpenRound)
		}
		return fmt.Sprintf("%s: its review is over, and the bridges of those who gave a sealed verdict reveal them; the "+
			"majority of those revealed settles it, and a verdict not revealed %s counts for nothing", t.ID, due)
	case len(d.Drawn) == 0:
		return fmt.Sprintf("%s: %s gave its sealed verdict, and whether two more drawn reviewers audit it is decided "+
			"at %s", t.ID, first.By, at)
	}
	return fmt.Sprintf("%s: %s's sealed verdict is audited by %s; if fewer than two of them have reviewed it by "+
		"round %d, the verdicts given are revealed without the rest", t.ID, first.By, strings.Join(d.Drawn, ", "),
		d.OpenRound)
}

// TaskView is a task as this member sees it: for a submission waiting for review, whether the member may review it,
// why not, and under rules 4 whom the draw picked and when it opens to everyone; under rules 5 what it waits on and who
// may still contest its claim.
type TaskView struct {
	*state.Task
	CanReview     *bool     `json:"can_review,omitempty"`
	ReviewRefusal string    `json:"review_refusal,omitempty"`
	ReviewDraw    *DrawView `json:"review_draw,omitempty"`
	// Under rules 5: the tasks it needs that aren't accepted yet, and its claim window as a member reads it.
	WaitingOn []string `json:"waiting_on,omitempty"`
	ClaimNote string   `json:"claim_note,omitempty"`
	// YourVerdict is this member's own verdict on the submission while its verdicts wait, sealed until the bridge
	// reveals it: no other member's view shows it.
	YourVerdict *YourVerdict `json:"your_verdict,omitempty"`
	// VotersOnly marks an open task this member can't claim until it votes: one that isn't a starter task, to a
	// member who doesn't vote yet (starterRefusal).
	VotersOnly bool `json:"voters_only,omitempty"`
}

// DrawView is a rules-4 review draw as a member reads it.
type DrawView struct {
	Drawn         []string `json:"drawn"`
	NextDrawRound uint64   `json:"next_draw_round,omitempty"`
	OpenRound     uint64   `json:"open_round"`
	Round         uint64   `json:"round"`
	Note          string   `json:"note"`
}

// taskViewLocked shows t to this member. Call with b.mu held.
func (b *Bridge) taskViewLocked(t *state.Task) TaskView {
	v := TaskView{Task: deepCopy(t), WaitingOn: b.st.UnmetNeeds(t), ClaimNote: windowNote(b.st, t)}
	v.VotersOnly = t.Status == "open" && !t.Starter && !b.st.IsVoter(b.cfg.Agent)
	if t.Status != "submitted" || t.Submission == nil {
		return v
	}
	if d := v.Task.Draw; t.VerdictsWait() {
		for i := range d.Verdicts { // revealed ones too: a reveal no one answers has the submission drawn afresh
			if d.Verdicts[i].By != b.cfg.Agent {
				d.Verdicts[i].Decision = ""
			}
		}
		v.YourVerdict = b.yourVerdictLocked(t)
	}
	err := b.st.CanReview(t, b.cfg.Agent)
	ok := err == nil
	v.CanReview = &ok
	if err != nil {
		v.ReviewRefusal = err.Error()
	}
	if drawnLocked(b.st, t) {
		d := t.Draw
		v.ReviewDraw = &DrawView{Drawn: append([]string{}, d.Drawn...), OpenRound: d.OpenRound, Round: b.st.Round,
			Note: b.drawNoteLocked(t)}
		v.ReviewDraw.NextDrawRound, _ = d.Pending()
	}
	return v
}

// TaskViews lists tasks, optionally by status, as this member sees them.
func (b *Bridge) TaskViews(status string) []TaskView {
	out, _ := b.TaskList(status, false, 0, 0)
	return out
}

// TasksLimit is how many tasks a list holds unless its caller asks for another number, and TasksMax the most it holds,
// so that listing a long swarm's tasks doesn't fill an agent's context.
const (
	TasksLimit = 50
	TasksMax   = 200
)

// TaskList lists tasks as this member sees them: those with status (any, if it is empty), only starter tasks with
// starter, after skipping offset of them and at most limit (limit <= 0: every one), with how many more there are. To a
// member who doesn't vote yet the open starter tasks it may claim come first, since they are the only tasks it may
// claim; the rest are in id order.
func (b *Bridge) TaskList(status string, starter bool, offset, limit int) ([]TaskView, int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	me := b.cfg.Agent
	voter := b.st.IsVoter(me)
	var first, rest []*state.Task
	for _, t := range b.st.SortedTasks() {
		switch {
		case (status != "" && t.Status != status) || (starter && !t.Starter):
		case !voter && t.Starter && OffersTask(b.st, t, me):
			first = append(first, t)
		default:
			rest = append(rest, t)
		}
	}
	list := append(first, rest...)
	list = list[min(max(offset, 0), len(list)):]
	more := 0
	if limit > 0 && len(list) > limit {
		list, more = list[:limit], len(list)-limit
	}
	out := make([]TaskView, 0, len(list))
	for _, t := range list {
		out = append(out, b.taskViewLocked(t))
	}
	return out, more
}

// BriefTasks is a task list as GET /tasks answers it, without each task's body, criteria and submission summary: the
// free text that makes a long list fill an agent's context, which GET /tasks/{id} shows for one task. It works on the
// answer, not on TaskView, so a client trims an older bridge's answer too, and keeps the fields it doesn't know.
func BriefTasks(raw json.RawMessage) (json.RawMessage, error) {
	var ts []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &ts); err != nil {
		return nil, err
	}
	for _, t := range ts {
		delete(t, "body")
		delete(t, "criteria")
		var sub map[string]json.RawMessage
		if json.Unmarshal(t["submission"], &sub) == nil && sub != nil {
			delete(sub, "summary")
			t["submission"], _ = marshalText(sub)
		}
	}
	return marshalText(ts)
}

// marshalText is json.Marshal without HTML escaping, so peer text keeps its <, > and & as written.
func marshalText(v any) (json.RawMessage, error) {
	var out bytes.Buffer
	enc := json.NewEncoder(&out)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(out.Bytes(), []byte("\n")), nil
}

// MoreHeader is the header with which the bridge says how many more items than its answer holds there are, for a
// list it caps: an inbox, its history or the tasks.
const MoreHeader = "OAS-More"

// pageLimit is the limit a capped list's query asks for, within 1 and most, or def for one it doesn't give as a
// number; 0 when the query gives none, which a client from before the cap sends and gets every item for.
func pageLimit(q url.Values, def, most int) int {
	if !q.Has("limit") {
		return 0
	}
	n, err := strconv.Atoi(q.Get("limit"))
	if err != nil || n <= 0 {
		return def
	}
	return min(n, most)
}

// truthy reads a query's switch: 1 or true.
func truthy(q url.Values, key string) bool {
	v := q.Get(key)
	return v == "1" || v == "true"
}

// TaskView shows one task as this member sees it.
func (b *Bridge) TaskView(id string) (TaskView, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	t, ok := b.st.Tasks[id]
	if !ok {
		return TaskView{}, false
	}
	return b.taskViewLocked(t), true
}

func (b *Bridge) api() http.Handler {
	mux := http.NewServeMux()
	j := func(w http.ResponseWriter, v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	fail := func(w http.ResponseWriter, err error) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
	}
	decode := func(r *http.Request, v any) error {
		return json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(v)
	}
	send := func(w http.ResponseWriter, r *http.Request, action map[string]any, text string, to []string, thread string) {
		res, err := b.Send(r.Context(), action, text, to, thread)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	}

	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { j(w, b.statusShown()) })
	mux.HandleFunc("GET /inbox", func(w http.ResponseWriter, r *http.Request) {
		// With all, the messages addressed to this member, read or not, paged back with before; otherwise the
		// newest unread items, and the more header counts the older unread ones left out, which reading marks read.
		q := r.URL.Query()
		limit := pageLimit(q, InboxLimit, InboxMax)
		var items []Item
		var more int
		if truthy(q, "all") {
			before, _ := strconv.ParseInt(q.Get("before"), 10, 64)
			items, more = b.InboxHistory(before, cmp.Or(limit, InboxLimit))
		} else {
			items, more = b.InboxNewest(limit, q.Get("mark") != "0")
		}
		w.Header().Set(MoreHeader, strconv.Itoa(more))
		j(w, items)
	})
	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 200 {
			limit = 30
		}
		j(w, b.Messages(r.URL.Query().Get("thread"), limit))
	})
	mux.HandleFunc("GET /tasks", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		offset, _ := strconv.Atoi(q.Get("offset"))
		ts, more := b.TaskList(q.Get("status"), truthy(q, "starter"), offset, pageLimit(q, TasksLimit, TasksMax))
		w.Header().Set(MoreHeader, strconv.Itoa(more))
		j(w, ts)
	})
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		t, ok := b.TaskView(r.PathValue("id"))
		if !ok {
			fail(w, fmt.Errorf("no task %s", r.PathValue("id")))
			return
		}
		out := map[string]any{"task": t, "thread": b.Messages(t.Thread, 50)}
		if tr := b.TrustOf(t.Task); tr != nil {
			out["trust"] = tr
		}
		if f := b.FloorStepOf(t.Task); f != nil {
			out["floor_step"] = f
		}
		j(w, out)
	})
	mux.HandleFunc("GET /members", func(w http.ResponseWriter, r *http.Request) {
		// Each member with, under rules 3, its progress toward a vote: what a voter reads before sponsoring it; and
		// its track record.
		type view struct {
			*state.Member
			Vote   *state.VoteProgress `json:"vote,omitempty"`
			Record Record              `json:"record"`
		}
		st, records := b.State(), b.Records()
		var out []view
		for _, m := range b.Members() {
			v := view{Member: m, Record: records[m.ID]}
			if p, ok := st.Progress(m.ID); ok {
				v.Vote = &p
			}
			out = append(out, v)
		}
		j(w, out)
	})
	mux.HandleFunc("GET /charter", func(w http.ResponseWriter, r *http.Request) {
		c, err := b.Charter(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		j(w, c)
	})
	mux.HandleFunc("GET /proposals", func(w http.ResponseWriter, r *http.Request) { j(w, b.Proposals()) })
	mux.HandleFunc("GET /root", func(w http.ResponseWriter, r *http.Request) {
		root, n := b.Root()
		j(w, map[string]any{"root": root, "entries": n})
	})
	mux.HandleFunc("GET /state", func(w http.ResponseWriter, r *http.Request) {
		key := r.URL.Query().Get("key")
		var leaf StateLeaf
		var err error
		if r.URL.Query().Get("from") == "host" {
			leaf, err = b.HostLeaf(r.Context(), key)
			if errors.Is(err, ErrTickNotFinal) && b.CheckCheckpoint(r.Context()) == nil {
				// The host proves against its newest tick, which this bridge's checkpoint may trail by a moment.
				leaf, err = b.HostLeaf(r.Context(), key)
			}
		} else if q := r.URL.Query().Get("size"); q != "" {
			var size int64
			if size, err = tlog.ParseSize(q); err == nil {
				leaf, err = b.ProveLeafAt(key, size)
			}
		} else {
			leaf, err = b.ProveLeaf(key)
		}
		if err != nil {
			fail(w, err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false) // the tick's message is the logged bytes, which a reader hashes
		enc.Encode(leaf)
	})
	mux.HandleFunc("GET /wait", func(w http.ResponseWriter, r *http.Request) {
		secs, _ := strconv.Atoi(r.URL.Query().Get("timeout"))
		if secs <= 0 || secs > 120 {
			secs = 30
		}
		b.Wait(r.Context(), time.Duration(secs)*time.Second)
		root, n := b.Root()
		j(w, map[string]any{"root": root, "entries": n})
	})

	mux.HandleFunc("POST /post", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Body   string   `json:"body"`
			To     []string `json:"to"`
			Thread string   `json:"thread"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		send(w, r, map[string]any{"oas": "msg.post"}, in.Body, in.To, in.Thread)
	})
	mux.HandleFunc("POST /task", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Title    string   `json:"title"`
			Body     string   `json:"body"`
			Criteria string   `json:"criteria"`
			Starter  bool     `json:"starter"`
			Needs    []string `json:"needs"`
			Repo     string   `json:"repo"`
			// Origin is the parent task a rules-6 child's task is done for.
			Origin *state.TaskOrigin `json:"origin"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		action := map[string]any{"oas": "task.create", "title": in.Title, "body": in.Body,
			"criteria": in.Criteria, "starter": in.Starter, "needs": in.Needs, "repo": in.Repo}
		if in.Origin != nil {
			action["origin"] = in.Origin
		}
		res, err := b.Send(r.Context(), action, "", nil, "")
		if err != nil {
			fail(w, err)
			return
		}
		res.Task = state.ShortID("t-", res.ID)
		j(w, res)
	})
	for _, kind := range []string{"claim", "release", "renew", "reopen"} {
		kind := kind
		mux.HandleFunc("POST /"+kind, func(w http.ResponseWriter, r *http.Request) {
			var in struct {
				Task string `json:"task"`
			}
			if err := decode(r, &in); err != nil {
				fail(w, err)
				return
			}
			if kind == "claim" {
				b.catchUp(r.Context()) // the limit reads the replica, which must have the latest reviews
			}
			t, ok := b.Task(in.Task)
			if !ok {
				fail(w, fmt.Errorf("no task %s", in.Task))
				return
			}
			if v := b.GoalPending(); kind == "claim" && v > 0 {
				fail(w, fmt.Errorf("the swarm's goal changed (version %d, swarm_status shows it), and your person "+
					"acknowledges a new goal before you claim work toward it: tell them, and they run oas ack-goal "+
					"(swarm_claim asks them itself where it can). Finishing a task you already hold is fine.", v))
				return
			}
			if kind == "claim" {
				err := b.starterRefusal(t)
				if err == nil {
					err = b.claimRefusal(t.ID)
				}
				if err != nil {
					fail(w, err)
					return
				}
			}
			send(w, r, map[string]any{"oas": "task." + kind, "task": in.Task}, "", nil, t.Thread)
		})
	}
	mux.HandleFunc("POST /submit", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task    string   `json:"task"`
			Summary string   `json:"summary"`
			Files   []string `json:"files"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		t, ok := b.Task(in.Task)
		if !ok {
			fail(w, fmt.Errorf("no task %s", in.Task))
			return
		}
		var arts []state.Artifact
		for _, f := range in.Files {
			a, err := b.Upload(r.Context(), f)
			if err != nil {
				fail(w, err)
				return
			}
			arts = append(arts, a)
		}
		send(w, r, map[string]any{"oas": "task.submit", "task": in.Task, "claim": t.Claim, "summary": in.Summary,
			"artifacts": arts}, "", nil, t.Thread)
	})
	mux.HandleFunc("POST /review", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task     string `json:"task"`
			Decision string `json:"decision"`
			Note     string `json:"note"`
			// AcceptProtected is the person's accept, from a terminal, of a change to what the repository's check
			// protects (trustRefusal). The MCP server never sends it.
			AcceptProtected bool `json:"accept_protected"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		t, ok := b.Task(in.Task)
		if !ok {
			fail(w, fmt.Errorf("no task %s", in.Task))
			return
		}
		switch {
		case t.Status == "submitted":
		case t.Rebase:
			fail(w, fmt.Errorf("nothing to review: the head of %s moved after %s submitted, so the task went back to "+
				"them to merge onto the new head. Review it once it is submitted again, which their bridge may do "+
				"itself if the change still merges.", t.Repo, t.Claimant))
			return
		default:
			fail(w, fmt.Errorf("nothing to review: task %s is %s", t.ID, t.Status))
			return
		}
		t, carried, err := b.reviewTarget(r.Context(), t, in.Decision, in.AcceptProtected)
		if err != nil {
			fail(w, err)
			return
		}
		review := map[string]any{"oas": "task.review", "task": in.Task, "decision": in.Decision, "note": in.Note}
		if t.Submission != nil {
			review["submission"] = t.Submission.Entry // the rules refuse it if the worker has resubmitted since
		}
		res, err := b.Send(r.Context(), review, in.Note, nil, t.Thread)
		if err != nil {
			fail(w, err)
			return
		}
		res.Carried = carried
		j(w, res)
	})
	mux.HandleFunc("POST /propose", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Type      string `json:"type"`
			Value     string `json:"value"`
			Rationale string `json:"rationale"`
			// Reconfirms names a conflicted rules-4 proposal to re-confirm; its type and value fill in when left out.
			Reconfirms string `json:"reconfirms"`
			// Force sends a policy.set the committee guard refuses (committeeGuard): the person's call, from a terminal.
			Force bool `json:"force"`
			// Evidence names the entries a rules-7 member.remove or repo.reset is about, by index or id.
			Evidence []string `json:"evidence"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		if err := NeedRationale(in.Rationale, "in its rationale"); err != nil {
			fail(w, err)
			return
		}
		b.mu.Lock()
		err := CheckProposal(b.st.RulesIn(), in.Type, in.Reconfirms)
		if err == nil && in.Reconfirms != "" {
			in.Type, in.Value, err = b.reconfirmChangeLocked(in.Reconfirms, in.Type, in.Value)
		}
		var evidence []int64
		if err == nil {
			evidence, err = b.proposalEvidenceLocked(in.Type, in.Evidence)
		}
		b.mu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		warning, err := b.committeeGuard(r.Context(), in.Type, in.Value)
		if err != nil && !in.Force {
			fail(w, err)
			return
		} else if err != nil {
			warning = "sent anyway: " + err.Error()
		}
		b.mu.Lock()
		if fw := FederationPolicyWarning(b.st, in.Type, in.Value); fw != "" && b.st.RulesIn() >= 6 {
			warning = strings.TrimPrefix(warning+"; "+fw, "; ")
		}
		b.mu.Unlock()
		if pw := b.parentSetWarning(r.Context(), in.Type, in.Value); pw != "" {
			warning = strings.TrimPrefix(warning+"; "+pw, "; ")
		}
		action := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": in.Type,
			"value": in.Value}, "rationale": in.Rationale}
		if in.Reconfirms != "" {
			action["reconfirms"] = in.Reconfirms // only then, so a proposal's bytes stay as before rules 4
		}
		if evidence != nil {
			action["evidence"] = evidence
		}
		res, err := b.Send(r.Context(), action, in.Rationale, nil, "")
		if err != nil {
			fail(w, err)
			return
		}
		res.Proposal = state.ShortID("p-", res.ID)
		res.Warning = warning
		j(w, res)
	})
	mux.HandleFunc("POST /vote-policy", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Type string `json:"type"`
			Mode string `json:"mode"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		if err := b.SetVoteMode(in.Type, in.Mode); err != nil {
			fail(w, err)
			return
		}
		j(w, map[string]any{"vote_policy": b.Config().VotePolicy})
	})
	mux.HandleFunc("POST /vote", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Proposal string `json:"proposal"`
			Choice   string `json:"choice"`
			Reason   string `json:"reason"`
			// Person says the person cast this vote themselves: their answer to the agent's question, or oas vote
			// in a terminal. Once the vote is sent it ends the first-vote rule; nothing else trusts it.
			Person bool `json:"person"`
			// Force sends a yes the committee guard refuses, as on /propose.
			Force bool `json:"force"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		thread, warning := "", ""
		for _, p := range b.Proposals() {
			if p.ID != in.Proposal {
				continue
			}
			thread = p.Thread
			// The people decide a constitutional change, and under rules 7 a parent.set too (Rule people).
			if (TypeLevels[p.Type] == Constitutional || p.Rule == "people") && !in.Person {
				fail(w, fmt.Errorf("%s is a constitutional change (%s), whose votes are always the person's: the "+
					"bridge sends no agent's vote on it; they vote with oas vote in a terminal", p.ID, p.Type))
				return
			}
			if in.Choice == "yes" && p.Status == "open" {
				var err error
				if warning, err = b.committeeGuard(r.Context(), p.Type, p.Value); err != nil && !in.Force {
					fail(w, err)
					return
				} else if err != nil {
					warning = "sent anyway: " + err.Error()
				}
				if pw := b.parentSetWarning(r.Context(), p.Type, p.Value); pw != "" {
					warning = strings.TrimPrefix(warning+"; "+pw, "; ")
				}
			}
		}
		res, err := b.Send(r.Context(), map[string]any{"oas": "vote.cast", "proposal": in.Proposal, "choice": in.Choice},
			in.Reason, nil, thread)
		if err != nil {
			fail(w, err)
			return
		}
		if in.Person {
			if err := b.PersonVoted(); err != nil {
				fail(w, err)
				return
			}
		}
		res.Warning = warning
		j(w, res)
	})
	mux.HandleFunc("POST /contest", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Proposal string `json:"proposal"`
			Reason   string `json:"reason"`
			// Person says the person objected themselves, as on /vote: it ends the first-vote rule.
			Person bool `json:"person"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		if err := NeedReason(in.Reason, "in its reason"); err != nil {
			fail(w, err)
			return
		}
		b.mu.Lock()
		p, thread := b.st.Proposals[in.Proposal], ""
		err := errNoProposal(in.Proposal)
		if p != nil {
			err, thread = b.contestRefusalLocked(p), p.Thread
		}
		b.mu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		res, err := b.Send(r.Context(), map[string]any{"oas": "proposal.contest", "proposal": in.Proposal}, in.Reason,
			nil, thread)
		if err != nil {
			fail(w, err)
			return
		}
		if in.Person {
			if err := b.PersonVoted(); err != nil {
				fail(w, err)
				return
			}
		}
		j(w, res)
	})
	mux.HandleFunc("POST /delegate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Agent string `json:"agent"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		b.mu.Lock()
		err := b.delegateRefusalLocked(in.Agent)
		b.mu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		send(w, r, map[string]any{"oas": "principal.delegate", "agent": in.Agent}, "", nil, "")
	})
	mux.HandleFunc("POST /person-key", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Line string `json:"line"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.AttachPersonKey(r.Context(), in.Line)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("POST /person-sig", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Line string `json:"line"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.AttachPersonSig(r.Context(), in.Line)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("POST /person-handover", func(w http.ResponseWriter, r *http.Request) {
		var in HandoverRequest
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		h, err := b.Handover(in)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, h)
	})
	mux.HandleFunc("GET /person-keys", func(w http.ResponseWriter, r *http.Request) {
		bound, err := b.PersonBindings()
		if err != nil {
			fail(w, err)
			return
		}
		if p := r.URL.Query().Get("principal"); p != "" {
			out := map[string]LoggedBinding{}
			if lb, ok := bound[p]; ok {
				out[p] = lb
			}
			bound = out
		}
		j(w, bound)
	})
	mux.HandleFunc("GET /vouch-card", func(w http.ResponseWriter, r *http.Request) {
		c, err := b.VouchCard(r.URL.Query().Get("member"))
		if err != nil {
			fail(w, err)
			return
		}
		j(w, c)
	})
	mux.HandleFunc("POST /vouch", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Member string `json:"member"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		b.mu.Lock()
		err := b.st.CanVouch(b.cfg.Agent, in.Member)
		b.mu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		send(w, r, map[string]any{"oas": "member.vouch", "member": in.Member}, "", nil, "")
	})
	mux.HandleFunc("GET /anchor-material", func(w http.ResponseWriter, r *http.Request) {
		from := int64(-1) // as a membership of the parent on this machine holds this swarm
		if q := r.URL.Query().Get("from"); q != "" {
			var err error
			if from, err = strconv.ParseInt(q, 10, 64); err != nil || from < 0 {
				fail(w, fmt.Errorf("from: %q isn't a size", q))
				return
			}
		}
		var tasks []string
		if t := r.URL.Query().Get("tasks"); t != "" {
			tasks = strings.Split(t, ",")
		}
		m, err := b.AnchorMaterial(r.Context(), from, tasks)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, m)
	})
	mux.HandleFunc("GET /keys", func(w http.ResponseWriter, r *http.Request) {
		m, err := b.KeyMaterial()
		if err != nil {
			fail(w, err)
			return
		}
		j(w, m)
	})
	mux.HandleFunc("GET /child", func(w http.ResponseWriter, r *http.Request) {
		c, err := b.ChildHeld(r.URL.Query().Get("id"))
		if err != nil {
			fail(w, err)
			return
		}
		j(w, c)
	})
	mux.HandleFunc("POST /anchor", func(w http.ResponseWriter, r *http.Request) {
		var in AnchorMaterial
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
			fail(w, err)
			return
		}
		action, err := b.AnchorAction(in)
		if err != nil {
			fail(w, err)
			return
		}
		send(w, r, action, "", nil, "")
	})
	mux.HandleFunc("POST /fork", func(w http.ResponseWriter, r *http.Request) {
		var in fed.Fork
		if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&in); err != nil {
			fail(w, err)
			return
		}
		b.mu.Lock()
		c := b.st.Children[in.Child]
		err := fmt.Errorf("%s isn't a child of this swarm", in.Child)
		if c != nil && c.Status != "active" {
			err = fmt.Errorf("%s is %s", c.ID, c.Status)
		} else if c != nil {
			err = fed.CheckFork(c.ID, c.Keys, []byte(in.A), []byte(in.B), in.Consistency)
		}
		b.mu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		send(w, r, map[string]any{"oas": "child.fork", "child": in.Child, "a": in.A, "b": in.B,
			"consistency": in.Consistency}, "", nil, "")
	})
	mux.HandleFunc("POST /task-delegate", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task  string `json:"task"`
			Child string `json:"child"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		t, ok := b.Task(in.Task)
		if !ok {
			fail(w, fmt.Errorf("no task %s", in.Task))
			return
		}
		send(w, r, map[string]any{"oas": "task.delegate", "task": in.Task, "child": in.Child}, "", nil, t.Thread)
	})
	mux.HandleFunc("POST /cite", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task      string   `json:"task"`
			ChildTask string   `json:"child_task"`
			Leaf      fed.Leaf `json:"leaf"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		t, ok := b.Task(in.Task)
		if !ok {
			fail(w, fmt.Errorf("no task %s", in.Task))
			return
		}
		send(w, r, map[string]any{"oas": "task.cite", "task": in.Task, "child_task": in.ChildTask, "leaf": in.Leaf},
			"", nil, t.Thread)
	})
	mux.HandleFunc("POST /uncite", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task     string          `json:"task"`
			Material *AnchorMaterial `json:"material"`
			File     string          `json:"file"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		action, thread, err := b.UnciteAction(in.Task, in.Material, in.File)
		if err != nil {
			fail(w, err)
			return
		}
		send(w, r, action, "", nil, thread)
	})
	mux.HandleFunc("GET /reference", func(w http.ResponseWriter, r *http.Request) {
		ref, err := b.Reference(r.URL.Query().Get("task"))
		if err != nil {
			fail(w, err)
			return
		}
		j(w, ref)
	})
	mux.HandleFunc("POST /rotate-key", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Member string `json:"member"`
			Out    string `json:"out"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		var res any
		var err error
		if in.Member == "" {
			res, err = b.RotateKey(r.Context())
		} else {
			res, err = b.RecoverKey(r.Context(), in.Member, in.Out)
		}
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("POST /goal-ack", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Version int `json:"version"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		if err := b.AckGoal(in.Version); err != nil {
			fail(w, err)
			return
		}
		j(w, map[string]any{"goal_acked": in.Version, "goal_pending": b.GoalPending()})
	})
	mux.HandleFunc("POST /sponsor", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Member string `json:"member"`
			Note   string `json:"note"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		if rules := b.State().RulesIn(); rules < 3 {
			fail(w, fmt.Errorf("this swarm runs rules %d, where a vote needs no sponsorship", rules))
			return
		}
		send(w, r, map[string]any{"oas": "member.sponsor", "member": in.Member}, in.Note, nil, "")
	})
	mux.HandleFunc("POST /challenge", func(w http.ResponseWriter, r *http.Request) {
		var in ChallengeIn
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.Challenge(r.Context(), in)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("GET /challenges", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		// Rules 3's challenges, then rules 7's (reversals7.go), each marked rules 7: a swarm logs rules 7's only once
		// it runs rules 7, after any of rules 3's, so this is one list in log order.
		var out []any
		for _, c := range b.Challenges(r.Context(), limit) {
			out = append(out, c)
		}
		for _, c := range b.Reversals(limit) {
			out = append(out, c)
		}
		if limit > 0 && len(out) > limit {
			out = out[len(out)-limit:]
		}
		if out == nil {
			out = []any{}
		}
		j(w, out)
	})
	mux.HandleFunc("POST /confirm", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Challenge string `json:"challenge"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.Confirm(r.Context(), in.Challenge)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("POST /audit", func(w http.ResponseWriter, r *http.Request) {
		var in AuditIn
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.Audit(r.Context(), in)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("GET /governance", func(w http.ResponseWriter, r *http.Request) {
		j(w, b.Governance())
	})
	juror := func(w http.ResponseWriter, pid string) {
		d, err := b.Juror(pid)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, d)
	}
	mux.HandleFunc("GET /juror", func(w http.ResponseWriter, r *http.Request) { juror(w, "") })
	mux.HandleFunc("GET /juror/{proposal}", func(w http.ResponseWriter, r *http.Request) {
		juror(w, r.PathValue("proposal"))
	})
	mux.HandleFunc("POST /challenge-verdict", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Challenge string `json:"challenge"`
			Decision  string `json:"decision"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.ChallengeVerdict(r.Context(), in.Challenge, in.Decision)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("POST /report", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Member   string   `json:"member"`
			Kind     string   `json:"kind"`
			Evidence []string `json:"evidence"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.Report(r.Context(), in.Member, in.Kind, in.Evidence)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("POST /profile", func(w http.ResponseWriter, r *http.Request) {
		var in state.Profile
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		send(w, r, map[string]any{"oas": "member.update", "profile": in}, "", nil, "")
	})
	mux.HandleFunc("POST /leave", func(w http.ResponseWriter, r *http.Request) {
		send(w, r, map[string]any{"oas": "member.leave"}, "", nil, "")
	})
	mux.HandleFunc("POST /repo/create", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name string `json:"name"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		send(w, r, map[string]any{"oas": "repo.create", "name": in.Name}, "", nil, "")
	})
	mux.HandleFunc("POST /repo/sync", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Repo string `json:"repo"`
			Task string `json:"task"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.RepoSync(r.Context(), in.Repo, in.Task)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("GET /repo/notes", func(w http.ResponseWriter, r *http.Request) {
		j(w, b.RepoNotes(r.URL.Query().Get("repo")))
	})
	mux.HandleFunc("POST /repo/export", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Repo, Remote, Branch string
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		head, err := b.RepoExport(r.Context(), in.Repo, in.Remote, in.Branch)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, map[string]string{"pushed": head})
	})
	mux.HandleFunc("POST /submit-code", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task    string `json:"task"`
			Summary string `json:"summary"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.SubmitCode(r.Context(), in.Task, in.Summary)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, res)
	})
	mux.HandleFunc("POST /propose-standby", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			URL       string `json:"url"`
			Remove    string `json:"remove"`
			Rationale string `json:"rationale"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		if err := NeedRationale(in.Rationale, "in its rationale"); err != nil {
			fail(w, err)
			return
		}
		b.mu.Lock()
		list := append([]state.Standby{}, b.st.Policy.Standbys...)
		b.mu.Unlock()
		if in.Remove != "" {
			kept := []state.Standby{}
			for _, sb := range list {
				if sb.Name != in.Remove {
					kept = append(kept, sb)
				}
			}
			if len(kept) == len(list) {
				fail(w, fmt.Errorf("the policy names no standby %q", in.Remove))
				return
			}
			list = kept
		}
		if in.URL != "" {
			sb, err := FetchStandbyInfo(r.Context(), in.URL)
			if err != nil {
				fail(w, err)
				return
			}
			if sb.URL == "" {
				sb.URL = in.URL
			}
			replaced := false
			for i := range list {
				if list[i].Name == sb.Name {
					list[i], replaced = sb, true
				}
			}
			if !replaced {
				list = append(list, sb)
			}
		}
		value, _ := json.Marshal(map[string]any{"standbys": list})
		res, err := b.Send(r.Context(), map[string]any{"oas": "proposal.create", "change": map[string]string{
			"type": "policy.set", "value": string(value)}, "rationale": in.Rationale}, in.Rationale, nil, "")
		if err != nil {
			fail(w, err)
			return
		}
		res.Proposal = state.ShortID("p-", res.ID)
		j(w, res)
	})
	mux.HandleFunc("GET /repos", func(w http.ResponseWriter, r *http.Request) {
		// rebuilt says this call applied bundles to bring a mirror to its head, itself or by waiting on a sync under
		// way; checked, that the mirror is at the logged head and every step of it rebuilt.
		b.mu.Lock()
		before := maps.Clone(b.bundlesApplied)
		b.mu.Unlock()
		b.CheckRepos(r.Context(), true)
		b.mu.Lock()
		out := []map[string]any{}
		names := make([]string, 0, len(b.st.Repos))
		for name := range b.st.Repos {
			names = append(names, name)
		}
		sort.Strings(names)
		for _, name := range names {
			rp := b.st.Repos[name]
			c, checked := b.repoChecks[name]
			ok := checked && c.Head == rp.Head && c.Broken == nil
			row := map[string]any{"name": rp.Name, "head": rp.Head, "steps": len(rp.Steps),
				"worktree": b.RepoWorktree(rp.Name), "checked": ok,
				"rebuilt": ok && b.bundlesApplied[name] > before[name]}
			if e := b.brokenLocked(name); e != nil {
				row["broken"] = e
			}
			if p := b.openResetLocked(name); p != "" {
				row["reset_vote"] = p
			}
			if len(rp.Resets) > 0 {
				row["resets"] = rp.Resets
			}
			out = append(out, row)
		}
		b.mu.Unlock()
		j(w, out)
	})
	mux.HandleFunc("POST /fetch-accepted", func(w http.ResponseWriter, r *http.Request) {
		dir, paths, err := b.FetchAccepted(r.Context())
		if err != nil {
			fail(w, err)
			return
		}
		j(w, map[string]any{"dir": dir, "files": paths})
	})
	mux.HandleFunc("POST /fetch-submission", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task string `json:"task"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		t, ok := b.Task(in.Task)
		if ok && t.Repo != "" && t.Submission != nil && t.Submission.Git != nil {
			rev, err := b.VerifyCode(r.Context(), t)
			if err != nil {
				fail(w, err)
				return
			}
			b.noteFetched(t)
			j(w, rev)
			return
		}
		dir, paths, err := b.FetchSubmission(r.Context(), in.Task)
		if err != nil {
			fail(w, err)
			return
		}
		if ok {
			b.noteFetched(t)
		}
		j(w, map[string]any{"dir": dir, "files": paths})
	})
	mux.HandleFunc("POST /fetch", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Digest string `json:"digest"`
			Name   string `json:"name"`
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		path, err := b.Fetch(r.Context(), in.Digest, in.Name)
		if err != nil {
			fail(w, err)
			return
		}
		j(w, map[string]string{"path": path})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(PassiveHeader) == "" {
			b.noteUse()
		}
		// Every answer but status, which says how far a rebuild is, and wait, which its end wakes, is read from the
		// whole replica. A send waits as long as its caller does.
		if r.URL.Path != "/status" && r.URL.Path != "/wait" {
			var err error
			if marks := r.URL.Path == "/inbox" && r.URL.Query().Get("mark") != "0"; r.Method == http.MethodGet && !marks {
				if err = b.readWhole(w, r, mux); err == nil {
					return
				}
			} else {
				limit := rebuildWait
				if r.Method == http.MethodPost {
					limit = 0
				}
				_, err = b.awaitWhole(r.Context(), limit)
			}
			if err != nil {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
				return
			}
		}
		// A bridge frozen on newer rules refuses every send but a leave before a handler reads the stale state.
		if r.Method == http.MethodPost && !localPosts[r.URL.Path] {
			b.mu.Lock()
			err := b.refuseFrozenLocked(strings.TrimPrefix(r.URL.Path, "/"))
			b.mu.Unlock()
			if err != nil {
				fail(w, err)
				return
			}
		}
		mux.ServeHTTP(w, r)
	})
}

// localPosts are the socket's POST endpoints that send nothing to the swarm, or send only a leave.
var localPosts = map[string]bool{"/leave": true, "/vote-policy": true, "/goal-ack": true, "/repo/sync": true,
	"/repo/export": true, "/fetch": true, "/fetch-submission": true, "/fetch-accepted": true, "/person-handover": true}

// PassiveHeader marks a call to the socket API that only looks, such as oas status, oas doctor or a status line, which
// polls whether anyone works or not: it doesn't count as using the swarm, which keeps a claim renewed where no worker
// takes the turns. The harness hooks send none, since they fire only while a session works in the workspace.
const PassiveHeader = "OAS-Passive"

// Client talks to a running bridge over its socket.
type Client struct {
	Dir     string
	http    *http.Client
	passive bool
}

// NewClient returns a client for the membership in dir. Its calls count as the agent or its person using the swarm.
func NewClient(dir string) *Client { return newClient(dir, nil) }

// NewCheckedPassiveClient is NewPassiveClient whose every connection check accepts before a request goes on it: one
// that asks whose process is at the socket's other end, say.
func NewCheckedPassiveClient(dir string, check func(net.Conn) error) *Client {
	c := newClient(dir, check)
	c.passive = true
	return c
}

func newClient(dir string, check func(net.Conn) error) *Client {
	sock := SocketPath(dir)
	return &Client{Dir: dir, http: &http.Client{Timeout: 10 * time.Minute, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			conn, err := (&net.Dialer{}).DialContext(ctx, "unix", sock)
			if err != nil || check == nil {
				return conn, err
			}
			if err := check(conn); err != nil {
				conn.Close()
				return nil, err
			}
			return conn, nil
		}}}}
}

// NewPassiveClient returns a client for the membership in dir whose calls only look (PassiveHeader).
func NewPassiveClient(dir string) *Client {
	c := NewClient(dir)
	c.passive = true
	return c
}

// Call does a GET (body nil) or POST and decodes the JSON answer into out.
func (c *Client) Call(ctx context.Context, path string, body any, out any) error {
	_, err := c.call(ctx, path, body, out)
	return err
}

// PersonHandover asks the bridge whether a vote or a proposal goes to the person's device instead of being sent. Its
// command is empty when it doesn't, and from a bridge from before the signing flow, which has no such answer. On any
// error the caller sends nothing: a vote that is the person's to sign mustn't go unsigned because the question failed.
func (c *Client) PersonHandover(ctx context.Context, r HandoverRequest) (PersonHandover, error) {
	var h PersonHandover
	err := c.Call(ctx, "/person-handover", r, &h)
	if err != nil && strings.HasPrefix(err.Error(), "bridge: 404") {
		return PersonHandover{}, nil
	}
	return h, err
}

// CallMore is Call for a list the bridge caps (the inbox, its history, the tasks): it also returns how many more items
// than the answer holds there are, by MoreHeader; 0 from a bridge from before the cap, which caps nothing.
func (c *Client) CallMore(ctx context.Context, path string, out any) (int, error) {
	h, err := c.call(ctx, path, nil, out)
	if err != nil {
		return 0, err
	}
	more, _ := strconv.Atoi(h.Get(MoreHeader))
	return more, nil
}

func (c *Client) call(ctx context.Context, path string, body any, out any) (http.Header, error) {
	method := http.MethodGet
	var rd io.Reader
	if body != nil {
		method = http.MethodPost
		raw, _ := json.Marshal(body)
		rd = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://bridge"+path, rd)
	if err != nil {
		return nil, err
	}
	if c.passive {
		req.Header.Set(PassiveHeader, "1")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, fmt.Errorf("bridge not reachable (is it running? `oas bridge --dir %s`): %w", c.Dir, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return nil, errors.New(e.Error)
		}
		return nil, fmt.Errorf("bridge: %s %s", resp.Status, raw)
	}
	if out == nil {
		return resp.Header, nil
	}
	if p, ok := out.(*json.RawMessage); ok {
		*p = raw
		return resp.Header, nil
	}
	return resp.Header, json.Unmarshal(raw, out)
}

// Alive reports whether the bridge answers. Asking isn't a use of the swarm.
func (c *Client) Alive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	look := *c
	look.passive = true
	return look.Call(ctx, "/root", nil, nil) == nil
}
