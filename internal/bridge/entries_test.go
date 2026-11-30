package bridge

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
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
	dir := loadMembership(t, path, g.st.SwarmID, 300)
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
	dir := loadMembership(t, path, g.st.SwarmID, 200)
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

// truncate, as an exit does, rebuilds the replica from the file's first entries, cuts the file there and returns
// the member's own messages from after them.
func TestTruncateRebuildsFromTheFile(t *testing.T) {
	path, g := genLog(t, 400, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g.st.SwarmID, 400)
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
	mine := b.truncate(250)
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

// Entries a failed write left out of the file before an exit's base are replayed in the rebuild from memory, and
// stored once the file takes writes again.
func TestTruncateKeepsUnsavedEntriesBeforeTheBase(t *testing.T) {
	skipIfRoot(t)
	path, g := genLog(t, 300, 0.5)
	log := readLog(t, path)
	dir := loadMembership(t, path, g.st.SwarmID, 200)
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
	b.truncate(250)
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
	dir := loadMembership(t, path, g.st.SwarmID, 400)
	b, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	read := b.Inbox(true)
	if len(read) == 0 || read[len(read)-1].Index < 300 {
		t.Fatalf("read %d items, the last at %v", len(read), read)
	}
	b.truncate(250)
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
	dir := loadMembership(t, path, g.st.SwarmID, 200)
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
	dir := loadMembership(t, path, g.st.SwarmID, 300)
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
	dir := loadMembership(t, path, g.st.SwarmID, 4000)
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
	b, err := Open(loadMembership(t, path, g.st.SwarmID, int64(len(log))))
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
