package bridge

import (
	"encoding/hex"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// beaconAt is g's beacon at round, as drand serves it.
func beaconAt(g *loadLog, round uint64) drand.Beacon {
	return drand.Beacon{Round: round, Randomness: "00", Signature: hex.EncodeToString(g.chain.Sign(round))}
}

// withTakeover is newExitLog's swarm with the standby's first ticks after its host.exit, taken over while drand was at
// the old host's last round plus 1000: one at each round no tick may pass first, so they trail drand by about that.
// It returns the entries from the host.exit on and the replica's round after the last of them.
func withTakeover(t *testing.T) (x *exitLog, taken []host.Entry, round uint64) {
	t.Helper()
	x = newExitLog(t)
	old := x.round
	for r := x.g.st.TickRound(old + 1000); r < old+1000; r = x.g.st.TickRound(old + 1000) {
		x.tick(t, r)
		round = r
	}
	x.flush(t)
	if round == 0 || round+20 >= old+1000 {
		t.Fatalf("the new host's last owed tick is at %d, want one more than a stall behind drand at %d", round, old+1000)
	}
	return x, readLog(t, x.path)[x.exitAt:], round
}

// open opens a membership of the log's first n entries that reads no drand itself, as the index's bridges don't.
func (x *exitLog) open(t *testing.T, n int64) (*Bridge, string) {
	t.Helper()
	dir := loadMembership(t, x.path, x.g, n)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { b.Close() })
	return b, dir
}

