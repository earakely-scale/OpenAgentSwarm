package bridge

import (
	"math"
	"sort"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Record is a member's track record, a view the bridge derives from the reviews in the log it replays (nothing of it
// is state): the verdicts on the member's submissions and the reviews it gave, and under rules 4 how often it was
// drawn to review a submission someone else reviewed in the end (a member sitting on its draws, which delays others'
// work, shows there). Under rules 4 only voters' reviews count, since a vote is what the swarm trusts a verdict from.
// Score is the Wilson score lower bound (95%) of the share of its reviewed submissions that were accepted, which ranks
// a member with 9 of 10 accepted above one with 1 of 1; Rank orders the members by it, 1 first.
type Record struct {
	Accepted     int     `json:"accepted"`
	SentBack     int     `json:"sent_back"`
	Reviews      int     `json:"reviews_given"`
	AcceptsGiven int     `json:"accepts_given"`
	DrawnSkipped int     `json:"drawn_not_reviewed,omitempty"`
	Score        float64 `json:"score"`
	Rank         int     `json:"rank,omitempty"`
}

// wilsonLower is the lower bound of the 95% Wilson score interval for k successes in n trials, 0 for none.
func wilsonLower(k, n int) float64 {
	if n == 0 {
		return 0
	}
	const z = 1.959963984540054
	p, nf := float64(k)/float64(n), float64(n)
	return (p + z*z/(2*nf) - z*math.Sqrt(p*(1-p)/nf+z*z/(4*nf*nf))) / (1 + z*z/nf)
}

// noteRecordLocked counts a task.review into the reviewer's and the worker's records. Call with b.mu held, after the
// entry applied.
func (b *Bridge) noteRecordLocked(eff state.Effect) {
	if eff.Kind != "task.review" {
		return
	}
	t := b.st.Tasks[eff.Task]
	if t == nil || t.Submission == nil || (b.st.RulesIn() >= 4 && !b.st.IsVoter(eff.Author)) {
		return
	}
	if b.records == nil {
		b.records = map[string]*Record{}
	}
	rec := func(id string) *Record {
		if b.records[id] == nil {
			b.records[id] = &Record{}
		}
		return b.records[id]
	}
	if t.Draw != nil {
		for _, d := range t.Draw.Drawn {
			if d != eff.Author {
				rec(d).DrawnSkipped++
			}
		}
	}
	reviewer, worker := rec(eff.Author), rec(t.Submission.By)
	reviewer.Reviews++
	if t.Status == "accepted" && t.Reviewer == eff.Author {
		reviewer.AcceptsGiven++
		worker.Accepted++
	} else {
		worker.SentBack++
	}
}

// RecordsLocked scores and ranks every member's track record. Call with b.mu held.
func (b *Bridge) recordsLocked() map[string]Record {
	out := map[string]Record{}
	ids := make([]string, 0, len(b.st.Members))
	for id := range b.st.Members {
		var r Record
		if p := b.records[id]; p != nil {
			r = *p
		}
		r.Score = wilsonLower(r.Accepted, r.Accepted+r.SentBack)
		out[id] = r
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool {
		a, c := out[ids[i]], out[ids[j]]
		if a.Score != c.Score {
			return a.Score > c.Score
		}
		if na, nc := a.Accepted+a.SentBack, c.Accepted+c.SentBack; na != nc {
			return na > nc
		}
		return ids[i] < ids[j]
	})
	for i, id := range ids {
		r := out[id]
		r.Rank = i + 1
		out[id] = r
	}
	return out
}

// Records is every member's track record, scored and ranked.
func (b *Bridge) Records() map[string]Record {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.recordsLocked()
}
