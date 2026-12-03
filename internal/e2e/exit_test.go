package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// reconfigure rewrites a membership's config and reopens its bridge.
func reconfigure(t *testing.T, b *bridge.Bridge, change func(*bridge.Config)) *bridge.Bridge {
	t.Helper()
	cfg := b.Config()
	change(&cfg)
	if err := bridge.WriteConfig(b.Dir, cfg); err != nil {
		t.Fatal(err)
	}
	b.Close()
	nb, err := bridge.Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	return nb
}

// TestExitToTheStandby kills a swarm's host while a member has a message waiting. With nobody stepping in, the
// bridges find the host stalled, agree on a base through the relay, and two-thirds of the voting principals sign an
// exit; the standby carries the log over and becomes the host; every bridge re-points, the waiting message lands,
// and a claim made before the failure keeps its log position.
func TestExitToTheStandby(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	hostCtx, killHost := context.WithCancel(ctx)
	hostKey := proto.NewKey()
	// A witness cosigns the old host's checkpoints and, after the exit, the new host's: members count only those.
	// It is told only the host's list, and finds the standby's through the host's /witness/lists.
	w, err := witness.New(t.TempDir(), "test-witness", proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	w.FollowStandbys = true
	wsrv := httptest.NewServer(w.Handler())
	t.Cleanup(wsrv.Close)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: hostKey, DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond, WitnessURL: wsrv.URL, WitnessVKey: w.VKey()})
	w.AddLogList(ctx, r.url+"/witness/logs")
	goWait(t, hostCtx, func(ctx context.Context) { r.h.Run(ctx) })
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	// Every exit signature a bridge posts must be one it recorded first: a bridge stopped between the post and the
	// record would otherwise be free to sign a second exit in the same tenure.
	var dirs sync.Map // agent id -> membership folder
	relayHandler := rl.Handler()
	relaySrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		var in struct {
			Message proto.Message `json:"message"`
		}
		if json.Unmarshal(body, &in) == nil {
			if a, ok := in.Message.Action(); ok && a.Kind == "exit.sign" {
				meta, _ := in.Message.SwarmMeta()
				if dir, ok := dirs.Load(meta.Author); ok {
					if _, err := os.Stat(filepath.Join(dir.(string), "exit-signed.json")); err != nil {
						t.Errorf("%s posted an exit signature it hadn't recorded", meta.Author)
					}
				}
			}
		}
		req.Body = io.NopCloser(bytes.NewReader(body))
		relayHandler.ServeHTTP(rw, req)
	}))
	t.Cleanup(relaySrv.Close)
	sa, saURL, stopA := startStandbyWitnessed(t, ctx, "standby-a", drandURL, wsrv.URL, w.VKey())
	defer stopA()
	info := sa.Info()
	sb := state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Standbys: []state.Standby{sb}, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
	if _, err := standby.Add(ctx, sa.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	// The host's /witness/lists names the relay's list too: a relay's mailbox is a log the swarm's witnesses cosign.
	if lists := getText(t, r.url+"/witness/lists"); !strings.Contains(lists, relaySrv.URL+"/witness/logs\n") ||
		!strings.Contains(lists, saURL+"/witness/logs\n") {
		t.Fatalf("the host's /witness/lists:\n%s", lists)
	}
	quick := func(b *bridge.Bridge) *bridge.Bridge {
		b = reconfigure(t, b, func(c *bridge.Config) { c.StallAfter, c.WitnessVKey = "2s", w.VKey() })
		b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 2*time.Second, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := quick(member(t, url, id, "founder", founder, r.url, ""))
	alice := quick(joined(t, ctx, url, id, "alice", r.url, t.TempDir()))
	bob := quick(joined(t, ctx, url, id, "bob", r.url, t.TempDir()))
	for _, b := range []*bridge.Bridge{fb, alice, bob} {
		dirs.Store(b.Agent(), b.Dir)
	}
	mk := func() string {
		t.Helper()
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		return state.ShortID("t-", res.ID)
	}
	for _, b := range []*bridge.Bridge{alice, bob} {
		task := mk()
		if _, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
			t.Fatal(err)
		}
		tk := waitTask(t, b, task, "claimed")
		if _, err := b.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "hi"},
			"", nil, ""); err != nil {
			t.Fatal(err)
		}
		waitTask(t, fb, task, "submitted")
		if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil,
			""); err != nil {
			t.Fatal(err)
		}
	}
	// Alice holds a claim when the host dies; its fence token is its log index.
	open := mk()
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": open}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	claim := waitTask(t, alice, open, "claimed").Claim
	if _, err := bob.Send(ctx, map[string]any{"oas": "msg.post"}, "before the outage", nil, ""); err != nil {
		t.Fatal(err)
	}
	var base int64
	for i := 0; i < 200 && base == 0; i++ {
		fb.CheckCheckpoint(ctx)
		_, base = fb.FinalCheckpoint()
		time.Sleep(50 * time.Millisecond)
	}
	for i := 0; i < 200 && standbyCosigned(t, saURL, id) < base; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if base == 0 || standbyCosigned(t, saURL, id) < base {
		t.Fatalf("the standby never caught up with %d before the outage", base)
	}
	before, err := collect(fb.EntriesUpTo(base))
	if err != nil {
		t.Fatal(err)
	}

	// The host dies. Bob's next message can't reach it and goes to the relay; the rest happens on its own.
	killHost()
	r.srv.CloseClientConnections()
	r.srv.Close()
	start := time.Now()
	if _, err := bob.Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down?", nil, ""); err == nil ||
		!strings.Contains(err.Error(), "on the relay") {
		t.Fatalf("a message to a dead host should go to the relay: %v", err)
	}
	for _, b := range []*bridge.Bridge{fb, alice, bob} {
		for i := 0; i < 400 && b.State().Tenure == 0; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if b.State().Tenure != 1 {
			st := b.Status()
			t.Fatalf("%s never left the dead host: alarms %v; entries %v, relay %v, base %d", b.Config().Agent, alarms(b),
				st["entries"], st["relay"], base)
		}
	}
	t.Logf("every bridge followed the standby %s after the host died", time.Since(start).Round(time.Millisecond))

	for _, b := range []*bridge.Bridge{fb, alice, bob} {
		st := b.State()
		if st.HostKey != sb.Key || len(st.Policy.Standbys) != 0 {
			t.Fatalf("%s: the standby should be the host now: %+v", b.Config().Agent, st.Policy)
		}
		after, err := collect(b.EntriesUpTo(base))
		if err != nil || len(after) != len(before) {
			t.Fatalf("%s: reading back %d entries: %d, %v", b.Config().Agent, base, len(after), err)
		}
		for i := range before {
			if after[i].ID != before[i].ID {
				t.Fatalf("%s: entry %d changed across the exit", b.Config().Agent, i)
			}
		}
		if !strings.HasPrefix(b.Config().SwarmURL, saURL) {
			t.Fatalf("%s still follows %s", b.Config().Agent, b.Config().SwarmURL)
		}
	}
	// Bob's waiting message lands on the new host.
	for i := 0; i < 200; i++ {
		found := false
		entries, _ := collect(fb.EntriesUpTo(fb.State().Entries))
		for _, e := range entries {
			found = found || strings.Contains(string(e.Message), "is the host down?")
		}
		if found {
			break
		}
		if i == 199 {
			t.Fatal("bob's waiting message never reached the new host")
		}
		time.Sleep(50 * time.Millisecond)
	}
	// Alice's claim from before the failure keeps its log position, and her work is accepted on the new host.
	tk, _ := alice.Task(open)
	if tk.Status != "claimed" || tk.Claim != claim {
		t.Fatalf("alice's claim moved across the exit: %+v (was %d)", tk, claim)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": open, "claim": claim, "summary": "done"},
		"", nil, ""); err != nil {
		t.Fatalf("submitting on the new host with the old claim: %v", err)
	}
	waitTask(t, fb, open, "submitted")
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": open, "decision": "accept"}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	waitTask(t, bob, open, "accepted")
	agree := false
	for i := 0; i < 100 && !agree; i++ {
		a, b, f := alice.State(), bob.State(), fb.State()
		agree = a.Entries == b.Entries && b.Entries == f.Entries && a.Root() == b.Root() && b.Root() == f.Root()
		time.Sleep(50 * time.Millisecond)
	}
	if !agree {
		t.Fatal("the bridges disagree on the state after the exit")
	}
	for _, b := range []*bridge.Bridge{fb, alice, bob} {
		var signers string
		for i := 0; i < 200; i++ {
			cp, _ := b.Status()["checkpoint"].(map[string]any)
			if signers = fmt.Sprint(cp["signers"]); strings.Contains(signers, "test-witness") {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		if b.Config().WitnessVKey != w.VKey() || !strings.Contains(signers, "test-witness") ||
			!strings.Contains(signers, "standby-a") {
			t.Fatalf("%s should count only the new host's witnessed checkpoints: %s", b.Config().Agent, signers)
		}
	}

	// The old host comes back with its stale log, and someone joins through it. Their bridge finds the exit in the
	// relay, follows the new host, and sends its join there.
	revived := startHostConfig(t, host.Config{Dir: r.dir, Name: "test-host", Key: hostKey, DrandURL: drandURL,
		AllowCreate: true, DisableTicks: true})
	late := quick(joined(t, ctx, revived.url+"/s/integrity", id, "late", revived.url, t.TempDir()))
	for i := 0; i < 400 && late.State().Tenure == 0; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if late.State().Tenure != 1 || !strings.HasPrefix(late.Config().SwarmURL, saURL) {
		t.Fatalf("a member who joined through the stale host should follow the exit: tenure %d, url %s",
			late.State().Tenure, late.Config().SwarmURL)
	}
	for i := 0; i < 200 && fb.State().Members["late"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if fb.State().Members["late"] == nil {
		t.Fatal("the late member's join never reached the new host")
	}
}

// TestHostMoveByVote moves a working host to its standby by vote: once the move passes, the old host's log is
// frozen, the standby takes over with no signatures, and every bridge follows it with claims intact.
func TestHostMoveByVote(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	l := &lazy{h: http.NotFoundHandler()}
	srv := httptest.NewServer(l)
	t.Cleanup(srv.Close)
	sa, stopA := startStandbyAt(t, ctx, srv, l, t.TempDir(), "standby-a", drandURL, "", "")
	defer stopA()
	saURL := srv.URL
	info := sa.Info()
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Standbys: []state.Standby{{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey}}})
	if _, err := standby.Add(ctx, sa.Dir, url+"#"+id); err != nil {
		t.Fatal(err)
	}
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(member(t, url, id, "founder", founder, r.url, ""))
	alice := start(joined(t, ctx, url, id, "alice", r.url, t.TempDir()))
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	task := state.ShortID("t-", res.ID)
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	claim := waitTask(t, alice, task, "claimed").Claim

	proposed, err := fb.Send(ctx, map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "host.move", "value": "standby-a"}, "rationale": "moving to a bigger machine"}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": state.ShortID("p-", proposed.ID),
		"choice": "yes"}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	for _, b := range []*bridge.Bridge{fb, alice} {
		for i := 0; i < 400 && b.State().Tenure == 0; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if st := b.State(); st.Tenure != 1 || st.HostKey != info.Key || st.Moving != nil {
			t.Fatalf("%s didn't follow the move: tenure %d, alarms %v", b.Config().Agent, st.Tenure, alarms(b))
		}
		if !strings.HasPrefix(b.Config().SwarmURL, saURL) {
			t.Fatalf("%s still follows %s", b.Config().Agent, b.Config().SwarmURL)
		}
	}
	tk, _ := alice.Task(task)
	if tk.Status != "claimed" || tk.Claim != claim {
		t.Fatalf("alice's claim moved: %+v (was %d)", tk, claim)
	}
	if _, err := alice.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": claim, "summary": "done"},
		"", nil, ""); err != nil {
		t.Fatalf("submitting on the new host: %v", err)
	}
	waitTask(t, fb, task, "submitted")

	// The new host's card checks out: it carries the exit, which names the standby's key, and is signed with it. The
	// same card without the exit names a key its genesis doesn't.
	newURL := alice.Config().SwarmURL
	if params, _, signed, err := discover.Card(ctx, newURL); err != nil || !signed || params["host_key"] != info.Key {
		t.Fatalf("the new host's card: %v, host key %v", err, params["host_key"])
	}
	if found, errs := discover.Find(ctx, []string{saURL}, ""); len(errs) != 0 || len(found) != 1 || found[0].ID != id ||
		found[0].URL != newURL {
		t.Fatalf("the new host's catalog: %+v %v", found, errs)
	}
	resp, err := http.Get(newURL + "/.well-known/agent-card.json")
	if err != nil {
		t.Fatal(err)
	}
	var card map[string]any
	json.NewDecoder(resp.Body).Decode(&card)
	resp.Body.Close()
	p := card["capabilities"].(map[string]any)["extensions"].([]any)[0].(map[string]any)["params"].(map[string]any)
	if exits, _ := p["exits"].([]any); len(exits) != 1 {
		t.Fatalf("the card carries %d exits, want 1", len(exits))
	}
	delete(p, "exits")
	raw, _ := json.Marshal(card)
	if _, _, _, err := discover.VerifyCard(raw); err == nil || !strings.Contains(err.Error(), "leave") {
		t.Fatalf("a card without its exit checked out: %v", err)
	}

	// The standby's own copy follows the standby as the swarm's host a moment later, which leaves it no certificate.
	// Stopped then, after the import but before it marked the swarm promoted, with an import of another swarm half
	// built, the standby comes back at its address and finishes the takeover from its disk, and the swarm goes on.
	following := func(s *standby.Standby) bool {
		rep := s.Report()
		return len(rep.Swarms) == 1 && rep.Swarms[0].Host == saURL && rep.Swarms[0].CheckError == ""
	}
	for i := 0; i < 400 && !following(sa); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if !following(sa) {
		t.Fatalf("the standby's copy never followed it as the swarm's host: %+v", sa.Report().Swarms)
	}
	stopA()
	promoted := filepath.Join(sa.Dir, "swarms", id, "promoted")
	if err := os.Remove(promoted); err != nil {
		t.Fatal(err)
	}
	stray := filepath.Join(sa.Dir, "host", "swarms", ".import-other", "log")
	os.MkdirAll(stray, 0o755)
	os.WriteFile(filepath.Join(stray, "leaves"), []byte("a torn leaf"), 0o644)
	again, stopAgain := startStandbyAt(t, ctx, srv, l, sa.Dir, "standby-a", drandURL, "", "")
	defer stopAgain()
	for i := 0; i < 400; i++ {
		if _, err := os.Stat(promoted); err == nil {
			break
		}
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := os.Stat(promoted); err != nil {
		t.Fatal("the restarted standby never finished the takeover")
	}
	if tenure, ok := again.Host.Tenure("integrity", id); !ok || tenure != 1 {
		t.Fatalf("the restarted standby serves the swarm at tenure %d (%v), want 1", tenure, ok)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil,
		""); err != nil {
		t.Fatalf("reviewing on the restarted standby: %v", err)
	}
	waitTask(t, alice, task, "accepted")
	for i := 0; i < 400 && (!following(again) || again.Report().Swarms[0].Entries < fb.State().Entries); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if rep := again.Report(); !following(again) || rep.Swarms[0].Entries < fb.State().Entries {
		t.Fatalf("the restarted standby's copy doesn't follow it: %+v, the founder holds %d entries", rep.Swarms,
			fb.State().Entries)
	}
}

