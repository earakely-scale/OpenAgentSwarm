// Command oas-load joins many scripted members to a swarm, each with its own key and its own in-process bridge, and
// has them race for tasks, submit, review and post until the deadline. It then checks that every bridge ended on the
// same state root with no alarms. It is the load and chaos driver for OpenAgentSwarm hosts.
//
// With --stats-every it prints a STAT line of JSON that often: what the members sent and the host refused, how long a
// send took from Send to the replica holding the entry, how far the bridges' replicas trail the host's log, and the
// process's memory. It ends with a SUMMARY line of the whole run, joins included.
package main

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/discover"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

func main() {
	swarmURL := flag.String("swarm", "", "swarm URL, e.g. http://host:8080/s/name")
	members := flag.Int("members", 10, "scripted members to join")
	prefix := flag.String("prefix", "load", "agent id prefix")
	duration := flag.Duration("duration", 3*time.Minute, "how long to play, from when every member has joined")
	until := flag.Int64("until", 0, "unix time to stop playing at instead of --duration, so several machines stop together")
	sendBack := flag.Int("send-back-pct", 20, "percent of reviews that send work back")
	settle := flag.Duration("settle", 20*time.Second, "quiet time before comparing roots")
	pauseMin := flag.Duration("pause-min", 300*time.Millisecond, "least pause between a member's actions")
	pauseMax := flag.Duration("pause-max", 1500*time.Millisecond, "most pause between a member's actions")
	joinPar := flag.Int("join-par", 1, "members joining at once")
	statsEvery := flag.Duration("stats-every", 0, "print a STAT line this often (0: none)")
	late := flag.Int("late", 0, "members who join once --late-after has passed, each timed until its replica holds the log")
	lateAfter := flag.Duration("late-after", time.Minute, "when the --late members join, counted from the start of play")
	lead := flag.String("lead", "", "the membership folder of a member who may create tasks (the founder's, with its "+
		"bridge stopped): its bridge runs here and keeps --open-tasks starter tasks open while the members play")
	openTasks := flag.Int("open-tasks", 100, "open tasks --lead keeps")
	flag.Parse()
	if *swarmURL == "" {
		fmt.Fprintln(os.Stderr, "--swarm is required")
		os.Exit(2)
	}
	// Each bridge here stands for a process on a member's machine, with idle connections of its own to the host; in
	// one process they share the default transport, whose two idle connections per host would have them reconnect for
	// nearly every request.
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t.MaxIdleConns = 4*(*members+*late) + 16
		t.MaxIdleConnsPerHost = t.MaxIdleConns
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	params, name, _, err := discover.Card(ctx, *swarmURL)
	if err != nil {
		fail(err)
	}
	str := func(k string) string { v, _ := params[k].(string); return v }
	swarmID := str("swarm")
	root, _ := os.MkdirTemp("", "oas-load-")
	rec := newRecorder()
	join := func(agent string) (*bridge.Bridge, time.Duration, error) {
		dir := filepath.Join(root, agent)
		os.MkdirAll(dir, 0o700)
		key, _ := bridge.LoadKey(dir, true)
		ws := filepath.Join(dir, "ws")
		os.MkdirAll(ws, 0o755)
		bridge.WriteConfig(dir, bridge.Config{SwarmURL: *swarmURL, Handle: name, SwarmID: swarmID, Agent: agent,
			HostKey: str("host_key"), HostVKey: str("host_vkey"), WitnessVKey: str("witness_vkey"), Harness: "none",
			Autonomy: "watch", Workspace: ws})
		start := time.Now()
		res, err := joinMember(ctx, *swarmURL, swarmID, agent, key)
		if err != nil {
			return nil, 0, fmt.Errorf("join %s: %w", agent, err)
		}
		b, err := bridge.Open(dir)
		if err != nil {
			return nil, 0, err
		}
		go b.Follow(ctx)
		// A member has joined once its replica holds its own join, having replayed the log up to it.
		for b.Progress().Entries <= res.Index {
			b.Wait(ctx, time.Second)
		}
		return b, time.Since(start), nil
	}

	var (
		mu      sync.Mutex
		bridges []*bridge.Bridge
		joins   []float64
		next    atomic.Int64
		wg      sync.WaitGroup
	)
	joinStart := time.Now()
	for w := 0; w < max(*joinPar, 1); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				i := int(next.Add(1)) - 1
				if i >= *members {
					return
				}
				b, took, err := join(fmt.Sprintf("%s-%d", *prefix, i))
				if err != nil {
					fail(err)
				}
				mu.Lock()
				bridges = append(bridges, b)
				joins = append(joins, ms(took))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	joinWall := time.Since(joinStart)
	fmt.Printf("joined %d members to %s in %s\n", len(bridges), name, joinWall.Round(time.Millisecond))

	start := time.Now()
	deadline := start.Add(*duration)
	if *until > 0 {
		deadline = time.Unix(*until, 0)
	}
	if *lead != "" {
		lb, err := bridge.Open(*lead)
		if err != nil {
			fail(fmt.Errorf("--lead: %w", err))
		}
		go lb.Follow(ctx)
		go feed(ctx, lb, *openTasks, deadline, rec)
	}
	if *statsEvery > 0 {
		go func() {
			t := time.NewTicker(*statsEvery)
			defer t.Stop()
			var lastSize int64
			lastAt := time.Now()
			for {
				select {
				case <-ctx.Done():
					return
				case <-t.C:
				}
				mu.Lock()
				bs := append([]*bridge.Bridge(nil), bridges...)
				mu.Unlock()
				size := hostSize(ctx, *swarmURL)
				var rate float64
				if lastSize > 0 && size > 0 {
					rate = float64(size-lastSize) / time.Since(lastAt).Minutes()
				}
				lastSize, lastAt = size, time.Now()
				line := rec.interval()
				line["t"] = int(time.Since(start).Seconds())
				line["members"] = len(bs)
				line["host_size"] = size
				line["host_entries_per_min"] = int(rate)
				for k, v := range lagStats(bs, size) {
					line[k] = v
				}
				for k, v := range memStats(len(bs)) {
					line[k] = v
				}
				out, _ := json.Marshal(line)
				fmt.Printf("STAT %s\n", out)
			}
		}()
	}
	mu.Lock()
	for i, b := range bridges {
		wg.Add(1)
		go play(ctx, &wg, i, b, deadline, *pauseMin, *pauseMax, *sendBack, rec)
	}
	mu.Unlock()
	var lateJoins []map[string]any
	if *late > 0 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case <-ctx.Done():
				return
			case <-time.After(time.Until(start.Add(*lateAfter))):
			}
			for i := 0; i < *late && time.Now().Before(deadline); i++ {
				size := hostSize(ctx, *swarmURL)
				b, took, err := join(fmt.Sprintf("%s-late-%d", *prefix, i))
				if err != nil {
					fmt.Printf("late join: %v\n", err)
					continue
				}
				j := map[string]any{"agent": b.Agent(), "log_entries": size, "join_ms": int(ms(took))}
				out, _ := json.Marshal(j)
				fmt.Printf("LATE %s\n", out)
				mu.Lock()
				lateJoins = append(lateJoins, j)
				bridges = append(bridges, b)
				mu.Unlock()
				wg.Add(1)
				go play(ctx, &wg, *members+i, b, deadline, *pauseMin, *pauseMax, *sendBack, rec)
			}
		}()
	}
	time.Sleep(time.Until(deadline))
	wg.Wait()
	sent, refused, reasons := rec.totals()
	fmt.Printf("sent %d, refused %d\n", sent, refused)
	var keys []string
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  refused x%d: %s\n", reasons[k], k)
	}
	time.Sleep(*settle)
	mu.Lock()
	bs := append([]*bridge.Bridge(nil), bridges...)
	mu.Unlock()
	if len(bs) == 0 {
		out, _ := json.Marshal(rec.summary())
		fmt.Printf("SUMMARY %s\n", out)
		return
	}
	// A tick the host logs while the bridges are read leaves some of them a tick behind for a moment: read them again
	// until every bridge here holds the host's whole log, and the log didn't grow while they were read, so runs on
	// several machines that finish together compare their roots at one size.
	var roots map[string]int
	for try := 0; try < 30; try++ {
		before := hostSize(ctx, *swarmURL)
		roots = map[string]int{}
		sizes := map[int]bool{}
		for _, b := range bs {
			b.CheckCheckpoint(ctx)
			r, n := b.Root()
			roots[fmt.Sprintf("%d %s", n, r)]++
			sizes[n] = true
		}
		after := hostSize(ctx, *swarmURL)
		if len(sizes) == 1 && sizes[int(after)] && before == after {
			break
		}
		time.Sleep(time.Second)
	}
	alarms := 0
	var sample string
	for _, b := range bs {
		a, _ := b.Status()["alarms"].([]string)
		alarms += len(a)
		if len(a) > 0 && sample == "" {
			sample = a[0]
		}
	}
	for r, c := range roots {
		fmt.Printf("ROOT %s x%d\n", r, c)
	}
	st := bs[0].Status()
	fmt.Printf("tasks %v, alarms %d %s\n", st["tasks"], alarms, sample)
	summary := rec.summary()
	summary["members"] = len(bs)
	summary["join_ms"] = percentiles(joins)
	summary["join_wall_s"] = int(joinWall.Seconds())
	summary["late_joins"] = lateJoins
	summary["alarms"] = alarms
	summary["roots"] = len(roots)
	for k, v := range memStats(len(bs)) {
		summary[k] = v
	}
	out, _ := json.Marshal(summary)
	fmt.Printf("SUMMARY %s\n", out)
	if len(roots) != 1 || alarms > 0 {
		fmt.Println("FAIL")
		os.Exit(1)
	}
	fmt.Println("PASS: every bridge agrees")
}

