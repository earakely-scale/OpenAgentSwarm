package drand

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// round1000 is quicknet's round 1000 as drand serves it (internal/beacon's vectors).
var round1000 = Beacon{Round: 1000, Randomness: "fe290beca10872ef2fb164d2aa4442de4566183ec51c56ff3cd603d930e54fdd",
	Signature: "b44679b9a59af2ec876b1a6b1ad52ea9b1615fc3982b19576350f93447cb1125e342b73a8dd2bacbe47e4b6b63ed5e39"}

// endpoint serves b at every path, or answers status when it isn't 200, after wait, counting the requests.
func endpoint(t *testing.T, status int, b Beacon, wait time.Duration) (string, *atomic.Int32) {
	t.Helper()
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n.Add(1)
		select {
		case <-time.After(wait):
		case <-r.Context().Done():
			return
		}
		if status != http.StatusOK {
			http.Error(w, "Failed to get beacon", status)
			return
		}
		_ = json.NewEncoder(w).Encode(b)
	}))
	t.Cleanup(srv.Close)
	return srv.URL, &n
}

// public has New read urls as the public endpoints, for the test.
func public(t *testing.T, urls ...string) *Client {
	t.Helper()
	old := Public
	Public = urls
	t.Cleanup(func() { Public = old })
	return New(urls[0])
}

// TestPublicEndpointsInTurn checks that a client of the public beacon reads the next endpoint when one fails, hangs or
// serves a beacon quicknet's key doesn't sign, and keeps reading the one that answered.
func TestPublicEndpointsInTurn(t *testing.T) {
	ctx := context.Background()
	down, downN := endpoint(t, http.StatusInternalServerError, Beacon{}, 0)
	up, upN := endpoint(t, http.StatusOK, round1000, 0)
	c := public(t, down, up)
	for range 3 {
		b, err := c.Round(ctx, 1000)
		if err != nil || b != round1000 {
			t.Fatalf("round 1000 past a failing endpoint: %+v %v", b, err)
		}
	}
	if downN.Load() != 1 || upN.Load() != 3 {
		t.Fatalf("the client asked the failing endpoint %d times and the next %d times, want 1 and 3", downN.Load(),
			upN.Load())
	}

	hung, hungN := endpoint(t, http.StatusOK, round1000, time.Minute)
	up, upN = endpoint(t, http.StatusOK, round1000, 0)
	c = public(t, hung, up)
	c.HTTP.Timeout = 100 * time.Millisecond
	if b, err := c.Latest(ctx); err != nil || b != round1000 || hungN.Load() != 1 || upN.Load() != 1 {
		t.Fatalf("the latest round past a hung endpoint: %+v %v (asked %d and %d times)", b, err, hungN.Load(),
			upN.Load())
	}

	forged := round1000
	forged.Signature = "b6b6a585449b66eb12e875b64fcbab3799861a00e4dbf092d99e969a5eac57dd3f798acf61e705fe4f093db926626807"
	liar, _ := endpoint(t, http.StatusOK, forged, 0)
	up, _ = endpoint(t, http.StatusOK, round1000, 0)
	if b, err := public(t, liar, up).Round(ctx, 1000); err != nil || b != round1000 {
		t.Fatalf("round 1000 past an endpoint serving round 2's signature for it: %+v %v", b, err)
	}

	other, _ := endpoint(t, http.StatusBadGateway, Beacon{}, 0)
	_, err := public(t, down, other).Latest(ctx)
	if err == nil || !strings.Contains(err.Error(), "500") || !strings.Contains(err.Error(), "502") {
		t.Fatalf("every endpoint failing: %v", err)
	}
}

// TestOtherBeaconAlone checks that a client of any other URL, a test's or a fast-clock soak's beacon under its own key,
// reads it alone and takes its beacons as served, as it did before the public endpoints were read in turn.
func TestOtherBeaconAlone(t *testing.T) {
	ctx := context.Background()
	own := Beacon{Round: 7, Randomness: "00", Signature: "00"}
	url, _ := endpoint(t, http.StatusOK, own, 0)
	if b, err := New(url).Latest(ctx); err != nil || b != own {
		t.Fatalf("a beacon of its own: %+v %v", b, err)
	}
	down, downN := endpoint(t, http.StatusInternalServerError, Beacon{}, 0)
	if _, err := New(down).Latest(ctx); err == nil || downN.Load() != 1 {
		t.Fatalf("a failing beacon of its own: %v, asked %d times", err, downN.Load())
	}
	if c := New(""); !c.public || !slices.Equal(c.urls, Public) {
		t.Fatalf("the default client reads %v (public %v), not the public endpoints", c.urls, c.public)
	}
}
