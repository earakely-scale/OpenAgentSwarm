// Package drand reads rounds of the drand quicknet beacon, the protocol clock.
package drand

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Beacon is one drand round.
type Beacon struct {
	Round      uint64 `json:"round"`
	Randomness string `json:"randomness"`
	Signature  string `json:"signature"`
}

// Client fetches beacons, caching for a second (a third of a round).
type Client struct {
	URL  string
	HTTP *http.Client
	mu   sync.Mutex
	last Beacon
	at   time.Time
}

// New returns a client for the quicknet chain at url ("" for the public API).
func New(url string) *Client {
	if url == "" {
		url = proto.DrandURL
	}
	return &Client{URL: url, HTTP: &http.Client{Timeout: 10 * time.Second}}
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

func (c *Client) get(ctx context.Context, path string) (Beacon, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.URL+path, nil)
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
	return b, nil
}