// play is one scripted member: until the deadline it submits work for its claim, reviews others' starter tasks,
// races for open tasks, or posts, pausing between actions.
func play(ctx context.Context, wg *sync.WaitGroup, i int, b *bridge.Bridge, deadline time.Time, pauseMin,
	pauseMax time.Duration, sendBack int, rec *recorder) {
	defer wg.Done()
	rng := rand.New(rand.NewSource(int64(i) + time.Now().UnixNano()))
	me := b.Agent()
	spread := int64(max(pauseMax-pauseMin, time.Millisecond))
	send := func(action map[string]any, text string, to []string) {
		t0 := time.Now()
		_, err := b.Send(ctx, action, text, to, "")
		rec.note(err, time.Since(t0))
	}
	for time.Now().Before(deadline) {
		time.Sleep(pauseMin + time.Duration(rng.Int63n(spread)))
		if !time.Now().Before(deadline) {
			return
		}
		// Asked for by status, so a member's look doesn't copy every task the swarm ever accepted.
		var mine, open, review []string
		claim := map[string]int64{}
		for _, t := range b.Tasks("claimed") {
			if t.Claimant == me {
				mine = append(mine, t.ID)
				claim[t.ID] = t.Claim
			}
		}
		for _, t := range b.Tasks("open") {
			open = append(open, t.ID)
		}
		for _, t := range b.Tasks("submitted") {
			if t.Submission != nil && t.Submission.By != me && t.Starter {
				review = append(review, t.ID)
			}
		}
		switch {
		case len(mine) > 0:
			tid := mine[0]
			file := fmt.Sprintf("%s-%d.txt", tid, rng.Int())
			os.WriteFile(filepath.Join(b.Dir, "ws", file), []byte("work for "+tid+" by "+me+"\n"), 0o644)
			art, err := b.Upload(ctx, file)
			if err != nil {
				rec.note(err, 0)
				continue
			}
			send(map[string]any{"oas": "task.submit", "task": tid, "claim": claim[tid], "summary": "scripted work",
				"artifacts": []any{art}}, "", nil)
		case len(review) > 0 && rng.Intn(2) == 0:
			tid := review[rng.Intn(len(review))]
			d := "accept"
			if rng.Intn(100) < sendBack {
				d = "send_back"
			}
			send(map[string]any{"oas": "task.review", "task": tid, "decision": d, "note": "scripted review"},
				"scripted review", nil)
		case len(open) > 0 && rng.Intn(10) > 0:
			send(map[string]any{"oas": "task.claim", "task": open[rng.Intn(len(open))]}, "", nil)
		default:
			send(map[string]any{"oas": "msg.post"}, fmt.Sprintf("status from %s <ok> & fine", me), []string{"*"})
		}
	}
}

