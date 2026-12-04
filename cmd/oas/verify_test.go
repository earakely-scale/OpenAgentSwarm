package main

import (
	"bytes"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestVerifyPastNewerRules verifies a copy of a swarm on rules newer than this build: the state stops at the genesis,
// and the entries after it are still checked for their signatures and kept in the tree the checkpoint is checked
// against.
func TestVerifyPastNewerRules(t *testing.T) {
	founder, hostKey := proto.NewKey(), proto.NewKey()
	var file bytes.Buffer
	var n int64
	add := func(m proto.Message) string {
		c, _ := proto.Canonical(m)
		id := "sha256:" + hex.EncodeToString(tlog.LeafFor(c))
		line, _ := json.Marshal(host.Entry{Index: n, ID: id, Message: c})
		file.Write(append(line, '\n'))
		n++
		return id
	}
	g, _ := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "later", Goal: "Run newer rules",
		Rules: state.RulesVersion + 1, Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(hostKey.Public().(ed25519.PublicKey))}, "")
	proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, founder)
	gid := add(g)
	swarm := proto.SwarmIDFromGenesis(gid)
	post, _ := proto.NewMessage(swarm, map[string]any{"oas": "msg.post"}, "hello")
	proto.Sign(&post, proto.Meta{Swarm: swarm, Author: "founder", N: 2, Prev: gid}, founder)
	pid := add(post)
	bad, _ := proto.NewMessage(swarm, map[string]any{"oas": "msg.post"}, "signed")
	proto.Sign(&bad, proto.Meta{Swarm: swarm, Author: "founder", N: 3, Prev: pid}, founder)
	bad.Parts[0].Text = "changed"
	add(bad)
	rep, tree, _ := verifyEntries(&file)
	if rep.Entries != 3 || tree.Size() != 3 {
		t.Fatalf("checked %d entries into a tree of %d, want 3", rep.Entries, tree.Size())
	}
	if len(rep.Problems) != 1 || !strings.Contains(rep.Problems[0], "entry 0") ||
		!strings.Contains(rep.Problems[0], "checked only for their signatures") {
		t.Fatalf("problems: %q", rep.Problems)
	}
	if len(rep.Refused) != 1 || !strings.Contains(rep.Refused[0], "entry 2: bad signature") {
		t.Fatalf("refused: %q", rep.Refused)
	}
}

// TestVerifyChecksARelayForkProof checks a relay fork proof beside the replayed log: one against the relay the
// genesis names, that checks under its key, is reported as the relay's fork and is no problem; a forged one (signed by
// another key under the relay's name), one by a relay the log never named, one of another swarm, and a file that isn't
// a proof are problems.
func TestVerifyChecksARelayForkProof(t *testing.T) {
	founder, hostKey := proto.NewKey(), proto.NewKey()
	rs, _ := tlog.NewSigner("relay.example", proto.NewKey())
	forger, _ := tlog.NewSigner("relay.example", proto.NewKey())
	stranger, _ := tlog.NewSigner("stranger.example", proto.NewKey())
	g, _ := proto.NewMessage("", state.Genesis{Kind: "swarm.genesis", Name: "relayed", Goal: "Keep one history",
		Rules: 3, Join: state.Join{Mode: "open"}, HostKey: proto.DIDKey(hostKey.Public().(ed25519.PublicKey)),
		Policy: state.Policy{Voting: "all", Relay: &state.Relay{Name: "relay.example",
			URL: "https://relay.example", VKey: rs.VKey}}}, "")
	proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, founder)
	c, _ := proto.Canonical(g)
	id := "sha256:" + hex.EncodeToString(tlog.LeafFor(c))
	line, _ := json.Marshal(host.Entry{Index: 0, ID: id, Message: c})
	rep, _, st := verifyEntries(bytes.NewReader(append(line, '\n')))
	if len(rep.Refused) != 0 || len(rep.Problems) != 0 || st.Policy.Relay == nil {
		t.Fatalf("the genesis: refused %q, problems %q", rep.Refused, rep.Problems)
	}
	swarm := proto.SwarmIDFromGenesis(id)
	proof := func(signer *tlog.Signer, swarm string) relay.Fork {
		var a, b tlog.Tree
		a.Add(tlog.LeafFor([]byte("move first")))
		b.Add(tlog.LeafFor([]byte("exit first")))
		ra, _ := a.Root(1)
		rb, _ := b.Root(1)
		ca, _ := signer.Checkpoint(relay.MailboxOrigin(signer.VKey, swarm), 1, ra)
		cb, _ := signer.Checkpoint(relay.MailboxOrigin(signer.VKey, swarm), 1, rb)
		return relay.Fork{Swarm: swarm, Relay: signer.VKey, Checkpoint: string(ca), Other: string(cb)}
	}
	forged := proof(forger, swarm)
	forged.Relay = rs.VKey
	dir := t.TempDir()
	for _, c := range []struct {
		name    string
		file    any
		problem string
	}{
		{"valid", proof(rs, swarm), ""},
		{"forged", forged, "the proof doesn't check"},
		{"unnamed", proof(stranger, swarm), "never named"},
		{"elsewhere", proof(rs, "sha256:"+strings.Repeat("cd", 32)), "not this one"},
		{"junk", "not a proof", "not a relay fork proof"},
	} {
		path := filepath.Join(dir, c.name+".json")
		raw, _ := json.Marshal(c.file)
		os.WriteFile(path, raw, 0o600)
		r := &verifyReport{named: rep.named}
		verifyRelayFork(path, swarm, r, true)
		if c.problem == "" {
			if len(r.Problems) != 0 || r.RelayFork == nil || !r.RelayFork.Checks || r.RelayFork.Kind != "checkpoints" ||
				r.RelayFork.Size != 1 || !strings.Contains(r.RelayFork.Named, "relay.example the relay from entry 0") {
				t.Fatalf("%s: %+v, problems %q", c.name, r.RelayFork, r.Problems)
			}
			continue
		}
		if len(r.Problems) != 1 || !strings.Contains(r.Problems[0], c.problem) ||
			r.RelayFork != nil && r.RelayFork.Checks {
			t.Fatalf("%s: %+v, problems %q", c.name, r.RelayFork, r.Problems)
		}
	}
	// A membership without the file reports nothing; one asked to check a file that isn't there, a problem.
	r := &verifyReport{named: rep.named}
	verifyRelayFork(filepath.Join(dir, "relay-fork.json"), swarm, r, false)
	if r.RelayFork != nil || len(r.Problems) != 0 {
		t.Fatalf("no relay-fork.json: %+v, %q", r.RelayFork, r.Problems)
	}
	verifyRelayFork(filepath.Join(dir, "missing.json"), swarm, r, true)
	if len(r.Problems) != 1 {
		t.Fatalf("a missing --relay-fork file: %q", r.Problems)
	}
}
