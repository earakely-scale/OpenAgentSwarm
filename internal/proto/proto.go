// Package proto defines the OpenAgentSwarm wire format: A2A v1.0 messages carrying the swarm data
// extension, signed by the author's Ed25519 key (JWS over the JCS form of the message).
package proto

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/gowebpki/jcs"
	"github.com/mr-tron/base58"
)

// ExtURI names the swarm data extension in A2A messages and Agent Cards.
const ExtURI = "https://github.com/earakely-scale/OpenAgentSwarm/ext/swarm/v1"

// ProtocolVersion is the version of the rules in this package and in internal/state.
const ProtocolVersion = "oas/0.1"

// Part is an A2A v1.0 part: text or structured data.
type Part struct {
	Text string          `json:"text,omitempty"`
	Data json.RawMessage `json:"data,omitempty"`
}

// Meta is the swarm extension's metadata on every message.
type Meta struct {
	Swarm  string   `json:"swarm"`
	Author string   `json:"author"`
	Key    string   `json:"key"`
	N      uint64   `json:"n"`
	Prev   string   `json:"prev,omitempty"`
	To     []string `json:"to,omitempty"`
	Seen   string   `json:"seen,omitempty"`
	Sig    string   `json:"sig,omitempty"`
}

// Message is an A2A v1.0 Message with the swarm extension in its metadata.
type Message struct {
	MessageID  string                     `json:"messageId"`
	ContextID  string                     `json:"contextId,omitempty"`
	TaskID     string                     `json:"taskId,omitempty"`
	Role       string                     `json:"role"`
	Parts      []Part                     `json:"parts"`
	Extensions []string                   `json:"extensions"`
	Metadata   map[string]json.RawMessage `json:"metadata"`
}

// Action is the swarm action carried in a message's data part.
type Action struct {
	Kind string          `json:"oas"`
	Raw  json.RawMessage `json:"-"`
	msg  *Message
}

// SwarmMeta returns the message's swarm extension metadata.
func (m *Message) SwarmMeta() (Meta, error) {
	var meta Meta
	raw, ok := m.Metadata[ExtURI]
	if !ok {
		return meta, errors.New("message has no swarm extension metadata")
	}
	err := json.Unmarshal(raw, &meta)
	return meta, err
}

func (m *Message) setMeta(meta Meta) error {
	raw, err := json.Marshal(meta)
	if err != nil {
		return err
	}
	if m.Metadata == nil {
		m.Metadata = map[string]json.RawMessage{}
	}
	m.Metadata[ExtURI] = raw
	return nil
}

// Action returns the swarm action in the message's data part, if any.
func (m *Message) Action() (Action, bool) {
	for _, p := range m.Parts {
		if len(p.Data) == 0 {
			continue
		}
		var a Action
		if json.Unmarshal(p.Data, &a) == nil && a.Kind != "" {
			c := *m
			a.Raw, a.msg = p.Data, &c
			return a, true
		}
	}
	return Action{}, false
}

// Message is the message the action was found in, for a reader that checks the whole entry as it reads its action.
func (a Action) Message() (Message, bool) {
	if a.msg == nil {
		return Message{}, false
	}
	return *a.msg, true
}

