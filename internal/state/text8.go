package state

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// NewText makes a text kept beside the log from its fields: their canonical JSON with a new 16-byte salt, and the
// TextRef an entry names it by. The caller keeps the bytes it returns, which are exactly those hashed: with the salt
// gone, the text can't be made again.
func NewText(fields map[string]any) (TextRef, []byte, error) {
	if _, ok := fields["salt"]; ok {
		return TextRef{}, nil, errors.New(`a text's fields can't include "salt": its salt is drawn new`)
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return TextRef{}, nil, err
	}
	doc := maps.Clone(fields)
	if doc == nil {
		doc = map[string]any{}
	}
	doc["salt"] = hex.EncodeToString(salt)
	raw, err := proto.Canonical(doc)
	if err != nil {
		return TextRef{}, nil, err
	}
	if len(raw) > MaxText {
		return TextRef{}, nil, fmt.Errorf("the text is %d bytes with its salt; the most is %d", len(raw), MaxText)
	}
	sum := sha256.Sum256(raw)
	return TextRef{Hash: "sha256:" + hex.EncodeToString(sum[:]), Size: int64(len(raw))}, raw, nil
}
