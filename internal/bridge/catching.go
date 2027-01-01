package bridge

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"time"
)

// A bridge that starts without its own member in its replica (a new membership, or one whose first download was cut
// short) builds the replica from the host's log before its state is the swarm's: until then the state is the log's
// beginning, or wherever a replay has got to. Status says how far it is (catching_up), and the socket's status leaves
// out everything read from that state, so a newcomer's oas status, oas doctor and swarm_status show no genesis goal,
// rules or member list as the swarm's. The catch-up ends once the state is the swarm's: when a fast start takes a
// witnessed snapshot (fast.go), or when the first catch-up holds the host's log.
//
// A bridge that goes back to an exit's base rebuilds its replica from the log it keeps, and until it is done its state
// is the swarm's as it stood long before. Status says so the same way, the socket's other calls wait for the end, and
// what waits on the replica changing is woken once, at the end: a seal's keeper, a worker or a view that read a state
// on the way would act on open cases gone and decided ones open again.

// catchingUp is how far a bridge is in building its replica from nothing.
type catchingUp struct {
	// phase is "start" until the host serves the log, "download" while a fast start stores it, "snapshot" while it
	// fetches the snapshot, "replay" while entries are fetched and applied, and "rebuild" while an exit's cut replays
	// the log kept.
	phase string
	of    int64 // the log size the catch-up heads for, once the host said
	tick  int64 // the snapshot's entry, in the snapshot phase
}

// catchPhaseLocked records the catch-up's phase and the log size it heads for, if the bridge is catching up. Call with
// b.mu held.
func (b *Bridge) catchPhaseLocked(phase string, of, tick int64) {
	if c := b.catching; c != nil {
		c.phase, c.of, c.tick = phase, max(c.of, of), tick
	}
}

// rebuildWait is how long a read of the socket waits for the replica's rebuild before it says to try again, short of
// the time a command waits for its answer.
var rebuildWait = 10 * time.Second

// rebuildingLocked begins a rebuild of the replica from its first n entries, which rebuiltLocked ends. Call with b.mu
// held.
func (b *Bridge) rebuildingLocked(n int64) {
	b.rebuilt = make(chan struct{})
	b.rebuilds++
	if b.catching == nil {
		b.catching = &catchingUp{phase: "rebuild", of: n}
	}
}

// rebuiltLocked ends the rebuild under way: status is whole again, and what waited for it or for a change goes on.
// Call with b.mu held.
func (b *Bridge) rebuiltLocked() {
	close(b.rebuilt)
	b.rebuilt = nil
	if b.catching != nil && b.catching.phase == "rebuild" {
		b.catching = nil
	}
	b.replicaChangedLocked()
}

// awaitWhole waits until no rebuild of the replica is under way: as long as ctx lasts, or with limit set, at most that
// long. It says how many began so far.
func (b *Bridge) awaitWhole(ctx context.Context, limit time.Duration) (int64, error) {
	var late <-chan time.Time
	if limit > 0 {
		t := time.NewTimer(limit)
		defer t.Stop()
		late = t.C
	}
	for {
		b.mu.Lock()
		done, began, have := b.rebuilt, b.rebuilds, b.entries.len()
		b.mu.Unlock()
		if done == nil {
			return began, nil
		}
		select {
		case <-done:
		case <-ctx.Done():
			return began, ctx.Err()
		case <-late:
			return began, errors.New("the swarm changed hosts, and this bridge is rebuilding its copy of the log (" +
				fmt.Sprint(have) + " entries so far; oas status says how far it is): try again shortly")
		}
	}
}

// heldAnswer keeps a read's answer until it is known to come from a whole replica.
type heldAnswer struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (a *heldAnswer) Header() http.Header         { return a.header }
func (a *heldAnswer) WriteHeader(code int)        { a.code = cmp.Or(a.code, code) }
func (a *heldAnswer) Write(p []byte) (int, error) { return a.body.Write(p) }

