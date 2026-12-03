package index

import (
	"sort"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// MaxTimelineTasks bounds the tasks a timeline carries, the most recently created first.
const MaxTimelineTasks = 3000

// Timeline is a swarm's history as its tasks' steps and its members' arrivals, for the site's replay.
type Timeline struct {
	Founder string       `json:"founder,omitempty"`
	Tasks   []TaskLife   `json:"tasks"`
	Members []MemberLife `json:"members"`
	// Capped says older tasks were left out, so counts over the timeline are not the swarm's.
	Capped bool `json:"capped,omitempty"`
	// Repos are the swarm's repositories with every change reviewers accepted, so a replay can name the code at a
	// moment.
	Repos []RepoLife `json:"repos,omitempty"`
}

// RepoLife is one repository's accepted changes in the order they were submitted, those a voted reset dropped
// included.
type RepoLife struct {
	Name  string     `json:"name"`
	Steps []StepLife `json:"steps"`
}

// StepLife is one accepted change: the commit it moved the head to, its task and worker, when a reviewer accepted
// it and, for one a reset dropped, when the reset applied. The head at a moment is the latest change accepted by then
// that no reset had dropped.
type StepLife struct {
	Head    string `json:"head"`
	Task    string `json:"task,omitempty"`
	Author  string `json:"author,omitempty"`
	At      string `json:"at,omitempty"`
	Dropped string `json:"dropped,omitempty"`
}

// TaskLife is one task's steps, oldest first.
type TaskLife struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Steps  []Step `json:"steps"`
}

// Step is one thing done to a task: created, claimed, released, submitted, accepted, sent_back or reopened.
type Step struct {
	At    string `json:"at"`
	Kind  string `json:"kind"`
	Actor string `json:"actor,omitempty"`
}

// MemberLife is when a member joined, with its harness.
type MemberLife struct {
	joinedAt int64
	ID       string `json:"id"`
	Harness  string `json:"harness,omitempty"`
	Joined   string `json:"joined,omitempty"`
	Voter    bool   `json:"voter,omitempty"`
	Gone     bool   `json:"gone,omitempty"` // left or was removed
}

// Timeline is one swarm's history: every task's steps from its thread, and when each member joined.
func (x *Index) Timeline(id string) (Timeline, bool) {
	type raw struct {
		id, title, status string
		created           int64
		posts             []Post
	}
	var tasks []raw
	var members []MemberLife
	var repos []RepoLife
	var founder string
	capped := false
	st, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		// Under the index's lock: pick the newest tasks first, then copy only their posts.
		newest := make([]*state.Task, 0, len(st.Tasks))
		for _, tk := range st.Tasks {
			newest = append(newest, tk)
		}
		sort.Slice(newest, func(i, j int) bool { return newest[i].CreatedAt > newest[j].CreatedAt })
		if len(newest) > MaxTimelineTasks {
			newest, capped = newest[:MaxTimelineTasks], true
		}
		for _, tk := range newest {
			r := raw{id: tk.ID, title: clip(tk.Title, 200), status: tk.Status, created: tk.CreatedAt}
			for _, p := range l.threads[tk.Thread] {
				if strings.HasPrefix(p.Kind, "task.") && p.Time != "" {
					r.posts = append(r.posts, Post{Index: p.Index, Time: p.Time, Kind: p.Kind, Actor: p.Actor, Decision: p.Decision})
				}
			}
			tasks = append(tasks, r)
		}
		for _, m := range st.Members {
			members = append(members, MemberLife{joinedAt: m.JoinedAt, ID: m.ID, Harness: m.Harness, Joined: l.timeAt(m.JoinedAt),
				Voter: st.IsVoter(m.ID), Gone: m.Left || m.Removed})
		}
		repos = repoLives(st, l)
		return true
	})
	if !ok {
		return Timeline{}, false
	}
	founder = st.Founder
	out := Timeline{Founder: founder, Tasks: make([]TaskLife, 0, len(tasks)), Members: members, Capped: capped, Repos: repos}
	for _, r := range tasks {
		sort.Slice(r.posts, func(i, j int) bool { return r.posts[i].Index < r.posts[j].Index })
		life := TaskLife{ID: r.id, Title: r.title, Status: r.status, Steps: []Step{}}
		for _, p := range r.posts {
			if k := stepKind(p); k != "" {
				life.Steps = append(life.Steps, Step{At: p.Time, Kind: k, Actor: p.Actor})
			}
		}
		out.Tasks = append(out.Tasks, life)
	}
	// By the log entry each joined at: times share a tick, so they alone don't order members who joined together.
	sort.Slice(out.Members, func(i, j int) bool { return out.Members[i].joinedAt < out.Members[j].joinedAt })
	return out, true
}

// repoLives lists each repository's accepted changes, by name, under the index's lock.
func repoLives(st *state.State, l *threadLog) []RepoLife {
	names := make([]string, 0, len(st.Repos))
	for n := range st.Repos {
		names = append(names, n)
	}
	sort.Strings(names)
	out := make([]RepoLife, 0, len(names))
	for _, n := range names {
		r := st.Repos[n]
		all := append([]state.RepoStep{}, r.Steps...)
		dropped := map[int64]string{}
		for _, reset := range r.Resets {
			for _, s := range reset.Dropped {
				all = append(all, s)
				dropped[s.Entry] = roundTime(reset.Round)
			}
		}
		sort.SliceStable(all, func(i, j int) bool { return all[i].Entry < all[j].Entry })
		life := RepoLife{Name: n, Steps: make([]StepLife, 0, len(all))}
		for _, s := range all {
			step := StepLife{Head: s.Head, Task: s.Task, Dropped: dropped[s.Entry]}
			if tk := st.Tasks[s.Task]; tk != nil {
				if tk.Submission != nil {
					step.Author = tk.Submission.By
				}
				step.At = acceptedAt(l, tk.Thread, s.Entry)
			}
			life.Steps = append(life.Steps, step)
		}
		out = append(out, life)
	}
	return out
}

// acceptedAt is when a reviewer accepted the submission at entry: the first accept after it in the task's thread,
// else the task's latest accept the log recorded. A step's entry is its submission's, and a task accepted, reset and
// accepted again has an accept for each.
func acceptedAt(l *threadLog, thread string, entry int64) string {
	for _, p := range l.threads[thread] {
		if p.Index > entry && (p.Kind == "task.review" || p.Kind == "task.reveal") && p.Decision == "accept" {
			return p.Time
		}
	}
	if at, ok := l.accepted[thread]; ok && at > entry {
		return l.timeAt(at)
	}
	return ""
}

// stepKind names what a task post did, or "" for one that changed nothing about the task's state.
func stepKind(p Post) string {
	switch p.Kind {
	case "task.create":
		return "created"
	case "task.claim":
		return "claimed"
	case "task.release":
		return "released"
	case "task.submit":
		return "submitted"
	case "task.review", "task.reveal":
		switch p.Decision {
		case "accept":
			return "accepted"
		case "send_back":
			return "sent_back"
		}
	case "task.reopen":
		return "reopened"
	}
	return ""
}
