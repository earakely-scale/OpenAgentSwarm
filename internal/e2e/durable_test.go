package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

type summary struct {
	Entries int64  `json:"entries"`
	Root    string `json:"root"`
}

func getSummary(t *testing.T, swarmURL string) summary {
	t.Helper()
	resp, err := http.Get(swarmURL + "/summary")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s summary
	json.NewDecoder(resp.Body).Decode(&s)
	return s
}

func post(b *bridge.Bridge, text string) (bridge.Result, error) {
	return b.Send(context.Background(), map[string]any{"oas": "msg.post"}, text, nil, "")
}

// collect gathers what a bridge's EntriesUpTo yields, up to the error it ends on.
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

func skipAsRoot(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes through the read-only folders these tests use to fail a write")
	}
}

// A write the host can't make, as on a full disk, must leave its replica as its log is. It used to apply the entry to
// its replica before writing it, so the replica kept an entry the log never got: the author's next message was refused
// as out of chain, and the host's root parted from every bridge's.
func TestHostKeepsItsReplicaWhenAWriteFails(t *testing.T) {
	skipAsRoot(t)
	hostKey, founderKey := proto.NewKey(), proto.NewKey()
	drandURL := fakeDrand(t)
	r := startHost(t, t.TempDir(), hostKey, drandURL, "", "")
	url, id := createSwarm(t, r, founderKey)
	b := member(t, url, id, "founder", founderKey, r.url, "")
	if _, err := post(b, "first"); err != nil {
		t.Fatal(err)
	}
	before := getSummary(t, url)
	msgs := filepath.Join(r.dir, "swarms", "integrity", "msgs")
	if err := os.Chmod(msgs, 0o500); err != nil {
		t.Fatal(err)
	}
	if _, err := post(b, "lost to the disk"); err == nil {
		t.Fatal("the host logged a message it couldn't write")
	}
	os.Chmod(msgs, 0o755)
	if after := getSummary(t, url); after != before {
		t.Fatalf("a failed write changed the host's replica: %+v, before %+v", after, before)
	}
	if _, err := post(b, "after the disk came back"); err != nil {
		t.Fatalf("the host refuses the author's next message: %v", err)
	}
	sum := getSummary(t, url)
	if root := b.Status()["root"]; root != sum.Root {
		t.Fatalf("the host's root %s isn't the bridge's %s", sum.Root, root)
	}
	revived := startHost(t, r.dir, hostKey, drandURL, "", "")
	if again := getSummary(t, revived.url+"/s/integrity"); again != sum {
		t.Fatalf("restarted, the host holds %+v, before %+v", again, sum)
	}
}

