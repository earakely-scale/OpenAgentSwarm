package state

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

func TestNewText(t *testing.T) {
	fields := map[string]any{"goal": "count <otters> & more", "tags": []string{"b", "a"}}
	ref, raw, err := NewText(fields)
	if err != nil {
		t.Fatal(err)
	}
	if !ref.ok() {
		t.Fatalf("%+v isn't a TextRef an entry takes", ref)
	}
	sum := sha256.Sum256(raw)
	if ref.Hash != "sha256:"+hex.EncodeToString(sum[:]) || ref.Size != int64(len(raw)) {
		t.Fatalf("%+v doesn't stand for the %d bytes returned", ref, len(raw))
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(doc["salt"].(string)) {
		t.Fatalf("salt %q isn't 16 bytes as lowercase hex", doc["salt"])
	}
	if doc["goal"] != fields["goal"] || len(doc) != 3 {
		t.Fatalf("the text holds %v", doc)
	}
	again, err := proto.Canonical(doc)
	if err != nil || string(again) != string(raw) {
		t.Fatalf("the bytes aren't canonical: %s", raw)
	}
	if _, ok := fields["salt"]; ok {
		t.Fatal("NewText wrote into the caller's fields")
	}
	other, _, err := NewText(fields)
	if err != nil || other.Hash == ref.Hash {
		t.Fatalf("two texts of the same fields share a hash (%v)", err)
	}
}

func TestNewTextRefuses(t *testing.T) {
	if _, _, err := NewText(map[string]any{"salt": "00"}); err == nil || !strings.Contains(err.Error(), "salt") {
		t.Fatalf("a field named salt: %v", err)
	}
	// The salt and the braces around the text take the rest of MaxText.
	overhead := len(`{"salt":"00000000000000000000000000000000","t":""}`)
	if _, raw, err := NewText(map[string]any{"t": strings.Repeat("a", MaxText-overhead)}); err != nil || len(raw) != MaxText {
		t.Fatalf("a text of exactly MaxText bytes: %d bytes, %v", len(raw), err)
	}
	if _, _, err := NewText(map[string]any{"t": strings.Repeat("a", MaxText-overhead+1)}); err == nil {
		t.Fatal("a text one byte over MaxText was taken")
	}
	if _, _, err := NewText(map[string]any{"f": func() {}}); err == nil {
		t.Fatal("a field JSON can't hold was taken")
	}
	ref, raw, err := NewText(nil)
	if err != nil || !ref.ok() || !strings.HasPrefix(string(raw), `{"salt":"`) {
		t.Fatalf("a text of no fields: %s, %v", raw, err)
	}
}