// TestClockFrozenOnAnOutsideRead checks the frozen clock judged on drand reads outside the bridge, on a bridge that
// reads none itself: not before drand is a stall past the last tick, then frozen since that tick's round.
func TestClockFrozenOnAnOutsideRead(t *testing.T) {
	x := newExitLog(t)
	old := x.round
	b, _ := x.open(t, x.exitAt) // the old host's last ticks, a lease waiting
	for _, c := range []struct {
		round  uint64
		since  uint64
		frozen bool
	}{{old, 0, false}, {old + 15, 0, false}, {old + 20, 0, false}, {old + 21, old, true}, {old + 1000, old, true}} {
		if since, frozen := b.ClockFrozen(beaconAt(x.g, c.round), time.Now(), time.Minute); since != c.since ||
			frozen != c.frozen {
			t.Fatalf("drand at %d, the last tick at %d: since %d frozen %v, want %d %v", c.round, old, since, frozen,
				c.since, c.frozen)
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.alarms) != 0 || b.drandRound != 0 || !b.tenureUnread || b.seenDrand != (drandReading{}) {
		t.Fatalf("the outside reads changed the bridge's own: alarms %v, drand round %d, unread %v, seen %+v", b.alarms,
			b.drandRound, b.tenureUnread, b.seenDrand)
	}
}

// TestClockFrozenOnlyWhenTheHostMustTick checks that an outside read finds no frozen clock when the state waits on
// nothing the clock decides, the replica lacks entries the host signed or holds one it can't read, a host.move has
// passed, or the bridge stopped at newer rules, and finds it as soon as none of those holds.
func TestClockFrozenOnlyWhenTheHostMustTick(t *testing.T) {
	st := state.New()
	st.Round = 1000
	b := &Bridge{st: st, tenureUnread: true} // applied its genesis, and reads no drand itself
	read := func(round uint64) (uint64, bool) {
		return b.ClockFrozen(drand.Beacon{Round: round}, time.Now(), time.Minute)
	}
	if since, frozen := read(1000); frozen || since != 0 {
		t.Fatalf("the first read in the tenure: since %d frozen %v", since, frozen)
	}
	if _, frozen := read(1030); frozen {
		t.Fatal("frozen with nothing waiting on the clock")
	}
	st.Proposals["p-1"] = &state.Proposal{ID: "p-1", Status: "open"}
	if since, frozen := read(1030); !frozen || since != 1000 {
		t.Fatalf("a proposal open: since %d frozen %v", since, frozen)
	}
	st.Proposals["p-1"].Status = "passed"
	st.Tasks["t-1"] = &state.Task{ID: "t-1", Status: "claimed", Claimant: "bob", LeaseUntil: 1100}
	if since, frozen := read(1030); !frozen || since != 1000 {
		t.Fatalf("a lease waiting: since %d frozen %v", since, frozen)
	}
	for _, c := range []struct {
		name       string
		set, unset func()
	}{
		{"behind the host's checkpoint", func() { b.hostSize = 5 }, func() { b.hostSize = 0 }},
		{"an entry it can't read", func() { b.entries.bad = 1 }, func() { b.entries.bad = 0 }},
		{"entries it stored without", func() { b.entries.missing = 1 }, func() { b.entries.missing = 0 }},
		{"a passed host.move", func() { st.Moving = &state.Standby{Name: "standby", Key: "did:key:z6Mk"} },
			func() { st.Moving = nil }},
		{"stopped at newer rules", func() { b.upgrade = "rules v99 unknown" }, func() { b.upgrade = "" }},
		{"the lease given back", func() { st.Tasks["t-1"].Status = "open" }, func() { st.Tasks["t-1"].Status = "claimed" }},
	} {
		c.set()
		if since, frozen := read(1030); frozen || since != 0 {
			t.Fatalf("%s: since %d frozen %v", c.name, since, frozen)
		}
		c.unset()
	}
	if _, frozen := read(1030); !frozen {
		t.Fatal("not frozen once nothing keeps the host from ticking")
	}
	if len(b.alarms) != 0 || b.drandRound != 0 {
		t.Fatalf("alarms %v, drand round %d", b.alarms, b.drandRound)
	}
}

// TestClockFrozenWaitsForAReadInTheTenure checks a takeover that took longer than a stall: the new host's first ticks
// trail drand by as long as it took, so its clock starts at the first outside read that began after this replica
// applied the host.exit, not at a read that began before, even one that returns after; it is frozen a stall after that
// read, and while it ticks, a stall after its last tick.
func TestClockFrozenWaitsForAReadInTheTenure(t *testing.T) {
	x, taken, owed := withTakeover(t)
	old := x.round
	b, _ := x.open(t, x.exitAt)
	read := func(round uint64, began time.Time) (uint64, bool) {
		return b.ClockFrozen(beaconAt(x.g, round), began, time.Minute)
	}
	read(old, time.Now())
	if since, frozen := read(old+500, time.Now()); !frozen || since != old {
		t.Fatalf("the old host stalled: since %d frozen %v", since, frozen)
	}
	began := time.Now() // a read in flight across the takeover
	for _, e := range taken {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if st := b.State(); st.Round != owed || !st.NeedsTick() {
		t.Fatalf("the replica's round is %d, want the new host's last owed tick's, %d", st.Round, owed)
	}
	if since, frozen := read(old+500, began); frozen || since != 0 {
		t.Fatalf("a read that began before the host.exit was applied: since %d frozen %v", since, frozen)
	}
	for _, c := range []struct {
		round  uint64
		since  uint64
		frozen bool
	}{{old + 1000, 0, false}, {old + 1020, 0, false}, {old + 1021, old + 1000, true}} {
		if since, frozen := read(c.round, time.Now()); since != c.since || frozen != c.frozen {
			t.Fatalf("drand at %d, the first read in the tenure at %d: since %d frozen %v, want %d %v", c.round,
				old+1000, since, frozen, c.since, c.frozen)
		}
	}
	x.tick(t, old+1015)
	x.flush(t)
	if err := b.applyEntry(x.lastEntry(t), 0); err != nil {
		t.Fatal(err)
	}
	if _, frozen := read(old+1035, time.Now()); frozen {
		t.Fatal("20 rounds past the new host's tick")
	}
	if since, frozen := read(old+1036, time.Now()); !frozen || since != old+1015 {
		t.Fatalf("21 rounds past the new host's tick: since %d frozen %v", since, frozen)
	}
}

// TestClockFrozenWhileATakeoverIsApplied checks reads that race the replay of a takeover, each at drand's round when
// the new host took over: every one is the first in its tenure, began before the host.exit was applied, or comes after
// such a first read, so none finds the new host's lagging ticks, or the old host, frozen.
func TestClockFrozenWhileATakeoverIsApplied(t *testing.T) {
	x, taken, _ := withTakeover(t)
	now := x.round + 1000
	b, _ := x.open(t, x.exitAt)
	done := make(chan error, 1)
	go func() {
		for _, e := range taken {
			if err := b.applyEntry(e, 0); err != nil {
				done <- err
				return
			}
		}
		done <- nil
	}()
	for applied := false; !applied; {
		select {
		case err := <-done:
			if err != nil {
				t.Fatal(err)
			}
			applied = true
		default:
		}
		if since, frozen := b.ClockFrozen(beaconAt(x.g, now), time.Now(), time.Minute); frozen {
			t.Fatalf("drand at %d, the takeover's round: frozen since %d", now, since)
		}
	}
	if since, frozen := b.ClockFrozen(beaconAt(x.g, now+21), time.Now(), time.Minute); !frozen || since != now {
		t.Fatalf("a stall after the takeover's round: since %d frozen %v", since, frozen)
	}
}

// TestClockFrozenOnlyOnTheSwarmsChain checks that under rules 4 a beacon the swarm's key doesn't sign counts as no
// reading: it finds nothing frozen, however far past the last tick, and doesn't start the tenure's clock.
func TestClockFrozenOnlyOnTheSwarmsChain(t *testing.T) {
	x := newExitLog(t)
	old := x.round
	b, _ := x.open(t, x.exitAt)
	other := beacon.NewSigner([]byte("another chain"))
	for _, wrong := range []drand.Beacon{
		{Round: old, Signature: hex.EncodeToString(other.Sign(old))},
		{Round: old + 5000, Signature: hex.EncodeToString(other.Sign(old + 5000))},
		{Round: old + 5000, Signature: "00"},
	} {
		if since, frozen := b.ClockFrozen(wrong, time.Now(), time.Minute); frozen || since != 0 {
			t.Fatalf("another chain's round %d: since %d frozen %v", wrong.Round, since, frozen)
		}
	}
	if since, frozen := b.ClockFrozen(beaconAt(x.g, old+1000), time.Now(), time.Minute); frozen || since != 0 {
		t.Fatalf("the first read on the swarm's chain, after another chain's at %d: since %d frozen %v", old, since,
			frozen)
	}
	if since, frozen := b.ClockFrozen(beaconAt(x.g, old+1021), time.Now(), time.Minute); !frozen || since != old+1000 {
		t.Fatalf("a stall after the first read on the swarm's chain: since %d frozen %v", since, frozen)
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.alarms) != 0 || b.seenDrand != (drandReading{}) || b.drandRound != 0 {
		t.Fatalf("alarms %v, seen %+v, drand round %d", b.alarms, b.seenDrand, b.drandRound)
	}
}

// TestClockFrozenAfterARestart checks a restarted bridge, which keeps no start on disk: the takeover replayed at the
// start counts as applied then, so a read that began before the restart starts nothing, the first read after it starts
// the clock again, and a host frozen across the restart is found a stall after that read.
func TestClockFrozenAfterARestart(t *testing.T) {
	x, _, _ := withTakeover(t)
	old := x.round
	began := time.Now()
	b, dir := x.open(t, x.g.n) // the takeover and its lagging ticks, replayed at the start
	read := func(b *Bridge, round uint64, began time.Time) (uint64, bool) {
		return b.ClockFrozen(beaconAt(x.g, round), began, time.Minute)
	}
	if since, frozen := read(b, old+500, began); frozen || since != 0 {
		t.Fatalf("a read that began before the start: since %d frozen %v", since, frozen)
	}
	read(b, old+1000, time.Now())
	if since, frozen := read(b, old+1021, time.Now()); !frozen || since != old+1000 {
		t.Fatalf("a stall after the first read: since %d frozen %v", since, frozen)
	}
	b.Close()
	began = time.Now()
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if since, frozen := read(again, old+1021, began); frozen || since != 0 {
		t.Fatalf("restarted, a read that began before the restart: since %d frozen %v", since, frozen)
	}
	for _, c := range []struct {
		round  uint64
		since  uint64
		frozen bool
	}{{old + 1021, 0, false}, {old + 1041, 0, false}, {old + 1042, old + 1021, true}} {
		if since, frozen := read(again, c.round, time.Now()); since != c.since || frozen != c.frozen {
			t.Fatalf("restarted, drand at %d, the first read since at %d: since %d frozen %v, want %d %v", c.round,
				old+1021, since, frozen, c.since, c.frozen)
		}
	}
}

// TestClockFrozenAgreesWithTheBridgesOwn checks ClockFrozen against frozenLocked on a bridge that reads drand itself:
// reads that start the tenure's clock together give the same finding at every round, and when the two first reads in
// the tenure differ, the earlier counts, so an outside read finds the host frozen no later than the bridge does.
func TestClockFrozenAgreesWithTheBridgesOwn(t *testing.T) {
	x, taken, _ := withTakeover(t)
	old := x.round
	latest, url := drandServer(t, x.g)
	both := func(b *Bridge, poll func(uint64) string, round uint64) (own bool, since uint64, frozen bool) {
		began := time.Now()
		poll(round)
		since, frozen = b.ClockFrozen(beaconAt(x.g, round), began, time.Minute)
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.frozenLocked(time.Minute), since, frozen
	}

	b, poll := x.membership(t, x.exitAt, latest, url)
	for r := old; r <= old+1000; r += 7 {
		if own, since, frozen := both(b, poll, r); own != frozen || (frozen && since != old) {
			t.Fatalf("the old host, drand at %d: the bridge's own finding %v, the outside read's %v since %d", r, own,
				frozen, since)
		}
	}
	for _, e := range taken {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	for r := old + 1000; r <= old+1030; r++ {
		if own, since, frozen := both(b, poll, r); own != frozen || frozen != (r > old+1020) ||
			(frozen && since != old+1000) {
			t.Fatalf("the new host, drand at %d: the bridge's own finding %v, the outside read's %v since %d", r, own,
				frozen, since)
		}
	}

	b, poll = x.membership(t, x.g.n, latest, url) // the takeover replayed at the start
	poll(old + 1000)                              // the bridge's own first read in the tenure
	if _, frozen := b.ClockFrozen(beaconAt(x.g, old+1010), time.Now(), time.Minute); frozen {
		t.Fatal("the outside first read, 10 rounds after the bridge's own")
	}
	if since, frozen := b.ClockFrozen(beaconAt(x.g, old+1021), time.Now(), time.Minute); !frozen ||
		since != old+1000 {
		t.Fatalf("a stall after the bridge's own first read: since %d frozen %v", since, frozen)
	}
	poll(old + 1030)
	if since, frozen := b.ClockFrozen(beaconAt(x.g, old+1005), time.Now(), time.Minute); !frozen ||
		since != old+1000 {
		t.Fatalf("an outside read behind the bridge's own, which is a stall past the first: since %d frozen %v", since,
			frozen)
	}

	b, poll = x.membership(t, x.g.n, latest, url)
	if _, frozen := b.ClockFrozen(beaconAt(x.g, old+1000), time.Now(), time.Minute); frozen {
		t.Fatal("the outside first read in the tenure")
	}
	if f := poll(old + 1010); f != "" {
		t.Fatalf("the bridge's own first read, 10 rounds after the outside one: finding %q", f)
	}
	if since, frozen := b.ClockFrozen(beaconAt(x.g, old+1021), time.Now(), time.Minute); !frozen ||
		since != old+1000 {
		t.Fatalf("a stall after the outside first read: since %d frozen %v", since, frozen)
	}
	if f := poll(old + 1021); f != "" {
		t.Fatalf("the bridge's own finding, 11 rounds after its first read: %q", f)
	}
	if f := poll(old + 1031); f != "stall" {
		t.Fatalf("the bridge's own finding, a stall after its first read: %q", f)
	}
}
