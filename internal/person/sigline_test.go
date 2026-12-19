package person

import (
	"encoding/base64"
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
	} {
		s := l.String()
		if !strings.HasPrefix(s, SigLinePrefix) || !IsSigLine("  "+s+"\r\n") || IsSigLine(LinePrefix+"x") {
			t.Fatalf("line %q", s)
		}
		got, err := ParseSigLine("\t" + s + "\n")
		if err != nil {
			t.Fatal(err)
		}
		if got != l {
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
	for _, c := range []struct {
		line, want string
	}{
		{"oas-person-bind:abc", "starts with " + SigLinePrefix},
		{vote.String()[:len(vote.String())-3] + "==", "unpadded base64url"},
		{SigLinePrefix + strings.Repeat("A", 17<<10), "at most"},
		{func() string { l := vote; l.Choice = "maybe"; return l.String() }(), "a choice: yes, no or abstain"},
		{func() string { l := vote; l.Proposal = ""; return l.String() }(), "names its proposal"},
		{func() string { l := vote; l.Type = "goal.set"; return l.String() }(), "carries no change"},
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
	} {
		if _, err := ParseSigLine(c.line); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%.50s…: %v, want %q", c.line, err, c.want)
		}
	}
}
