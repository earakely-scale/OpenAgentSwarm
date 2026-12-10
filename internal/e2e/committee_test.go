package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// committeeRig is a rules-5 swarm hosted by a committee of three standbys, made on a genesis host that hands it to
// the first epoch's leader at its first clock entry. The fake drand runs ten rounds a second, so an epoch of
// committeeEpoch rounds lasts committeeEpoch/10 seconds.
type committeeRig struct {
	url, id  string
	founder  []byte
	relay    *relay.Relay
	relayURL string
	genesis  *hostRig
	members  []*standby.Standby
	urls     []string
	stops    []context.CancelFunc
	drandURL string
	dirs     []string
	srvs     []*httptest.Server
	lazies   []*lazy
	// relayGone makes the relay answer every request with 503, as a relay lost for good does; relayWatch, if set, sees
	// every request first, and may set relayGone. relayRefusing makes it refuse every post with a 401 and serve reads
	// as before, as a relay whose proof checks went wrong does.
	relayGone     atomic.Bool
	relayRefusing atomic.Bool
	relayWatch    atomic.Pointer[func(*http.Request)]
}

// restart starts member i again, in its folder at its address, as an operator restarts a standby that stopped.
func (c *committeeRig) restart(t *testing.T, ctx context.Context, i int) {
	t.Helper()
	s, stop := startStandbyAt(t, ctx, c.srvs[i], c.lazies[i], c.dirs[i], c.members[i].Info().Name, c.drandURL, "", "")
	c.members[i], c.stops[i] = s, stop
	t.Cleanup(stop)
}

const committeeEpoch = 80

// startCommittee starts the rig, with a relay the policy names if withRelay.
func startCommittee(t *testing.T, ctx context.Context, withRelay bool) *committeeRig {
	t.Helper()
	return startCommitteeOf(t, ctx, withRelay, "member-a", "member-b", "member-c")
}

// startCommitteeOf starts the rig with a committee of the members named, in that order.
func startCommitteeOf(t *testing.T, ctx context.Context, withRelay bool, names ...string) *committeeRig {
	t.Helper()
	return startCommitteeWith(t, ctx, withRelay, nil, names...)
}

// startCommitteeWith is startCommitteeOf with tune, if not nil, setting the relay's limits before it serves.
func startCommitteeWith(t *testing.T, ctx context.Context, withRelay bool, tune func(*relay.Relay),
	names ...string) *committeeRig {
	t.Helper()
	return startCommitteePolicy(t, ctx, withRelay, tune, nil, names...)
}

// startCommitteePolicy is startCommitteeWith with policy, if not nil, changing the genesis's policy; it is given the
// rig's drand.
func startCommitteePolicy(t *testing.T, ctx context.Context, withRelay bool, tune func(*relay.Relay),
	policy func(p *state.Policy, drandURL string), names ...string) *committeeRig {
	t.Helper()
	return startCommitteeRules(t, ctx, 5, withRelay, tune, policy, names...)
}

