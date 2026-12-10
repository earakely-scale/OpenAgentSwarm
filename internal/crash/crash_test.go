//go:build crash

// Package crash is a process-level crash harness. It runs the real oas binary as a host with a witness, a relay, a
// standby and three member bridges that keep sending, SIGKILLs one of them at random moments, sometimes cuts the file
// it was appending to short as a power cut or a full disk would, restarts it, and after every few kills checks what a
// crash must never cost: an acknowledged message, a checkpoint, agreement between replicas, a clean start, or the key
// the log holds for a member (on rules 4 one member rotates its key now and then, so kills land mid-rotation, and
// another starts from a witnessed snapshot, its replica now and then emptied so it starts from one again).
//
//	go test -tags crash -run TestCrash -v ./internal/crash/
//
// OAS_CRASH_KILLS sets the number of kills (default 200), OAS_CRASH_SEED the random seed, OAS_BIN a prebuilt binary,
// OAS_CRASH_RULES the swarm's rules (default 3 or 4 by the seed), OAS_CRASH_KEEP_GOING=1 keeps killing after a check
// fails, and OAS_CRASH_TMPFS a small tmpfs for TestDiskFull, which fills it OAS_CRASH_FULL_ROUNDS times (default 3)
// while the swarm runs.
package crash

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/beacon"
	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// proc is one oas process the harness can kill and start again with the same arguments.
type proc struct {
	name  string
	args  []string
	env   []string
	ready func(context.Context) bool
	tear  func(r *rand.Rand) // cuts the file the process appends to short, as a write cut off midway leaves it
	logf  string

	mu   sync.Mutex
	cmd  *exec.Cmd
	done chan struct{}
}

func (p *proc) start(bin string) error {
	out, err := os.OpenFile(p.logf, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "==== start %s\n", time.Now().Format(time.RFC3339Nano))
	cmd := exec.Command(bin, p.args...)
	cmd.Env = append(os.Environ(), p.env...)
	cmd.Stdout, cmd.Stderr = out, out
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := cmd.Start(); err != nil {
		out.Close()
		return err
	}
	done := make(chan struct{})
	go func() { cmd.Wait(); out.Close(); close(done) }()
	p.mu.Lock()
	p.cmd, p.done = cmd, done
	p.mu.Unlock()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case <-done:
			return fmt.Errorf("%s exited while starting: %s", p.name, tail(p.logf))
		default:
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		ok := p.ready(ctx)
		cancel()
		if ok {
			return nil
		}
		time.Sleep(50 * time.Millisecond)
	}
	return fmt.Errorf("%s didn't become ready in 20 s: %s", p.name, tail(p.logf))
}

func (p *proc) kill() {
	p.mu.Lock()
	cmd, done := p.cmd, p.done
	p.mu.Unlock()
	if cmd == nil {
		return
	}
	syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	<-done
}

func (p *proc) alive() bool {
	p.mu.Lock()
	done := p.done
	p.mu.Unlock()
	select {
	case <-done:
		return false
	default:
		return true
	}
}

func tail(path string) string {
	raw, _ := os.ReadFile(path)
	if len(raw) > 1500 {
		raw = raw[len(raw)-1500:]
	}
	return string(raw)
}

// freePort picks a free port below the kernel's ephemeral range, so a port the harness hands to a process it
// restarts isn't given to some other socket meanwhile, and harnesses running side by side rarely meet.
func freePort(t *testing.T) string {
	for i := 0; i < 1000; i++ {
		addr := fmt.Sprintf("127.0.0.1:%d", 10000+rand.Intn(20000))
		if ln, err := net.Listen("tcp", addr); err == nil {
			ln.Close()
			return addr
		}
	}
	t.Fatal("no free port")
	return ""
}

func httpOK(url string) func(context.Context) bool {
	return func(ctx context.Context) bool {
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return false
		}
		resp.Body.Close()
		return resp.StatusCode == http.StatusOK
	}
}

func getJSON(url string, out any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: %s %s", url, resp.Status, raw)
	}
	if out == nil {
		return nil
	}
	if p, ok := out.(*[]byte); ok {
		*p = raw
		return nil
	}
	return json.Unmarshal(raw, out)
}

func buildOAS(t *testing.T) string {
	if bin := os.Getenv("OAS_BIN"); bin != "" {
		return bin
	}
	bin := filepath.Join(t.TempDir(), "oas")
	out, err := exec.Command("go", "build", "-o", bin, "../../cmd/oas").CombinedOutput()
	if err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	return bin
}

