// Package limits bounds what reaches a host, a standby or a relay over HTTP, as their operators set it: joins per
// swarm, joins and messages per client address, and a file whose presence pauses joins. It holds what they share: the
// token buckets, the client address a request is counted by, the pause file, how a refusal is written, and the line
// each logs at start naming its limits.
package limits

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Limits bound what members send over HTTP, each off at 0. JoinsPerMin, after a burst of JoinBurst (JoinsPerMin when
// below 1), bounds one swarm's member.join messages; IPJoinsPerHour bounds those from one client address across the
// swarms served, and IPPerMin every message from one, whatever key signed it.
type Limits struct {
	JoinsPerMin    int
	JoinBurst      int
	IPJoinsPerHour int
	IPPerMin       int
	// JoinPauseFile, if set, is a file whose presence has every member.join sent over HTTP refused.
	JoinPauseFile string
	// TrustedProxies are the peers whose X-Forwarded-For a request's client address is read from.
	TrustedProxies []netip.Prefix
}

// RateLimited is the JSON-RPC code of a message turned away for these limits rather than the rules. A member's bridge
// doesn't relay it: an honest host would look like a censor.
const RateLimited = -32005

// Limit is a token bucket's: it holds Burst tokens, and refills Rate of them each Per.
type Limit struct {
	Rate, Burst int
	Per         time.Duration
}

type bucket struct {
	lim    Limit
	tokens float64
	at     time.Time
	noted  bool // it ran dry and that was logged; logged again once it has refilled and been swept away
}

// level is the bucket's tokens at now.
func (b *bucket) level(now time.Time) float64 {
	refill := float64(now.Sub(b.at)) / float64(proto.Paced(b.lim.Per)) * float64(b.lim.Rate)
	return min(float64(b.lim.Burst), b.tokens+refill)
}

// Buckets are the token buckets of one host, standby or relay, by what they count: a swarm's joins, or one client
// address's joins or messages. The zero value is ready to use.
type Buckets struct {
	mu      sync.Mutex
	buckets map[string]*bucket
	swept   time.Time
}

// Want is a bucket a message takes from: by its key, with its limit, what a refusal says to the sender and what is
// logged when the bucket first runs dry, and which limit a refusal names to a machine.
type Want struct {
	Key, Say, Note string
	Lim            Limit
	Data           Data
}

// The limits a refusal names in its Data, as a client tells them apart: a swarm's joins, one client address's joins
// or messages, one key's messages, and joins paused by the operator.
const (
	SwarmJoins      = "swarm_joins"
	AddressJoins    = "address_joins"
	AddressMessages = "address_messages"
	KeyMessages     = "key_messages"
	PausedJoins     = "joins_paused"
)

// Data is a refusal as a program reads it, the JSON-RPC error's data: which limit turned the message away, the
// seconds Retry-After gives, and what the limit counts: the swarm's handle for its joins (which the host sets), the
// client address (an IPv6 address's /64) for the per-address limits, and at most Max messages or joins every PerS
// seconds.
type Data struct {
	Limit       string `json:"limit"`
	RetryAfterS int    `json:"retry_after_s,omitempty"`
	Swarm       string `json:"swarm,omitempty"`
	Address     string `json:"address,omitempty"`
	Max         int    `json:"max,omitempty"`
	PerS        int    `json:"per_s,omitempty"`
}

// Take takes a token from each bucket wanted, or from none: when one is dry it returns its index, how long until it
// holds a token again, and whether this is the first time it ran dry since it was last full.
func (t *Buckets) Take(now time.Time, wants []Want) (int, time.Duration, bool) {
	if len(wants) == 0 {
		return -1, 0, false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.buckets == nil {
		t.buckets = map[string]*bucket{}
	}
	if now.Sub(t.swept) > time.Minute {
		// A full bucket is one that isn't there: dropping them keeps the map to the addresses sending now.
		for k, b := range t.buckets {
			if b.level(now) >= float64(b.lim.Burst) {
				delete(t.buckets, k)
			}
		}
		t.swept = now
	}
	bs := make([]*bucket, len(wants))
	for i, w := range wants {
		b := t.buckets[w.Key]
		if b == nil {
			b = &bucket{lim: w.Lim, tokens: float64(w.Lim.Burst), at: now}
			t.buckets[w.Key] = b
		}
		b.lim = w.Lim
		if lv := b.level(now); lv < 1 {
			first := !b.noted
			b.noted = true
			wait := time.Duration((1 - lv) / float64(b.lim.Rate) * float64(proto.Paced(b.lim.Per)))
			return i, wait, first
		}
		bs[i] = b
	}
	for _, b := range bs {
		b.tokens, b.at = b.level(now)-1, now
	}
	return -1, 0, false
}

// Admit takes from every bucket wanted, or from none when one is dry: then it returns the refusal, 429 with when to
// try again, and the first time that bucket ran dry since it was full it logs the bucket's note.
func (t *Buckets) Admit(now time.Time, wants []Want, logf func(note string)) *Refusal {
	i, wait, first := t.Take(now, wants)
	if i < 0 {
		return nil
	}
	if first {
		logf(wants[i].Note)
	}
	_, in := RetryIn(wait)
	return &Refusal{Status: http.StatusTooManyRequests, Wait: wait, Msg: wants[i].Say + "; try again in " + in,
		Data: wants[i].Data}
}

// Wants are the buckets a message from addr to swarm takes from, under who's limits ("host" or "relay", as a refusal
// names it): one address's messages, and for a join one address's joins and the swarm's, named name in a refusal.
// The per-address limits count only a request from outside (ClientAddr).
func (l Limits) Wants(who, swarm, name string, addr netip.Addr, outside, join bool) []Want {
	var wants []Want
	if a := AddrKey(addr); outside && l.IPPerMin > 0 {
		wants = append(wants, Want{Key: "msg " + a, Lim: Limit{l.IPPerMin, l.IPPerMin, time.Minute},
			Say: fmt.Sprintf("the %s takes at most %s a minute from one network address, and yours (%s) "+
				"has reached that", who, Plural(l.IPPerMin, "message"), a),
			Note: fmt.Sprintf("%s is past %s a minute: refusing its messages for now", a,
				Plural(l.IPPerMin, "message")),
			Data: Data{Limit: AddressMessages, Address: a, Max: l.IPPerMin, PerS: 60}})
	}
	if a := AddrKey(addr); join && outside && l.IPJoinsPerHour > 0 {
		wants = append(wants, Want{Key: "join " + a, Lim: Limit{l.IPJoinsPerHour, l.IPJoinsPerHour, time.Hour},
			Say: fmt.Sprintf("the %s takes at most %s an hour from one network address, and yours (%s) "+
				"has reached that", who, Plural(l.IPJoinsPerHour, "new member"), a),
			Note: fmt.Sprintf("%s is past %s an hour: refusing its joins for now", a,
				Plural(l.IPJoinsPerHour, "join")),
			Data: Data{Limit: AddressJoins, Address: a, Max: l.IPJoinsPerHour, PerS: 3600}})
	}
	if join && l.JoinsPerMin > 0 {
		wants = append(wants, Want{Key: "swarm " + swarm, Lim: Limit{l.JoinsPerMin, l.burst(), time.Minute},
			Say: "the " + who + " is limiting new members of " + name + " right now",
			Note: fmt.Sprintf("past %s a minute (burst %d): refusing joins for now",
				Plural(l.JoinsPerMin, "join"), l.burst()),
			Data: Data{Limit: SwarmJoins, Max: l.JoinsPerMin, PerS: 60}})
	}
	return wants
}

// Plural is n of word as a sentence says it: "1 message", "2 messages".
func Plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return strconv.Itoa(n) + " " + word + "s"
}

func (l Limits) burst() int {
	if l.JoinBurst < 1 {
		return l.JoinsPerMin
	}
	return l.JoinBurst
}

// Bound is one limit as a host's description lists it: at most Max every PerS seconds, and for a swarm's joins the
// Burst taken before the rate applies.
type Bound struct {
	Max   int `json:"max"`
	PerS  int `json:"per_s"`
	Burst int `json:"burst,omitempty"`
}

// InForce is each limit l sets, by the name a refusal gives it, with perKey the messages one key may send a minute.
func (l Limits) InForce(perKey int) map[string]Bound {
	out := map[string]Bound{}
	if perKey > 0 {
		out[KeyMessages] = Bound{Max: perKey, PerS: 60}
	}
	if l.IPPerMin > 0 {
		out[AddressMessages] = Bound{Max: l.IPPerMin, PerS: 60}
	}
	if l.IPJoinsPerHour > 0 {
		out[AddressJoins] = Bound{Max: l.IPJoinsPerHour, PerS: 3600}
	}
	if l.JoinsPerMin > 0 {
		out[SwarmJoins] = Bound{Max: l.JoinsPerMin, PerS: 60, Burst: l.burst()}
	}
	return out
}

// Refusal is a message turned away for these limits: 429 with Retry-After past a limit, 503 while joins are paused.
// Msg says why to a person, Data to a program.
type Refusal struct {
	Status int
	Wait   time.Duration // 0 for no Retry-After
	Msg    string
	Data   Data
}

func (rf *Refusal) Error() string { return rf.Msg }

// RetryIn is a wait in whole seconds, as Retry-After gives it, and in words.
func RetryIn(d time.Duration) (int, string) {
	secs := max(1, int(math.Ceil(d.Seconds())))
	if secs < 120 {
		return secs, fmt.Sprintf("%d s", secs)
	}
	return secs, fmt.Sprintf("%d min", (secs+59)/60)
}

func (rf *Refusal) header(w http.ResponseWriter) {
	if rf.Wait > 0 {
		secs, _ := RetryIn(rf.Wait)
		w.Header().Set("Retry-After", strconv.Itoa(secs))
	}
	if rf.Data.Limit != "" {
		w.Header().Set("OAS-Limit", rf.Data.Limit)
	}
}

// data is the refusal's Data with the seconds Retry-After gives.
func (rf *Refusal) data() Data {
	d := rf.Data
	if rf.Wait > 0 {
		d.RetryAfterS, _ = RetryIn(rf.Wait)
	}
	return d
}

// WriteRPC answers a refused JSON-RPC request, as a host does: the status, Retry-After, and an error with code
// RateLimited, which a member's bridge reads and doesn't relay, its message for a person and its data for a program.
func (rf *Refusal) WriteRPC(w http.ResponseWriter, id any) {
	rf.header(w)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(rf.Status)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(map[string]any{"jsonrpc": "2.0", "id": id, "error": map[string]any{"code": RateLimited,
		"message": rf.Msg, "data": rf.data()}})
}

// WriteText answers a refused post as a relay answers every refusal: the status, Retry-After, the limit in an
// OAS-Limit header, and why in plain text.
func (rf *Refusal) WriteText(w http.ResponseWriter) {
	rf.header(w)
	http.Error(w, rf.Msg, rf.Status)
}

// JoinsPaused is what a join is told while who's operator ("host" or "relay") has paused joins.
func JoinsPaused(who string) string {
	return "this " + who + " isn't taking new members right now: its operator has paused joins. Members already in " +
		"its swarms carry on as before; try joining again later"
}

// PausedRefusal is the refusal of a join while who's operator has paused joins: 503, with no Retry-After.
func PausedRefusal(who string) *Refusal {
	return &Refusal{Status: http.StatusServiceUnavailable, Msg: JoinsPaused(who), Data: Data{Limit: PausedJoins}}
}

// Pause follows whether a pause file exists, so that a change is logged once. The zero value is ready to use.
type Pause struct {
	paused atomic.Bool
}

// Start takes whether file exists now as where it stands, so that a file present at start isn't logged as a change.
func (p *Pause) Start(file string) {
	if file != "" {
		_, err := os.Stat(file)
		p.paused.Store(err == nil)
	}
}

// Paused says whether file exists, checked each time, and logs when that changes: who ("host" or "relay") then
// refuses every member.join until it is removed. Watch and a join both call it, and whichever sees a change first logs
// it, once.
func (p *Pause) Paused(file, who string, logf func(format string, args ...any)) bool {
	if file == "" {
		return false
	}
	_, err := os.Stat(file)
	paused := err == nil
	if p.paused.Swap(paused) != paused {
		if paused {
			logf("joins paused: %s exists, so the %s refuses every member.join until it is removed", file, who)
		} else {
			logf("joins resumed: %s is gone", file)
		}
	}
	return paused
}

// PauseEvery is how often Watch looks for the pause file.
const PauseEvery = 2 * time.Second

// Watch looks for file every interval until ctx ends, so that the operator's touch or rm is logged within that
// interval, whether or not a join comes to look.
func (p *Pause) Watch(ctx context.Context, file, who string, every time.Duration,
	logf func(format string, args ...any)) {
	if file == "" {
		return
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			p.Paused(file, who, logf)
		}
	}
}

