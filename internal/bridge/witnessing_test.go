package bridge

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// fakeWitness answers what a witness holds of a log (GET /<hash>/checkpoint) and where it learns logs (GET
// /witness/sources), as set: knows is 200 (a checkpoint), 204 or 404; sources is the JSON it serves, "" for none (404,
// as an older witness).
type fakeWitness struct {
	url     string
	status  atomic.Int32
	body    atomic.Pointer[string]
	sources atomic.Pointer[string]
}

func startFakeWitness(t *testing.T) *fakeWitness {
	t.Helper()
	f := &fakeWitness{}
	f.status.Store(http.StatusNotFound)
	empty := ""
	f.body.Store(&empty)
	f.sources.Store(&empty)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/witness/sources":
			if s := *f.sources.Load(); s != "" {
				io.WriteString(w, s)
				return
			}
			http.NotFound(w, r)
		case strings.HasSuffix(r.URL.Path, "/checkpoint"):
			code := int(f.status.Load())
			if code == http.StatusServiceUnavailable {
				http.Error(w, "down", code)
				return
			}
			w.WriteHeader(code)
			io.WriteString(w, *f.body.Load())
		}
	}))
	t.Cleanup(srv.Close)
	f.url = srv.URL
	return f
}

func (f *fakeWitness) set(status int, sources string) {
	f.status.Store(int32(status))
	f.sources.Store(&sources)
}

// TestCommitteeGuardAsksTheWitnesses checks the guard on a policy.set that starts a committee on a rules-5 swarm with
// a relay: it refuses when the witnesses that answer leave fewer than the quorum able to cosign the relay's mailbox
// (they don't know its log and don't read the relay's list, as witnesses given only the hosts' lists didn't), passes
// when the quorum reads the relay's list itself or follows the host's lists, warns when witnesses that don't answer
// or don't say could still make the quorum, and leaves alone what doesn't start a committee or touch its witnessing.
func TestCommitteeGuardAsksTheWitnesses(t *testing.T) {
	rs, _ := tlog.NewSigner("relay.example", proto.NewKey())
	relayURL := "https://relay.example"
	hostList, relayList := "https://host.example/witness/logs", relayURL+"/witness/logs"
	ws := []*fakeWitness{startFakeWitness(t), startFakeWitness(t), startFakeWitness(t)}
	st := state.New()
	st.Rules = 5
	st.Policy = state.Policy{Voting: "all", Standbys: []state.Standby{{Name: "sb-a"}, {Name: "sb-b"}},
		Relay: &state.Relay{Name: "relay.example", URL: relayURL, VKey: rs.VKey}, WitnessQuorum: 2}
	for i, w := range ws {
		st.Policy.Witnesses = append(st.Policy.Witnesses, state.Witness{Name: fmt.Sprintf("w%d", i), URL: w.url})
	}
	b := &Bridge{st: st, cfg: Config{SwarmURL: "https://host.example/s/one", SwarmID: "oas1swarm"},
		client: http.DefaultClient, log: log.New(io.Discard, "", 0)}
	on := `{"committee":{"epoch_rounds":80,"handoff_rounds":40}}`
	only := func(list string) string { return fmt.Sprintf(`{"follow_lists":false,"lists":[%q]}`, list) }
	following := fmt.Sprintf(`{"follow_lists":true,"lists":[%q]}`, hostList)
	guard := func(value string) (string, error) { return b.committeeGuard(context.Background(), "policy.set", value) }

	for _, w := range ws {
		w.set(http.StatusNotFound, only(hostList))
	}
	if _, err := guard(on); !errors.Is(err, ErrMailboxUnwitnessed) || !strings.Contains(err.Error(), "and 0 will") ||
		!strings.Contains(err.Error(), "--log-list "+relayList) {
		t.Fatalf("witnesses that know only the host's list: %v", err)
	}
	ws[0].set(http.StatusNotFound, only(relayList))
	ws[1].set(http.StatusNotFound, following)
	if warn, err := guard(on); err != nil || warn != "" {
		t.Fatalf("one reads the relay's list and one follows the host's: %q, %v", warn, err)
	}
	ws[1].set(http.StatusNoContent, only(hostList)) // knows the mailbox's log already
	if warn, err := guard(on); err != nil || warn != "" {
		t.Fatalf("one knows the log: %q, %v", warn, err)
	}
	ws[0].set(http.StatusServiceUnavailable, "")
	ws[1].set(http.StatusNotFound, "")
	if warn, err := guard(on); err != nil || !strings.Contains(warn, "couldn't confirm") {
		t.Fatalf("one down and one that doesn't say: %q, %v", warn, err)
	}
	// Changing the witnesses while a committee hosts is checked against the new ones.
	st.Policy.Committee = &state.Committee{EpochRounds: 80, HandoffRounds: 40}
	newOnes := fmt.Sprintf(`{"witnesses":[{"name":"w9","url":%q,"vkey":"w9+0+key"}],"witness_quorum":1}`, ws[2].url)
	if _, err := guard(newOnes); !errors.Is(err, ErrMailboxUnwitnessed) {
		t.Fatalf("new witnesses that don't read the relay's list: %v", err)
	}
	for _, v := range []string{`{"listed":false}`, `{"committee":{"epoch_rounds":160}}`} {
		if warn, err := guard(v); err != nil || warn != "" {
			t.Fatalf("%s, while a committee hosts: %q, %v", v, warn, err)
		}
	}
	st.Policy.Committee, st.Rules = nil, 4
	if warn, err := guard(on); err != nil || warn != "" {
		t.Fatalf("rules 4: %q, %v", warn, err)
	}
	// Moving onto rules 5 changes nothing the relay does: a warning ahead of a committee, never a refusal.
	for _, w := range ws {
		w.set(http.StatusNotFound, only(hostList))
	}
	warn, err := b.committeeGuard(context.Background(), "rules.set", "5")
	if err != nil || !strings.Contains(warn, "before they do, the witnesses must read the relay's list") {
		t.Fatalf("rules.set 5 with witnesses that don't read the relay's list: %q, %v", warn, err)
	}
}

