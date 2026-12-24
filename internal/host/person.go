package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// PersonLeaves are the leaves a person's tool shows beside the keys, in this order, before a proposal's own.
var PersonLeaves = []string{"swarm", "name", "rules", "round", "goal"}

// maxPersonValue is the most a change's value may weigh in a person record's query, for oas person propose.
const maxPersonValue = 16 << 10

// PersonMinRules is the first rules a person record is served on: the first whose checkpoints carry the state map's
// root, which the record's leaves prove against.
const PersonMinRules = 4

// PersonRecord is what a swarm's host serves, from rules 4, for a person's device to sign a vote or a proposal on its
// own reading of the swarm, not its agent's (docs/governance/constitutional.md, "The signing flow"): the checkpoint
// they prove against, the anchor leaves that name the swarm's keys, the leaves PersonLeaves names, for a proposal
// proposals/<id> and the proposal.create entry that opened it, and the leaves its change writes (PersonContext), the
// genesis, the handovers after the request's since, so the device follows the swarm's keys from its genesis as a
// child's bridge follows its parent, and the entries a proposal about to be signed cites as its evidence, each with the
// proof that the checkpoint's log holds it. It holds the swarm's state and an entry's bytes, so it is served as the
// state and the entries are: to anyone for an open swarm, and only to a signed-in member for one that takes a
// password, which a device, holding no member key, can't read.
type PersonRecord struct {
	Checkpoint string        `json:"checkpoint"`
	Leaves     []fed.Leaf    `json:"leaves"`
	State      []fed.Leaf    `json:"state"`
	Entry      *Entry        `json:"entry,omitempty"`
	Genesis    proto.Message `json:"genesis"`
	Handovers  []Handover    `json:"handovers,omitempty"`
	Evidence   []ProvedEntry `json:"evidence,omitempty"`
}

// ProvedEntry is a log entry with the RFC 6962 proof that the log of the record's checkpoint holds it at its index.
type ProvedEntry struct {
	Entry
	Inclusion sumtlog.RecordProof `json:"inclusion"`
}

// personEvidence reads a person record's evidence query: log indexes, comma-separated, at most state.MaxEvidence,
// each below size, the checkpoint's.
func personEvidence(q string, size int64) ([]int64, error) {
	if q == "" {
		return nil, nil
	}
	parts := strings.Split(q, ",")
	if len(parts) > state.MaxEvidence {
		return nil, fmt.Errorf("evidence names at most %d entries here, not %d", state.MaxEvidence, len(parts))
	}
	out := make([]int64, 0, len(parts))
	for _, p := range parts {
		i, err := strconv.ParseInt(p, 10, 64)
		if err != nil || i < 0 || i >= size || strconv.FormatInt(i, 10) != p {
			return nil, fmt.Errorf("evidence %q isn't an entry of the log the checkpoint covers, 0 to %d", p, size-1)
		}
		out = append(out, i)
	}
	return out, nil
}

// PersonContext are the leaves a change of typ to value writes, beyond PersonLeaves and the anchor leaves, for a
// person's tool to show what it changes from: a charter's fields, the role, member, repository, child or person it
// names, and for a checker.permit the repository, the task and the policy that holds the floor.
func PersonContext(typ, value string) []string {
	var v struct {
		Name   string `json:"name"`
		Role   string `json:"role"`
		Member string `json:"member"`
		Child  string `json:"child"`
	}
	_ = json.Unmarshal([]byte(value), &v)
	switch typ {
	case "charter.set":
		return []string{"description", "tags", "license", "terms"}
	case "role.create", "role.update":
		return nonEmpty("roles/", v.Name)
	case "role.delete":
		return nonEmpty("roles/", value)
	case "role.grant", "role.revoke":
		if v.Role == "voter" {
			return nonEmpty("members/", v.Member)
		}
		return append(nonEmpty("roles/", v.Role), nonEmpty("members/", v.Member)...)
	case "member.describe":
		return nonEmpty("members/", v.Member)
	case "member.remove", "member.admit":
		return nonEmpty("members/", value)
	case "person.unbind":
		return nonEmpty("people/", value)
	case "rules.set":
		return []string{"upgrade"}
	case "repo.reset":
		name, _, _ := strings.Cut(value, "@")
		return nonEmpty("repos/", name)
	case "checker.permit":
		repo, task := state.PermitTarget(value)
		if repo == "" || task == "" {
			return nil
		}
		return []string{"repos/" + repo, "tasks/" + task, "policy"}
	case "child.retire":
		return nonEmpty("children/", value)
	case "child.rebind", "child.adopt":
		return nonEmpty("children/", v.Child)
	}
	return nil
}