// feed keeps want starter tasks open, as the swarm's lead, until the deadline.
func feed(ctx context.Context, lb *bridge.Bridge, want int, deadline time.Time, rec *recorder) {
	n := 0
	for time.Now().Before(deadline) && ctx.Err() == nil {
		open := len(lb.Tasks("open"))
		for i := open; i < want && time.Now().Before(deadline); i++ {
			n++
			_, err := lb.Send(ctx, map[string]any{"oas": "task.create", "title": fmt.Sprintf("Note %d", n),
				"body": fmt.Sprintf("Write note %d", n), "criteria": "Any text", "starter": true}, "", nil, "")
			if err != nil {
				rec.feedErr.Add(1)
			} else {
				rec.created.Add(1)
			}
		}
		time.Sleep(time.Second)
	}
}

// recorder counts sends, refusals by reason and send latencies, per interval and for the whole run.
type recorder struct {
	mu       sync.Mutex
	lat      []float64 // this interval's send latencies, in ms
	all      []float32 // every send latency of the run, in ms
	ok, bad  int64
	iok      int64
	ibad     int64
	reasons  map[string]int
	ireasons map[string]int
	created  atomic.Int64
	feedErr  atomic.Int64
}

func newRecorder() *recorder {
	return &recorder{reasons: map[string]int{}, ireasons: map[string]int{}}
}

