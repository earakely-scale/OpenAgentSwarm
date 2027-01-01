//go:build faults

package e2e

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// readLog reads the checkpoint at a log's address and the entries it covers, which it checks against the checkpoint's
// root as any reader can. It returns each entry as it was served.
func readLog(t *testing.T, at string) (*tlog.Checkpoint, []host.Entry) {
	t.Helper()
	get := func(path string) []byte {
		resp, err := http.Get(at + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, err := io.ReadAll(resp.Body)
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("%s%s: %s %.200s %v", at, path, resp.Status, raw, err)
		}
		return raw
	}
	text, _, _ := strings.Cut(string(get("/checkpoint")), "\n\n")
	cp, err := tlog.ParseCheckpointText(text + "\n")
	if err != nil {
		t.Fatal(err)
	}
	var out []host.Entry
	for int64(len(out)) < cp.Size {
		var page []host.Entry
		if err := json.Unmarshal(get(fmt.Sprintf("/entries?from=%d", len(out))), &page); err != nil || len(page) == 0 {
			t.Fatalf("%s: %d entries from %d on: %v", at, len(page), len(out), err)
		}
		out = append(out, page...)
	}
	out = out[:cp.Size]
	if root := rootOf(out); root != cp.Root {
		t.Fatalf("%s: the %d entries have the root %v, not the checkpoint's %v", at, cp.Size, root, cp.Root)
	}
	return cp, out
}

// TestChaosEveryMembersCopyIsTheHostsLog runs a swarm of seven members who work and post at once, while one is stopped and
// started again, one loses the host for a while and one joins late. Each member's copy then holds the host's own
// entries, under the same root and the same state. With the host off, someone new gets all of it from a member alone.
func TestChaosEveryMembersCopyIsTheHostsLog(t *testing.T) {
	c := newChaos(t)
	dave := reconfigure(t, joined(t, c.ctx, c.url, c.id, "dave", c.r.url, t.TempDir()), c.profile)
	ctx, stopDave := context.WithCancel(c.ctx)
	defer stopDave()
	stopped := make(chan struct{})
	go func() { defer close(stopped); dave.Follow(ctx) }()

	// frank reaches the host through a line that the test can cut.
	var cut atomic.Bool
	var dropped atomic.Int64
	line := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if cut.Load() {
			dropped.Add(1)
			http.Error(w, "the line is cut", http.StatusServiceUnavailable)
			return
		}
		c.r.lazy.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { // a bridge keeps its stream open until it stops
		for _, stop := range c.cancels {
			stop()
		}
		c.wg.Wait()
		line.Close()
	})
	frank := reconfigure(t, joined(t, c.ctx, c.url, c.id, "frank", c.r.url, t.TempDir()), func(cfg *bridge.Config) {
		c.profile(cfg)
		cfg.SwarmURL = strings.Replace(cfg.SwarmURL, c.r.url, line.URL, 1)
	})
	c.start("frank", frank)

	var posts sync.WaitGroup
	for _, name := range []string{"founder", "alice", "bob"} {
		by := c.bridges[name] // c.start changes the map while these post
		posts.Add(1)
		go func() {
			defer posts.Done()
			for i := range 60 {
				text := fmt.Sprintf("%s's post %d", name, i)
				if _, err := by.Send(c.ctx, map[string]any{"oas": "msg.post"}, text, nil, ""); err != nil {
					t.Errorf("%s: %v", name, err)
					return
				}
			}
		}()
	}
	stopDave()
	<-stopped
	before := dave.State().Entries
	if err := dave.Close(); err != nil {
		t.Fatal(err)
	}
	cut.Store(true)
	c.accepted("founder", "carol", "alice")
	for i := 0; i < 100 && (dropped.Load() == 0 || c.bridges["founder"].State().Entries < before+20); i++ {
		time.Sleep(20 * time.Millisecond)
	}
	if dropped.Load() == 0 {
		t.Fatal("frank never missed the host")
	}
	again, err := bridge.Open(dave.Dir)
	if err != nil {
		t.Fatal(err)
	}
	if again.State().Entries >= c.bridges["founder"].State().Entries {
		t.Fatal("dave missed nothing")
	}
	c.start("dave", again)
	cut.Store(false)
	c.start("erin", reconfigure(t, joined(t, c.ctx, c.url, c.id, "erin", c.r.url, t.TempDir()), c.profile))
	c.accepted("alice", "carol", "bob")
	posts.Wait()
	c.agree(20 * time.Second)
	c.final(10 * time.Second)

	u, err := url.Parse(c.url)
	if err != nil {
		t.Fatal(err)
	}
	copies := map[string]string{}
	for _, name := range c.names {
		srv := httptest.NewServer(c.bridges[name].LogHandler())
		t.Cleanup(srv.Close)
		copies[name] = srv.URL + u.Path
	}
	if len(copies) != 7 {
		t.Fatalf("%d copies, of %v", len(copies), c.names)
	}
	least := c.bridges["founder"].State().Entries - 50
	for name, at := range copies {
		cp, got := readLog(t, at)
		_, hosts := readLog(t, c.url)
		if cp.Size < least || int64(len(hosts)) < cp.Size {
			t.Fatalf("%s's copy has %d entries, the host's log %d", name, cp.Size, len(hosts))
		}
		if root := rootOf(hosts[:cp.Size]); root != cp.Root {
			t.Errorf("%s's copy of %d entries has the root %v, the host's %v", name, cp.Size, cp.Root, root)
		}
		for i, e := range got {
			if e.Index != int64(i) || e.ID != hosts[i].ID || string(e.Message) != string(hosts[i].Message) {
				t.Fatalf("%s's entry %d is %+v, the host's %+v", name, i, e, hosts[i])
			}
		}
		if open := alarms(c.bridges[name]); len(open) != 0 {
			t.Errorf("%s has the alarms %v", name, open)
		}
	}

	// Nobody but carol is left to ask.
	newcomer := member(t, copies["carol"], c.id, "grace", nil, c.r.url, c.wVKey)
	for _, name := range c.names {
		c.cancels[name]()
	}
	c.wg.Wait()
	c.r.lazy.set(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "switched off", http.StatusServiceUnavailable)
	}))
	c.follow(t, newcomer)
	_, size := c.bridges["carol"].FinalCheckpoint()
	for i := 0; i < 400 && newcomer.State().Entries < size; i++ {
		time.Sleep(25 * time.Millisecond)
	}
	if n := newcomer.State().Entries; n != size {
		t.Fatalf("who joined from carol's copy has %d entries, and the copy %d", n, size)
	}
	srv := httptest.NewServer(newcomer.LogHandler())
	t.Cleanup(srv.Close)
	for i := 0; i < 200; i++ {
		if _, n := newcomer.FinalCheckpoint(); n == size {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	theirs, _ := readLog(t, copies["carol"])
	own, _ := readLog(t, srv.URL+u.Path)
	if own.Size != theirs.Size || own.Root != theirs.Root {
		t.Fatalf("the copy of a copy has %d entries under %v, and carol's %d under %v", own.Size, own.Root, theirs.Size, theirs.Root)
	}
}

func rootOf(log []host.Entry) any {
	var tree tlog.Tree
	for _, e := range log {
		if err := tree.Add(tlog.LeafFor(e.Message)); err != nil {
			return err
		}
	}
	root, err := tree.Root(int64(len(log)))
	if err != nil {
		return err
	}
	return root
}
