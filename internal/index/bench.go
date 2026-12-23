package index

import (
	"cmp"
	"slices"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Rules 7's bench (docs/protocol.md, "Jurors and cases (rules 7)"): the members the people seat by a juror.seat their
// persons sign, who decide cases under the jurors and panel+jurors adjudicators and claim, submit, review, reveal,
// audit, challenge, confirm and vouch for nothing. Short gives the reasons a bridge raises JURORS on.

// Bench is a rules-7 swarm's bench.
type Bench struct {
	Adjudicator string `json:"adjudicator"`
	Size        int    `json:"size"`
	Min         int    `json:"min"`
	// Jurors are the seated jurors, the earliest seated first.
	Jurors []Juror `json:"jurors"`
	// Short are the reasons the bench needs its people, while jurors decide cases: absent, below_min, below_size.
	Short []string `json:"short,omitempty"`
}

// Juror is one seated juror.
type Juror struct {
	Member    string `json:"member"`
	Principal string `json:"principal"`
	Seated    string `json:"seated"`
	Since     string `json:"since,omitempty"`
	Answered  int    `json:"answered"`
	Missed    int    `json:"missed"`
	Streak    int    `json:"streak"`
	Absent    bool   `json:"absent,omitempty"`
}

// benchOf is st's bench under rules 7 while jurors decide its cases or any sit, else nil.
func benchOf(st *state.State) *Bench {
	if st.RulesIn() < 7 {
		return nil
	}
	g := st.GovernanceInForce()
	decides := g.Adjudicator == "jurors" || g.Adjudicator == "panel+jurors"
	if !decides && len(st.Jurors) == 0 {
		return nil
	}
	b := &Bench{Adjudicator: g.Adjudicator, Size: g.Jurors, Min: state.MinBench, Jurors: []Juror{}}
	absent := false
	for a, j := range st.Jurors {
		b.Jurors = append(b.Jurors, Juror{Member: a, Principal: j.Principal, Seated: j.Proposal,
			Since: roundTime(j.Round), Answered: j.Answered, Missed: j.Missed, Streak: j.Streak, Absent: j.Absent()})
		absent = absent || j.Absent()
	}
	slices.SortFunc(b.Jurors, func(x, y Juror) int {
		if rx, ry := st.Jurors[x.Member].Round, st.Jurors[y.Member].Round; rx != ry {
			return cmp.Compare(rx, ry)
		}
		return strings.Compare(x.Member, y.Member)
	})
	if !decides {
		return b
	}
	if absent {
		b.Short = append(b.Short, "absent")
	}
	if n := len(st.Jurors); n < state.MinBench {
		b.Short = append(b.Short, "below_min")
	} else if n < g.Jurors {
		b.Short = append(b.Short, "below_size")
	}
	return b
}

// jurorOf is the agent through which member's principal holds a juror seat, member itself or another of its agents,
// or "".
func jurorOf(st *state.State, member string) string {
	if len(st.Jurors) == 0 || st.RulesIn() < 7 {
		return ""
	}
	a, _ := st.JurorOf(principalOf(st, member))
	return a
}