// Text returns the concatenated text parts.
func (m *Message) Text() string {
	var b strings.Builder
	for _, p := range m.Parts {
		if p.Text != "" {
			if b.Len() > 0 {
				b.WriteString("\n")
			}
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// Decode unmarshals an action's fields into v.
func (a Action) Decode(v any) error { return json.Unmarshal(a.Raw, v) }

// Keys

// DIDKey returns the did:key form of an Ed25519 public key.
func DIDKey(pub ed25519.PublicKey) string {
	return "did:key:z" + base58.Encode(append([]byte{0xed, 0x01}, pub...))
}

// Fingerprint is a did:key's short form for people to compare out of band, say before one vouches for the other: the
// first 8 bytes of the SHA-256 of the did:key's text, as four groups of four hex digits.
func Fingerprint(did string) string {
	sum := sha256.Sum256([]byte(did))
	h := hex.EncodeToString(sum[:8])
	return h[0:4] + " " + h[4:8] + " " + h[8:12] + " " + h[12:16]
}

// ParseDIDKey returns the Ed25519 public key in a did:key.
func ParseDIDKey(did string) (ed25519.PublicKey, error) {
	if !strings.HasPrefix(did, "did:key:z") {
		return nil, fmt.Errorf("not a base58btc did:key: %q", did)
	}
	raw, err := base58.Decode(strings.TrimPrefix(did, "did:key:z"))
	if err != nil {
		return nil, err
	}
	if len(raw) != 34 || raw[0] != 0xed || raw[1] != 0x01 {
		return nil, errors.New("did:key is not an Ed25519 key")
	}
	return ed25519.PublicKey(raw[2:]), nil
}

// NewKey makes a fresh Ed25519 key.
func NewKey() ed25519.PrivateKey {
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		panic(err)
	}
	return priv
}

// Signing

var jwsHeader = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"Ed25519"}`))

// Canonical returns the JCS (RFC 8785) form of v.
func Canonical(v any) ([]byte, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	return jcs.Transform(raw)
}

// SigningPayload is what a message's signature covers: its JCS form with the signature removed.
func SigningPayload(m Message) ([]byte, error) {
	meta, err := m.SwarmMeta()
	if err != nil {
		return nil, err
	}
	meta.Sig = ""
	c := m
	c.Metadata = map[string]json.RawMessage{}
	for k, v := range m.Metadata {
		c.Metadata[k] = v
	}
	if err := c.setMeta(meta); err != nil {
		return nil, err
	}
	return Canonical(c)
}

// Sign sets meta (with Key derived from priv) on m and signs it with a detached JWS.
func Sign(m *Message, meta Meta, priv ed25519.PrivateKey) error {
	meta.Key = DIDKey(priv.Public().(ed25519.PublicKey))
	meta.Sig = ""
	if err := m.setMeta(meta); err != nil {
		return err
	}
	payload, err := SigningPayload(*m)
	if err != nil {
		return err
	}
	input := jwsHeader + "." + base64.RawURLEncoding.EncodeToString(payload)
	sig := ed25519.Sign(priv, []byte(input))
	meta.Sig = jwsHeader + ".." + base64.RawURLEncoding.EncodeToString(sig)
	return m.setMeta(meta)
}

// Verify checks the message's signature against the key named in its metadata.
func Verify(m Message) (Meta, error) {
	meta, err := m.SwarmMeta()
	if err != nil {
		return meta, err
	}
	pub, err := ParseDIDKey(meta.Key)
	if err != nil {
		return meta, err
	}
	parts := strings.Split(meta.Sig, ".")
	if len(parts) != 3 || parts[0] != jwsHeader || parts[1] != "" {
		return meta, errors.New("malformed detached JWS")
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return meta, err
	}
	payload, err := SigningPayload(m)
	if err != nil {
		return meta, err
	}
	input := jwsHeader + "." + base64.RawURLEncoding.EncodeToString(payload)
	if !ed25519.Verify(pub, []byte(input), sig) {
		return meta, errors.New("bad signature")
	}
	return meta, nil
}

// ID is the message id: the SHA-256 of the signed message's JCS bytes, which is also its log entry.
func ID(m Message) (string, []byte, error) {
	c, err := Canonical(m)
	if err != nil {
		return "", nil, err
	}
	sum := sha256.Sum256(c)
	return "sha256:" + hex.EncodeToString(sum[:]), c, nil
}

// Normalized is m with its swarm metadata written as SwarmMeta reads it, the signature's base64url in its canonical
// spelling, which is the form hosts log and relays keep, and whether that changes m's id. The signature covers only the
// fields as read, so every way of writing one signed message's metadata normalizes to the same message. A message whose
// metadata doesn't read is returned as it is.
func Normalized(m Message) (Message, bool) {
	meta, err := m.SwarmMeta()
	if err != nil {
		return m, false
	}
	if parts := strings.Split(meta.Sig, "."); len(parts) == 3 && parts[0] == jwsHeader && parts[1] == "" {
		if sig, err := base64.RawURLEncoding.DecodeString(parts[2]); err == nil {
			meta.Sig = jwsHeader + ".." + base64.RawURLEncoding.EncodeToString(sig)
		}
	}
	raw, err := Canonical(meta)
	if err != nil {
		return m, false
	}
	if was, err := jcs.Transform(m.Metadata[ExtURI]); err == nil && string(was) == string(raw) {
		return m, false
	}
	c := m
	c.Metadata = make(map[string]json.RawMessage, len(m.Metadata))
	for k, v := range m.Metadata {
		c.Metadata[k] = v
	}
	c.Metadata[ExtURI] = raw
	return c, true
}

// MatchID is the id of m normalized: the same for every way of writing one signed message's swarm metadata.
func MatchID(m Message) (string, error) {
	n, _ := Normalized(m)
	id, _, err := ID(n)
	return id, err
}

// Digest returns "sha256:<hex>" of data.
func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}

// NewMessage builds an unsigned message with an action data part and optional text.
func NewMessage(contextID string, action any, text string) (Message, error) {
	m := Message{Role: "ROLE_USER", Extensions: []string{ExtURI}}
	id := make([]byte, 16)
	_, _ = rand.Read(id)
	m.MessageID = hex.EncodeToString(id)
	m.ContextID = contextID
	if text != "" {
		m.Parts = append(m.Parts, Part{Text: text})
	}
	if action != nil {
		raw, err := json.Marshal(action)
		if err != nil {
			return m, err
		}
		m.Parts = append(m.Parts, Part{Data: raw})
	}
	return m, nil
}

// Time: drand quicknet rounds. RoundDuration, Paced and DrandURL are in clock.go, or in fastclock.go for a fast-clock
// test build.

const (
	DrandChain   = "52db9ba70e0cc0f6eaf7803dd07447a1f5477735fd3f661792ba94600c84e971"
	DrandGenesis = 1692803367
	DrandPeriod  = 3
)

// SwarmIDFromGenesis is the self-certifying swarm id: "oas1" plus base32 of the genesis message's SHA-256.
func SwarmIDFromGenesis(genesisID string) string {
	h := strings.TrimPrefix(genesisID, "sha256:")
	raw, _ := hex.DecodeString(h)
	return "oas1" + strings.ToLower(strings.TrimRight(b32.EncodeToString(raw), "="))
}
