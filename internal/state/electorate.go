package state

import (
	"container/heap"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

// Under rules 5 the state map commits to the exit electorate (docs/rules-5/exit-certificates.md): the leaf "electorate"
// holds how many principals each of the exit rule's two counts holds and the root of a map with one leaf per principal
// the second count holds, its agents in the exit electorate with their keys. The leaf is derived, like the map itself:
// it is computed from the members, the round, the policy's dormancy_rounds and the rules, as the root is, and it is the
// one leaf not in the state's JSON. A deadline queue keeps it current at O(changes · log n) a root: members an entry
// marks are looked at again, and so are agents whose dormancy deadline the round reached; nobody else is.

// electorate is the rules-5 exit electorate's map and the queue of its agents' deadlines, kept in the root cache.
type electorate struct {
	tree     smt.Tree
	active   map[string]bool     // principals whose leaf names an agent that isn't early
	agents   map[string][]string // each principal's agents, every member that ever joined it, sorted
	of       map[string]string   // each agent's principal
	queue    deadlines
	round    uint64 // the round the electorate was settled at
	dormancy uint64
	vouching bool // whether vouching applied, which leaves unvouched principals out
	settled  int  // principals the last settle or build looked at again
}

// eligibility is whether an agent is in the exit electorate, and whether only the second count holds it (its last
// message came before the first tick, which the first count takes as round 0).
func (s *State) eligibility(id string) (in, early bool) {
	m := s.Members[id]
	if m == nil || !s.IsVoter(id) || (s.RulesIn() >= 4 && m.Custodial) || s.unvouched(m) {
		return false, false
	}
	if s.addRounds(m.LastActive, s.dormancy()) < s.Round {
		return m.LastActive == 0, true
	}
	return true, false
}

// deadline is the first round at which an agent in the electorate and in neither count's dormancy stops being so, and
// false when it never does or already has.
func (s *State) deadline(id string) (uint64, bool) {
	in, early := s.eligibility(id)
	if !in || early {
		return 0, false
	}
	d := s.addRounds(s.Members[id].LastActive, s.dormancy())
	if d == math.MaxUint64 {
		return 0, false
	}
	return d + 1, true
}

// electorateLeaf is a principal's agents in the exit electorate, sorted by id.
func (s *State) electorateLeaf(ids []string) []exitcert.Agent {
	var out []exitcert.Agent
	for _, id := range ids {
		if in, early := s.eligibility(id); in {
			out = append(out, exitcert.Agent{ID: id, Key: s.Members[id].Key, Early: early})
		}
	}
	return out
}

// settleElectorate brings the electorate up to the state: from scratch when there is none or its queue can't be
// followed, else the principals of the members marked since the last root and of the agents whose deadline came.
// dirty is the members marked; the caller clears it.
func (s *State) settleElectorate(e *electorate, dirty map[string]bool) *electorate {
	if e == nil || e.dormancy != s.dormancy() || s.Round < e.round || e.vouching != (s.VouchingOn() != nil) {
		return s.buildElectorate()
	}
	touched := map[string]bool{}
	for id := range dirty {
		m := s.Members[id]
		if m == nil { // a join undone
			e.queue.remove(id)
			if p, ok := e.of[id]; ok {
				ids := e.agents[p]
				i := slices.Index(ids, id)
				e.agents[p] = slices.Delete(ids, i, i+1)
				delete(e.of, id)
				touched[p] = true
			}
			continue
		}
		if _, ok := e.of[id]; !ok {
			e.agents[m.Principal] = insertSorted(e.agents[m.Principal], id)
			e.of[id] = m.Principal
		}
		e.queue.set(id, s)
		touched[m.Principal] = true
	}
	for e.queue.Len() > 0 && e.queue.items[0].at <= s.Round {
		id := e.queue.items[0].id
		e.queue.set(id, s)
		touched[s.Members[id].Principal] = true
	}
	for p := range touched {
		s.setElectorateLeaf(e, p)
	}
	e.round, e.settled = s.Round, len(touched)
	return e
}

func (s *State) buildElectorate() *electorate {
	e := &electorate{active: map[string]bool{}, agents: map[string][]string{}, of: map[string]string{},
		queue: deadlines{at: map[string]int{}}, round: s.Round, dormancy: s.dormancy(), vouching: s.VouchingOn() != nil}
	for id, m := range s.Members {
		e.agents[m.Principal] = append(e.agents[m.Principal], id)
		e.of[id] = m.Principal
		if d, ok := s.deadline(id); ok {
			e.queue.items = append(e.queue.items, deadline{id, d})
		}
	}
	for i, it := range e.queue.items {
		e.queue.at[it.id] = i
	}
	heap.Init(&e.queue)
	for p, ids := range e.agents {
		slices.Sort(ids)
		s.setElectorateLeaf(e, p)
	}
	e.settled = len(e.agents)
	return e
}

func (s *State) setElectorateLeaf(e *electorate, p string) {
	agents := s.electorateLeaf(e.agents[p])
	if len(agents) == 0 {
		e.tree.Delete(p)
		delete(e.active, p)
		return
	}
	e.tree.Set(p, exitcert.LeafValue(agents))
	e.active[p] = slices.ContainsFunc(agents, func(a exitcert.Agent) bool { return !a.Early })
	if !e.active[p] {
		delete(e.active, p)
	}
}

func (e *electorate) summary() exitcert.Summary {
	return exitcert.Summary{Active: len(e.active), Count: e.tree.Len(), Root: smt.FormatRoot(e.tree.Root())}
}

func insertSorted(ids []string, id string) []string {
	i, _ := slices.BinarySearch(ids, id)
	return slices.Insert(ids, i, id)
}

// deadlines is a min-heap of agents by the round they stop being active, indexed by agent so a deadline moves in place.
type deadline struct {
	id string
	at uint64
}

type deadlines struct {
	items []deadline
	at    map[string]int
}

func (q *deadlines) Len() int { return len(q.items) }
func (q *deadlines) Less(i, j int) bool {
	a, b := q.items[i], q.items[j]
	return a.at < b.at || (a.at == b.at && a.id < b.id)
}
func (q *deadlines) Swap(i, j int) {
	q.items[i], q.items[j] = q.items[j], q.items[i]
	q.at[q.items[i].id], q.at[q.items[j].id] = i, j
}
func (q *deadlines) Push(x any) {
	it := x.(deadline)
	q.at[it.id] = len(q.items)
	q.items = append(q.items, it)
}
func (q *deadlines) Pop() any {
	it := q.items[len(q.items)-1]
	q.items = q.items[:len(q.items)-1]
	delete(q.at, it.id)
	return it
}

// set puts an agent's deadline in the queue as the state now gives it, or takes the agent out if it has none.
func (q *deadlines) set(id string, s *State) {
	d, ok := s.deadline(id)
	i, queued := q.at[id]
	switch {
	case !ok && queued:
		heap.Remove(q, i)
	case !ok:
	case queued:
		q.items[i].at = d
		heap.Fix(q, i)
	default:
		heap.Push(q, deadline{id, d})
	}
}

func (q *deadlines) remove(id string) {
	if i, ok := q.at[id]; ok {
		heap.Remove(q, i)
	}
}

// ElectorateSummary is the electorate leaf of the state's map under rules 5, and false before.
func (s *State) ElectorateSummary() (exitcert.Summary, bool) {
	if !s.certified() {
		return exitcert.Summary{}, false
	}
	s.Root()
	return s.cache.smap.elect.summary(), true
}

// certified says the state map commits to the exit electorate: rules 5 on a replica that applies them (a test
// replaying as an older build, capRules or SupportRules, gets the root such a build computes).
func (s *State) certified() bool { return s.RulesIn() >= 5 && s.Supports() >= 5 && s.mapped() }

// ExitCertificate builds the certificate of an exit from this state, its base: of the signatures the exit rule counts
// here, one per principal (one the first count holds, where the principal has one), with the electorate leaf proved
// against this state's root and one proof of the signers' leaves. It is an error before rules 5 and when the
// signatures fall short of the rule.
func (s *State) ExitCertificate(x ExitStatement, sigs []proto.Message) (*exitcert.Certificate, error) {
	if !s.certified() {
		return nil, errors.New("only a state on rules 5 commits to its exit electorate")
	}
	s.Root()
	m := s.cache.smap
	e := m.elect
	signers := map[string]exitcert.Signer{}
	for _, msg := range sigs {
		meta, err := proto.Verify(msg)
		if err != nil || meta.Swarm != s.SwarmID {
			continue
		}
		sig, ok := exitcert.Signature(msg, x)
		mem := s.Members[meta.Author]
		if !ok || mem == nil || mem.Key != meta.Key {
			continue
		}
		agents := s.electorateLeaf(e.agents[mem.Principal])
		i := slices.IndexFunc(agents, func(a exitcert.Agent) bool { return a.ID == mem.ID })
		if i < 0 {
			continue
		}
		if have, ok := signers[mem.Principal]; ok && !have.Agents[have.Agent].Early {
			continue
		}
		signers[mem.Principal] = exitcert.Signer{Principal: mem.Principal, Agents: agents, Agent: i, Sig: sig}
	}
	c := &exitcert.Certificate{Statement: x}
	var principals []string
	for _, p := range slices.Sorted(maps.Keys(signers)) {
		c.Signers = append(c.Signers, signers[p])
		principals = append(principals, p)
	}
	sum := e.summary()
	n1 := 0
	for _, sg := range c.Signers {
		if !sg.Agents[sg.Agent].Early {
			n1++
		}
	}
	if !exitcert.Passes(sum, n1, len(c.Signers)) {
		return nil, fmt.Errorf("an exit needs two-thirds of %d voting principals; %d signed", sum.Count, len(c.Signers))
	}
	_, found, p := m.tree.Prove(exitcert.SummaryKey)
	if !found {
		return nil, errors.New("the state map holds no electorate leaf")
	}
	c.Electorate = exitcert.SummaryLeaf{Value: sum, Proof: p}
	_, mp, err := e.tree.ProveMulti(principals)
	if err != nil {
		return nil, err
	}
	c.Proof = mp
	return c, nil
}
