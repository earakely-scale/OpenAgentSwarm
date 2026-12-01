package proto

import (
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/gowebpki/jcs"
)

// CardSignature is one entry of an A2A Agent Card's signatures: a JWS (RFC 7515) whose payload, left out of it, is
// the JCS form of the card without its signatures.
type CardSignature struct {
	Protected string `json:"protected"`
	Signature string `json:"signature"`
}

type cardHeader struct {
	Alg string `json:"alg"`
	Kid string `json:"kid"`
	Typ string `json:"typ,omitempty"`
}

// SignCard signs card, an A2A Agent Card, with priv: it sets the card's signatures to one EdDSA signature over the
// JCS form of the card without them, with the key's did:key as its kid.
func SignCard(card map[string]any, priv ed25519.PrivateKey) error {
	delete(card, "signatures")
	payload, err := Canonical(card)
	if err != nil {
		return err
	}
	header, err := Canonical(cardHeader{Alg: "EdDSA", Kid: DIDKey(priv.Public().(ed25519.PublicKey)), Typ: "JOSE"})
	if err != nil {
		return err
	}
	protected := base64.RawURLEncoding.EncodeToString(header)
	sig := ed25519.Sign(priv, []byte(protected+"."+base64.RawURLEncoding.EncodeToString(payload)))
	card["signatures"] = []CardSignature{{Protected: protected, Signature: base64.RawURLEncoding.EncodeToString(sig)}}
	return nil
}

// CardPayload splits a served Agent Card into the bytes its signatures cover, the JCS form of the card without
// signatures, and the signatures. Read the card's fields from the payload, so they are the bytes that were checked.
func CardPayload(card []byte) ([]byte, []CardSignature, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(card, &top); err != nil {
		return nil, nil, err
	}
	var sigs []CardSignature
	if raw, ok := top["signatures"]; ok {
		if err := json.Unmarshal(raw, &sigs); err != nil {
			return nil, nil, fmt.Errorf("signatures: %w", err)
		}
		delete(top, "signatures")
	}
	raw, err := json.Marshal(top)
	if err != nil {
		return nil, nil, err
	}
	payload, err := jcs.Transform(raw)
	return payload, sigs, err
}

// CheckCardSignature checks that one of sigs is an Ed25519 signature of payload by pub, under the JOSE algorithm
// name "EdDSA" (RFC 8037) or "Ed25519" (RFC 9864).
func CheckCardSignature(payload []byte, sigs []CardSignature, pub ed25519.PublicKey) error {
	if len(sigs) == 0 {
		return errors.New("the card isn't signed")
	}
	tail := "." + base64.RawURLEncoding.EncodeToString(payload)
	for _, s := range sigs {
		raw, err := base64.RawURLEncoding.DecodeString(s.Protected)
		if err != nil {
			continue
		}
		var h map[string]any
		if json.Unmarshal(raw, &h) != nil || (h["alg"] != "EdDSA" && h["alg"] != "Ed25519") || h["crit"] != nil {
			continue
		}
		sig, err := base64.RawURLEncoding.DecodeString(s.Signature)
		if err == nil && ed25519.Verify(pub, []byte(s.Protected+tail), sig) {
			return nil
		}
	}
	return fmt.Errorf("no signature on the card verifies under %s", DIDKey(pub))
}

// RoundTime is when drand quicknet published round, round 1 at its genesis.
func RoundTime(round uint64) time.Time {
	return time.Unix(DrandGenesis+int64(round-1)*DrandPeriod, 0).UTC()
}
