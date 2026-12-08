package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestContestTurnsALazyGrantIntoAVote runs rules 4's objection through a bridge's socket API, as the CLI and the MCP
// server do: a role is created by vote, a grant of it applies provisionally once its objection window passes, the
// founder's objection undoes it and makes it a majority vote, and that vote passing grants the role again.
func TestContestTurnsALazyGrantIntoAVote(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Beacon: testBeacon(),
		Windows: map[string]state.Window{"role.create": {Min: 1, Max: 6000}, "role.grant": {Min: 1, Max: 6000},
			"objected": {Min: 1, Max: 6000}}}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	client := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && !client.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	for i := 0; i < 100 && fb.State().Members["bob"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	propose := func(typ, value string) string {
		t.Helper()
		var out struct {
			Proposal string `json:"proposal"`
		}
		if err := client.Call(ctx, "/propose", map[string]any{"type": typ, "value": value,
			"rationale": "bob reviews carefully"}, &out); err != nil {
			t.Fatal(err)
		}
		return out.Proposal
	}
	view := func(pid string) map[string]any {
		t.Helper()
		var ps []map[string]any
		if err := client.Call(ctx, "/proposals", nil, &ps); err != nil {
			t.Fatal(err)
		}
		for _, p := range ps {
			if p["id"] == pid {
				return p
			}
		}
		return nil
	}
	waitStatus := func(pid, status, rule string) map[string]any {
		t.Helper()
		var p map[string]any
		for i := 0; i < 400; i++ {
			if p = view(pid); p != nil && p["status"] == status && p["rule"] == rule {
				return p
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s never became %s (%s): %v", pid, status, rule, p)
		return nil
	}
	holds := func() bool {
		role := fb.State().Roles["reviewer"]
		return role != nil && slices.ContainsFunc(role.Holders, func(h state.RoleHolder) bool { return h.Member == "bob" })
	}

	role := propose("role.create", `{"name":"reviewer","description":"reviews submissions","permissions":["review"]}`)
	waitStatus(role, "open", "majority")
	if err := client.Call(ctx, "/vote", map[string]any{"proposal": role, "choice": "yes", "reason": "we need one",
		"person": true}, nil); err != nil {
		t.Fatal(err)
	}
	waitStatus(role, "applied", "majority")

	grant := propose("role.grant", `{"role":"reviewer","member":"bob"}`)
	p := waitStatus(grant, "provisional", "lazy")
	if p["can_contest"] != true || !holds() {
		t.Fatalf("a provisional grant: holds %v, view %v", holds(), p)
	}
	if err := client.Call(ctx, "/vote", map[string]any{"proposal": grant, "choice": "no", "reason": "no"},
		nil); err == nil {
		t.Fatal("a lazy grant took a vote")
	}
	if err := client.Call(ctx, "/contest", map[string]any{"proposal": grant,
		"reason": "bob hasn't reviewed anything yet"}, nil); err != nil {
		t.Fatal(err)
	}
	p = waitStatus(grant, "open", "majority")
	if objections, _ := p["objections"].([]any); len(objections) != 1 || objections[0] != "founder" || holds() ||
		p["can_contest"] == true || p["can_vote"] != true {
		t.Fatalf("after the objection: holds %v, view %v", holds(), p)
	}
	if err := client.Call(ctx, "/contest", map[string]any{"proposal": grant, "reason": "again"}, nil); err == nil {
		t.Fatal("a grant already put to a vote took a second objection")
	}
	if err := client.Call(ctx, "/vote", map[string]any{"proposal": grant, "choice": "yes",
		"reason": "bob showed his reviews in the thread"}, nil); err != nil {
		t.Fatal(err)
	}
	waitStatus(grant, "applied", "majority")
	if !holds() {
		t.Fatal("the grant passed its vote, but bob doesn't hold the role")
	}
}

// TestReconfirmAConflictedProposal re-confirms a rules-4 proposal through a bridge's socket API: of two charter
// changes open at once, the first to pass moves the charter, so the second ends conflicted; the view offers a
// re-confirm, which /propose opens from the proposal's id alone, and its vote applies the change.
func TestReconfirmAConflictedProposal(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Beacon: testBeacon(),
		Windows: map[string]state.Window{"charter.set": {Min: 1, Max: 6000}}}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	client := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && (!client.Alive(ctx) || fb.State().RulesIn() < 4); i++ {
		time.Sleep(50 * time.Millisecond) // /propose checks the type against the replica, which needs the genesis
	}
	propose := func(body map[string]any) string {
		t.Helper()
		var out struct {
			Proposal string `json:"proposal"`
		}
		if err := client.Call(ctx, "/propose", body, &out); err != nil {
			t.Fatal(err)
		}
		return out.Proposal
	}
	waitFor := func(pid string, ok func(map[string]any) bool) map[string]any {
		t.Helper()
		var p map[string]any
		for i := 0; i < 400; i++ {
			var ps []map[string]any
			if err := client.Call(ctx, "/proposals", nil, &ps); err != nil {
				t.Fatal(err)
			}
			for _, q := range ps {
				if q["id"] == pid {
					p = q
				}
			}
			if p != nil && ok(p) {
				return p
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("%s never got there: %v", pid, p)
		return nil
	}
	status := func(s string) func(map[string]any) bool {
		return func(p map[string]any) bool { return p["status"] == s }
	}
	vote := func(pid string) {
		t.Helper()
		if err := client.Call(ctx, "/vote", map[string]any{"proposal": pid, "choice": "yes", "reason": "yes",
			"person": true}, nil); err != nil {
			t.Fatal(err)
		}
	}

	first := propose(map[string]any{"type": "charter.set", "value": `{"description":"Tide pools"}`,
		"rationale": "say what we do"})
	second := propose(map[string]any{"type": "charter.set", "value": `{"description":"Tide pools, mapped"}`,
		"rationale": "say it better"})
	waitFor(second, status("open"))
	vote(first)
	waitFor(first, status("applied"))
	vote(second)
	p := waitFor(second, status("conflicted"))
	if p["can_reconfirm"] != true || p["reconfirm_until_round"] == nil {
		t.Fatalf("a conflicted proposal should offer a re-confirm: %v", p)
	}
	again := propose(map[string]any{"reconfirms": second, "rationale": "the newer wording still holds"})
	p = waitFor(again, status("open"))
	if p["reconfirms"] != second || p["type"] != "charter.set" || p["value"] != `{"description":"Tide pools, mapped"}` {
		t.Fatalf("the re-confirm: %v", p)
	}
	vote(again)
	waitFor(again, status("applied"))
	if d := fb.State().Description; d != "Tide pools, mapped" {
		t.Fatalf("after the re-confirm the charter says %q", d)
	}
	if p := waitFor(second, status("conflicted")); p["can_reconfirm"] == true || p["reconfirmed_by"] != again {
		t.Fatalf("a re-confirmed proposal still offers one: %v", p)
	}
}

// TestALazyGrantBecomesFinalInAQuietSwarm checks that the host keeps ticking while a rules-4 change is provisional,
// so a lazy grant nobody objects to becomes final at the end of its window though nothing else is logged.
func TestALazyGrantBecomesFinalInAQuietSwarm(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Beacon: testBeacon(),
		Windows: map[string]state.Window{"role.create": {Min: 1, Max: 6000}, "role.grant": {Min: 1, Max: 40}}}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	client := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && (!client.Alive(ctx) || fb.State().Members["bob"] == nil); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	propose := func(typ, value string) string {
		t.Helper()
		var out struct {
			Proposal string `json:"proposal"`
		}
		if err := client.Call(ctx, "/propose", map[string]any{"type": typ, "value": value,
			"rationale": "bob reviews carefully"}, &out); err != nil {
			t.Fatal(err)
		}
		return out.Proposal
	}
	status := func(pid string) string {
		if p := fb.State().Proposals[pid]; p != nil {
			return p.Status
		}
		return ""
	}
	role := propose("role.create", `{"name":"reviewer","description":"reviews submissions","permissions":["review"]}`)
	for i := 0; i < 200 && status(role) != "open"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if err := client.Call(ctx, "/vote", map[string]any{"proposal": role, "choice": "yes", "reason": "we need one",
		"person": true}, nil); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 400 && status(role) != "applied"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	grant := propose("role.grant", `{"role":"reviewer","member":"bob"}`)
	for i := 0; i < 400 && status(grant) != "applied"; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if got := status(grant); got != "applied" {
		t.Fatalf("the lazy grant is %q at round %d, past its window", got, fb.State().Round)
	}
}

// TestAHostTicksAtADeadline checks that a host ticks when a claim's lease runs out, not only at its interval: with an
// hour between interval ticks and nothing else logged, the claim still lapses at its round, as drand moves at its
// real pace.
func TestAHostTicksAtADeadline(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	start := time.Now()
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDrand(w, r, 1000+uint64(time.Since(start)/(proto.DrandPeriod*time.Second)))
	}))
	defer drandSrv.Close()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandSrv.URL,
		AllowCreate: true, TickEvery: time.Hour})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Voting: "all", Lease: 2}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "lapse", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	tid := state.ShortID("t-", res.ID)
	for i := 0; i < 100 && bob.State().Tasks[tid] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := bob.Send(ctx, map[string]any{"oas": "task.claim", "task": tid}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	until := time.Now().Add(20 * time.Second)
	for time.Now().Before(until) {
		if tk := fb.State().Tasks[tid]; tk != nil && tk.Status == "open" && tk.Claimant == "" {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("the claim never lapsed: %+v at round %d", fb.State().Tasks[tid], fb.State().Round)
}

// TestAStalledBeaconDoesntRepeatTicks checks that a host whose drand stops at a round logs no tick at that round
// again and again while a deadline waits for a later one: the deadline's tick waits for its round to be published,
// as the interval's tick does for its interval.
func TestAStalledBeaconDoesntRepeatTicks(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDrand(w, r, 1000)
	}))
	defer drandSrv.Close()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandSrv.URL,
		AllowCreate: true, TickEvery: time.Hour})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Voting: "all", Lease: 1}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "lapse", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	tid := state.ShortID("t-", res.ID)
	for i := 0; i < 100 && bob.State().Tasks[tid] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	claim, err := bob.Send(ctx, map[string]any{"oas": "task.claim", "task": tid}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100 && fb.State().Entries <= claim.Index; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	ticks := fb.State().HostN
	time.Sleep(14 * time.Second)
	if st := fb.State(); st.HostN != ticks {
		t.Fatalf("drand stalled at round 1000 and the host logged %d more ticks at round %d", st.HostN-ticks, st.Round)
	}
}