// ClientAddr is the address a request came from: its TCP peer, or, when the peer is a trusted proxy, the right-most
// address in X-Forwarded-For that isn't one. Each trusted proxy appends the address it took the request from, so no
// client can choose that address. outside is false when every address on the way is a trusted proxy's, a request
// from the operator's own machines, which the per-address limits leave alone, as they do one whose peer isn't an IP.
func ClientAddr(r *http.Request, trusted []netip.Prefix) (addr netip.Addr, outside bool) {
	peer, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return netip.Addr{}, false
	}
	addr = peer.Addr().Unmap()
	if !contains(trusted, addr) {
		return addr, true
	}
	var hops []string
	for _, v := range r.Header.Values("X-Forwarded-For") {
		hops = append(hops, strings.Split(v, ",")...)
	}
	for i := len(hops) - 1; i >= 0; i-- {
		hop := strings.TrimSpace(hops[i])
		a, err := netip.ParseAddr(hop)
		if err != nil {
			ap, err := netip.ParseAddrPort(hop)
			if err != nil {
				return addr, true // a hop no proxy wrote: count the request against the proxy that passed it on
			}
			a = ap.Addr()
		}
		a = a.Unmap()
		if !contains(trusted, a) {
			return a, true
		}
		addr = a
	}
	return addr, false
}