// startCommitteeRules is startCommitteePolicy with a genesis on rules: a policy func that drops the committee makes a
// swarm the members name standbys of, which may vote one later.
func startCommitteeRules(t *testing.T, ctx context.Context, rules int, withRelay bool, tune func(*relay.Relay),
	policy func(p *state.Policy, drandURL string), names ...string) *committeeRig {
	t.Helper()
	c := &committeeRig{drandURL: fakeDrand(t)}
	var named *state.Relay
	if withRelay {
		rl, err := relay.Open(t.TempDir(), "relay-1", c.drandURL)
		if err != nil {
			t.Fatal(err)
		}
		if tune != nil {
			tune(rl)
		}
		h := rl.Handler()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if watch := c.relayWatch.Load(); watch != nil {
				(*watch)(r)
			}
			if c.relayGone.Load() {
				http.Error(w, "gone", http.StatusServiceUnavailable)
				return
			}
			if c.relayRefusing.Load() && r.Method == http.MethodPost {
				http.Error(w, refusedProof, http.StatusUnauthorized)
				return
			}
			h.ServeHTTP(w, r)
		}))
		t.Cleanup(srv.Close)
		c.relay, c.relayURL, named = rl, srv.URL, &state.Relay{Name: rl.Name(), URL: srv.URL, VKey: rl.VKey()}
	}
	c.genesis = startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: c.drandURL, AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { c.genesis.h.Run(ctx) })
	var sbs []state.Standby
	for _, name := range names {
		l := &lazy{h: http.NotFoundHandler()}
		srv := httptest.NewServer(l)
		t.Cleanup(srv.Close)
		dir := t.TempDir()
		s, stop := startStandbyAt(t, ctx, srv, l, dir, name, c.drandURL, "", "")
		url := srv.URL
		c.dirs, c.srvs, c.lazies = append(c.dirs, dir), append(c.srvs, srv), append(c.lazies, l)
		t.Cleanup(stop)
		info := s.Info()
		sbs = append(sbs, state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey})
		c.members, c.urls, c.stops = append(c.members, s), append(c.urls, url), append(c.stops, stop)
	}
	founder := proto.NewKey()
	c.founder = founder
	pol := state.Policy{Listed: true, Voting: "all", Standbys: sbs, Relay: named,
		Committee: &state.Committee{EpochRounds: committeeEpoch, HandoffRounds: 40}}
	if policy != nil {
		policy(&pol, c.drandURL)
	}
	c.url, c.id = createSwarmRules(t, c.genesis, founder, pol, rules)
	for _, s := range c.members {
		if _, err := standby.Add(ctx, s.Dir, c.url+"#"+c.id); err != nil {
			t.Fatal(err)
		}
	}
	return c
}

// founderMember is the founder's membership, reading drand as a member of a swarm on the public beacon does.
func (c *committeeRig) founderMember(t *testing.T) *bridge.Bridge {
	t.Helper()
	dir := t.TempDir()
	hk, vk := hostVKey(t, c.genesis.url)
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: c.url, SwarmID: c.id, Agent: "founder", HostKey: hk,
		HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir(), DrandURL: c.drandURL}); err != nil {
		t.Fatal(err)
	}
	writeKey(t, dir, c.founder)
	b, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// hostOf is the base URL of whoever serves the swarm a bridge follows.
func hostOf(b *bridge.Bridge) string {
	u := b.Config().SwarmURL
	return u[:strings.LastIndex(u, "/s/")]
}

// sendThrough sends action as b's member until the host logs it or the relay holds it, as during a handoff, when the
// next host logs it from there; again while the bridge waits on an earlier one.
func sendThrough(t *testing.T, ctx context.Context, b *bridge.Bridge, action map[string]any, text string) bridge.Result {
	t.Helper()
	var last error
	for i := 0; i < 400; i++ {
		res, err := b.Send(ctx, action, text, nil, "")
		if err == nil || strings.Contains(err.Error(), "on the relay as entry") {
			return res
		}
		last = err
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("%s couldn't send %v: %v", b.Config().Agent, action["oas"], last)
	return bridge.Result{}
}

// joinThrough joins agent through whichever host serves the swarm b follows, again while a handoff holds the log.
func joinThrough(t *testing.T, ctx context.Context, b *bridge.Bridge, id, agent string) *bridge.Bridge {
	t.Helper()
	key := proto.NewKey()
	m, _ := proto.NewMessage(id, map[string]any{"oas": "member.join", "harness": "none"}, "")
	if err := proto.Sign(&m, proto.Meta{Swarm: id, Author: agent, N: 1}, key); err != nil {
		t.Fatal(err)
	}
	var err error
	for i := 0; i < 400; i++ {
		if _, err = bridge.SendMessage(ctx, http.DefaultClient, b.Config().SwarmURL, m); err == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if err != nil {
		t.Fatalf("joining %s: %v", agent, err)
	}
	dir := t.TempDir()
	hk, vk := hostVKey(t, hostOf(b))
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: b.Config().SwarmURL, SwarmID: id, Agent: agent,
		HostKey: hk, HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir(),
		DrandURL: b.Config().DrandURL}); err != nil {
		t.Fatal(err)
	}
	writeKey(t, dir, key)
	nb, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return nb
}

// logged is an entry of a bridge's log: its index, kind, author and text.
type logged struct {
	index        int64
	kind, author string
	text         string
	target       string // a host.exit's
}

