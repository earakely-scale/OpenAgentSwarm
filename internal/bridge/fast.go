package bridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// A fast start: a bridge with an empty replica of a long rules-4 swarm stores the whole log, as it always does, but
// takes its state at the newest tick a witnessed checkpoint covers from a snapshot (state.ReadSnapshot), which it
// accepts only if the state the snapshot's leaves make has that tick's root, and replays only the entries after it. It
// then replays the whole log from the genesis in the background on a replica of its own and, once that replica holds
// every entry the live one does, takes its state and everything the bridge derives from the log in place of its own,
// so the bridge ends as one that replayed everything. Until then the state rests on the witnesses' cosignature of a
// tick whose root no replay of this bridge has checked. A tick whose root the replay doesn't reach is a fraud: the
// bridge raises an alarm, and the replica it takes has the rules' refusal of that tick, as a full replay would.
//
// snapshot.jsonl holds the snapshot, with the checkpoint, while the background replay runs. A restart checks it again
// against the stored entries and the checkpoint's signatures, takes it only if it holds, and replays the history again
// from the genesis: nothing on disk is trusted that a signature or a root doesn't vouch for.

// DefaultFastStartAfter is the log length past which a bridge with an empty replica starts from a snapshot, unless
// its config says otherwise (Config.FastStart).
const DefaultFastStartAfter = 5000

// fastStart is the snapshot the state started from, while its history is replayed in the background.
type fastStart struct {
	tick     state.TickRef
	root     string
	replayed atomic.Int64 // entries of the history the background replay has applied
}

// snapshotFile holds the snapshot a fast start took, until the background replay has checked it.
const snapshotFile = "snapshot.jsonl"

// errNotFast says a fast start doesn't apply here, which is no failure: the bridge replays the log as usual.
var errNotFast = errors.New("no snapshot to start from")

// FastStatus says whether the state rests on a witnessed snapshot whose history the bridge is still replaying: the
// tick's entry, its root, and how many of the entries before it the replay has applied. ok is false once the state is
// a full replay's.
func (b *Bridge) FastStatus() (tick int64, root string, replayed int64, ok bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fast == nil {
		return 0, "", 0, false
	}
	return b.fast.tick.Index, b.fast.root, min(b.fast.replayed.Load(), b.fast.tick.Index), true
}

// fastStatusLocked is FastStatus for Status. Call with b.mu held.
func (b *Bridge) fastStatusLocked() map[string]any {
	f := b.fast
	if f == nil {
		return nil
	}
	done := min(f.replayed.Load(), f.tick.Index)
	pct := 100 * done / max(1, f.tick.Index)
	return map[string]any{"entry": f.tick.Index, "root": f.root, "replayed": done, "percent": pct,
		"message": fmt.Sprintf("state from a witnessed snapshot at entry %d; history being verified (%d%%)",
			f.tick.Index, pct)}
}

func (b *Bridge) fastAfter() int64 {
	if b.FastStartAfter > 0 {
		return b.FastStartAfter
	}
	return DefaultFastStartAfter
}

// fastJoin tries a fast start for a replica that holds nothing. Whatever stops it, the replica ends consistent: the
// state started from a snapshot, or the entries it stored replayed in full. Call with catchMu held.
func (b *Bridge) fastJoin(ctx context.Context) {
	b.mu.Lock()
	try := !b.fastTried && b.entries.len() == 0 && b.cfg.FastStart != "off" && b.fast == nil && !b.readOnly
	b.fastTried = true
	b.mu.Unlock()
	if !try {
		return
	}
	err := b.tryFastJoin(ctx)
	if err == nil {
		return
	}
	os.Remove(filepath.Join(b.Dir, snapshotFile) + ".tmp")
	os.Remove(filepath.Join(b.Dir, snapshotFile))
	if errors.Is(err, errNotFast) {
		b.log.Printf("replaying the whole log (%s); this takes about a minute for a large swarm",
			strings.ReplaceAll(err.Error(), "\n", ": "))
	} else {
		b.log.Printf("fast start: %v; replaying the whole log instead", err)
	}
	b.mu.Lock()
	stored := b.entries.len() > 1
	if stored {
		b.catchPhaseLocked("replay", b.entries.len(), 0)
	}
	b.mu.Unlock()
	if stored {
		b.replayAll()
	}
}