// TestAnUnreachableBeaconDoesntSpinTheHost checks that a host whose drand reads fail while a deadline is due retries at
// its interval's pace, not at every wake: a host of many swarms must not hammer a beacon that is down.
func TestAnUnreachableBeaconDoesntSpinTheHost(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var down atomic.Bool
	var failed atomic.Int64
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			failed.Add(1)
			http.Error(w, "down", http.StatusServiceUnavailable)
			return
		}
		serveDrand(w, r, 1000)
	}))
	defer drandSrv.Close()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandSrv.URL,
		AllowCreate: true, TickEvery: 5 * time.Second})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Voting: "all", Lease: 1}, 4)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "lapse", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	tid := state.ShortID("t-", res.ID)
	for i := 0; i < 100 && bob.State().Tasks[tid] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if _, err := bob.Send(ctx, map[string]any{"oas": "task.claim", "task": tid}, "", nil, ""); err != nil {
		t.Fatal(err)
	}
	down.Store(true)
	time.Sleep(15 * time.Second)
	if n := failed.Load(); n > 6 {
		t.Fatalf("with drand down the host read it %d times in 15 s; its interval is 5 s", n)
	}
}

// TestARefusedTickDoesntSpinTheHost checks that a host whose ticks the rules refuse (its drand isn't the beacon the
// swarm pins) while a deadline is due tries again at its interval, not at every wake: each try costs a pairing and a
// log line, and a deadline it can't meet would have it try four times a second.
func TestARefusedTickDoesntSpinTheHost(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var reads atomic.Int64
	drandSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reads.Add(1)
		serveDrand(w, r, 1000)
	}))
	defer drandSrv.Close()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandSrv.URL,
		AllowCreate: true, TickEvery: 5 * time.Second})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	g := state.Genesis{Kind: "swarm.genesis", Name: "quicknet", Goal: "Tick on quicknet", Join: state.Join{Mode: "open"},
		HostKey: r.h.HostKey(), Policy: state.Policy{Listed: true, Voting: "all", Lease: 1}, Rules: 4}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]any{"message": m})
	resp, err := http.Post(r.url+"/api/swarms", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var out struct{ Swarm, URL string }
	json.NewDecoder(resp.Body).Decode(&out)
	resp.Body.Close()
	fb := member(t, out.URL, out.Swarm, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	res, err := fb.Send(ctx, map[string]any{"oas": "task.create", "title": "lapse", "starter": true}, "", nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fb.Send(ctx, map[string]any{"oas": "task.claim", "task": state.ShortID("t-", res.ID)}, "", nil,
		""); err != nil {
		t.Fatal(err)
	}
	before := reads.Load()
	time.Sleep(10 * time.Second)
	if n := reads.Load() - before; n > 5 {
		t.Fatalf("with every tick refused the host read drand %d times in 10 s; its interval is 5 s", n)
	}
	if st := fb.State(); st.HostN != 0 {
		t.Fatalf("the host logged %d ticks the swarm's beacon doesn't verify", st.HostN)
	}
}