// TestAWaitingMailboxBlamesTheWitnesses checks what a bridge says while a committee's handoff waits on a relay mailbox
// its witnesses don't cosign: after mailboxPatience it asks them and raises a RELAY alarm naming each and the list to
// read, and while the incoming member's host.move waits there the handoff alarm blames the witnesses, not the member,
// which gets handoff_rounds from when the mailbox is witnessed. Entries waiting without its move blame the member.
func TestAWaitingMailboxBlamesTheWitnesses(t *testing.T) {
	rs, _ := tlog.NewSigner("relay.example", proto.NewKey())
	w0, w1 := startFakeWitness(t), startFakeWitness(t)
	w0.set(http.StatusNotFound, `{"follow_lists":false,"lists":["https://host.example/witness/logs"]}`)
	w1.set(http.StatusServiceUnavailable, "")
	inKey := proto.NewKey()
	sbs := []state.Standby{{Name: "sb-a"}, {Name: "sb-b", Key: proto.DIDKey(inKey.Public().(ed25519.PublicKey))},
		{Name: "sb-c"}}
	st := state.New()
	st.Rules, st.Tenure = 5, 1
	st.Policy.Standbys, st.Policy.Committee = sbs, &state.Committee{EpochRounds: 100, HandoffRounds: 10}
	st.Policy.Relay = &state.Relay{Name: "relay.example", URL: "https://relay.example", VKey: rs.VKey}
	st.Policy.Witnesses = []state.Witness{{Name: "w0", URL: w0.url}, {Name: "w1", URL: w1.url}}
	st.Moving, st.Handoff = &sbs[1], &state.Handoff{Round: 150, From: "did:key:host"}
	b := &Bridge{st: st, drandRound: 200, handoffDrand: 151, finalDrand: 151, client: http.DefaultClient,
		cfg: Config{SwarmURL: "https://host.example/s/one", SwarmID: "oas1swarm"}, log: log.New(io.Discard, "", 0)}
	entry := func(kind string, key ed25519.PrivateKey) relay.Entry {
		m, _ := proto.NewMessage("oas1swarm", map[string]any{"oas": kind, "statement": map[string]any{"tenure": 2,
			"target": sbs[1]}}, "")
		proto.Sign(&m, proto.Meta{Swarm: "oas1swarm", Author: "sb-b"}, key)
		raw, _ := proto.Canonical(m)
		return relay.Entry{Message: raw}
	}
	b.noteMailboxLocked([]relay.Entry{entry("host.failure", proto.NewKey())})
	b.handoffAlarmLocked()
	if open := b.openAlarmsLocked(); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken") {
		t.Fatalf("a member's exit waits on the relay, the incoming member's move doesn't: %q", open)
	}
	b.alarms, b.alarmKeys, b.resolved, b.handoffBlame = nil, nil, nil, ""
	b.noteMailboxLocked([]relay.Entry{entry("host.move", proto.NewKey()), entry("host.failure", proto.NewKey())})
	if b.mailboxMove {
		t.Fatal("a host.move signed by another key counts as the incoming member's")
	}
	b.noteMailboxLocked([]relay.Entry{entry("host.move", inKey), entry("host.failure", proto.NewKey())})
	b.mailboxSince = time.Now().Add(-time.Minute)
	b.handoffAlarmLocked()
	b.watchMailbox(context.Background())
	open := b.openAlarmsLocked()
	if len(open) != 2 || !strings.Contains(strings.Join(open, "\n"), "HANDOFF: the log froze for sb-b") ||
		strings.Contains(strings.Join(open, "\n"), "STANDBY sb-b") {
		t.Fatalf("a handoff behind an unwitnessed mailbox: %q", open)
	}
	relayAlarm := ""
	for _, a := range open {
		if strings.Contains(a, "RELAY relay.example's mailbox isn't witnessed") {
			relayAlarm = a
		}
	}
	for _, want := range []string{"w0 doesn't know its log and doesn't read the relay's list", "w1 doesn't answer",
		"--log-list https://relay.example/witness/logs"} {
		if !strings.Contains(relayAlarm, want) {
			t.Fatalf("the RELAY alarm lacks %q: %q", want, relayAlarm)
		}
	}
	if mb := b.mailboxStatusLocked(); mb == nil || mb["waiting"] != 2 {
		t.Fatalf("status: %v", mb)
	}
	// Witnessed: both alarms resolve, and the incoming member has handoff_rounds from there before it is named.
	b.noteMailboxLocked(nil)
	b.handoffAlarmLocked()
	if open := b.openAlarmsLocked(); len(open) != 0 {
		t.Fatalf("once witnessed: %q", open)
	}
	b.drandRound = 210
	b.handoffAlarmLocked()
	if open := b.openAlarmsLocked(); len(open) != 0 {
		t.Fatalf("handoff_rounds haven't passed since the mailbox was witnessed: %q", open)
	}
	b.drandRound = 211
	b.handoffAlarmLocked()
	if open := b.openAlarmsLocked(); len(open) != 1 || !strings.Contains(open[0], "STANDBY sb-b hasn't taken") {
		t.Fatalf("handoff_rounds after the mailbox was witnessed: %q", open)
	}
}