func loggedEntries(b *bridge.Bridge) []logged {
	var out []logged
	for i, e := range b.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		a, _ := m.Action()
		meta, _ := m.SwarmMeta()
		l := logged{index: int64(i), kind: a.Kind, author: meta.Author, text: m.Text()}
		if a.Kind == "host.exit" {
			var x struct {
				Target struct{ Name string } `json:"target"`
			}
			a.Decode(&x)
			l.target = x.Target.Name
		}
		out = append(out, l)
	}
	return out
}

// provable says whether b's member can prove its membership to the relay now: the swarm isn't frozen, b follows the
// host fb does, and a final checkpoint covers a tick of this tenure after b's join.
func provable(fb, b *bridge.Bridge) bool {
	if fb.State().Moving != nil || !strings.HasPrefix(b.Config().SwarmURL, hostOf(fb)) {
		return false
	}
	_, final := b.FinalCheckpoint()
	joined, exit := int64(-1), int64(-1)
	for _, l := range loggedEntries(b) {
		switch {
		case l.kind == "member.join" && l.author == b.Config().Agent:
			joined = l.index
		case l.kind == "host.exit":
			exit = l.index
		case l.kind == "clock.tick" && joined >= 0 && l.index > exit && l.index > joined && final > l.index:
			return true
		}
	}
	return false
}

// TestCommitteeRotates runs a swarm on a committee of three hosts through several epochs while two members work: each
// leader logs epoch.end once drand passes its term, the next takes the frozen log over without signatures, the
// members follow, and every message either member sent is in the log on every replica.
func TestCommitteeRotates(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, false)
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(member(t, c.url, c.id, "founder", c.founder, c.genesis.url, ""))
	waitFor(t, "the first leader to take the swarm over", func() bool { return fb.State().Tenure >= 1 })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))

	hosts := map[string]bool{}
	var leaders []string
	sent := 0
	deadline := time.Now().Add(150 * time.Second)
	for fb.State().Tenure < 5 && time.Now().Before(deadline) {
		for _, b := range []*bridge.Bridge{fb, alice} {
			sendThrough(t, ctx, b, map[string]any{"oas": "msg.post"}, fmt.Sprintf("%s's post %d", b.Config().Agent, sent))
			sent++
		}
		st := fb.State()
		if !hosts[st.HostKey] {
			hosts[st.HostKey] = true
		}
		if n := len(leaders); n == 0 || leaders[n-1] != hostOf(fb) {
			leaders = append(leaders, hostOf(fb))
		}
		time.Sleep(300 * time.Millisecond)
	}
	st := fb.State()
	if st.Tenure < 5 {
		t.Fatalf("the committee reached tenure %d in 150 s; alarms %v", st.Tenure, alarms(fb))
	}
	if len(hosts) < 3 {
		t.Fatalf("%d hosts led, want the three members and the genesis host; leaders %v", len(hosts), leaders)
	}
	if len(st.Policy.Standbys) != 3 {
		t.Fatalf("the committee lost members: %d standbys", len(st.Policy.Standbys))
	}
	waitFor(t, "every post on both replicas", func() bool {
		return fb.State().Messages == int64(sent) && alice.State().Messages == int64(sent)
	})
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") ||
				strings.Contains(a, "EXIT:") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	// Each member that led and handed on serves the swarm no more, once its copy follows the next host; the current
	// leader does.
	settled := func() string {
		for i, s := range c.members {
			serving := false
			for _, k := range s.Report().Swarms {
				serving = serving || k.Hosting
			}
			if want := strings.HasPrefix(fb.Config().SwarmURL, c.urls[i]); serving != want {
				return fmt.Sprintf("%s hosting %v, the swarm's host is %s", s.Info().Name, serving, hostOf(fb))
			}
		}
		return ""
	}
	for end := time.Now().Add(20 * time.Second); settled() != "" && time.Now().Before(end); {
		time.Sleep(200 * time.Millisecond)
	}
	if why := settled(); why != "" {
		t.Fatal(why)
	}
	t.Logf("tenure %d after %d posts; leaders %v", st.Tenure, sent, leaders)
}

