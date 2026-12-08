package relay

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// A mailbox entry whose write a crash or a full disk cut short was never acknowledged; the next entry must not land
// behind it. It used to: the relay read up to the torn line, numbered the next message as if the rest weren't there,
// and on its next start lost every entry after the tear, then handed their indexes out again.
func TestRelayCutsATornEntry(t *testing.T) {
	drand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `{"round":1000,"randomness":"00","signature":"00"}`)
	}))
	defer drand.Close()
	dir := t.TempDir()
	swarm := swarmID(1)
	key := proto.NewKey()
	msg := func(n uint64) proto.Message {
		m, err := proto.NewMessage(swarm, map[string]any{"oas": "msg.post"}, fmt.Sprint("message ", n))
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: "a", N: n}, key); err != nil {
			t.Fatal(err)
		}
		return m
	}
	open := func() *Relay {
		r, err := Open(dir, "relay", drand.URL)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	for n := uint64(1); n <= 2; n++ {
		if _, err := submit(r, swarm, msg(n)); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(dir, "swarms", swarm+".jsonl")
	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"index":2,"message":{"kind":"mess`)
	f.Close()
	r = open()
	e, err := submit(r, swarm, msg(3))
	if err != nil || e.Index != 2 {
		t.Fatalf("after a torn entry the next message is entry %d (%v), want 2", e.Index, err)
	}
	entries, err := open().Entries(swarm, 0, 10)
	if err != nil || len(entries) != 3 {
		t.Fatalf("restarted, the relay serves %d entries (%v), want 3", len(entries), err)
	}
	for i, e := range entries {
		if rec, err := OpenReceipt(e.Receipt, r.VKey()); err != nil || rec.Index != int64(i) {
			t.Fatalf("entry %d has receipt %+v (%v)", i, rec, err)
		}
	}
	// A whole entry that is damaged isn't a cut-short write: the relay serves nothing rather than renumber.
	raw, _ := os.ReadFile(path)
	raw[10] = '!'
	os.WriteFile(path, raw, 0o600)
	if _, err := open().Entries(swarm, 0, 10); err == nil {
		t.Fatal("the relay served a damaged mailbox")
	}
}

// rig is a relay in dir on a fake drand that counts its reads, and messages signed for any swarm by any key.
type rig struct {
	t      *testing.T
	dir    string
	drand  string
	reads  *atomic.Int64
	limits func(*Relay)
}

func newRig(t *testing.T, limits func(*Relay)) *rig {
	reads := &atomic.Int64{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reads.Add(1)
		fmt.Fprint(w, `{"round":1000,"randomness":"00","signature":"00"}`)
	}))
	t.Cleanup(srv.Close)
	return &rig{t: t, dir: t.TempDir(), drand: srv.URL, reads: reads, limits: limits}
}

func (g *rig) open() *Relay {
	g.t.Helper()
	r, err := Open(g.dir, "relay", g.drand)
	if err != nil {
		g.t.Fatal(err)
	}
	g.limits(r)
	return r
}

var geneses sync.Map // swarm number → testSwarm

type testSwarm struct {
	id      string
	genesis proto.Message
}

// swarmID is the id of test swarm i, on rules 1, whose genesis genesisOf gives.
func swarmID(i int) string {
	if s, ok := geneses.Load(i); ok {
		return s.(testSwarm).id
	}
	m, _ := proto.NewMessage("", map[string]any{"oas": "swarm.genesis", "name": fmt.Sprint("swarm ", i), "goal": "test",
		"join": map[string]string{"mode": "open"}, "host_key": proto.DIDKey(proto.NewKey().Public().(ed25519.PublicKey)),
		"policy": map[string]any{"listed": true}}, "")
	proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, proto.NewKey())
	id, _, _ := proto.ID(m)
	s, _ := geneses.LoadOrStore(i, testSwarm{id: proto.SwarmIDFromGenesis(id), genesis: m})
	return s.(testSwarm).id
}

func genesisOf(swarm string) *proto.Message {
	var out *proto.Message
	geneses.Range(func(_, v any) bool {
		if s := v.(testSwarm); s.id == swarm {
			out = &s.genesis
			return false
		}
		return true
	})
	return out
}

// submit posts m to the relay with the swarm's genesis, as bridges do.
func submit(r *Relay, swarm string, m proto.Message) (Entry, error) {
	return r.Submit(context.Background(), swarm, Submission{Message: m, Genesis: genesisOf(swarm)})
}

func (g *rig) msg(swarm string, key ed25519.PrivateKey, text string) proto.Message {
	g.t.Helper()
	m, err := proto.NewMessage(swarm, map[string]any{"oas": "msg.post"}, text)
	if err != nil {
		g.t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: "a", N: 1}, key); err != nil {
		g.t.Fatal(err)
	}
	return m
}

// post posts m and fails the test unless the relay takes it.
func (g *rig) post(r *Relay, swarm string, m proto.Message) Entry {
	g.t.Helper()
	e, err := submit(r, swarm, m)
	if err != nil {
		g.t.Fatalf("the relay refused a post within its limits: %v", err)
	}
	return e
}