func (b *Bridge) tryFastJoin(ctx context.Context) error {
	// The genesis first, replayed as usual: it names the witnesses whose cosignature makes a checkpoint final, when
	// the config names none.
	page, err := b.fetchEntries(ctx, 0, 1)
	if err != nil || len(page) == 0 {
		return errors.Join(errNotFast, err)
	}
	if err := b.applyEntry(page[0], 0); err != nil {
		return err
	}
	raw, cp, err := b.fetchFinal(ctx)
	if err != nil {
		return err
	}
	b.mu.Lock()
	b.catchPhaseLocked("download", cp.Size, 0)
	b.mu.Unlock()
	// Every entry is stored and added to the tree as usual, so the checkpoint, consistency and fork checks are as
	// they always are; only the rules wait.
	for {
		b.mu.Lock()
		from := b.entries.len()
		b.mu.Unlock()
		if from >= cp.Size {
			break
		}
		page, err := b.fetchEntries(ctx, from, 0)
		if err != nil {
			return err
		}
		if len(page) == 0 {
			return fmt.Errorf("the host serves no entries from %d, below its checkpoint's %d", from, cp.Size)
		}
		b.mu.Lock()
		for _, e := range page {
			if err = b.storeOnlyLocked(e, 0); err != nil {
				break
			}
		}
		b.persistLocked()
		b.mu.Unlock()
		if err != nil {
			return err
		}
	}
	b.mu.Lock()
	tick, err := b.newestMapTickLocked(cp.Size)
	if err == nil {
		b.catchPhaseLocked("snapshot", cp.Size, tick.Index)
	}
	b.mu.Unlock()
	if err != nil {
		return err
	}
	h, st, err := b.fetchSnapshot(ctx, tick, string(raw))
	if err != nil {
		return err
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := b.startFromLocked(h, st); err != nil {
		return err
	}
	b.catching = nil
	return nil
}

// fetchEntries reads a page of the host's log, of at most limit entries if limit is set.
func (b *Bridge) fetchEntries(ctx context.Context, from int64, limit int) ([]host.Entry, error) {
	path := "/entries?from=" + strconv.FormatInt(from, 10)
	if limit > 0 {
		path += "&limit=" + strconv.Itoa(limit)
	}
	resp, err := b.get(ctx, path)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("entries from %d: %s %s", from, resp.Status, strings.TrimSpace(string(body)))
	}
	var page []host.Entry
	return page, json.NewDecoder(resp.Body).Decode(&page)
}

