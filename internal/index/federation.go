package index

import (
	"cmp"
	"maps"
	"net/http"
	"slices"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// A swarm's place in a federation (docs/protocol.md, "Federation (rules 6)" and "The federation floor (rules 7)"), read
// from its state at the log's end: the parent it names, the children it holds with their anchors and, under a floor,
// what each lacks of it, and the work it handed them: the tasks delegated, those accepted on a citation of a child's
// accepted task, and the citations taken back. A parent checks a child only as a light client does, so what the view
// says of a child is what the parent's log holds of it, not the child's own log. Where the index follows the other
// swarm too, the view links it by id and says whether that swarm's own state holds the link from its side: a child
// may name a parent that never took it, and a parent may still list a child that has since named another.

// Bounds on what the federation view lists, newest first past them.
const (
	MaxFedChildren = 200
	MaxFedTasks    = 500
)

// FederationView is a swarm's federation as its state holds it at Entries. A swarm on rules before 6 has no policy and
// lists nothing.
type FederationView struct {
	Swarm   string     `json:"swarm"`
	Rules   int        `json:"rules,omitempty"`
	Entries int64      `json:"entries"`
	Round   uint64     `json:"round"`
	Parent  *FedSwarm  `json:"parent,omitempty"`
	Policy  *FedPolicy `json:"policy,omitempty"`
	// Children are those the swarm holds, active first, then forked and retired, each newest first.
	Children []FedChild `json:"children"`
	// Delegated are the tasks delegated to a child now, Cited those accepted on a citation, Uncited the citations a
	// task.uncite took back; each newest first.
	Delegated []FedDelegated `json:"delegated"`
	Cited     []FedCited     `json:"cited"`
	Uncited   []FedUncited   `json:"uncited"`
	// More counts what the bounds left out.
	More int `json:"more,omitempty"`
}

// FedSwarm is a swarm the view names by id, with where this index follows it when it does. Mutual is whether its own
// state holds the link from its side too: for a parent, that it holds this swarm as a child it hasn't retired; for a
// child the parent hasn't retired, that it names this swarm its parent. A retired record stays in the parent's state,
// but the parent anchors, delegates to and cites that child no more. Status is, for a parent, its record of this swarm.
// Entries is how far this index has read its log.
type FedSwarm struct {
	ID       string `json:"id"`
	Followed bool   `json:"followed"`
	Host     string `json:"host,omitempty"`
	Handle   string `json:"handle,omitempty"`
	URL      string `json:"url,omitempty"`
	Name     string `json:"name,omitempty"`
	Mutual   bool   `json:"mutual,omitempty"`
	Status   string `json:"status,omitempty"`
	Entries  int64  `json:"entries,omitempty"`
}

// FedPolicy is the swarm's federation policy, each knob at the value in force, defaults resolved, and its floor.
type FedPolicy struct {
	SettleRounds   uint64          `json:"settle_rounds"`
	AnchorStandbys int             `json:"anchor_standbys"`
	PendingAnchors int             `json:"pending_anchors"`
	MaxChildren    int             `json:"max_children"`
	Floor          *state.FedFloor `json:"floor,omitempty"`
}

// FedChild is a child as its parent holds it. Name is the name the parent knows it by; Swarm links it where this index
// follows it. Held says what it lacks of the parent's floor, while it does.
type FedChild struct {
	Swarm        FedSwarm               `json:"swarm"`
	Name         string                 `json:"name"`
	Status       string                 `json:"status"`
	Held         string                 `json:"held,omitempty"`
	Proposal     string                 `json:"proposal,omitempty"`
	CreatedRound uint64                 `json:"created_round,omitempty"`
	Created      string                 `json:"created,omitempty"`
	Tenure       int                    `json:"tenure"`
	Witnesses    []string               `json:"witnesses"`
	Quorum       int                    `json:"witness_quorum"`
	Standbys     []string               `json:"standbys"`
	Anchor       *FedAnchor             `json:"anchor,omitempty"`
	Pending      []FedAnchor            `json:"pending,omitempty"`
	Settled      *FedAnchor             `json:"settled,omitempty"`
	Fork         *state.ChildFork       `json:"fork,omitempty"`
	Governance   *state.ChildGovernance `json:"governance,omitempty"`
	Delegated    int                    `json:"delegated,omitempty"`
	Cited        int                    `json:"cited,omitempty"`
}

// FedAnchor is a child checkpoint the parent anchored: its size, roots and tenure, the parent entry and round that
// anchored it, and the round it settles at, with their times. A fork or a retirement drops the anchors waiting to
// settle, so a newest anchor that is neither waiting nor settled is Dropped and never settles.
type FedAnchor struct {
	Size      int64  `json:"size"`
	Root      string `json:"root"`
	State     string `json:"state"`
	Tenure    int    `json:"tenure,omitempty"`
	Entry     int64  `json:"entry"`
	Round     uint64 `json:"round"`
	At        string `json:"at,omitempty"`
	Settles   uint64 `json:"settles,omitempty"`
	SettlesAt string `json:"settles_at,omitempty"`
	Dropped   bool   `json:"dropped,omitempty"`
	Log       string `json:"log,omitempty"`
}

// FedDelegated is a task delegated to a child: the entry and round of its task.delegate.
type FedDelegated struct {
	Task  string `json:"task"`
	Title string `json:"title"`
	Child string `json:"child"`
	Entry int64  `json:"entry"`
	At    string `json:"at,omitempty"`
}

// FedCited is a task accepted on a citation: the child task whose acceptance the settled anchor of that size proved,
// and the task.cite's entry, whose time is known once a tick follows it.
type FedCited struct {
	Task      string `json:"task"`
	Title     string `json:"title"`
	Child     string `json:"child"`
	ChildTask string `json:"child_task"`
	Size      int64  `json:"size"`
	Entry     int64  `json:"entry"`
	At        string `json:"at,omitempty"`
}

// FedUncited is a citation a task.uncite took back: the child task, the citation's entry, the size of the settled
// anchor that showed the child task no longer accepted, and the task.uncite's entry.
type FedUncited struct {
	Task      string `json:"task"`
	Title     string `json:"title"`
	Child     string `json:"child"`
	ChildTask string `json:"child_task"`
	Cited     int64  `json:"cited"`
	Size      int64  `json:"size"`
	Entry     int64  `json:"entry"`
	At        string `json:"at,omitempty"`
}

// childOrder is the order children are listed in: active, then forked, then retired.
var childOrder = map[string]int{"active": 0, "forked": 1, "retired": 2}

// Federation is a swarm's federation view: its own state read under the index's lock, then the states of the swarms it
// links that this index follows, each read as read reads one, outside it.
func (x *Index) Federation(id string) (FederationView, bool) {
	var v FederationView
	links := map[string]*bridge.Bridge{}
	_, ok := x.read(id, func(t *tracked, l *threadLog, st *state.State) bool {
		v = federationOf(st, l, func(id string) FedSwarm { return x.fedSwarm(id, links) })
		return true
	})
	if !ok {
		return v, false
	}
	linkSides(&v, func(id string) *state.State {
		if b := links[id]; b != nil {
			if st := b.Shared(); st.SwarmID == id {
				return st
			}
		}
		return nil
	})
	checkAnchors(&v, func(id string) func(int64) (string, bool) {
		if b := links[id]; b != nil && b.Shared().SwarmID == id {
			return b.LogRootAt
		}
		return nil
	})
	return v, true
}

// checkAnchors compares each child's anchors with the child's log as this index holds it, where it follows the child:
// rootAt(child) gives the root of the log's first size entries, ok false while it holds fewer. A dropped anchor isn't
// checked, as an exit or a fork can leave the child's log without it; and a mismatch is no fork, since an exit that cut
// below a pending anchor gives one until the next anchor replaces it.
func checkAnchors(v *FederationView, rootAt func(child string) func(size int64) (string, bool)) {
	for i := range v.Children {
		c := &v.Children[i]
		at := rootAt(c.Swarm.ID)
		if at == nil {
			continue
		}
		check := func(a *FedAnchor) {
			if a == nil || a.Dropped {
				return
			}
			switch root, ok := at(a.Size); {
			case !ok:
				a.Log = "unchecked"
			case root == a.Root:
				a.Log = "matches"
			default:
				a.Log = "differs"
			}
		}
		check(c.Anchor)
		check(c.Settled)
		for j := range c.Pending {
			check(&c.Pending[j])
		}
	}
}

// federationOf is a swarm's federation view from its state, link naming each swarm it links.
func federationOf(st *state.State, l *threadLog, link func(string) FedSwarm) FederationView {
	v := FederationView{Swarm: st.SwarmID, Rules: st.RulesIn(), Entries: st.Entries, Round: st.Round,
		Children: []FedChild{}, Delegated: []FedDelegated{}, Cited: []FedCited{}, Uncited: []FedUncited{}}
	if st.Parent != "" {
		p := link(st.Parent)
		v.Parent = &p
	}
	if v.Rules < 6 {
		return v
	}
	v.Policy = fedPolicy(st)
	delegated, cited := map[string]int{}, map[string]int{}
	for _, tk := range st.Tasks {
		title := clip(tk.Title, 200)
		if d := tk.Delegation; d != nil && tk.Status == "delegated" {
			delegated[d.Child]++
			v.Delegated = append(v.Delegated, FedDelegated{Task: tk.ID, Title: title, Child: d.Child, Entry: d.Entry,
				At: roundTime(d.Round)})
		}
		if c := tk.Citation; c != nil {
			cited[c.Child]++
			v.Cited = append(v.Cited, FedCited{Task: tk.ID, Title: title, Child: c.Child, ChildTask: c.Task, Size: c.Size,
				Entry: c.Entry, At: l.timeAt(c.Entry)})
		}
		for _, u := range tk.Uncites {
			v.Uncited = append(v.Uncited, FedUncited{Task: tk.ID, Title: title, Child: u.Child, ChildTask: u.Task,
				Cited: u.Cited, Size: u.Size, Entry: u.Entry, At: roundTime(u.Round)})
		}
	}
	v.Delegated = newestFirst(v.Delegated, func(d FedDelegated) int64 { return d.Entry }, &v.More)
	v.Cited = newestFirst(v.Cited, func(c FedCited) int64 { return c.Entry }, &v.More)
	v.Uncited = newestFirst(v.Uncited, func(u FedUncited) int64 { return u.Entry }, &v.More)
	children := slices.Collect(maps.Values(st.Children))
	slices.SortFunc(children, func(a, b *state.Child) int {
		return cmp.Or(cmp.Compare(childOrder[a.Status], childOrder[b.Status]), cmp.Compare(b.CreatedRound, a.CreatedRound),
			strings.Compare(a.ID, b.ID))
	})
	if len(children) > MaxFedChildren {
		v.More += len(children) - MaxFedChildren
		children = children[:MaxFedChildren]
	}
	for _, c := range children {
		fc := FedChild{Swarm: link(c.ID), Name: clip(c.Name, 100), Status: c.Status, Proposal: c.Proposal,
			CreatedRound: c.CreatedRound, Created: roundTime(c.CreatedRound), Tenure: c.Tenure, Quorum: c.WitnessQuorum,
			Witnesses: []string{}, Standbys: []string{}, Anchor: fedAnchor(c.Anchor), Settled: fedAnchor(c.Settled),
			Fork: c.Fork, Governance: c.Governance, Delegated: delegated[c.ID], Cited: cited[c.ID]}
		for _, w := range c.Witnesses {
			fc.Witnesses = append(fc.Witnesses, w.Name)
		}
		for _, s := range c.Standbys {
			fc.Standbys = append(fc.Standbys, s.Name)
		}
		for i := range c.Pending {
			fc.Pending = append(fc.Pending, *fedAnchor(&c.Pending[i]))
		}
		if a := fc.Anchor; a != nil && !anchorKept(c) {
			a.Settles, a.SettlesAt, a.Dropped = 0, "", true
		}
		// ChildHeld reads a child's record against the floor whatever its status; only an active child is delegated
		// to or cited, so only one is said to be held.
		if c.Status == "active" {
			if err := st.ChildHeld(c.ID); err != nil {
				fc.Held = err.Error()
			}
		}
		v.Children = append(v.Children, fc)
	}
	return v
}

// newestFirst sorts a list by its entries, newest first, and keeps MaxFedTasks of it, counting the rest in more.
func newestFirst[T any](list []T, entry func(T) int64, more *int) []T {
	slices.SortStableFunc(list, func(a, b T) int { return cmp.Compare(entry(b), entry(a)) })
	if len(list) > MaxFedTasks {
		*more += len(list) - MaxFedTasks
		list = list[:MaxFedTasks]
	}
	return list
}

// anchorKept is whether a child's newest anchor is still one the parent holds: waiting to settle, or settled.
func anchorKept(c *state.Child) bool {
	e := c.Anchor.Entry
	return c.Settled != nil && c.Settled.Entry == e || slices.ContainsFunc(c.Pending, func(p state.ChildAnchor) bool { return p.Entry == e })
}

// linkSides says, of each swarm a view links that other reads the state of, whether that state holds the link from its
// side too, and how far its log is read.
func linkSides(v *FederationView, other func(string) *state.State) {
	if v.Parent != nil {
		if st := other(v.Parent.ID); st != nil {
			v.Parent.Entries = st.Entries
			if rec := st.Children[v.Swarm]; rec != nil {
				v.Parent.Status, v.Parent.Mutual = rec.Status, rec.Status != "retired"
			}
		}
	}
	for i := range v.Children {
		c := &v.Children[i]
		if st := other(c.Swarm.ID); st != nil {
			c.Swarm.Mutual, c.Swarm.Entries = st.Parent == v.Swarm && c.Status != "retired", st.Entries
		}
	}
}

// fedPolicy is a rules-6 swarm's federation policy with each knob's default resolved as the rules resolve it: a
// settle_rounds, pending_anchors or max_children of 0, or an absent anchor_standbys, is the default.
func fedPolicy(st *state.State) *FedPolicy {
	p := &FedPolicy{SettleRounds: state.DefaultSettleRounds, AnchorStandbys: st.AnchorStandbys(),
		PendingAnchors: state.DefaultPendingAnchors, MaxChildren: state.DefaultMaxChildren, Floor: st.FederationFloor()}
	if f := st.Policy.Federation; f != nil {
		if f.SettleRounds > 0 {
			p.SettleRounds = f.SettleRounds
		}
		if f.PendingAnchors > 0 {
			p.PendingAnchors = f.PendingAnchors
		}
		if f.MaxChildren > 0 {
			p.MaxChildren = f.MaxChildren
		}
	}
	return p
}

// fedAnchor is an anchor as the view gives it, with the times of its rounds.
func fedAnchor(a *state.ChildAnchor) *FedAnchor {
	if a == nil {
		return nil
	}
	return &FedAnchor{Size: a.Size, Root: a.Root, State: a.State, Tenure: a.Tenure, Entry: a.Entry, Round: a.Round,
		At: roundTime(a.Round), Settles: a.Settles, SettlesAt: roundTime(a.Settles)}
}

// fedSwarm names a swarm by id, with where this index follows it, and keeps its replica in links for its state to be
// read after. Call with x.mu held.
func (x *Index) fedSwarm(id string, links map[string]*bridge.Bridge) FedSwarm {
	s := FedSwarm{ID: id}
	if t := x.swarms[id]; t != nil && t.b != nil {
		s.Followed, s.Host, s.Handle, s.URL, s.Name = true, t.host, t.handle, t.cat.URL, clip(t.cat.Name, 200)
		links[id] = t.b
	}
	return s
}

// serveFederation answers GET /v1/swarms/{id}/federation, kept for the state it was read from, and for at most
// memoFresh past it, since what it says of the swarms it links changes with their own states.
func (x *Index) serveFederation(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ver, _, ok := x.swarmVersion(id)
	var e *memoEntry
	if ok {
		e, _ = x.memo("federation\x00"+id, ver, memoFresh, func() (any, int, error) {
			v, ok := x.Federation(id)
			if !ok {
				return nil, 0, ErrNotFound
			}
			return v, 5, nil
		})
	}
	if e == nil {
		http.Error(w, "not in this index", http.StatusNotFound)
		return
	}
	writeMemo(w, r, e)
}