// refused posts m, wants it refused with want, and checks the refusal read no drand round and wrote nothing.
func (g *rig) refused(r *Relay, swarm string, m proto.Message, want error) {
	g.t.Helper()
	reads, files := g.reads.Load(), g.files()
	if _, err := submit(r, swarm, m); !errors.Is(err, want) {
		g.t.Fatalf("got %v, want a refusal with %v", err, want)
	}
	if g.reads.Load() != reads {
		g.t.Fatal("the relay read a drand round for a post it refused")
	}
	if after := g.files(); after != files {
		g.t.Fatalf("a refused post changed the mailboxes on disk: %s, then %s", files, after)
	}
}

// files names every mailbox file with its size.
func (g *rig) files() string {
	g.t.Helper()
	des, err := os.ReadDir(filepath.Join(g.dir, "swarms"))
	if err != nil {
		g.t.Fatal(err)
	}
	var out []string
	for _, de := range des {
		info, _ := de.Info()
		out = append(out, fmt.Sprintf("%s=%d", de.Name(), info.Size()))
	}
	return strings.Join(out, " ")
}

func (g *rig) size(swarm string) int64 {
	g.t.Helper()
	info, err := os.Stat(filepath.Join(g.dir, "swarms", swarm+".jsonl"))
	if err != nil {
		g.t.Fatal(err)
	}
	return info.Size()
}

// stands checks that a swarm's mailbox serves exactly want, in order, under receipts that verify.
func (g *rig) stands(r *Relay, swarm string, want ...Entry) {
	g.t.Helper()
	got, err := r.Entries(swarm, 0, 100)
	if err != nil || len(got) != len(want) {
		g.t.Fatalf("the mailbox serves %d entries (%v), want %d", len(got), err, len(want))
	}
	for i, e := range got {
		rec, err := OpenReceipt(e.Receipt, r.VKey())
		if err != nil || rec.Index != int64(i) || e.Receipt != want[i].Receipt {
			g.t.Fatalf("entry %d changed: %+v (%v)", i, rec, err)
		}
	}
}

// Each limit refuses the post that would go over it, before reading a drand round or writing, and leaves what the
// relay took before as it was. A message the relay already holds still gets its entry back from a full relay.
func TestRelayLimitsRefuseAtTheirBound(t *testing.T) {
	a, b, c := swarmID(1), swarmID(2), swarmID(3)
	t.Run("entries per swarm", func(t *testing.T) {
		g := newRig(t, func(r *Relay) { r.MaxSwarmEntries = 3 })
		r := g.open()
		var held []Entry
		for i := range 3 {
			held = append(held, g.post(r, a, g.msg(a, proto.NewKey(), fmt.Sprint("fill ", i))))
		}
		g.refused(r, a, g.msg(a, proto.NewKey(), "one too many"), ErrFull)
		g.stands(r, a, held...)
		g.post(r, b, g.msg(b, proto.NewKey(), "another swarm has room"))
	})
	t.Run("bytes per swarm", func(t *testing.T) {
		g := newRig(t, func(*Relay) {})
		r := g.open()
		first := g.post(r, a, g.msg(a, proto.NewKey(), "first"))
		r.MaxSwarmBytes = 2*g.size(a) + 10 // two lines of the same length and a little
		second := g.post(r, a, g.msg(a, proto.NewKey(), "second"))
		g.refused(r, a, g.msg(a, proto.NewKey(), "third"), ErrFull)
		g.stands(r, a, first, second)
		g.post(r, b, g.msg(b, proto.NewKey(), "another swarm has room"))
	})
	t.Run("swarms", func(t *testing.T) {
		g := newRig(t, func(r *Relay) { r.MaxSwarms = 2 })
		r := g.open()
		ea := g.post(r, a, g.msg(a, proto.NewKey(), "a"))
		eb := g.post(r, b, g.msg(b, proto.NewKey(), "b"))
		// Reading made-up swarms makes no mailbox, so it takes no room.
		for i := 100; i < 110; i++ {
			if es, err := r.Entries(swarmID(i), 0, 10); err != nil || len(es) != 0 {
				t.Fatalf("an unknown swarm serves %v (%v)", es, err)
			}
		}
		g.refused(r, c, g.msg(c, proto.NewKey(), "a new swarm"), ErrFull)
		ea2 := g.post(r, a, g.msg(a, proto.NewKey(), "existing swarms keep working"))
		g.stands(r, a, ea, ea2)
		g.stands(r, b, eb)
	})
	t.Run("bytes in all", func(t *testing.T) {
		g := newRig(t, func(*Relay) {})
		r := g.open()
		ea := g.post(r, a, g.msg(a, proto.NewKey(), "a"))
		r.MaxBytes = 2*g.size(a) + 10
		eb := g.post(r, b, g.msg(b, proto.NewKey(), "b"))
		g.refused(r, a, g.msg(a, proto.NewKey(), "c"), ErrFull)
		g.refused(r, c, g.msg(c, proto.NewKey(), "c"), ErrFull)
		g.stands(r, a, ea)
		g.stands(r, b, eb)
	})
	t.Run("entries per key", func(t *testing.T) {
		g := newRig(t, func(r *Relay) { r.MaxAuthorEntries = 2 })
		r := g.open()
		key := proto.NewKey()
		e1 := g.post(r, a, g.msg(a, key, "1"))
		e2 := g.post(r, a, g.msg(a, key, "2"))
		g.refused(r, a, g.msg(a, key, "3"), ErrAuthorLimit)
		e3 := g.post(r, a, g.msg(a, proto.NewKey(), "another key"))
		g.post(r, b, g.msg(b, key, "the same key in another swarm"))
		g.stands(r, a, e1, e2, e3)
	})
	t.Run("rate", func(t *testing.T) {
		g := newRig(t, func(*Relay) {})
		r := g.open()
		key := proto.NewKey()
		for i := range RatePerMinute {
			g.post(r, a, g.msg(a, key, fmt.Sprint(i)))
		}
		g.refused(r, a, g.msg(a, key, "over the rate"), ErrAuthorLimit)
	})
	t.Run("held message from a full relay", func(t *testing.T) {
		g := newRig(t, func(r *Relay) { r.MaxSwarmEntries = 1 })
		r := g.open()
		m := g.msg(a, proto.NewKey(), "held")
		e := g.post(r, a, m)
		g.refused(r, a, g.msg(a, proto.NewKey(), "not held"), ErrFull)
		again, err := submit(r, a, m)
		if err != nil || again.Receipt != e.Receipt {
			t.Fatalf("a full relay refused a message it holds: %v", err)
		}
	})
}