// swarm is the running system under test.
type swarm struct {
	t        *testing.T
	bin      string
	root     string
	hostURL  string
	sbURL    string
	relayURL string
	wDir     string
	id       string
	hostVKey string
	wVKey    string
	sbVKey   string
	origin   string

	host, witness, relay, standby *proc
	bridges                       []*proc
	members                       []string // membership folders, by bridge
	procs                         []*proc

	gate sync.RWMutex // senders hold it for reading; a check takes it to pause them

	mu        sync.Mutex
	acked     map[string]int64 // message id -> the log index its sender was told
	sent      int
	failed    int
	rules     int // the swarm's rules: rotations run only on rules 4
	emptied   int // times m2's replica was emptied, so it started from a snapshot again
	rotations int // oas rotate-key runs that reported the new key in the log
	cutShort  int // runs that didn't: a kill or an outage stopped them, and the bridge finishes them
	cpMax     int64
	cpSeen    map[int64]string // checkpoint size -> root, every one the host signed that the harness saw
	sbMax     int64
	wCosigned int64 // the largest size the witness cosigned, by the checkpoints the host served
	wFile     int64 // the size the witness's own file held at the last check
	relaySeen map[int64]string
	problems  []string
	alarms    map[string]bool
}

func (s *swarm) problem(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	s.mu.Lock()
	s.problems = append(s.problems, msg)
	s.mu.Unlock()
	s.t.Errorf("%s", msg)
}

