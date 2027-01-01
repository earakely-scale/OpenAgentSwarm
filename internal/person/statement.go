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

// KindAdmit is the entry an agent of an admitting principal sends beside its person's signature on the binding it
// admits, {"principal", "key"}: no person signs it, so a person key alone admits no one.
const KindAdmit = "person.admit"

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
	// Text is the hash of the text that a proposal.create names, where members hold the log.
	Text string `json:"text,omitempty"`
	// Seen is the final head of the log that its person knew, there and on what they sign about a seat. It counts in that
	// log only, which another that grew apart from it isn't.
	Seen string `json:"seen,omitempty"`
	// Evidence are the entries a proposal.create cites, by log index, in the order it names them.
	Evidence []int64 `json:"evidence,omitempty"`
	Choice   string  `json:"choice,omitempty"`
	Round    uint64  `json:"round,omitempty"`

	// seat.machine, seat.leave and seat.cancel
	Machine string `json:"machine,omitempty"`
	SeatKey string `json:"seat_key,omitempty"`
	Number  uint64 `json:"number,omitempty"`
	Until   uint64 `json:"until,omitempty"`

	// member.key_rotate, whose new key is Key, and member.leave
	Agent      string `json:"agent,omitempty"`
	NetworkKey string `json:"network_key,omitempty"`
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

// KindFounding is a swarm's first entry, which its founder's person signs.
const KindFounding = "swarm.genesis"

// FoundingStatement is what a person signs to found a swarm whose members hold its log: as which agent, with which
// machine and seat key for the first seat, and the hash of everything else its first entry says. The swarm has no id yet.
func FoundingStatement(agent, key, machine, seatKey, entry string) Statement {
	return Statement{Kind: KindFounding, Rules: seatRules, Principal: agent, Key: key, Machine: machine, SeatKey: seatKey,
		Entry: entry}
}

// seatRules is the rules version whose text defines what a person signs about a seat.
const seatRules = 8

// SeatStatement is what a person signs about their seat in a swarm whose members hold its log: that a machine with a
// seat key signs for them, or, naming neither, that they leave the seat or cancel the key. Each has the place's next
// number, so none counts twice, the round from which on it has no effect, and the final head that the person knew.
func SeatStatement(kind, swarm, principal string, number, until uint64, machine, seatKey, seen string) Statement {
	return Statement{Kind: kind, Swarm: swarm, Rules: seatRules, Principal: principal, Machine: machine,
		SeatKey: seatKey, Number: number, Until: until, Seen: seen}
}

// What a person signs about an agent of theirs in a swarm with rules 8: a change of its key, which any member can then
// send, and that it leaves.
const (
	KindRotation = "member.key_rotate"
	KindLeave    = "member.leave"
)

// RotationStatement is what a person signs to give an agent of theirs a new key, and the machine that speaks for it then,
// if any. It counts once: number is the next of the changes of this agent's key that its person signed. Seen is the final
// head that the person knew, where members hold the log.
func RotationStatement(swarm, principal, agent string, number uint64, key, networkKey, seen string) Statement {
	return Statement{Kind: KindRotation, Swarm: swarm, Rules: seatRules, Principal: principal, Agent: agent,
		Number: number, Key: key, NetworkKey: networkKey, Seen: seen}
}

// LeaveStatement is what a person signs to have an agent of theirs leave, with the same number and head.
func LeaveStatement(swarm, principal, agent string, number uint64, seen string) Statement {
	return Statement{Kind: KindLeave, Swarm: swarm, Rules: seatRules, Principal: principal, Agent: agent, Number: number,
		Seen: seen}
}
