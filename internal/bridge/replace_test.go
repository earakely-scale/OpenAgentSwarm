package bridge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// forkProof is a proof that the relay signer signed two checkpoints of swarm's mailbox with one size and two roots.
func forkProof(t *testing.T, signer *tlog.Signer, swarm string) relay.Fork {
	t.Helper()
	var one, two tlog.Tree
	one.Add(tlog.LeafFor([]byte("move first")))
	two.Add(tlog.LeafFor([]byte("exit first")))
	r1, _ := one.Root(1)
	r2, _ := two.Root(1)
	origin := relay.MailboxOrigin(signer.VKey, swarm)
	c1, err := signer.Checkpoint(origin, 1, r1)
	if err != nil {
		t.Fatal(err)
	}
	c2, err := signer.Checkpoint(origin, 1, r2)
	if err != nil {
		t.Fatal(err)
	}
	f := relay.Fork{Swarm: swarm, Relay: signer.VKey, Checkpoint: string(c1), Other: string(c2)}
	if err := f.Check(); err != nil {
		t.Fatalf("the test's fork proof doesn't check: %v", err)
	}
	return f
}

// TestAForkedRelayStaysLost checks that a bridge holding a proof that the swarm's relay signed two histories of its
// mailbox finds that relay lost as soon as the log is frozen for a change of host, never goes back to it while its
// /relay/v1/info answers, and reads it no more, also after a restart, which reads the proof back from relay-fork.json.
// It used to find a forked relay lost only after handoff_rounds of failed reads and to go back to it whenever it
// answered, so it flipped between the forked relay and the replacement until the replacement took effect. A bridge
// whose proof doesn't check keeps the old behaviour: the relay is lost after handoff_rounds, and it goes back to it.
func TestAForkedRelayStaysLost(t *testing.T) {
	var infos, reads atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/info") {
			infos.Add(1)
		} else {
			reads.Add(1)
		}
		w.Write([]byte("[]"))
	}))
	defer srv.Close()
	rs, err := tlog.NewSigner("relay.example", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	other, _ := tlog.NewSigner("relay.example", proto.NewKey())
	swarm := "sha256:" + strings.Repeat("ab", 32)
	rp := &state.Relay{Name: "relay.example", URL: srv.URL, VKey: rs.VKey}
	backup := &state.Relay{Name: "backup.example", URL: "https://backup.example", VKey: "backup.example+0+key"}
	a := state.Standby{Name: "member-a", Key: "did:key:a"}
	c := state.Standby{Name: "member-b", Key: "did:key:b"}
	frozen := func(moving bool) *state.State {
		st := state.New()
		st.Rules, st.HostKey, st.Round, st.TermRound, st.Tenure = 5, a.Key, 400, 320, 3
		st.Policy = state.Policy{Voting: "all", Standbys: []state.Standby{a, c}, Relay: rp, BackupRelay: backup,
			Committee: &state.Committee{EpochRounds: 80, HandoffRounds: 40}}
		if moving {
			st.Moving, st.Handoff = &c, &state.Handoff{Round: 400, From: a.Key}
		}
		return st
	}
	open := func(dir string, moving bool) *Bridge {
		b := &Bridge{Dir: dir, st: frozen(moving), cfg: Config{Agent: "alice", SwarmID: swarm}, client: srv.Client(),
			log: log.New(io.Discard, "", 0)}
		b.loadFork()
		return b
	}
	write := func(dir string, f relay.Fork) {
		raw, _ := json.Marshal(f)
		if err := os.WriteFile(filepath.Join(dir, "relay-fork.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(b *Bridge, failed bool, round uint64) bool {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.drandRound = round
		b.noteRelayReadLocked(failed)
		return b.relayLostLocked()
	}

	// The proof kept when the fork was found marks the relay forked, there and after a restart.
	dir := t.TempDir()
	b := open(dir, true)
	b.mu.Lock()
	if err := b.keepForkLocked(func() *relay.Fork { f := forkProof(t, rs, swarm); return &f }()); err != nil {
		t.Fatal(err)
	}
	b.mu.Unlock()
	for _, b := range []*Bridge{b, open(dir, true)} {
		if !b.forkedLocked(rp) {
			t.Fatal("the relay isn't marked forked")
		}
		if !read(b, true, 500) {
			t.Fatal("a forked relay isn't lost at the first failed read of a frozen log")
		}
		for i := 0; i < 3; i++ {
			b.probeLostRelay(context.Background())
			if !read(b, false, 600+uint64(i)) {
				t.Fatal("the bridge went back to a forked relay")
			}
		}
	}
	if n := infos.Load(); n != 0 {
		t.Fatalf("the bridge asked the forked relay whether it answers %d times", n)
	}
	// Not frozen, it reads the forked relay no more.
	if err := open(dir, false).ReadRelay(context.Background()); !errors.Is(err, errRelayForked) || reads.Load() != 0 {
		t.Fatalf("a read of the forked relay: %v, %d requests", err, reads.Load())
	}

	// A proof that doesn't check, or of another swarm, marks nothing: the relay is lost only after handoff_rounds of
	// failed reads, and the bridge goes back to it once it answers.
	forged := forkProof(t, other, swarm)
	forged.Relay = rs.VKey // signed by another key under the relay's name
	elsewhere := forkProof(t, rs, "sha256:"+strings.Repeat("cd", 32))
	for _, f := range []relay.Fork{forged, elsewhere} {
		dir := t.TempDir()
		write(dir, f)
		b := open(dir, true)
		if b.forkedLocked(rp) || len(b.alarms) != 0 {
			t.Fatalf("a proof that doesn't check marked the relay forked (alarms %v)", b.alarms)
		}
		if read(b, true, 500) || read(b, true, 540) {
			t.Fatal("the relay is lost before handoff_rounds of failed reads")
		}
		if !read(b, true, 541) {
			t.Fatal("the relay isn't lost after handoff_rounds of failed reads")
		}
		b.probeLostRelay(context.Background())
		if read(b, false, 542) {
			t.Fatal("the bridge didn't go back to a relay that answers again")
		}
	}
}