func contains(ps []netip.Prefix, a netip.Addr) bool {
	for _, p := range ps {
		if p.Contains(a) {
			return true
		}
	}
	return false
}

// AddrKey is what the per-address limits count by: an IPv4 address, or an IPv6 address's /64, since one machine
// commonly holds a whole /64.
func AddrKey(a netip.Addr) string {
	if a.Is6() {
		p, _ := a.Prefix(64)
		return p.String()
	}
	return a.String()
}

// ParseTrustedProxies reads a comma-separated list of CIDRs or single addresses, such as "127.0.0.0/8,::1".
func ParseTrustedProxies(s string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, f := range strings.Split(s, ",") {
		if f = strings.TrimSpace(f); f == "" {
			continue
		}
		p, err := netip.ParsePrefix(f)
		if err != nil {
			a, aerr := netip.ParseAddr(f)
			if aerr != nil {
				return nil, fmt.Errorf("trusted proxy %q is neither a CIDR nor an address", f)
			}
			a = a.Unmap()
			p = netip.PrefixFrom(a, a.BitLen())
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// Line describes the limits on one line, as a host or a relay logs them at start, with perKey the messages one key
// may send a minute.
func (l Limits) Line(perKey int) string {
	rate := func(n int, unit string) string {
		if n <= 0 {
			return "unlimited"
		}
		return fmt.Sprintf("%d/%s", n, unit)
	}
	swarm := "unlimited"
	if l.JoinsPerMin > 0 {
		swarm = fmt.Sprintf("%d/min burst %d", l.JoinsPerMin, l.burst())
	}
	pause := "none"
	if l.JoinPauseFile != "" {
		state := "absent"
		if _, err := os.Stat(l.JoinPauseFile); err == nil {
			state = "present: joins are paused"
		}
		pause = fmt.Sprintf("%s (%s)", l.JoinPauseFile, state)
	}
	proxies := "none"
	if len(l.TrustedProxies) > 0 {
		var ps []string
		for _, p := range l.TrustedProxies {
			ps = append(ps, p.String())
		}
		proxies = strings.Join(ps, ", ")
	}
	return fmt.Sprintf("limits: joins %s per swarm, %s per IP; messages %s per key, %s per IP; join pause file %s; "+
		"trusted proxies %s", swarm, rate(l.IPJoinsPerHour, "h"), rate(perKey, "min"), rate(l.IPPerMin, "min"), pause,
		proxies)
}
