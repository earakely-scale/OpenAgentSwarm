package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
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

// Trace validation of the rules-5 host committee: behaviors of formal/committee/CommitteeTrace.tla, replayed on a
// genesis host, a relay, the committee's standbys and two members' bridges, with drand under the test's control. The
// model's environment steps are what the test does: Advance moves drand to the first round of the next epoch, Send has
// a member send a message, a member that is down (BadMode "down") is stopped before the trace starts, and a silent or
// late one is a standby with the faults build's Silent on, which a late one turns off once the members signed the exit
// that skips its tenure. Every other
// step (a tick, epoch.end, a witnessed checkpoint, a claim, a takeover, an exit) is the Go code's own, so the replay
// waits after each environment step for the Go components to show the state the model is in once it is quiet again,
// then holds there a moment to see they don't go past it. formal/committee/README.md has the mapping.

// controlledDrand is a fake drand whose latest round the test sets.
type controlledDrand struct {
	url   string
	round atomic.Uint64
}

func startControlledDrand(t *testing.T, round uint64) *controlledDrand {
	d := &controlledDrand{}
	d.round.Store(round)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		serveDrand(w, r, d.round.Load())
	}))
	t.Cleanup(srv.Close)
	d.url = srv.URL
	return d
}

const (
	traceEpoch   = 80
	traceHandoff = 40
)

// traceRig is a committee of n standbys that model member k (1..n) is the (k-1)th of, with drand's epoch e0 the
// model's epoch 0. e0 is a multiple of n, so the model's Leader(e) is the Go LeaderOf(e0+e).
type traceRig struct {
	n, e0   int
	drand   *controlledDrand
	relay   *relay.Relay
	relURL  string
	genesis *hostRig
	members []*standby.Standby
	urls    []string
	stops   []context.CancelFunc
	id, url string
	bridges []*bridge.Bridge
	down    map[int]bool

	sendMu  sync.Mutex
	sending map[string]bool // messages the replay has sent, or is sending

	// With OAS_TRACE_LAG set, bob is a member whose bridge stops once it follows the second tenure's host and starts
	// again after the behavior: it must catch up with the tenures it missed, which the model's members, acting as one,
	// never do.
	lag     *bridge.Bridge
	stopLag func()
	lagDir  string
}

func (r *traceRig) roundOf(epoch int) uint64 { return uint64((r.e0 + epoch) * traceEpoch) }

func (r *traceRig) epochOf(round uint64) int { return int(round/traceEpoch) - r.e0 }

// memberOf is the model's member for a standby key or URL, or 0.
func (r *traceRig) memberOf(keyOrURL string) int {
	for i, s := range r.members {
		info := s.Info()
		if info.Key == keyOrURL || strings.TrimSuffix(info.URL, "/") == strings.TrimSuffix(keyOrURL, "/") {
			return i + 1
		}
	}
	return 0
}

