package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/personview"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// personSignature is a vote or a proposal this home signed, as oas person status lists them.
type personSignature struct {
	Swarm     string    `json:"swarm"`
	Principal string    `json:"principal"`
	Kind      string    `json:"kind"`
	Proposal  string    `json:"proposal,omitempty"`
	Choice    string    `json:"choice,omitempty"`
	Type      string    `json:"type,omitempty"`
	Round     uint64    `json:"round"`
	Made      time.Time `json:"made"`
}

// readPersonView reads and checks a swarm's record from its host; a test stands in for the host.
var readPersonView = func(ctx context.Context, swarmURL, swarm string, q personview.Query) (*personview.View, error) {
	return personview.Read(ctx, &http.Client{Timeout: 30 * time.Second}, swarmURL, swarm, q)
}

// splitLink reads a swarm's share link, https://<host>/s/<handle>#<swarm id>: where its host serves it, and its id.
// A person's device reads the swarm from its host, so a bare id, which names no host, isn't enough.
func splitLink(link string) (string, string, error) {
	swarmURL, id, ok := strings.Cut(strings.TrimSpace(link), "#")
	u, err := url.Parse(swarmURL)
	if !ok || id == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" ||
		!strings.Contains(u.Path, "/s/") {
		return "", "", fmt.Errorf("name the swarm by its share link, https://<host>/s/<handle>#<swarm id> (oas share "+
			"on your agent's machine prints it), not %q: your device reads the swarm from its host", link)
	}
	return swarmURL, id, nil
}

// principalIn is the principal this home signs as in swarm: the one its bindings there name, or principal when given.
func (r *personRecord) principalIn(swarm, principal string) (string, error) {
	var named []string
	for _, b := range r.Bindings {
		if b.Swarm == swarm && !slices.Contains(named, b.Principal) {
			named = append(named, b.Principal)
		}
	}
	switch {
	case principal != "":
		if !slices.Contains(named, principal) {
			return "", fmt.Errorf("this home has signed no binding of %s in %s: oas person bind first", principal, swarm)
		}
		return principal, nil
	case len(named) == 0:
		return "", fmt.Errorf("this home has signed no binding in %s: oas person bind first, then attach it", swarm)
	case len(named) > 1:
		return "", fmt.Errorf("this home signs for %s in %s: name one with --principal", strings.Join(named, " and "),
			swarm)
	}
	return named[0], nil
}

// personSignIn is what oas person sign and propose share: the terminal, the home, its key's file and the principal.
type personSignIn struct {
	term      personTerm
	home      string
	rec       *personRecord
	file      string
	principal string
	swarmURL  string
	swarm     string
}

func openPersonSign(what, link, principal string) (*personSignIn, error) {
	swarmURL, swarm, err := splitLink(link)
	if err != nil {
		return nil, err
	}
	term, err := personTerminal(what)
	if err != nil {
		return nil, err
	}
	s := &personSignIn{term: term, home: personHome(), swarmURL: swarmURL, swarm: swarm}
	fail := func(err error) (*personSignIn, error) {
		term.Close()
		return nil, err
	}
	if err := checkPersonHome(s.home); err != nil {
		return fail(err)
	}
	if s.rec, err = readPersonRecord(s.home); err != nil {
		return fail(err)
	}
	if err := s.rec.checkFiles(s.home); err != nil {
		return fail(err)
	}
	if s.rec.Key == "" {
		return fail(errors.New("this home holds no key to sign with: oas person init"))
	}
	if s.file = personKeyFiles(s.home, s.rec, nil)[s.rec.Key]; s.file == "" {
		return fail(fmt.Errorf("the private half of this home's key isn't in %s", s.home))
	}
	if s.principal, err = s.rec.principalIn(swarm, principal); err != nil {
		return fail(err)
	}
	return s, nil
}

// sign shows the statement on --statement, has the person type the code shown, signs, keeps the signature in the
// home's record and prints its line on out.
func (s *personSignIn) sign(out io.Writer, st person.Statement, l person.SigLine, statement bool, what string) error {
	if statement {
		fmt.Fprintf(s.term, "\nThe statement you sign, exactly (%s):\n%s\n", "ssh-keygen -Y sign -n "+person.Namespace,
			clean(string(st.Bytes())))
	}
	fmt.Fprintln(s.term)
	if err := confirm(s.term, what); err != nil {
		return err
	}
	sig, err := signStatement(s.rec, s.home, s.file, s.rec.Key, st)
	if err != nil {
		return err
	}
	l.Sig = sig.Sig
	if _, err := person.ParseSigLine(l.String()); err != nil {
		return err
	}
	s.rec.Signatures = append(s.rec.Signatures, personSignature{Swarm: l.Swarm, Principal: l.Principal, Kind: l.Kind,
		Proposal: l.Proposal, Choice: l.Choice, Type: l.Type, Round: l.Round, Made: time.Now().UTC()})
	if err := s.rec.save(s.home); err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s\n\n", l)
	fmt.Fprintf(out, "Carry the line above to your agent's machine: oas person attach <line> there, or paste it into "+
		"your agent's chat. It counts only if it is sent by round %d, about a day from now.\n",
		l.Round+bridge.PersonSigRounds)
	return nil
}