// fakeDrand serves a round a second, three times drand's pace, so the relay's grace of 20 rounds passes in 20 s:
// still twice the 10 s in which a bridge resends a message the relay holds, as a minute is six times it in a real
// swarm. A faster clock would find a host that was down for seconds censoring.
func fakeDrand(t *testing.T) string {
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		round := 1000 + uint64(time.Since(start)/time.Second)
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"%x"}`, round, crashBeacon.Sign(round))
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

// crashBeacon signs the fake drand's rounds; a rules-4 swarm, which verifies every tick's signature, pins its key.
var crashBeacon = beacon.NewSigner([]byte("oas crash harness"))

// tearAppend appends a cut-off record to path: what a write the process didn't finish leaves behind.
func tearAppend(path string, partial []byte) {
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return
	}
	f.Write(partial)
	f.Close()
}

func tearLine(r *rand.Rand, path string) {
	line := []byte(`{"index":999999,"id":"sha256:` + strings.Repeat("0f", 32) + `","message":{"x":1}}`)
	tearAppend(path, line[:1+r.Intn(len(line)-1)])
}

func startSwarm(t *testing.T, root string, rules int) *swarm {
	bin := buildOAS(t)
	drandURL := fakeDrand(t)
	s := &swarm{t: t, bin: bin, root: root, rules: rules, acked: map[string]int64{}, cpSeen: map[int64]string{},
		relaySeen: map[int64]string{}, alarms: map[string]bool{}}
	hostAddr, wAddr, rAddr, sbAddr := freePort(t), freePort(t), freePort(t), freePort(t)
	s.hostURL, s.sbURL, s.relayURL = "http://"+hostAddr, "http://"+sbAddr, "http://"+rAddr
	wURL := "http://" + wAddr
	s.wDir = filepath.Join(root, "witness")
	// The witness learns the swarm's log from the host's log list, as a deployment's does.
	s.witness = &proc{name: "witness", args: []string{"witness", "--dir", s.wDir, "--name", "crash-witness",
		"--listen", wAddr, "--log-list", s.hostURL + "/witness/logs"},
		ready: httpOK(wURL + "/info"), logf: filepath.Join(root, "witness.log"),
		tear: func(r *rand.Rand) {
			os.WriteFile(filepath.Join(s.wDir, "logs.json.tmp"), []byte(`{"crash-host/s/`), 0o600)
		}}
	s.relay = &proc{name: "relay", args: []string{"relay", "serve", "--dir", filepath.Join(root, "relay"), "--name",
		"crash-relay", "--listen", rAddr, "--drand-url", drandURL}, ready: httpOK(s.relayURL + "/relay/v1/info"),
		logf: filepath.Join(root, "relay.log"),
		tear: func(r *rand.Rand) { tearLine(r, filepath.Join(root, "relay", "swarms", s.id+".jsonl")) }}
	for _, p := range []*proc{s.witness, s.relay} {
		if err := p.start(bin); err != nil {
			t.Fatal(err)
		}
	}
	var wInfo struct{ VKey string }
	if err := getJSON(wURL+"/info", &wInfo); err != nil {
		t.Fatal(err)
	}
	s.wVKey = wInfo.VKey
	hostDir := filepath.Join(root, "host")
	s.host = &proc{name: "host", args: []string{"host", "--dir", hostDir, "--name", "crash-host", "--url", s.hostURL,
		"--listen", hostAddr, "--tick", "1s", "--witness-url", wURL, "--witness-vkey", s.wVKey, "--drand-url", drandURL,
		"--rate", "100000"}, ready: httpOK(s.hostURL + "/.well-known/oas-host.json"), logf: filepath.Join(root, "host.log"),
		tear: func(r *rand.Rand) {
			garbage := make([]byte, 1+r.Intn(31))
			r.Read(garbage)
			tearAppend(filepath.Join(hostDir, "swarms", "crash", "log", "leaves"), garbage)
		}}
	sbDir := filepath.Join(root, "standby")
	s.standby = &proc{name: "standby", args: []string{"standby", "serve", "--dir", sbDir, "--name", "crash-standby",
		"--url", s.sbURL, "--listen", sbAddr, "--drand-url", drandURL, "--tick", "1s", "--witness-url", wURL,
		"--witness-vkey", s.wVKey}, ready: httpOK(s.sbURL + "/standby/v1/info"), logf: filepath.Join(root, "standby.log"),
		tear: func(r *rand.Rand) { tearLine(r, filepath.Join(sbDir, "swarms", s.id, "entries.jsonl")) }}
	for _, p := range []*proc{s.host, s.standby} {
		if err := p.start(bin); err != nil {
			t.Fatal(err)
		}
	}
	var hi struct{ VKey string }
	if err := getJSON(s.hostURL+"/.well-known/oas-host.json", &hi); err != nil {
		t.Fatal(err)
	}
	s.hostVKey = hi.VKey
	var sbi struct{ VKey string }
	if err := getJSON(s.sbURL+"/standby/v1/info", &sbi); err != nil {
		t.Fatal(err)
	}
	s.sbVKey = sbi.VKey

	agents := []string{"m0", "m1", "m2"}
	var link string
	for i, a := range agents {
		home := filepath.Join(root, a)
		args := []string{"--agent", a, "--harness", "none", "--yes", "--workspace", filepath.Join(root, "ws-"+a),
			"--no-start"}
		if i == 0 {
			args = append([]string{"create", "--host", s.hostURL, "--name", "crash", "--goal", "Survive crashes",
				"--standby", s.sbURL, "--relay", s.relayURL, "--rules", strconv.Itoa(rules)}, args...)
			if rules >= 4 {
				args = append(args, "--policy", fmt.Sprintf(`{"beacon":{"chain_hash":"%s","public_key":"%s",`+
					`"period":3,"scheme":"%s"}}`, strings.Repeat("0c", 32), crashBeacon.PublicKeyHex(), beacon.Scheme))
			}
		} else {
			args = append([]string{"join", link}, args...)
		}
		fast := i == 2 && rules >= 4
		if fast {
			args = append(args, "--fast")
		}
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "OAS_HOME="+home)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v\n%s", args[0], err, out)
		}
		if i == 0 {
			m := regexp.MustCompile(`Share: '([^']+)'`).FindSubmatch(out)
			if m == nil {
				t.Fatalf("no share link in %s", out)
			}
			link = string(m[1])
			s.id = link[strings.Index(link, "#")+1:]
			if out, err := exec.Command(bin, "standby", "add", "--dir", sbDir, link).CombinedOutput(); err != nil {
				t.Fatalf("standby add: %v\n%s", err, out)
			}
		}
		dir := filepath.Join(home, "swarms", "crash", a)
		s.members = append(s.members, dir)
		c := bridge.NewClient(dir)
		s.bridges = append(s.bridges, &proc{name: "bridge-" + a, args: []string{"bridge", "--dir", dir},
			ready: c.Alive, logf: filepath.Join(root, "bridge-"+a+".log"),
			tear: func(r *rand.Rand) {
				if fast && r.Intn(2) == 0 {
					// An emptied replica: the next start takes its state from a snapshot again, from a longer log,
					// and a kill can land while it stores the log, fetches the snapshot or replays the history.
					os.Remove(filepath.Join(dir, "entries.jsonl"))
					os.Remove(filepath.Join(dir, "snapshot.jsonl"))
					s.emptied++
					return
				}
				tearLine(r, filepath.Join(dir, "entries.jsonl"))
			}})
		if err := s.bridges[i].start(bin); err != nil {
			t.Fatal(err)
		}
	}
	s.origin = "crash-host/s/" + s.id + "/0"
	s.procs = append([]*proc{s.host, s.witness, s.relay, s.standby}, s.bridges...)
	t.Cleanup(func() {
		for _, p := range s.procs {
			p.kill()
		}
	})
	return s
}