// TestCommitteeSkipsAMemberThatIsDown stops the member whose epoch comes next. The leader ends its term and the log
// freezes for that member, which never claims it. handoff_rounds later every bridge finds the handoff stalled, posts
// an exit from the frozen log to the next member in rotation, and signs it; the relay decides it, the member takes
// the swarm over with the electorate's signatures, and the members follow and go on.
func TestCommitteeSkipsAMemberThatIsDown(t *testing.T) {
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
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")

	st := fb.State()
	end, _ := st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	down := -1
	for i, s := range c.members {
		if s.Info().Key == next.Key {
			down = i
		}
	}
	c.stops[down]()
	frozen := st.Tenure
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	if got := fb.State().Moving.Name; got != next.Name {
		t.Fatalf("the log froze for %s, not %s", got, next.Name)
	}
	until("a skip past "+next.Name, 120*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > frozen && st.Moving == nil && st.HostKey != next.Key &&
			alice.State().Tenure == st.Tenure
	})
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "after the skip")
	sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "the founder too")

	var exit struct {
		Tenure     int               `json:"tenure"`
		Target     state.Standby     `json:"target"`
		Signatures []json.RawMessage `json:"signatures"`
		Round      uint64            `json:"round"`
	}
	for _, e := range fb.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && a.Kind == "host.exit" {
			var x = exit
			if a.Decode(&x) == nil && x.Tenure == frozen+1 {
				exit = x
			}
		}
	}
	if exit.Target.Key == next.Key || len(exit.Signatures) < 2 || exit.Round == 0 {
		t.Fatalf("tenure %d's host.exit: to %s with %d signatures at round %d", frozen+1, exit.Target.Name,
			len(exit.Signatures), exit.Round)
	}
	t.Logf("%s was down at its turn; %s took tenure %d over with %d signatures at round %d", next.Name,
		exit.Target.Name, frozen+1, len(exit.Signatures), exit.Round)
}

// TestCommitteeOfTwoHandsTheLogBack has a committee of two members, and stops the one whose epoch comes next. The
// leader ends its term and the log freezes for a member that never answers, and no third member could take it: every
// bridge raises a STANDBY alarm naming the member that didn't take over, posts an exit from the frozen log back to the
// host it leaves, the one member that answers, and signs it. That host retires the frozen tenure and takes the next
// one over within handoff_rounds and the exit's round trip, and the alarm is resolved.
func TestCommitteeOfTwoHandsTheLogBack(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommitteeOf(t, ctx, true, "member-a", "member-b")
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
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	until("a tick alice can prove her membership with, to sign the exit", 60*time.Second, func() bool {
		return provable(fb, alice)
	})
	st := fb.State()
	end, _ := st.TermEnd()
	next := st.LeaderOf(st.EpochOf(end))
	for i, s := range c.members {
		if s.Info().Key == next.Key {
			c.stops[i]()
		}
	}
	host, frozen := st.HostKey, st.Tenure
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	froze := time.Now()
	// handoff_rounds is 40 rounds of the fake drand's tenth of a second: 4 s, then the exit's notice, signatures and
	// import, each a few of the bridges' 300 ms polls.
	until("the log handed back to the host it froze", 4*time.Second+30*time.Second, func() bool {
		now := fb.State()
		return now.Tenure > frozen && now.Moving == nil && now.HostKey == host && alice.State().Tenure == now.Tenure
	})
	took := time.Since(froze)
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "after the hand-back")
	for _, b := range []*bridge.Bridge{fb, alice} {
		raised := false
		for _, a := range alarms(b) {
			raised = raised || strings.Contains(a, "STANDBY "+next.Name+" hasn't taken the swarm over")
		}
		if !raised {
			t.Fatalf("%s raised no STANDBY alarm naming %s: %v", b.Config().Agent, next.Name, alarms(b))
		}
		until(b.Config().Agent+"'s alarm resolved once a host serves", 10*time.Second, func() bool {
			open, _ := b.Status()["open_alarms"].([]string)
			for _, a := range open {
				if strings.Contains(a, "hasn't taken the swarm over") {
					return false
				}
			}
			return true
		})
	}
	var exit struct {
		Tenure     int               `json:"tenure"`
		Target     state.Standby     `json:"target"`
		Signatures []json.RawMessage `json:"signatures"`
		Round      uint64            `json:"round"`
	}
	for _, e := range fb.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && a.Kind == "host.exit" {
			x := exit
			if a.Decode(&x) == nil && x.Tenure == frozen+1 {
				exit = x
			}
		}
	}
	if exit.Target.Key != host || len(exit.Signatures) < 2 || exit.Round == 0 {
		t.Fatalf("tenure %d's host.exit: to %s with %d signatures at round %d", frozen+1, exit.Target.Name,
			len(exit.Signatures), exit.Round)
	}
	t.Logf("%s was down at its turn; %s took tenure %d back %v after the log froze, with %d signatures", next.Name,
		exit.Target.Name, frozen+1, took.Round(100*time.Millisecond), len(exit.Signatures))
}