// startTraceRig runs the swarm to the state the model starts in: member 1 serving tenure 0 (the Go tenure 1, from
// the genesis host's epoch.end at epoch e0), witnessed, followed by both bridges, the members listed down stopped and
// those listed silent made silent winners.
func startTraceRig(t *testing.T, ctx context.Context, n int, down, silent []int) *traceRig {
	t.Helper()
	r := &traceRig{n: n, e0: 10 * n, down: map[int]bool{}, sending: map[string]bool{}}
	r.drand = startControlledDrand(t, r.roundOf(0)-traceHandoff)
	rl, err := relay.Open(t.TempDir(), "relay-1", r.drand.url)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(rl.Handler())
	t.Cleanup(srv.Close)
	r.relay, r.relURL = rl, srv.URL
	r.genesis = startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(),
		DrandURL: r.drand.url, AllowCreate: true, TickEvery: 100 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.genesis.h.Run(ctx) })
	var sbs []state.Standby
	for i := 0; i < n; i++ {
		s, url, stop := startStandby(t, ctx, fmt.Sprintf("member-%c", 'a'+i), r.drand.url)
		t.Cleanup(stop)
		info := s.Info()
		sbs = append(sbs, state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey})
		r.members, r.urls, r.stops = append(r.members, s), append(r.urls, url), append(r.stops, stop)
	}
	founder := proto.NewKey()
	r.url, r.id = createSwarmRules(t, r.genesis, founder, state.Policy{Listed: true, Voting: "all", Standbys: sbs,
		Relay:     &state.Relay{Name: rl.Name(), URL: srv.URL, VKey: rl.VKey()},
		Committee: &state.Committee{EpochRounds: traceEpoch, HandoffRounds: traceHandoff}}, 5)
	for _, s := range r.members {
		if _, err := standby.Add(ctx, s.Dir, r.url+"#"+r.id); err != nil {
			t.Fatal(err)
		}
	}
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 200*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	dir := t.TempDir()
	hk, vk := hostVKey(t, r.genesis.url)
	if err := bridge.WriteConfig(dir, bridge.Config{SwarmURL: r.url, SwarmID: r.id, Agent: "founder", HostKey: hk,
		HostVKey: vk, Harness: "none", Autonomy: "watch", Workspace: t.TempDir(), DrandURL: r.drand.url}); err != nil {
		t.Fatal(err)
	}
	writeKey(t, dir, founder)
	fb, err := bridge.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	fb = start(fb)
	r.bridges = []*bridge.Bridge{fb, start(joinThrough(t, ctx, fb, r.id, "alice"))}
	waitFor(t, "alice in both replicas", func() bool {
		return fb.State().Members["alice"] != nil && r.bridges[1].State().Members["alice"] != nil
	})
	if os.Getenv("OAS_TRACE_LAG") != "" {
		lag := joinThrough(t, ctx, fb, r.id, "bob")
		lctx, cancel := context.WithCancel(ctx)
		done := make(chan struct{})
		lag.RelayEvery, lag.CheckpointEvery, lag.DrandEvery = 200*time.Millisecond, 200*time.Millisecond,
			200*time.Millisecond
		go func() { defer close(done); lag.Follow(lctx) }()
		r.lag, r.lagDir = lag, lag.Dir
		r.stopLag = func() {
			cancel()
			<-done
			lag.Close()
		}
		t.Cleanup(func() {
			if r.stopLag != nil {
				r.stopLag()
			}
		})
		waitFor(t, "bob in the founder's replica", func() bool { return fb.State().Members["bob"] != nil })
	}
	r.drand.round.Store(r.roundOf(0))
	for _, k := range down {
		r.down[k] = true
	}
	want := traceObs{tenure: 0, host: 1, term: 0, follow: []follow{{1, 0}, {1, 0}}, serving: []int{1},
		notices: map[int]traceNotice{0: {"move", 1}}}
	if diff := r.await(want, 60*time.Second, nil); diff != "" {
		t.Fatalf("the swarm never reached the model's first state: %s", diff)
	}
	for _, k := range down {
		r.stops[k-1]()
	}
	for _, k := range silent {
		if !setSilent(r.members[k-1], true) {
			t.Skip("a silent member needs the faults build tag")
		}
	}
	return r
}

// traceNotice is the relay's first notice of a tenure: a host.move ("move") or a host.failure ("exit"), and its
// target.
type traceNotice struct {
	kind   string
	target int
}

// follow is the host a bridge follows: the model's member and tenure.
type follow struct{ member, tenure int }

// traceObs is what the replay compares: the model's st (tenure, host, term, frozen and ho), the host each bridge
// follows, the messages the log holds, the members serving the swarm, and the relay's first notice of each tenure. The
// clock isn't compared: a Go host ticks only with something to tick for, and the model's ticks are optional; but it
// must be before the term's end (the model's InTerm), as it always is in the model.
type traceObs struct {
	tenure, host, term, frozen, ho int
	pastTerm                       string // the clock's round and the term's end, if the clock is past it
	follow                         []follow
	logged                         []string
	serving                        []int
	notices                        map[int]traceNotice
}

func (o traceObs) String() string {
	var ns []string
	for t, n := range o.notices {
		ns = append(ns, fmt.Sprintf("%d:%s->%d", t, n.kind, n.target))
	}
	sort.Strings(ns)
	return fmt.Sprintf("tenure %d host %d term %d frozen %d ho %d; bridges follow %v; logged %v; serving %v; "+
		"first notices %v", o.tenure, o.host, o.term, o.frozen, o.ho, o.follow, o.logged, o.serving, ns)
}