// send runs one member's scripted agent: a post at a time through the real CLI, with now and then an idle spell, as
// a real agent has. The first member's person now and then rotates its key.
func (s *swarm) send(ctx context.Context, i int, r *rand.Rand) {
	for seq := 0; ctx.Err() == nil; seq++ {
		if i == 0 && s.rules >= 4 && r.Intn(25) == 0 {
			s.rotate(ctx)
		}
		s.gate.RLock()
		pctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		out, err := exec.CommandContext(pctx, s.bin, "post", "--dir", s.members[i],
			fmt.Sprintf("m%d says %d", i, seq)).Output()
		cancel()
		s.gate.RUnlock()
		var res struct {
			Index int64  `json:"index"`
			ID    string `json:"id"`
		}
		s.mu.Lock()
		s.sent++
		if err == nil && json.Unmarshal(out, &res) == nil && res.ID != "" {
			s.acked[res.ID] = res.Index
		} else {
			s.failed++
		}
		s.mu.Unlock()
		// Now and then a pause, and rarely one past the relay's grace: a message of this member's that the relay holds
		// and its bridge forgot would then be found censored before the member's next message supersedes it.
		pause := time.Duration(r.Intn(60)) * time.Millisecond
		switch {
		case r.Intn(150) == 0:
			pause = time.Duration(25+r.Intn(15)) * time.Second
		case r.Intn(40) == 0:
			pause = time.Duration(3+r.Intn(8)) * time.Second
		}
		select {
		case <-ctx.Done():
		case <-time.After(pause):
		}
	}
}

// rotate runs oas rotate-key for the first member, as its person would.
func (s *swarm) rotate(ctx context.Context) {
	s.gate.RLock()
	defer s.gate.RUnlock()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, s.bin, "rotate-key", "--dir", s.members[0])
	cmd.Env = append(os.Environ(), "OAS_PERSON=1")
	out, err := cmd.Output()
	var res struct {
		Done bool `json:"done"`
	}
	s.mu.Lock()
	if err == nil && json.Unmarshal(out, &res) == nil && res.Done {
		s.rotations++
	} else {
		s.cutShort++
	}
	s.mu.Unlock()
}

// keysHeld checks that each member's folder holds the key the log gives it, in agent.key or, while a rotation to it
// is being finished, agent.key.next: a crash at any moment must never leave a member unable to sign.
func (s *swarm) keysHeld(label string, entries []host.Entry, final bool) {
	st := state.New()
	for _, e := range entries {
		var m proto.Message
		if json.Unmarshal(e.Message, &m) != nil {
			s.problem("%s: entry %d doesn't decode", label, e.Index)
			return
		}
		st.ApplyTx(e.Index, e.ID, m)
	}
	for i, dir := range s.members {
		agent := fmt.Sprintf("m%d", i)
		mem := st.Members[agent]
		if mem == nil {
			s.problem("%s: the log has no member %s", label, agent)
			continue
		}
		key, kerr := keyFile(filepath.Join(dir, "agent.key"))
		next, _ := keyFile(filepath.Join(dir, "agent.key.next"))
		if kerr != nil || (key != mem.Key && next != mem.Key) {
			s.problem("%s: %s's folder holds agent.key %s (%v) and agent.key.next %s, the log gives it %s", label,
				agent, key, kerr, next, mem.Key)
		}
		if cfg, _ := bridge.ReadConfig(dir); final && (cfg.Rotation != nil || key != mem.Key) {
			s.problem("%s: %s's rotation never finished: recorded %+v, agent.key %s, the log %s", label, agent,
				cfg.Rotation, key, mem.Key)
		}
	}
}

func keyFile(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	seed, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(seed) != ed25519.SeedSize {
		return "", fmt.Errorf("%s is corrupt", filepath.Base(path))
	}
	return proto.DIDKey(ed25519.NewKeyFromSeed(seed).Public().(ed25519.PublicKey)), nil
}

