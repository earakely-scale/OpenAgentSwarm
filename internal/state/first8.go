package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Under rules 8 a swarm's first entry is public for good, in the swarm's log and behind its id, so it holds no text
// and no address: each text is a salted hash and a length, with the text itself kept beside the log. The handle is
// its name, and the registry that confirms the handle is named by its key.

const rules8 = 8

// Registry is the registry of handles a first entry names, by the note key it signs receipts with.
type Registry struct {
	Name string `json:"name"`
	VKey string `json:"vkey"`
}

// TextRef stands for a text kept beside the log: the SHA-256 and length of its canonical JSON, which holds a salt.
type TextRef struct {
	Hash string `json:"hash"`
	Size int64  `json:"size"`
}

// MaxText is the longest text a TextRef may stand for.
const MaxText = 1 << 20

// First is what a rules-8 first entry says to someone who doesn't follow the swarm, such as a registry.
type First struct {
	Swarm    string
	Handle   string
	Registry *Registry // nil for a swarm with no handle for good
}

type genesis8 struct {
	Kind     string    `json:"oas"`
	Rules    int       `json:"rules"`
	Name     string    `json:"name"`
	Registry *Registry `json:"registry,omitempty"`
	About    TextRef   `json:"about"`
	Profile  TextRef   `json:"profile"`
}

var (
	textHashRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	msgIDRe    = regexp.MustCompile(`^[0-9a-f]{32}$`)
)

// CheckFirst reads a rules-8 swarm's first entry. It needs no state, and works whatever rules this build applies.
func CheckFirst(m proto.Message) (First, error) {
	meta, err := proto.Verify(m)
	if err != nil {
		return First{}, err
	}
	if _, changed := proto.Normalized(m); changed {
		return First{}, errors.New("the first entry's metadata isn't written in its one normal form")
	}
	if !agentIDRe.MatchString(meta.Author) || reserved[meta.Author] {
		return First{}, fmt.Errorf("invalid founder agent id %q", meta.Author)
	}
	if meta.N != 1 || meta.Prev != "" || meta.Swarm != "" || len(meta.To) > 0 {
		return First{}, errors.New("a first entry starts its author's chain and names no swarm and nobody it is to")
	}
	if len(m.Parts) != 1 || m.Parts[0].Text != "" || m.ContextID != "" || m.TaskID != "" || m.Role != "ROLE_USER" ||
		!msgIDRe.MatchString(m.MessageID) || !slices.Equal(m.Extensions, []string{proto.ExtURI}) || len(m.Metadata) != 1 {
		return First{}, errors.New("a first entry holds its action and no text")
	}
	act, ok := m.Action()
	if !ok || act.Kind != "swarm.genesis" {
		return First{}, errors.New("not a swarm.genesis")
	}
	if err := exactEntry(act); err != nil {
		return First{}, err
	}
	var g genesis8
	if err := act.Decode(&g); err != nil {
		return First{}, err
	}
	if g.Rules != rules8 {
		return First{}, fmt.Errorf("a first entry on rules %d, not 8", g.Rules)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(act.Raw, &fields); err != nil {
		return First{}, err
	}
	for f, raw := range fields {
		var into any
		switch f {
		case "oas", "rules", "name":
		case "directories", "join", "settings", "founder": // read with the rest of the rules
		case "registry":
			into = new(Registry)
		case "about", "profile":
			into = new(TextRef)
		default:
			return First{}, fmt.Errorf("a rules-8 first entry has no field %q", f)
		}
		if into != nil {
			d := json.NewDecoder(bytes.NewReader(raw))
			d.DisallowUnknownFields()
			if err := d.Decode(into); err != nil {
				return First{}, fmt.Errorf("%s: %w", f, err)
			}
		}
	}
	if raw, ok := fields["registry"]; ok && bytes.Equal(raw, []byte("null")) {
		return First{}, errors.New("a swarm with no registry leaves the field out")
	}
	if !handleRe.MatchString(g.Name) {
		return First{}, fmt.Errorf("%q isn't a handle", g.Name)
	}
	if g.Registry != nil {
		if err := checkRegistry(*g.Registry); err != nil {
			return First{}, err
		}
	}
	for name, t := range map[string]TextRef{"about": g.About, "profile": g.Profile} {
		if !textHashRe.MatchString(t.Hash) || t.Size <= 0 || t.Size > MaxText {
			return First{}, fmt.Errorf("%s needs a sha256 hash and a length of 1 to %d", name, MaxText)
		}
	}
	id, _, err := proto.ID(m)
	if err != nil {
		return First{}, err
	}
	return First{Swarm: proto.SwarmIDFromGenesis(id), Handle: g.Name, Registry: g.Registry}, nil
}

// checkRegistry takes a plain Ed25519 note key only: a witness's cosignature key can't sign a receipt.
func checkRegistry(r Registry) error {
	if _, err := note.NewVerifier(r.VKey); err != nil {
		return fmt.Errorf("registry %q: vkey: %w", r.Name, err)
	}
	if name, _, _ := strings.Cut(r.VKey, "+"); name != r.Name {
		return fmt.Errorf("registry %q: its vkey names %q", r.Name, name)
	}
	return nil
}
