package bridge

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// readLog returns the entries of a generated log file.
func readLog(t *testing.T, path string) []host.Entry {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var out []host.Entry
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var e host.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	return out
}

func genLog(t *testing.T, n int64, posts float64) (string, *loadLog) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "log.jsonl")
	g := newLoadLog(t, path, 7)
	g.genesis(5)
	g.grow(n, posts)
	return path, g
}

// collect gathers what EntriesUpTo yields, up to the error it ends on.
func collect(seq iter.Seq2[host.Entry, error]) ([]host.Entry, error) {
	var out []host.Entry
	for e, err := range seq {
		if err != nil {
			return out, err
		}
		out = append(out, e)
	}
	return out, nil
}

// The bridge reads entries back from entries.jsonl: they come back in the host's bytes, a restart rebuilds the
// index, and a line changed on disk is refused rather than served.
func TestEntriesReadBackFromTheFile(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 300)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range log[300:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if root, n := b.Root(); n != 400 || root != g.st.Root() {
		t.Fatalf("replica at %d entries, root %s; want 400, %s", n, root, g.st.Root())
	}
	check := func(b *Bridge) {
		t.Helper()
		got := b.Entries(0, 1000)
		if len(got) != len(log) {
			t.Fatalf("read back %d entries, want %d", len(got), len(log))
		}
		for i, e := range got {
			if !bytes.Equal(e.Raw, log[i].Message) {
				t.Fatalf("entry %d came back as other bytes", i)
			}
		}
		all, err := collect(b.EntriesUpTo(1000))
		if err != nil || len(all) != len(log) || all[399].ID != log[399].ID {
			t.Fatalf("EntriesUpTo: %d entries, %v", len(all), err)
		}
	}
	check(b)
	b.Close()
	b2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	check(b2)

	// A message posted to everyone reads back whole in the inbox and in the thread.
	var post *Item
	for _, it := range b2.Inbox(false) {
		if it.Kind == "msg.post" {
			post = &it
			break
		}
	}
	if post == nil || !strings.HasPrefix(post.Text, "status from ") || post.From == "" || post.Thread != g.st.SwarmID ||
		len(post.To) != 1 || post.To[0] != "*" || post.Why != "addressed to you" {
		t.Fatalf("inbox post read back as %+v", post)
	}
	if msgs := b2.Messages(g.st.SwarmID, 5); len(msgs) != 5 || msgs[4].Index != 399 {
		t.Fatalf("the last messages read back as %+v", msgs)
	}
	all, inThread := b2.Messages("", 200), b2.Messages(g.st.SwarmID, 200)
	if len(all) != 200 || len(inThread) != 200 || all[0].Index != inThread[0].Index {
		t.Fatalf("every message is in the swarm's thread, but %d came back for it and %d for none", len(inThread),
			len(all))
	}
	if other := b2.Messages("sha256:"+strings.Repeat("0", 64), 5); len(other) != 0 {
		t.Fatalf("a thread no message is in came back with %d", len(other))
	}

	// Change one message's text on disk, keeping the line valid JSON: the bridge no longer serves that entry.
	raw, _ := os.ReadFile(filepath.Join(dir, "entries.jsonl"))
	lines := bytes.SplitAfter(raw, []byte("\n"))
	target := -1
	for i := 350; i < len(lines) && target < 0; i++ {
		if bytes.Contains(lines[i], []byte("status from ")) {
			target = i
		}
	}
	lines[target] = bytes.Replace(lines[target], []byte("status from "), []byte("STATUS FROM "), 1)
	os.WriteFile(filepath.Join(dir, "entries.jsonl"), bytes.Join(lines, nil), 0o600)
	if got := b2.Entries(0, 1000); len(got) != target {
		t.Fatalf("Entries served %d entries past a line changed on disk at %d", len(got), target)
	}
	if _, err := collect(b2.EntriesUpTo(1000)); err == nil {
		t.Fatal("EntriesUpTo served a line changed on disk")
	}
	for _, m := range b2.Messages("", 100) {
		if m.Index == int64(target) {
			t.Fatal("Messages served a line changed on disk")
		}
	}
}