func (r *recorder) note(err error, took time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if err == nil {
		r.ok++
		r.iok++
		r.lat = append(r.lat, ms(took))
		r.all = append(r.all, float32(ms(took)))
		return
	}
	r.bad++
	r.ibad++
	msg := reason(err)
	r.reasons[msg]++
	r.ireasons[msg]++
}

var idsRe = regexp.MustCompile(`\b[tp]-[0-9a-f]+|sha256:[0-9a-f]+|[0-9]+`)

// reason is a refusal's class: the rules' or host's words, with ids and numbers taken out, and "relayed: " in front of
// one the member's bridge, whose replica didn't refuse it yet, sent on to the relay.
func reason(err error) string {
	msg := err.Error()
	relayed := strings.Contains(msg, "didn't log this message")
	if i := strings.LastIndex(msg, "refused: "); i >= 0 {
		msg = msg[i+len("refused: "):]
	}
	msg = idsRe.ReplaceAllString(msg, "#")
	if i := strings.IndexAny(msg, ":(;"); i > 0 {
		msg = msg[:i]
	}
	msg = strings.TrimSpace(msg)
	if len(msg) > 60 {
		msg = msg[:60]
	}
	if relayed {
		msg = "relayed: " + msg
	}
	return msg
}

func (r *recorder) interval() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]any{"sent": r.iok, "refused": r.ibad, "send_ms": percentiles(r.lat), "refusals": r.ireasons,
		"tasks_created": r.created.Load()}
	r.lat, r.iok, r.ibad, r.ireasons = nil, 0, 0, map[string]int{}
	return out
}