// fetchFinal fetches the host's checkpoint until the witnesses have cosigned one, waiting a little for a checkpoint
// the witnesses haven't reached yet; a log too short to start from a snapshot needs none.
func (b *Bridge) fetchFinal(ctx context.Context) ([]byte, *tlog.Checkpoint, error) {
	b.mu.Lock()
	base, hostVKey := b.cfg.SwarmURL, b.cfg.HostVKey
	witnesses, quorum := b.witnessRuleLocked()
	b.mu.Unlock()
	if len(witnesses) == 0 {
		return nil, nil, fmt.Errorf("%w: the swarm names no witness to vouch for a snapshot", errNotFast)
	}
	var last error
	for try := 0; try < 20; try++ {
		if try > 0 {
			select {
			case <-ctx.Done():
				return nil, nil, ctx.Err()
			case <-time.After(500 * time.Millisecond):
			}
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/checkpoint", nil)
		if err != nil {
			return nil, nil, err
		}
		resp, err := b.do(b.client, req)
		if err != nil {
			last = err
			continue
		}
		raw, err := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
		resp.Body.Close()
		if err != nil || resp.StatusCode != http.StatusOK {
			last = fmt.Errorf("checkpoint: %s %v", resp.Status, err)
			continue
		}
		cp, err := tlog.ParseCheckpoint(raw, hostVKey, witnesses...)
		if err != nil {
			return nil, nil, fmt.Errorf("checkpoint: %w", err)
		}
		if b.cfg.FastStart != "on" && cp.Size <= b.fastAfter() {
			return nil, nil, fmt.Errorf("%w: the log holds %d entries", errNotFast, cp.Size)
		}
		if tlog.Cosigners(raw, witnesses) >= quorum {
			return raw, cp, nil
		}
		last = fmt.Errorf("the checkpoint at size %d isn't cosigned by %d witnesses yet", cp.Size, quorum)
	}
	return nil, nil, last
}

// storeOnlyLocked checks entry e as applyEntry does and stores it without applying it. Call with b.mu held.
func (b *Bridge) storeOnlyLocked(e host.Entry, line int64) error {
	if have := b.entries.len(); e.Index != have {
		return fmt.Errorf("entry %d out of order (have %d)", e.Index, have)
	}
	leaf := tlog.LeafFor(e.Message)
	if id := idOf(leaf); id != e.ID {
		return fmt.Errorf("entry %d: id %s doesn't match its bytes (%s)", e.Index, e.ID, id)
	}
	var m proto.Message
	if err := json.Unmarshal(e.Message, &m); err != nil {
		return err
	}
	if c, err := proto.Canonical(m); err != nil || string(c) != string(e.Message) {
		return fmt.Errorf("entry %d is not in canonical form", e.Index)
	}
	b.entries.add(e, line)
	b.tree.Add(leaf)
	b.noteFormLocked(e.Index, e.ID, m)
	return nil
}

// mapTick is what a rules-4 tick carries.
type mapTick struct {
	Round uint64 `json:"round"`
	Root  string `json:"root"`
}

// tickAtLocked reads entry i as a clock.tick carrying a state map root. Call with b.mu held.
func (b *Bridge) tickAtLocked(r *entryReader, i int64) (state.TickRef, string, bool) {
	e, err := r.entry(i)
	if err != nil {
		return state.TickRef{}, "", false
	}
	var m proto.Message
	if json.Unmarshal(e.Message, &m) != nil {
		return state.TickRef{}, "", false
	}
	a, ok := m.Action()
	var t mapTick
	if !ok || a.Kind != "clock.tick" || a.Decode(&t) != nil || !strings.HasPrefix(t.Root, "smt-sha256:") {
		return state.TickRef{}, "", false
	}
	return state.TickRef{Index: i, ID: e.ID, Round: t.Round}, t.Root, true
}

// newestMapTickLocked is the newest tick before size that carries a state map root. Call with b.mu held.
func (b *Bridge) newestMapTickLocked(size int64) (state.TickRef, error) {
	r := b.entries.reader(&b.tree)
	defer r.close()
	for i := size - 1; i > 0; i-- {
		if ref, _, ok := b.tickAtLocked(r, i); ok {
			return ref, nil
		}
	}
	return state.TickRef{}, fmt.Errorf("%w: no tick in the witnessed log carries a state map root", errNotFast)
}

// fetchSnapshot fetches the host's snapshot at tick and keeps it in snapshot.jsonl with the checkpoint that covers the
// tick, once its leaves make a state with the tick's root. A snapshot whose leaves don't is the host's fault, and
// raises an alarm.
func (b *Bridge) fetchSnapshot(ctx context.Context, tick state.TickRef, checkpoint string) (state.SnapshotHeader,
	*state.State, error) {
	var h state.SnapshotHeader
	b.mu.Lock()
	r := b.entries.reader(&b.tree)
	_, root, _ := b.tickAtLocked(r, tick.Index)
	r.close()
	b.mu.Unlock()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		b.swarmURL()+"/snapshot?tick="+strconv.FormatInt(tick.Index, 10), nil)
	if err != nil {
		return h, nil, err
	}
	resp, err := b.do(b.stream, req)
	if err != nil {
		return h, nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return h, nil, fmt.Errorf("snapshot of tick %d: %s %s", tick.Index, resp.Status, strings.TrimSpace(string(body)))
	}
	path := filepath.Join(b.Dir, snapshotFile)
	out, err := os.OpenFile(path+".tmp", os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return h, nil, err
	}
	defer out.Close()
	w := bufio.NewWriterSize(out, 64<<10)
	first := true
	h, st, err := state.ReadSnapshot(resp.Body, b.supports, func(line []byte) error {
		if !first {
			w.Write(line)
			return w.WriteByte('\n')
		}
		first = false
		var hh state.SnapshotHeader
		if err := json.Unmarshal(line, &hh); err != nil {
			return err
		}
		if hh.Tick != tick || hh.Root != root {
			return fmt.Errorf("the host served the snapshot of tick %+v at %s for tick %+v at %s", hh.Tick, hh.Root,
				tick, root)
		}
		hh.Checkpoint = checkpoint
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		return enc.Encode(hh)
	})
	var mismatch *state.SnapshotMismatch
	if errors.As(err, &mismatch) {
		b.mu.Lock()
		b.alarm(fmt.Sprintf("SNAPSHOT: the host served a snapshot of tick %d (witnessed root %s) whose leaves make a "+
			"state with root %s; refused, replaying the whole log instead", tick.Index, mismatch.Root, mismatch.Got))
		b.mu.Unlock()
	}
	if err != nil {
		return h, nil, err
	}
	if err := w.Flush(); err != nil {
		return h, nil, err
	}
	if err := out.Sync(); err != nil {
		return h, nil, err
	}
	if err := out.Close(); err != nil {
		return h, nil, err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return h, nil, err
	}
	h.Checkpoint = checkpoint
	return h, st, durable.SyncDir(b.Dir)
}

