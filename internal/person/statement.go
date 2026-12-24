package person

import (
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// StatementRules is the rules version whose text defines the statements here; every statement names it.
const StatementRules = 7

// The kinds of statement a person signs.
const (
	KindBinding  = "principal.person_key"
	KindProposal = "proposal.create"
	KindVote     = "vote.cast"
)

// statementLine starts every statement, keeping it apart from what member keys sign (oas-key-rotate, oas-principal,
// oas-join).
const statementLine = "oas-person\n"

// Binding is a principal's person key and recovery key, each a key's text or empty.
type Binding struct {
	Key      string `json:"key,omitempty"`
	Recovery string `json:"recovery,omitempty"`
}

// Empty reports whether the binding binds nothing.
func (b Binding) Empty() bool { return b.Key == "" && b.Recovery == "" }

// Statement is what a person signs: kind, swarm, rules and principal, and the fields of its kind. A field that is
// empty, false or zero, or an object or a list with none, is left out of its bytes.
type Statement struct {
	Kind      string `json:"kind"`
	Swarm     string `json:"swarm"`
	Rules     int    `json:"rules"`
	Principal string `json:"principal"`

	// principal.person_key
	Key        string   `json:"key,omitempty"`
	Recovery   string   `json:"recovery,omitempty"`
	Previous   *Binding `json:"previous,omitempty"`
	AdmittedBy string   `json:"admitted_by,omitempty"`
	Strike     bool     `json:"strike,omitempty"`

	// proposal.create and vote.cast
	Proposal  string `json:"proposal,omitempty"`
	Entry     string `json:"entry,omitempty"`
	Type      string `json:"type,omitempty"`
	Value     string `json:"value,omitempty"`
	Rationale string `json:"rationale,omitempty"`
	// Evidence are the entries a proposal.create cites, by log index, in the order it names them.
	Evidence []int64 `json:"evidence,omitempty"`
	Choice   string  `json:"choice,omitempty"`
	Round    uint64  `json:"round,omitempty"`
}

// Bytes are the statement's signed bytes: the line oas-person, then its JCS form.
func (s Statement) Bytes() []byte {
	if s.Previous != nil && s.Previous.Empty() {
		s.Previous = nil
	}
	c, err := proto.Canonical(s)
	if err != nil {
		panic(err) // a struct of strings, numbers, booleans and a list of numbers always encodes
	}
	return append([]byte(statementLine), c...)
}

// BindingStatement is what a change of a principal's binding from prev, by the entry a, is signed over.
func BindingStatement(swarm, principal string, prev Binding, a Action) Statement {
	p := prev
	return Statement{Kind: KindBinding, Swarm: swarm, Rules: StatementRules, Principal: principal, Key: a.Key,
		Recovery: a.Recovery, Previous: &p, AdmittedBy: a.AdmittedBy, Strike: a.Strike}
}

// ProposalStatement is what a person signs to open a proposal of a change, as the proposal.create holds it with the
// entries it cites as evidence, by log index in the order it names them, at the swarm's round. A proposal that cites
// none signs the bytes it signed before evidence was signed.
func ProposalStatement(swarm, principal, typ, value, rationale string, evidence []int64, round uint64) Statement {
	return Statement{Kind: KindProposal, Swarm: swarm, Rules: StatementRules, Principal: principal, Type: typ,
		Value: value, Rationale: rationale, Evidence: evidence, Round: round}
}

// VoteStatement is what a person signs to vote choice on a proposal: its id, the full id of its proposal.create
// (entry), its change, and the swarm's round.
func VoteStatement(swarm, principal, proposal, entry, typ, value, choice string, round uint64) Statement {
	return Statement{Kind: KindVote, Swarm: swarm, Rules: StatementRules, Principal: principal, Proposal: proposal,
		Entry: entry, Type: typ, Value: value, Choice: choice, Round: round}
}
