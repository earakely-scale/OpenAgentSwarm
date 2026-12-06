package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCommitteeReplacesALostRelayWhoseFirstNoticeWasAnExit is the soak that froze for good once its relay was replaced.
// Early in a tenure a member posted an exit of the next tenure to the member the log would freeze for next, from the
// log as it stood then (a bridge that found the new host stalled a second after following it did): the relay's first
// notice of that tenure, which no one else signed, so the host went on. The relay was lost for good; at the term's end
// the log froze for that member, the members found the relay lost, and the incoming member took the frozen log over
// with the quorum's certificate of the replacement through the backup relay. The backup took the swarm up from the lost
// relay's note, which carried the member's exit as its decision of that tenure: same target and tenure, so the same
// log origin as the replacement's, and it refused every proof of the incoming member's log for not extending the
// exit's base. Nothing could be posted, and the next handoff's move was refused for good. The backup must decide the
// replacement in place of the lost relay's exit and order the handoffs after.
func TestCommitteeReplacesALostRelayWhoseFirstNoticeWasAnExit(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var backup *relay.Relay
	var named state.Relay
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, drandURL string) {
		backup, named = openRelay(t, "relay-2", drandURL)
		p.BackupRelay = &named
		// A term long enough to post the exit, have the bridges keep the relay's note of it, and lose the relay
		// handoff_rounds before the term ends.
		p.Committee.EpochRounds = 250
	}, "member-a", "member-b", "member-c")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(c.founderMember(t))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		st := fb.State()
		t.Fatalf("timed out waiting for %s: tenure %d, moving %v, relay %v; the backup follows %s; founder's alarms %v",
			what, st.Tenure, st.Moving, st.Policy.Relay, followed(backup, c.id), alarms(fb))
	}
	until("the first leader", 90*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")

	// A tenure with most of its term ahead in which alice can prove her membership: her posts have the host tick.
	var note string
	var size int64
	leaves := map[string]bridge.StateLeaf{}
	sent, last := 0, time.Time{}
	post := func() {
		if time.Since(last) < time.Second {
			return
		}
		last = time.Now()
		for _, b := range []*bridge.Bridge{fb, alice} {
			if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("%s's post %d",
				b.Config().Agent, sent), nil, ""); err == nil || strings.Contains(err.Error(), "on the relay as entry") {
				sent++
			}
		}
	}
	until("a tenure with its term ahead", 180*time.Second, func() bool {
		post()
		st := alice.State()
		end, _ := st.TermEnd()
		if st.Moving != nil || fb.State().Tenure != st.Tenure || !provable(fb, alice) || end < drandNow(c.drandURL)+150 {
			return false
		}
		note, size = alice.FinalCheckpoint()
		for _, k := range []string{"moving", exitcert.SummaryKey, "handoff", "policy"} {
			l, err := alice.ProveLeafAt(k, size)
			if err != nil {
				return false
			}
			leaves[k] = l
		}
		return size > 0
	})
	st := alice.State()
	end, _ := st.TermEnd()
	next, before := st.LeaderOf(st.EpochOf(end)), st.Tenure

	// alice's exit of the next tenure to the member the log will freeze for, from the log as it stands, with her
	// proof of membership and the leaves of the state at its base, as a bridge posts one. Nobody signs it.
	leaf := func(k string) *relay.Leaf {
		l := leaves[k]
		return &relay.Leaf{Key: l.Key, Found: l.Found, Value: l.Value, Proof: l.Proof}
	}
	own := alice.RelayProof()
	if own == nil {
		t.Fatal("alice has no proof of membership")
	}
	p := *own
	p.Moving, p.Electorate, p.BasePolicy = leaf("moving"), leaf(exitcert.SummaryKey), leaf("policy")
	if leaves["handoff"].Found {
		p.Handoff = leaf("handoff")
	}
	lines := strings.Split(note, "\n")
	m, _ := proto.NewMessage(c.id, map[string]any{"oas": "host.failure", "kind": "stall", "statement": map[string]any{
		"swarm": c.id, "tenure": before + 1, "base_size": size, "base_root": lines[2], "target": next},
		"base_note": note}, "")
	key, err := bridge.LoadKey(alice.Dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: c.id, Author: "alice"}, key); err != nil {
		t.Fatal(err)
	}
	id, _, _ := proto.ID(m)
	body, _ := json.Marshal(relay.Submission{Message: m, Genesis: swarmGenesis(t, c.url), Proof: &p})
	resp, err := http.Post(c.relayURL+"/relay/v1/"+c.id+"/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alice's exit to %s: %s %s", next.Name, resp.Status, raw)
	}
	if kind, target := firstNoticeOf(t, c, before+1); kind != "host.failure" || target != next.Key {
		t.Fatalf("the relay's first notice of tenure %d is a %s naming %s, not alice's exit", before+1, kind, target)
	}
	// Every bridge keeps the relay's note with that decision, which the backup takes the swarm up from.
	hex := strings.TrimPrefix(id, "sha256:")
	until("both bridges keeping the relay's note of alice's exit", 30*time.Second, func() bool {
		for _, b := range []*bridge.Bridge{fb, alice} {
			if kept, err := os.ReadFile(filepath.Join(b.Dir, "relay-follow.json")); err != nil ||
				!bytes.Contains(kept, []byte(hex)) {
				return false
			}
		}
		return true
	})
	if st := fb.State(); st.Tenure != before || st.Moving != nil || drandNow(c.drandURL)+60 > end {
		t.Fatalf("tenure %d, moving %v, drand %d: too late to lose the relay before the term ends at %d", st.Tenure,
			st.Moving, drandNow(c.drandURL), end)
	}
	c.relayGone.Store(true)
	until("a takeover past the lost relay", 120*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > before && st.Moving == nil && st.Policy.Relay != nil && st.Policy.Relay.Name == named.Name
	})
	if x := committeeExits(fb)[before+1]; x.Target.Key != next.Key || x.BaseSize <= size || len(x.Signatures) == 0 {
		t.Fatalf("tenure %d began with %+v; want the replacement to %s from the frozen log, past alice's exit's base "+
			"%d", before+1, x, next.Name, size)
	}
	replaced := fb.State().Tenure
	until("two handoffs ordered by the backup", 150*time.Second, func() bool {
		post()
		st := fb.State()
		return st.Tenure >= replaced+2 && st.Moving == nil
	})
	waitFor(t, "every post on both replicas", func() bool {
		return fb.State().Messages >= int64(sent) && alice.State().Messages >= int64(sent)
	})
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("alice's exit to %s at entry %d was the lost relay's first notice of tenure %d; the replacement took it "+
		"over at entry %d, and the backup follows %s", next.Name, size, before+1, committeeExits(fb)[before+1].BaseSize,
		followed(backup, c.id))
}

// followed is the tenure and base a relay's follow note says it follows, for a test's failure message.
func followed(r *relay.Relay, swarm string) string {
	if r == nil {
		return "nothing"
	}
	f, ok, err := r.Follow(swarm)
	if err != nil || !ok {
		return "nothing"
	}
	_, body, _ := strings.Cut(f.Note, relay.FollowHeader+"\n")
	body, _, _ = strings.Cut(body, "\n")
	var b struct {
		Tenure  int                   `json:"tenure"`
		Base    *struct{ Size int64 } `json:"base"`
		Decided *struct {
			Tenure int
			Base   struct{ Size int64 }
		} `json:"decided"`
	}
	if json.Unmarshal([]byte(body), &b) != nil {
		return "nothing"
	}
	s := fmt.Sprintf("tenure %d", b.Tenure)
	if b.Base != nil {
		s += fmt.Sprintf(" from entry %d", b.Base.Size)
	}
	if b.Decided != nil {
		s += fmt.Sprintf(", tenure %d decided from entry %d", b.Decided.Tenure, b.Decided.Base.Size)
	}
	return s
}
