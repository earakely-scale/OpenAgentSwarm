//go:build fastclock

package main

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/drand"
)

// The beacon's rounds verify under its key, as a swarm pinning that key checks a tick's, its latest round moves on
// once a period, and a round not yet published is refused as drand refuses it.
func TestBeaconSignsItsRoundsAtItsPace(t *testing.T) {
	s := beacon.NewSigner([]byte("oas-drand test"))
	period := 50 * time.Millisecond
	c := newChain(s, time.Now().Add(-99*period), period)
	srv := httptest.NewServer(c)
	defer srv.Close()
	d := drand.New(srv.URL)
	ctx := context.Background()
	first, err := d.Latest(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if first.Round < 100 || first.Round > 101 {
		t.Fatalf("latest round %d, want 100", first.Round)
	}
	if err := beacon.VerifyHex(s.PublicKeyHex(), first.Round, first.Signature); err != nil {
		t.Fatalf("round %d: %v", first.Round, err)
	}
	old, err := d.Round(ctx, 7)
	if err != nil || beacon.VerifyHex(s.PublicKeyHex(), 7, old.Signature) != nil {
		t.Fatalf("round 7: %+v, %v", old, err)
	}
	if _, err := d.Round(ctx, first.Round+100); err == nil {
		t.Fatal("a round 100 periods ahead was served")
	}
	time.Sleep(5 * period)
	now := c.latest(time.Now())
	if now < first.Round+4 || now > first.Round+6 {
		t.Fatalf("after 5 periods the latest round is %d, from %d", now, first.Round)
	}
}