// The limits are measured from the mailboxes on disk when the relay opens, so a restart doesn't make room.
func TestRelayLimitsSurviveARestart(t *testing.T) {
	a, b, c := swarmID(1), swarmID(2), swarmID(3)
	g := newRig(t, func(r *Relay) { r.MaxSwarms, r.MaxSwarmEntries, r.MaxAuthorEntries = 2, 4, 2 })
	r := g.open()
	key := proto.NewKey()
	held := []Entry{g.post(r, a, g.msg(a, key, "1")), g.post(r, a, g.msg(a, key, "2")),
		g.post(r, a, g.msg(a, proto.NewKey(), "3"))}
	g.post(r, b, g.msg(b, proto.NewKey(), "b"))

	r = g.open()
	g.refused(r, c, g.msg(c, proto.NewKey(), "a new swarm"), ErrFull)
	g.refused(r, a, g.msg(a, key, "this key's third"), ErrAuthorLimit)
	held = append(held, g.post(r, a, g.msg(a, proto.NewKey(), "4")))
	r = g.open()
	g.refused(r, a, g.msg(a, proto.NewKey(), "5"), ErrFull)
	g.stands(r, a, held...)

	// The bytes in all, before any mailbox is read in again; a torn last line counts until its mailbox is read and the
	// tear cut off.
	total := g.size(a) + g.size(b)
	f, _ := os.OpenFile(filepath.Join(g.dir, "swarms", b+".jsonl"), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"index":1,"mess`)
	f.Close()
	g.limits = func(r *Relay) { r.MaxBytes = total + 16 }
	r = g.open()
	if r.total != total+16 {
		t.Fatalf("the relay opened counting %d bytes, want %d", r.total, total+16)
	}
	g.refused(r, c, g.msg(c, proto.NewKey(), "a new swarm"), ErrFull)
	if _, err := r.Entries(b, 0, 10); err != nil || r.total != total {
		t.Fatalf("with the tear cut off the relay counts %d bytes (%v), want %d", r.total, err, total)
	}
}

// A refusal for room is 507 and one for the key's limits 429, apart from 422 for a message the relay never takes.
func TestRelayAnswersRefusalsByKind(t *testing.T) {
	a, b := swarmID(1), swarmID(2)
	g := newRig(t, func(r *Relay) { r.MaxSwarms, r.MaxAuthorEntries = 1, 1 })
	srv := httptest.NewServer(g.open().Handler())
	defer srv.Close()
	post := func(swarm string, m proto.Message) int {
		t.Helper()
		body, _ := json.Marshal(Submission{Message: m, Genesis: genesisOf(swarm)})
		resp, err := http.Post(srv.URL+"/relay/v1/"+swarm+"/messages", "application/json", bytes.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		return resp.StatusCode
	}
	key := proto.NewKey()
	forged := g.msg(a, key, "forged")
	forged.Parts[0].Text = "edited after signing"
	for _, c := range []struct {
		name  string
		swarm string
		m     proto.Message
		want  int
	}{
		{"within its limits", a, g.msg(a, key, "1"), http.StatusOK},
		{"over the key's entries", a, g.msg(a, key, "2"), http.StatusTooManyRequests},
		{"a new swarm past the limit", b, g.msg(b, proto.NewKey(), "b"), http.StatusInsufficientStorage},
		{"a message that doesn't verify", a, forged, http.StatusUnprocessableEntity},
	} {
		if got := post(c.swarm, c.m); got != c.want {
			t.Errorf("%s: answered %d, want %d", c.name, got, c.want)
		}
	}
}
