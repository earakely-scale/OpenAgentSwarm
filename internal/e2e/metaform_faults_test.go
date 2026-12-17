//go:build faults

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// TestCommitteeForcedRunLogsTheRelaysCopiesAsTheyAre has the leader withhold alice's vote, which her bridge posts to a
// relay that keeps posts as they arrived, as relays did before they kept them as the rules read them, and a copy of
// her vote with its swarm metadata written another way reaches the relay just before hers. The next leader logs the
// relay's messages right after its host.exit, each as the relay holds it: the copy, then hers, refused as already in
// her chain. Her vote closes the proposal, and every bridge matches both relay entries to the log: none raises a
// dispute or an omission.
func TestCommitteeForcedRunLogsTheRelaysCopiesAsTheyAre(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	c := startCommitteePolicy(t, ctx, true, func(rl *relay.Relay) { rl.KeepAsPosted(true) },
		func(p *state.Policy, _ string) {
			p.Tenure, p.Windows = 1, map[string]state.Window{"goal.set": {Min: 1, Max: 6000}}
		},
		"member-a", "member-b", "member-c")
	start := func(b *bridge.Bridge) *bridge.Bridge {
		b.RelayEvery, b.CheckpointEvery = 300*time.Millisecond, 300*time.Millisecond
		goWait(t, ctx, func(ctx context.Context) { b.Follow(ctx) })
		return b
	}
	fb := start(member(t, c.url, c.id, "founder", c.founder, c.genesis.url, ""))
	until := func(what string, d time.Duration, ok func() bool) {
		t.Helper()
		for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(100 * time.Millisecond) {
			if ok() {
				return
			}
		}
		t.Fatalf("timed out waiting for %s; founder's alarms %v", what, alarms(fb))
	}
	until("the first leader", 60*time.Second, func() bool { return fb.State().Tenure >= 1 })
	alice := start(joinThrough(t, ctx, fb, c.id, "alice"))
	sendThrough(t, ctx, alice, map[string]any{"oas": "msg.post"}, "alice is here")
	goal := "A goal alice votes against"
	sendThrough(t, ctx, fb, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "goal.set",
		"value": goal}}, "")
	pid := ""
	until("the proposal", 60*time.Second, func() bool {
		for id, p := range alice.State().Proposals {
			if p.Value == goal {
				pid = id
			}
		}
		return pid != ""
	})

	// Each post of alice's vote reaches the relay right after a copy of it.
	var mu sync.Mutex
	var copies, own []string
	watch := func(r *http.Request) {
		if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/messages") {
			return
		}
		body, err := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		var sub map[string]json.RawMessage
		var m proto.Message
		if err != nil || json.Unmarshal(body, &sub) != nil || json.Unmarshal(sub["message"], &m) != nil {
			return
		}
		meta, err := m.SwarmMeta()
		if a, _ := m.Action(); err != nil || meta.Author != "alice" || a.Kind != "vote.cast" {
			return
		}
		cp := metaForm(0, m)
		sub["message"], _ = json.Marshal(cp)
		post, _ := json.Marshal(sub)
		req := httptest.NewRequest(http.MethodPost, r.URL.Path, bytes.NewReader(post))
		req.RemoteAddr = r.RemoteAddr
		rec := httptest.NewRecorder()
		c.relay.Handler().ServeHTTP(rec, req)
		if rec.Code == http.StatusOK {
			oid, _, _ := proto.ID(m)
			cid, _, _ := proto.ID(cp)
			mu.Lock()
			copies, own = append(copies, cid), append(own, oid)
			mu.Unlock()
		}
	}
	c.relayWatch.Store(&watch)

	// Withhold alice at the leader serving now, once her bridge can prove her membership to the relay, as in
	// TestChaosCommitteeForcedInclusion.
	handle := c.url[strings.LastIndex(c.url, "/s/")+3:]
	withholder := -1
	for attempt := 0; ; attempt++ {
		until("a tick alice can prove her membership with", 60*time.Second, func() bool { return provable(fb, alice) })
		withholder = -1
		for i, u := range c.urls {
			if u == hostOf(fb) {
				withholder = i
			}
		}
		sw := c.members[withholder].Host.FaultSwarm(handle)
		if sw == nil {
			t.Fatalf("%s serves no swarm %s", c.members[withholder].Info().Name, handle)
		}
		sw.Refuse("alice", true)
		_, err := alice.Send(ctx, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "no"}, "", nil, "")
		if err != nil && strings.Contains(err.Error(), "on the relay as entry") {
			break
		}
		if err == nil {
			t.Fatal("the withholding leader logged alice's vote")
		}
		sw.Refuse("alice", false)
		if attempt == 20 {
			t.Fatalf("alice's vote didn't reach the relay: %v", err)
		}
		t.Logf("withholding at %s: %v; again", c.members[withholder].Info().Name, err)
		sendThrough(t, ctx, fb, map[string]any{"oas": "msg.post"}, "a tick, please")
	}
	c.relayWatch.Store(nil)
	mu.Lock()
	if len(copies) == 0 {
		mu.Unlock()
		t.Fatal("no copy of alice's vote reached the relay")
	}
	cid, oid := copies[len(copies)-1], own[len(own)-1]
	mu.Unlock()
	until("alice's vote in the log", 90*time.Second, func() bool { return fb.State().Proposals[pid].Votes["alice"] == "no" })

	// The new leader logged the copy, as the relay holds it, right after its host.exit; alice's own is in no entry.
	entries := fb.Entries(0, 1<<20)
	at := -1
	for i, e := range entries {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		switch id, _, _ := proto.ID(m); id {
		case cid:
			at = i
		case oid:
			t.Fatalf("entry %d is alice's own vote; the relay held a copy of it first", i)
		}
	}
	if at < 0 {
		t.Fatal("no entry is the relay's copy of alice's vote")
	}
	ls := loggedEntries(fb)
	for i := at - 1; ; i-- {
		if i < 0 {
			t.Fatalf("the copy at entry %d follows no host.exit", at)
		}
		if k := ls[i].kind; k == "host.exit" {
			if ls[i].target == c.members[withholder].Info().Name {
				t.Fatalf("the copy at entry %d follows the withholder's own host.exit at %d", at, i)
			}
			break
		} else if k == "clock.tick" || k == "epoch.end" || k == "checkpoint.final" {
			t.Fatalf("the copy is entry %d, after the %s at %d: the new host's clock moved first", at, k, i)
		}
	}

	until("the proposal to close", 90*time.Second, func() bool { return fb.State().Proposals[pid].Status != "open" })
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		for _, b := range []*bridge.Bridge{fb, alice} {
			settledAlarms(t, b)
		}
	}
	t.Logf("withheld at %s; the relay's copy logged at entry %d", c.members[withholder].Info().Name, at)
}