// TestCommitteeBlamesTheRelayForAHandoffItHoldsUp takes the swarm's only relay down before a term ends, as a soak's
// chaos did with the backup relay that had replaced a lost one. The incoming member can't post its host.move, and no
// bridge can read a notice: every bridge finds the handoff stalled, and its alarm names the relay, not the member,
// with no advice to drop it. Once the relay is back the handoff goes on, and no bridge ever named the member.
func TestCommitteeBlamesTheRelayForAHandoffItHoldsUp(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	fb := c.founderMember(t)
	fb.RelayEvery, fb.CheckpointEvery, fb.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	st := fb.State()
	end, _ := st.TermEnd()
	next, frozen := st.LeaderOf(st.EpochOf(end)), st.Tenure
	c.relayGone.Store(true)
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	var held string
	until("the handoff alarm", 30*time.Second, func() bool {
		for _, a := range openAlarms(fb) {
			if strings.Contains(a, "HANDOFF: the log froze for "+next.Name) {
				held = a
			}
		}
		return held != ""
	})
	if !strings.Contains(held, "relay "+c.relay.Name()+" hasn't answered this bridge") ||
		!strings.Contains(held, "the handoff waits on the relay, not on "+next.Name) || strings.Contains(held, "--remove") {
		t.Fatalf("the handoff alarm while the relay is down: %s", held)
	}
	if now := fb.State(); now.Tenure != frozen || now.Moving == nil {
		t.Fatalf("tenure %d moved on with the relay down", frozen)
	}
	c.relayGone.Store(false)
	until("the handoff to go on", 60*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > frozen && st.Moving == nil
	})
	until("the handoff alarm to resolve", 10*time.Second, func() bool {
		for _, a := range openAlarms(fb) {
			if strings.Contains(a, "HANDOFF") {
				return false
			}
		}
		return true
	})
	for _, a := range alarms(fb) {
		if strings.Contains(a, "STANDBY "+next.Name) {
			t.Fatalf("the bridge blamed %s for a handoff the relay held up: %s", next.Name, a)
		}
	}
	t.Logf("tenure %d waited on the relay; tenure %d is %s's; alarms %v", frozen+1, fb.State().Tenure,
		hostOf(fb), alarms(fb))
}

// refusedProof is what the rig's relay answers every post with while it refuses them, as a soak's backup relay did.
const refusedProof = "needs a membership proof: the proof is of the next tenure's log and doesn't show it extends the " +
	"base the tenure began with"

