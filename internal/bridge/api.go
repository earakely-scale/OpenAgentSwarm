package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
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
		return fmt.Errorf("you hold %s, submitted and waiting for review, and this membership claims nothing while it "+
			"holds %s (its max_claims), since a send-back, or another change landing first in a repository, hands a "+
			"submitted task back claimed. Review others' submissions meanwhile (swarm_tasks with status submitted)",
			strings.Join(submitted, ", "), plural(limit, "task"))
	}
	return nil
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
	mux.HandleFunc("GET /tasks", func(w http.ResponseWriter, r *http.Request) { j(w, b.Tasks(r.URL.Query().Get("status"))) })
	mux.HandleFunc("GET /tasks/{id}", func(w http.ResponseWriter, r *http.Request) {
		t, ok := b.Task(r.PathValue("id"))
		if !ok {
			fail(w, fmt.Errorf("no task %s", r.PathValue("id")))
			return
		}
		j(w, map[string]any{"task": t, "thread": b.Messages(t.Thread, 50)})
	})
	mux.HandleFunc("GET /members", func(w http.ResponseWriter, r *http.Request) {
		// Each member with, under rules 3, its progress toward a vote: what a voter reads before sponsoring it.
		type view struct {
			*state.Member
			Vote *state.VoteProgress `json:"vote,omitempty"`
		}
		st := b.State()
		var out []view
		for _, m := range b.Members() {
			v := view{Member: m}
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
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		res, err := b.Send(r.Context(), map[string]any{"oas": "task.create", "title": in.Title, "body": in.Body,
			"criteria": in.Criteria, "starter": in.Starter, "needs": in.Needs, "repo": in.Repo}, "", nil, "")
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
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		if err := NeedRationale(in.Rationale, "in its rationale"); err != nil {
			fail(w, err)
			return
		}
		res, err := b.Send(r.Context(), map[string]any{"oas": "proposal.create", "change": map[string]string{
			"type": in.Type, "value": in.Value}, "rationale": in.Rationale}, in.Rationale, nil, "")
		if err != nil {
			fail(w, err)
			return
		}
		res.Proposal = state.ShortID("p-", res.ID)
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
		}
		if err := decode(r, &in); err != nil {
			fail(w, err)
			return
		}
		thread := ""
		for _, p := range b.Proposals() {
			if p.ID == in.Proposal {
				thread = p.Thread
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
