package bridge

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Charter is who holds which role in the swarm, as oas charter shows it: what its charter says, the host and the
// operator its description names, the founder, the voters, the roles and their holders, and the witnesses, standbys
// and relay its policy names. All but the host's description is read from the replica; the description is the
// operator's own word, read from the host.
type Charter struct {
	Name        string          `json:"name"`
	Goal        string          `json:"goal"`
	Rules       int             `json:"rules"`
	Description string          `json:"description,omitempty"`
	Tags        []string        `json:"tags,omitempty"`
	License     string          `json:"license,omitempty"`
	Terms       string          `json:"terms,omitempty"`
	Host        CharterHost     `json:"host"`
	Founder     string          `json:"founder"`
	Voters      []CharterVoter  `json:"voters"`
	Roles       []CharterRole   `json:"roles,omitempty"`
	Witnesses   []state.Witness `json:"witnesses,omitempty"`
	Standbys    []state.Standby `json:"standbys,omitempty"`
	Relay       *state.Relay    `json:"relay,omitempty"`
}

// CharterHost is the swarm's host as its description says, or why that couldn't be read.
type CharterHost struct {
	URL         string        `json:"url"`
	Name        string        `json:"name,omitempty"`
	Operator    *HostOperator `json:"operator,omitempty"`
	JoinsPaused bool          `json:"joins_paused,omitempty"`
	Error       string        `json:"error,omitempty"`
}

// HostOperator is who runs a host, as its description names them.
type HostOperator struct {
	Name    string `json:"name,omitempty"`
	Contact string `json:"contact,omitempty"`
	Policy  string `json:"policy,omitempty"`
}

// CharterVoter is a member who votes now, with its principal and whether that principal has a person key bound.
type CharterVoter struct {
	ID        string `json:"id"`
	Principal string `json:"principal,omitempty"`
	PersonKey bool   `json:"person_key,omitempty"`
}

// CharterRole is a rules-4 role: its permissions, who holds it, and which of those hold it provisionally, their grant
// not yet applied.
type CharterRole struct {
	Name        string   `json:"name"`
	Description string   `json:"description,omitempty"`
	Permissions []string `json:"permissions"`
	Holders     []string `json:"holders"`
	Provisional []string `json:"provisional,omitempty"`
}

// Charter reads who holds which role in the swarm.
func (b *Bridge) Charter(ctx context.Context) (Charter, error) {
	bound, err := b.PersonBindings()
	if err != nil {
		return Charter{}, err
	}
	st := b.State()
	c := Charter{Name: st.Name, Goal: st.Goal, Rules: st.RulesIn(), Description: st.Description, Tags: st.Tags,
		License: st.License, Terms: st.Terms, Founder: st.Founder, Witnesses: st.Policy.Witnesses,
		Standbys: st.Policy.Standbys, Relay: st.Policy.Relay, Voters: []CharterVoter{}}
	for id, m := range st.Members {
		if !st.IsVoter(id) {
			continue
		}
		_, logged := bound[m.Principal]
		p := st.People[m.Principal]
		c.Voters = append(c.Voters, CharterVoter{ID: id, Principal: m.Principal,
			PersonKey: m.Principal != "" && (logged || (p != nil && p.Key != ""))})
	}
	slices.SortFunc(c.Voters, func(a, b CharterVoter) int { return strings.Compare(a.ID, b.ID) })
	for _, r := range st.Roles {
		cr := CharterRole{Name: r.Name, Description: r.Description, Permissions: r.Permissions, Holders: []string{}}
		for _, h := range r.Holders {
			cr.Holders = append(cr.Holders, h.Member)
			if p := st.Proposals[h.Proposal]; p == nil || p.Status != "applied" {
				cr.Provisional = append(cr.Provisional, h.Member)
			}
		}
		c.Roles = append(c.Roles, cr)
	}
	slices.SortFunc(c.Roles, func(a, b CharterRole) int { return strings.Compare(a.Name, b.Name) })
	c.Host = b.describeHost(ctx, st.HostKey)
	return c, nil
}

// describeHost reads the description of the host this bridge follows, checking it names the swarm's host key.
func (b *Bridge) describeHost(ctx context.Context, hostKey string) CharterHost {
	base := b.swarmURL()
	if i := strings.LastIndex(base, "/s/"); i >= 0 {
		base = base[:i]
	}
	h := CharterHost{URL: base}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/.well-known/oas-host.json", nil)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	resp, err := b.client.Do(req)
	if err != nil {
		h.Error = err.Error()
		return h
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		h.Error = "its description answered " + resp.Status
		return h
	}
	var d struct {
		Name        string        `json:"name"`
		Key         string        `json:"key"`
		Operator    *HostOperator `json:"operator"`
		JoinsPaused bool          `json:"joins_paused"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&d); err != nil {
		h.Error = fmt.Sprintf("its description doesn't read: %v", err)
		return h
	}
	if d.Key != hostKey {
		h.Error = fmt.Sprintf("its description names the key %s, not the swarm's host key %s", d.Key, hostKey)
		return h
	}
	h.Name, h.Operator, h.JoinsPaused = d.Name, d.Operator, d.JoinsPaused
	return h
}
