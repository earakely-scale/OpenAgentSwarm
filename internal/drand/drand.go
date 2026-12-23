// Package drand reads rounds of the drand quicknet beacon, the protocol clock.
package drand

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Beacon is one drand round.
type Beacon struct {
	Round      uint64 `json:"round"`
	Randomness string `json:"randomness"`
	Signature  string `json:"signature"`
}

// Public is drand quicknet's public HTTP endpoints, the League of Entropy's three and Cloudflare's. A client of the
// public beacon reads them in turn, so one that fails or hangs doesn't stop the swarm's clock: each serves the same
// rounds, and the client takes a beacon only under quicknet's key.
var Public = []string{
	"https://api.drand.sh/" + proto.DrandChain,
	"https://api2.drand.sh/" + proto.DrandChain,
	"https://api3.drand.sh/" + proto.DrandChain,
	"https://drand.cloudflare.com/" + proto.DrandChain,
}

// Client fetches beacons, caching for a second (a third of a round).
type Client struct {
	HTTP   *http.Client
	urls   []string     // the endpoints it reads, in turn from the last that answered
	public bool         // urls are Public: a beacon must verify under quicknet's key
	from   atomic.Int32 // the index in urls of the last endpoint that answered
	mu     sync.Mutex
	last   Beacon
	at     time.Time
}

// New returns a client for the quicknet chain at url: "" or Public's first, the URL memberships and hosts store for
// the public beacon, for every public endpoint in turn; any other URL, a test's or a fast-clock beacon's, alone.
func New(url string) *Client {
	if url == "" {
		url = proto.DrandURL
	}
	c := &Client{urls: []string{url}, HTTP: &http.Client{Timeout: 10 * time.Second}}
	if url == Public[0] {
		c.urls, c.public, c.HTTP.Timeout = Public, true, 5*time.Second
	}
	return c
}

// Last is the newest round this client fetched and when, with no request; a zero Beacon before the first fetch.
func (c *Client) Last() (Beacon, time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last, c.at
}

// Latest returns the latest round.
func (c *Client) Latest(ctx context.Context) (Beacon, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.at) < proto.Paced(time.Second) && c.last.Round > 0 {
		return c.last, nil
	}
	b, err := c.get(ctx, "/public/latest")
	if err != nil {
		return Beacon{}, err
	}
	c.last, c.at = b, time.Now()
	return b, nil
}

// Round returns round n, which drand serves for every round since its chain began: a rules-4 host ticks at a round a
// reviewer is drawn at even when it reads it late.
func (c *Client) Round(ctx context.Context, n uint64) (Beacon, error) {
	b, err := c.get(ctx, fmt.Sprintf("/public/%d", n))
	if err != nil {
		return Beacon{}, err
	}
	if b.Round != n {
		return Beacon{}, fmt.Errorf("drand: asked for round %d, got round %d", n, b.Round)
	}
	return b, nil
}

// get reads path from each endpoint in turn, from the last that answered, and keeps the one that answers now.
func (c *Client) get(ctx context.Context, path string) (Beacon, error) {
	from := int(c.from.Load())
	var errs []error
	for i := range c.urls {
		at := (from + i) % len(c.urls)
		b, err := c.getFrom(ctx, c.urls[at], path)
		if err == nil {
			c.from.Store(int32(at))
			return b, nil
		}
		errs = append(errs, err)
		if ctx.Err() != nil {
			break
		}
	}
	return Beacon{}, errors.Join(errs...)
}

func (c *Client) getFrom(ctx context.Context, url, path string) (Beacon, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url+path, nil)
	if err != nil {
		return Beacon{}, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Beacon{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Beacon{}, fmt.Errorf("drand: %s", resp.Status)
	}
	var b Beacon
	if err := json.NewDecoder(resp.Body).Decode(&b); err != nil {
		return Beacon{}, err
	}
	if b.Round == 0 {
		return Beacon{}, fmt.Errorf("drand: empty beacon")
	}
	if c.public {
		if err := beacon.VerifyHex(beacon.QuicknetPublicKey, b.Round, b.Signature); err != nil {
			return Beacon{}, fmt.Errorf("drand: %s served round %d: %w", url, b.Round, err)
		}
	}
	return b, nil
}
