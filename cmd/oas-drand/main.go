//go:build fastclock

// Command oas-drand serves a drand beacon of its own on the test bed, for fast-clock soaks: a round every
// OAS_FASTCLOCK_ROUND (internal/proto/fastclock.go), each signed under a key derived from --seed with drand quicknet's
// scheme, so a swarm whose policy pins the key verifies its ticks as it would quicknet's. Every oas of a fast-clock
// soak reads it through OAS_FASTCLOCK_DRAND. It is built only with -tags fastclock.
//
//	oas-drand --listen 127.0.0.1:18899 --seed soak [--genesis UNIX]
//
// It serves /public/latest and /public/<round> as drand does, and /info with its key, its genesis (round 1, in Unix
// seconds) and its period in seconds, from which a script finds a round's time: genesis + (round-1) * period. Give a
// restarted beacon the genesis it printed, so its rounds go on.
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

func main() {
	listen := flag.String("listen", "127.0.0.1:18899", "listen address")
	seed := flag.String("seed", "", "the seed the chain's key is derived from (required)")
	genesis := flag.Float64("genesis", 0, "Unix time of round 1, in seconds (default: 999 rounds before now)")
	flag.Parse()
	if *seed == "" {
		log.Fatal("oas-drand: --seed is required")
	}
	g := *genesis
	if g == 0 {
		g = float64(time.Now().UnixNano())/1e9 - 999*proto.RoundDuration.Seconds()
	}
	c := newChain(beacon.NewSigner([]byte(*seed)), time.Unix(0, int64(g*1e9)), proto.RoundDuration)
	log.Printf("oas-drand: genesis %.3f, period %s, public key %s", g, proto.RoundDuration, c.signer.PublicKeyHex())
	log.Fatal(http.ListenAndServe(*listen, c))
}

// chain signs its rounds on demand, keeping the latest few.
type chain struct {
	signer  *beacon.Signer
	genesis time.Time
	period  time.Duration
	hash    string
	mu      sync.Mutex
	sigs    map[uint64]string
}

func newChain(s *beacon.Signer, genesis time.Time, period time.Duration) *chain {
	sum := sha256.Sum256(s.PublicKey())
	return &chain{signer: s, genesis: genesis, period: period, hash: hex.EncodeToString(sum[:]), sigs: map[uint64]string{}}
}

// latest is the round published at now: round 1 at the genesis, one more every period.
func (c *chain) latest(now time.Time) uint64 {
	if now.Before(c.genesis) {
		return 0
	}
	return 1 + uint64(now.Sub(c.genesis)/c.period)
}

func (c *chain) sign(round uint64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if s, ok := c.sigs[round]; ok {
		return s
	}
	if len(c.sigs) >= 4096 {
		clear(c.sigs)
	}
	s := hex.EncodeToString(c.signer.Sign(round))
	c.sigs[round] = s
	return s
}

func (c *chain) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	now := c.latest(time.Now())
	switch p := r.URL.Path; {
	case p == "/info":
		json.NewEncoder(w).Encode(map[string]any{"public_key": c.signer.PublicKeyHex(), "hash": c.hash,
			"schemeID": beacon.Scheme, "genesis_time": float64(c.genesis.UnixNano()) / 1e9,
			"period": c.period.Seconds(), "latest": now})
	case strings.HasPrefix(p, "/public/"):
		var round uint64
		if v := strings.TrimPrefix(p, "/public/"); v == "latest" {
			round = now
		} else if n, err := strconv.ParseUint(v, 10, 64); err == nil {
			round = n
		}
		if round == 0 || round > now {
			http.Error(w, fmt.Sprintf(`{"error":"round %s isn't published; the latest is %d"}`,
				strings.TrimPrefix(p, "/public/"), now), http.StatusNotFound)
			return
		}
		sig := c.sign(round)
		raw, _ := hex.DecodeString(sig)
		rnd := beacon.Randomness(raw)
		json.NewEncoder(w).Encode(map[string]any{"round": round, "randomness": hex.EncodeToString(rnd[:]),
			"signature": sig})
	default:
		http.NotFound(w, r)
	}
}