// diff names how got differs from want, or "".
func (want traceObs) diff(got traceObs) string {
	var d []string
	if got.tenure != want.tenure || got.host != want.host || got.term != want.term {
		d = append(d, fmt.Sprintf("tenure/host/term %d/%d/%d, want %d/%d/%d", got.tenure, got.host, got.term,
			want.tenure, want.host, want.term))
	}
	if got.pastTerm != "" {
		d = append(d, "the clock is past the term's end: "+got.pastTerm)
	}
	if got.frozen != want.frozen || (want.frozen != 0 && got.ho != want.ho) {
		d = append(d, fmt.Sprintf("frozen for %d at epoch %d, want %d at %d", got.frozen, got.ho, want.frozen, want.ho))
	}
	if fmt.Sprint(got.follow) != fmt.Sprint(want.follow) {
		d = append(d, fmt.Sprintf("bridges follow %v, want %v", got.follow, want.follow))
	}
	if fmt.Sprint(got.logged) != fmt.Sprint(want.logged) {
		d = append(d, fmt.Sprintf("logged %v, want %v", got.logged, want.logged))
	}
	if fmt.Sprint(got.serving) != fmt.Sprint(want.serving) {
		d = append(d, fmt.Sprintf("serving %v, want %v", got.serving, want.serving))
	}
	for t, n := range want.notices {
		if g, ok := got.notices[t]; !ok || g != n {
			d = append(d, fmt.Sprintf("tenure %d's first notice %v, want %v", t, got.notices[t], n))
		}
	}
	for t, n := range got.notices {
		if _, ok := want.notices[t]; !ok {
			d = append(d, fmt.Sprintf("tenure %d has a notice, %v, the model has none", t, n))
		}
	}
	return strings.Join(d, "; ")
}

// observe reads the Go side: the founder's replica for the swarm's state and log, each bridge's host, each standby's
// report, and the relay.
func (r *traceRig) observe() traceObs {
	fb := r.bridges[0]
	st := fb.State()
	o := traceObs{tenure: st.Tenure - 1, host: r.memberOf(st.HostKey), term: r.epochOf(st.TermRound),
		notices: map[int]traceNotice{}}
	if end, ok := st.TermEnd(); ok && st.Round >= end {
		o.pastTerm = fmt.Sprintf("round %d, term ends at %d", st.Round, end)
	}
	if st.Moving != nil {
		o.frozen = r.memberOf(st.Moving.Key)
		if st.Handoff != nil {
			o.ho = r.epochOf(st.Handoff.Round)
		}
	}
	for _, b := range r.bridges {
		o.follow = append(o.follow, follow{r.memberOf(hostOf(b)), b.State().Tenure - 1})
	}
	for _, e := range fb.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil || e.Refused {
			continue
		}
		if a, _ := m.Action(); a.Kind == "msg.post" && strings.HasPrefix(m.Text(), "trace message ") {
			o.logged = append(o.logged, strings.TrimPrefix(m.Text(), "trace message "))
		}
	}
	sort.Strings(o.logged)
	for i, s := range r.members {
		if r.down[i+1] {
			continue
		}
		for _, k := range s.Report().Swarms {
			if k.Hosting && k.Swarm == r.id {
				o.serving = append(o.serving, i+1)
			}
		}
	}
	for _, n := range r.relayNotices() {
		if _, ok := o.notices[n.tenure]; !ok {
			o.notices[n.tenure] = n.traceNotice
		}
	}
	return o
}

type relayNotice struct {
	traceNotice
	tenure int
}

// relayNotices is the relay's host.move and host.failure posts for the swarm, in order, with the model's tenures.
func (r *traceRig) relayNotices() []relayNotice {
	resp, err := http.Get(fmt.Sprintf("%s/relay/v1/%s/messages?from=0", r.relURL, r.id))
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var entries []struct {
		Message proto.Message `json:"message"`
	}
	if json.NewDecoder(resp.Body).Decode(&entries) != nil {
		return nil
	}
	var out []relayNotice
	for _, e := range entries {
		a, _ := e.Message.Action()
		if a.Kind != "host.move" && a.Kind != "host.failure" {
			continue
		}
		var x struct {
			Statement state.ExitStatement `json:"statement"`
		}
		if a.Decode(&x) != nil {
			continue
		}
		kind := "exit"
		if a.Kind == "host.move" {
			kind = "move"
		}
		out = append(out, relayNotice{traceNotice{kind, r.memberOf(x.Statement.Target.Key)}, x.Statement.Tenure - 1})
	}
	return out
}

