package e2e

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCommitteeExitBelowAFrozenLogIsNoFork cuts the hosts off from the swarm's witness before a term ends, so the
// frozen log isn't witnessed and the incoming member can't claim it. The members find the handoff stalled and exit to
// the third member from the last witnessed checkpoint its copy cosigned, below the frozen log. The witness comes back
// before the exit is decided and cosigns the frozen log, and the target's copy cosigns it too; the target then takes
// the swarm over from the exit's base and logs past the frozen log's size. Its copy still serves the frozen log's
// checkpoint, which verifies under the target's key, since it cosigned it as a standby with the key it now hosts with.
// Every bridge compared it with the new tenure's log at the frozen size, raised FORK and exited an honest host, as in a
// soak. A checkpoint is compared only with its own tenure's log: no FORK, and the target counts as having cosigned
// nothing of its tenure until its copy cosigns a checkpoint of it. Nor did the incoming member, which couldn't claim
// the frozen log, do anything wrong: the handoff alarm names the missing final checkpoint, then the exit, never the
// member.
func TestCommitteeExitBelowAFrozenLogIsNoFork(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	wr := startWitnessRig(t, 1)
	c := startWitnessedCommitteeWith(t, ctx, wr, 1, func(p *state.Policy, _ string) {
		// Epochs of 30 seconds: the target's term must outlast its log's growth past the frozen log.
		p.Committee = &state.Committee{EpochRounds: 300, HandoffRounds: 40}
	})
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
	until("the first leader", 90*time.Second, func() bool {
		st := fb.State()
		return st.Tenure >= 1 && st.Moving == nil
	})
	// carol is the other voter: with her bridge stopped the exit waits for her signature, so the test decides when it
	// completes.
	carol := joinThrough(t, ctx, fb, c.id, "carol")
	carol.RelayEvery, carol.CheckpointEvery, carol.DrandEvery = 300*time.Millisecond, 300*time.Millisecond,
		500*time.Millisecond
	cctx, stopCarol := context.WithCancel(ctx)
	carolDone := make(chan struct{})
	go func() { carol.Follow(cctx); close(carolDone) }()
	sendThrough(t, ctx, carol, map[string]any{"oas": "msg.post"}, "carol is here")
	until("a tick carol can prove her membership with", 60*time.Second, func() bool { return provable(fb, carol) })
	stopCarol()
	<-carolDone
	carol.Close()

	// At the start of a term, once the third member's copy has cosigned the founder's post, the hosts lose the witness:
	// the founder's next posts and the term's epoch.end stay unwitnessed, and that copy holds less than the frozen log.
	t0 := fb.State().Tenure
	until("a term to start", 90*time.Second, func() bool {
		st := fb.State()
		return st.Tenure > t0 && st.Moving == nil
	})
	st := fb.State()
	end, _ := st.TermEnd()
	in := st.LeaderOf(st.EpochOf(end))
	target := -1
	for i, s := range c.members {
		if k := s.Info().Key; k != in.Key && k != st.HostKey {
			target = i
		}
	}
	sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "before the outage")
	witnessed := fb.EntryCount()
	until(c.members[target].Info().Name+"'s copy cosigning the founder's post", 20*time.Second, func() bool {
		return standbyCosigned(t, c.urls[target], c.id) >= witnessed
	})
	wr.logsDown[0].Store(true)
	for i := 0; i < 3; i++ {
		sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "during the outage")
	}
	if now := fb.State(); now.Tenure != st.Tenure || now.Moving != nil {
		t.Fatalf("tenure %d ended before the outage's posts were logged", st.Tenure)
	}
	frozen, name := st.Tenure, c.members[target].Info().Name
	until("the term to end", 60*time.Second, func() bool { return fb.State().Moving != nil })
	var base int64
	until("the founder's exit to "+name+" on the relay", 60*time.Second, func() bool {
		base = exitNoticeBase(t, c, frozen+1, c.members[target].Info().Key)
		return base > 0
	})
	size := fb.EntryCount()
	if base >= size {
		t.Fatalf("the exit's base %d isn't below the frozen log's %d entries", base, size)
	}
	until("the handoff alarm on the frozen log's checkpoint", 10*time.Second, func() bool {
		for _, a := range openAlarms(fb) {
			if strings.Contains(a, "HANDOFF: the log froze for "+in.Name) && strings.Contains(a, "no final checkpoint") {
				return true
			}
		}
		return false
	})

	// The witness is back: it cosigns the frozen log, and the target's copy cosigns it as well.
	wr.logsDown[0].Store(false)
	until(name+"'s copy cosigning the frozen log", 60*time.Second, func() bool {
		return standbyCosigned(t, c.urls[target], c.id) >= size
	})
	// The hosts lose it again before the takeover, so the target's copy holds the frozen log's checkpoint while its
	// log grows past it.
	wr.logsDown[0].Store(true)
	time.Sleep(time.Second)
	held := standbyCosigned(t, c.urls[target], c.id)
	carol, err := bridge.Open(carol.Dir)
	if err != nil {
		t.Fatal(err)
	}
	start(carol)
	key := c.members[target].Info().Key
	until(name+" serving every member from entry "+strconv.FormatInt(base, 10), 90*time.Second, func() bool {
		for _, b := range []*bridge.Bridge{fb, carol} {
			if st := b.State(); st.Tenure != frozen+1 || st.HostKey != key {
				return false
			}
		}
		x, ok := committeeExits(fb)[frozen+1]
		return ok && x.BaseSize == base && len(x.Signatures) == 2
	})
	for fb.EntryCount() <= held+2 {
		sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "on "+name)
	}
	until("carol's replica past the frozen log's size", 60*time.Second, func() bool {
		return carol.EntryCount() >= fb.EntryCount()
	})
	checked := func(b *bridge.Bridge) bridge.StandbyCheck {
		b.CheckStandbys(ctx)
		for _, sc := range b.Standbys() {
			if sc.Name == name {
				return sc
			}
		}
		t.Fatalf("%s doesn't check %s", b.Config().Agent, name)
		return bridge.StandbyCheck{}
	}
	noFork := func() {
		t.Helper()
		for _, b := range []*bridge.Bridge{fb, carol} {
			for _, a := range alarms(b) {
				for _, bad := range []string{"FORK", "CENSORED", "breaks the rules"} {
					if strings.Contains(a, bad) {
						t.Fatalf("%s raised %q", b.Config().Agent, a)
					}
				}
			}
		}
	}
	for _, b := range []*bridge.Bridge{fb, carol} {
		got := checked(b)
		noFork()
		if got.Error != "" || got.Cosigned != 0 {
			t.Fatalf("%s's check of %s, whose copy holds tenure %d's frozen log at %d: %+v", b.Config().Agent, name,
				frozen, held, got)
		}
	}

	// The witness is back for good: the target's copy cosigns its own tenure, and the bridges count it.
	wr.logsDown[0].Store(false)
	until(name+"'s copy cosigning its own tenure", 60*time.Second, func() bool {
		for _, b := range []*bridge.Bridge{fb, carol} {
			if got := checked(b); got.Error != "" || got.Cosigned <= held {
				return false
			}
		}
		return true
	})
	noFork()
	for _, a := range alarms(fb) {
		if strings.Contains(a, "STANDBY "+in.Name) {
			t.Fatalf("the founder blamed %s for a frozen log it couldn't claim: %s", in.Name, a)
		}
	}
	t.Logf("tenure %d froze at %d entries, unwitnessed; %s took tenure %d over from entry %d, its copy holding the "+
		"frozen log at %d, and logged past it with no FORK", frozen, size, name, frozen+1, base, held)
}

// exitNoticeBase is the base of the relay's first notice of tenure, if it is a host.failure naming target; 0 otherwise.
func exitNoticeBase(t *testing.T, c *committeeRig, tenure int, target string) int64 {
	t.Helper()
	entries, err := c.relay.Entries(c.id, 0, 1<<16)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		var m proto.Message
		var n struct {
			Statement struct {
				Tenure   int                  `json:"tenure"`
				BaseSize int64                `json:"base_size"`
				Target   struct{ Key string } `json:"target"`
			} `json:"statement"`
		}
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && (a.Kind == "host.move" || a.Kind == "host.failure") && a.Decode(&n) == nil &&
			n.Statement.Tenure == tenure {
			if a.Kind == "host.failure" && n.Statement.Target.Key == target {
				return n.Statement.BaseSize
			}
			return 0
		}
	}
	return 0
}
