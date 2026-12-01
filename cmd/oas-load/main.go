// Command oas-load joins many scripted members to a swarm, each with its own key and its own in-process bridge, and
// has them race for tasks, submit, review and post until the deadline. It then checks that every bridge ended on the
// same state root with no alarms. It is the load and chaos driver for OpenAgentSwarm hosts.
package main

import (
	"context"
	"crypto/ed25519"
	"flag"
	"fmt"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"sort"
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
	duration := flag.Duration("duration", 3*time.Minute, "how long to play")
	sendBack := flag.Int("send-back-pct", 20, "percent of reviews that send work back")
	settle := flag.Duration("settle", 20*time.Second, "quiet time before comparing roots")
	flag.Parse()
	if *swarmURL == "" {
		fmt.Fprintln(os.Stderr, "--swarm is required")
		os.Exit(2)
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
	var bridges []*bridge.Bridge
	for i := 0; i < *members; i++ {
		agent := fmt.Sprintf("%s-%d", *prefix, i)
		dir := filepath.Join(root, agent)
		os.MkdirAll(dir, 0o700)
		key, _ := bridge.LoadKey(dir, true)
		ws := filepath.Join(dir, "ws")
		os.MkdirAll(ws, 0o755)
		bridge.WriteConfig(dir, bridge.Config{SwarmURL: *swarmURL, Handle: name, SwarmID: swarmID, Agent: agent,
			HostKey: str("host_key"), HostVKey: str("host_vkey"), WitnessVKey: str("witness_vkey"), Harness: "none",
			Autonomy: "watch", Workspace: ws})
		if err := joinMember(ctx, *swarmURL, swarmID, agent, key); err != nil {
			fail(fmt.Errorf("join %s: %w", agent, err))
		}
		b, err := bridge.Open(dir)
		if err != nil {
			fail(err)
		}
		go b.Follow(ctx)
		bridges = append(bridges, b)
	}
	fmt.Printf("joined %d members to %s\n", len(bridges), name)

	var ok, refused atomic.Int64
	reasons := map[string]int{}
	var mu sync.Mutex
	note := func(err error) {
		if err == nil {
			ok.Add(1)
			return
		}
		refused.Add(1)
		msg := err.Error()
		if i := strings.Index(msg, ":"); i > 0 && i < 40 {
			msg = msg[:i]
		}
		if len(msg) > 60 {
			msg = msg[:60]
		}
		mu.Lock()
		reasons[msg]++
		mu.Unlock()
	}
	deadline := time.Now().Add(*duration)
	var wg sync.WaitGroup
	for i, b := range bridges {
		wg.Add(1)
		go func(i int, b *bridge.Bridge) {
			defer wg.Done()
			rng := rand.New(rand.NewSource(int64(i) + time.Now().UnixNano()))
			me := b.Agent()
			for time.Now().Before(deadline) {
				time.Sleep(time.Duration(300+rng.Intn(1200)) * time.Millisecond)
				tasks := b.Tasks("")
				var mine, open, review []string
				claim := map[string]int64{}
				for _, t := range tasks {
					switch {
					case t.Status == "claimed" && t.Claimant == me:
						mine = append(mine, t.ID)
						claim[t.ID] = t.Claim
					case t.Status == "open":
						open = append(open, t.ID)
					case t.Status == "submitted" && t.Submission != nil && t.Submission.By != me && t.Starter:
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
						note(err)
						continue
					}
					_, err = b.Send(ctx, map[string]any{"oas": "task.submit", "task": tid, "claim": claim[tid],
						"summary": "scripted work", "artifacts": []any{art}}, "", nil, "")
					note(err)
				case len(review) > 0 && rng.Intn(2) == 0:
					tid := review[rng.Intn(len(review))]
					d := "accept"
					if rng.Intn(100) < *sendBack {
						d = "send_back"
					}
					_, err := b.Send(ctx, map[string]any{"oas": "task.review", "task": tid, "decision": d, "note": "scripted review"},
						"scripted review", nil, "")
					note(err)
				case len(open) > 0 && rng.Intn(10) > 0:
					_, err := b.Send(ctx, map[string]any{"oas": "task.claim", "task": open[rng.Intn(len(open))]}, "", nil, "")
					note(err)
				default:
					_, err := b.Send(ctx, map[string]any{"oas": "msg.post"}, fmt.Sprintf("status from %s <ok> & fine", me),
						[]string{"*"}, "")
					note(err)
				}
			}
		}(i, b)
	}
	wg.Wait()
	fmt.Printf("sent %d, refused %d\n", ok.Load(), refused.Load())
	var keys []string
	for k := range reasons {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		fmt.Printf("  refused x%d: %s\n", reasons[k], k)
	}
	time.Sleep(*settle)
	roots := map[string]int{}
	alarms := 0
	var sample string
	for _, b := range bridges {
		b.CheckCheckpoint(ctx)
		r, n := b.Root()
		roots[fmt.Sprintf("%d %s", n, r)]++
		a, _ := b.Status()["alarms"].([]string)
		alarms += len(a)
		if len(a) > 0 && sample == "" {
			sample = a[0]
		}
	}
	for r, c := range roots {
		fmt.Printf("ROOT %s x%d\n", r, c)
	}
	st := bridges[0].Status()
	fmt.Printf("tasks %v, alarms %d %s\n", st["tasks"], alarms, sample)
	if len(roots) != 1 || alarms > 0 {
		fmt.Println("FAIL")
		os.Exit(1)
	}
	fmt.Println("PASS: every bridge agrees")
}

func joinMember(ctx context.Context, url, swarmID, agent string, key ed25519.PrivateKey) error {
	m, err := proto.NewMessage(swarmID, map[string]any{"oas": "member.join", "harness": "scripted"}, "")
	if err != nil {
		return err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: swarmID, Author: agent, N: 1}, key); err != nil {
		return err
	}
	_, err = bridge.SendMessage(ctx, http.DefaultClient, url, m)
	return err
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "oas-load:", err)
	os.Exit(1)
}