// TestCommitteeBlamesARelayThatRefusesPosts has the swarm's relay refuse every post from before a term ends, while it
// serves reads as before, as a backup relay with a bug in its proof checks did in two soaks: the incoming member's
// host.move is refused, and so are the messages this member sends meanwhile and its exit notice. Every bridge in the
// soaks named the incoming member, which was never down. The founder's bridge names the relay and its refusal instead,
// with no advice to drop the member; once the relay takes posts again the handoff goes on, and the bridge never named
// the member.
func TestCommitteeBlamesARelayThatRefusesPosts(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	fb := c.founderMember(t)
	fb.RelayEvery, fb.CheckpointEvery, fb.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
	goWait(t, ctx, func(ctx context.Context) { fb.Follow(ctx) })
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	st := fb.State()
	end, _ := st.TermEnd()
	next, frozen := st.LeaderOf(st.EpochOf(end)), st.Tenure
	c.relayRefusing.Store(true)
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	// The members' messages during the frozen log go to the relay, which refuses them, as the soaks' driver's did.
	for i := 0; i < 3; i++ {
		_, err := fb.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("while frozen %d", i), nil, "")
		if err == nil || !strings.Contains(err.Error(), "the relay didn't take it either: 401") {
			t.Fatalf("a message while the relay refuses posts: %v", err)
		}
	}
	var held string
	until("the handoff alarm", 30*time.Second, func() bool {
		for _, a := range openAlarms(fb) {
			if strings.Contains(a, "HANDOFF: the log froze for "+next.Name) {
				held = a
			}
		}
		return held != ""
	})
	if !strings.Contains(held, "relay "+c.relay.Name()+" answers this bridge but refuses its posts") ||
		!strings.Contains(held, refusedProof) || !strings.Contains(held, "the handoff waits on the relay, not on "+
		next.Name) || strings.Contains(held, "--remove") {
		t.Fatalf("the handoff alarm while the relay refuses posts: %s", held)
	}
	if now := fb.State(); now.Tenure != frozen || now.Moving == nil {
		t.Fatalf("tenure %d moved on with the relay refusing posts", frozen)
	}
	c.relayRefusing.Store(false)
	until("the handoff to go on", 60*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > frozen && st.Moving == nil
	})
	until("the handoff alarm to resolve", 10*time.Second, func() bool {
		for _, a := range openAlarms(fb) {
			if strings.Contains(a, "HANDOFF") {
				return false
			}
		}
		return true
	})
	for _, a := range alarms(fb) {
		if strings.Contains(a, "STANDBY "+next.Name) {
			t.Fatalf("the bridge blamed %s for a handoff the relay held up: %s", next.Name, a)
		}
	}
	t.Logf("tenure %d waited on the relay; tenure %d is %s's; alarms %v", frozen+1, fb.State().Tenure,
		hostOf(fb), alarms(fb))
}

// committeeHost is the index of the committee member hosting the swarm b follows, or -1.
func (c *committeeRig) committeeHost(b *bridge.Bridge) int {
	key := b.State().HostKey
	for i, s := range c.members {
		if s.Info().Key == key {
			return i
		}
	}
	return -1
}

