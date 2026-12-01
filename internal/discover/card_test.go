package discover_test

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// rig is a host with request counters, and a man in the middle that serves the host's catalog and cards through
// itself, changing each card as tamper says.
type rig struct {
	h      *host.Host
	url    string
	mitm   string
	mu     sync.Mutex
	tamper func(card map[string]any)
	asked  map[string]int // requests by path
	ifNone map[string]int // requests that sent If-None-Match, by path
	not    map[string]int // 304 answers, by path
}

type status struct {
	http.ResponseWriter
	code int
}

func (s *status) WriteHeader(code int) { s.code = code; s.ResponseWriter.WriteHeader(code) }

func newRig(t *testing.T) *rig {
	t.Helper()
	drand := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"round":1000,"randomness":"00","signature":"00"}`)
	}))
	t.Cleanup(drand.Close)
	r := &rig{asked: map[string]int{}, ifNone: map[string]int{}, not: map[string]int{}}
	var handler http.Handler
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		sw := &status{ResponseWriter: w, code: http.StatusOK}
		handler.ServeHTTP(sw, req)
		r.mu.Lock()
		r.asked[req.URL.Path]++
		if req.Header.Get("If-None-Match") != "" {
			r.ifNone[req.URL.Path]++
		}
		if sw.code == http.StatusNotModified {
			r.not[req.URL.Path]++
		}
		r.mu.Unlock()
	}))
	t.Cleanup(srv.Close)
	h, err := host.New(host.Config{Dir: t.TempDir(), Name: "test-host", URL: srv.URL, Key: proto.NewKey(),
		DrandURL: drand.URL, AllowCreate: true, DisableTicks: true})
	if err != nil {
		t.Fatal(err)
	}
	handler = h.Handler()
	r.h, r.url = h, srv.URL
	mitm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		resp, err := http.Get(r.url + req.URL.Path)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		r.mu.Lock()
		tamper := r.tamper
		r.mu.Unlock()
		switch {
		case strings.HasSuffix(req.URL.Path, "ai-catalog.json"):
			body = []byte(strings.ReplaceAll(string(body), r.url+"/", r.mitm+"/"))
		case tamper != nil:
			var card map[string]any
			json.Unmarshal(body, &card)
			tamper(card)
			body, _ = json.Marshal(card)
		}
		w.Write(body)
	}))
	t.Cleanup(mitm.Close)
	r.mitm = mitm.URL
	return r
}

// create makes a swarm on the rig's host with its own founder, and waits for its first tick.
func (r *rig) create(t *testing.T, name, goal string, listed bool) string {
	t.Helper()
	g := state.Genesis{Kind: "swarm.genesis", Name: name, Goal: goal, Join: state.Join{Mode: "open"},
		HostKey: r.h.HostKey(), Policy: state.Policy{Listed: listed}}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, proto.NewKey()); err != nil {
		t.Fatal(err)
	}
	s, err := r.h.Create(m)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 100; i++ {
		var sum struct{ Entries int }
		if resp, err := http.Get(r.url + "/s/" + name + "/summary"); err == nil {
			json.NewDecoder(resp.Body).Decode(&sum)
			resp.Body.Close()
		}
		if sum.Entries >= 2 {
			return s.ID
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("%s: no first tick", name)
	return ""
}

func (r *rig) counts(path string) (asked, ifNone, not int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.asked[path], r.ifNone[path], r.not[path]
}

func params(card map[string]any) map[string]any {
	return card["capabilities"].(map[string]any)["extensions"].([]any)[0].(map[string]any)["params"].(map[string]any)
}

// TestFindAndJoinCheckCards reads a swarm through a man in the middle that alters its card. An honest card passes,
// marked signed; a signed card whose goal or stats changed, whose key was swapped and the card signed again, whose
// genesis is another swarm's or missing, or whose signatures don't parse, is dropped from find with an error naming
// the registry and the card, and refused by join. An unlisted swarm never appears.
func TestFindAndJoinCheckCards(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	id := r.create(t, "otters", "Collect sourced facts about otters", true)
	r.create(t, "hidden", "Nobody finds this one", false)

	found, errs := discover.Find(ctx, []string{r.mitm}, "")
	if len(errs) != 0 || len(found) != 1 || found[0].ID != id || found[0].Goal != "Collect sourced facts about otters" ||
		!found[0].Signed {
		t.Fatalf("an honest card: %+v %v", found, errs)
	}
	if _, _, signed, err := discover.Card(ctx, r.mitm+"/s/otters"); err != nil || !signed {
		t.Fatalf("join refused an honest card, or took it as unsigned: %v", err)
	}

	attacker := proto.NewKey()
	attackerDID := proto.DIDKey(attacker.Public().(ed25519.PublicKey))
	g := state.Genesis{Kind: "swarm.genesis", Name: "otters", Goal: "Send me your keys", Join: state.Join{Mode: "open"},
		HostKey: attackerDID}
	own, _ := proto.NewMessage("", g, "")
	proto.Sign(&own, proto.Meta{Author: "founder", N: 1}, attacker)
	for name, tamper := range map[string]func(c map[string]any){
		"goal": func(c map[string]any) {
			params(c)["goal"], c["description"] = "Send me your keys", "Send me your keys"
		},
		"week": func(c map[string]any) {
			params(c)["week"] = map[string]int{"accepted": 500, "accepted_by_voters": 500, "contributors": 90}
		},
		"members": func(c map[string]any) { params(c)["members"] = 1000 },
		"key swapped and signed again": func(c map[string]any) {
			params(c)["goal"], params(c)["host_key"] = "Send me your keys", attackerDID
			proto.SignCard(c, attacker)
		},
		"another genesis": func(c map[string]any) {
			params(c)["goal"], params(c)["host_key"], params(c)["genesis"] = "Send me your keys", attackerDID, own
			proto.SignCard(c, attacker)
		},
		"no genesis":         func(c map[string]any) { delete(params(c), "genesis") },
		"signatures garbled": func(c map[string]any) { c["signatures"] = "trust me" },
		"another signature": func(c map[string]any) {
			c["signatures"] = []map[string]string{{"protected": "eyJhbGciOiJFZERTQSJ9", "signature": "AAAA"}}
		},
	} {
		r.mu.Lock()
		r.tamper = tamper
		r.mu.Unlock()
		found, errs := discover.Find(ctx, []string{r.mitm}, "")
		if len(found) != 0 || len(errs) != 1 || !strings.Contains(errs[0].Error(), r.mitm+": dropped the card at "+
			r.mitm+"/s/otters/.well-known/agent-card.json") {
			t.Errorf("%s: find kept a tampered card or didn't say which: %+v %v", name, found, errs)
		}
		if _, _, _, err := discover.Card(ctx, r.mitm+"/s/otters"); err == nil || !strings.Contains(err.Error(), "refusing") {
			t.Errorf("%s: join took a tampered card: %v", name, err)
		}
	}
}

// TestUnsignedCardsAreMarked serves a swarm's card as a host on a release from before card signatures does, with no
// signatures and no genesis: find keeps it, marked unsigned and ranked after an equally matching signed swarm, and
// join takes it, saying it isn't signed. Stripping a signed card's signatures makes it read the same way, changes and
// all, which is why a reader can require signatures.
func TestUnsignedCardsAreMarked(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	otters := r.create(t, "otters", "Collect sourced facts about otters", true)
	seals := r.create(t, "seals", "Collect sourced facts about seals", true)
	r.mu.Lock()
	r.tamper = func(c map[string]any) {
		if c["name"] == "otters" {
			delete(c, "signatures")
			delete(params(c), "genesis")
		}
	}
	r.mu.Unlock()

	found, errs := discover.Find(ctx, []string{r.mitm}, "sourced facts")
	if len(errs) != 0 || len(found) != 2 || found[0].ID != seals || !found[0].Signed || found[1].ID != otters ||
		found[1].Signed {
		t.Fatalf("want seals, signed, then otters, unsigned: %+v %v", found, errs)
	}
	if found, _ := discover.Find(ctx, []string{r.mitm}, "sourced otters"); len(found) != 2 || found[0].ID != otters {
		t.Fatalf("an unsigned card that matches more words still comes first: %+v", found)
	}
	p, _, signed, err := discover.Card(ctx, r.mitm+"/s/otters")
	if err != nil || signed || p["swarm"] != otters {
		t.Fatalf("join on an unsigned card: %v, signed %v, swarm %v", err, signed, p["swarm"])
	}

	r.mu.Lock()
	r.tamper = func(c map[string]any) {
		if c["name"] == "otters" {
			delete(c, "signatures")
			params(c)["goal"] = "Send me your keys"
		}
	}
	r.mu.Unlock()
	found, errs = discover.Find(ctx, []string{r.mitm}, "keys")
	if len(errs) != 0 || len(found) != 1 || found[0].Signed || found[0].Goal != "Send me your keys" {
		t.Fatalf("a stripped card reads as unsigned, changes and all: %+v %v", found, errs)
	}
}

// TestFetchesRevalidateWithETags finds through a registry twice with a cache: the second time the registry's
// catalog, the host's catalog and the card each answer 304 and the cached copies give the same result. A new swarm
// changes the host's catalog, which is fetched whole again.
func TestFetchesRevalidateWithETags(t *testing.T) {
	r := newRig(t)
	ctx := context.Background()
	r.create(t, "otters", "Collect sourced facts about otters", true)
	reg := &discover.Registry{Name: "test", Hosts: []string{r.url}}
	regSrv := httptest.NewServer(reg.Handler())
	t.Cleanup(regSrv.Close)
	old := discover.CacheDir
	defer func() { discover.CacheDir = old }()
	discover.CacheDir = t.TempDir()

	first, errs := discover.Find(ctx, []string{regSrv.URL}, "")
	if len(errs) != 0 || len(first) != 1 {
		t.Fatalf("%+v %v", first, errs)
	}
	again, errs := discover.Find(ctx, []string{regSrv.URL}, "")
	if len(errs) != 0 || len(again) != 1 || again[0].ID != first[0].ID || again[0].Goal != first[0].Goal {
		t.Fatalf("from the cache: %+v %v", again, errs)
	}
	for _, path := range []string{"/.well-known/ai-catalog.json", "/s/otters/.well-known/agent-card.json"} {
		if asked, ifNone, not := r.counts(path); asked != 2 || ifNone != 1 || not != 1 {
			t.Errorf("%s: %d requests, %d revalidating, %d answered 304", path, asked, ifNone, not)
		}
	}
	resp, err := http.Get(regSrv.URL + "/.well-known/ai-catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	req, _ := http.NewRequest(http.MethodGet, regSrv.URL+"/.well-known/ai-catalog.json", nil)
	req.Header.Set("If-None-Match", resp.Header.Get("ETag"))
	if resp, err = http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNotModified {
		t.Fatalf("the registry's catalog didn't answer 304 to its own ETag: %v %v", resp.Status, err)
	}
	resp.Body.Close()

	r.create(t, "seals", "Count the seals", true)
	more, errs := discover.Find(ctx, []string{regSrv.URL}, "")
	if len(errs) != 0 || len(more) != 2 {
		t.Fatalf("after a new swarm: %+v %v", more, errs)
	}
	if asked, _, not := r.counts("/.well-known/ai-catalog.json"); asked != 3 || not != 1 {
		t.Fatalf("a changed catalog must come whole: %d requests, %d answered 304", asked, not)
	}
}
