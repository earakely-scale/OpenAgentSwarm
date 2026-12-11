package bridge

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestFalseStateRootIsAFork has the host serve its own checkpoint, which names the state after its entries and checks
// out, and then one it signs at the same size and tree root naming another state: the bridge raises FORK, keeps the
// signed checkpoint as evidence, keeps the true one as final, and counts the host failed.
func TestFalseStateRootIsAFork(t *testing.T) {
	r := newFastRig(t, 300, nil)
	ctx := context.Background()
	b := r.bridge("alice", "off")
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.CheckCheckpoint(ctx); err != nil {
		t.Fatal(err)
	}
	b.mu.Lock()
	cp, raw, finding, alarms := b.cp, b.cpRaw, b.failureLocked(), b.openAlarmsLocked()
	b.mu.Unlock()
	if cp == nil || cp.Size != r.g.n {
		t.Fatalf("the bridge took no final checkpoint of the %d entries: %v", r.g.n, cp)
	}
	if got, err := cp.StateRoot(); err != nil || got != b.st.Root() || !strings.HasPrefix(got, "smt-sha256:") {
		t.Fatalf("the host's checkpoint names state %q (%v); the replica's is %s", got, err, b.st.Root())
	}
	if finding != "" || len(alarms) != 0 {
		t.Fatalf("the true checkpoint: finding %q, alarms %v", finding, alarms)
	}

	signer, err := tlog.NewSigner("test-host", r.g.host.key)
	if err != nil {
		t.Fatal(err)
	}
	lie := "smt-sha256:" + strings.Repeat("00", 32)
	forged, err := signer.CheckpointWith(cp.Origin, cp.Size, cp.Root, []string{tlog.StateLine(lie)})
	if err != nil {
		t.Fatal(err)
	}
	r.wrap = func(w http.ResponseWriter, req *http.Request, next http.Handler) {
		if strings.HasSuffix(req.URL.Path, "/checkpoint") {
			w.Write(forged)
			return
		}
		next.ServeHTTP(w, req)
	}
	if err := b.CheckCheckpoint(ctx); err == nil {
		t.Fatal("the bridge took a checkpoint naming a state its entries don't give")
	}
	if !hasAlarm(b, "FORK: the host signed size "+strconv.FormatInt(cp.Size, 10)+" with state root "+lie) {
		t.Fatalf("no FORK alarm: %v", b.openAlarmsLocked())
	}
	b.mu.Lock()
	finding, kept := b.failureLocked(), b.cpRaw
	b.mu.Unlock()
	if finding != "fork" || kept != raw {
		t.Fatalf("finding %q, final checkpoint %q", finding, kept)
	}
	evidence, err := os.ReadFile(filepath.Join(b.Dir, "false-state-"+strconv.FormatInt(cp.Size, 10)+".checkpoint"))
	if err != nil || string(evidence) != string(forged) {
		t.Fatalf("the evidence kept: %q %v", evidence, err)
	}
}