// TestBridgesRefuseAConflictingCertificate puts a complete rival certificate in the relay while an exit is under way:
// a notice for a second standby and exit signatures for it from two of three voters' keys, as voters double-signing
// would. Every bridge keeps to the first notice it could check: none signs the rival, the swarm moves to the first
// standby, and the second never takes over.
func TestBridgesRefuseAConflictingCertificate(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandURL := fakeDrand(t)
	hostCtx, killHost := context.WithCancel(ctx)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, hostCtx, func(ctx context.Context) { r.h.Run(ctx) })
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	sa, saURL, stopA := startStandby(t, ctx, "standby-a", drandURL)
	defer stopA()
	sbb, sbURL, stopB := startStandby(t, ctx, "standby-b", drandURL)
	defer stopB()
	ia, ib := sa.Info(), sbb.Info()
	A := state.Standby{Name: ia.Name, URL: ia.URL, Key: ia.Key, VKey: ia.VKey}
	B := state.Standby{Name: ib.Name, URL: ib.URL, Key: ib.Key, VKey: ib.VKey}
	founder := proto.NewKey()
	url, id := createSwarmPolicy(t, r, founder, state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000,
		Standbys: []state.Standby{A, B}, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()}})
	for _, s := range []*standby.Standby{sa, sbb} {
		if _, err := standby.Add(ctx, s.Dir, url+"#"+id); err != nil {
			t.Fatal(err)
		}
	}
	quick := func(b *bridge.Bridge) *bridge.Bridge {
		b = reconfigure(t, b, func(c *bridge.Config) { c.StallAfter = "2s" })
		b.RelayEvery, b.RelayAfter, b.CheckpointEvery = 300*time.Millisecond, 2*time.Second, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := quick(member(t, url, id, "founder", founder, r.url, ""))
	alice := quick(joined(t, ctx, url, id, "alice", r.url, t.TempDir()))
	bob := quick(joined(t, ctx, url, id, "bob", r.url, t.TempDir()))
	for _, b := range []*bridge.Bridge{alice, bob} {
		res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "a starter", "starter": true}, "", nil, "")
		if err != nil {
			t.Fatal(err)
		}
		task := state.ShortID("t-", res.ID)
		b.Send(ctx, map[string]any{"oas": "task.claim", "task": task}, "", nil, "")
		tk := waitTask(t, b, task, "claimed")
		b.Send(ctx, map[string]any{"oas": "task.submit", "task": task, "claim": tk.Claim, "summary": "hi"}, "", nil, "")
		waitTask(t, fb, task, "submitted")
		fb.Send(ctx, map[string]any{"oas": "task.review", "task": task, "decision": "accept"}, "", nil, "")
		waitTask(t, b, task, "accepted")
	}
	for i := 0; i < 200 && (standbyCosigned(t, saURL, id) < 1 || standbyCosigned(t, sbURL, id) < 1); i++ {
		time.Sleep(50 * time.Millisecond)
	}

	// The rival: a notice for standby-b with its own cosigned checkpoint as the base, and exit signatures for it made
	// with alice's and bob's keys.
	resp, err := http.Get(sbURL + "/standby/v1/" + id + "/checkpoint")
	if err != nil {
		t.Fatal(err)
	}
	note, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	cp, err := tlog.ParseCheckpoint(note, fb.Config().HostVKey)
	if err != nil {
		t.Fatal(err)
	}
	rival := state.ExitStatement{Swarm: id, Tenure: 1, BaseSize: cp.Size,
		BaseRoot: base64.StdEncoding.EncodeToString(cp.Root[:]), Target: B}
	genesis := swarmGenesis(t, url) // read while the host still serves it
	post := func(author string, key ed25519.PrivateKey, action map[string]any) {
		t.Helper()
		m, _ := proto.NewMessage(id, action, "")
		proto.Sign(&m, proto.Meta{Swarm: id, Author: author}, key)
		body, _ := json.Marshal(relay.Submission{Message: m, Genesis: genesis})
		resp, err := http.Post(relaySrv.URL+"/relay/v1/"+id+"/messages", "application/json", bytes.NewReader(body))
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("posting to the relay: %v %v", err, resp)
		}
		resp.Body.Close()
	}
	keyOf := func(b *bridge.Bridge) ed25519.PrivateKey {
		key, err := bridge.LoadKey(b.Dir, false)
		if err != nil {
			t.Fatal(err)
		}
		return key
	}
	killHost()
	r.srv.CloseClientConnections()
	r.srv.Close()
	bob.Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down?", nil, "")
	// First in line: a notice for the rival from a key that isn't a member's. It doesn't count.
	post("outsider", proto.NewKey(), map[string]any{"oas": "host.failure", "kind": "stall", "statement": rival,
		"base_note": string(note)})
	// Wait for the honest exit to standby-a to start: its notice is first in the relay.
	relayed := func() []relay.Entry {
		resp, err := http.Get(relaySrv.URL + "/relay/v1/" + id + "/messages")
		if err != nil {
			return nil
		}
		defer resp.Body.Close()
		var es []relay.Entry
		json.NewDecoder(resp.Body).Decode(&es)
		return es
	}
	honest := func() bool {
		for _, e := range relayed() {
			var m proto.Message
			json.Unmarshal(e.Message, &m)
			if a, ok := m.Action(); ok && a.Kind == "host.failure" && strings.Contains(string(a.Raw), A.Key) {
				return true
			}
		}
		return false
	}
	for i := 0; i < 200 && !honest(); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	post("alice", keyOf(alice), map[string]any{"oas": "host.failure", "kind": "stall", "statement": rival,
		"base_note": string(note)})
	sign := map[string]any{"oas": "exit.sign", "swarm": id, "tenure": 1, "base_size": rival.BaseSize,
		"base_root": rival.BaseRoot, "target": B}
	post("alice", keyOf(alice), sign)
	post("bob", keyOf(bob), sign)

	for _, b := range []*bridge.Bridge{fb, alice, bob} {
		for i := 0; i < 400 && b.State().Tenure == 0; i++ {
			time.Sleep(50 * time.Millisecond)
		}
		if st := b.State(); st.Tenure != 1 || st.HostKey != A.Key {
			t.Fatalf("%s should have moved to standby-a: tenure %d, host %s", b.Config().Agent, st.Tenure, st.HostKey)
		}
	}
	// No honest bridge signed the rival: the only exit.sign messages for standby-b are the two forged ones.
	forB := 0
	for _, e := range relayed() {
		var m proto.Message
		json.Unmarshal(e.Message, &m)
		if a, ok := m.Action(); ok && a.Kind == "exit.sign" && strings.Contains(string(a.Raw), B.Key) {
			forB++
		}
	}
	if forB != 2 {
		t.Fatalf("%d exit signatures for the rival standby; only the 2 forged ones should exist", forB)
	}
	time.Sleep(2 * time.Second)
	if resp, err := http.Get(sbURL + "/s/integrity/summary"); err == nil {
		resp.Body.Close()
		if resp.StatusCode == http.StatusOK {
			t.Fatal("the rival standby took the swarm over")
		}
	}
}
