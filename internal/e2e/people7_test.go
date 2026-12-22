package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestBindingsLoggedAgainAtRules7 is a rules-6 swarm whose people bind before it votes itself onto rules 7: the
// founder's person binds the root with a recovery key, bob's person is admitted by it and then adds a recovery key.
// Rules 6 keeps the bindings unread, and the index reads them from the log. Once rules 7 activates, each principal's
// bridge logs its bindings again by itself, bob's admission only after the root is bound again, so none is refused, and
// the state's people are what the index read before the upgrade.
func TestBindingsLoggedAgainAtRules7(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Windows: map[string]state.Window{"rules.set": {Min: 1, Max: 6000}}}, 6)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { bob.Serve(ctx) })
	fc, bc := bridge.NewClient(fb.Dir), bridge.NewClient(bob.Dir)
	waitFor(t, "both bridges to answer, with bob a member", func() bool {
		return fc.Alive(ctx) && bc.Alive(ctx) && fb.State().Members["bob"] != nil && bob.State().Members["bob"] != nil
	})
	founderPrincipal, bobPrincipal := fb.State().Members["founder"].Principal, fb.State().Members["bob"].Principal

	root := persontest.Ed25519(persontest.Seed("e2e rules 7 root"))
	recovery := persontest.Ed25519(persontest.Seed("e2e rules 7 root recovery"))
	bobKey := persontest.Ed25519(persontest.Seed("e2e rules 7 bob"))
	bobRec := persontest.Ed25519(persontest.Seed("e2e rules 7 bob recovery"))
	sign := func(l person.Line, by ...persontest.Signer) string {
		for _, s := range by {
			l.Action.Sigs = append(l.Action.Sigs, s.BindingSig(l.Statement()))
		}
		return l.String()
	}
	for _, c := range []struct {
		client *bridge.Client
		line   string
	}{
		{fc, sign(person.Line{Swarm: id, Principal: founderPrincipal,
			Action: person.Action{Key: root.Key.String(), Recovery: recovery.Key.String()}}, root, recovery)},
		{bc, sign(person.Line{Swarm: id, Principal: bobPrincipal, Admitter: root.Key.String(),
			Action: person.Action{Key: bobKey.Key.String(), AdmittedBy: founderPrincipal}}, bobKey, root)},
		{bc, sign(person.Line{Swarm: id, Principal: bobPrincipal, Previous: person.Binding{Key: bobKey.Key.String()},
			Action: person.Action{Key: bobKey.Key.String(), Recovery: bobRec.Key.String()}}, bobRec, bobKey)},
	} {
		if err := c.client.Call(ctx, "/person-key", map[string]any{"line": c.line}, nil); err != nil {
			t.Fatalf("attaching %.60s…: %v", c.line, err)
		}
	}
	waitFor(t, "both replicas to hold the bindings", func() bool {
		return bindingEntries(fb, 0) == 3 && bindingEntries(bob, 0) == 3
	})
	held := fb.EntryCount()
	if st := fb.State(); st.People != nil || st.PersonKeys != nil {
		t.Fatalf("rules 6 read a binding: %+v, %+v", st.People, st.PersonKeys)
	}

	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	x.Clock = func() uint64 { return 0 }
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	api := httptest.NewServer(x.Handler())
	t.Cleanup(api.Close)
	get := func(path string, v any) bool {
		resp, err := http.Get(api.URL + path)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(v) == nil
	}
	var read *index.People
	// Two people show once bob's admission is read, before the recovery key he adds after it: the index's replay must
	// first have passed every entry the replicas held.
	waitForWithin(t, "the index to read both people", 30*time.Second, func() bool {
		var log index.PeopleLog
		var d index.Detail
		if !get("/v1/swarms/"+id+"/people", &log) || log.Entries < held || !get("/v1/swarms/"+id, &d) {
			return false
		}
		read = d.People
		return read != nil && !read.Reading && len(read.Persons) == 2
	})

	activated := fb.EntryCount()
	pid := state.ShortID("p-", sendThrough(t, ctx, fb, map[string]any{"oas": "proposal.create",
		"change": map[string]string{"type": "rules.set", "value": "7"}}, "rules 7").ID)
	sendThrough(t, ctx, fb, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	waitFor(t, "rules 7 to be scheduled", func() bool { return fb.State().SupportDue("founder") == 7 })
	// What the founder's bridge sends by itself on its next renewal: the only voter's support activates rules 7.
	sendThrough(t, ctx, fb, map[string]any{"oas": "rules.support", "version": 7}, "")
	waitFor(t, "rules 7 on both replicas", func() bool {
		return fb.State().RulesIn() == 7 && bob.State().RulesIn() == 7
	})

	waitForWithin(t, "the bindings logged again", 30*time.Second, func() bool {
		return len(fb.State().People) == 2 && len(bob.State().People) == 2 &&
			fb.State().People[bobPrincipal].Recovery != "" && bob.State().People[bobPrincipal].Recovery != ""
	})
	for _, b := range []*bridge.Bridge{fb, bob} {
		for _, e := range b.Entries(activated, 1<<20) {
			if strings.Contains(string(e.Raw), `"oas":"principal.person_key"`) && e.Refused {
				t.Fatalf("%s's replica refused a binding logged again: %s", b.Agent(), e.Raw)
			}
		}
	}
	if n := bindingEntries(fb, activated); n != 3 {
		t.Fatalf("%d bindings logged after the vote, want the 3 logged before, once each", n)
	}
	st := fb.State()
	if len(st.People) != len(read.Persons) || len(st.PersonKeys) != 4 {
		t.Fatalf("the state's people %+v and keys %+v, the index read %+v", st.People, st.PersonKeys, read.Persons)
	}
	for _, p := range read.Persons {
		got := st.People[p.Principal]
		if got == nil {
			t.Fatalf("the state holds no binding of %s, which the index read", p.Principal)
		}
		k, err := person.ParseKey(got.Key)
		if err != nil || k.Fingerprint() != p.Key || (got.Recovery != "") != p.Recovery ||
			got.AdmittedBy != p.AdmittedBy {
			t.Fatalf("the state's binding of %s is %+v; the index read %+v", p.Principal, got, p)
		}
	}
	if st.People[bobPrincipal].AdmittedBy != founderPrincipal || st.People[founderPrincipal].AdmittedBy != "" {
		t.Fatalf("who admitted whom: %+v", st.People)
	}

	// The index now reads the people as the rules hold them, and says so.
	var now *index.People
	waitForWithin(t, "the index to read the people the rules hold", 30*time.Second, func() bool {
		resp, err := http.Get(api.URL + "/v1/swarms/" + id)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		var d index.Detail
		if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&d) != nil || d.People == nil {
			return false
		}
		now = d.People
		return !now.Reading && now.CheckedBy == "rules" && len(now.Persons) == 2 && now.Root == founderPrincipal
	})
	for _, p := range now.Persons {
		got := st.People[p.Principal]
		k, err := person.ParseKey(got.Key)
		if err != nil || k.Fingerprint() != p.Key || (got.Recovery != "") != p.Recovery || got.AdmittedBy != p.AdmittedBy {
			t.Fatalf("under rules 7 the index reads %+v; the state's binding of %s is %+v", p, p.Principal, got)
		}
	}
}

// bindingEntries counts the principal.person_key entries b's replica holds from index from.
func bindingEntries(b *bridge.Bridge, from int64) int {
	n := 0
	for _, e := range b.Entries(from, 1<<20) {
		if strings.Contains(string(e.Raw), `"oas":"principal.person_key"`) {
			n++
		}
	}
	return n
}
