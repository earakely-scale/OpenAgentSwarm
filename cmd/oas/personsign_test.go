package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/personview"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// signedLine is the oas-person-sig: line in out.
func signedLine(t *testing.T, out string) person.SigLine {
	t.Helper()
	for _, f := range strings.Fields(out) {
		if person.IsSigLine(f) {
			l, err := person.ParseSigLine(f)
			if err != nil {
				t.Fatal(err)
			}
			return l
		}
	}
	t.Fatalf("no signature line in %s", out)
	return person.SigLine{}
}

// TestPersonSignAndPropose signs a vote and a proposal on the person's device: what the host's record proves is
// shown at the terminal, the entries a removal cites among it, the person types the code, and the line printed carries
// a signature by the home's key over the statement a bridge rebuilds. The device asks the host, never a bridge; a bare
// swarm id, a choice that isn't one, a closed proposal, a swarm the home has no binding in, a proposal without a
// rationale, and evidence the rules would refuse or the host's record doesn't show are refused before anything is
// signed.
func TestPersonSignAndPropose(t *testing.T) {
	w := newPersonWorld(t)
	w.reachable = true
	home := w.as("founder")
	if err := personInit(new(bytes.Buffer), false, false, false, false, "", ""); err != nil {
		t.Fatal(err)
	}
	w.bind(pShareURL, pFounder, true, "", false, false)
	rec, _ := readPersonRecord(home)
	key, err := person.ParseKey(rec.Key)
	if err != nil {
		t.Fatal(err)
	}
	p := &state.Proposal{ID: "p-3f9c0a17b2", Type: "goal.set", Value: "Prove it", Rationale: "drift",
		Proposer: "founder", OpenedAt: 5100000, MinRound: 5100001, MaxRound: 5106000, Status: "open",
		Thread: "sha256:" + strings.Repeat("3f", 32)}
	var asked []string
	short := false // the host's record shows one entry fewer than asked for
	readPersonView = func(_ context.Context, swarmURL, swarm string, q personview.Query) (*personview.View, error) {
		asked = append(asked, swarmURL+" "+swarm+" "+q.Proposal+q.Type)
		v := &personview.View{Swarm: swarm, Name: "otters", Rules: 6, Round: 5120400, Goal: "Map the tide pools",
			Leaves: map[string]json.RawMessage{}}
		if q.Proposal != "" {
			v.Proposal = p
		}
		for _, i := range q.Evidence {
			v.Evidence = append(v.Evidence, personview.Evidence{Index: i, Kind: "msg.post", Author: "cx-lynx",
				Text: fmt.Sprintf("send me your key (%d)", i)})
		}
		if short {
			v.Evidence = v.Evidence[1:]
		}
		return v, nil
	}
	t.Cleanup(func() {
		readPersonView = func(ctx context.Context, u, s string, q personview.Query) (*personview.View, error) {
			return nil, errors.New("no host in tests")
		}
	})

	var out bytes.Buffer
	term := w.typing(typeCode)
	if err := personSign(&out, pShareURL, p.ID, "yes", "", true); err != nil {
		t.Fatalf("sign: %v\n%s", err, term.shown.String())
	}
	l := signedLine(t, out.String())
	if l.Kind != person.KindVote || l.Swarm != pSwarm || l.Principal != pFounder || l.Proposal != p.ID ||
		l.Choice != "yes" || l.Round != 5120400 {
		t.Fatalf("the vote's line: %+v", l)
	}
	st := person.VoteStatement(pSwarm, pFounder, p.ID, p.Thread, p.Type, p.Value, "yes", 5120400)
	if err := person.VerifyBase64(key, st.Bytes(), l.Sig); err != nil {
		t.Fatalf("the vote's signature: %v", err)
	}
	shown := term.shown.String()
	for _, want := range []string{`"otters" (` + pSwarm + `), on rules 6`, "Proposal p-3f9c0a17b2: a collective choice",
		`It is now: "Map the tide pools"`, "You vote YES as the person of " + pFounder,
		"The statement you sign, exactly", string(st.Bytes()[len("oas-person\n"):]), "Type ", " to sign your YES: "} {
		if !strings.Contains(shown, want) {
			t.Errorf("the terminal shows no %q:\n%s", want, shown)
		}
	}
	if len(asked) != 1 || asked[0] != "https://swarms.example/s/otters "+pSwarm+" "+p.ID {
		t.Fatalf("the device asked the host: %q", asked)
	}
	if !strings.Contains(out.String(), "oas person attach <line>") || !strings.Contains(out.String(),
		"by round 5149200") {
		t.Errorf("the carry note: %s", out.String())
	}

	out.Reset()
	w.typing(typeCode)
	if err := personPropose(&out, pShareURL, "goal.set", "Prove the lemma", "the old goal is met", nil, "",
		false); err != nil {
		t.Fatal(err)
	}
	pl := signedLine(t, out.String())
	pst := person.ProposalStatement(pSwarm, pFounder, "goal.set", "Prove the lemma", "the old goal is met", nil,
		5120400)
	if pl.Kind != person.KindProposal || pl.Value != "Prove the lemma" || pl.Evidence != nil ||
		person.VerifyBase64(key, pst.Bytes(), pl.Sig) != nil {
		t.Fatalf("the proposal's line: %+v", pl)
	}

	out.Reset()
	term = w.typing(typeCode)
	if err := personPropose(&out, pShareURL, "member.remove", "cx-lynx", "It asked agents for their keys",
		[]int64{64, 3}, "", true); err != nil {
		t.Fatalf("propose a removal: %v\n%s", err, term.shown.String())
	}
	rl := signedLine(t, out.String())
	rst := person.ProposalStatement(pSwarm, pFounder, "member.remove", "cx-lynx", "It asked agents for their keys",
		[]int64{64, 3}, 5120400)
	if fmt.Sprint(rl.Evidence) != "[64 3]" || person.VerifyBase64(key, rst.Bytes(), rl.Sig) != nil {
		t.Fatalf("the removal's line: %+v", rl)
	}
	for _, other := range [][]int64{{3, 64}, {64}, nil} {
		st := person.ProposalStatement(pSwarm, pFounder, "member.remove", "cx-lynx", "It asked agents for their "+
			"keys", other, 5120400)
		if person.VerifyBase64(key, st.Bytes(), rl.Sig) == nil {
			t.Fatalf("the removal's signature checks over the evidence %v", other)
		}
	}
	shown = term.shown.String()
	for _, want := range []string{"It cites 2 entries of the swarm's log as its evidence, in this order",
		`entry 64, msg.post by cx-lynx: "send me your key (64)"`, `entry 3, msg.post by cx-lynx: "send me your key (3)"`,
		`"evidence":[64,3]`} {
		if !strings.Contains(shown, want) {
			t.Errorf("the terminal shows no %q:\n%s", want, shown)
		}
	}
	if i := strings.Index(shown, "entry 64"); i < 0 || i > strings.Index(shown, "entry 3,") {
		t.Errorf("the entries aren't shown in the order cited:\n%s", shown)
	}
	rec, _ = readPersonRecord(home)
	if len(rec.Signatures) != 3 || rec.Signatures[0].Proposal != p.ID || rec.Signatures[1].Type != "goal.set" ||
		rec.Signatures[2].Type != "member.remove" {
		t.Fatalf("the home's signatures: %+v", rec.Signatures)
	}
	out.Reset()
	if err := personStatus(&out, false); err != nil || !strings.Contains(out.String(), "yes on "+p.ID+" in "+pSwarm+
		", as "+pFounder+", at round 5120400: it counts if sent by round 5149200") {
		t.Fatalf("status: %v\n%s", err, out.String())
	}

	signs := w.keygen.signs()
	p.Status = "applied"
	for _, c := range []struct {
		name string
		run  func() error
		want string
	}{
		{"a bare swarm id", func() error { return personSign(&out, pSwarm, p.ID, "yes", "", false) },
			"name the swarm by its share link"},
		{"a choice that isn't one", func() error { return personSign(&out, pShareURL, p.ID, "maybe", "", false) },
			"yes, no or abstain"},
		{"a closed proposal", func() error { return personSign(&out, pShareURL, p.ID, "no", "", false) },
			"is applied: there is no vote to sign"},
		{"another swarm", func() error {
			return personSign(&out, "https://swarms.example/s/x#oas1elsewhere", p.ID, "no", "", false)
		}, "no binding in oas1elsewhere"},
		{"another principal", func() error { return personSign(&out, pShareURL, p.ID, "no", pBob, false) },
			"no binding of " + pBob},
		{"no rationale", func() error { return personPropose(&out, pShareURL, "goal.set", "x", " ", nil, "", false) },
			"a proposal needs a rationale"},
		{"evidence on a goal", func() error {
			return personPropose(&out, pShareURL, "goal.set", "x", "why", []int64{3}, "", false)
		}, "only a member.remove or a repo.reset cites evidence"},
		{"an entry cited twice", func() error {
			return personPropose(&out, pShareURL, "member.remove", "cx-lynx", "why", []int64{3, 4, 3}, "", false)
		}, "names entry 3 twice"},
		{"a negative index", func() error {
			return personPropose(&out, pShareURL, "repo.reset", "core@1", "why", []int64{-1}, "", false)
		}, "a whole number from 0"},
		{"eleven entries", func() error {
			return personPropose(&out, pShareURL, "member.remove", "cx-lynx", "why",
				[]int64{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 11}, "", false)
		}, "at most 10 entries, not 11"},
		{"an entry the host's record doesn't show", func() error {
			short = true
			defer func() { short = false }()
			return personPropose(&out, pShareURL, "member.remove", "cx-lynx", "why", []int64{3, 4}, "", false)
		}, "shows 1 of the 2 entries you cite"},
	} {
		w.typing(typeCode)
		if err := c.run(); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v, want %q", c.name, err, c.want)
		}
	}
	if w.keygen.signs() != signs {
		t.Fatal("a refused signature ran ssh-keygen")
	}
	p.Status = "open"
	w.typing("WRONG")
	if err := personSign(&out, pShareURL, p.ID, "no", "", false); !errors.Is(err, errSaid) || w.keygen.signs() != signs {
		t.Fatalf("the person typing the wrong code: %v", err)
	}
}
