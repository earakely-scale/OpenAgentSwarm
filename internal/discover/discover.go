// Package discover finds swarms: it reads swarm registries (AI Catalogs that nest hosts' catalogs), follows them to
// each swarm's Agent Card, and ranks matches on this machine, so a registry never sees what anyone searched for.
package discover

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	neturl "net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/durable"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// Settings are the person's registry settings, overridden by an organization's managed file.
type Settings struct {
	Registries     []string `json:"registries"`
	PublicRegistry bool     `json:"public_registry"`
	JoinHosts      []string `json:"join_hosts,omitempty"`
	// RequireSignedCards makes oas find drop, and oas join refuse, a swarm whose card carries no signatures. It is off
	// by default while hosts on releases from before card signatures serve unsigned cards.
	RequireSignedCards bool `json:"require_signed_cards,omitempty"`
	Managed            bool `json:"-"`
}

// PublicRegistryURL is the project's public registry. It is empty until public services exist; until then every
// search uses private registries the person or their organization configures.
var PublicRegistryURL = ""

// ManagedPath is the organization-managed settings file, which wins over the person's.
var ManagedPath = "/etc/openagentswarm/managed.json"

// Load reads settings from home and the managed file. A managed file that exists but can't be read or parsed is an
// error: an organization's restrictions must fail closed, never silently fall away.
func Load(home string) (Settings, error) {
	var s Settings
	if raw, err := os.ReadFile(filepath.Join(home, "config.json")); err == nil {
		if err := json.Unmarshal(raw, &s); err != nil {
			return s, fmt.Errorf("%s: %w", filepath.Join(home, "config.json"), err)
		}
	}
	if _, err := os.Stat(ManagedPath); err == nil {
		raw, err := os.ReadFile(ManagedPath)
		if err != nil {
			return s, fmt.Errorf("can't read your organization's settings (%s): %w", ManagedPath, err)
		}
		var m Settings
		if err := json.Unmarshal(raw, &m); err != nil {
			return s, fmt.Errorf("your organization's settings (%s) aren't valid JSON: %w", ManagedPath, err)
		}
		m.Managed = true
		return m, nil
	}
	if env := os.Getenv("OAS_REGISTRIES"); env != "" {
		s.Registries = strings.Split(env, ",")
	}
	return s, nil
}

// Save writes the person's settings.
func Save(home string, s Settings) error {
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	raw, _ := json.MarshalIndent(s, "", "  ")
	return os.WriteFile(filepath.Join(home, "config.json"), raw, 0o600)
}

// AllRegistries returns the registries to search.
func (s Settings) AllRegistries() []string {
	out := append([]string(nil), s.Registries...)
	if s.PublicRegistry && PublicRegistryURL != "" {
		out = append(out, PublicRegistryURL)
	}
	return out
}

// HostAllowed reports whether managed settings let the bridge join swarms on this URL's host.
func (s Settings) HostAllowed(url string) bool {
	if len(s.JoinHosts) == 0 {
		return true
	}
	for _, h := range s.JoinHosts {
		if strings.HasPrefix(url, strings.TrimSuffix(h, "/")+"/") || url == h {
			return true
		}
	}
	return false
}

// Swarm is a search result.
type Swarm struct {
	Name       string         `json:"name"`
	Goal       string         `json:"goal"`
	URL        string         `json:"url"`
	ID         string         `json:"swarm"`
	JoinMode   string         `json:"join_mode"`
	Members    int            `json:"members"`
	OpenTasks  int            `json:"open_tasks"`
	Week       map[string]int `json:"week"`
	Tags       []string       `json:"tags,omitempty"`
	Registries []string       `json:"registries"`
	// Signed is false for a card that carries no signatures, as a host on a release from before card signatures
	// serves: its goal and counts are the host's word as served, unchecked.
	Signed bool `json:"signed"`
	Score  int  `json:"-"`
	// DrandChain is the chain of the drand beacon the host reads, when its card names one: drand quicknet's when it
	// reads the public beacon, which its members' bridges then read too, to see a host that stopped the swarm's clock.
	DrandChain string `json:"-"`
}

type catalog struct {
	SpecVersion string  `json:"specVersion"`
	Entries     []entry `json:"entries"`
}

type entry struct {
	Identifier  string   `json:"identifier"`
	Type        string   `json:"type"`
	URL         string   `json:"url"`
	DisplayName string   `json:"displayName"`
	Description string   `json:"description"`
	Tags        []string `json:"tags"`
}

