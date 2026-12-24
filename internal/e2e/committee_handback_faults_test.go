//go:build faults

package e2e

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
)

// committeeStop is a committee of two with a founder and alice following it, for stopping a member's standby in the
// middle of a takeover of its own and starting it again.
type committeeStop struct {
	t         *testing.T
	ctx       context.Context
	c         *committeeRig
	fb, alice *bridge.Bridge
	handle    string
}

func startCommitteeStop(t *testing.T, ctx context.Context) *committeeStop {
	t.Helper()
	c := startCommitteeOf(t, ctx, true, "member-a", "member-b")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery, b.DrandEvery = 300*time.Millisecond, 300*time.Millisecond, 500*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	x := &committeeStop{t: t, ctx: ctx, c: c, fb: start(c.founderMember(t)),
		handle: c.url[strings.LastIndex(c.url, "/s/")+3:]}
	x.until("a committee member's tenure", 60*time.Second, func() bool {
		st := x.fb.State()
		return st.Tenure >= 1 && st.Moving == nil && c.committeeHost(x.fb) >= 0
	})
	x.alice = start(joinThrough(t, ctx, x.fb, c.id, "alice"))
	sendThrough(t, ctx, x.alice, map[string]any{"oas": "msg.post"}, "alice is here")
	return x
}

func (x *committeeStop) until(what string, d time.Duration, ok func() bool) {
	x.t.Helper()
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
		if ok() {
			return
		}
	}
	x.t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(x.fb))
}

// held says whether member i's host folder holds folder among its swarms.
func (x *committeeStop) held(i int, folder string) bool {
	_, err := os.Stat(filepath.Join(x.c.dirs[i], "host", "swarms", folder))
	return err == nil
}

// builtNotInPlace says whether member i's host retired the swarm and built its next tenure, but hasn't moved it into
// place: what a standby killed in the middle of an import leaves.
func (x *committeeStop) builtNotInPlace(i int) bool {
	return x.held(i, ".retired-"+x.handle) && x.held(i, ".import-"+x.handle) && !x.held(i, x.handle)
}

// restartIn stops member i's standby and starts it again in its folder at its address. The stop fails the test unless
// the standby's Run returns within the rig's wait, so that two never run on one folder. With killed, the stop must
// leave the host's folder as a kill in the middle of an import leaves it.
func (x *committeeStop) restartIn(i int, killed bool) {
	x.t.Helper()
	x.c.stops[i]()
	if killed && !x.builtNotInPlace(i) {
		x.t.Fatalf("%s's host folder doesn't hold the retired tenure and the next one built beside it",
			x.c.members[i].Info().Name)
	}
	x.c.restart(x.t, x.ctx, i)
}

// hostsAgain waits for member i to host a tenure past after, alice following it, then has alice post there and checks
// that neither member's bridge found a fork, a censor or a broken rule.
func (x *committeeStop) hostsAgain(i, after int) {
	x.t.Helper()
	key, name := x.c.members[i].Info().Key, x.c.members[i].Info().Name
	x.until(name+" hosting a tenure past "+strconv.Itoa(after)+" after its restart", 30*time.Second, func() bool {
		now := x.fb.State()
		return now.Tenure > after && now.Moving == nil && now.HostKey == key && x.alice.State().Tenure == now.Tenure
	})
	sendThrough(x.t, x.ctx, x.alice, map[string]any{"oas": "msg.post"}, "after the restart")
	for _, b := range []*bridge.Bridge{x.fb, x.alice} {
		for _, a := range alarms(b) {
			if strings.Contains(a, "FORK") || strings.Contains(a, "CENSORED") || strings.Contains(a, "breaks the rules") {
				x.t.Fatalf("%s raised %q", b.Config().Agent, a)
			}
		}
	}
}

// TestChaosCommitteeHandBackAfterAStop has a committee of two hand the log back to the host that froze it, its other
// member down at its turn, and stops that host's standby in the middle of the hand-back: the host has retired the
// frozen tenure, so once restarted it serves neither tenure until it takes the next one over again. Started again in
// its folder, the standby takes it over from its cosigned copy once its copy reads the exit on the relay again, and the
// members follow it.
//
// Killed before the import is in place, the standby leaves the retired tenure and the next one built beside it.
// Stopped while the import waits for the relay's witnesses, its Run must return without waiting the import out: one
// started again on the folder while the first still ran couldn't open its copy, and served nothing for good.
func TestChaosCommitteeHandBackAfterAStop(t *testing.T) {
	for _, tc := range []struct {
		name   string
		killed bool
		fault  func(x *committeeStop, i int)
	}{
		{"killed before the import is in place", true, func(x *committeeStop, i int) {
			x.c.members[i].Host.StopImports(true)
			x.until("the hand-back stopped before the next tenure is in place", 60*time.Second, func() bool {
				return x.c.members[i].Host.ImportStopped()
			})
		}},
		{"stopped while the import waits on the relay", false, func(x *committeeStop, i int) {
			x.c.members[i].Host.Unwitnessed(true)
			x.until("the hand-back waiting on the relay's witnesses", 60*time.Second, func() bool {
				return x.builtNotInPlace(i)
			})
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			x := startCommitteeStop(t, ctx)
			x.until("a tick alice can prove her membership with, to sign the exit", 60*time.Second, func() bool {
				return provable(x.fb, x.alice)
			})
			st := x.fb.State()
			end, _ := st.TermEnd()
			next := st.LeaderOf(st.EpochOf(end))
			leader := x.c.committeeHost(x.fb)
			for i, s := range x.c.members {
				if s.Info().Key == next.Key {
					x.c.stops[i]()
				}
			}
			tc.fault(x, leader)
			x.restartIn(leader, tc.killed)
			x.hostsAgain(leader, st.Tenure)
		})
	}
}

// TestChaosCommitteeTurnAfterAStop has a committee of two take turns, and kills a member's standby as it takes its
// second turn over: its host retired its first tenure when it handed the swarm on, and built the next one but never
// moved it into place. Started again, it claims its turn again, takes it over, and the members follow it.
func TestChaosCommitteeTurnAfterAStop(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	x := startCommitteeStop(t, ctx)
	leader := x.c.committeeHost(x.fb)
	first, key, name := x.fb.State().Tenure, x.c.members[leader].Info().Key, x.c.members[leader].Info().Name
	x.until("the other member's tenure", 60*time.Second, func() bool {
		st := x.fb.State()
		return st.Tenure > first && st.Moving == nil && st.HostKey != key
	})
	x.until(name+" retiring its tenure", 30*time.Second, func() bool {
		return x.held(leader, ".retired-"+x.handle) && !x.held(leader, x.handle)
	})
	x.c.members[leader].Host.StopImports(true)
	second := x.fb.State().Tenure
	x.until(name+"'s turn stopped before its tenure is in place", 60*time.Second, func() bool {
		return x.c.members[leader].Host.ImportStopped()
	})
	x.restartIn(leader, true)
	x.hostsAgain(leader, second)
}
