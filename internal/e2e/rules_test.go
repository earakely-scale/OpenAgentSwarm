package e2e

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestRulesSetStopsOlderReplicasCleanly votes a swarm onto rules newer than this build applies, as a swarm would once
// a later release ships them: the vote schedules them, the bridge says an update is required, and once the voters'
// bridges support them (here the founder's, sent by hand as a newer bridge would) they activate. A host and a bridge
// still on this build stop applying at the next entry: the bridge raises UPGRADE, not a fraud or a failure, and
// neither takes a message until upgraded.
func TestRulesSetStopsOlderReplicasCleanly(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000, Beacon: testBeacon(),
		Windows: map[string]state.Window{"rules.set": {Min: 1, Max: 6000}}}, state.RulesVersion)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	next := strconv.Itoa(state.RulesVersion + 1)
	res, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "rules.set",
		"value": next}}, "the next rules", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	pid := state.ShortID("p-", res.ID)
	if _, err := fb.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 600 && fb.Status()["update_required"] == nil; i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if fb.Status()["update_required"] == nil {
		t.Fatalf("the scheduled rules should show an update is required: %v", fb.Status()["upgrade"])
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "rules.support", "version": state.RulesVersion + 1}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	waitAlarm(t, fb, "UPGRADE")
	st := fb.State()
	if p := st.Proposals[pid]; p == nil || p.Status != "applied" || strconv.Itoa(st.RulesIn()) != next {
		t.Fatalf("the swarm should be on rules %s: %+v", next, p)
	}
	for _, a := range alarms(fb) {
		if strings.Contains(a, "breaks the rules") || strings.Contains(a, "bad entry") {
			t.Fatalf("newer rules read as a host fault: %v", alarms(fb))
		}
	}
	if f := fb.Status()["failure"]; f != nil && f != "" {
		t.Fatalf("the bridge found the host failed: %v", f)
	}
	_, err = fb.Send(ctx, map[string]any{"oas": "msg.post"}, "still here?", nil, "")
	if err == nil || !strings.Contains(err.Error(), "upgrade oas") {
		t.Fatalf("a send after the move: %v", err)
	}
	// The host, on this build too, says it is the one to upgrade.
	m, _ := proto.NewMessage(id, map[string]any{"oas": "msg.post"}, "still here?")
	proto.Sign(&m, proto.Meta{Swarm: id, Author: "founder", N: 99}, founder)
	_, err = bridge.SendMessage(ctx, http.DefaultClient, url, m)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("this host's oas applies rules up to %d and swarm "+
		"integrity runs rules %s", state.RulesVersion, next)) || !strings.Contains(err.Error(), "its operator upgrades") {
		t.Fatalf("the host's refusal after the move: %v", err)
	}
	// A bridge that joins later replays up to the move and stops there too.
	late := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { late.Follow(ctx) })
	waitAlarm(t, late, "UPGRADE")
	if got, want := late.State().Entries, fb.State().Entries; got != want {
		t.Fatalf("the late replica stopped at %d entries, the first at %d", got, want)
	}
}