// readWhole answers a read that changes nothing from the whole replica. A rebuild can begin after the wait for the last
// one, so the answer is held, and read again when one did.
func (b *Bridge) readWhole(w http.ResponseWriter, r *http.Request, read http.Handler) error {
	for {
		began, err := b.awaitWhole(r.Context(), rebuildWait)
		if err != nil {
			return err
		}
		a := &heldAnswer{header: http.Header{}}
		read.ServeHTTP(a, r)
		b.mu.Lock()
		whole := b.rebuilds == began
		b.mu.Unlock()
		if whole {
			maps.Copy(w.Header(), a.header)
			w.WriteHeader(cmp.Or(a.code, http.StatusOK))
			w.Write(a.body.Bytes())
			return nil
		}
	}
}

// catchingUpLocked is the catch-up's part of Status, nil once the state is the swarm's. Call with b.mu held.
func (b *Bridge) catchingUpLocked() map[string]any {
	c := b.catching
	if c == nil {
		return nil
	}
	have := b.entries.len()
	out := map[string]any{"phase": c.phase, "entries": have}
	progress := fmt.Sprintf("%d entries so far", have)
	of := c.of
	if c.phase != "rebuild" {
		of = max(of, b.hostSize)
	}
	if of > 0 {
		pct := min(100, 100*have/of)
		out["of"], out["percent"] = of, pct
		progress = fmt.Sprintf("%d of %d entries (%d%%)", have, of, pct)
	}
	switch c.phase {
	case "download":
		out["message"] = "downloading the swarm's log: " + progress + "; the bridge then starts from a witnessed " +
			"snapshot of its state"
	case "snapshot":
		out["message"] = fmt.Sprintf("the swarm's log is downloaded (%d entries); fetching the witnessed snapshot of "+
			"its state at entry %d", have, c.tick)
	case "replay":
		out["message"] = "replaying the swarm's log: " + progress
	case "rebuild":
		out["message"] = "the swarm changed hosts, and the bridge is rebuilding its copy of the log: " + progress
	default:
		out["message"] = "asking the host for the swarm's log"
	}
	return out
}

// catchingUpKeys are the parts of Status that don't come from the replica's state: the membership's own settings,
// how far the catch-up is, and what the bridge found or holds apart from the state.
var catchingUpKeys = []string{"agent", "harness", "autonomy", "workspace", "entries", "catching_up", "alarms",
	"open_alarms", "key_lost", "key_rotation", "frozen", "paused", "harness_failing", "max_claims", "first_vote_done",
	"vote_policy"}

// statusShown is Status as the socket serves it: while the bridge builds its replica from nothing, only the parts
// that don't come from the replica's state, and the swarm's id and name as the membership has them.
func (b *Bridge) statusShown() map[string]any {
	st := b.Status()
	if st["catching_up"] == nil {
		return st
	}
	b.mu.Lock()
	out := map[string]any{"swarm": b.cfg.SwarmID, "name": b.cfg.Handle}
	b.mu.Unlock()
	for _, k := range catchingUpKeys {
		if v, ok := st[k]; ok {
			out[k] = v
		}
	}
	return out
}

// verifiedHistory is how the background replay of a fast start ended: the snapshot's entry, and whether the history
// before it replayed to the snapshot's root.
type verifiedHistory struct {
	tick int64
	held bool
}

// verifiedLocked is the verification's part of Status, nil until a background replay ended. Call with b.mu held.
func (b *Bridge) verifiedLocked() map[string]any {
	v := b.verified
	if v == nil {
		return nil
	}
	msg := fmt.Sprintf("history verified: the log from the genesis replays to the witnessed snapshot's root at "+
		"entry %d", v.tick)
	if !v.held {
		msg = fmt.Sprintf("the log from the genesis doesn't replay to the witnessed snapshot's root at entry %d (see "+
			"the FRAUD alarm); the state is the full replay's", v.tick)
	}
	return map[string]any{"entry": v.tick, "held": v.held, "message": msg}
}