// TestLeafProofsAtACheckpointSize proves leaves against the state root a host checkpoint names, from the host, which
// serves the map at the sizes it signed with the checkpoint, and from a bridge's replica; a size neither keeps is
// refused.
func TestLeafProofsAtACheckpointSize(t *testing.T) {
	r := newFastRig(t, 300, nil)
	ctx := context.Background()
	b := r.bridge("alice", "off")
	if err := b.catchUp(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.CheckCheckpoint(ctx); err != nil {
		t.Fatal(err)
	}
	size := strconv.FormatInt(r.g.n, 10)
	get := func(q string) (*http.Response, host.StateLeaf) {
		t.Helper()
		req, _ := http.NewRequest(http.MethodGet, r.url+"/state?"+q, nil)
		resp, err := b.do(b.client, req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var leaf host.StateLeaf
		if resp.StatusCode == http.StatusOK {
			if err := json.NewDecoder(resp.Body).Decode(&leaf); err != nil {
				t.Fatal(err)
			}
		}
		return resp, leaf
	}
	for _, key := range []string{"members/founder", "policy", "moving", "members/nobody"} {
		resp, leaf := get("key=" + key + "&size=" + size)
		if resp.StatusCode != http.StatusOK || leaf.Key != key || leaf.Size != r.g.n || leaf.Verify() != nil {
			t.Fatalf("%s from the host: %s %+v (%v)", key, resp.Status, leaf, leaf.Verify())
		}
		cp, err := tlog.ParseCheckpoint([]byte(leaf.Checkpoint), r.hostVKey)
		if err != nil {
			t.Fatal(err)
		}
		if root, err := cp.StateRoot(); err != nil || root != leaf.Root || cp.Size != r.g.n {
			t.Fatalf("%s: the host's checkpoint of size %d names %q, the proof's root is %s", key, cp.Size, root,
				leaf.Root)
		}
		mine, err := b.ProveLeafAt(key, r.g.n)
		if err != nil || mine.Root != leaf.Root || mine.Found != leaf.Found || string(mine.Value) != string(leaf.Value) ||
			mine.Verify() != nil {
			t.Fatalf("%s from the replica: %+v %v", key, mine, err)
		}
	}
	if resp, _ := get("key=policy&size=" + strconv.FormatInt(r.g.n-1, 10)); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a size the host signed no checkpoint at: %s", resp.Status)
	}
	if _, err := b.ProveLeafAt("policy", r.g.n-100); err == nil {
		t.Fatal("the replica proved against a size it keeps no map of")
	}
}

// TestTenureCertIsTheBaseEntrys checks that the exit certificate a bridge keeps for its tenure is the base entry's, not
// the base index's. In a validation soak every member followed a handoff's winner, whose host.exit at the frozen log
// carries no certificate, and kept that; then they skipped the winner's tenure by an exit from the same frozen log,
// whose host.exit at the same index carries one. Kept by index, their proofs went to the relay without it, the relay
// never followed the new tenure, and the swarm froze at the next epoch's end until a restarted bridge sent it.
func TestTenureCertIsTheBaseEntrys(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 9)
	g.genesis(4)
	g.grow(80, 0.2)
	b, err := Open(loadMembership(t, path, g, g.n))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	base := b.entries.len() / 2
	b.st.Tenure, b.tenureBase = 1, base
	if c := b.tenureCertLocked(); c != nil {
		t.Fatalf("entry %d isn't a host.exit, yet it certifies one: %+v", base, c)
	}
	// What a bridge kept for the winner's host.exit, another entry at the same index.
	kept := &exitcert.Certificate{}
	b.tenureCert, b.tenureCertAt, b.tenureCertID = kept, base, "the winner's host.exit"
	if c := b.tenureCertLocked(); c == kept {
		t.Fatal("the certificate kept for another entry at the base was used for the entry there now")
	}
	b.tenureCert = kept
	if c := b.tenureCertLocked(); c != kept {
		t.Fatal("the certificate kept for the entry at the base wasn't reused")
	}
}

// TestSeenFromBeforeTwoTakeoversIsComparedUpToTheFirst checks that a message's seen from a tenure two takeovers back
// is compared with the log only up to the base of the takeover that ended that tenure. In a fast-clock soak a host was
// killed after its members verified a checkpoint past what the exit's target had cosigned, the exit cut those entries,
// the next host's term ended at once and a second takeover began past them; a member's message signed before the
// exit, naming the checkpoint it verified, then reached the log, and every bridge raised SPLIT against it.
func TestSeenFromBeforeTwoTakeoversIsComparedUpToTheFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 9)
	g.genesis(4)
	g.grow(80, 0.2)
	b, err := Open(loadMembership(t, path, g, g.n))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	n := b.entries.len()
	first, second := n/4, n/2 // the takeovers that began tenures 2 and 3
	b.st.Tenure, b.tenureBase = 3, second
	b.tenureBases = []tenureAt{{2, first}, {3, second}}
	other := base64.StdEncoding.EncodeToString(make([]byte, 32)) // a root of the history the first exit cut
	splits := func() int {
		k := 0
		for _, a := range b.alarms {
			if strings.Contains(a, "SPLIT") {
				k++
			}
		}
		return k
	}
	b.checkSeenLocked(n-1, 3, proto.Meta{Author: "mem1", Seen: fmt.Sprintf("%d %s 1", (first+second)/2, other)})
	if k := splits(); k != 0 {
		t.Fatalf("a seen from tenure 1 past the base of the takeover that ended it was compared: %v", b.alarms)
	}
	b.checkSeenLocked(n-1, 3, proto.Meta{Author: "mem2", Seen: fmt.Sprintf("%d %s 1", first/2, other)})
	if k := splits(); k != 1 {
		t.Fatalf("a seen from tenure 1 inside the log it shares raised %d SPLIT alarms, not 1: %v", k, b.alarms)
	}
}