// A torn last line is cut off at start, and a write that fails keeps its entries in memory, where they are read,
// until the next write stores them after the whole lines.
func TestEntriesFileSurvivesTornAndFailedWrites(t *testing.T) {
	skipIfRoot(t)
	path, g := genLog(t, 300, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 200)
	file := filepath.Join(dir, "entries.jsonl")
	f, _ := os.OpenFile(file, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"index":200,"id":"sha256:00`)
	f.Close()
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if b.EntryCount() != 200 || len(readLog(t, file)) != 200 {
		t.Fatalf("after a torn line: %d entries replayed, %d lines kept", b.EntryCount(), len(readLog(t, file)))
	}
	stored := func() int64 {
		b.mu.Lock()
		defer b.mu.Unlock()
		return b.entries.stored()
	}
	os.Chmod(file, 0o400)
	for _, e := range log[200:250] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if n := stored(); n != 200 || len(b.Entries(0, 1000)) != 250 {
		t.Fatalf("with the file read-only: %d stored, %d readable; want 200 and 250", n, len(b.Entries(0, 1000)))
	}
	os.Chmod(file, 0o600)
	for _, e := range log[250:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := b.SyncEntries(); n != 300 || err != nil || len(readLog(t, file)) != 300 {
		t.Fatalf("after the file is writable again: %d stored, %d lines", n, len(readLog(t, file)))
	}
	b.Close()
	b2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if root, n := b2.Root(); n != 300 || root != g.st.Root() {
		t.Fatalf("reopened at %d entries, root %s", n, root)
	}
}

// TestEntriesAWriteRefusedAreStoredWithNoNewEntry checks that entries a write refused (a full disk) are stored once the
// file takes them again, on the checkpoint loop's pass, not only with the next entry. A crash soak's swarm went quiet
// right after a full disk: every replica held its last entry in memory only, the file one entry short of the log.
func TestEntriesAWriteRefusedAreStoredWithNoNewEntry(t *testing.T) {
	skipIfRoot(t)
	path, g := genLog(t, 220, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 200)
	file := filepath.Join(dir, "entries.jsonl")
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	os.Chmod(file, 0o400)
	for _, e := range log[200:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	os.Chmod(file, 0o600)
	if n := len(readLog(t, file)); n != 200 {
		t.Fatalf("with the file read-only: %d lines, want 200", n)
	}
	b.mu.Lock()
	b.storeUnsavedLocked()
	b.mu.Unlock()
	if n := len(readLog(t, file)); n != 220 {
		t.Fatalf("after a checkpoint pass with the file writable again: %d lines, want 220", n)
	}
}

// truncate, as an exit does, rebuilds the replica from the file's first entries, cuts the file there and returns
// the member's own messages from after them.
func TestTruncateRebuildsFromTheFile(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 400)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, e := range log[250:] {
		var m proto.Message
		json.Unmarshal(e.Message, &m)
		if meta, _ := m.SwarmMeta(); meta.Author == "load-0" {
			want = append(want, e.ID)
		}
	}
	mine := b.truncate(250, nil)
	if len(mine) != len(want) || len(want) == 0 {
		t.Fatalf("truncate returned %d own messages, want %d", len(mine), len(want))
	}
	for i, m := range mine {
		if id, _, _ := proto.ID(m); id != want[i] {
			t.Fatalf("own message %d is %s, want %s", i, id, want[i])
		}
	}
	if root, n := b.Root(); n != 250 || root != rootAt(t, path, 250) {
		t.Fatalf("after truncate: %d entries, root %s", n, root)
	}
	if lines := readLog(t, filepath.Join(dir, "entries.jsonl")); len(lines) != 250 {
		t.Fatalf("entries.jsonl holds %d lines after truncate, want 250", len(lines))
	}
	for _, it := range b.Inbox(false) {
		if it.Index >= 250 {
			t.Fatalf("an inbox item from after the base stayed: %+v", it)
		}
	}
	for _, e := range log[250:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if root, n := b.Root(); n != 400 || root != g.st.Root() {
		t.Fatalf("caught up again to %d entries, root %s", n, root)
	}
}

// LogRootAt gives the root of each prefix the replica holds, as a tree of those entries alone has it, and none past
// them, also after an exit's cut.
func TestLogRootAtAnySizeHeld(t *testing.T) {
	path, g := genLog(t, 300, 0.5)
	b, err := Open(loadMembership(t, path, g, 300))
	if err != nil {
		t.Fatal(err)
	}
	var leaves [][]byte
	for _, e := range readLog(t, path) {
		leaves = append(leaves, tlog.LeafFor(e.Message))
	}
	check := func(held int64) {
		t.Helper()
		for _, n := range []int64{1, 2, 127, 128, 250, 251, 300} {
			h, err := tlog.TreeRoot(leaves[:n])
			if err != nil {
				t.Fatal(err)
			}
			got, ok := b.LogRootAt(n)
			if ok != (n <= held) || ok && got != base64.StdEncoding.EncodeToString(h[:]) {
				t.Fatalf("holding %d entries, the root at %d: %q %v", held, n, got, ok)
			}
		}
		for _, n := range []int64{-1, 0, held + 1} {
			if got, ok := b.LogRootAt(n); ok || got != "" {
				t.Fatalf("holding %d entries, a root at %d: %q", held, n, got)
			}
		}
	}
	check(300)
	b.truncate(250, nil)
	check(250)
}

// Entries a failed write left out of the file before an exit's base are replayed in the rebuild from memory, and
// stored once the file takes writes again.
func TestTruncateKeepsUnsavedEntriesBeforeTheBase(t *testing.T) {
	skipIfRoot(t)
	path, g := genLog(t, 300, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 200)
	file := filepath.Join(dir, "entries.jsonl")
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	os.Chmod(file, 0o400)
	for _, e := range log[200:300] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	b.truncate(250, nil)
	if root, n := b.Root(); n != 250 || root != rootAt(t, path, 250) {
		t.Fatalf("after a rewind over unsaved entries: %d entries, root %s", n, root)
	}
	got := b.Entries(0, 1000)
	if len(got) != 250 {
		t.Fatalf("read back %d entries, want 250", len(got))
	}
	for i := range got {
		if !bytes.Equal(got[i].Raw, log[i].Message) {
			t.Fatalf("entry %d differs", i)
		}
	}
	os.Chmod(file, 0o600)
	for _, e := range log[250:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	if n := len(readLog(t, file)); n != 300 {
		t.Fatalf("entries.jsonl holds %d lines, want 300", n)
	}
	b.Close()
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if root, n := again.Root(); n != 300 || root != g.st.Root() {
		t.Fatalf("reopened at %d entries, root %s", n, root)
	}
}

// An exit rewinds the replica to the base. What the agent read past it was the old host's log; the new host's
// entries at those indexes are new and reach the inbox. They used to be dropped as read, up to the old read mark.
func TestTruncateKeepsTheNewHostsEntriesUnread(t *testing.T) {
	path, g := genLog(t, 400, 0.6)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 400)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	read := b.Inbox(true)
	if len(read) == 0 || read[len(read)-1].Index < 300 {
		t.Fatalf("read %d items, the last at %v", len(read), read)
	}
	b.truncate(250, nil)
	for _, e := range log[250:] { // the new host's log from the base; here the same entries
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	unread := b.Inbox(false)
	if len(unread) == 0 || unread[0].Index < 250 {
		t.Fatalf("after the exit, %d unread items from %v", len(unread), unread)
	}
	b.Close()
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer again.Close()
	if n := len(again.Inbox(false)); n != len(unread) {
		t.Fatalf("a restart shows %d unread items, before it %d", n, len(unread))
	}
}

// Items read are dropped, and a restart keeps only those after the last one read.
func TestInboxKeepsOnlyUnreadItems(t *testing.T) {
	path, g := genLog(t, 300, 0.6)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 200)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	first := b.Inbox(true)
	if len(first) == 0 || b.Status()["unread"] != 0 || len(b.inbox) != 0 {
		t.Fatalf("read %d items; unread then %v, %d kept", len(first), b.Status()["unread"], len(b.inbox))
	}
	for _, e := range log[200:] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	later := b.Inbox(false)
	if len(later) == 0 || later[0].Index <= first[len(first)-1].Index || b.Status()["unread"] != len(later) {
		t.Fatalf("after more entries: %d unread from %v; status says %v", len(later), later, b.Status()["unread"])
	}
	b.Close()
	b2, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	again := b2.Inbox(false)
	if len(again) != len(later) || len(b2.inbox) != len(later) {
		t.Fatalf("a restart shows %d unread and keeps %d, want %d", len(again), len(b2.inbox), len(later))
	}
	for i := range again {
		if again[i].Index != later[i].Index || again[i].Text != later[i].Text || again[i].Why != later[i].Why {
			t.Fatalf("item %d after a restart: %+v, before: %+v", i, again[i], later[i])
		}
	}
}

func skipIfRoot(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes to read-only files")
	}
}

// serveLog answers /entries from a generated log, as its host would, or skip entries further on.
func serveLog(t *testing.T, log []host.Entry, skip int) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from, _ := strconv.Atoi(r.URL.Query().Get("from"))
		from += skip
		page := []host.Entry{}
		for i := from; i < len(log) && len(page) < 1000; i++ {
			page = append(page, log[i])
		}
		enc := json.NewEncoder(w)
		enc.SetEscapeHTML(false)
		enc.Encode(page)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// A stored line found changed on disk is cut off with the lines after it, which the bridge fetches from the host
// again, checks against its tree and stores again, entries it took meanwhile after them; it says so with an alarm
// that resolves once the file is whole. The bridge used to read its views short until a restart.
func TestDamagedLineIsFetchedAgain(t *testing.T) {
	path, g := genLog(t, 450, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 300)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	for _, e := range log[300:400] {
		if err := b.applyEntry(e, 0); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(dir, "entries.jsonl")
	raw, _ := os.ReadFile(file)
	lines := bytes.SplitAfter(raw, []byte("\n"))
	target := -1
	for i := 350; i < len(lines) && target < 0; i++ {
		if bytes.Contains(lines[i], []byte("status from ")) {
			target = i
		}
	}
	lines[target] = bytes.Replace(lines[target], []byte("status from "), []byte("STATUS FROM "), 1)
	os.WriteFile(file, bytes.Join(lines, nil), 0o600)
	if got := len(b.Entries(0, 1000)); got != target {
		t.Fatalf("served %d entries past a line changed on disk at %d", got, target)
	}
	b.catchMu.Lock()
	b.mu.Lock()
	b.repairLocked()
	b.mu.Unlock()
	b.catchMu.Unlock()
	if n := len(readLog(t, file)); n != target {
		t.Fatalf("entries.jsonl holds %d lines after the cut, want %d", n, target)
	}
	if err := b.applyEntry(log[400], 0); err != nil { // an entry that arrives while the file lacks some before it
		t.Fatal(err)
	}
	if open := b.Status()["open_alarms"].([]string); len(open) != 1 || !strings.Contains(open[0], "changed on disk") {
		t.Fatalf("open alarms after the cut: %v", open)
	}

	b.SetSwarmURL(serveLog(t, log, 1)) // a host that skips the entry asked for
	if err := b.catchUp(context.Background()); err == nil || b.storedCount() != int64(target) {
		t.Fatalf("a page that doesn't start with the lost entry filled the file to %d (%v)", b.storedCount(), err)
	}
	b.SetSwarmURL(serveLog(t, log, 0))
	if err := b.catchUp(context.Background()); err != nil {
		t.Fatal(err)
	}
	if root, n := b.Root(); n != 450 || root != g.st.Root() {
		t.Fatalf("after fetching again: %d entries, root %s", n, root)
	}
	stored := readLog(t, file)
	if len(stored) != 450 {
		t.Fatalf("entries.jsonl holds %d lines, want 450", len(stored))
	}
	for i, e := range b.Entries(0, 1000) {
		if !bytes.Equal(e.Raw, log[i].Message) || !bytes.Equal(stored[i].Message, log[i].Message) {
			t.Fatalf("entry %d differs after fetching it again", i)
		}
	}
	if open := b.Status()["open_alarms"].([]string); len(open) != 0 {
		t.Fatalf("alarms still open once the file is whole: %v", open)
	}
	if all := b.Status()["alarms"].([]string); len(all) != 1 {
		t.Fatalf("alarms: %v", all)
	}
}

// EntriesUpTo, which a standby's takeover streams into its host, holds a batch of the log at a time, never the whole
// of it, and leaves b.mu free between batches. It used to return every entry at once, with b.mu held.
func TestEntriesUpToStreams(t *testing.T) {
	path, g := genLog(t, 4000, 0.8)
	log := readLog(t, path)
	dir := loadMembership(t, path, g, 4000)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	size := fileSize(t, path)
	base := heapInUse()
	var most uint64
	n := 0
	for e, err := range b.EntriesUpTo(4000) {
		if err != nil {
			t.Fatal(err)
		}
		if e.Index != int64(n) || e.ID != log[n].ID || !bytes.Equal(e.Message, log[n].Message) {
			t.Fatalf("entry %d came back as entry %d, %s", n, e.Index, e.ID)
		}
		if !b.mu.TryLock() {
			t.Fatal("b.mu is held while an entry is handed over")
		}
		b.mu.Unlock()
		if n%500 == 0 {
			if h := heapInUse(); h > base {
				most = max(most, h-base)
			}
		}
		n++
	}
	if n != 4000 {
		t.Fatalf("yielded %d entries, want 4000", n)
	}
	if most > uint64(size)/4 {
		t.Fatalf("held up to %d bytes while streaming a %d-byte log", most, size)
	}
	n = 0
	for range b.EntriesUpTo(4000) {
		if n++; n == 300 {
			break
		}
	}
	if got, _ := collect(b.EntriesUpTo(5000)); len(got) != 4000 {
		t.Fatalf("asked past the log, yielded %d of its 4000 entries", len(got))
	}
}

// A reader reads the file a block at a time in the direction a view walks. Every entry reads back as stored walking
// forward, backward and jumping about, with blocks smaller than one line, a few lines long, and the default.
func TestReaderReadsAheadEitherWay(t *testing.T) {
	path, g := genLog(t, 1200, 0.5)
	log := readLog(t, path)
	b, err := Open(loadMembership(t, path, g, int64(len(log))))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	n := len(log)
	var forward, backward, jumps []int64
	for i := range n {
		forward = append(forward, int64(i))
		backward = append(backward, int64(n-1-i))
		jumps = append(jumps, int64((i*389)%n))
	}
	defer func(was int64) { readAhead = was }(readAhead)
	for _, block := range []int64{1, 700, 64 << 10} {
		readAhead = block
		for name, order := range map[string][]int64{"forward": forward, "backward": backward, "jumping": jumps} {
			b.mu.Lock()
			r := b.entries.reader(&b.tree)
			for _, i := range order {
				e, err := r.entry(i)
				if err != nil || !bytes.Equal(e.Message, log[i].Message) {
					r.close()
					b.mu.Unlock()
					t.Fatalf("%s with %d-byte blocks: entry %d: %v", name, block, i, err)
				}
			}
			r.close()
			b.mu.Unlock()
		}
	}
}

// The views decode each message once, into what they show. They show exactly what decoding the line, then its
// message, then the message's metadata and action did: every inbox item's and every message's fields, the files the
// entries name, and the entries, for a generated log that ends with votes on a proposal too young to show its tally.
func TestViewsShowWhatDecodingWholeShowed(t *testing.T) {
	path, g := genLog(t, 2080, 0.66)
	log := readLog(t, path)
	b, err := Open(loadMembership(t, path, g, int64(len(log))))
	if err != nil {
		t.Fatal(err)
	}
	defer b.Close()
	whole := func(i int64) (proto.Message, proto.Meta, error) {
		var m proto.Message
		err := json.Unmarshal(log[i].Message, &m)
		meta, _ := m.SwarmMeta()
		return m, meta, err
	}
	const hidden = "(the reason shows with the tally, once the proposal has been open its minimum time)"

	b.mu.Lock()
	var items []Item
	for _, n := range b.inbox {
		if n.index <= b.readIdx {
			continue
		}
		it := Item{Index: n.index, Kind: n.kind, Task: n.task, Why: n.why}
		if m, meta, err := whole(n.index); n.kind != goalChanged && err == nil {
			it.From = meta.Author
			if n.kind != "" {
				if t := b.st.Tasks[n.task]; t != nil {
					it.Thread = t.Thread
				}
			} else {
				a, _ := m.Action()
				it.Kind, it.To, it.Thread, it.Text = a.Kind, meta.To, m.ContextID, clip(m.Text(), 2000)
			}
		}
		if m := b.st.Members[it.From]; m != nil && m.Removed {
			it.AuthorRemoved = true
			it.Why += " (its author was later removed from the swarm by vote)"
		}
		items = append(items, it)
	}
	messages := func(thread string, limit int) []Item {
		out := []Item{}
		for i := int64(len(log)) - 1; i >= 0 && len(out) < limit; i-- {
			m, meta, err := whole(i)
			if err != nil {
				continue
			}
			a, ok := m.Action()
			if !ok || a.Kind == "clock.tick" || thread != "" && m.ContextID != thread {
				continue
			}
			text := clip(m.Text(), 2000)
			if b.voteReasonHiddenLocked(m, meta.Author) {
				text = hidden
			}
			out = append(out, Item{Index: i, Kind: a.Kind, From: meta.Author, To: meta.To, Thread: m.ContextID,
				Text: text})
		}
		slices.Reverse(out)
		return out
	}
	threads := []string{"", g.st.SwarmID, "sha256:" + strings.Repeat("0", 64)}
	for _, id := range sortedIDs(g.st.Tasks)[:3] {
		threads = append(threads, g.st.Tasks[id].Thread)
	}
	wantMessages := map[string][]Item{}
	for _, thread := range threads {
		wantMessages[thread] = messages(thread, len(log))
	}
	var files []string
	for i := range int64(len(log)) {
		m, _, _ := whole(i)
		files = append(files, state.NamedFiles(m)...)
	}
	b.mu.Unlock()

	kinds := map[string]int{}
	for _, it := range items {
		kinds[it.Kind]++
	}
	if len(items) < 500 || kinds["msg.post"] == 0 || len(kinds) < 3 {
		t.Fatalf("the generated inbox is too plain to compare: %d items, kinds %v", len(items), kinds)
	}
	if got := b.Inbox(false); !reflect.DeepEqual(got, items) {
		for k := range min(len(got), len(items)) {
			if !reflect.DeepEqual(got[k], items[k]) {
				t.Fatalf("inbox item %d is %+v, decoding whole showed %+v", k, got[k], items[k])
			}
		}
		t.Fatalf("the inbox has %d items, decoding whole showed %d", len(got), len(items))
	}
	shown := 0
	for _, thread := range threads {
		want := wantMessages[thread]
		if got := b.Messages(thread, len(log)); !reflect.DeepEqual(got, want) {
			t.Fatalf("Messages(%q): %d items, decoding whole showed %d, or other fields", thread, len(got), len(want))
		}
		for _, it := range want {
			if it.Text == hidden {
				shown++
			}
		}
	}
	if shown == 0 {
		t.Fatal("no vote's reason was hidden, so that path wasn't compared")
	}
	named, err := b.NamedFiles(0, int64(len(log)))
	var got []string
	for _, f := range named {
		got = append(got, f.Digest)
	}
	if err != nil || !slices.Equal(got, files) || len(files) == 0 {
		t.Fatalf("NamedFiles: %d files (%v), decoding whole named %d", len(got), err, len(files))
	}
	all, err := collect(b.EntriesUpTo(int64(len(log))))
	if err != nil || !reflect.DeepEqual(all, log) {
		t.Fatalf("EntriesUpTo: %d entries (%v), the log holds %d, or other bytes", len(all), err, len(log))
	}
}

// Messages the one pass doesn't decode as the rules read them show what decoding them whole shows: the author is the
// one under the swarm extension's own key, never under a key that differs from it only in case.
func TestShownMessagesOfOtherShapes(t *testing.T) {
	key := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	shapes := map[string]func(m *proto.Message){
		"as signed": func(m *proto.Message) {},
		"another key in the extension's in other case": func(m *proto.Message) {
			m.Metadata[strings.ToLower(proto.ExtURI)] = json.RawMessage(`{"author":"mallory","to":["*"]}`)
		},
		"only a key in the extension's in other case": func(m *proto.Message) {
			m.Metadata[strings.ToUpper(proto.ExtURI)] = m.Metadata[proto.ExtURI]
			delete(m.Metadata, proto.ExtURI)
		},
		"another metadata value that isn't an object": func(m *proto.Message) {
			m.Metadata["trace"] = json.RawMessage(`"abc"`)
		},
		"an author that isn't a string": func(m *proto.Message) {
			m.Metadata[proto.ExtURI] = json.RawMessage(`{"author":5,"to":["bob"]}`)
		},
		"a data part that isn't an object, before the action": func(m *proto.Message) {
			m.Parts = append([]proto.Part{{Data: json.RawMessage(`[1]`)}}, m.Parts...)
		},
		"a kind that isn't a string, before the action": func(m *proto.Message) {
			m.Parts = append([]proto.Part{{Data: json.RawMessage(`{"oas":5}`)}}, m.Parts...)
		},
		"data without a kind, and text in three parts": func(m *proto.Message) {
			m.Parts = append([]proto.Part{{Data: json.RawMessage(`{"x":1}`)}, {Text: "one"}, {Text: ""}},
				append(m.Parts, proto.Part{Text: "three"})...)
		},
		"text and data in one part": func(m *proto.Message) {
			m.Parts = []proto.Part{{Text: "both", Data: json.RawMessage(`{"oas":"msg.post"}`)}}
		},
		"no parts": func(m *proto.Message) { m.Parts = nil },
	}
	f := &entryFile{}
	for name, change := range shapes {
		m, err := proto.NewMessage("thread", map[string]any{"oas": "msg.post"}, "hello")
		if err != nil {
			t.Fatal(err)
		}
		if err := proto.Sign(&m, proto.Meta{Swarm: "s", Author: "ann", N: 1, To: []string{"bob"}}, key); err != nil {
			t.Fatal(err)
		}
		change(&m)
		raw, err := proto.Canonical(m)
		if err != nil {
			t.Fatal(err)
		}
		f.unsaved = append(f.unsaved, host.Entry{Index: int64(len(f.unsaved)), Message: raw})
		want, err := shownWhole(raw)
		if err != nil {
			t.Fatal(err)
		}
		r := f.reader(&tlog.Tree{})
		got, err := r.shown(int64(len(f.unsaved) - 1))
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: shown as %+v (%v), whole as %+v", name, got, err, want)
		}
		if strings.Contains(name, "other case") && got.Author == "mallory" {
			t.Errorf("%s: shown as from the author under the key in other case", name)
		}
	}
	r := f.reader(&tlog.Tree{})
	for i := range int64(len(f.unsaved)) {
		got, err := r.shown(i)
		want, _ := shownWhole(f.unsaved[i].Message)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("entry %d read after others: shown as %+v (%v), whole as %+v", i, got, err, want)
		}
	}
}

// A stored line must be the very line the bridge wrote: the same entry in other JSON (a space, another key order) is
// refused like a changed line.
func TestReformattedLineIsRefused(t *testing.T) {
	path, g := genLog(t, 300, 0.5)
	log := readLog(t, path)
	for name, reformat := range map[string]func(line []byte) []byte{
		"a space": func(line []byte) []byte { return bytes.Replace(line, []byte(`"id":`), []byte(`"id": `), 1) },
		"another key order": func(line []byte) []byte {
			var e host.Entry
			json.Unmarshal(line, &e)
			return fmt.Appendf(nil, `{"id":%q,"index":%d,"message":%s}`+"\n", e.ID, e.Index, e.Message)
		},
	} {
		dir := loadMembership(t, path, g, int64(len(log)))
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, "entries.jsonl")
		raw, _ := os.ReadFile(file)
		lines := bytes.SplitAfter(raw, []byte("\n"))
		lines[250] = reformat(lines[250])
		os.WriteFile(file, bytes.Join(lines, nil), 0o600)
		if got := b.Entries(0, 1000); len(got) != 250 {
			t.Errorf("%s: Entries served %d entries past a reformatted line at 250", name, len(got))
		}
		b.Close()
	}
}