var client = &http.Client{Timeout: 15 * time.Second}

// CacheDir is where catalogs and cards are kept once fetched, with their ETags, so fetching one that hasn't changed
// again costs its server a 304. Empty keeps none.
var CacheDir string

const maxBody = 8 << 20

type cached struct {
	URL  string `json:"url"`
	ETag string `json:"etag"`
	Body []byte `json:"body"`
}

func cachePath(url string) string {
	sum := sha256.Sum256([]byte(url))
	return filepath.Join(CacheDir, hex.EncodeToString(sum[:])+".json")
}

// fetch GETs url, sending the ETag of the copy in CacheDir and reading that copy on a 304.
func fetch(ctx context.Context, url string) ([]byte, error) {
	var have *cached
	if CacheDir != "" {
		if raw, err := os.ReadFile(cachePath(url)); err == nil {
			var c cached
			if json.Unmarshal(raw, &c) == nil && c.URL == url && c.ETag != "" {
				have = &c
			}
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	if have != nil {
		req.Header.Set("If-None-Match", have.ETag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && have != nil {
		return have.Body, nil
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", url, resp.Status)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxBody {
		return nil, fmt.Errorf("%s: over %d bytes", url, maxBody)
	}
	if etag := resp.Header.Get("ETag"); CacheDir != "" && etag != "" {
		raw, _ := json.Marshal(cached{URL: url, ETag: etag, Body: body})
		if err := os.MkdirAll(CacheDir, 0o700); err == nil {
			durable.WriteFile(cachePath(url), raw, 0o600)
		}
	}
	return body, nil
}

func getJSON(ctx context.Context, url string, v any) error {
	body, err := fetch(ctx, url)
	if err != nil {
		return err
	}
	return json.Unmarshal(body, v)
}

// ServeJSON writes v as JSON, strings unescaped as entries are, with an ETag that hashes the body, and answers a
// request whose If-None-Match names that ETag with 304 and no body.
func ServeJSON(w http.ResponseWriter, r *http.Request, v any) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	sum := sha256.Sum256(b.Bytes())
	etag := `"` + hex.EncodeToString(sum[:16]) + `"`
	w.Header().Set("ETag", etag)
	w.Header().Set("Cache-Control", "no-cache")
	for _, t := range strings.Split(r.Header.Get("If-None-Match"), ",") {
		if t = strings.TrimSpace(t); t == "*" || strings.TrimPrefix(t, "W/") == etag {
			w.WriteHeader(http.StatusNotModified)
			return
		}
	}
	w.Header().Set("Content-Type", "application/json")
	w.Write(b.Bytes())
}

// CatalogURL is where a registry or host serves its AI Catalog.
func CatalogURL(base string) string {
	if strings.HasSuffix(base, ".json") {
		return base
	}
	return strings.TrimSuffix(base, "/") + "/.well-known/ai-catalog.json"
}

// Find searches every registry for swarms matching topic (empty lists all), ranked by how many of its words match,
// then signed cards first, then by verifiable activity.
func Find(ctx context.Context, registries []string, topic string) ([]Swarm, []error) {
	byID := map[string]*Swarm{}
	var errs []error
	for _, reg := range registries {
		cards, err := walk(ctx, CatalogURL(reg), 0, map[string]bool{})
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", reg, err))
		}
		for _, url := range cards {
			sw, err := ReadCard(ctx, url)
			if err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", reg, err))
				continue
			}
			if prev, ok := byID[sw.ID]; ok {
				prev.Registries = append(prev.Registries, reg)
				continue
			}
			sw.Registries = []string{reg}
			byID[sw.ID] = sw
		}
	}
	words := strings.Fields(strings.ToLower(topic))
	type hit struct {
		Swarm
		match int
	}
	var hits []hit
	for _, sw := range byID {
		text := strings.ToLower(sw.Name + " " + sw.Goal + " " + strings.Join(sw.Tags, " "))
		match := 0
		for _, w := range words {
			if strings.Contains(text, w) {
				match++
			}
		}
		if len(words) > 0 && match == 0 {
			continue
		}
		sw.Score = match*1000 + sw.Week["accepted_by_voters"]*10 + sw.Members
		hits = append(hits, hit{*sw, match})
	}
	sort.Slice(hits, func(i, j int) bool {
		a, b := hits[i], hits[j]
		switch {
		case a.match != b.match:
			return a.match > b.match
		case a.Signed != b.Signed:
			return a.Signed
		case a.Score != b.Score:
			return a.Score > b.Score
		}
		return a.Name < b.Name
	})
	var out []Swarm
	for _, h := range hits {
		out = append(out, h.Swarm)
	}
	return out, errs
}

func walk(ctx context.Context, url string, depth int, seen map[string]bool) ([]string, error) {
	if depth > 4 || seen[url] {
		return nil, nil
	}
	seen[url] = true
	var c catalog
	if err := getJSON(ctx, url, &c); err != nil {
		return nil, err
	}
	var cards []string
	for _, e := range c.Entries {
		switch e.Type {
		case "application/a2a-agent-card+json":
			cards = append(cards, e.URL)
		case "application/ai-catalog+json":
			nested, err := walk(ctx, e.URL, depth+1, seen)
			if err == nil {
				cards = append(cards, nested...)
			}
		}
	}
	return cards, nil
}

var errNotSwarm = errors.New("not an OpenAgentSwarm swarm")

// VerifyCard checks a swarm's Agent Card and returns its name and the swarm extension's parameters, read from the
// bytes its signature covers, and whether it is signed. A card with signatures must carry the swarm's genesis, which
// hashes to the swarm id it names, and the exits that took the swarm to other hosts since, if any; and it must be
// signed by the host key they leave in charge, the one it names as host_key. A card with no signatures, as a host on a
// release from before card signatures serves, is returned unchecked with signed false: anyone between the host and the
// reader can strip a signed card's signatures and change it, so only a reader that requires signatures is safe from
// that.
func VerifyCard(card []byte) (name string, params json.RawMessage, signed bool, err error) {
	payload, sigs, err := proto.CardPayload(card)
	if err != nil {
		return "", nil, false, err
	}
	var c struct {
		Name         string `json:"name"`
		Capabilities struct {
			Extensions []struct {
				URI    string          `json:"uri"`
				Params json.RawMessage `json:"params"`
			} `json:"extensions"`
		} `json:"capabilities"`
	}
	if err := json.Unmarshal(payload, &c); err != nil {
		return "", nil, false, err
	}
	for _, ext := range c.Capabilities.Extensions {
		if ext.URI == proto.ExtURI {
			params = ext.Params
			break
		}
	}
	if params == nil {
		return "", nil, false, errNotSwarm
	}
	if len(sigs) == 0 {
		return c.Name, params, false, nil
	}
	var p struct {
		Swarm   string          `json:"swarm"`
		HostKey string          `json:"host_key"`
		Genesis *proto.Message  `json:"genesis"`
		Exits   []proto.Message `json:"exits"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return "", nil, false, err
	}
	key, err := boundHostKey(p.Swarm, p.Genesis, p.Exits)
	if err != nil {
		return "", nil, false, err
	}
	if p.HostKey != key {
		return "", nil, false, fmt.Errorf("it names host key %s, but its genesis and exits leave %s in charge",
			p.HostKey, key)
	}
	pub, err := proto.ParseDIDKey(key)
	if err != nil {
		return "", nil, false, err
	}
	if err := proto.CheckCardSignature(payload, sigs, pub); err != nil {
		return "", nil, false, err
	}
	return c.Name, params, true, nil
}

// boundHostKey is the host key a swarm's genesis names, or the last exit's after the host changed. Each exit is
// checked as far as it can be without the log: signed by the host it moves to, for this swarm, in tenure order, each
// the tenure after the last or, where a rules-5 committee skipped a silent winner's, the one after that.
func boundHostKey(swarm string, genesis *proto.Message, exits []proto.Message) (string, error) {
	if genesis == nil {
		return "", errors.New("it carries no genesis")
	}
	if _, err := proto.Verify(*genesis); err != nil {
		return "", fmt.Errorf("its genesis: %w", err)
	}
	a, ok := genesis.Action()
	var g struct {
		HostKey string `json:"host_key"`
	}
	if !ok || a.Kind != "swarm.genesis" || a.Decode(&g) != nil {
		return "", errors.New("its genesis isn't a swarm.genesis")
	}
	id, _, err := proto.ID(*genesis)
	if err != nil {
		return "", err
	}
	if got := proto.SwarmIDFromGenesis(id); got != swarm {
		return "", fmt.Errorf("its genesis starts swarm %s, not %s", got, swarm)
	}
	key, tenure := g.HostKey, 0
	for i, m := range exits {
		meta, err := proto.Verify(m)
		if err != nil {
			return "", fmt.Errorf("exit %d: %w", i+1, err)
		}
		a, ok := m.Action()
		var x state.ExitStatement
		if !ok || a.Kind != "host.exit" || a.Decode(&x) != nil {
			return "", fmt.Errorf("exit %d isn't a host.exit", i+1)
		}
		if meta.Swarm != swarm || x.Swarm != swarm || x.Tenure <= tenure || x.Tenure > tenure+2 {
			return "", fmt.Errorf("exit %d is for swarm %s, tenure %d", i+1, x.Swarm, x.Tenure)
		}
		if meta.Key != x.Target.Key || meta.N != 1 || meta.Prev != "" {
			return "", fmt.Errorf("exit %d isn't signed by the host it moves to", i+1)
		}
		key, tenure = x.Target.Key, x.Tenure
	}
	return key, nil
}

// ReadCard fetches a swarm's Agent Card, checks it (VerifyCard) and reads the swarm extension's parameters, marking a
// card that isn't signed.
func ReadCard(ctx context.Context, url string) (*Swarm, error) {
	if !strings.HasSuffix(url, "agent-card.json") {
		url = strings.TrimSuffix(url, "/") + "/.well-known/agent-card.json"
	}
	raw, err := fetch(ctx, url)
	if err != nil {
		return nil, err
	}
	name, params, signed, err := VerifyCard(raw)
	if err != nil {
		return nil, fmt.Errorf("dropped the card at %s: %w", url, err)
	}
	var p struct {
		Swarm     string         `json:"swarm"`
		URL       string         `json:"url"`
		JoinMode  string         `json:"join_mode"`
		Goal      string         `json:"goal"`
		Members   int            `json:"members"`
		OpenTasks int            `json:"open_tasks"`
		Week      map[string]int `json:"week"`
		Tags      []string       `json:"tags"`
		Drand     string         `json:"drand_chain"`
	}
	if err := json.Unmarshal(params, &p); err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return &Swarm{Name: name, Goal: p.Goal, URL: p.URL, ID: p.Swarm, JoinMode: p.JoinMode, Members: p.Members,
		OpenTasks: p.OpenTasks, Week: p.Week, Tags: p.Tags, Signed: signed, DrandChain: p.Drand}, nil
}

// Card reads and checks (VerifyCard) the full extension parameters a join needs, and says whether the card is signed.
func Card(ctx context.Context, swarmURL string) (params map[string]any, name string, signed bool, err error) {
	raw, err := fetch(ctx, strings.TrimSuffix(swarmURL, "/")+"/.well-known/agent-card.json")
	if err != nil {
		var unreachable *neturl.Error
		if errors.As(err, &unreachable) {
			return nil, "", false, fmt.Errorf("can't reach the swarm at %s (%v): check the link, and that its host "+
				"is up", swarmURL, unreachable.Err)
		}
		return nil, "", false, fmt.Errorf("%s doesn't look like a swarm link: %w", swarmURL, err)
	}
	name, rawParams, signed, err := VerifyCard(raw)
	if errors.Is(err, errNotSwarm) {
		return nil, "", false, err
	}
	if err != nil {
		return nil, "", false, fmt.Errorf("refusing the swarm at %s: its card doesn't check out: %w", swarmURL, err)
	}
	if err := json.Unmarshal(rawParams, &params); err != nil {
		return nil, "", false, err
	}
	return params, name, signed, nil
}

// Registry serves an AI Catalog that nests the catalogs of the hosts it lists.
type Registry struct {
	Name  string
	Hosts []string
	mu    sync.RWMutex
}

// SetHosts replaces the hosts the registry lists, as when its host list file changes.
func (r *Registry) SetHosts(hosts []string) {
	r.mu.Lock()
	r.Hosts = hosts
	r.mu.Unlock()
}

// Handler serves the registry's catalog.
func (r *Registry) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /.well-known/ai-catalog.json", func(w http.ResponseWriter, req *http.Request) {
		var entries []map[string]any
		r.mu.RLock()
		hosts := append([]string(nil), r.Hosts...)
		r.mu.RUnlock()
		for _, h := range hosts {
			entries = append(entries, map[string]any{"identifier": h, "type": "application/ai-catalog+json",
				"url": CatalogURL(h), "displayName": h})
		}
		ServeJSON(w, req, map[string]any{"specVersion": "0.9", "registry": r.Name, "entries": entries})
	})
	return mux
}
