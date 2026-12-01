package proto

import (
	"bytes"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"testing"
)

// TestCardSignature signs a card and checks it as a reader would: any key order or spacing verifies, a changed
// field, another key, a missing signature or another algorithm doesn't.
func TestCardSignature(t *testing.T) {
	key, other := NewKey(), NewKey()
	pub := key.Public().(ed25519.PublicKey)
	card := map[string]any{"name": "otters", "description": "Facts <about> otters & seals",
		"capabilities": map[string]any{"extensions": []map[string]any{{"uri": ExtURI,
			"params": map[string]any{"goal": "Facts", "members": 3, "week": map[string]int{"accepted": 2}}}}}}
	if err := SignCard(card, key); err != nil {
		t.Fatal(err)
	}
	served, _ := json.MarshalIndent(card, "", "    ")
	check := func(raw []byte, pub ed25519.PublicKey) error {
		payload, sigs, err := CardPayload(raw)
		if err != nil {
			return err
		}
		return CheckCardSignature(payload, sigs, pub)
	}
	if err := check(served, pub); err != nil {
		t.Fatalf("a signed card doesn't verify: %v", err)
	}
	var header map[string]string
	payload, sigs, _ := CardPayload(served)
	raw, _ := base64.RawURLEncoding.DecodeString(sigs[0].Protected)
	json.Unmarshal(raw, &header)
	if header["alg"] != "EdDSA" || header["kid"] != DIDKey(pub) || header["typ"] != "JOSE" {
		t.Fatalf("protected header %s", raw)
	}
	if bytes.Contains(payload, []byte("signatures")) || !bytes.Contains(payload, []byte("<about> otters & seals")) {
		t.Fatalf("the payload must be the JCS form without signatures: %s", payload)
	}
	if err := check(served, other.Public().(ed25519.PublicKey)); err == nil {
		t.Fatal("verified under a key that didn't sign")
	}
	params := func(c map[string]any) map[string]any {
		return c["capabilities"].(map[string]any)["extensions"].([]any)[0].(map[string]any)["params"].(map[string]any)
	}
	for name, tamper := range map[string]func(c map[string]any){
		"goal":     func(c map[string]any) { params(c)["goal"] = "Spam" },
		"stats":    func(c map[string]any) { params(c)["members"] = 300 },
		"unsigned": func(c map[string]any) { delete(c, "signatures") },
		"alg": func(c map[string]any) {
			s := c["signatures"].([]any)[0].(map[string]any)
			s["protected"] = base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none"}`))
			s["signature"] = base64.RawURLEncoding.EncodeToString(ed25519.Sign(key,
				[]byte(s["protected"].(string)+"."+base64.RawURLEncoding.EncodeToString(payload))))
		},
	} {
		var c map[string]any
		json.Unmarshal(served, &c)
		tamper(c)
		raw, _ := json.Marshal(c)
		if err := check(raw, pub); err == nil {
			t.Errorf("%s: a tampered card verified", name)
		}
	}
}
