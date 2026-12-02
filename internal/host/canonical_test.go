package host

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestAppliesTheEntryAsLogged checks that the host applies a message as its log holds it, its canonical JSON, and not
// as it arrived. JCS writes numbers as doubles, so an integer above 2^53 arrives as one value and is logged, and
// read by every replica, as another: a host that applied the message as it arrived kept a state no replica of its
// log has, its own after a restart included, and its next tick's root forked them off.
func TestAppliesTheEntryAsLogged(t *testing.T) {
	cfg := Config{Dir: t.TempDir(), Name: "host.example", URL: "http://host.example", Key: proto.NewKey(),
		AllowCreate: true, DisableTicks: true, DrandURL: "http://127.0.0.1:1"}
	h, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	type author struct {
		id   string
		key  []byte
		n    uint64
		last string
	}
	msg := func(a *author, swarm string, action map[string]any) proto.Message {
		t.Helper()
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
	g := msg(founder, "", map[string]any{"oas": "swarm.genesis", "name": "canon", "goal": "Log what it applies",
		"rules": 3, "join": map[string]any{"mode": "open"}, "policy": map[string]any{"listed": true},
		"host_key": h.HostKey()})
	s, err := h.Create(g)
	if err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last = 1, mustID(t, g)
	put := func(a *author, action map[string]any, edit func(*proto.Message)) int64 {
		t.Helper()
		m := msg(a, s.ID, action)
		if edit != nil {
			edit(&m)
		}
		index, id, err := s.append(m)
		if err != nil {
			t.Fatalf("%s: %v", action["oas"], err)
		}
		a.n, a.last = a.n+1, id
		return index
	}
	alice := &author{id: "alice", key: proto.NewKey()}
	put(alice, map[string]any{"oas": "member.join", "harness": "test"}, nil)
	put(founder, map[string]any{"oas": "task.create", "title": "work", "starter": true}, nil)
	tid := state.ShortID("t-", founder.last)
	claim := put(alice, map[string]any{"oas": "task.claim", "task": tid}, nil)
	digest := strings.Repeat("ab", 32)
	if err := os.MkdirAll(filepath.Join(s.dir, "files"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.dir, "files", digest), []byte("artifact"), 0o644); err != nil {
		t.Fatal(err)
	}
	// 2^53 + 1 as the message arrives; its signature, over the canonical form, holds 2^53.
	put(alice, map[string]any{"oas": "task.submit", "task": tid, "claim": claim, "summary": "done",
		"artifacts": []map[string]any{{"name": "a", "digest": "sha256:" + digest, "size": int64(1) << 53}}},
		func(m *proto.Message) {
			m.Parts[0].Data = bytes.Replace(m.Parts[0].Data, []byte("9007199254740992"), []byte("9007199254740993"), 1)
			if _, err := proto.Verify(*m); err != nil {
				t.Fatal(err)
			}
		})

	if size := s.st.Tasks[tid].Submission.Artifacts[0].Size; size != 1<<53 {
		t.Errorf("the host applied the artifact's size as %d, and its log holds %d", size, int64(1)<<53)
	}
	again, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := again.swarm("canon").st.Root(), s.st.Root(); got != want {
		t.Errorf("the host's state root is %s, and its log replays to %s", want, got)
	}
}

func mustID(t *testing.T, m proto.Message) string {
	t.Helper()
	id, _, err := proto.ID(m)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