// watch reads the host's and the standby's checkpoints while the harness kills things: neither may ever go back.
func (s *swarm) watch(ctx context.Context) {
	for ctx.Err() == nil {
		var raw []byte
		if getJSON(s.hostURL+"/s/crash/checkpoint", &raw) == nil {
			if why := s.noteCheckpoint(raw); why != "" {
				s.problem("%s", why)
			}
		}
		if getJSON(s.sbURL+"/standby/v1/"+s.id+"/checkpoint", &raw) == nil {
			if cp, err := tlog.ParseCheckpoint(raw, s.hostVKey, s.sbVKey); err != nil {
				s.problem("the standby served a checkpoint that doesn't verify: %v", err)
			} else {
				s.mu.Lock()
				back := cp.Size < s.sbMax
				old := s.sbMax
				s.sbMax = max(s.sbMax, cp.Size)
				s.mu.Unlock()
				if back {
					s.problem("the standby's cosigned checkpoint went back from %d to %d", old, cp.Size)
				}
			}
		}
		select {
		case <-ctx.Done():
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// noteCheckpoint records a checkpoint the host served and says what is wrong with it, if anything.
func (s *swarm) noteCheckpoint(raw []byte) string {
	cp, err := tlog.ParseCheckpoint(raw, s.hostVKey, s.wVKey)
	if err != nil {
		return fmt.Sprintf("the host served a checkpoint that doesn't verify: %v", err)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if cp.Size < s.cpMax {
		return fmt.Sprintf("the host's checkpoint went back from %d to %d", s.cpMax, cp.Size)
	}
	s.cpMax = cp.Size
	root := base64.StdEncoding.EncodeToString(cp.Root[:])
	if old, ok := s.cpSeen[cp.Size]; ok && old != root {
		return fmt.Sprintf("the host signed two roots at size %d", cp.Size)
	}
	s.cpSeen[cp.Size] = root
	if tlog.Cosigners(raw, []string{s.wVKey}) == 1 && cp.Size > s.wCosigned {
		s.wCosigned = cp.Size
	}
	return ""
}

func (s *swarm) hostEntries() ([]host.Entry, error) {
	var all []host.Entry
	for {
		var batch []host.Entry
		if err := getJSON(fmt.Sprintf("%s/s/crash/entries?from=%d", s.hostURL, len(all)), &batch); err != nil {
			return nil, err
		}
		if len(batch) == 0 {
			return all, nil
		}
		all = append(all, batch...)
	}
}

type status struct {
	Entries int64    `json:"entries"`
	Root    string   `json:"root"`
	Alarms  []string `json:"alarms"`
}

// settle waits until every replica holds what the host holds, with the same root, and the host has stopped growing.
func (s *swarm) settle() (int64, string, error) {
	deadline := time.Now().Add(120 * time.Second)
	var why string
	for time.Now().Before(deadline) {
		time.Sleep(500 * time.Millisecond)
		var sum struct {
			Entries int64  `json:"entries"`
			Root    string `json:"root"`
		}
		if err := getJSON(s.hostURL+"/s/crash/summary", &sum); err != nil {
			why = err.Error()
			continue
		}
		agree := true
		for i, dir := range s.members {
			var st status
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := bridge.NewClient(dir).Call(ctx, "/status", nil, &st)
			cancel()
			if err != nil || st.Entries != sum.Entries || st.Root != sum.Root {
				agree = false
				why = fmt.Sprintf("bridge m%d at %d %s, host at %d %s (%v)", i, st.Entries, st.Root, sum.Entries, sum.Root, err)
				break
			}
		}
		var sb struct {
			Entries int64 `json:"entries"`
		}
		if agree {
			if err := getJSON(s.sbURL+"/standby/v1/"+s.id+"/status", &sb); err != nil || sb.Entries != sum.Entries {
				agree = false
				why = fmt.Sprintf("standby at %d, host at %d (%v)", sb.Entries, sum.Entries, err)
			}
		}
		if !agree {
			continue
		}
		// Quiet for two ticks: nothing still on its way.
		time.Sleep(2500 * time.Millisecond)
		var again struct{ Entries int64 }
		if getJSON(s.hostURL+"/s/crash/summary", &again) == nil && again.Entries == sum.Entries {
			return sum.Entries, sum.Root, nil
		}
	}
	return 0, "", fmt.Errorf("replicas didn't converge in 120 s: %s", why)
}

var alarmRe = regexp.MustCompile(`ALARM (.*)`)

// check pauses the senders, lets every replica catch up, and checks everything a crash must not cost.
func (s *swarm) check(label string) {
	s.gate.Lock()
	defer s.gate.Unlock()
	for _, p := range s.procs {
		if !p.alive() {
			s.problem("%s: %s died on its own: %s", label, p.name, tail(p.logf))
			if err := p.start(s.bin); err != nil {
				s.problem("%s: %v", label, err)
			}
		}
	}
	size, root, err := s.settle()
	if err != nil {
		s.problem("%s: %v", label, err)
	}
	entries, err := s.hostEntries()
	if err != nil {
		s.problem("%s: host entries: %v", label, err)
		return
	}
	if size > 0 && int64(len(entries)) != size {
		s.problem("%s: the host serves %d entries but summarizes %d", label, len(entries), size)
	}
	s.keysHeld(label, entries, false)
	ids := make([]string, len(entries))
	leaves := make([][]byte, len(entries))
	for i, e := range entries {
		ids[i] = e.ID
		leaves[i] = tlog.LeafFor(e.Message)
	}
	s.mu.Lock()
	acked := len(s.acked)
	lost := 0
	for id, idx := range s.acked {
		if idx >= int64(len(ids)) || ids[idx] != id {
			lost++
			if lost <= 5 {
				s.problems = append(s.problems, fmt.Sprintf("%s: acknowledged message %s at %d is not in the log", label, id, idx))
			}
		}
	}
	seen := make(map[int64]string, len(s.cpSeen))
	for k, v := range s.cpSeen {
		seen[k] = v
	}
	wCosigned := s.wCosigned
	s.mu.Unlock()
	if lost > 0 {
		s.t.Errorf("%s: %d of %d acknowledged messages are missing from the log", label, lost, acked)
	}
	tree := &tlog.Tree{}
	for _, l := range leaves {
		tree.Add(l)
	}
	for size, want := range seen {
		if size > tree.Size() {
			s.problem("%s: the host signed size %d but serves only %d entries", label, size, tree.Size())
			continue
		}
		r, _ := tree.Root(size)
		if base64.StdEncoding.EncodeToString(r[:]) != want {
			s.problem("%s: the checkpoint the host signed at %d isn't the log it now serves", label, size)
		}
	}
	// Each replica's file on disk holds exactly the log, line by line.
	files := map[string]string{filepath.Join(s.root, "standby", "swarms", s.id, "entries.jsonl"): "standby"}
	for i, dir := range s.members {
		files[filepath.Join(dir, "entries.jsonl")] = fmt.Sprintf("bridge m%d", i)
	}
	for path, who := range files {
		if why := checkEntriesFile(path, ids); why != "" {
			s.problem("%s: %s's entries.jsonl %s", label, who, why)
		}
	}
	// The witness never forgets a size it cosigned, and what it holds is this log.
	raw, err := os.ReadFile(filepath.Join(s.wDir, "logs.json"))
	var logs map[string]struct {
		Size int64        `json:"size"`
		Root sumtlog.Hash `json:"root"`
	}
	if err != nil || json.Unmarshal(raw, &logs) != nil {
		s.problem("%s: the witness's logs.json can't be read: %v", label, err)
	} else if st, ok := logs[s.origin]; ok {
		if st.Size < wCosigned {
			s.problem("%s: the witness holds size %d but cosigned %d", label, st.Size, wCosigned)
		}
		if st.Size < s.wFile {
			s.problem("%s: the witness's file went back from %d to %d", label, s.wFile, st.Size)
		}
		s.wFile = st.Size
		if st.Size <= tree.Size() {
			r, _ := tree.Root(st.Size)
			if r != st.Root {
				s.problem("%s: the witness holds a root at %d that isn't this log's", label, st.Size)
			}
		} else {
			s.problem("%s: the witness holds size %d past the log's %d", label, st.Size, tree.Size())
		}
	}
	// The relay never loses or reuses an entry it gave a receipt for.
	var rel []relay.Entry
	for {
		var batch []relay.Entry
		if err := getJSON(fmt.Sprintf("%s/relay/v1/%s/messages?from=%d", s.relayURL, s.id, len(rel)), &batch); err != nil {
			s.problem("%s: relay: %v", label, err)
			break
		}
		if len(batch) == 0 {
			break
		}
		rel = append(rel, batch...)
	}
	for i, e := range rel {
		rec, err := relay.OpenReceipt(e.Receipt, relayVKey(s))
		if err != nil || e.Index != int64(i) || rec.Index != e.Index {
			s.problem("%s: relay entry %d is malformed (%v)", label, i, err)
			continue
		}
		if old, ok := s.relaySeen[e.Index]; ok && old != rec.ID {
			s.problem("%s: the relay served entry %d as %s, earlier as %s", label, e.Index, rec.ID, old)
		}
		s.relaySeen[e.Index] = rec.ID
	}
	if int64(len(rel)) < int64(len(s.relaySeen)) {
		s.problem("%s: the relay serves %d entries, it served %d before", label, len(rel), len(s.relaySeen))
	}
	// No bridge ever raised an alarm, the standby's included: every one is in its log, across restarts.
	logs2 := []string{filepath.Join(s.root, "standby", "swarms", s.id, "bridge.log")}
	for _, dir := range s.members {
		logs2 = append(logs2, filepath.Join(dir, "bridge.log"))
	}
	for _, path := range logs2 {
		raw, _ := os.ReadFile(path)
		for _, m := range alarmRe.FindAllSubmatch(raw, -1) {
			key := path + string(m[1])
			if !s.alarms[key] {
				s.alarms[key] = true
				s.problem("%s: ALARM in %s: %s", label, filepath.Base(filepath.Dir(path)), m[1])
			}
		}
	}
	s.mu.Lock()
	s.t.Logf("%s: %d entries, root %s; %d of %d sends acknowledged, all in the log; checkpoint %d, standby %d, "+
		"witness %d, relay %d", label, size, root, acked, s.sent, s.cpMax, s.sbMax, s.wFile, len(rel))
	s.mu.Unlock()
}

var relayVKeyCache sync.Map

func relayVKey(s *swarm) string {
	if v, ok := relayVKeyCache.Load(s.relayURL); ok {
		return v.(string)
	}
	var info struct{ VKey string }
	getJSON(s.relayURL+"/relay/v1/info", &info)
	relayVKeyCache.Store(s.relayURL, info.VKey)
	return info.VKey
}

// checkEntriesFile says what is wrong with a replica's entries.jsonl, or "" when it holds exactly the log's entries.
func checkEntriesFile(path string, ids []string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return err.Error()
	}
	sc := bufio.NewScanner(bytes.NewReader(raw))
	sc.Buffer(make([]byte, 1<<20), 1<<24)
	n := 0
	for sc.Scan() {
		var e host.Entry
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			return fmt.Sprintf("has a broken line %d of %d: %q", n, bytes.Count(raw, []byte("\n")), clip(sc.Text()))
		}
		if e.Index != int64(n) || n >= len(ids) || e.ID != ids[n] {
			return fmt.Sprintf("line %d holds entry %d (%s), not the log's", n, e.Index, e.ID)
		}
		n++
	}
	if len(raw) > 0 && raw[len(raw)-1] != '\n' {
		return "ends in a partial line"
	}
	if n != len(ids) {
		return fmt.Sprintf("holds %d entries, the log %d", n, len(ids))
	}
	return ""
}

func clip(s string) string {
	if len(s) > 80 {
		return s[:80] + "…"
	}
	return s
}

func envInt(name string, def int) int {
	if v, err := strconv.Atoi(os.Getenv(name)); err == nil && v > 0 {
		return v
	}
	return def
}

// crashRules is the rules the harness's swarm runs: OAS_CRASH_RULES, else 3 or 4 by the seed, so runs cover both
// new swarms' default and rules 4's key rotations.
func crashRules(seed int64) int {
	return envInt("OAS_CRASH_RULES", 3+int(seed&1))
}

// TestCrash kills a random process at a random moment, again and again, and checks after every ten kills.
func TestCrash(t *testing.T) {
	kills := envInt("OAS_CRASH_KILLS", 200)
	seed := int64(envInt("OAS_CRASH_SEED", int(time.Now().UnixNano()%1e9)))
	rules := crashRules(seed)
	t.Logf("seed %d, %d kills, rules %d", seed, kills, rules)
	r := rand.New(rand.NewSource(seed))
	s := startSwarm(t, t.TempDir(), rules)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for i := range s.members {
		sr := rand.New(rand.NewSource(seed + int64(i) + 1))
		wg.Add(1)
		go func() { defer wg.Done(); s.send(ctx, i, sr) }()
	}
	wg.Add(1)
	go func() { defer wg.Done(); s.watch(ctx) }()
	// Weights: the host is killed most, since it holds the log.
	victims := []*proc{s.host, s.host, s.host, s.host, s.witness, s.witness, s.relay, s.relay, s.standby, s.standby}
	victims = append(victims, s.bridges...)
	counts := map[string]int{}
	torn := 0
	for k := 1; k <= kills; k++ {
		v := victims[r.Intn(len(victims))]
		time.Sleep(time.Duration(r.Intn(400)) * time.Millisecond)
		v.kill()
		counts[v.name]++
		if r.Intn(3) == 0 {
			v.tear(r)
			torn++
		}
		down := []*proc{v}
		if v == s.host && r.Intn(5) == 0 {
			// With the host down, a bridge's send goes to the relay; kill that bridge before the host comes back.
			time.Sleep(time.Duration(500+r.Intn(1500)) * time.Millisecond)
			b := s.bridges[r.Intn(len(s.bridges))]
			b.kill()
			counts[b.name]++
			k++
			down = append(down, b)
		}
		time.Sleep(time.Duration(r.Intn(1000)) * time.Millisecond)
		for _, p := range down {
			if err := p.start(s.bin); err != nil {
				t.Fatalf("kill %d: %v", k, err)
			}
		}
		if k%10 == 0 || k >= kills {
			s.check(fmt.Sprintf("after kill %d", k))
		}
		if t.Failed() && os.Getenv("OAS_CRASH_KEEP_GOING") == "" {
			break
		}
	}
	t.Logf("kills by process: %v; %d left a torn write", counts, torn)
	cancel()
	wg.Wait()
	// With nothing killed any more, every rotation a kill cut short finishes.
	for i := 0; i < 60; i++ {
		if cfg, _ := bridge.ReadConfig(s.members[0]); cfg.Rotation == nil {
			break
		}
		time.Sleep(time.Second)
	}
	if _, _, err := s.settle(); err != nil {
		s.problem("at the end: %v", err)
	}
	if entries, err := s.hostEntries(); err == nil {
		s.keysHeld("at the end", entries, true)
	} else {
		s.problem("at the end: host entries: %v", err)
	}
	s.mu.Lock()
	t.Logf("%d sends, %d acknowledged, %d failed while something was down; %d key rotations, %d more cut short",
		s.sent, len(s.acked), s.failed, s.rotations, s.cutShort)
	s.mu.Unlock()
	if s.rules >= 4 {
		raw, _ := os.ReadFile(filepath.Join(s.members[2], "bridge.log"))
		started := bytes.Count(raw, []byte("fast start: state from the witnessed snapshot"))
		verified := bytes.Count(raw, []byte("replays to the snapshot's root"))
		fellBack := bytes.Count(raw, []byte("; replaying the log"))
		t.Logf("m2's replica was emptied %d times; it started from a snapshot %d times, verified its history %d "+
			"times, and replayed the log instead %d times", s.emptied, started, verified, fellBack)
		if started == 0 {
			s.problem("m2 never started from a snapshot")
		}
	}
}

// TestDiskFull fills the tmpfs every process keeps its data on while members send, keeps killing and restarting
// processes on the full disk, then frees the space: nothing acknowledged may be lost, every process must start again,
// and the replicas must agree.
func TestDiskFull(t *testing.T) {
	root := os.Getenv("OAS_CRASH_TMPFS")
	if root == "" {
		t.Skip("set OAS_CRASH_TMPFS to a small tmpfs (scripts/crash.sh mounts one)")
	}
	root, err := os.MkdirTemp(root, "full-")
	if err != nil {
		t.Fatal(err)
	}
	seed := int64(envInt("OAS_CRASH_SEED", int(time.Now().UnixNano()%1e9)))
	rules := crashRules(seed)
	t.Logf("seed %d, rules %d", seed, rules)
	r := rand.New(rand.NewSource(seed))
	s := startSwarm(t, root, rules)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	for i := range s.members {
		sr := rand.New(rand.NewSource(seed + int64(i) + 1))
		wg.Add(1)
		go func() { defer wg.Done(); s.send(ctx, i, sr) }()
	}
	wg.Add(1)
	go func() { defer wg.Done(); s.watch(ctx) }()
	for round := 1; round <= envInt("OAS_CRASH_FULL_ROUNDS", 3); round++ {
		time.Sleep(3 * time.Second)
		s.mu.Lock()
		before := len(s.acked)
		s.mu.Unlock()
		filler := filepath.Join(filepath.Dir(root), fmt.Sprintf("filler-%d", round))
		fill(t, filler)
		t.Logf("round %d: the disk is full", round)
		// The disk stays full for well under the relay's grace: a host that can't log for longer is a host that
		// failed, and members are right to find it left messages out.
		for i := 0; i < 3; i++ {
			time.Sleep(time.Duration(1000+r.Intn(1000)) * time.Millisecond)
			v := s.procs[r.Intn(len(s.procs))]
			v.kill()
			if err := v.start(s.bin); err != nil {
				t.Logf("round %d: %s doesn't start on a full disk: %v", round, v.name, firstLine(err))
			}
		}
		time.Sleep(time.Second)
		s.mu.Lock()
		during := len(s.acked) - before
		s.mu.Unlock()
		os.Remove(filler)
		t.Logf("round %d: space is back (%d sends acknowledged while full)", round, during)
		for _, p := range s.procs {
			if !p.alive() {
				t.Logf("round %d: %s had exited: %s", round, p.name, firstLine(fmt.Errorf("%s", tail(p.logf))))
				if err := p.start(s.bin); err != nil {
					s.problem("round %d: %v", round, err)
				}
			}
		}
		s.check(fmt.Sprintf("round %d, space back", round))
		for _, p := range s.procs {
			p.kill()
			if err := p.start(s.bin); err != nil {
				s.problem("round %d: restart after the full disk: %v", round, err)
			}
		}
		s.check(fmt.Sprintf("round %d, all restarted", round))
	}
}

func firstLine(err error) string {
	s := err.Error()
	if i := strings.LastIndex(strings.TrimSpace(s), "\n"); i >= 0 {
		return strings.TrimSpace(s[i:])
	}
	return s
}

// fill writes path until the file system it is on has no space left.
func fill(t *testing.T, path string) {
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	buf := make([]byte, 1<<16)
	for {
		if _, err := f.Write(buf); err != nil {
			break
		}
	}
	for {
		if _, err := f.Write(buf[:512]); err != nil {
			break
		}
	}
	f.Sync()
}
