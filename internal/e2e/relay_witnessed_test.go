package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/witness"
)

// witnessRig is a set of c2sp.org/tlog-witness witnesses, each behind switches: down refuses every request,
// mailboxDown only the relay's requests to cosign a swarm's mailbox, as for a relay cut off from them, and logsDown
// every other request to cosign, the hosts', as for hosts cut off from them.
type witnessRig struct {
	urls, vkeys []string
	down        []*atomic.Bool
	mailboxDown []*atomic.Bool
	logsDown    []*atomic.Bool
	ws          []*witness.Witness
	keys        []ed25519.PrivateKey
}

func startWitnessRig(t *testing.T, n int) *witnessRig {
	t.Helper()
	wr := &witnessRig{}
	for i := 0; i < n; i++ {
		key := proto.NewKey()
		w, err := witness.New(t.TempDir(), fmt.Sprintf("witness.example/w%d", i), key)
		if err != nil {
			t.Fatal(err)
		}
		wr.keys = append(wr.keys, key)
		down, mailboxDown, logsDown := &atomic.Bool{}, &atomic.Bool{}, &atomic.Bool{}
		h := w.Handler()
		srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
			if down.Load() {
				http.Error(rw, "down", http.StatusServiceUnavailable)
				return
			}
			if (mailboxDown.Load() || logsDown.Load()) && req.Method == http.MethodPost {
				body, _ := io.ReadAll(req.Body)
				if mailbox := bytes.Contains(body, []byte(relay.MailboxInfix)); mailbox && mailboxDown.Load() ||
					!mailbox && logsDown.Load() {
					http.Error(rw, "down", http.StatusServiceUnavailable)
					return
				}
				req.Body = io.NopCloser(bytes.NewReader(body))
			}
			h.ServeHTTP(rw, req)
		}))
		t.Cleanup(srv.Close)
		wr.urls, wr.vkeys = append(wr.urls, srv.URL), append(wr.vkeys, w.VKey())
		wr.down, wr.mailboxDown, wr.logsDown = append(wr.down, down), append(wr.mailboxDown, mailboxDown),
			append(wr.logsDown, logsDown)
		wr.ws = append(wr.ws, w)
	}
	return wr
}

// policy names the witnesses, with quorum.
func (wr *witnessRig) policy(p *state.Policy, quorum int) {
	for i := range wr.urls {
		p.Witnesses = append(p.Witnesses, state.Witness{Name: fmt.Sprintf("witness.example/w%d", i), URL: wr.urls[i],
			VKey: wr.vkeys[i]})
	}
	p.WitnessQuorum = quorum
}

// startWitnessedCommittee is startCommittee with the witnesses cosigning the swarm's logs and its relay's mailbox, by
// quorum: they learn the logs from the genesis host's, the standbys' and the relay's lists.
func startWitnessedCommittee(t *testing.T, ctx context.Context, wr *witnessRig, quorum int) *committeeRig {
	t.Helper()
	return startWitnessedCommitteeWith(t, ctx, wr, quorum, nil)
}

// startWitnessedCommitteeWith is startWitnessedCommittee with more, if not nil, changing the genesis's policy too; the
// witnesses also learn the logs of the relays it names.
func startWitnessedCommitteeWith(t *testing.T, ctx context.Context, wr *witnessRig, quorum int,
	more func(p *state.Policy, drandURL string)) *committeeRig {
	t.Helper()
	var named []string
	c := startCommitteePolicy(t, ctx, true, nil, func(p *state.Policy, drandURL string) {
		wr.policy(p, quorum)
		if more != nil {
			more(p, drandURL)
		}
		for _, r := range []*state.Relay{p.NextRelay, p.BackupRelay} {
			if r != nil {
				named = append(named, r.URL+"/witness/logs")
			}
		}
	}, "member-a", "member-b", "member-c")
	lists := append([]string{c.genesis.url + "/witness/logs", c.relayURL + "/witness/logs"}, named...)
	for _, u := range c.urls {
		lists = append(lists, u+"/witness/logs")
	}
	for _, w := range wr.ws {
		for _, l := range lists {
			w.AddLogList(ctx, l)
		}
	}
	return c
}

// committeeExits are the host.exit entries a bridge's log holds, by tenure.
type committeeExit struct {
	Tenure     int                        `json:"tenure"`
	BaseSize   int64                      `json:"base_size"`
	Target     struct{ Name, Key string } `json:"target"`
	Signatures []json.RawMessage          `json:"signatures"`
}

func committeeExits(b *bridge.Bridge) map[int]committeeExit {
	out := map[int]committeeExit{}
	for _, e := range b.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		var x committeeExit
		if a, ok := m.Action(); ok && a.Kind == "host.exit" && a.Decode(&x) == nil {
			out[x.Tenure] = x
		}
	}
	return out
}

