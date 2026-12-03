package relay

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// witnessedSwarm is a rules-3 swarm whose genesis names witnesses at urls with keys vkeys and the quorum; a relay
// takes its posts without proofs and has its mailbox cosigned by them.
func witnessedSwarm(t *testing.T, urls, vkeys []string, quorum int) (string, *proto.Message) {
	t.Helper()
	var ws []map[string]string
	for i := range urls {
		ws = append(ws, map[string]string{"name": fmt.Sprint("w", i), "url": urls[i], "vkey": vkeys[i]})
	}
	m, _ := proto.NewMessage("", map[string]any{"oas": "swarm.genesis", "name": "witnessed", "goal": "test",
		"rules": 3, "join": map[string]string{"mode": "open"},
		"host_key": proto.DIDKey(proto.NewKey().Public().(ed25519.PublicKey)),
		"policy":   map[string]any{"listed": true, "witnesses": ws, "witness_quorum": quorum}}, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, proto.NewKey()); err != nil {
		t.Fatal(err)
	}
	id, _, _ := proto.ID(m)
	return proto.SwarmIDFromGenesis(id), &m
}

// witnesses starts n witnesses that learn logs from the relay's list, each behind a switch that takes it down.
func witnesses(t *testing.T, relayURL string, n int) ([]string, []string, []*bool) {
	t.Helper()
	var urls, vkeys []string
	var down []*bool
	for i := 0; i < n; i++ {
		w, err := witness.New(t.TempDir(), fmt.Sprintf("witness.example/w%d", i), proto.NewKey())
		if err != nil {
			t.Fatal(err)
		}
		w.AddLogList(context.Background(), relayURL+"/witness/logs")
		off := new(bool)
		h := w.Handler()
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			if *off {
				http.Error(rw, "down", http.StatusServiceUnavailable)
				return
			}
			h.ServeHTTP(rw, req)
		}))
		t.Cleanup(srv.Close)
		urls, vkeys, down = append(urls, srv.URL), append(vkeys, w.VKey()), append(down, off)
	}
	return urls, vkeys, down
}

