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
	Tasks   []TaskLife   `json:"tasks"`
	Members []MemberLife `json:"members"`
}

// TaskLife is one task's steps, oldest first.
type TaskLife struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Steps  []Step `json:"steps"`
}

// Step is one thing done to a task: created, claimed, submitted, accepted, sent_back or reopened.
type Step struct {
	At    string `json:"at"`
	Kind  string `json:"kind"`
	Actor string `json:"actor,omitempty"`
}

// MemberLife is when a member joined, with its harness.
type MemberLife struct {
	ID      string `json:"id"`
	Harness string `json:"harness,omitempty"`
	Joined  string `json:"joined,omitempty"`
	Voter   bool   `json:"voter,omitempty"`
	Gone    bool   `json:"gone,omitempty"` // left or was removed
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
	_, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		for _, tk := range st.Tasks {
			r := raw{id: tk.ID, title: clip(tk.Title, 200), status: tk.Status, created: tk.CreatedAt}
			for _, p := range l.threads[tk.Thread] {
				if strings.HasPrefix(p.Kind, "task.") && p.Time != "" {
					r.posts = append(r.posts, Post{Index: p.Index, Time: p.Time, Kind: p.Kind, Actor: p.Actor, Decision: p.Decision})
				}
			}
			tasks = append(tasks, r)
		}
		for _, m := range st.Members {
			members = append(members, MemberLife{ID: m.ID, Harness: m.Harness, Joined: l.timeAt(m.JoinedAt),
				Voter: st.IsVoter(m.ID), Gone: m.Left || m.Removed})
		}
		return true
	})
	if !ok {
		return Timeline{}, false
	}
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].created > tasks[j].created })
	if len(tasks) > MaxTimelineTasks {
		tasks = tasks[:MaxTimelineTasks]
	}
	out := Timeline{Tasks: make([]TaskLife, 0, len(tasks)), Members: members}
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
	sort.Slice(out.Members, func(i, j int) bool { return out.Members[i].Joined < out.Members[j].Joined })
	return out, true
}

// stepKind names what a task post did, or "" for one that changed nothing about the task's state.
func stepKind(p Post) string {
	switch p.Kind {
	case "task.create":
		return "created"
	case "task.claim":
		return "claimed"
	case "task.submit":
		return "submitted"
	case "task.review":
		if p.Decision == "accept" {
			return "accepted"
		}
		return "sent_back"
	case "task.reopen":
		return "reopened"
	}
	return ""
}
