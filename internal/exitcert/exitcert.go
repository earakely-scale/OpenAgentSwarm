// Package exitcert is a rules-5 exit certificate and its verifier: the signatures of an exit statement from two-thirds
// of the exit electorate at the exit's base, with one proof that each signer is in that electorate, against the state
// root a witnessed checkpoint of the base names (docs/rules-5/exit-certificates.md). It needs internal/proto for the
// message form and internal/smt for the proofs, not the state machine, so a relay or any light client can check an exit
// from proofs alone.
package exitcert

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

// Standby names a standby host: where it serves, the key it reads with and the note key it cosigns with.
type Standby struct {
	Name string `json:"name"`
	URL  string `json:"url"`
	Key  string `json:"key"`
	VKey string `json:"vkey"`
}

// Statement is what a voter signs to leave a failed host: the swarm, the tenure the exit starts, the base it keeps (the
// last final checkpoint, by size and root) and the standby it moves to.
type Statement struct {
	Swarm    string  `json:"swarm"`
	Tenure   int     `json:"tenure"`
	BaseSize int64   `json:"base_size"`
	BaseRoot string  `json:"base_root"`
	Target   Standby `json:"target"`
	// Relay, under a rules-5 committee, is the note key of the relay that takes the swarm over with this exit: the
	// replacement of a relay that is lost (docs/rules-5/relay-replacement.md). Empty for any other exit.
	Relay string `json:"relay,omitempty"`
}

// MaxSize is the room a certificate has in a relay post, beside the membership proof's: about 2,500 voters.
const MaxSize = 512 << 10

// SummaryKey is the state map's leaf that commits to the exit electorate under rules 5.
const SummaryKey = "electorate"

// Summary is the electorate leaf's value: how many principals the exit rule's second count holds (an agent last active
// before the swarm's first tick counting as active) and its first count (not), and the root of the map of principals.
type Summary struct {
	Active int    `json:"active"`
	Count  int    `json:"count"`
	Root   string `json:"root"`
}

// Agent is one of a principal's agents in the exit electorate: its id, the key it signs with, and whether only the
// second count holds it, its last message having come before the swarm's first tick.
type Agent struct {
	Early bool   `json:"early,omitempty"`
	ID    string `json:"id"`
	Key   string `json:"key"`
}

// Leaf is a principal's value in the electorate's map: its agents in the exit electorate, sorted by id.
type Leaf struct {
	Agents []Agent `json:"agents"`
}

// LeafValue is the exact bytes a principal's leaf holds: the JCS form of its agents.
func LeafValue(agents []Agent) []byte { return mustCanonical(Leaf{Agents: agents}) }

// SummaryValue is the exact bytes the electorate leaf holds.
func SummaryValue(s Summary) []byte { return mustCanonical(s) }

// SummaryLeaf is the electorate leaf with its proof against a state root.
type SummaryLeaf struct {
	Value Summary   `json:"value"`
	Proof smt.Proof `json:"proof"`
}

// Signer is one signing principal: its leaf's agents, which of them signed, and that agent's signature (the 64 bytes of
// the exit.sign's JWS, base64url without padding).
type Signer struct {
	Principal string  `json:"principal"`
	Agents    []Agent `json:"agents"`
	Agent     int     `json:"agent,omitempty"`
	Sig       string  `json:"sig"`
}

// Certificate is an exit's statement, the electorate at its base, and its signers with one proof of their leaves.
type Certificate struct {
	Statement  Statement      `json:"statement"`
	Electorate SummaryLeaf    `json:"electorate"`
	Signers    []Signer       `json:"signers"`
	Proof      smt.MultiProof `json:"proof"`
}

var jwsHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"Ed25519"}`))

// MessageID is the A2A messageId of a rules-5 exit.sign: derived from its author and statement, so a certificate need
// not carry it.
func MessageID(author string, x Statement) string {
	h := sha256.New()
	h.Write([]byte("oas-exit-sign\n" + author + "\n"))
	h.Write(mustCanonical(x))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

type action struct {
	Kind string `json:"oas"`
	Statement
}

// unsigned is a rules-5 exit.sign of x by author with key, without its signature.
func unsigned(x Statement, author, key string) proto.Message {
	raw, _ := json.Marshal(action{"exit.sign", x})
	return proto.Message{MessageID: MessageID(author, x), ContextID: x.Swarm, Role: "ROLE_USER",
		Parts: []proto.Part{{Data: raw}}, Extensions: []string{proto.ExtURI}}
}

// Message is the rules-5 exit.sign of x by author with key and sig, the signature in base64url: the one message a
// certificate's signer stands for.
func Message(x Statement, author, key, sig string) proto.Message {
	m := unsigned(x, author, key)
	meta, _ := json.Marshal(proto.Meta{Swarm: x.Swarm, Author: author, Key: key, Sig: jwsHeader + ".." + sig})
	m.Metadata = map[string]json.RawMessage{proto.ExtURI: meta}
	return m
}

// Sign makes the rules-5 exit.sign of x by author.
func Sign(x Statement, author string, priv ed25519.PrivateKey) (proto.Message, error) {
	m := unsigned(x, author, proto.DIDKey(priv.Public().(ed25519.PublicKey)))
	err := proto.Sign(&m, proto.Meta{Swarm: x.Swarm, Author: author}, priv)
	return m, err
}

// Signature returns the signature of m when m is exactly the rules-5 exit.sign of x by its author and key, and false
// for any other message, however it verifies: under rules 5 only this form counts toward an exit.
func Signature(m proto.Message, x Statement) (string, bool) {
	meta, err := m.SwarmMeta()
	if err != nil {
		return "", false
	}
	sig, ok := cutHeader(meta.Sig)
	if !ok {
		return "", false
	}
	got, _, err := proto.ID(m)
	if err != nil {
		return "", false
	}
	want, _, err := proto.ID(Message(x, meta.Author, meta.Key, sig))
	if err != nil || got != want {
		return "", false
	}
	return sig, true
}

func cutHeader(jws string) (string, bool) {
	if len(jws) < len(jwsHeader)+2 || jws[:len(jwsHeader)] != jwsHeader || jws[len(jwsHeader):len(jwsHeader)+2] != ".." {
		return "", false
	}
	return jws[len(jwsHeader)+2:], true
}

// Passes is the exit rule's count: two-thirds of either count's principals, at least one, signed; n1 counts the
// signers the first count holds (whose agent isn't early), n2 every signer.
func Passes(s Summary, n1, n2 int) bool {
	return (s.Active > 0 && 3*n1 >= 2*s.Active) || (s.Count > 0 && 3*n2 >= 2*s.Count)
}

// Verify checks a certificate for statement x against stateRoot, the state root the base's checkpoint names (its
// oas-state line), and returns the signers each count holds. The caller has checked the checkpoint itself: the host the
// swarm left signed it, its witnesses cosigned it, and it is of x's base. Any signer that doesn't check out refuses the
// certificate; the checks run cheapest first, so a certificate short of the rule costs no signature check.
func Verify(c Certificate, x Statement, stateRoot string) (n1, n2 int, err error) {
	if c.Statement != x {
		return 0, 0, errors.New("the certificate is of another statement")
	}
	root, err := smt.ParseRoot(stateRoot)
	if err != nil {
		return 0, 0, fmt.Errorf("the base's state root: %w", err)
	}
	s := c.Electorate.Value
	if s.Active < 0 || s.Count < s.Active {
		return 0, 0, errors.New("the electorate's counts don't hold together")
	}
	if err := smt.Verify(root, SummaryKey, true, SummaryValue(s), c.Electorate.Proof); err != nil {
		return 0, 0, fmt.Errorf("the electorate leaf doesn't verify against the base's state root: %w", err)
	}
	if len(c.Signers) > s.Count {
		return 0, 0, fmt.Errorf("%d signers of an electorate of %d", len(c.Signers), s.Count)
	}
	seen := make(map[string]bool, len(c.Signers))
	for _, sg := range c.Signers {
		if seen[sg.Principal] {
			return 0, 0, fmt.Errorf("principal %s signs twice", sg.Principal)
		}
		seen[sg.Principal] = true
		if sg.Agent < 0 || sg.Agent >= len(sg.Agents) {
			return 0, 0, fmt.Errorf("principal %s's signer is agent %d of %d", sg.Principal, sg.Agent, len(sg.Agents))
		}
		if !sg.Agents[sg.Agent].Early {
			n1++
		}
	}
	n2 = len(c.Signers)
	if !Passes(s, n1, n2) {
		return n1, n2, fmt.Errorf("%d of %d principals signed (%d of %d counting only agents active since the first "+
			"tick); an exit needs two-thirds", n2, s.Count, n1, s.Active)
	}
	inner, err := smt.ParseRoot(s.Root)
	if err != nil {
		return 0, 0, fmt.Errorf("the electorate's root: %w", err)
	}
	leaves := make([]smt.KV, len(c.Signers))
	for i, sg := range c.Signers {
		leaves[i] = smt.KV{Key: sg.Principal, Value: LeafValue(sg.Agents)}
	}
	if err := smt.VerifyMulti(inner, leaves, c.Proof); err != nil {
		return 0, 0, fmt.Errorf("the signers aren't all in the electorate at the base: %w", err)
	}
	for _, sg := range c.Signers {
		a := sg.Agents[sg.Agent]
		if _, err := proto.Verify(Message(x, a.ID, a.Key, sg.Sig)); err != nil {
			return 0, 0, fmt.Errorf("%s's signature for principal %s doesn't verify: %w", a.ID, sg.Principal, err)
		}
	}
	return n1, n2, nil
}

func mustCanonical(v any) []byte {
	c, err := proto.Canonical(v)
	if err != nil {
		panic(err)
	}
	return c
}
