//go:build faults

package e2e

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// TestFederationHonestWritersExact runs TestFederationParentAndChild on a host that logs each message as its writer
// wrote it, its swarm metadata and signature spelling unchanged. The rules-6 replica the host applies each entry to
// refuses any form but a message's exact one, so the run passes only if every writer it exercises writes exactly: the
// genesis and join a client signs, the bridges' proposals, votes, task actions, anchors, citations and posts, with and
// without a thread, recipients or a seen checkpoint, and the host's ticks and final checkpoints. The host then refuses
// a post in another form, so the check is live.
func TestFederationHonestWritersExact(t *testing.T) {
	federationParentAndChild(t, func(r *hostRig) { r.h.LogAsSent(true) }, func(f fedRun) {
		if _, err := f.worker.Send(f.ctx, map[string]any{"oas": "msg.post"}, "for the founder", []string{"founder"},
			""); err != nil {
			t.Fatal(err)
		}
		kinds := map[string]bool{}
		seen, to := false, false
		for _, url := range []string{f.parent, f.child} {
			for i, e := range hostEntries(t, url, 0) {
				var m proto.Message
				if err := json.Unmarshal(e.Message, &m); err != nil {
					t.Fatal(err)
				}
				if _, changed := proto.Normalized(m); changed {
					t.Fatalf("entry %d of %s isn't in its exact form: %s", i, url, e.Message)
				}
				a, _ := m.Action()
				meta, err := m.SwarmMeta()
				if err != nil {
					t.Fatal(err)
				}
				kinds[a.Kind] = true
				seen, to = seen || meta.Seen != "", to || len(meta.To) > 0
			}
		}
		for _, k := range []string{"swarm.genesis", "clock.tick", "checkpoint.final", "member.join", "proposal.create",
			"vote.cast", "task.create", "task.delegate", "task.claim", "task.submit", "task.review", "child.anchor",
			"task.cite", "msg.post"} {
			if !kinds[k] {
				t.Errorf("the run logged no %s", k)
			}
		}
		if !seen || !to {
			t.Errorf("no entry names a seen checkpoint (%v) or recipients (%v)", seen, to)
		}

		// The founder's next post in the child, with a key its swarm metadata has no field for.
		var err error
		for try := 0; try < 5; try++ {
			mem := f.cb.State().Members["founder"]
			m, _ := proto.NewMessage(f.childID, map[string]any{"oas": "msg.post"}, "in another form")
			if err := proto.Sign(&m, proto.Meta{Swarm: f.childID, Author: "founder", N: mem.N + 1, Prev: mem.Last},
				f.founder); err != nil {
				t.Fatal(err)
			}
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(m.Metadata[proto.ExtURI], &meta); err != nil {
				t.Fatal(err)
			}
			meta["note"] = json.RawMessage(`"x"`)
			m.Metadata[proto.ExtURI], _ = json.Marshal(meta)
			if _, err = bridge.SendMessage(f.ctx, http.DefaultClient, f.child, m); err == nil ||
				!strings.Contains(err.Error(), "author chain broken") {
				break
			}
		}
		if err == nil || !strings.Contains(err.Error(), "rules 6 reads an entry exactly") {
			t.Fatalf("the host took a post in another form: %v", err)
		}
	})
}
