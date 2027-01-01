package person

import (
	"errors"
	"fmt"
	"slices"
	"strings"
)

// MaxSigs is the most signatures a binding carries: a new key's, a new recovery key's, and the one the binding as it
// stands asks for.
const MaxSigs = 3

// Action is a principal.person_key entry's action: the binding after it, the admitting principal of a first binding,
// whether to strike the replaced key's votes, and the person signatures over its statement.
type Action struct {
	Kind       string `json:"oas"`
	Key        string `json:"key,omitempty"`
	Recovery   string `json:"recovery,omitempty"`
	AdmittedBy string `json:"admitted_by,omitempty"`
	Strike     bool   `json:"strike,omitempty"`
	Sigs       []Sig  `json:"sigs"`
}

// Next is the binding the action leaves.
func (a Action) Next() Binding { return Binding{Key: a.Key, Recovery: a.Recovery} }

// Sig is one person signature on a binding: the signing key's fingerprint and its SSHSIG blob in standard base64.
type Sig struct {
	Key string `json:"key"`
	Sig string `json:"sig"`
}

// PersonSig is the person signature a vote.cast or proposal.create carries: the swarm's round when it was signed, and
// the SSHSIG blob in standard base64. On a proposal.create where members hold the log it also has the final head that the
// person knew.
type PersonSig struct {
	Round uint64 `json:"round"`
	Sig   string `json:"sig"`
	Seen  string `json:"seen,omitempty"`
}

// Signers are the keys a change of binding from prev to next must be signed by, each a slot that one of its keys
// fills: every key it binds anew, then the key the binding as it stands asks for. admitter is the admitting
// principal's bound key for a first binding that names one, "" for the root. It refuses a change the rules refuse
// whatever the state: one that changes nothing, binds one key twice, or makes a first binding without a key.
func Signers(prev, next Binding, admitter string) ([][]string, error) {
	switch {
	case prev == next:
		return nil, errors.New("the binding changes nothing")
	case next.Key != "" && next.Key == next.Recovery:
		return nil, errors.New("a person key and its recovery key are two keys")
	case prev.Empty() && next.Key == "":
		return nil, errors.New("a first binding binds a key")
	}
	var slots [][]string
	if next.Key != "" && next.Key != prev.Key {
		slots = append(slots, []string{next.Key})
	}
	if next.Recovery != "" && next.Recovery != prev.Recovery {
		slots = append(slots, []string{next.Recovery})
	}
	switch {
	case prev.Empty():
		if admitter != "" {
			slots = append(slots, []string{admitter})
		}
	case prev.Recovery == "":
		slots = append(slots, []string{prev.Key})
	case prev.Key != "" && next.Key == "" && next.Recovery == prev.Recovery:
		slots = append(slots, []string{prev.Key, prev.Recovery}) // removing a key that may be stolen
	default:
		slots = append(slots, []string{prev.Recovery})
	}
	return slots, nil
}

// Check checks a's person signatures: its keys and signatures are well formed, it names admitted_by only for a first
// binding, and its signatures are exactly one by a key of each slot Signers gives, each over the statement rebuilt
// from swarm, principal, prev and a. admitter is the admitting principal's bound key, "" when a names none or that
// principal has none. What needs the swarm's state (keys bound before, members' keys, who may admit, the root) is
// left to the caller.
func Check(swarm, principal string, prev Binding, a Action, admitter string) error {
	if a.AdmittedBy == "" {
		admitter = ""
	}
	if err := parseKeys(a.Key, a.Recovery, prev.Key, prev.Recovery, admitter); err != nil {
		return err
	}
	if len(a.Sigs) == 0 || len(a.Sigs) > MaxSigs {
		return fmt.Errorf("a binding carries 1 to %d person signatures, not %d", MaxSigs, len(a.Sigs))
	}
	switch {
	case a.AdmittedBy != "" && !prev.Empty():
		return errors.New("admitted_by names an admission where none is due: the principal has a binding")
	case a.AdmittedBy != "" && admitter == "":
		return fmt.Errorf("the admitting principal %s has no person key bound", a.AdmittedBy)
	}
	slots, err := Signers(prev, a.Next(), admitter)
	if err != nil {
		return err
	}
	msg := BindingStatement(swarm, principal, prev, a).Bytes()
	filled := make([]bool, len(slots))
	var seen []string
	for _, s := range a.Sigs {
		if slices.Contains(seen, s.Key) {
			return fmt.Errorf("two signatures by %s", s.Key)
		}
		seen = append(seen, s.Key)
		key, slot := slotFor(slots, filled, s.Key)
		if slot < 0 {
			return fmt.Errorf("a signature by %s, which this binding doesn't ask for", s.Key)
		}
		if err := VerifyBase64(key, msg, s.Sig); err != nil {
			return fmt.Errorf("the signature by %s: %w", s.Key, err)
		}
		filled[slot] = true
	}
	for i, ok := range filled {
		if !ok {
			return fmt.Errorf("the binding needs a signature by %s", strings.Join(fingerprints(slots[i]), " or "))
		}
	}
	return nil
}

// parseKeys refuses any of texts, other than "", that isn't a person key: every key a slot may hold is checked, so a
// slot of two keys refuses a bad one whichever key signs.
func parseKeys(texts ...string) error {
	for _, k := range texts {
		if k == "" {
			continue
		}
		if _, err := ParseKey(k); err != nil {
			return err
		}
	}
	return nil
}

// slotFor is the key of an unfilled slot whose fingerprint is fp, and the slot's index, or -1.
func slotFor(slots [][]string, filled []bool, fp string) (Key, int) {
	for i, slot := range slots {
		if filled[i] {
			continue
		}
		for _, text := range slot {
			if k, err := ParseKey(text); err == nil && k.Fingerprint() == fp {
				return k, i
			}
		}
	}
	return Key{}, -1
}

// fingerprints names each key by its fingerprint, and never by its text, which may not be a key.
func fingerprints(texts []string) []string {
	var out []string
	for _, t := range texts {
		if k, err := ParseKey(t); err == nil {
			out = append(out, k.Fingerprint())
		} else if t == AdmitterSlot {
			out = append(out, t)
		} else {
			out = append(out, "(not a key)")
		}
	}
	return out
}
