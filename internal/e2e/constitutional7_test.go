package e2e

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/index"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/personview"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestConstitutionalVoteThroughTheHost is a swarm on rules 7 whose three people bind, the founder's the root and the
// others admitted by it. The founder's person opens a person.unbind of carol's principal with a signature its
// membership attaches, and the founder and bob, its seats, vote on it only through their persons' signatures: bob's
// agent can't vote, nor overturn bob's person's no, which only the person's later signature replaces. Two yes votes
// of two seats meet the late quorum, and the unbind applies at min_round, a day after it opened, by rules 7's
// constants, whatever the policy says.
func TestConstitutionalVoteThroughTheHost(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	round, drandURL := steppedDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Voting: "all", MinOpen: 1, MaxOpen: 6000,
		Windows: map[string]state.Window{"goal.set": {Min: 1, Max: 6000}}}, 7)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	carol := joined(t, ctx, url, id, "carol", r.url, t.TempDir())
	for _, b := range []*bridge.Bridge{bob, carol} {
		goWait(t, ctx, func(ctx context.Context) { b.Serve(ctx) })
	}
	fc, bc, cc := bridge.NewClient(fb.Dir), bridge.NewClient(bob.Dir), bridge.NewClient(carol.Dir)
	waitFor(t, "the bridges to answer, with bob and carol members", func() bool {
		return fc.Alive(ctx) && bc.Alive(ctx) && cc.Alive(ctx) && len(fb.State().Members) == 3 &&
			len(bob.State().Members) == 3
	})
	principal := func(agent string) string { return fb.State().Members[agent].Principal }
	fp, bp, cp := principal("founder"), principal("bob"), principal("carol")

	root := persontest.Ed25519(persontest.Seed("e2e constitutional root"))
	bobKey := persontest.Ed25519(persontest.Seed("e2e constitutional bob"))
	carolKey := persontest.Ed25519(persontest.Seed("e2e constitutional carol"))
	bind := func(c *bridge.Client, l person.Line, by ...persontest.Signer) {
		for _, s := range by {
			l.Action.Sigs = append(l.Action.Sigs, s.BindingSig(l.Statement()))
		}
		if err := c.Call(ctx, "/person-key", map[string]any{"line": l.String()}, nil); err != nil {
			t.Fatalf("binding %s: %v", l.Principal, err)
		}
	}
	bind(fc, person.Line{Swarm: id, Principal: fp, Action: person.Action{Key: root.Key.String()}}, root)
	waitFor(t, "the root bound", func() bool { return bob.State().People[fp] != nil })
	for _, c := range []struct {
		client *bridge.Client
		p      string
		key    persontest.Signer
	}{{bc, bp, bobKey}, {cc, cp, carolKey}} {
		bind(c.client, person.Line{Swarm: id, Principal: c.p, Admitter: root.Key.String(),
			Action: person.Action{Key: c.key.Key.String(), AdmittedBy: fp}}, c.key, root)
	}
	waitFor(t, "three people bound on both replicas", func() bool {
		return len(fb.State().People) == 3 && len(bob.State().People) == 3
	})

	// The founder's person opens the unbind; its membership carries the signature.
	r0 := fb.State().Round
	const why = "carol's person has lost the key's device"
	open := person.SigLine{Kind: person.KindProposal, Swarm: id, Principal: fp, Type: "person.unbind", Value: cp,
		Rationale: why, Round: r0}
	open.Sig = root.SignStatement(person.ProposalStatement(id, fp, "person.unbind", cp, why, nil, r0))
	var opened struct {
		ID       string `json:"id"`
		Proposal string `json:"proposal"`
	}
	if err := fc.Call(ctx, "/person-sig", map[string]any{"line": open.String()}, &opened); err != nil {
		t.Fatal(err)
	}
	pid := opened.Proposal
	waitFor(t, "the unbind open on bob's replica", func() bool { return bob.State().Proposals[pid] != nil })
	var shown string
	waitFor(t, "a device reading the unbind through the host", func() bool {
		v, err := personview.Read(ctx, &http.Client{Timeout: 10 * time.Second}, url, id, personview.Query{Proposal: pid})
		if err == nil {
			shown = personview.Render(v, personview.Act{Principal: bp, Choice: "yes"})
		}
		return err == nil
	})
	if !strings.Contains(shown, "Unbind the person key of "+cp) || !strings.Contains(shown, "  Its agents: carol.\n") ||
		!strings.Contains(shown, "admitted by the person of "+fp) {
		t.Fatalf("the device shows the unbind as:\n%s", shown)
	}
	p := fb.State().Proposals[pid]
	if p.Status != "open" || !p.ProposerSigned || !slices.Equal(p.Electorate, []string{"bob", "founder"}) ||
		!slices.Equal(p.PersonSeats, p.Electorate) || p.MinRound != p.OpenedAt+state.DayRounds ||
		p.MaxRound != p.OpenedAt+state.WeekRounds {
		t.Fatalf("the unbind as it opened: %+v", p)
	}

	vote := func(c *bridge.Client, s persontest.Signer, pr, choice string, at uint64) error {
		q := fb.State().Proposals[pid]
		l := person.SigLine{Kind: person.KindVote, Swarm: id, Principal: pr, Proposal: pid, Choice: choice, Round: at}
		l.Sig = s.SignStatement(person.VoteStatement(id, pr, q.ID, q.Thread, q.Type, q.Value, choice, at))
		return c.Call(ctx, "/person-sig", map[string]any{"line": l.String()}, nil)
	}
	agentVote := func(choice string) error {
		_, err := bob.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": choice}, "", nil, "")
		return err
	}
	if err := agentVote("yes"); err == nil || !strings.Contains(err.Error(), "counts only with its person's signature") {
		t.Fatalf("bob's agent voted on its own: %v", err)
	}
	if err := vote(bc, bobKey, bp, "no", r0); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "bob's person's no counted", func() bool { return fb.State().Proposals[pid].Votes["bob"] == "no" })
	if err := agentVote("yes"); err == nil || !strings.Contains(err.Error(), "counts only with its person's signature") {
		t.Fatalf("bob's agent overturned its person's vote: %v", err)
	}
	if err := vote(bc, bobKey, bp, "yes", r0); err == nil || !strings.Contains(err.Error(), "greater round") {
		t.Fatalf("a signature at the counted one's round replaced it: %v", err)
	}
	tickTo(t, ctx, round, r0+10, fb, fb, bob)
	if err := vote(bc, bobKey, bp, "yes", r0+10); err != nil {
		t.Fatal(err)
	}
	if err := vote(fc, root, fp, "yes", r0+10); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both yes votes counted on both replicas", func() bool {
		for _, b := range []*bridge.Bridge{fb, bob} {
			q := b.State().Proposals[pid]
			if q.Votes["bob"] != "yes" || q.Votes["founder"] != "yes" {
				return false
			}
		}
		return true
	})
	p = fb.State().Proposals[pid]
	for _, seat := range []string{"bob", "founder"} {
		k := map[string]persontest.Signer{"bob": bobKey, "founder": root}[seat]
		if sv := p.Signed[seat]; sv.Round != r0+10 || sv.Key != k.Key.Fingerprint() {
			t.Fatalf("%s's counted vote is signed %+v", seat, sv)
		}
	}
	if p.QuorumRound == 0 || p.Rule != "people" {
		t.Fatalf("two yes of two seats: rule %q, quorum round %d", p.Rule, p.QuorumRound)
	}

	tickTo(t, ctx, round, p.MinRound-1, fb, fb, bob)
	if s := fb.State().Proposals[pid].Status; s != "open" {
		t.Fatalf("the unbind is %s before min_round", s)
	}
	tickTo(t, ctx, round, p.MinRound, fb, fb, bob)
	waitFor(t, "the unbind applied on both replicas", func() bool {
		return fb.State().Proposals[pid].Status == "applied" && bob.State().Proposals[pid].Status == "applied"
	})
	st := fb.State()
	if st.People[cp] != nil || st.People[bp] == nil || st.People[fp] == nil {
		t.Fatalf("the people after the unbind: %+v", st.People)
	}
	if k := st.PersonKeys[carolKey.Key.Fingerprint()]; k == nil || k.Retired == nil {
		t.Fatalf("carol's key after the unbind: %+v", k)
	}
	signed := 0
	for _, e := range fb.Entries(0, 1<<20) {
		if strings.Contains(string(e.Raw), `"person_sig":{`) {
			if e.Refused {
				t.Fatalf("the replica refused a person-signed entry: %s", e.Raw)
			}
			signed++
		}
	}
	if signed != 4 {
		t.Fatalf("%d person-signed entries logged, want the proposal and three votes", signed)
	}

	// An index following the swarm tallies the unbind from its state: its two person seats, their signed yes votes, its
	// proposer's signature and the people rule's decision, each counted vote with the signature the state holds, which
	// the index read in its entry.
	x := index.New(filepath.Join(t.TempDir(), "index"), func() ([]string, error) { return []string{r.url}, nil })
	x.Refresh, x.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
	x.Clock = func() uint64 { return 0 }
	goWait(t, ctx, func(ctx context.Context) { x.Run(ctx) })
	api := httptest.NewServer(x.Handler())
	t.Cleanup(api.Close)
	var d index.ProposalDetail
	waitForWithin(t, "the index to tally the unbind", 30*time.Second, func() bool {
		resp, err := http.Get(api.URL + "/v1/swarms/" + id + "/proposals/" + pid)
		if err != nil {
			return false
		}
		defer resp.Body.Close()
		d = index.ProposalDetail{}
		return resp.StatusCode == http.StatusOK && json.NewDecoder(resp.Body).Decode(&d) == nil && d.People != nil &&
			d.People.DecidedBy != ""
	})
	p = st.Proposals[pid]
	want := index.ProposalPeople{Constitutional: true, ProposedByPerson: true, Seats: 2, Yes: 2, DecidedBy: "people",
		CheckedBy: "rules"}
	if len(p.PersonSeats) != 2 || !p.ProposerSigned || *d.People != want {
		t.Fatalf("the index tallied %+v, want %+v; the state's seats %v", *d.People, want, p.PersonSeats)
	}
	for _, v := range d.Votes {
		sv, ok := p.Signed[v.Member]
		if ok != (v.Person != nil) || ok && (v.Person.Key != sv.Key || v.Person.Round != sv.Round || v.Person.Entry == 0) {
			t.Fatalf("%s's vote shows %+v; the state holds %+v", v.Member, v.Person, sv)
		}
	}
}