// A page of entries that reaches the size the host read it at (OAS-Log-Size) ends a catch-up: the bridge doesn't ask
// again for the empty page that says it is caught up, which in a large swarm was half of every member's requests and
// half the host's. From a host that doesn't send the size, or sends one that doesn't parse, it asks as before.
func TestACatchUpEndsAtTheHostsSize(t *testing.T) {
	path, g := genLog(t, 450, 0.5)
	log := readLog(t, path)
	for _, header := range []string{"450", "", "x"} {
		sized := header == "450"
		dir := loadMembership(t, path, g, 300)
		b, err := Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		var gets atomic.Int64
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gets.Add(1)
			from, _ := strconv.Atoi(r.URL.Query().Get("from"))
			page := []host.Entry{}
			for i := from; i < len(log) && len(page) < 1000; i++ {
				page = append(page, log[i])
			}
			if header != "" {
				w.Header().Set("OAS-Log-Size", header)
			}
			enc := json.NewEncoder(w)
			enc.SetEscapeHTML(false)
			enc.Encode(page)
		}))
		b.SetSwarmURL(srv.URL)
		if err := b.catchUp(context.Background()); err != nil {
			t.Fatal(err)
		}
		want := int64(2)
		if sized {
			want = 1
		}
		if root, n := b.Root(); n != 450 || root != g.st.Root() || gets.Load() != want {
			t.Fatalf("OAS-Log-Size %q: %d entries, root %s, %d requests; want 450, %s, %d", header, n, root, gets.Load(),
				g.st.Root(), want)
		}
		srv.Close()
		b.Close()
	}
}
