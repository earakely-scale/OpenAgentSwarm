package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestVouchThroughTheBridge vouches through a bridge's socket API, as oas vouch and swarm_vouch do, in a rules-5 swarm
// whose genesis sets vouching. Once the swarm has ticked, which gives a vouch a round, the founder is its only
// established principal, so its vouch alone vouches bob: bob's
// own replica shows it, and the founder's /members lists it. Vouching for bob again, for the founder itself or for no
// member is refused with the rule's reason, and nothing reaches the log. Bob's card, what the person reads before
// vouching, shows the fingerprint bob's own status shows, and the founder's vouch once it is given.
func TestVouchThroughTheBridge(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: fakeDrand(t),
		AllowCreate: true, TickEvery: 200 * time.Millisecond})
	goWait(t, ctx, func(ctx context.Context) { r.h.Run(ctx) })
	founder := proto.NewKey()
	url, id := createSwarmRules(t, r, founder, state.Policy{Listed: true, Vouching: &state.Vouching{Vouches: 2}}, 5)
	fb := member(t, url, id, "founder", founder, r.url, "")
	goWait(t, ctx, func(ctx context.Context) { fb.Serve(ctx) })
	bob := joined(t, ctx, url, id, "bob", r.url, t.TempDir())
	goWait(t, ctx, func(ctx context.Context) { bob.Serve(ctx) })
	client := bridge.NewClient(fb.Dir)
	for i := 0; i < 100 && !client.Alive(ctx); i++ {
		time.Sleep(50 * time.Millisecond)
	}
	for i := 0; i < 100 && fb.State().Members["bob"] == nil; i++ {
		time.Sleep(50 * time.Millisecond)
	}
	if m := fb.State().Members["founder"]; m == nil || !m.Vouched {
		t.Fatalf("the founder of a vouching swarm isn't vouched: %+v", m)
	}
	for i := 0; i < 200 && fb.State().Round == 0; i++ { // a vouch waits for the swarm's first tick
		time.Sleep(25 * time.Millisecond)
	}

	// What the person reads first: bob's key's fingerprint, as bob's own status shows it, and the founder's vouches.
	var card bridge.VouchCard
	if err := client.Call(ctx, "/vouch-card?member=bob", nil, &card); err != nil {
		t.Fatal(err)
	}
	var bobStatus struct {
		Fingerprint string `json:"fingerprint"`
	}
	for i := 0; i < 200 && bobStatus.Fingerprint == ""; i++ { // once bob's replica holds its join
		if err := bridge.NewClient(bob.Dir).Call(ctx, "/status", nil, &bobStatus); err != nil {
			t.Fatal(err)
		}
		time.Sleep(25 * time.Millisecond)
	}
	if card.Refusal != "" || card.Fingerprint == "" || card.Fingerprint != bobStatus.Fingerprint ||
		card.Principal != fb.State().Members["bob"].Principal || card.Needs != 1 || card.VouchesLeft != -1 ||
		len(card.Vouchers) != 0 {
		t.Fatalf("bob's card before the vouch: %+v; bob's status shows %q", card, bobStatus.Fingerprint)
	}
	if err := client.Call(ctx, "/vouch", map[string]any{"member": "bob"}, nil); err != nil {
		t.Fatal(err)
	}
	var m *state.Member
	for i := 0; i < 200; i++ {
		if m = bob.State().Members["bob"]; m != nil && m.Vouched {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if m == nil || !m.Vouched || len(m.Vouchers) != 1 || m.Vouchers[0] != "founder" {
		t.Fatalf("bob's replica after the founder's vouch: %+v", m)
	}
	for i := 0; i < 200; i++ {
		if err := client.Call(ctx, "/vouch-card?member=bob", nil, &card); err != nil {
			t.Fatal(err)
		}
		if len(card.Vouchers) > 0 {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if !strings.Contains(card.Refusal, "already vouched") || len(card.Vouchers) != 1 || card.Vouchers[0] != "founder" {
		t.Fatalf("bob's card after the vouch: %+v", card)
	}
	var members []struct {
		ID       string   `json:"id"`
		Vouched  bool     `json:"vouched"`
		Vouchers []string `json:"vouchers"`
	}
	if err := client.Call(ctx, "/members", nil, &members); err != nil {
		t.Fatal(err)
	}
	listed := false
	for _, x := range members {
		listed = listed || (x.ID == "bob" && x.Vouched && len(x.Vouchers) == 1)
	}
	if !listed {
		t.Fatalf("/members doesn't list bob as vouched: %+v", members)
	}

	for member, why := range map[string]string{"bob": "bob is already vouched",
		"founder": "no one vouches for themselves", "carol": `no current member "carol"`} {
		if err := client.Call(ctx, "/vouch", map[string]any{"member": member}, nil); err == nil ||
			!strings.Contains(err.Error(), why) {
			t.Fatalf("vouching for %s: %v, want %q", member, err, why)
		}
	}
	time.Sleep(500 * time.Millisecond)
	if st := fb.State(); st.Members["founder"].VouchesGiven != 1 || len(st.Members["bob"].Vouchers) != 1 {
		t.Fatalf("a refused vouch reached the log: the founder gave %d, bob holds %v",
			st.Members["founder"].VouchesGiven, st.Members["bob"].Vouchers)
	}
}