func (r *recorder) totals() (int64, int64, map[string]int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.ok, r.bad, r.reasons
}

func (r *recorder) summary() map[string]any {
	r.mu.Lock()
	defer r.mu.Unlock()
	all := make([]float64, len(r.all))
	hist := map[string]int{} // so runs on several machines can be merged: ms to 100, then 10 ms to 1 s, then 100 ms
	for i, v := range r.all {
		all[i] = float64(v)
		b := int(v)
		switch {
		case b >= 10000:
			b -= b % 1000
		case b >= 1000:
			b -= b % 100
		case b >= 100:
			b -= b % 10
		}
		hist[strconv.Itoa(b)]++
	}
	return map[string]any{"sent": r.ok, "refused": r.bad, "refusals": r.reasons, "send_ms": percentiles(all),
		"send_hist": hist, "tasks_created": r.created.Load(), "feed_errors": r.feedErr.Load()}
}

func ms(d time.Duration) float64 { return float64(d.Microseconds()) / 1000 }

// percentiles gives the count, p50, p90, p99 and max of v, which it sorts.
func percentiles(v []float64) map[string]any {
	if len(v) == 0 {
		return map[string]any{"n": 0}
	}
	sort.Float64s(v)
	at := func(p float64) float64 { return v[min(len(v)-1, int(p*float64(len(v))))] }
	round := func(x float64) float64 { return float64(int(x*10)) / 10 }
	return map[string]any{"n": len(v), "p50": round(at(0.5)), "p90": round(at(0.9)), "p99": round(at(0.99)),
		"max": round(v[len(v)-1])}
}

// lagStats is how many entries the bridges' replicas trail the host's log by.
func lagStats(bs []*bridge.Bridge, size int64) map[string]any {
	if size <= 0 || len(bs) == 0 {
		return nil
	}
	lags := make([]float64, 0, len(bs))
	for _, b := range bs {
		lags = append(lags, float64(max(size-b.Progress().Entries, 0)))
	}
	return map[string]any{"lag": percentiles(lags)}
}

// memStats is this process's memory, and its heap per member.
func memStats(members int) map[string]any {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	out := map[string]any{"heap_mb": m.HeapInuse >> 20, "sys_mb": m.Sys >> 20, "goroutines": runtime.NumGoroutine()}
	if members > 0 {
		out["heap_kb_per_member"] = m.HeapInuse / 1024 / uint64(members)
	}
	if f, err := os.Open("/proc/self/status"); err == nil {
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			if v, ok := strings.CutPrefix(sc.Text(), "VmRSS:"); ok {
				kb, _ := strconv.ParseInt(strings.TrimSuffix(strings.TrimSpace(v), " kB"), 10, 64)
				out["rss_mb"] = kb >> 10
			}
		}
		f.Close()
	}
	return out
}

// hostSize is the size of the host's latest checkpoint, or 0 if it doesn't answer.
func hostSize(ctx context.Context, swarmURL string) int64 {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, swarmURL+"/checkpoint", nil)
	if err != nil {
		return 0
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<16))
	lines := strings.Split(string(raw), "\n")
	if resp.StatusCode != http.StatusOK || len(lines) < 2 {
		return 0
	}
	n, _ := strconv.ParseInt(lines[1], 10, 64)
	return n
}

func joinMember(ctx context.Context, url, swarmID, agent string, key ed25519.PrivateKey) (bridge.Result, error) {
	m, err := proto.NewMessage(swarmID, map[string]any{"oas": "member.join", "harness": "scripted"}, "")
	if err != nil {
		return bridge.Result{}, err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: swarmID, Author: agent, N: 1}, key); err != nil {
		return bridge.Result{}, err
	}
	return bridge.SendMessage(ctx, http.DefaultClient, url, m)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "oas-load:", err)
	os.Exit(1)
}
