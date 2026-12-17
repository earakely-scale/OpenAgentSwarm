package proto

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"strings"
	"testing"
)

// Every way of writing one signed message's swarm metadata that SwarmMeta reads as the signed fields verifies, and
// normalizes to the message as signed: its bytes and its id. A message as signed is already normalized.
func TestNormalizedReadsTheSwarmMetadataByItsFields(t *testing.T) {
	priv := ed25519.NewKeyFromSeed(bytes.Repeat([]byte{7}, 32))
	m, err := NewMessage("ctx", map[string]any{"oas": "msg.post"}, "hello")
	if err != nil {
		t.Fatal(err)
	}
	if err := Sign(&m, Meta{Swarm: "oas1x", Author: "a", N: 3, Prev: "sha256:00"}, priv); err != nil {
		t.Fatal(err)
	}
	id, canonical, err := ID(m)
	if err != nil {
		t.Fatal(err)
	}
	if n, changed := Normalized(m); changed {
		t.Fatalf("a message as signed normalizes to another: %s", n.Metadata[ExtURI])
	}
	if got, _ := MatchID(m); got != id {
		t.Fatalf("a message as signed matches %s, its id is %s", got, id)
	}
	meta, _ := m.SwarmMeta()
	sig := meta.Sig
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
	last := strings.IndexByte(alphabet, sig[len(sig)-1])
	spare := sig[:len(sig)-1] + string(alphabet[last&0x30|(last+1)&0x0f]) // the same bytes, other unused bits
	raw, _ := json.Marshal(m)
	metaRaw := string(m.Metadata[ExtURI])
	form := func(edit func(string) string) []byte {
		return bytes.Replace(raw, []byte(metaRaw), []byte(edit(metaRaw)), 1)
	}
	for name, b := range map[string][]byte{
		"an unknown key":                    form(func(s string) string { return strings.Replace(s, "{", `{"x":0,`, 1) }),
		"a field named up to case":          form(func(s string) string { return strings.Replace(s, `"n":`, `"N":`, 1) }),
		"an unread key a field shadows":     form(func(s string) string { return strings.Replace(s, `"n":`, `"N":999,"n":`, 1) }),
		"a Kelvin-sign spelling":            form(func(s string) string { return strings.Replace(s, `"key":`, `"Key":`, 1) }),
		"a repeated key":                    form(func(s string) string { return strings.Replace(s, `"n":3`, `"n":3,"n":3`, 1) }),
		"a null optional field":             form(func(s string) string { return strings.Replace(s, "{", `{"to":null,`, 1) }),
		"an empty list":                     form(func(s string) string { return strings.Replace(s, "{", `{"to":[],`, 1) }),
		"the signature with spare bits set": form(func(s string) string { return strings.Replace(s, sig, spare, 1) }),
		"the signature split by a newline":  form(func(s string) string { return strings.Replace(s, sig, sig[:40]+`\n`+sig[40:], 1) }),
	} {
		var v Message
		if err := json.Unmarshal(b, &v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if _, err := Verify(v); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got, _, _ := ID(v); got == id {
			t.Fatalf("%s: written so, the message keeps its id", name)
		}
		n, changed := Normalized(v)
		if !changed {
			t.Fatalf("%s: not normalized", name)
		}
		if got, c, _ := ID(n); got != id || !bytes.Equal(c, canonical) {
			t.Fatalf("%s: normalizes to %s, signed as %s", name, c, canonical)
		}
		if got, _ := MatchID(v); got != id {
			t.Fatalf("%s: matches %s, signed as %s", name, got, id)
		}
		if _, err := Verify(n); err != nil {
			t.Fatalf("%s: normalized, it doesn't verify: %v", name, err)
		}
	}
	other := m
	other.Parts = []Part{{Text: "goodbye"}}
	if got, _ := MatchID(other); got == id {
		t.Fatal("another message matches this one")
	}
	broken := m
	broken.Metadata = map[string]json.RawMessage{ExtURI: json.RawMessage(`{"n":"three"}`)}
	if n, changed := Normalized(broken); changed || string(n.Metadata[ExtURI]) != `{"n":"three"}` {
		t.Fatal("metadata that doesn't read is changed")
	}
}
