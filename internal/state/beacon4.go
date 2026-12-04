package state

import (
	"encoding/hex"
	"errors"
	"fmt"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
)

// Under rules 4 a tick's signature must be its round's under the swarm's beacon key (internal/beacon): the key of the
// policy's beacon, or drand quicknet's when the policy names none. The genesis pins it for a swarm born on rules 4;
// a swarm moving onto rules 4 by rules.set verifies against quicknet until a policy.set or beacon.switch names
// another.

// defaultBeaconKey is the key a rules-4 swarm whose policy names no beacon verifies ticks under: quicknet's, except
// in tests, which sign their own rounds. Nothing outside tests changes it.
var defaultBeaconKey = beacon.QuicknetPublicKey

// BeaconKey is the public key, hex, that a rules-4 tick's signature verifies under.
func (s *State) BeaconKey() string {
	if s.Policy.Beacon != nil {
		return s.Policy.Beacon.PublicKey
	}
	return defaultBeaconKey
}

// VerifyBeacon checks that sig (hex) is the swarm beacon's signature of round and returns the round's randomness,
// SHA-256 of the signature (beacon.Randomness). Every rules-4 tick the rules accept has passed it, so a rule that draws
// from a tick's randomness may call it again at no cost, or take beacon.Randomness of the tick's signature. Only the
// state is replayed, so randomness a rule keeps goes into the state.
func (s *State) VerifyBeacon(round uint64, sig string) ([32]byte, error) {
	if err := beacon.VerifyHex(s.BeaconKey(), round, sig); err != nil {
		return [32]byte{}, fmt.Errorf("tick round %d: %w", round, err)
	}
	b, _ := hex.DecodeString(sig)
	return beacon.Randomness(b), nil
}

// checkBeacon checks a beacon a rules-4 policy.set or beacon.switch names: one this build verifies ticks under.
func checkBeacon(b Beacon) error {
	if !hex64Re.MatchString(b.ChainHash) || b.Period == 0 || b.Period > 3600 || b.Scheme != beacon.Scheme {
		return fmt.Errorf("a beacon is a 64-hex chain_hash, a period of 1 to 3600 seconds and the scheme %s",
			beacon.Scheme)
	}
	if err := beacon.CheckPublicKey(b.PublicKey); err != nil {
		return errors.New("a beacon's public_key is a compressed G2 point, in hex")
	}
	return nil
}