// The host keeps no copy of its entries in memory: it serves them from its msgs folder, so a restarted host serves
// the same bytes, and a message file changed on disk is never served; the host stops before it.
func TestHostServesEntriesFromItsFolder(t *testing.T) {
	hostKey, founderKey := proto.NewKey(), proto.NewKey()
	drandURL := fakeDrand(t)
	r := startHost(t, t.TempDir(), hostKey, drandURL, "", "")
	url, id := createSwarm(t, r, founderKey)
	b := member(t, url, id, "founder", founderKey, r.url, "")
	for _, text := range []string{"one", "two <&> three", "four"} {
		if _, err := post(b, text); err != nil {
			t.Fatal(err)
		}
	}
	served := func(swarmURL string) []host.Entry {
		t.Helper()
		resp, err := http.Get(swarmURL + "/entries?from=0")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out []host.Entry
		if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	n := getSummary(t, url).Entries
	replayed, err := collect(b.EntriesUpTo(n))
	if err != nil {
		t.Fatal(err)
	}
	same := func(got []host.Entry) {
		t.Helper()
		if len(got) != len(replayed) {
			t.Fatalf("the host served %d entries, the bridge replayed %d", len(got), len(replayed))
		}
		for i, e := range got {
			if e.Index != int64(i) || e.ID != replayed[i].ID || !bytes.Equal(e.Message, replayed[i].Message) {
				t.Fatalf("entry %d served as %s, replayed as %s", i, e.ID, replayed[i].ID)
			}
		}
	}
	same(served(url))
	revived := startHost(t, r.dir, hostKey, drandURL, "", "")
	same(served(revived.url + "/s/integrity"))

	k := len(replayed) - 1 // the post "four"
	file := filepath.Join(r.dir, "swarms", "integrity", "msgs", strings.TrimPrefix(replayed[k].ID, "sha256:"))
	raw, _ := os.ReadFile(file)
	if !bytes.Contains(raw, []byte("four")) {
		t.Fatalf("entry %d isn't the last post: %s", k, raw)
	}
	if err := os.WriteFile(file, bytes.Replace(raw, []byte("four"), []byte("FOUR"), 1), 0o644); err != nil {
		t.Fatal(err)
	}
	// An entry it can't read is an error, never a short page, which a member would take for caught up.
	for _, from := range []int{0, k} {
		resp, err := http.Get(fmt.Sprintf("%s/s/integrity/entries?from=%d", revived.url, from))
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if resp.StatusCode != http.StatusInternalServerError {
			t.Fatalf("with entry %d's file changed on disk, entries from %d answered %s: %s", k, from, resp.Status, body)
		}
	}
	// A newcomer's bridge isn't caught up there: it used to acknowledge the goal it joined under from a partial
	// replica, and judge the first-vote rule on it.
	nb := member(t, revived.url+"/s/integrity", id, "founder", founderKey, revived.url, "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); nb.Follow(ctx) }()
	time.Sleep(1500 * time.Millisecond)
	cancel()
	<-done
	if n, acked := nb.EntryCount(), nb.Config().GoalAcked; n > int64(k) || acked != 0 {
		t.Fatalf("a bridge reading the host's entries replayed %d of them and acknowledged goal version %d", n, acked)
	}
}

// A host stopped while creating a swarm, before the genesis reached the log, used to come back serving an empty swarm
// under the name, which then could never be created.
func TestHostForgetsACreateThatNeverLogged(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "swarms", "integrity", "log"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "swarms", "integrity", "log", "leaves"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := startHost(t, dir, proto.NewKey(), fakeDrand(t), "", "")
	createSwarm(t, r, proto.NewKey())
}

// entries.jsonl is a cache of the log. A line a crash or a full disk cut short must not stay in the middle of it: the
// bridge used to append after the torn line, so every restart stopped there, fetched the rest again and appended it
// once more.
func TestBridgeEntriesFileStaysWhole(t *testing.T) {
	skipAsRoot(t)
	founderKey := proto.NewKey()
	r := startHost(t, t.TempDir(), proto.NewKey(), fakeDrand(t), "", "")
	url, id := createSwarm(t, r, founderKey)
	b := member(t, url, id, "founder", founderKey, r.url, "")
	for _, text := range []string{"one", "two"} {
		if _, err := post(b, text); err != nil {
			t.Fatal(err)
		}
	}
	path := filepath.Join(b.Dir, "entries.jsonl")
	checkFile := func(want int64) {
		t.Helper()
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		lines := bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
		if int64(len(lines)) != want || !bytes.HasSuffix(raw, []byte("\n")) {
			t.Fatalf("entries.jsonl holds %d lines, want %d whole ones:\n%s", len(lines), want, raw)
		}
		for i, l := range lines {
			var e host.Entry
			if err := json.Unmarshal(l, &e); err != nil || e.Index != int64(i) {
				t.Fatalf("line %d isn't entry %d: %s", i, i, l)
			}
		}
	}
	n := getSummary(t, url).Entries
	checkFile(n)

	f, _ := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"index":4,"id":"sha256:00`)
	f.Close()
	b.Close()
	b2, err := bridge.Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	checkFile(n)
	if _, err := post(b2, "three"); err != nil {
		t.Fatal(err)
	}
	n = getSummary(t, url).Entries
	checkFile(n)

	// A write that fails leaves the file whole, and the next one stores what it missed.
	os.Chmod(path, 0o400)
	b2.Close()
	b3, err := bridge.Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := post(b3, "four"); err != nil {
		t.Fatal(err)
	}
	checkFile(n)
	os.Chmod(path, 0o600)
	if _, err := post(b3, "five"); err != nil {
		t.Fatal(err)
	}
	checkFile(getSummary(t, url).Entries)
}

// A message on the relay waiting for the host is resent after the bridge restarts. A restarted bridge used to forget
// it, so nothing resent it, and every other bridge found the host censoring it once the log ticked past the grace.
func TestPendingMessageSurvivesARestart(t *testing.T) {
	founderKey := proto.NewKey()
	drandURL := fakeDrand(t)
	r := startHost(t, t.TempDir(), proto.NewKey(), drandURL, "", "")
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	rsrv := httptest.NewServer(rl.Handler())
	t.Cleanup(rsrv.Close)
	url, id := createSwarmPolicy(t, r, founderKey, state.Policy{Listed: true,
		Relay: &state.Relay{Name: rl.Name(), URL: rsrv.URL, VKey: rl.VKey()}})
	b := member(t, url, id, "founder", founderKey, r.url, "")
	if _, err := post(b, "before"); err != nil {
		t.Fatal(err)
	}
	r.lazy.set(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler) // the connection drops, as with a host that is down
	}))
	res, err := post(b, "while the host is down")
	if err == nil || !strings.Contains(err.Error(), "on the relay") {
		t.Fatalf("want the message on the relay, got %v", err)
	}
	r.lazy.set(r.h.Handler())
	b.Close()
	b2, err := bridge.Open(b.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := post(b2, "after the restart"); err != nil {
		t.Fatal(err)
	}
	resp, err := http.Get(url + "/entries")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var entries []host.Entry
	json.NewDecoder(resp.Body).Decode(&entries)
	for _, e := range entries {
		if e.ID == res.ID {
			return
		}
	}
	t.Fatalf("the restarted bridge never resent %s, which the relay holds", res.ID)
}

// A bridge that can't record a message (a full disk) doesn't relay it: after a restart it couldn't resend it, and every
// member would find the host censoring it.
func TestUnrecordedMessageIsNotRelayed(t *testing.T) {
	skipAsRoot(t)
	founderKey := proto.NewKey()
	drandURL := fakeDrand(t)
	r := startHost(t, t.TempDir(), proto.NewKey(), drandURL, "", "")
	rl, err := relay.Open(t.TempDir(), "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	rsrv := httptest.NewServer(rl.Handler())
	t.Cleanup(rsrv.Close)
	url, id := createSwarmPolicy(t, r, founderKey, state.Policy{Listed: true,
		Relay: &state.Relay{Name: rl.Name(), URL: rsrv.URL, VKey: rl.VKey()}})
	b := member(t, url, id, "founder", founderKey, r.url, "")
	if _, err := post(b, "before"); err != nil {
		t.Fatal(err)
	}
	r.lazy.set(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	os.Chmod(b.Dir, 0o500)
	_, err = post(b, "while the host is down and the disk is full")
	os.Chmod(b.Dir, 0o700)
	if err == nil {
		t.Fatal("the send succeeded with the host down")
	}
	if held, _ := rl.Entries(id, 0, 10); len(held) != 0 {
		t.Fatalf("the relay holds %d messages the bridge couldn't record", len(held))
	}
}