// checkSnapshotLocked checks what a snapshot rests on against the stored log: its checkpoint carries the host's
// signature and the witnesses' quorum, covers the tick and has the root of the stored entries, and entry tick.Index is
// a tick carrying the snapshot's root. Call with b.mu held.
func (b *Bridge) checkSnapshotLocked(h state.SnapshotHeader) error {
	witnesses, quorum := b.witnessRuleLocked()
	if len(witnesses) == 0 {
		return errors.New("no witness to vouch for the snapshot")
	}
	cp, err := tlog.ParseCheckpoint([]byte(h.Checkpoint), b.cfg.HostVKey, witnesses...)
	if err != nil {
		return fmt.Errorf("the snapshot's checkpoint: %w", err)
	}
	if tlog.Cosigners([]byte(h.Checkpoint), witnesses) < quorum {
		return errors.New("the snapshot's checkpoint isn't cosigned by the witnesses")
	}
	if cp.Size > b.tree.Size() || h.Tick.Index >= cp.Size || h.Tick.Index <= 0 {
		return fmt.Errorf("the checkpoint at size %d doesn't cover tick %d of the %d stored entries", cp.Size,
			h.Tick.Index, b.tree.Size())
	}
	root, err := b.tree.Root(cp.Size)
	if err != nil {
		return err
	}
	if root != cp.Root {
		b.forkSeen = true
		b.alarm(fmt.Sprintf("FORK: the host signed size %d with a root that doesn't match the entries it served", cp.Size))
		return errors.New("fork detected")
	}
	r := b.entries.reader(&b.tree)
	defer r.close()
	ref, tickRoot, ok := b.tickAtLocked(r, h.Tick.Index)
	if !ok || ref != h.Tick || tickRoot != h.Root {
		return fmt.Errorf("entry %d isn't the tick the snapshot names", h.Tick.Index)
	}
	return nil
}

