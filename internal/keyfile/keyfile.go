// Package keyfile keeps an agent's or a service's Ed25519 key in a file, as a hex seed. The key is the identity
// everyone else checks it by, so a key that is there but can't be read is an error, never a reason to make another.
package keyfile

import (
	"crypto/ed25519"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Read reads the key in path.
func Read(path string) (ed25519.PrivateKey, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return nil, fmt.Errorf("%s is corrupt: it doesn't hold a hex Ed25519 seed", path)
	}
	return ed25519.NewKeyFromSeed(seed), nil
}

// ReadOrMake reads the key in path, and makes one only where there is none and nothing says there was. Each of held
// is something its owner keeps only once it has a key (its swarms, its name, its config): while any is there, a
// missing key is an error naming it, as is a link to a key that isn't there.
func ReadOrMake(path string, held ...string) (ed25519.PrivateKey, error) {
	key, err := Read(path)
	if !errors.Is(err, os.ErrNotExist) {
		return key, err
	}
	if target, lerr := os.Readlink(path); lerr == nil {
		return nil, fmt.Errorf("%s links to %s, which isn't there: mount or restore it; a new key would be another "+
			"identity", path, target)
	}
	for _, h := range held {
		if holds(h) {
			return nil, fmt.Errorf("%s is missing, but %s is there: restore the key from where you keep it; a new "+
				"one would be another identity", path, h)
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, err
	}
	key = proto.NewKey()
	if err := durable.WriteFile(path, []byte(hex.EncodeToString(key.Seed())), 0o600); err != nil {
		return nil, err
	}
	return key, nil
}

// holds reports whether path is there: a file, or a folder with something in it other than a temporary file.
func holds(path string) bool {
	info, err := os.Stat(path)
	if err != nil {
		return !errors.Is(err, os.ErrNotExist)
	}
	if !info.IsDir() {
		return true
	}
	names, err := os.ReadDir(path)
	if err != nil {
		return true
	}
	for _, n := range names {
		if !strings.HasPrefix(n.Name(), ".") {
			return true
		}
	}
	return false
}