// TestCommitteeWaitsOutAWitnessOutage cuts the relay off from the swarm's witnesses across a handoff: the incoming
// member's host.move reaches the relay, which can't have its mailbox cosigned, so no party acts on it. The handoff
// waits; the members find it stalled and post exits, which wait too. Once the witnesses cosign the mailbox again, its
// first notice of the tenure is still the incoming member's move, no exit posted during the outage takes that tenure,
// and the swarm moves on with every member on one host. A witness outage delays a handoff; it never splits one. The
// outage outlasts the incoming member's term, so it takes over and hands on at once; a bridge used to find it failed on
// a drand round read before the takeover and post an exit that skipped its tenure.
func TestCommitteeWaitsOutAWitnessOutage(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wr := startWitnessRig(t, 3)
	c := startWitnessedCommittee(t, ctx, wr, 2)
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
	until("the first leader", 90*time.Second, func() bool { st := fb.State(); return st.Tenure >= 1 && st.Moving == nil })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	until("a tick alice can prove her membership with", 60*time.Second, func() bool { return provable(fb, alice) })

	// Two of the three witnesses stop cosigning the relay's mailbox, short of the quorum of two, before the term ends.
	st := fb.State()
	end, _ := st.TermEnd()
	in := st.LeaderOf(st.EpochOf(end))
	frozen := st.Tenure
	wr.mailboxDown[0].Store(true)
	wr.mailboxDown[1].Store(true)
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	moved := func() bool {
		entries, _ := c.relay.Entries(c.id, 0, 1<<16)
		for _, e := range entries {
			if strings.Contains(string(e.Message), `"host.move"`) && strings.Contains(string(e.Message), in.Key) {
				return true
			}
		}
		return false
	}
	until(in.Name+"'s host.move on the relay", 60*time.Second, moved)
	// Three handoff periods with the mailbox unwitnessed: nobody acts on the move, or on any exit posted meanwhile.
	handoff := 40 * 100 * time.Millisecond // the rig's handoff_rounds at ten rounds a second
	for wait := time.Now().Add(3 * handoff); time.Now().Before(wait); time.Sleep(200 * time.Millisecond) {
		for _, b := range []*bridge.Bridge{fb, alice} {
			if now := b.State(); now.Tenure != frozen || now.Moving == nil {
				t.Fatalf("%s moved on to tenure %d while the relay's mailbox was unwitnessed", b.Config().Agent,
					now.Tenure)
			}
		}
	}
	for _, s := range c.members {
		if n, ok := s.Host.Tenure(c.handle(), c.id); ok && n > int64(frozen) {
			t.Fatalf("%s took tenure %d over while the relay's mailbox was unwitnessed", s.Info().Name, n)
		}
	}
	wr.mailboxDown[0].Store(false)
	wr.mailboxDown[1].Store(false)
	// Once the witnesses are back, the swarm moves on with every member on one host. Which notice decides each tenure
	// is the witnessed mailbox's first: the incoming member's move for the tenure frozen for it, posted before the
	// exits the members posted while it waited. A tenure whose term ran out during the outage may be skipped by a
	// later exit, as a late winner's is; what the outage can't do is split a tenure or have an exit posted during it
	// take the frozen tenure from the incoming member.
	until("the swarm to move on past tenure "+strconv.Itoa(frozen), 120*time.Second, func() bool {
		a, b := fb.State(), alice.State()
		return a.Tenure > frozen && a.Moving == nil && b.Tenure == a.Tenure && b.Moving == nil && b.HostKey == a.HostKey
	})
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "after the outage")
	fx, ax := committeeExits(fb), committeeExits(alice)
	for tenure, x := range fx {
		if y, ok := ax[tenure]; tenure > frozen && ok && (y.Target.Key != x.Target.Key || y.BaseSize != x.BaseSize) {
			t.Fatalf("tenure %d: the founder follows %s from entry %d, alice %s from entry %d", tenure, x.Target.Name,
				x.BaseSize, y.Target.Name, y.BaseSize)
		}
	}
	kind, target := firstNoticeOf(t, c, frozen+1)
	if kind != "host.move" || target != in.Key {
		t.Fatalf("the relay's first notice of tenure %d is a %s naming %s, not %s's host.move", frozen+1, kind, target,
			in.Name)
	}
	if x, ok := fx[frozen+1]; ok && (x.Target.Key != in.Key || len(x.Signatures) != 0) {
		t.Fatalf("tenure %d began with %+v, not %s's unsigned handoff", frozen+1, x, in.Name)
	}
	t.Logf("the relay was cut off from its witnesses across tenure %d's handoff; the swarm went on to tenure %d (%s)",
		frozen+1, fb.State().Tenure, map[bool]string{true: in.Name + " took tenure " + strconv.Itoa(frozen+1) +
			" over", false: "tenure " + strconv.Itoa(frozen+1) + " was skipped"}[fx[frozen+1].Target.Key == in.Key])
	for _, b := range []*bridge.Bridge{fb, alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") {
				t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
}

// firstNoticeOf is the kind of the relay's first notice of a tenure and the key of the standby it names.
func firstNoticeOf(t *testing.T, c *committeeRig, tenure int) (string, string) {
	t.Helper()
	entries, err := c.relay.Entries(c.id, 0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		var m proto.Message
		var n struct {
			Statement struct {
				Tenure int                  `json:"tenure"`
				Target struct{ Key string } `json:"target"`
			} `json:"statement"`
		}
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && (a.Kind == "host.move" || a.Kind == "host.failure") && a.Decode(&n) == nil &&
			n.Statement.Tenure == tenure {
			return a.Kind, n.Statement.Target.Key
		}
	}
	return "", ""
}

// handle is the swarm's handle, as its URL names it.
func (c *committeeRig) handle() string { return c.url[strings.LastIndex(c.url, "/s/")+3:] }
