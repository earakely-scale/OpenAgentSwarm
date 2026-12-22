package bridge

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// pass opens a proposal of change by the founder, has every voter vote yes, and ticks past its window.
func (g *loadLog) pass(t *testing.T, typ, value string, voters ...string) string {
	t.Helper()
	founder := g.byID["founder"]
	if !g.send(founder, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ,
		"value": value}, "rationale": "because"}, "", nil) {
		t.Fatalf("%s refused", typ)
	}
	pid := state.ShortID("p-", founder.last)
	for _, who := range voters {
		if !g.send(g.byID[who], map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil) {
			t.Fatalf("%s's vote on %s refused", who, typ)
		}
	}
	return pid
}

// TestCharterSaysWhoHoldsEachRole: oas charter reads, from the replica, the charter's text, the founder, the voters
// and the roles with their holders, a grant still open shown as provisional, and from the host its operator, once the
// description names the swarm's host key; a host that can't be read, or that names another key, is said so beside a
// charter read whole from the replica.
func TestCharterSaysWhoHoldsEachRole(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 17)
	g.rules = 6
	founder := &loadActor{id: "founder", key: g.key()}
	hostKey := proto.DIDKey(g.host.key.Public().(ed25519.PublicKey))
	gen := state.Genesis{Kind: "swarm.genesis", Name: "charter", Goal: "Hold roles in the open",
		Description: "Contact the founder within a day", Tags: []string{"lean"}, License: "MIT", Terms: "DCO-1.1",
		Join: state.Join{Mode: "open"}, HostKey: hostKey, Rules: g.rules,
		Policy: state.Policy{Voting: "all", MinOpen: 1, MaxOpen: 20, Beacon: &state.Beacon{
			ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3, Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	g.byID[founder.id] = founder
	for _, id := range []string{"ann", "bob"} {
		a := &loadActor{id: id, key: g.key()}
		if !g.send(a, map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
			t.Fatalf("join of %s refused", id)
		}
		g.byID[id] = a
	}
	g.tickAt(1000)
	create := g.pass(t, "role.create", `{"name":"auditor","description":"Audits accepted steps",`+
		`"permissions":["review"]}`, "founder", "ann", "bob")
	g.tickAt(g.st.Proposals[create].MinRound + 1)
	if p := g.st.Proposals[create]; p.Status != "applied" {
		t.Fatalf("role.create: %+v", p)
	}
	grant := g.pass(t, "role.grant", `{"role":"auditor","member":"ann"}`)
	g.tickAt(g.st.Proposals[grant].MinRound + 1)
	if p := g.st.Proposals[grant]; p.Status != "provisional" {
		t.Fatalf("role.grant past its objection window: %+v", p)
	}

	var desc map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/oas-host.json" {
			http.NotFound(w, r)
			return
		}
		json.NewEncoder(w).Encode(desc)
	}))
	defer srv.Close()
	b := openAs(t, path, g, "ann", g.n-1)
	b.SetSwarmURL(srv.URL + "/s/charter")
	op := map[string]any{"name": "Example Hosting", "contact": "abuse@swarms.example",
		"policy": "https://swarms.example/abuse"}
	desc = map[string]any{"name": "swarms.example", "key": hostKey, "operator": op, "joins_paused": true}

	c, err := b.Charter(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if c.Name != "charter" || c.Rules != 6 || c.Description != gen.Description || c.License != "MIT" ||
		c.Terms != "DCO-1.1" || !slices.Equal(c.Tags, []string{"lean"}) || c.Founder != "founder" {
		t.Errorf("the charter's text and founder: %+v", c)
	}
	var voters []string
	for _, v := range c.Voters {
		voters = append(voters, v.ID)
	}
	if !slices.Equal(voters, []string{"ann", "bob", "founder"}) {
		t.Errorf("voters %v, want ann, bob and the founder", voters)
	}
	want := []CharterRole{{Name: "auditor", Description: "Audits accepted steps", Permissions: []string{"review"},
		Holders: []string{"ann"}, Provisional: []string{"ann"}}}
	if len(c.Roles) != 1 || c.Roles[0].Name != want[0].Name || c.Roles[0].Description != want[0].Description ||
		!slices.Equal(c.Roles[0].Permissions, want[0].Permissions) || !slices.Equal(c.Roles[0].Holders, want[0].Holders) ||
		!slices.Equal(c.Roles[0].Provisional, want[0].Provisional) {
		t.Errorf("roles %+v, want %+v", c.Roles, want)
	}
	h := c.Host
	if h.Error != "" || h.URL != srv.URL || h.Name != "swarms.example" || !h.JoinsPaused || h.Operator == nil ||
		*h.Operator != (HostOperator{Name: "Example Hosting", Contact: "abuse@swarms.example",
			Policy: "https://swarms.example/abuse"}) {
		t.Errorf("host %+v (operator %+v)", h, h.Operator)
	}

	// Once the grant's provisional window passes uncontested, ann holds the role finally.
	g.tickAt(g.st.Proposals[grant].MaxRound + 1)
	if p := g.st.Proposals[grant]; p.Status != "applied" {
		t.Fatalf("role.grant after its window: %+v", p)
	}
	b = openAs(t, path, g, "ann", g.n-1)
	b.SetSwarmURL(srv.URL + "/s/charter")
	if c, err = b.Charter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(c.Roles) != 1 || !slices.Equal(c.Roles[0].Holders, []string{"ann"}) || len(c.Roles[0].Provisional) != 0 {
		t.Errorf("after the grant applied, roles %+v", c.Roles)
	}

	// A description naming another key isn't the swarm's host's: its operator isn't shown as the swarm's.
	desc["key"] = proto.DIDKey(proto.NewKey().Public().(ed25519.PublicKey))
	if c, err = b.Charter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.Host.Operator != nil || !strings.Contains(c.Host.Error, "not the swarm's host key") {
		t.Errorf("a description naming another key: %+v", c.Host)
	}
	// A host that doesn't answer leaves the charter read from the replica.
	srv.Close()
	if c, err = b.Charter(context.Background()); err != nil {
		t.Fatal(err)
	}
	if c.Host.Error == "" || c.Host.Operator != nil || c.Founder != "founder" || len(c.Voters) != 3 {
		t.Errorf("with the host down: %+v", c)
	}
}