// await waits for the Go side to show want, then holds there a moment; it returns the difference it ends with, or "".
// It calls each, if not nil, before every look.
func (r *traceRig) await(want traceObs, limit time.Duration, each func()) string {
	var diff string
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if each != nil {
			each()
		}
		if diff = want.diff(r.observe()); diff == "" {
			break
		}
	}
	if diff != "" {
		return diff
	}
	time.Sleep(1500 * time.Millisecond)
	return want.diff(r.observe())
}

// send has a member send message name (the model's m): through its host, again until the log holds it. A frozen log
// refuses every message and its bridge relays none its replica refuses, so a message the model sends during a stalled
// handoff is sent again once a member takes the swarm over.
func (r *traceRig) send(t *testing.T, ctx context.Context, name string, i int) {
	r.sendMu.Lock()
	if r.sending[name] {
		r.sendMu.Unlock()
		return
	}
	r.sending[name] = true
	r.sendMu.Unlock()
	b := r.bridges[i%len(r.bridges)]
	goWait(t, ctx, func(ctx context.Context) {
		for ctx.Err() == nil {
			if _, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, "trace message "+name, nil, ""); err == nil ||
				strings.Contains(err.Error(), "on the relay as entry") {
				return
			}
			select {
			case <-ctx.Done():
			case <-time.After(100 * time.Millisecond):
			}
		}
	})
}

// expect is the Go state a quiet model state s stands for, with the first notice of each tenure the model's relay has
// held up to it.
func expectObs(s tlaState, firsts map[int]traceNotice) traceObs {
	st, wst := s.rec("st"), s.rec("wst")
	for _, n := range s.list("notices") {
		nr := tlaRecord(n.(map[string]any))
		if _, ok := firsts[nr.int("tenure")]; !ok && validNotice(nr) {
			firsts[nr.int("tenure")] = traceNotice{nr.str("kind"), nr.int("target")}
		}
	}
	o := traceObs{tenure: st.int("tenure"), host: st.int("host"), term: st.int("term"), frozen: st.int("frozen"),
		ho: st.int("ho"), notices: map[int]traceNotice{}}
	for t, n := range firsts {
		o.notices[t] = n
	}
	o.follow = []follow{{wst.int("host"), wst.int("tenure")}, {wst.int("host"), wst.int("tenure")}}
	o.logged = strs(s["inlog"])
	o.serving = []int{st.int("host")}
	return o
}

// validNotice is the model's Valid with every flag on and WrapHost "on".
func validNotice(n tlaRecord) bool {
	b := n.rec("base")
	if n.str("kind") == "move" {
		return b.int("frozen") == n.int("target") && n.int("tenure") == b.int("tenure")+1
	}
	if n.int("target") == b.int("host") && b.int("frozen") == 0 { // WrapHost hands a stalled handoff back
		return false
	}
	return n.int("tenure") == b.int("tenure")+1 || n.int("tenure") == b.int("tenure")+2 && n.int("target") != n.int("skips")
}

