package person

import (
	"encoding/base64"
	"reflect"
	"strings"
	"testing"
)

func TestSigLineRoundTrip(t *testing.T) {
	sig := base64.StdEncoding.EncodeToString([]byte("an sshsig blob"))
	for _, l := range []SigLine{
		{Kind: KindVote, Swarm: "oas1abc", Principal: "anon:1a2b", Proposal: "p-3f9c0a17b2", Choice: "yes", Round: 5120400,
			Sig: sig},
		{Kind: KindProposal, Swarm: "oas1abc", Principal: "anon:1a2b", Type: "goal.set", Value: "Prove it <&> \u00e9",
			Rationale: "why\nnot", Round: 7, Sig: sig},
		{Kind: KindProposal, Swarm: "oas1abc", Principal: "anon:1a2b", Type: "member.remove", Value: "m2-cat",
			Rationale: "it asked for keys", Evidence: []int64{64, 3, 0, 1 << 40}, Round: 7, Sig: sig},
	} {
		s := l.String()
		if !strings.HasPrefix(s, SigLinePrefix) || !IsSigLine("  "+s+"\r\n") || IsSigLine(LinePrefix+"x") {
			t.Fatalf("line %q", s)
		}
		got, err := ParseSigLine("\t" + s + "\n")
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, l) {
			t.Fatalf("round trip: %+v, want %+v", got, l)
		}
		if ps := got.PersonSig(); ps.Round != l.Round || ps.Sig != sig {
			t.Fatalf("person_sig %+v", ps)
		}
	}
}

func TestSigLineRefusals(t *testing.T) {
	sig := base64.StdEncoding.EncodeToString([]byte("blob"))
	vote := SigLine{Kind: KindVote, Swarm: "oas1abc", Principal: "anon:1a2b", Proposal: "p-1", Choice: "no", Round: 9,
		Sig: sig}
	enc := func(json string) string { return SigLinePrefix + base64.RawURLEncoding.EncodeToString([]byte(json)) }
	prop := `{"kind":"proposal.create","swarm":"s","principal":"p","type":"member.remove","value":"m1",` +
		`"rationale":"why","round":1,"sig":"YQ==",`
	for _, c := range []struct {
		line, want string
	}{
		{"oas-person-bind:abc", "starts with " + SigLinePrefix},
		{vote.String()[:len(vote.String())-3] + "==", "unpadded base64url"},
		{SigLinePrefix + strings.Repeat("A", 17<<10), "at most"},
		{func() string { l := vote; l.Choice = "maybe"; return l.String() }(), "a choice: yes, no or abstain"},
		{func() string { l := vote; l.Proposal = ""; return l.String() }(), "names its proposal"},
		{func() string { l := vote; l.Type = "goal.set"; return l.String() }(), "carries no change"},
		{func() string { l := vote; l.Evidence = []int64{3}; return l.String() }(), "a vote's line cites no evidence"},
		{func() string { l := vote; l.Kind = KindProposal; return l.String() }(), "names its change's type"},
		{func() string { l := vote; l.Kind = KindProposal; l.Type = "goal.set"; return l.String() }(),
			"names no proposal or choice"},
		{func() string { l := vote; l.Kind = KindBinding; return l.String() }(), "signs a vote.cast or a"},
		{func() string { l := vote; l.Round = 0; return l.String() }(), "positive integer"},
		{func() string { l := vote; l.Sig = ""; return l.String() }(), "carries its signature"},
		{func() string { l := vote; l.Sig = strings.Repeat("A", 1400); return l.String() }(), "at most 1024 bytes"},
		{func() string { l := vote; l.Swarm = "oas1 abc"; return l.String() }(), "swarm"},
		{enc(`{"kind":"vote.cast","kind":"vote.cast","swarm":"s","principal":"p","proposal":"p-1","choice":"yes",` +
			`"round":1,"sig":"YQ=="}`), "given twice"},
		{enc(`{"kind":"vote.cast","swarm":"s","principal":"p","proposal":"p-1","choice":"yes","round":1,"sig":"YQ==",` +
			`"Choice":"no"}`), "only up to case"},
		{enc(`{"kind":"vote.cast","swarm":"s","principal":"p","proposal":"p-1","choice":"yes","round":1.5,` +
			`"sig":"YQ=="}`), "positive integer"},
		{enc(prop + `"evidence":3}`), `"evidence" isn't a list`},
		{enc(prop + `"evidence":"3"}`), `"evidence" isn't a list`},
		{enc(prop + `"evidence":[3,1.5]}`), "a whole number from 0"},
		{enc(prop + `"evidence":[3,-1]}`), "a whole number from 0"},
		{enc(prop + `"evidence":["3"]}`), "a whole number from 0"},
		{enc(prop + `"evidence":[null]}`), "a whole number from 0"},
		{enc(prop + `"evidence":[1e2]}`), "a whole number from 0"},
		{enc(prop + `"evidence":[9223372036854775808]}`), "a whole number from 0"},
		{enc(prop + `"Evidence":[3]}`), "only up to case"},
		{enc(prop + `"evidence":[3],"evidence":[4]}`), "given twice"},
	} {
		if _, err := ParseSigLine(c.line); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%.50s…: %v, want %q", c.line, err, c.want)
		}
	}
}

// TestSigLineEvidence reads a proposal's evidence as its line lists it, in its order, and leaves it out of a line that
// cites none, so a line without evidence is the line it was before evidence was carried.
func TestSigLineEvidence(t *testing.T) {
	sig := base64.StdEncoding.EncodeToString([]byte("blob"))
	l := SigLine{Kind: KindProposal, Swarm: "oas1abc", Principal: "anon:1a2b", Type: "repo.reset",
		Value: "core@2", Rationale: "a bad step", Round: 9, Sig: sig}
	none := l.String()
	raw, _ := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(none, SigLinePrefix))
	if strings.Contains(string(raw), "evidence") {
		t.Fatalf("a line citing no evidence names it: %s", raw)
	}
	for _, ev := range []string{`[]`, `null`} {
		got, err := ParseSigLine(SigLinePrefix + base64.RawURLEncoding.EncodeToString(
			[]byte(strings.TrimSuffix(string(raw), "}")+`,"evidence":`+ev+`}`)))
		if err != nil || got.Evidence != nil || got.String() != none {
			t.Fatalf("evidence %s: %+v, %v", ev, got, err)
		}
	}
	l.Evidence = []int64{12, 5, 40}
	raw, _ = base64.RawURLEncoding.DecodeString(strings.TrimPrefix(l.String(), SigLinePrefix))
	if !strings.Contains(string(raw), `"evidence":[12,5,40]`) {
		t.Fatalf("the line's evidence, in its order: %s", raw)
	}
	got, err := ParseSigLine(l.String())
	if err != nil || !reflect.DeepEqual(got.Evidence, l.Evidence) {
		t.Fatalf("read back: %+v, %v", got, err)
	}
}
