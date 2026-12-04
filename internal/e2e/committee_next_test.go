package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
)

// relayTenure is the tenure the rig's relay follows, from its follow note, or -1 before it verified a checkpoint.
func relayTenure(c *committeeRig) int {
	f, ok, err := c.relay.Follow(c.id)
	if err != nil || !ok {
		return -1
	}
	_, body, _ := strings.Cut(f.Note, relay.FollowHeader+"\n")
	body, _, _ = strings.Cut(body, "\n")
	var b struct {
		Tenure int `json:"tenure"`
	}
	if json.Unmarshal([]byte(body), &b) != nil {
		return -1
	}
	return b.Tenure
}

// TestCommitteeRelayTakesAnExitPostedBeforeItFollowedTheWinner is the live run that froze. A handoff's winner took the
// swarm over, and the first notice of the tenure after its own, an exit from its log, reached the relay before any
// post proved the winner's log to it: its author proved membership under the log before, as a bridge does until a
// final checkpoint covers a tick of the new log. Members take that exit as the next tenure's first notice, sign it once
// the next handoff stalls behind it, and follow its target. The relay took it only as evidence that the winner served:
// once the members' signatures moved it to the winner's log it held no decision of the next tenure, refused every
// proof of the exit's target's log, and refused the next handoff's move too, so the swarm froze for good at the end of
// the target's term. The committee must rotate past it, with the relay following.
func TestCommitteeRelayTakesAnExitPostedBeforeItFollowedTheWinner(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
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
		t.Fatalf("timed out waiting for %s; the relay follows tenure %d; founder's alarms %v", what, relayTenure(c),
			alarms(fb))
	}
	until("the first leader", 90*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	until("a tick alice can prove her membership with", 60*time.Second, func() bool { return provable(fb, alice) })
	// alice's proof under the log of the tenure before the winner's, which a bridge keeps until a final checkpoint of
	// the winner's log covers a tick.
	old := alice.RelayProof()
	if old == nil {
		t.Fatal("alice has no proof of membership")
	}
	st := fb.State()
	end, _ := st.TermEnd()
	win, before := st.LeaderOf(st.EpochOf(end)), st.Tenure
	until(win.Name+" serving the members", 60*time.Second, func() bool {
		for _, b := range []*bridge.Bridge{fb, alice} {
			if st := b.State(); st.Tenure != before+1 || st.HostKey != win.Key || st.Moving != nil {
				return false
			}
		}
		return true
	})
	st = alice.State()
	end, _ = st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	var note string
	var size int64
	leaves := map[string]bridge.StateLeaf{}
	until("a final checkpoint of "+win.Name+"'s log that alice holds the state at", 30*time.Second, func() bool {
		note, size = alice.FinalCheckpoint()
		if !strings.HasPrefix(note, win.Name+"/s/") {
			return false
		}
		for _, k := range []string{"moving", exitcert.SummaryKey, "handoff", "policy"} {
			l, err := alice.ProveLeafAt(k, size)
			if err != nil {
				return false
			}
			leaves[k] = l
		}
		return true
	})
	if n := relayTenure(c); n > before || fb.State().Moving != nil {
		t.Fatalf("the relay follows tenure %d, or %s's term is over: too late to post the exit before the relay "+
			"follows the winner", n, win.Name)
	}
	leaf := func(k string) *relay.Leaf {
		l := leaves[k]
		return &relay.Leaf{Key: l.Key, Found: l.Found, Value: l.Value, Proof: l.Proof}
	}
	p := *old
	p.Moving, p.Electorate, p.BasePolicy = leaf("moving"), leaf(exitcert.SummaryKey), leaf("policy")
	if leaves["handoff"].Found {
		p.Handoff = leaf("handoff")
	}
	lines := strings.Split(note, "\n")
	m, _ := proto.NewMessage(c.id, map[string]any{"oas": "host.failure", "kind": "stall", "statement": map[string]any{
		"swarm": c.id, "tenure": before + 2, "base_size": size, "base_root": lines[2], "target": next},
		"base_note": note}, "")
	key, err := bridge.LoadKey(alice.Dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: c.id, Author: "alice"}, key); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(relay.Submission{Message: m, Genesis: swarmGenesis(t, c.url), Proof: &p})
	resp, err := http.Post(c.relayURL+"/relay/v1/"+c.id+"/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("alice's exit from %s's log, with her proof of the log before: %s %s", win.Name, resp.Status, raw)
	}
	if n := relayTenure(c); n > before {
		t.Fatalf("the relay follows tenure %d once alice's exit is in, past tenure %d", n, before)
	}

	until("the committee past the exit's tenure, the relay following", 150*time.Second, func() bool {
		a, b := fb.State(), alice.State()
		return a.Tenure >= before+3 && a.Moving == nil && b.Tenure == a.Tenure && b.HostKey == a.HostKey &&
			relayTenure(c) >= before+2
	})
	kind, target := firstNoticeOf(t, c, before+2)
	x := committeeExits(fb)[before+2]
	if kind != "host.failure" || target != next.Key || x.Target.Key != next.Key || x.BaseSize != size ||
		len(x.Signatures) == 0 {
		t.Fatalf("tenure %d: the relay's first notice is a %s naming %s, and it began with %+v; alice's exit named %s "+
			"at entry %d", before+2, kind, target, x, next.Name, size)
	}
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("alice's exit from %s's log, posted before the relay followed it, took tenure %d to %s at entry %d; tenure "+
		"%d now, the relay following tenure %d", win.Name, before+2, next.Name, size, fb.State().Tenure, relayTenure(c))
}