// replayCommittee drives the rig through one behavior: after each environment step, it waits for the Go side to show
// the state the model is quiet in next.
func replayCommittee(t *testing.T, tr tlaTrace, n int, down, silent, late []int) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startTraceRig(t, ctx, n, down, append(append([]int(nil), silent...), late...))
	firsts := map[int]traceNotice{0: {"move", 1}}
	msgs := map[string]int{}
	quietAt := func(i int) int { // the last state before the next environment step, or the trace's end
		for j := i + 1; j < len(tr.states); j++ {
			if a := tr.states[j].rec("step").str("a"); a == "Advance" || a == "Send" {
				return j - 1
			}
		}
		return len(tr.states) - 1
	}
	for i := 1; i < len(tr.states); i++ {
		s := tr.states[i]
		step := s.rec("step")
		switch step.str("a") {
		case "Advance":
			r.drand.round.Store(r.roundOf(s.int("now")))
		case "Send":
			m := step.str("m")
			if _, ok := msgs[m]; !ok {
				msgs[m] = len(msgs)
			}
			r.send(t, ctx, m, msgs[m])
		default:
			continue
		}
		q := quietAt(i)
		for j := i + 1; j <= q; j++ { // the notices the model posts on the way
			expectObs(tr.states[j], firsts)
		}
		want := expectObs(tr.states[q], firsts)
		// A late winner (BadMode "late") takes its tenure over once the members posted the exit that skips it: the
		// replay lets its standby do so once the members signed that exit, if the model's member does on the way. The
		// model's exit carries its signatures from its post, so the replay waits for them (formal/committee/README.md).
		waker, won, woke := 0, 0, false
		for j := i + 1; j <= q; j++ {
			if st := tr.states[j].rec("step"); st.str("a") == "Import" && slices.Contains(late, st.int("h")) {
				nr := tlaRecord(tr.states[j-1].list("notices")[st.int("i")-1].(map[string]any))
				if nr.str("kind") == "move" {
					waker, won = st.int("h"), nr.int("tenure")
				}
			}
		}
		wake := func() {
			if waker == 0 || woke {
				return
			}
			if c := r.bridges[0].ExitCertificate(); c != nil && c.Statement.Tenure-1 == won+1 {
				woke = setSilent(r.members[waker-1], false)
			}
		}
		diff := r.await(want, 45*time.Second, wake)
		if woke {
			setSilent(r.members[waker-1], true)
		}
		if diff == "" && r.stopLag != nil && want.tenure >= 1 {
			fb := r.bridges[0]
			waitFor(t, "bob following the founder's host", func() bool {
				return hostOf(r.lag) == hostOf(fb) && r.lag.State().Tenure == fb.State().Tenure
			})
			r.stopLag()
			r.stopLag = nil
		}
		if diff != "" {
			t.Fatalf("%s: after state %d (%s at epoch %d), at the model's quiet state %d:\n  %s\nwant %v\ngot  %v\n"+
				"founder's alarms %v", tr.name, i+1, step.str("a"), s.int("now"), q+1, diff, want, r.observe(),
				alarms(r.bridges[0]))
		}
		i = q
	}
	for _, b := range r.bridges {
		for _, a := range alarms(b) {
			if strings.Contains(a, "CENSORED") || strings.Contains(a, "FORK") || strings.Contains(a, "breaks the rules") {
				t.Errorf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
	if r.lagDir != "" {
		r.catchUpLag(t, ctx)
	}
}

// catchUpLag starts bob's bridge again, stopped since the behavior began, and waits for it to follow the host the
// founder follows, at the founder's tenure.
func (r *traceRig) catchUpLag(t *testing.T, ctx context.Context) {
	t.Helper()
	lag, err := bridge.Open(r.lagDir)
	if err != nil {
		t.Fatal(err)
	}
	from := lag.State().Tenure
	lag.RelayEvery, lag.CheckpointEvery, lag.DrandEvery = 200*time.Millisecond, 200*time.Millisecond,
		200*time.Millisecond
	t.Cleanup(func() { lag.Close() }) // after Follow returns: cleanups run last first
	goWait(t, ctx, func(ctx context.Context) { lag.Follow(ctx) })
	fb := r.bridges[0]
	for end := time.Now().Add(60 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if hostOf(lag) == hostOf(fb) && lag.State().Tenure == fb.State().Tenure && lag.EntryCount() >= fb.EntryCount() {
			return
		}
	}
	t.Errorf("bob, stopped at tenure %d through the behavior, is at tenure %d on %s (member %d) a minute after starting "+
		"again; the founder is at tenure %d on member %d; bob's alarms %v", from-1, lag.State().Tenure-1, hostOf(lag),
		r.memberOf(hostOf(lag)), fb.State().Tenure-1, r.memberOf(hostOf(fb)), alarms(lag))
}

// committeeTraceConfigs are the trace configs under formal/committee/trace, each with its committee and the members
// down, silent or late in it. A silent or late member needs the faults build tag.
var committeeTraceConfigs = []struct {
	cfg                string
	n                  int
	down, silent, late []int
}{
	{"honest2", 2, nil, nil, nil},
	{"down2", 2, []int{2}, nil, nil},
	{"silent2", 2, nil, []int{2}, nil},
	{"honest3", 3, nil, nil, nil},
	{"down3", 3, []int{2}, nil, nil},
	{"down3c", 3, []int{3}, nil, nil},
	{"silent3", 3, nil, []int{2}, nil},
	{"late3", 3, nil, nil, []int{2}},
	{"honest4", 4, nil, nil, nil},
	{"down4", 4, []int{3}, nil, nil},
	{"silent4", 4, nil, []int{3}, nil},
}

// TestCommitteeTraces replays the committee behaviors kept in testdata/traces/committee, one per file named
// <config>-<n>.trace: a quick sample of what OAS_TRACES generates afresh.
func TestCommitteeTraces(t *testing.T) {
	if raceEnabled || testing.Short() {
		t.Skip("minutes of replays; CI runs them without the race detector")
	}
	for _, c := range committeeTraceConfigs {
		files, _ := filepath.Glob(filepath.Join("testdata", "traces", "committee", c.cfg+"-*.trace"))
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			states, err := parseTrace(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			tr := tlaTrace{name: filepath.Base(f), states: states}
			c := c
			t.Run(tr.name, func(t *testing.T) {
				t.Parallel()
				replayCommittee(t, tr, c.n, c.down, c.silent, c.late)
			})
		}
	}
}

// TestCommitteeTracesTLC generates OAS_TRACES behaviors of each trace config with TLC (seeded by OAS_TRACE_SEED,
// default 1) and replays them. OAS_TRACE_CONFIGS names configs to run only those; OAS_TRACE_KEEP names a folder to
// write each behavior that diverged to, and OAS_TRACE_SAVE one to write every behavior to, as the sample's files.
func TestCommitteeTracesTLC(t *testing.T) {
	num, _ := strconv.Atoi(os.Getenv("OAS_TRACES"))
	if num <= 0 {
		t.Skip("set OAS_TRACES to the number of behaviors per config")
	}
	seed, _ := strconv.ParseInt(os.Getenv("OAS_TRACE_SEED"), 10, 64)
	if seed == 0 {
		seed = 1
	}
	only := os.Getenv("OAS_TRACE_CONFIGS")
	keep, save := os.Getenv("OAS_TRACE_KEEP"), os.Getenv("OAS_TRACE_SAVE")
	for _, c := range committeeTraceConfigs {
		if only != "" && !strings.Contains(" "+only+" ", " "+c.cfg+" ") {
			continue
		}
		c := c
		t.Run(c.cfg, func(t *testing.T) {
			traces := tlcTraces(t, filepath.Join("..", "..", "formal", "committee"), "CommitteeTrace.tla",
				filepath.Join("trace", c.cfg+".cfg"), num, 120, seed)
			t.Logf("%d behaviors of %s", len(traces), c.cfg)
			if save != "" {
				os.MkdirAll(save, 0o755)
				for _, tr := range traces {
					os.WriteFile(filepath.Join(save, c.cfg+"-"+tr.name+".trace"), []byte(formatTrace(tr)), 0o644)
				}
			}
			for _, tr := range traces {
				tr := tr
				t.Run(tr.name, func(t *testing.T) {
					t.Parallel()
					defer func() {
						if t.Failed() && keep != "" {
							os.MkdirAll(keep, 0o755)
							os.WriteFile(filepath.Join(keep, c.cfg+"-"+tr.name+".trace"), []byte(formatTrace(tr)), 0o644)
						}
					}()
					replayCommittee(t, tr, c.n, c.down, c.silent, c.late)
				})
			}
		})
	}
}

// formatTrace writes a behavior back as a trace module parseTrace reads.
func formatTrace(tr tlaTrace) string {
	var b strings.Builder
	b.WriteString("---- MODULE trace ----\n")
	for i, s := range tr.states {
		fmt.Fprintf(&b, "STATE_%d ==\n", i+1)
		names := make([]string, 0, len(s))
		for k := range s {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, k := range names {
			fmt.Fprintf(&b, "/\\ %s = %s\n", k, formatValue(s[k]))
		}
		b.WriteString("\n")
	}
	b.WriteString("====\n")
	return b.String()
}

func formatValue(v any) string {
	switch x := v.(type) {
	case string:
		return strconv.Quote(x)
	case bool:
		if x {
			return "TRUE"
		}
		return "FALSE"
	case int64:
		return fmt.Sprint(x)
	case map[string]any:
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var parts []string
		for _, k := range keys {
			parts = append(parts, k+" |-> "+formatValue(x[k]))
		}
		return "[" + strings.Join(parts, ", ") + "]"
	case []any:
		var parts []string
		for _, e := range x {
			parts = append(parts, formatValue(e))
		}
		return "<<" + strings.Join(parts, ", ") + ">>"
	}
	return fmt.Sprint(v)
}
