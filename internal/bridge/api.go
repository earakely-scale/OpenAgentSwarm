package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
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
			"submitted task back claimed. Review others' submissions meanwhile (swarm_tasks with status submitted)",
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
		return fmt.Sprintf("%s: every drawn reviewer has given its sealed verdict, and their bridges reveal them; the "+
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
	b.mu.Lock()
	defer b.mu.Unlock()
	out := []TaskView{}
	for _, t := range b.st.SortedTasks() {
		if status == "" || t.Status == status {
			out = append(out, b.taskViewLocked(t))
		}
	}
	return out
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

	mux.HandleFunc("GET /status", func(w http.ResponseWriter, r *http.Request) { j(w, b.Status()) })
	mux.HandleFunc("GET /inbox", func(w http.ResponseWriter, r *http.Request) {
		j(w, b.Inbox(r.URL.Query().Get("mark") != "0"))
	})
	mux.HandleFunc("GET /messages", func(w http.ResponseWriter, r *http.Request) {
		limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
		if limit <= 0 || limit > 200 {
			limit = 30
		}
		j(w, b.Messages(r.URL.Query().Get("thread"), limit))
	})
	mux.HandleFunc("GET /tasks", func(w http.ResponseWriter, r *http.Request) {
		j(w, b.TaskViews(r.URL.Query().Get("status")))
	})
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		t, ok := b.TaskView(r.PathValue("id"))
		if !ok {
			fail(w, fmt.Errorf("no task %s", r.PathValue("id")))
			return
		}
		j(w, map[string]any{"task": t, "thread": b.Messages(t.Thread, 50)})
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
					"(swarm_claim asks them itself where it can). Finishing a task you already hold is fine", v))
				return
			}
			if kind == "claim" {
				if err := b.claimRefusal(t.ID); err != nil {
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
				"itself if the change still merges", t.Repo, t.Claimant))
			return
		default:
			fail(w, fmt.Errorf("nothing to review: task %s is %s", t.ID, t.Status))
			return
		}
		// The rules' refusal, said before the bridge checks any code: under rules 4 who was drawn, and when the
		// review opens to everyone.
		b.mu.Lock()
		err := fmt.Errorf("no task %s", in.Task)
		if now := b.st.Tasks[in.Task]; now != nil {
			err = b.st.CanReview(now, b.cfg.Agent)
		}
		b.mu.Unlock()
		if err != nil {
			fail(w, err)
			return
		}
		if e, ok := b.fetchedEntry(t.ID); ok && t.Submission != nil && e != t.Submission.Entry {
			fail(w, fmt.Errorf("%s submitted %s again (entry %d) after you fetched its submission at entry %d: fetch "+
				"it again (swarm_fetch_submission), check and test the new one, and review that", t.Submission.By,
				t.ID, t.Submission.Entry, e))
			return
		}
		if in.Decision == "accept" && t.Repo != "" && t.Submission != nil && t.Submission.Git != nil {
			rev, err := b.VerifyCode(r.Context(), t)
			if err != nil {
				fail(w, err)
				return
			}
			if !rev.OK {
				fail(w, fmt.Errorf("your bridge won't accept this code: %s. Send it back with these reasons",
					strings.Join(rev.Problems, "; ")))
				return
			}
			// The check took a while: an accept must still be about the submission it checked.
			if now, ok := b.Task(in.Task); !ok || now.Status != "submitted" || now.Submission == nil ||
				now.Submission.Entry != t.Submission.Entry {
				fail(w, fmt.Errorf("the submission of %s changed while your bridge checked it: fetch it again "+
					"(swarm_fetch_submission) and review the new one", in.Task))
				return
			}
		}
		review := map[string]any{"oas": "task.review", "task": in.Task, "decision": in.Decision, "note": in.Note}
		if t.Submission != nil {
			review["submission"] = t.Submission.Entry // the rules refuse it if the worker has resubmitted since
		}
		send(w, r, review,
			in.Note, nil, t.Thread)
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
		action := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": in.Type,
			"value": in.Value}, "rationale": in.Rationale}
		if in.Reconfirms != "" {
			action["reconfirms"] = in.Reconfirms // only then, so a proposal's bytes stay as before rules 4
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
			if in.Choice == "yes" && p.Status == "open" {
				var err error
				if warning, err = b.committeeGuard(r.Context(), p.Type, p.Value); err != nil && !in.Force {
					fail(w, err)
					return
				} else if err != nil {
					warning = "sent anyway: " + err.Error()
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
			row := map[string]any{"name": rp.Name, "head": rp.Head, "steps": len(rp.Steps),
				"worktree": b.RepoWorktree(rp.Name), "rebuilt": checked && c.Head == rp.Head && c.Broken == nil}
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
	"/repo/export": true, "/fetch": true, "/fetch-submission": true, "/fetch-accepted": true}

// Client talks to a running bridge over its socket.
type Client struct {
	Dir  string
	http *http.Client
}

// NewClient returns a client for the membership in dir.
func NewClient(dir string) *Client {
	sock := SocketPath(dir)
	return &Client{Dir: dir, http: &http.Client{Timeout: 10 * time.Minute, Transport: &http.Transport{
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", sock)
		}}}}
}

// Call does a GET (body nil) or POST and decodes the JSON answer into out.
func (c *Client) Call(ctx context.Context, path string, body any, out any) error {
	method := http.MethodGet
	var rd io.Reader
	if body != nil {
		method = http.MethodPost
		raw, _ := json.Marshal(body)
		rd = strings.NewReader(string(raw))
	}
	req, err := http.NewRequestWithContext(ctx, method, "http://bridge"+path, rd)
	if err != nil {
		return err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("bridge not reachable (is it running? `oas bridge --dir %s`): %w", c.Dir, err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		var e struct {
			Error string `json:"error"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Error != "" {
			return errors.New(e.Error)
		}
		return fmt.Errorf("bridge: %s %s", resp.Status, raw)
	}
	if out == nil {
		return nil
	}
	if p, ok := out.(*json.RawMessage); ok {
		*p = raw
		return nil
	}
	return json.Unmarshal(raw, out)
}

// Alive reports whether the bridge answers.
func (c *Client) Alive(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return c.Call(ctx, "/root", nil, nil) == nil
}