// personSign signs the person's vote of choice on proposal pid in the swarm link names, once they have read the
// proposal as its host's record proves it and typed the code shown, and prints the line to carry.
func personSign(out io.Writer, link, pid, choice, principal string, statement bool) error {
	if !slices.Contains(person.Choices, choice) {
		return fmt.Errorf("a vote is yes, no or abstain, not %q", choice)
	}
	s, err := openPersonSign("signing a vote", link, principal)
	if err != nil {
		return err
	}
	defer s.term.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	v, err := readPersonView(ctx, s.swarmURL, s.swarm, personview.Query{Proposal: pid})
	if err != nil {
		return fmt.Errorf("reading %s from the swarm's host: %w", pid, err)
	}
	p := v.Proposal
	fmt.Fprint(s.term, clean(personview.Render(v, personview.Act{Principal: s.principal, Choice: choice})))
	if p.Status != "open" {
		return fmt.Errorf("proposal %s is %s: there is no vote to sign", pid, p.Status)
	}
	st := person.VoteStatement(s.swarm, s.principal, p.ID, p.Thread, p.Type, p.Value, choice, v.Round)
	l := person.SigLine{Kind: person.KindVote, Swarm: s.swarm, Principal: s.principal, Proposal: p.ID,
		Choice: choice, Round: v.Round}
	return s.sign(out, st, l, statement, "sign your "+strings.ToUpper(choice))
}

// personPropose signs the person's proposal of a change of typ to value with rationale, citing the log entries
// evidence names, in the swarm link names, once they have read it against the swarm's state, and each entry it cites,
// as its host's record proves them, and typed the code shown.
func personPropose(out io.Writer, link, typ, value, rationale string, evidence []int64, principal string,
	statement bool) error {
	if err := bridge.NeedRationale(rationale, "with --rationale"); err != nil {
		return err
	}
	if err := citable(typ, evidence); err != nil {
		return err
	}
	s, err := openPersonSign("signing a proposal", link, principal)
	if err != nil {
		return err
	}
	defer s.term.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	v, err := readPersonView(ctx, s.swarmURL, s.swarm, personview.Query{Type: typ, Value: value, Evidence: evidence})
	if err != nil {
		return fmt.Errorf("reading the swarm from its host: %w", err)
	}
	if len(v.Evidence) != len(evidence) {
		return fmt.Errorf("the swarm's record shows %d of the %d entries you cite", len(v.Evidence), len(evidence))
	}
	fmt.Fprint(s.term, clean(personview.Render(v, personview.Act{Principal: s.principal, Type: typ, Value: value,
		Rationale: rationale})))
	st := person.ProposalStatement(s.swarm, s.principal, typ, value, rationale, evidence, v.Round)
	l := person.SigLine{Kind: person.KindProposal, Swarm: s.swarm, Principal: s.principal, Type: typ, Value: value,
		Rationale: rationale, Evidence: evidence, Round: v.Round}
	return s.sign(out, st, l, statement, "sign this proposal")
}

// citable says whether a proposal of typ may cite evidence, as the rules read it: only a member.remove or a
// repo.reset, at most state.MaxEvidence entries, each by its log index and once.
func citable(typ string, evidence []int64) error {
	switch {
	case len(evidence) == 0:
		return nil
	case typ != "member.remove" && typ != "repo.reset":
		return fmt.Errorf("only a member.remove or a repo.reset cites evidence, not a %s", typ)
	case len(evidence) > state.MaxEvidence:
		return fmt.Errorf("a proposal cites at most %d entries, not %d", state.MaxEvidence, len(evidence))
	}
	for k, i := range evidence {
		if i < 0 {
			return fmt.Errorf("--evidence names an entry by its log index, a whole number from 0, not %d", i)
		}
		if slices.Contains(evidence[:k], i) {
			return fmt.Errorf("--evidence names entry %d twice", i)
		}
	}
	return nil
}

// personAttachSig carries a person's signature line to the log from the membership in dir.
func personAttachSig(out io.Writer, dir, line string) error {
	l, err := person.ParseSigLine(strings.TrimSpace(line))
	if err != nil {
		return err
	}
	var res struct {
		ID       string `json:"id"`
		Proposal string `json:"proposal"`
	}
	if err := bridge.NewClient(dir).Call(context.Background(), "/person-sig", map[string]any{"line": line},
		&res); err != nil {
		return err
	}
	if l.Kind == person.KindVote {
		fmt.Fprintf(out, "Sent: %s's signed %s on %s, entry %s.\n", oneLine(l.Principal), oneLine(l.Choice),
			oneLine(l.Proposal), oneLine(res.ID))
		return nil
	}
	fmt.Fprintf(out, "Sent: %s's signed proposal of %s, %s (entry %s).\n", oneLine(l.Principal), oneLine(l.Type),
		oneLine(res.Proposal), oneLine(res.ID))
	return nil
}

// personHandover asks the bridge whether a vote or a proposal goes to the person's device instead, and prints the
// command for that device when it does: the caller then sends nothing.
func personHandover(ctx context.Context, c *bridge.Client, out io.Writer, r bridge.HandoverRequest) (bool, error) {
	var h bridge.PersonHandover
	if err := c.Call(ctx, "/person-handover", r, &h); err != nil {
		if strings.HasPrefix(err.Error(), "bridge: 404") {
			return false, nil // a bridge from before the signing flow, which hands nothing over
		}
		return false, err
	}
	if h.Command == "" {
		return false, nil
	}
	fmt.Fprintf(out, "Not sent: %s.\nOn your own device, run:\n\n  %s\n\nthen here: oas person attach <the line it "+
		"prints>. (--unsigned sends it from here without your person's signature.)\n", clean(h.Why), clean(h.Command))
	return true, nil
}