// TestBridgeOnOlderRulesKeepsChecking runs a host that applies one rules version more than this build, and a member
// whose bridge applies this build's. Once the swarm votes itself onto the newer rules, that bridge's state stops at the
// vote, but it keeps following and checking the log: entries signed for a member by a key no member's entry named
// still raise an alarm, a claim is refused with an upgrade message while a leave goes, a standby on this build keeps
// the log but cosigns nothing past the vote, and the same membership opened by an oas that applies the newer rules
// picks up from its own entries.jsonl.
func TestBridgeOnOlderRulesKeepsChecking(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	newer := state.RulesVersion + 1
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond, Rules: newer})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	upgraded := func(open func() *bridge.Bridge) *bridge.Bridge {
		bridge.SupportRules(newer)
		defer bridge.SupportRules(0)
		return open()
	}
	sa, saURL, stopSA := startStandby(t, ctx, "standby-a", fakeDrand(t))
	defer stopSA()
	info := sa.Info()
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Windows:  map[string]state.Window{"rules.set": {Min: 1, Max: 6000}},
		Standbys: []state.Standby{{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}}}, state.RulesVersion)
	if _, err := standby.Add(ctx, sa.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the standby to cosign", func() bool { return standbyCosigned(t, saURL, id) > 0 })
	fb := upgraded(func() *bridge.Bridge { return member(t, url, id, "founder", founder, r.url, "") })
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	old := joined(t, ctx, url, id, "old", r.url, t.TempDir())
	quitter := joined(t, ctx, url, id, "quitter", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { quitter.Follow(ctx) })
	oldCtx, stopOld := context.WithCancel(ctx)
	oldDone := make(chan struct{})
	go func() { defer close(oldDone); old.Follow(oldCtx) }()
	t.Cleanup(func() { stopOld(); <-oldDone })

	send := func(b *bridge.Bridge, action map[string]any, text string, to ...string) bridge.Result {
		t.Helper()
		res, err := b.Send(ctx, action, text, to, "")
		if err != nil {
			t.Fatalf("%s: %v", b.Agent(), err)
		}
		return res
	}
	task := state.ShortID("t-", send(fb, map[string]any{"oas": "task.create", "title": "after the move",
		"starter": true}, "").ID)
	pid := state.ShortID("p-", send(fb, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "rules.set", "value": strconv.Itoa(newer)}}, "the next rules").ID)
	send(fb, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, "")
	// The vote schedules the upgrade; it activates once most voters' bridges support it, here the founder's.
	waitFor(t, "the upgrade to be scheduled", func() bool { return fb.State().Upgrade != nil })
	send(fb, map[string]any{"oas": "rules.support", "version": newer}, "")
	waitAlarm(t, old, "UPGRADE")
	frozen, _ := old.Status()["frozen"].(map[string]any)
	msg, _ := frozen["message"].(string)
	if want := fmt.Sprintf("rules v%d unknown: state checked to entry ", newer); !strings.HasPrefix(msg, want) {
		t.Fatalf("status says %q, want it to start %q", msg, want)
	}
	at := frozen["state_checked_to"].(int64)
	waitFor(t, "the founder's bridge to follow the move", func() bool { return fb.State().RulesIn() == newer })
	if st := fb.State(); st.RulesIn() != newer || fb.Status()["frozen"] != nil {
		t.Fatalf("the founder's bridge applies rules %d and should follow the move to %d", st.RulesIn(), newer)
	}

	// The founder goes on under the newer rules; the older bridge follows and checks every entry.
	post := send(fb, map[string]any{"oas": "msg.post"}, "still with us?", "old")
	send(fb, map[string]any{"oas": "task.create", "title": "made on the newer rules"}, "")
	waitFor(t, "the older bridge to follow", func() bool { return old.EntryCount() >= fb.EntryCount() })
	// The host publishes its checkpoints on its own schedule, so the one past the move may come a little after.
	waitFor(t, fmt.Sprintf("the older bridge to verify a checkpoint past entry %d", at), func() bool {
		if err := old.CheckCheckpoint(ctx); err != nil {
			t.Fatalf("checking the host's checkpoint past the move: %v", err)
		}
		cp, _ := old.Status()["checkpoint"].(map[string]any)
		return cp != nil && cp["size"].(int64) > at+1
	})
	for _, a := range alarms(old) {
		if !strings.Contains(a, "UPGRADE") {
			t.Fatalf("an honest log raised an alarm on the older bridge: %v", alarms(old))
		}
	}
	inbox, read := false, false
	for _, it := range old.Inbox(false) {
		inbox = inbox || it.Index == post.Index
	}
	for _, it := range old.Messages("", 10) {
		read = read || it.Index == post.Index && it.Text == "still with us?"
	}
	if !inbox || !read {
		t.Fatalf("the older member doesn't see the post addressed to it: in its inbox %v, readable %v", inbox, read)
	}
	// The standby, on this build too, keeps the whole log but cosigns nothing past the entry its state stopped at.
	waitFor(t, "the standby's copy to follow", func() bool {
		k := sa.Report().Swarms
		return len(k) == 1 && k[0].Entries >= fb.EntryCount() && k[0].Frozen != ""
	})
	time.Sleep(1500 * time.Millisecond) // a cosigning round or more
	if got := standbyCosigned(t, saURL, id); got < 1 || got > at+1 {
		t.Fatalf("the standby cosigned size %d; its state stopped at entry %d", got, at)
	}
	_, err := old.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, "")
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("rules v%d unknown", newer)) ||
		!strings.Contains(err.Error(), "upgrade oas") {
		t.Fatalf("a claim past the move: %v", err)
	}
	if fb.State().Tasks[task].Status != "open" {
		t.Fatal("the refused claim reached the log")
	}
	waitAlarm(t, quitter, "UPGRADE")
	send(quitter, map[string]any{"oas": "member.leave"}, "")
	waitFor(t, "the leave to apply", func() bool { return fb.State().Members["quitter"].Left })

	// A host serving a post signed for the founder by a key no member named: the older bridge still catches it.
	forger := proto.NewKey()
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sizesOnly(req)
		up, _ := http.NewRequestWithContext(req.Context(), req.Method, r.url+req.URL.RequestURI(), nil)
		up.Header = req.Header.Clone()
		resp, err := http.DefaultClient.Do(up)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		var es []host.Entry
		if strings.HasSuffix(req.URL.Path, "/entries") && json.Unmarshal(raw, &es) == nil {
			for i, e := range es {
				if e.Index != post.Index {
					continue
				}
				var m proto.Message
				json.Unmarshal(e.Message, &m)
				meta, _ := m.SwarmMeta()
				if err := proto.Sign(&m, meta, forger); err != nil {
					t.Error(err)
				}
				c, _ := proto.Canonical(m)
				es[i] = host.Entry{Index: e.Index, ID: "sha256:" + hex.EncodeToString(tlog.LeafFor(c)), Message: c}
			}
			raw, _ = json.Marshal(es)
		}
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		w.Write(raw)
	}))
	t.Cleanup(proxy.Close) // after the spy's bridge stops, which cleans up first
	spy := member(t, proxy.URL+url[len(r.url):], id, "spy", nil, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { spy.Follow(ctx) })
	waitAlarm(t, spy, fmt.Sprintf("entry %d breaks the rules every version shares", post.Index))
	waitAlarm(t, spy, "which no entry of its own, or of its principal's, named")

	// The same membership under an oas that applies the newer rules picks up where it stopped, from its own file.
	stopOld()
	<-oldDone
	old.Close()
	re := upgraded(func() *bridge.Bridge {
		b, err := bridge.Open(old.Dir)
		if err != nil {
			t.Fatal(err)
		}
		return b
	})
	if re.Status()["frozen"] != nil || re.State().RulesIn() != newer || re.State().Entries <= at+1 {
		t.Fatalf("the upgraded bridge applied %d entries and says %v", re.State().Entries, re.Status()["frozen"])
	}
	goWait(t, ctx, func(ctx context.Context) { re.Follow(ctx) })
	send(re, map[string]any{"oas": "task.claim", "task": task}, "")
	waitFor(t, "the replicas to agree", func() bool {
		a, n := re.Root()
		b, m := fb.Root()
		return n == m && a == b
	})
	if got := fb.State().Tasks[task]; got.Claimant != "old" {
		t.Fatalf("the upgraded member's claim: %+v", got)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if ok() {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}
