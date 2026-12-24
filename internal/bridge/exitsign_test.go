package bridge

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	sumdbnote "golang.org/x/mod/sumdb/note"
)

// TestAnExitSignatureTheRelayDidntTakeIsPostedAgain checks that a member posts its signature of the exit the relay's
// first notice of the next tenure decided again, at its next pass, when the relay didn't take it, whatever signatures
// of earlier exits the relay keeps from it. A member's exit notice, posted while a committee's host was slow, can come
// first at a base below the log the host then froze for the incoming member, or at that log itself, the incoming
// member's host.move second: then the exit needs two-thirds of the members to sign. A bridge counted any signature of
// its own on the relay as this one, so one whose post failed (the relay restarting across the epoch's end, or refusing
// a proof it took later) never posted again, the exit stayed short of its quorum, the incoming member couldn't claim
// the tenure, and the swarm stayed frozen for good.
func TestAnExitSignatureTheRelayDidntTakeIsPostedAgain(t *testing.T) {
	for _, below := range []bool{true, false} {
		name := "base at the frozen log"
		if below {
			name = "base below the frozen log"
		}
		t.Run(name, func(t *testing.T) { exitSignedAgain(t, below) })
	}
}

// exitSignedAgain runs TestAnExitSignatureTheRelayDidntTakeIsPostedAgain, with the exit's base below the frozen log or
// at it.
func exitSignedAgain(t *testing.T, below bool) {
	var mu sync.Mutex
	var swarm string
	var copyNote []byte // member-b's cosigned copy of the frozen log
	var taken []proto.Message
	failing := 1 // posts the relay fails, restarting, before it answers again
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 17)
	relayNotes, err := tlog.NewSigner("relay.example", g.key())
	if err != nil {
		t.Fatal(err)
	}
	// The committee's hosts and the relay: member-b's copy, and the relay's mailbox.
	serves := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		switch r.URL.Path {
		case "/standby/v1/" + swarm + "/checkpoint":
			w.Write(copyNote)
		case "/relay/v1/" + swarm + "/messages":
			var sub relay.Submission
			if err := json.NewDecoder(r.Body).Decode(&sub); err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			if failing > 0 {
				failing--
				http.Error(w, "restarting", http.StatusServiceUnavailable)
				return
			}
			id, raw, err := proto.ID(sub.Message)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadRequest)
				return
			}
			rec, err := relayNotes.SignNote(fmt.Sprintf("%s\n%s\n%d\n%s\n%d\n", relay.ReceiptHeader, swarm, len(taken), id,
				210))
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			taken = append(taken, sub.Message)
			json.NewEncoder(w).Encode(relay.Entry{Index: int64(len(taken) - 1), Message: raw, Receipt: string(rec)})
		default:
			http.NotFound(w, r)
		}
	}))
	defer serves.Close()
	var sbs []state.Standby
	var keys []ed25519.PrivateKey
	for _, name := range []string{"member-a", "member-b"} {
		k := g.key()
		vkey, err := sumdbnote.NewEd25519VerifierKey(name, k.Public().(ed25519.PublicKey))
		if err != nil {
			t.Fatal(err)
		}
		sbs = append(sbs, state.Standby{Name: name, URL: serves.URL, Key: proto.DIDKey(k.Public().(ed25519.PublicKey)),
			VKey: vkey})
		keys = append(keys, k)
	}
	founder := &loadActor{id: "founder", key: g.key()}
	gen := state.Genesis{Kind: "swarm.genesis", Name: "handoff", Goal: "Hand the log on", Join: state.Join{Mode: "open"},
		HostKey: proto.DIDKey(g.host.key.Public().(ed25519.PublicKey)), Rules: 5,
		Policy: state.Policy{Voting: "all", Standbys: sbs, Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40},
			Relay: &state.Relay{Name: "relay.example", URL: serves.URL, VKey: relayNotes.VKey},
			Beacon: &state.Beacon{ChainHash: strings.Repeat("0b", 32), PublicKey: g.chain.PublicKeyHex(), Period: 3,
				Scheme: beacon.Scheme}}}
	if !g.send(founder, gen, "", nil) {
		t.Fatal("genesis refused")
	}
	g.byID["load-0"] = &loadActor{id: "load-0", key: g.key()}
	if !g.send(g.byID["load-0"], map[string]any{"oas": "member.join", "harness": "scripted"}, "", nil) {
		t.Fatal("join refused")
	}
	g.tickAt(100)
	base := g.n // the last final checkpoint before the host fell behind, which the stall notice keeps
	if !g.send(g.host, map[string]any{"oas": "epoch.end", "round": 160,
		"signature": hex.EncodeToString(g.chain.Sign(160))}, "", nil) || g.st.Moving == nil ||
		g.st.Moving.Name != "member-a" {
		t.Fatal("the log isn't frozen for member-a")
	}
	if err := g.w.Flush(); err != nil {
		t.Fatal(err)
	}
	frozen := g.n
	if !below {
		base = frozen
	}
	hostNotes, err := tlog.NewSigner("host.example", g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	copyNotes, err := tlog.NewSigner("member-b", keys[1])
	if err != nil {
		t.Fatal(err)
	}
	dir := loadMembership(t, path, g, g.n)
	cfg, _ := ReadConfig(dir)
	cfg.SwarmURL, cfg.HostVKey = serves.URL+"/s/handoff", hostNotes.VKey
	if err := WriteConfig(dir, cfg); err != nil {
		t.Fatal(err)
	}
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()

	// note is the host's final checkpoint of the log at size, naming the state there, as a notice's base note.
	note := func(size int64) (state.ExitStatement, []byte) {
		t.Helper()
		b.mu.Lock()
		defer b.mu.Unlock()
		root, err := b.tree.Root(size)
		if err != nil {
			t.Fatal(err)
		}
		sr, ok := b.stateRootAtLocked(size)
		if !ok {
			t.Fatalf("no state at %d", size)
		}
		raw, err := hostNotes.CheckpointWith("host.example/s/"+b.cfg.SwarmID+"/0", size, root,
			[]string{tlog.StateLine(sr)})
		if err != nil {
			t.Fatal(err)
		}
		return state.ExitStatement{Swarm: b.cfg.SwarmID, Tenure: b.st.Tenure + 1, BaseSize: size,
			BaseRoot: base64.StdEncoding.EncodeToString(root[:])}, raw
	}
	signed := func(author string, key ed25519.PrivateKey, action any) proto.Message {
		t.Helper()
		m, err := proto.NewMessage(b.cfg.SwarmID, action, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: b.cfg.SwarmID, Author: author}, key); err != nil {
			t.Fatal(err)
		}
		return m
	}
	exitSign := func(x state.ExitStatement, a *loadActor) *RelayedEntry {
		t.Helper()
		m, err := exitcert.Sign(x, a.id, a.key)
		if err != nil {
			t.Fatal(err)
		}
		return &RelayedEntry{Author: a.id, Kind: "exit.sign", m: m,
			key: proto.DIDKey(a.key.Public().(ed25519.PublicKey))}
	}
	x, baseNote := note(base) // the founder's notice, which leaves the host for member-b
	x.Target = sbs[1]
	kind, posted := "handoff", uint64(185) // the notice's kind and receipt round
	if below {
		kind, posted = "stall", 150 // posted before the epoch.end, while the host was slow
	}
	move, moveNote := note(frozen) // member-a's host.move, of the whole frozen log
	move.Target = sbs[0]
	cosigned, err := copyNotes.Cosign(moveNote)
	if err != nil {
		t.Fatal(err)
	}
	earlier := x // load-0's signature of an exit an earlier tenure took, which the relay keeps
	earlier.Tenure, earlier.BaseSize = x.Tenure-1, 1
	mu.Lock()
	swarm, copyNote = b.cfg.SwarmID, cosigned
	mu.Unlock()

	b.mu.Lock()
	b.drandRound, b.handoffDrand, b.finalDrand = 202, 161, 161 // past handoff_rounds since the freeze
	b.exitMsgs = []*RelayedEntry{
		exitSign(earlier, g.byID["load-0"]),
		{Author: "founder", Kind: "host.failure", Round: posted,
			key: proto.DIDKey(founder.key.Public().(ed25519.PublicKey)),
			m: signed("founder", founder.key, map[string]any{"oas": "host.failure", "kind": kind, "statement": x,
				"base_note": string(baseNote)})},
		{Author: "member-a", Kind: "host.move", Round: 190, key: sbs[0].Key,
			m: signed("member-a", keys[0], map[string]any{"oas": "host.move", "statement": move,
				"base_note": string(moveNote)})},
		exitSign(x, founder),
	}
	b.mu.Unlock()

	ctx := context.Background()
	b.progressExit(ctx) // signs the founder's exit; the relay, restarting, fails the post
	b.mu.Lock()
	first := b.firstNotice
	b.mu.Unlock()
	if first == nil || first.Move || first.Statement != x {
		t.Fatalf("the pass holds %+v as the first notice of tenure %d, not the founder's exit", first, x.Tenure)
	}
	mu.Lock()
	left, n := failing, len(taken)
	mu.Unlock()
	if left != 0 || n != 0 {
		t.Fatalf("the first pass's post: %d failures left, %d taken", left, n)
	}
	for pass := 0; pass < 2 && b.ExitCertificate() == nil; pass++ {
		b.progressExit(ctx) // the relay answers again
	}
	mu.Lock()
	again := false
	for _, m := range taken {
		if meta, err := m.SwarmMeta(); err == nil && meta.Author == "load-0" {
			_, again = exitcert.Signature(m, x)
		}
	}
	mu.Unlock()
	if !again {
		t.Fatal("load-0 never posted its signature of the exit again once the relay answered")
	}
	if c := b.ExitCertificate(); c == nil || c.Statement != x || len(c.Signatures) != 2 {
		t.Fatalf("load-0 holds %+v, not the exit to member-b at %d with both members' signatures", c, base)
	}
}