// startFromLocked takes st, the state a checked snapshot makes, as the replica's, and replays the stored entries from
// its tick on, the tick first. Call with b.mu held.
func (b *Bridge) startFromLocked(h state.SnapshotHeader, st *state.State) error {
	if err := b.checkSnapshotLocked(h); err != nil {
		return err
	}
	r := b.entries.reader(&b.tree)
	defer r.close()
	m, err := r.decoded(h.Tick.Index)
	if err != nil {
		return err
	}
	if _, err := st.Tentative(h.Tick.Index, h.Tick.ID, m); err != nil {
		return fmt.Errorf("the snapshot's state refuses its own tick: %w", err)
	}
	st.Undo()
	b.st = st
	b.fast = &fastStart{tick: h.Tick, root: h.Root}
	b.tenureBase = b.exitBaseLocked(r, h.Tick.Index)
	for i := h.Tick.Index; i < b.entries.len(); i++ {
		e, err := r.entry(i)
		if err != nil {
			return err
		}
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			return err
		}
		if err := b.replayLocked(e, m, tlog.LeafFor(e.Message), 0, false); err != nil {
			return err
		}
	}
	b.log.Printf("fast start: state from the witnessed snapshot at entry %d (%s); replaying the %d entries before "+
		"it in the background", h.Tick.Index, h.Root, h.Tick.Index)
	return nil
}

// exitBaseLocked is where the host's tenure the tick belongs to began: the newest host.exit before it. Call with b.mu
// held.
func (b *Bridge) exitBaseLocked(r *entryReader, before int64) int64 {
	if b.st.Tenure == 0 {
		return 0
	}
	for i := before - 1; i > 0; i-- {
		if m, err := r.decoded(i); err == nil {
			if a, ok := m.Action(); ok && a.Kind == "host.exit" {
				return i
			}
		}
	}
	return 0
}

// loadFast restarts a fast start that snapshot.jsonl says was under way: it stores entries.jsonl without applying it,
// checks the snapshot again against it, and starts from it. It reports false, having changed nothing, when there is no
// snapshot; on any failure it replays the file in full, as a start without one does.
func (b *Bridge) loadFast() (bool, error) {
	path := filepath.Join(b.Dir, snapshotFile)
	os.Remove(path + ".tmp")
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) || b.cfg.FastStart == "off" {
		os.Remove(path)
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer f.Close()
	h, st, err := state.ReadSnapshot(f, b.supports, nil)
	if err == nil {
		_, err = b.entries.scan(-1, func(e host.Entry, line int64) error {
			if e.Index == 0 {
				return b.applyEntry(e, line)
			}
			b.mu.Lock()
			defer b.mu.Unlock()
			return b.storeOnlyLocked(e, line)
		})
	}
	if err == nil {
		b.mu.Lock()
		err = b.startFromLocked(h, st)
		b.mu.Unlock()
	}
	if err == nil {
		return true, nil
	}
	b.log.Printf("fast start: the snapshot kept from the last start doesn't hold (%v); replaying the log", err)
	os.Remove(path)
	b.mu.Lock()
	b.resetReplicaLocked()
	b.mu.Unlock()
	return true, b.loadEntries(-1)
}

// resetReplicaLocked empties the replica and what the bridge derives from replaying it, for a replay from the start.
// Call with b.mu held.
func (b *Bridge) resetReplicaLocked() {
	b.st, b.entries, b.tree, b.tenureBase, b.tenureBases = b.newState(), entryFile{path: b.entries.path}, tlog.Tree{}, 0, nil
	b.refused, b.frozen, b.upgrade, b.fraud, b.forkAt = nil, nil, "", nil, 0
	b.closedAt, b.exitState = nil, nil
	b.submittedAt, b.reviewTook, b.records, b.reports = nil, nil, nil, nil
	b.resetChallengesLocked()
	b.fast = nil
}

