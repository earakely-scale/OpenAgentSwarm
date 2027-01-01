package state

import (
	"crypto/ed25519"
	"encoding/json"
	"maps"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/note"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

func firstEntry(t *testing.T, key ed25519.PrivateKey, action map[string]any, change func(*proto.Message, *proto.Meta)) proto.Message {
	t.Helper()
	m, err := proto.NewMessage("", action, "")
	if err != nil {
		t.Fatal(err)
	}
	meta := proto.Meta{Author: "alice", N: 1}
	if change != nil {
		change(&m, &meta)
	}
	if err := proto.Sign(&m, meta, key); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestCheckFirst(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	_, vkey, err := note.GenerateKey(nil, "registry.example")
	if err != nil {
		t.Fatal(err)
	}
	cosigner, err := tlog.CosignatureVKey(vkey)
	if err != nil {
		t.Fatal(err)
	}
	text := map[string]any{"hash": "sha256:" + strings.Repeat("ab", 32), "size": 40}
	good := map[string]any{"oas": "swarm.genesis", "rules": 8, "name": "otters", "about": text, "profile": text,
		"registry": map[string]any{"name": "registry.example", "vkey": vkey}}
	with := func(k string, v any) map[string]any {
		out := maps.Clone(good)
		if out[k] = v; v == nil {
			delete(out, k)
		}
		return out
	}

	m := firstEntry(t, key, good, nil)
	f, err := CheckFirst(m)
	if err != nil {
		t.Fatal(err)
	}
	id, _, _ := proto.ID(m)
	if f.Swarm != proto.SwarmIDFromGenesis(id) || f.Handle != "otters" || f.Registry == nil || f.Registry.VKey != vkey {
		t.Fatalf("read %+v", f)
	}
	if f, err := CheckFirst(firstEntry(t, key, with("registry", nil), nil)); err != nil || f.Registry != nil {
		t.Fatalf("no registry: %+v, %v", f, err)
	}

	bad := map[string]map[string]any{
		"older rules":              with("rules", 7),
		"newer rules":              with("rules", 9),
		"a name that's no handle":  with("name", "Otters!"),
		"a one-letter handle":      with("name", "o"),
		"a goal in the open":       with("goal", "find otters"),
		"a host's key":             with("host_key", proto.DIDKey(key.Public().(ed25519.PublicKey))),
		"no texts":                 with("about", nil),
		"a text of no length":      with("profile", map[string]any{"hash": text["hash"], "size": 0}),
		"another registry's name":  with("registry", map[string]any{"name": "other.example", "vkey": vkey}),
		"a registry without a key": with("registry", map[string]any{"name": "registry.example"}),
		"a witness's key":          with("registry", map[string]any{"name": "registry.example", "vkey": cosigner}),
		"a null registry":          with("registry", json.RawMessage("null")),
		"an unknown field":         with("contact", "my address"),
		"an unknown text field":    with("about", map[string]any{"hash": text["hash"], "size": 40, "note": "my address"}),
		"another kind":             with("oas", "member.join"),
	}
	for what, action := range bad {
		if f, err := CheckFirst(firstEntry(t, key, action, nil)); err == nil {
			t.Errorf("%s: accepted as %+v", what, f)
		}
	}
	for what, change := range map[string]func(*proto.Message, *proto.Meta){
		"a text part":           func(m *proto.Message, _ *proto.Meta) { m.Parts = append(m.Parts, proto.Part{Text: "hi"}) },
		"a context":             func(m *proto.Message, _ *proto.Meta) { m.ContextID = "my address" },
		"words as a message id": func(m *proto.Message, _ *proto.Meta) { m.MessageID = "my address" },
		"a task id":             func(m *proto.Message, _ *proto.Meta) { m.TaskID = "my address" },
		"another extension":     func(m *proto.Message, _ *proto.Meta) { m.Extensions = append(m.Extensions, "my address") },
		"more metadata": func(m *proto.Message, _ *proto.Meta) {
			m.Metadata = map[string]json.RawMessage{"contact": json.RawMessage(`"my address"`)}
		},
		"a later chain position": func(_ *proto.Message, x *proto.Meta) { x.N = 2 },
		"another swarm's id":     func(_ *proto.Message, x *proto.Meta) { x.Swarm = f.Swarm },
		"a reserved author":      func(_ *proto.Message, x *proto.Meta) { x.Author = "host" },
	} {
		if f, err := CheckFirst(firstEntry(t, key, good, change)); err == nil {
			t.Errorf("%s: accepted as %+v", what, f)
		}
	}
	m.Parts[0].Data = json.RawMessage(strings.Replace(string(m.Parts[0].Data), "otters", "badger", 1))
	if f, err := CheckFirst(m); err == nil {
		t.Errorf("a changed entry: accepted as %+v", f)
	}
}
