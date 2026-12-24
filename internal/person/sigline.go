package person

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// SigLinePrefix starts a signature line.
const SigLinePrefix = "oas-person-sig:"

// The choices a person-signed vote takes.
var Choices = []string{"yes", "no", "abstain"}

// SigLine is a person's signature of a vote or a proposal on its way from their device to an agent of their principal,
// as one line of text to paste: what it signs and the signature, with the round it names. It carries no part of the
// statement a replica can rebuild from its own log, so a bridge checks the signature over the statement it rebuilds,
// never over what the line says: a vote's line names the proposal and the choice, and the bridge takes the proposal's
// entry, type and value from its replica. A proposal's line carries the change, its rationale and the entries it cites
// as evidence, by log index in the order it names them, which are what the proposal.create logs.
type SigLine struct {
	Kind      string  `json:"kind"`
	Swarm     string  `json:"swarm"`
	Principal string  `json:"principal"`
	Proposal  string  `json:"proposal,omitempty"`
	Choice    string  `json:"choice,omitempty"`
	Type      string  `json:"type,omitempty"`
	Value     string  `json:"value,omitempty"`
	Rationale string  `json:"rationale,omitempty"`
	Evidence  []int64 `json:"evidence,omitempty"`
	Round     uint64  `json:"round"`
	Sig       string  `json:"sig"`
}

// String is the line: SigLinePrefix and the unpadded base64url of its JCS form.
func (l SigLine) String() string {
	c, err := proto.Canonical(l)
	if err != nil {
		panic(err) // strings and numbers always encode
	}
	return SigLinePrefix + base64.RawURLEncoding.EncodeToString(c)
}

// PersonSig is the person_sig the line's vote or proposal carries.
func (l SigLine) PersonSig() PersonSig { return PersonSig{Round: l.Round, Sig: l.Sig} }

// IsSigLine says whether s, with any spaces or line ends around it, is a signature line rather than a binding line.
func IsSigLine(s string) bool {
	return strings.HasPrefix(strings.Trim(s, " \t\r\n"), SigLinePrefix)
}

// ParseSigLine reads a signature line, with any spaces, tabs or line ends around it, by its fields' exact names. A
// vote's line names a proposal and one of Choices and no change or evidence; a proposal's names a change and no
// proposal or choice, and its evidence, if any, is a list of log indexes. How many entries it may cite, and which, is
// the rules' to say.
func ParseSigLine(s string) (SigLine, error) {
	s = strings.Trim(s, " \t\r\n")
	b64, ok := strings.CutPrefix(s, SigLinePrefix)
	if !ok {
		return SigLine{}, fmt.Errorf("a signature line starts with %s", SigLinePrefix)
	}
	if len(s) > maxLine {
		return SigLine{}, fmt.Errorf("a signature line is at most %d bytes", maxLine)
	}
	if strings.Trim(b64, base64url) != "" {
		return SigLine{}, errors.New("a signature line's body is unpadded base64url and nothing else: was it cut " +
			"when pasted?")
	}
	raw, err := base64.RawURLEncoding.Strict().DecodeString(b64)
	if err != nil {
		return SigLine{}, errors.New("a signature line's body isn't base64url: was it cut when pasted?")
	}
	l, err := decodeSigLine(raw)
	if err != nil {
		return SigLine{}, fmt.Errorf("a signature line's body doesn't read: %v", err)
	}
	return l, nil
}

func decodeSigLine(raw []byte) (SigLine, error) {
	if err := readable(raw); err != nil {
		return SigLine{}, err
	}
	if err := noRepeatedKeys(raw); err != nil {
		return SigLine{}, err
	}
	m, err := exactObject(raw, "kind", "swarm", "principal", "proposal", "choice", "type", "value", "rationale",
		"evidence", "round", "sig")
	if err != nil {
		return SigLine{}, err
	}
	var l SigLine
	for _, f := range []struct {
		name string
		to   *string
	}{{"kind", &l.Kind}, {"swarm", &l.Swarm}, {"principal", &l.Principal}, {"proposal", &l.Proposal},
		{"choice", &l.Choice}, {"type", &l.Type}, {"value", &l.Value}, {"rationale", &l.Rationale}, {"sig", &l.Sig}} {
		if *f.to, err = stringField(m, f.name); err != nil {
			return SigLine{}, err
		}
	}
	for _, f := range []struct{ name, v string }{{"swarm", l.Swarm}, {"principal", l.Principal},
		{"proposal", l.Proposal}, {"type", l.Type}} {
		if err := identifier(f.name, f.v); err != nil {
			return SigLine{}, err
		}
	}
	if l.Evidence, err = evidenceField(m); err != nil {
		return SigLine{}, err
	}
	r, ok := m["round"]
	if !ok || json.Unmarshal(r, &l.Round) != nil || l.Round == 0 {
		return SigLine{}, errors.New("\"round\" is the swarm's round the person signed at, a positive integer")
	}
	switch {
	case l.Swarm == "" || l.Principal == "":
		return SigLine{}, errors.New("a signature line names its swarm and principal")
	case l.Sig == "":
		return SigLine{}, errors.New("a signature line carries its signature")
	case base64.StdEncoding.DecodedLen(len(l.Sig)) > MaxSig+2:
		return SigLine{}, fmt.Errorf("a signature is an SSHSIG blob of at most %d bytes", MaxSig)
	}
	switch l.Kind {
	case KindVote:
		if l.Proposal == "" || !validChoice(l.Choice) {
			return SigLine{}, errors.New("a vote's line names its proposal and a choice: yes, no or abstain")
		}
		if l.Type != "" || l.Value != "" || l.Rationale != "" {
			return SigLine{}, errors.New("a vote's line carries no change: the proposal names it")
		}
		if len(l.Evidence) > 0 {
			return SigLine{}, errors.New("a vote's line cites no evidence: a proposal's does")
		}
	case KindProposal:
		if l.Type == "" {
			return SigLine{}, errors.New("a proposal's line names its change's type")
		}
		if l.Proposal != "" || l.Choice != "" {
			return SigLine{}, errors.New("a proposal's line names no proposal or choice")
		}
	default:
		return SigLine{}, fmt.Errorf("a signature line signs a %s or a %s", KindVote, KindProposal)
	}
	return l, nil
}

// evidenceField is m's "evidence": the log indexes it lists, whole numbers from 0, nil for one absent, null or empty.
func evidenceField(m map[string]json.RawMessage) ([]int64, error) {
	raw, ok := m["evidence"]
	if !ok || string(raw) == "null" {
		return nil, nil
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil, errors.New("\"evidence\" isn't a list")
	}
	var out []int64
	for _, e := range list {
		var i int64
		if string(e) == "null" || json.Unmarshal(e, &i) != nil || i < 0 {
			return nil, errors.New("\"evidence\" names entries by their log index, a whole number from 0")
		}
		out = append(out, i)
	}
	return out, nil
}

func validChoice(c string) bool {
	for _, v := range Choices {
		if c == v {
			return true
		}
	}
	return false
}