// TestCommitteeMemberCatchesUpAfterSleeping stops a member's bridge, as a laptop sleeps, while the committee goes
// through three tenures or more, handoffs and an exit past a member that is down at its turn, so that the hosts it
// last followed have handed the swarm on and no longer serve it. Opened again in its folder, the bridge carries the
// tenures it missed, each checked against the relay's notices, follows the current host, and can post.
func TestCommitteeMemberCatchesUpAfterSleeping(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(ctx context.Context, b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(ctx, c.founderMember(t))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	bob := start(ctx, joinThrough(t, ctx, fb, c.id, "bob"))
	actx, sleep := context.WithCancel(ctx)
	alice := joinThrough(t, ctx, fb, c.id, "alice")
	alice.RelayEvery, alice.CheckpointEvery, alice.DrandEvery = 300*time.Millisecond, 300*time.Millisecond,
		500*time.Millisecond
	asleep := make(chan struct{})
	go func() { alice.Follow(actx); close(asleep) }()
	for _, b := range []*bridge.Bridge{alice, bob} {
		sendThrough(t, ctx, b, map[string]any{"oas": "msg.post"}, b.Config().Agent+" is here")
	}
	until("ticks bob and alice can prove membership with", 60*time.Second, func() bool {
		return provable(fb, bob) && provable(fb, alice) && fb.State().Moving == nil
	})
	slept := fb.State()
	sleep()
	<-asleep
	alice.Close()
	// The member whose epoch comes after the next is down at its turn, so one of the tenures alice misses begins
	// with an exit the founder and bob sign.
	end, _ := slept.TermEnd()
	down := -1
	for i, s := range c.members {
		if s.Info().Key == slept.LeaderOf(slept.EpochOf(end)+1).Key {
			down = i
		}
	}
	until("the next handoff", 60*time.Second, func() bool { return fb.State().Tenure > slept.Tenure })
	c.stops[down]()
	signed := false
	until("three tenures past alice, one of them begun by an exit", 180*time.Second, func() bool {
		for _, e := range fb.Entries(0, 1<<20) {
			var m proto.Message
			if json.Unmarshal(e.Raw, &m) != nil {
				continue
			}
			var x struct {
				Tenure     int               `json:"tenure"`
				Signatures []json.RawMessage `json:"signatures"`
			}
			if a, ok := m.Action(); ok && a.Kind == "host.exit" && a.Decode(&x) == nil && x.Tenure > slept.Tenure &&
				len(x.Signatures) > 0 {
				signed = true
			}
		}
		st := fb.State()
		return signed && st.Tenure >= slept.Tenure+3 && st.Moving == nil && bob.State().Tenure == st.Tenure
	})
	woke, err := bridge.Open(alice.Dir)
	if err != nil {
		t.Fatal(err)
	}
	alice = start(ctx, woke)
	until("alice following the current host", 120*time.Second, func() bool {
		st, at := fb.State(), alice.State()
		return at.Tenure == st.Tenure && at.HostKey == st.HostKey && at.Moving == nil &&
			strings.HasPrefix(alice.Config().SwarmURL, hostOf(fb))
	})
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is awake")
	until("alice's post on every replica", 60*time.Second, func() bool {
		for _, b := range []*bridge.Bridge{fb, bob, alice} {
			found := false
			for _, l := range loggedEntries(b) {
				found = found || l.text == "alice is awake"
			}
			if !found {
				return false
			}
		}
		return true
	})
	for _, b := range []*bridge.Bridge{fb, bob, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	t.Logf("alice slept from tenure %d to %d and caught up", slept.Tenure, fb.State().Tenure)
}

// TestCommitteeMemberInATenureItDoesntFollowFindsItsHost is the validation soak's second wedge. A member's replica took
// a tenure's host.exit from a copy, as fetchCarried takes it while the bridge checks a later notice, while the
// membership still pointed at the host before, which had retired once it handed the swarm on. The tenure's host was
// killed the moment it took over, and the relay was then lost for good, so no notice led the member on: it read the
// retired host's 404s for good, signed nothing, and the swarm stayed frozen. Here alice's replica is put in that state,
// in the current tenure with her membership pointed at the previous tenure's host, and the relay is gone; she follows
// the tenure's host on her own.
func TestCommitteeMemberInATenureItDoesntFollowFindsItsHost(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommittee(t, ctx, true)
	start := func(ctx context.Context, b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(ctx, c.founderMember(t))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	actx, stop := context.WithCancel(ctx)
	alice := joinThrough(t, ctx, fb, c.id, "alice")
	alice.RelayEvery, alice.CheckpointEvery, alice.DrandEvery = 300*time.Millisecond, 300*time.Millisecond,
		500*time.Millisecond
	stopped := make(chan struct{})
	go func() { alice.Follow(actx); close(stopped) }()
	following := func() bool {
		st, at := fb.State(), alice.State()
		return st.Moving == nil && at.Tenure == st.Tenure && alice.Config().HostKey == st.HostKey
	}
	until("alice following the host", 60*time.Second, following)
	before, tenure := alice.Config(), alice.State().Tenure
	until("the next handoff, alice with it", 60*time.Second, func() bool {
		return following() && alice.State().Tenure > tenure
	})
	stop()
	<-stopped
	alice.Close()
	c.relayGone.Store(true)
	cfg, err := bridge.ReadConfig(alice.Dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.SwarmURL, cfg.HostKey, cfg.HostVKey, cfg.WitnessVKey = before.SwarmURL, before.HostKey, before.HostVKey,
		before.WitnessVKey
	if err := bridge.WriteConfig(alice.Dir, cfg); err != nil {
		t.Fatal(err)
	}
	woke, err := bridge.Open(alice.Dir)
	if err != nil {
		t.Fatal(err)
	}
	alice = start(ctx, woke)
	if st := alice.State(); st.HostKey == alice.Config().HostKey {
		t.Fatalf("alice's replica is in tenure %d, the membership's host's", st.Tenure)
	}
	until("alice following her tenure's host", 60*time.Second, func() bool {
		at := alice.State()
		return alice.Config().HostKey == at.HostKey && at.Tenure >= tenure+1
	})
	for _, a := range alarms(alice) {
		if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") {
			t.Fatalf("alice raised %q", a)
		}
	}
}