// maxPersonAgents is the most agents of one principal a person.unbind's record proves.
const maxPersonAgents = 32

// principalAgents are the members whose principal is p, sorted, at most maxPersonAgents, for a person.unbind's record
// to name: the device checks each leaf's principal, so a host can leave an agent out but can't add another's.
func (s *Swarm) principalAgents(p string) []string {
	s.mu.Lock()
	var out []string
	for id, m := range s.st.Members {
		if m.Principal == p {
			out = append(out, id)
		}
	}
	s.mu.Unlock()
	slices.Sort(out)
	return out[:min(len(out), maxPersonAgents)]
}

func nonEmpty(prefix, id string) []string {
	if id == "" || len(id) > 200 || strings.ContainsAny(id, "/\n") {
		return nil
	}
	return []string{prefix + id}
}

// GenesisKeys are the anchor keys a swarm's genesis names, once the genesis checks as the swarm's own: signed, and the
// message whose id the swarm's id is.
func GenesisKeys(g proto.Message, swarm string) (fed.Keys, error) {
	if _, err := proto.Verify(g); err != nil {
		return fed.Keys{}, fmt.Errorf("the genesis: %w", err)
	}
	id, _, err := proto.ID(g)
	if err != nil || proto.SwarmIDFromGenesis(id) != swarm {
		return fed.Keys{}, fmt.Errorf("the host served a genesis that isn't swarm %s's", swarm)
	}
	act, ok := g.Action()
	if !ok {
		return fed.Keys{}, errors.New("the genesis carries no action")
	}
	gen, err := state.DecodeGenesis(act)
	if err != nil {
		return fed.Keys{}, err
	}
	k := fed.Keys{HostKey: gen.HostKey, WitnessQuorum: gen.Policy.WitnessQuorum}
	for _, w := range gen.Policy.Witnesses {
		k.Witnesses = append(k.Witnesses, fed.Witness{Name: w.Name, VKey: w.VKey})
	}
	for _, s := range gen.Policy.Standbys {
		k.Standbys = append(k.Standbys, fed.Standby{Name: s.Name, Key: s.Key, VKey: s.VKey})
	}
	return k, nil
}

// person serves PersonRecord for the proposal the query names, or for a change it names by type and value, which
// oas person propose shows before the proposal exists, with the entries it cites (evidence). It has the host sign a
// checkpoint first, as GET checkpoint does, so a proposal opened a moment ago is in the map it proves against; a swarm
// the host handed on (Retire) is served as it stood.
func (h *Host) person(w http.ResponseWriter, r *http.Request, s *Swarm) {
	q := r.URL.Query()
	id, typ, value := q.Get("proposal"), q.Get("type"), q.Get("value")
	if len(value) > maxPersonValue {
		http.Error(w, fmt.Sprintf("a change's value is at most %d bytes here", maxPersonValue), http.StatusBadRequest)
		return
	}
	if !s.retired.Load() {
		_, _ = s.checkpoint(s.nsubs.Load() > batchAbove)
	}
	k, hos, ok := servedToAnyone(w, r, s, PersonMinRules)
	if !ok {
		return
	}
	ev, err := personEvidence(q.Get("evidence"), k.m.Size)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	out := PersonRecord{Checkpoint: string(k.note), Handovers: hos}
	for _, i := range ev {
		e, err := s.entry(i)
		if err == nil {
			var proof sumtlog.RecordProof
			if proof, err = s.log.InclusionProof(k.m.Size, i); err == nil {
				out.Evidence = append(out.Evidence, ProvedEntry{Entry: e, Inclusion: proof})
			}
		}
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	for _, key := range fed.AnchorLeaves {
		out.Leaves = append(out.Leaves, leafOf(k.m.Prove(key)))
	}
	keys := slices.Clone(PersonLeaves)
	if id != "" {
		l := leafOf(k.m.Prove("proposals/" + id))
		var p state.Proposal
		if l.Value != nil && json.Unmarshal(l.Value, &p) == nil {
			typ, value = p.Type, p.Value
			if p.OpenedEntry > 0 {
				e, err := s.entry(p.OpenedEntry)
				if err != nil {
					http.Error(w, err.Error(), http.StatusInternalServerError)
					return
				}
				out.Entry = &e
			}
		}
		keys = append(keys, "proposals/"+id)
	}
	ctx := PersonContext(typ, value)
	if typ == "person.unbind" && len(ctx) > 0 {
		for _, id := range s.principalAgents(value) {
			ctx = append(ctx, "members/"+id)
		}
	}
	for _, key := range ctx {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		out.State = append(out.State, leafOf(k.m.Prove(key)))
	}
	e, err := s.entry(0)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := json.Unmarshal(e.Message, &out.Genesis); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, out)
}