// replayAll replays what entries.jsonl holds into a fresh replica, after a fast start that stored entries but didn't
// finish. Entries a failed write kept in memory are applied after the file's. Call with catchMu held.
func (b *Bridge) replayAll() {
	b.mu.Lock()
	unsaved := append([]host.Entry(nil), b.entries.unsaved...)
	if b.entries.missing > 0 {
		unsaved = nil
	}
	b.resetReplicaLocked()
	b.mu.Unlock()
	if err := b.loadEntries(-1); err != nil {
		b.log.Printf("replaying entries.jsonl: %v", err)
	}
	for _, e := range unsaved {
		if err := b.applyEntry(e, 0); err != nil {
			b.log.Printf("replaying entries.jsonl: %v", err)
			break
		}
	}
}

// verifyLoop replays the history of a fast start in the background, whenever there is one to check.
func (b *Bridge) verifyLoop(ctx context.Context) {
	for ctx.Err() == nil {
		ch := b.changes()
		b.mu.Lock()
		f := b.fast
		b.mu.Unlock()
		if f != nil {
			if err := b.verifyHistory(ctx, f); err != nil && ctx.Err() == nil {
				b.log.Printf("fast start: replaying the history: %v (trying again)", err)
				select {
				case <-ctx.Done():
				case <-time.After(5 * time.Second):
				}
			}
			continue
		}
		select {
		case <-ctx.Done():
		case <-ch:
		}
	}
}

// verifyBatch is how many entries the background replay reads under the bridge's lock at a time.
const verifyBatch = 256