// A swarm's mailbox is a log the swarm's witnesses cosign: the relay lists it for them, signs checkpoints of its
// receipts and has them cosigned as it grows; a reader takes entries only as far as a checkpoint with the quorum
// covers them, checks a checkpoint past the entries it read by the relay's consistency proof, and turns a checkpoint
// the relay signed of another history into a portable proof. The witnesses refuse to cosign that other history.
func TestMailboxIsAWitnessedLog(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	srv := httptest.NewServer(r.Handler())
	defer srv.Close()
	urls, vkeys, down := witnesses(t, srv.URL, 3)
	swarm, genesis := witnessedSwarm(t, urls, vkeys, 2)
	ctx := context.Background()
	key := proto.NewKey()
	post := func(n uint64) {
		t.Helper()
		m, _ := proto.NewMessage(swarm, map[string]any{"oas": "msg.post"}, fmt.Sprint("message ", n))
		proto.Sign(&m, proto.Meta{Swarm: swarm, Author: "a", N: n}, key)
		if _, err := r.Submit(ctx, swarm, Submission{Message: m, Genesis: genesis}); err != nil {
			t.Fatal(err)
		}
	}
	witnessedAt := func(n int64) []byte {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			cp, err := FetchCheckpoint(ctx, http.DefaultClient, srv.URL, swarm)
			if err != nil {
				t.Fatal(err)
			}
			if c, err := tlog.ParseCheckpoint(cp, r.VKey(), vkeys...); err == nil && c.Size == n &&
				tlog.Cosigners(cp, vkeys) >= 2 {
				return cp
			}
		}
		t.Fatalf("no checkpoint of %d entries with two cosignatures", n)
		return nil
	}
	if !strings.Contains(string(r.WitnessLogs()), "origin "+MailboxOrigin(r.VKey(), swarm)+"\n") {
		post(1)
		if !strings.Contains(string(r.WitnessLogs()), "origin "+MailboxOrigin(r.VKey(), swarm)+"\n") {
			t.Fatalf("the relay's log list:\n%s", r.WitnessLogs())
		}
	}
	post(2)
	post(3)
	cp := witnessedAt(3)
	entries, err := FetchEntries(ctx, http.DefaultClient, srv.URL, swarm, 0)
	if err != nil || len(entries) != 3 {
		t.Fatalf("%d entries, %v", len(entries), err)
	}
	prove := FetchConsistency(ctx, http.DefaultClient, srv.URL, swarm)

	// A reader that read one entry takes it by the relay's proof that the checkpoint of three extends it.
	rd := NewWitnessed(swarm, r.VKey())
	if n, err := rd.Take(entries[:1], cp, vkeys, 2, prove); n != 1 || err != nil {
		t.Fatalf("took %d of 1 (%v)", n, err)
	}
	if n, err := rd.Take(entries[1:], cp, vkeys, 2, prove); n != 2 || err != nil {
		t.Fatalf("took %d of 2 (%v)", n, err)
	}
	// One more entry with a witness down: the quorum of two still cosigns it.
	*down[0] = true
	post(4)
	cp4 := witnessedAt(4)
	more, _ := FetchEntries(ctx, http.DefaultClient, srv.URL, swarm, 3)
	// A reader asking for all three cosignatures takes nothing on two; one asking for two does.
	strict := NewWitnessed(swarm, r.VKey())
	if n, err := strict.Take(entries, cp4, vkeys, 3, prove); n != 0 || err != nil {
		t.Fatalf("took %d on fewer cosignatures than the quorum (%v)", n, err)
	}
	if n, err := rd.Take(more, cp4, vkeys, 2, prove); n != 1 || err != nil {
		t.Fatalf("took %d of 1 (%v)", n, err)
	}
	// Two of three down: the fifth entry waits, and is taken once one comes back.
	*down[1] = true
	post(5)
	time.Sleep(300 * time.Millisecond)
	cp5, _ := FetchCheckpoint(ctx, http.DefaultClient, srv.URL, swarm)
	last, _ := FetchEntries(ctx, http.DefaultClient, srv.URL, swarm, 4)
	if n, err := rd.Take(last, cp5, vkeys, 2, prove); n != 0 || err != nil {
		t.Fatalf("took %d with one witness up (%v)", n, err)
	}
	*down[0] = false
	time.Sleep(witnessRetry)
	cp5 = witnessedAt(5)
	if n, err := rd.Take(last, cp5, vkeys, 2, prove); n != 1 || err != nil {
		t.Fatalf("took %d once a witness came back (%v)", n, err)
	}

	// The relay signs another history of five: the reader holding the receipts turns it into a portable proof, and
	// a witness that cosigned the true one refuses it.
	var other tlog.Tree
	for i := 0; i < 5; i++ {
		other.Add(tlog.LeafFor([]byte(fmt.Sprint("lie ", i))))
	}
	root, _ := other.Root(5)
	lie, err := r.signer.Checkpoint(MailboxOrigin(r.VKey(), swarm), 5, root)
	if err != nil {
		t.Fatal(err)
	}
	_, err = rd.Take(nil, lie, vkeys, 2, prove)
	var fork *Fork
	if !errors.As(err, &fork) || fork.Other == "" {
		t.Fatalf("a second checkpoint of five: %v", err)
	}
	if err := fork.Check(); err != nil {
		t.Fatalf("the proof of two checkpoints doesn't check: %v", err)
	}
	fresh := NewWitnessed(swarm, r.VKey())
	all, _ := FetchEntries(ctx, http.DefaultClient, srv.URL, swarm, 0)
	if n, err := fresh.Take(all, lie, vkeys, 2, prove); !errors.As(err, &fork) || n != 0 || len(fork.Receipts) != 5 {
		t.Fatalf("a checkpoint the receipts contradict: took %d, %v", n, err)
	}
	if err := fork.Check(); err != nil {
		t.Fatalf("the proof by receipts doesn't check: %v", err)
	}
	if fork.Receipts[0] = all[1].Receipt; fork.Check() == nil {
		t.Fatal("a proof with a receipt out of place checks")
	}
	if _, _, err := askWitness(witnessTarget{urls[2], vkeys[2]}, lie, 5, 5, func(n, m int64) (sumtlog.TreeProof, error) {
		return nil, nil
	}); err == nil {
		t.Fatal("a witness cosigned another history of a mailbox it cosigned")
	}

	// Restarted, the relay serves the witnessed checkpoint it kept.
	if cp, ok, err := g.open().Checkpoint(swarm); err != nil || !ok || tlog.Cosigners(cp, vkeys) < 2 {
		t.Fatalf("restarted, the relay serves %q (%v)", cp, err)
	}
	// From the witnesses directly, a reader gets a checkpoint with their cosignatures merged.
	if cp := FetchFromWitnesses(ctx, http.DefaultClient, r.VKey(), swarm, urls); tlog.Cosigners(cp, vkeys) < 2 {
		t.Fatalf("from the witnesses: %q", cp)
	}
}

// A swarm whose policy names no witness has its mailbox checkpoint signed by the relay alone, and a reader with a
// quorum of none takes every entry it covers.
func TestMailboxWithoutWitnesses(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	swarm := swarmID(40)
	for i := 0; i < 3; i++ {
		g.post(r, swarm, g.msg(swarm, proto.NewKey(), fmt.Sprint("hello ", i)))
	}
	cp, ok, err := r.Checkpoint(swarm)
	if err != nil || !ok {
		t.Fatal(ok, err)
	}
	entries, _ := r.Entries(swarm, 0, 10)
	rd := NewWitnessed(swarm, r.VKey())
	if n, err := rd.Take(entries, cp, nil, 0, nil); n != 3 || err != nil {
		t.Fatalf("took %d of 3 (%v)", n, err)
	}
	if strings.Contains(string(r.WitnessLogs()), swarm) {
		t.Fatal("the relay lists a mailbox no witness cosigns")
	}
}
