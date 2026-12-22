package host

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestTheHostLogsAChallengeWhateverItsLog checks that the host logs a challenge kind, which rules 1 to 6 don't read,
// whatever its log names: a file it holds, one no one uploaded, one named by a bare digest, or none. A challenge's log
// is an attachment its readers fetch best effort, not a file the host must hold: a host that refused such an entry
// would be reported as a censor by every member's bridge it reached through the relay, and one that waited for the
// file would wait for ever.
func TestTheHostLogsAChallengeWhateverItsLog(t *testing.T) {
	h, err := New(Config{Dir: t.TempDir(), Name: "h.example", URL: "http://h.example", Key: proto.NewKey(),
		AllowCreate: true, DisableTicks: true, DrandURL: "http://127.0.0.1:1"})
	if err != nil {
		t.Fatal(err)
	}
	type author struct {
		id   string
		key  []byte
		n    uint64
		last string
	}
	sign := func(a *author, swarm string, action any) proto.Message {
		m, err := proto.NewMessage(swarm, action, "")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: swarm, Author: a.id, N: a.n + 1, Prev: a.last}, a.key); err != nil {
			t.Fatal(err)
		}
		return m
	}
	founder := &author{id: "founder", key: proto.NewKey()}
	mallory := &author{id: "mallory", key: proto.NewKey()}
	g := sign(founder, "", state.Genesis{Kind: "swarm.genesis", Name: "bare", Goal: "g", Join: state.Join{Mode: "open"},
		HostKey: h.HostKey(), Rules: 3, Policy: state.Policy{Voting: "all"}})
	s, err := h.Create(g)
	if err != nil {
		t.Fatal(err)
	}
	put := func(a *author, action map[string]any) error {
		_, id, err := s.append(sign(a, s.ID, action))
		if err == nil {
			a.n, a.last = a.n+1, id
		}
		return err
	}
	if err := put(mallory, map[string]any{"oas": "member.join", "harness": "test"}); err != nil {
		t.Fatal(err)
	}
	data := []byte("a log mallory uploaded\n")
	digest := proto.Digest(data)
	bare := strings.TrimPrefix(digest, "sha256:")
	os.MkdirAll(filepath.Join(s.dir, "files"), 0o755)
	if err := os.WriteFile(filepath.Join(s.dir, "files", bare), data, 0o644); err != nil { // as an upload stores it
		t.Fatal(err)
	}
	never := "sha256:" + strings.Repeat("0f", 32)
	for _, kind := range []string{"task.challenge", "challenge.confirm", "challenge.reject"} {
		for _, log := range []any{map[string]any{"name": "a", "digest": bare, "size": len(data)},
			map[string]any{"name": "a", "digest": digest, "size": len(data)},
			map[string]any{"name": "a", "digest": never, "size": 1}, map[string]any{}, nil} {
			action := map[string]any{"oas": kind, "challenge": "x", "output": never}
			if log != nil {
				action["log"] = log
			}
			if err := put(mallory, action); err != nil {
				t.Fatalf("the host refused a %s naming its log %v: %v", kind, log, err)
			}
		}
	}
}