// verifyHistory replays the log from the genesis on a replica of its own, compares its root right before the tick the
// state started from with the snapshot's, and once it holds every entry the live replica does, takes its state and
// derived views in place of the live ones. It yields between batches, so the bridge's own work goes first.
func (b *Bridge) verifyHistory(ctx context.Context, f *fastStart) error {
	b.mu.Lock()
	// The replay's alarms are raised again on the live bridge when it takes the replica, so it logs nothing itself.
	sh := &Bridge{Dir: b.Dir, cfg: b.cfg, readOnly: true, readIdx: b.readIdx, supports: b.supports, fastTried: true,
		keepTicks: b.keepTicks,
		entries:   entryFile{path: b.entries.path}, changed: make(chan struct{}), log: log.New(io.Discard, "", 0)}
	b.mu.Unlock()
	sh.st = sh.newState()
	type stored struct {
		e    host.Entry
		line int64
	}
	var next int64
	checked, held := false, true
	check := func() {
		if checked || next != f.tick.Index {
			return
		}
		checked = true
		sh.mu.Lock()
		got := sh.st.Root()
		sh.mu.Unlock()
		if held = got == f.root; !held {
			b.mu.Lock()
			b.alarm(fmt.Sprintf("FRAUD: the tick at entry %d, which the witnesses cosigned, carries root %s, but "+
				"replaying the log gives %s: the host vouched for a state the rules don't give. The state started "+
				"from its snapshot is replaced by the full replay", f.tick.Index, f.root, got))
			b.mu.Unlock()
		}
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		b.mu.Lock()
		if b.fast != f {
			b.mu.Unlock()
			return nil
		}
		var batch []stored
		r := b.entries.reader(&b.tree)
		for i := next; i < b.entries.stored() && len(batch) < verifyBatch; i++ {
			e, err := r.entry(i)
			if err != nil {
				r.close()
				b.mu.Unlock()
				return err
			}
			end := b.entries.size
			if i+1 < b.entries.stored() {
				end = b.entries.offsets[i+1]
			}
			batch = append(batch, stored{e, end - b.entries.offsets[i]})
		}
		r.close()
		b.mu.Unlock()
		for _, s := range batch {
			check()
			if err := sh.applyEntry(s.e, s.line); err != nil {
				return fmt.Errorf("entry %d: %w", s.e.Index, err)
			}
			next++
			f.replayed.Store(next)
		}
		runtime.Gosched()
		if len(batch) > 0 {
			continue
		}
		// The stored entries are replayed: the rest, the few logged since and any a failed write keeps in memory,
		// with no new entry coming in, then the swap. Entries the file lost wait for the host to serve them again.
		if done, err := b.finishVerifyLocked(sh, f, &next, check, &held); done || err != nil {
			return err
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
}

// finishVerifyLocked replays on sh the entries past the stored ones and takes sh's replica, unless the file lacks
// entries it lost, which are fetched again first; done says it took it, or the fast start ended meanwhile.
func (b *Bridge) finishVerifyLocked(sh *Bridge, f *fastStart, next *int64, check func(), held *bool) (bool, error) {
	b.catchMu.Lock()
	defer b.catchMu.Unlock()
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.fast != f {
		return true, nil
	}
	if b.entries.missing > 0 || *next < b.entries.stored() {
		return false, nil
	}
	r := b.entries.reader(&b.tree)
	defer r.close()
	for ; *next < b.entries.len(); *next++ {
		e, err := r.entry(*next)
		if err != nil {
			return false, err
		}
		check()
		if err := sh.applyEntry(e, 0); err != nil {
			return false, fmt.Errorf("entry %d: %w", e.Index, err)
		}
	}
	check()
	b.takeReplicaLocked(sh, f, *held)
	return true, nil
}

// takeReplicaLocked puts the background replay's state and what it derived from the whole log in place of the live
// replica's. Call with catchMu and b.mu held.
func (b *Bridge) takeReplicaLocked(sh *Bridge, f *fastStart, held bool) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	same := sh.st.Root() == b.st.Root()
	b.st = sh.st
	b.refused, b.fraud, b.tenureBase, b.splitBy = sh.refused, sh.fraud, sh.tenureBase, sh.splitBy
	b.tenureBases = sh.tenureBases
	b.closedAt, b.exitState = sh.closedAt, nil
	b.submittedAt, b.reviewTook, b.records, b.autoSubmits = sh.submittedAt, sh.reviewTook, sh.records, sh.autoSubmits
	b.takeChallengesLocked(sh)
	b.reports = sh.reports
	b.forkSeen, b.forkAt = b.forkSeen || sh.forkSeen, sh.forkAt
	if sh.keyRotatedAt > b.keyRotatedAt {
		b.keyRotatedAt, b.keyRotatedBy = sh.keyRotatedAt, sh.keyRotatedBy
	}
	for t := range sh.released {
		if b.released == nil {
			b.released = map[string]bool{}
		}
		b.released[t] = true
	}
	for t, due := range sh.resubmits {
		if _, live := b.resubmits[t]; !live && due.at < f.tick.Index {
			if b.resubmits == nil {
				b.resubmits = map[string]*resubmitDue{}
			}
			b.resubmits[t] = due
		}
	}
	if sh.frozen != nil && b.frozen == nil {
		b.frozen, b.upgrade = sh.frozen, sh.upgrade
	}
	var inbox []note
	for _, n := range sh.inbox {
		if n.index < f.tick.Index && n.index > b.readIdx {
			inbox = append(inbox, n)
		}
	}
	for _, n := range b.inbox {
		if n.index >= f.tick.Index {
			inbox = append(inbox, n)
		}
	}
	b.inbox = collapseReports(inbox)
	for _, a := range sh.openAlarmsLocked() {
		if _, s, ok := strings.Cut(a, " "); ok {
			b.alarm(s)
		}
	}
	if !same && held {
		b.alarm("the full replay's state differs from the one started from the snapshot; the full replay's is kept")
	}
	b.fast = nil
	b.verified = &verifiedHistory{tick: f.tick.Index, held: held}
	os.Remove(filepath.Join(b.Dir, snapshotFile))
	if held {
		b.log.Printf("fast start: the history before entry %d replays to the snapshot's root; the state is the "+
			"full replay's", f.tick.Index)
	}
	close(b.changed)
	b.changed = make(chan struct{})
}
