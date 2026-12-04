package bridge

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestAStandbysCheckpointIsComparedWithItsOwnTenure checks a standby's cosigned checkpoint against the replica only
// when it is the host's checkpoint of the tenure the replica follows. Under a rules-5 committee the host is also a
// standby, and it cosigns with the key it hosts with, so the frozen log of the host before it, which its copy cosigned
// before an exit from an earlier base made it the host, verifies as the host's own. Past that base the two tenures'
// logs differ by design: comparing them at one size raised a false FORK on every bridge in a soak, and the members
// exited an honest host. A host that signs two checkpoints of its own tenure's log is still a fork.
func TestAStandbysCheckpointIsComparedWithItsOwnTenure(t *testing.T) {
	const swarm, base = "oas1standbycheck", 10
	host, err := tlog.NewSigner("member-b", proto.NewKey()) // hosts tenure 34, and keeps a copy as a standby
	if err != nil {
		t.Fatal(err)
	}
	before, err := tlog.NewSigner("member-d", proto.NewKey()) // hosted tenure 33, frozen at 16 entries
	if err != nil {
		t.Fatal(err)
	}
	var replica, frozen tlog.Tree // tenure 34's log, taken over from tenure 33's at base, and tenure 33's
	for i := 0; i < 20; i++ {
		replica.Add(tlog.LeafFor([]byte(fmt.Sprintf("entry %d", i))))
		if i < base {
			frozen.Add(tlog.LeafFor([]byte(fmt.Sprintf("entry %d", i))))
		} else if i < 16 {
			frozen.Add(tlog.LeafFor([]byte(fmt.Sprintf("tenure 33's entry %d", i))))
		}
	}
	var served atomic.Pointer[[]byte]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/standby/v1/"+swarm+"/checkpoint" {
			http.NotFound(w, r)
			return
		}
		w.Write(*served.Load())
	}))
	defer srv.Close()
	// note is a checkpoint of tenure's log at size, signed by its host under that tenure's origin and cosigned by
	// member-b as a standby.
	note := func(by *tlog.Signer, tenure int, log *tlog.Tree, size int64) []byte {
		t.Helper()
		root, err := log.Root(size)
		if err != nil {
			t.Fatal(err)
		}
		cp, err := by.Checkpoint(by.Name+"/s/"+swarm+"/"+strconv.Itoa(tenure), size, root)
		if err != nil {
			t.Fatal(err)
		}
		cos, err := host.Cosign(cp)
		if err != nil {
			t.Fatal(err)
		}
		return cos
	}
	sb := state.Standby{Name: host.Name, URL: srv.URL, VKey: host.VKey}
	for _, c := range []struct {
		name string
		note []byte
		size int64
		fork bool
	}{
		{"tenure 33's frozen log, past tenure 34's base", note(before, 33, &frozen, 16), 0, false},
		{"tenure 33's log within the base", note(before, 33, &frozen, base), 0, false},
		{"the host's own checkpoint of a tenure it hosted before", note(host, 31, &frozen, 16), 0, false},
		{"the host's checkpoint of a later tenure", note(host, 35, &frozen, 16), 0, false},
		{"the host's checkpoint of its tenure", note(host, 34, &replica, 18), 18, false},
		{"the host's checkpoint of its tenure, of another history", note(host, 34, &frozen, 16), 0, true},
	} {
		st := state.New()
		st.Tenure = 34
		b := &Bridge{st: st, cfg: Config{SwarmID: swarm, HostVKey: host.VKey}, client: srv.Client(), tree: replica,
			tenureBase: base}
		served.Store(&c.note)
		size, _, err := b.fetchStandbyNote(context.Background(), sb)
		forked := hasAlarm(b, "FORK: standby "+host.Name)
		if forked != c.fork || b.forkSeen != c.fork || (err != nil) != c.fork || size != c.size {
			t.Fatalf("%s: size %d, %v; FORK raised %v (fork seen %v), want size %d, FORK %v; alarms %v", c.name, size,
				err, forked, b.forkSeen, c.size, c.fork, b.alarms)
		}
	}
}