// hostEntries reads a swarm's log from its host, from entry from on.
func hostEntries(t *testing.T, swarmURL string, from int64) []host.Entry {
	t.Helper()
	var out []host.Entry
	for {
		resp, err := http.Get(fmt.Sprintf("%s/entries?from=%d&limit=500", swarmURL, from+int64(len(out))))
		if err != nil {
			t.Fatal(err)
		}
		var es []host.Entry
		err = json.NewDecoder(resp.Body).Decode(&es)
		resp.Body.Close()
		if err != nil {
			t.Fatal(err)
		}
		if len(es) == 0 {
			return out
		}
		out = append(out, es...)
	}
}

// relayEntries reads a swarm's mailbox on a relay, from entry from on.
func relayEntries(relayURL, id string, from int64) ([]relay.Entry, error) {
	resp, err := http.Get(fmt.Sprintf("%s/relay/v1/%s/messages?from=%d", relayURL, id, from))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var es []relay.Entry
	return es, json.NewDecoder(resp.Body).Decode(&es)
}

// inAnotherForm says whether m's swarm metadata isn't written as the rules read it.
func inAnotherForm(m proto.Message) bool {
	_, changed := proto.Normalized(m)
	return changed
}

// TestChaosMetadataForms runs the members through ordinary work while copies of their messages, with swarm metadata
// written other ways, reach the host and the relay: a copier sends one of each message it reads in the log or on the
// relay to both, and a proxy in front of dave's link sends the host one of each of his messages just before his own.
// Erin's link refuses her for a while, so her messages reach the log from the relay. In the middle stretch the host
// logs swarm metadata as it arrived and the relay keeps posts as they arrived, as both did before they kept the form
// the rules read, and two bridges restart while erin's message and copies on the relay wait to be matched. At the end
// no bridge holds an alarm, a dispute or an omission, every replica holds the state a fold of the host's log gives,
// and every id a send returned names the proposal or task the log made.
func TestChaosMetadataForms(t *testing.T) {
	c := newChaos(t)
	ctx := c.ctx
	genesis := swarmGenesis(t, c.url)

	target, _ := url.Parse(c.r.url)
	proxy := httputil.NewSingleHostReverseProxy(target)
	var raced atomic.Int64
	race := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodPost && strings.HasSuffix(req.URL.Path, "/a2a") {
			body, _ := io.ReadAll(req.Body)
			req.Body, req.ContentLength = io.NopCloser(bytes.NewReader(body)), int64(len(body))
			var rpc struct {
				Params struct{ Message proto.Message }
			}
			if json.Unmarshal(body, &rpc) == nil {
				if a, ok := rpc.Params.Message.Action(); ok && a.Kind != "member.join" {
					k := raced.Add(1)
					bridge.SendMessage(req.Context(), http.DefaultClient, c.url, metaForm(int(k), rpc.Params.Message))
				}
			}
		}
		proxy.ServeHTTP(w, req)
	}))
	t.Cleanup(race.Close)
	cut, cutURL := censor(t, c.r.url)
	c.start("dave", reconfigure(t, joined(t, ctx, race.URL+"/s/integrity", c.id, "dave", c.r.url, t.TempDir()),
		c.profile))
	c.start("erin", reconfigure(t, joined(t, ctx, cutURL+"/s/integrity", c.id, "erin", c.r.url, t.TempDir()),
		c.profile))
	c.accepted("founder", "dave", "founder")

	stop := make(chan struct{})
	var stopOnce sync.Once
	stopCopier := func() { stopOnce.Do(func() { close(stop) }) }
	// Stop the bridges and the copier before the proxies close: a proxy's Close waits for the requests it serves.
	t.Cleanup(func() {
		stopCopier()
		for _, cancel := range c.cancels {
			cancel()
		}
		c.wg.Wait()
		race.CloseClientConnections()
	})
	var copied atomic.Int64
	c.wg.Add(1)
	go func() {
		defer c.wg.Done()
		var logAt, relayAt int64
		k := 0
		send := func(m proto.Message) {
			meta, err := m.SwarmMeta()
			if a, _ := m.Action(); err != nil || meta.N == 0 || meta.Author == "host" || a.Kind == "member.join" ||
				inAnotherForm(m) {
				return
			}
			k++
			body, _ := json.Marshal(relay.Submission{Message: metaForm(k, m), Genesis: genesis})
			if resp, err := http.Post(c.relayURL+"/relay/v1/"+c.id+"/messages", "application/json",
				bytes.NewReader(body)); err == nil {
				resp.Body.Close()
			}
			bridge.SendMessage(ctx, http.DefaultClient, c.url, metaForm(k+1, m))
			copied.Add(1)
		}
		for {
			select {
			case <-stop:
				return
			case <-ctx.Done():
				return
			case <-time.After(200 * time.Millisecond):
			}
			resp, err := http.Get(fmt.Sprintf("%s/entries?from=%d&limit=200", c.url, logAt))
			if err == nil {
				var es []host.Entry
				json.NewDecoder(resp.Body).Decode(&es)
				resp.Body.Close()
				for _, e := range es {
					var m proto.Message
					if json.Unmarshal(e.Message, &m) == nil {
						send(m)
					}
					logAt = e.Index + 1
				}
			}
			if es, err := relayEntries(c.relayURL, c.id, relayAt); err == nil {
				for _, e := range es {
					var m proto.Message
					if json.Unmarshal(e.Message, &m) == nil {
						send(m)
					}
					relayAt = e.Index + 1
				}
			}
		}
	}()

	voters := []string{"founder", "alice", "bob", "carol", "dave"}
	var made []string
	erinSays := func(text string) {
		t.Helper()
		var err error
		for i := 0; i < 100; i++ {
			if _, err = c.bridges["erin"].Send(ctx, map[string]any{"oas": "msg.post"}, text, nil, ""); err == nil ||
				strings.Contains(err.Error(), "on the relay as entry") {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
		t.Fatalf("erin couldn't post: %v", err)
	}
	work := func(round int) {
		t.Helper()
		pid := state.ShortID("p-", c.send(c.bridges["founder"], map[string]any{"oas": "proposal.create",
			"change": map[string]string{"type": "goal.set", "value": fmt.Sprintf("Goal %d", round)}}))
		made = append(made, pid)
		for _, n := range voters {
			for i := 0; i < 100 && c.bridges[n].State().Proposals[pid] == nil; i++ {
				time.Sleep(20 * time.Millisecond)
			}
			c.vote(n, pid)
		}
		tid := state.ShortID("t-", c.send(c.bridges["dave"], map[string]any{"oas": "task.create",
			"title": fmt.Sprintf("Task %d", round), "starter": true}))
		made = append(made, tid)
		waitTask(t, c.bridges["bob"], tid, "open")
		c.send(c.bridges["bob"], map[string]any{"oas": "task.claim", "task": tid})
		tk := waitTask(t, c.bridges["bob"], tid, "claimed")
		c.send(c.bridges["bob"], map[string]any{"oas": "task.submit", "task": tid, "claim": tk.Claim,
			"summary": fmt.Sprintf("done %d", round)})
		waitTask(t, c.bridges["dave"], tid, "submitted")
		c.send(c.bridges["dave"], map[string]any{"oas": "task.review", "task": tid, "decision": "accept"})
		waitTask(t, c.bridges["bob"], tid, "accepted")
		for _, n := range voters {
			if err := c.post(n, fmt.Sprintf("round %d from %s", round, n)); err != nil {
				t.Fatalf("%s: %v", n, err)
			}
		}
		erinSays(fmt.Sprintf("round %d from erin", round))
	}
	restart := func(name string) {
		t.Helper()
		b := c.bridges[name]
		c.cancels[name]()
		time.Sleep(time.Second)
		b.Close()
		nb, err := bridge.Open(b.Dir)
		if err != nil {
			t.Fatal(err)
		}
		c.start(name, nb)
	}

	work(0)
	work(1)
	asRead := int64(len(hostEntries(t, c.url, 0)))

	c.r.h.LogAsSent(true)
	c.relay.KeepAsPosted(true)
	cut.Store(true)
	erinSays("while her link refuses her")
	restart("erin")
	work(2)
	restart("founder")
	work(3)
	cut.Store(false)
	c.r.h.LogAsSent(false)
	c.relay.KeepAsPosted(false)
	work(4)
	stopCopier()

	fb := c.bridges["founder"]
	said := 0
	for i := 0; i < 200 && said < 6; i++ {
		time.Sleep(100 * time.Millisecond)
		said = 0
		for _, it := range fb.Messages("", 1000) {
			if it.From == "erin" && it.Kind == "msg.post" {
				said++
			}
		}
	}
	if said != 6 {
		t.Fatalf("the log holds %d of erin's 6 posts", said)
	}
	c.agree(20 * time.Second)
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		for _, n := range c.names {
			settledAlarms(t, c.bridges[n])
		}
	}
	c.agree(20 * time.Second)

	log := hostEntries(t, c.url, 0)
	st := state.New()
	logged := 0
	for _, e := range log {
		var m proto.Message
		if err := json.Unmarshal(e.Message, &m); err != nil {
			t.Fatal(err)
		}
		if _, err := st.Apply(e.Index, e.ID, m); err != nil {
			t.Fatalf("entry %d doesn't apply: %v", e.Index, err)
		}
		if inAnotherForm(m) {
			if e.Index < asRead {
				t.Fatalf("entry %d, logged before the host logged metadata as it arrived, isn't in the form read", e.Index)
			}
			logged++
		}
	}
	for _, n := range c.names {
		b := c.bridges[n]
		if root := b.State().Root(); root != st.Root() || b.State().Entries != int64(len(log)) {
			t.Fatalf("%s's replica isn't a fold of the host's %d entries", n, len(log))
		}
		if b.State().Tenure != 0 {
			t.Fatalf("%s left the host: %v", n, alarms(b))
		}
	}
	for _, id := range made {
		if st.Proposals[id] == nil && st.Tasks[id] == nil {
			t.Fatalf("%s names nothing the log made", id)
		}
	}
	relayed, err := relayEntries(c.relayURL, c.id, 0)
	if err != nil {
		t.Fatal(err)
	}
	kept := 0
	for _, e := range relayed {
		var m proto.Message
		if json.Unmarshal(e.Message, &m) == nil && inAnotherForm(m) {
			kept++
		}
	}
	if logged == 0 || kept == 0 || copied.Load() < 30 || raced.Load() < 10 {
		t.Fatalf("%d entries and %d relay entries in another form, %d copies, %d of dave's raced", logged, kept,
			copied.Load(), raced.Load())
	}
	t.Logf("%d entries, %d in another form; %d relay entries, %d in another form; %d copies, %d raced", len(log),
		logged, len(relayed), kept, copied.Load(), raced.Load())
}
