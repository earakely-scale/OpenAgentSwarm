package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Trace validation of formal/exit: behaviors TLC draws from the models (RelayCertTrace.tla, ExitTakeoverTrace.tla)
// replayed on a real host, relay, standbys and bridges. The environment's and the faulty members' steps are done as the
// trace says; an honest step is waited for, since the Go code takes it on its own, and may come earlier than the trace
// has it. After each step what the Go side shows must agree with the model's state; at the end, once the Go side
// settles, it must equal it. The refinement mapping is in formal/exit/README.md.

// exitTraces is the behaviors a test replays for a trace config: those under testdata, or with OAS_TRACES=n, n fresh
// ones per config from TLC (OAS_TRACE_SEED sets the seed), without repeats.
func exitTraces(t *testing.T, spec, cfg string) []tlaTrace {
	t.Helper()
	n, _ := strconv.Atoi(os.Getenv("OAS_TRACES"))
	if n <= 0 {
		traces, err := readTraces(filepath.Join("testdata", "traces", "exit", cfg))
		if err != nil || len(traces) == 0 {
			t.Fatalf("the committed %s traces: %v", cfg, err)
		}
		return traces
	}
	seed, _ := strconv.ParseInt(os.Getenv("OAS_TRACE_SEED"), 10, 64)
	all := tlcTraces(t, filepath.Join("..", "..", "formal", "exit"), spec, filepath.Join("trace", cfg+".cfg"), n, 200,
		seed)
	seen := map[string]bool{}
	var out []tlaTrace
	for _, tr := range all {
		var steps []string
		for _, s := range tr.states {
			steps = append(steps, fmt.Sprint(s["step"]))
		}
		if k := strings.Join(steps, ";"); !seen[k] {
			seen[k] = true
			out = append(out, tr)
		}
	}
	t.Logf("%s: %d behaviors from TLC, %d distinct", cfg, len(all), len(out))
	return out
}

// until polls check until it returns "" or d passes, and returns its last answer.
func until(d time.Duration, check func() string) string {
	why := check()
	for end := time.Now().Add(d); why != "" && time.Now().Before(end); why = check() {
		time.Sleep(100 * time.Millisecond)
	}
	return why
}

// RelayCert.tla's members and standbys, as the rig names them: h1-h3 honest voters, f1 the faulty one (mallory, whose
// bridge stops once the host has failed, and whose key the replay signs with), s1 and s2 the policy's standbys in order.
var (
	certAgent   = map[string]string{"h1": "founder", "h2": "alice", "h3": "bob", "f1": "mallory"}
	certStandby = map[string]int{"s1": 0, "s2": 1}
	certHonest  = []string{"h1", "h2", "h3"}
)

// certRig is the exit rig on rules 5 with two standbys and a fourth voter, mallory, at the point RelayCert starts: the
// host has failed, every replica and both standbys' cosigned copies hold its last checkpoint, which is every notice's
// base.
type certRig struct {
	*exitRig
	genesis   *proto.Message
	mallory   ed25519.PrivateKey
	proof     *relay.Proof // mallory's proof of membership, from before the host failed
	base      int64
	note      string
	root      string
	triggered bool
	nonce     int
}

func newCertRig(t *testing.T, ctx context.Context) *certRig {
	rig := &certRig{exitRig: newExitRigRules(t, ctx, 5, 2, func(string, string) string { return "" })}
	fb := rig.b("founder")
	rig.start("mallory", joined(t, ctx, rig.url, rig.id, "mallory", rig.host.url, t.TempDir()))
	if why := until(30*time.Second, func() string {
		if !fb.State().IsVoter("mallory") {
			return "mallory isn't a voter"
		}
		return ""
	}); why != "" {
		t.Fatal(why)
	}
	rig.holdCheckpoint("founder", "alice", "bob", "mallory")
	rig.genesis = swarmGenesis(t, rig.url)
	// The host goes quiet once nothing is left to tick for: then every replica and both cosigned copies reach its last
	// checkpoint, which stays put, so every notice of tenure 1 has that base whatever standby it names.
	var settled int64
	if why := until(60*time.Second, func() string {
		_, size := fb.FinalCheckpoint()
		for _, name := range []string{"founder", "alice", "bob", "mallory"} {
			if _, s := rig.b(name).FinalCheckpoint(); s != size || rig.b(name).EntryCount() != size {
				return fmt.Sprintf("%s holds %d entries, its final checkpoint %d, the founder's %d", name,
					rig.b(name).EntryCount(), s, size)
			}
		}
		for i := range rig.standbys {
			if c := standbyCosigned(t, rig.sbURLs[i], rig.id); c != size {
				return fmt.Sprintf("%s cosigned %d of %d", rig.sbs[i].Name, c, size)
			}
		}
		if size != settled {
			settled = size
			return "settling"
		}
		return ""
	}); why != "" {
		t.Fatalf("the host never went quiet: %s", why)
	}
	mal := rig.b("mallory")
	rig.base = settled
	rig.note, _ = mal.FinalCheckpoint()
	cp, err := tlog.ParseCheckpoint([]byte(rig.note), mal.Config().HostVKey)
	if err != nil {
		t.Fatal(err)
	}
	rig.root = base64.StdEncoding.EncodeToString(cp.Root[:])
	if rig.proof = mal.RelayProof(); rig.proof == nil {
		t.Fatal("mallory holds no proof of membership")
	}
	if rig.mallory, err = bridge.LoadKey(mal.Dir, false); err != nil {
		t.Fatal(err)
	}
	rig.kill()
	rig.members["mallory"].stop()
	return rig
}

// statement is the exit statement of tenure 1 at the rig's base to the model's standby s.
func (rig *certRig) statement(s string) exitcert.Statement {
	return exitcert.Statement{Swarm: rig.id, Tenure: 1, BaseSize: rig.base, BaseRoot: rig.root,
		Target: rig.sbs[certStandby[s]]}
}

// submit posts a submission to the relay and returns its status and answer.
func (rig *certRig) submit(sub relay.Submission) (int, string) {
	body, _ := json.Marshal(sub)
	resp, err := http.Post(rig.relayURL+"/relay/v1/"+rig.id+"/messages", "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, strings.TrimSpace(string(raw))
}

// faultyNotice posts mallory's host.failure naming standby s, first without the electorate leaf of the state at the
// base, which a rules-5 relay must refuse (LeafMode "refuse"), then with it. It says whether the relay kept it: a relay
// that already follows tenure 1 refuses a proof under the host the swarm left.
func (rig *certRig) faultyNotice(s string) (bool, error) {
	mal := rig.b("mallory")
	rig.nonce++
	m, err := proto.NewMessage(rig.id, map[string]any{"oas": "host.failure", "kind": "stall",
		"statement": rig.statement(s), "base_note": rig.note}, fmt.Sprintf("mallory's notice %d", rig.nonce))
	if err != nil {
		return false, err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: rig.id, Author: "mallory"}, rig.mallory); err != nil {
		return false, err
	}
	leaf := func(key string) (*relay.Leaf, error) {
		l, err := mal.ProveLeafAt(key, rig.base)
		if err != nil {
			return nil, err
		}
		return &relay.Leaf{Key: l.Key, Found: l.Found, Value: l.Value, Proof: l.Proof}, nil
	}
	p := *rig.proof
	if p.Moving, err = leaf("moving"); err != nil {
		return false, err
	}
	if code, why := rig.submit(relay.Submission{Message: m, Genesis: rig.genesis, Proof: &p}); code == http.StatusOK ||
		(code != http.StatusUnauthorized && !strings.Contains(why, "relay follows")) {
		return false, fmt.Errorf("a notice without the electorate leaf: %d %s, want it refused", code, why)
	}
	if p.Electorate, err = leaf(exitcert.SummaryKey); err != nil {
		return false, err
	}
	return rig.post(relay.Submission{Message: m, Genesis: rig.genesis, Proof: &p})
}

// faultySign posts mallory's exit signature of the statement naming standby s.
func (rig *certRig) faultySign(s string) (bool, error) {
	m, err := exitcert.Sign(rig.statement(s), "mallory", rig.mallory)
	if err != nil {
		return false, err
	}
	p := *rig.proof
	return rig.post(relay.Submission{Message: m, Genesis: rig.genesis, Proof: &p})
}

// post submits a post of mallory's: kept, or refused because the relay follows tenure 1 already (the model's relay
// keeps every post; the Go relay takes no proof under a host the swarm left, and no later post decides anything).
func (rig *certRig) post(sub relay.Submission) (bool, error) {
	code, why := rig.submit(sub)
	switch {
	case code == http.StatusOK:
		return true, nil
	case code == http.StatusUnauthorized && strings.Contains(why, "the relay follows") && rig.relayTrust().Tenure == 1:
		return false, nil
	}
	return false, fmt.Errorf("the relay refused mallory's post: %d %s", code, why)
}

// trigger has every honest member find the failure, once: each sends a message the dead host can't take, which its
// bridge relays and then waits on, so stall_after later it counts the host failed. Until then no honest bridge posts a
// notice, which lets a faulty notice come first as a trace has it.
func (rig *certRig) trigger() {
	if rig.triggered {
		return
	}
	rig.triggered = true
	for _, h := range certHonest {
		b := rig.b(certAgent[h])
		go b.Send(rig.ctx, map[string]any{"oas": "msg.post"}, "is the host down? "+certAgent[h], nil, "")
	}
}

// relayFollow has an honest member's bridge prove its membership under the new host to the relay, with the exit's
// certificate, as any post of a member that follows the new host does: RelayCert's RelayFollow.
func (rig *certRig) relayFollow(target string) string {
	b := rig.b("founder")
	name := rig.sbs[certStandby[target]].Name
	var p *relay.Proof
	if why := until(60*time.Second, func() string {
		if p = b.RelayProof(); p != nil && strings.HasPrefix(p.Checkpoint, name+"/s/") {
			return ""
		}
		b.CheckCheckpoint(rig.ctx)
		return "the founder holds no proof under " + name
	}); why != "" {
		return why
	}
	key, err := bridge.LoadKey(b.Dir, false)
	if err != nil {
		return err.Error()
	}
	m, _ := proto.NewMessage(rig.id, map[string]any{"oas": "msg.post"}, "out of chain, under "+name)
	if err := proto.Sign(&m, proto.Meta{Swarm: rig.id, Author: "founder"}, key); err != nil {
		return err.Error()
	}
	if code, why := rig.submit(relay.Submission{Message: m, Genesis: rig.genesis, Proof: p}); code != http.StatusOK {
		return fmt.Sprintf("the founder's proof under %s: %d %s", name, code, why)
	}
	return ""
}

// certTrust is the relay's record of the swarm (internal/relay's trust file): the tenure it follows and its host, and
// the next tenure's target once a notice decided it.
type certTrust struct {
	Tenure int `json:"tenure"`
	Host   *struct {
		Name string `json:"name"`
	} `json:"host"`
	Decided *struct {
		Tenure int `json:"tenure"`
		Target struct {
			Name string `json:"name"`
		} `json:"target"`
	} `json:"decided"`
}

func (rig *exitRig) relayTrust() certTrust {
	var t certTrust
	raw, _ := os.ReadFile(filepath.Join(rig.relayDir, "swarms", rig.id+".trust.json"))
	json.Unmarshal(raw, &t)
	return t
}

// relayExit is a notice or signature of tenure 1 in the relay, in its order: its kind, author and target.
type relayExit struct {
	kind, author, target string
}

func (rig *exitRig) relayExits() []relayExit {
	resp, err := http.Get(rig.relayURL + "/relay/v1/" + rig.id + "/messages")
	if err != nil {
		return nil
	}
	defer resp.Body.Close()
	var es []relay.Entry
	json.NewDecoder(resp.Body).Decode(&es)
	var out []relayExit
	for _, e := range es {
		var m proto.Message
		if json.Unmarshal(e.Message, &m) != nil {
			continue
		}
		a, _ := m.Action()
		meta, err := m.SwarmMeta()
		if err != nil {
			continue
		}
		var x exitcert.Statement
		switch a.Kind {
		case "host.failure", "host.move":
			var n struct {
				Statement exitcert.Statement `json:"statement"`
			}
			if a.Decode(&n) != nil {
				continue
			}
			x = n.Statement
		case "exit.sign":
			if a.Decode(&x) != nil {
				continue
			}
		default:
			continue
		}
		if x.Tenure == 1 {
			out = append(out, relayExit{a.Kind, meta.Author, x.Target.Name})
		}
	}
	return out
}

// certView is what the Go side shows, in the model's names.
type certView struct {
	notices   []relayExit // host.failure, the author and target in the model's names
	sigs      map[[2]string]bool
	serving   map[string]bool
	follows   map[string]string // honest member -> the standby its bridge follows at tenure 1, or "none"
	relayHost string            // the standby the relay follows at tenure 1, or "none"
	decided   string            // the target the relay's first notice decided, or ""
}

func (rig *certRig) view() certView {
	member := map[string]string{}
	for m, a := range certAgent {
		member[a] = m
	}
	sb := map[string]string{}
	for s, i := range certStandby {
		sb[rig.sbs[i].Name] = s
	}
	v := certView{sigs: map[[2]string]bool{}, serving: map[string]bool{}, follows: map[string]string{},
		relayHost: "none"}
	for _, e := range rig.relayExits() {
		switch e.kind {
		case "host.failure":
			v.notices = append(v.notices, relayExit{e.kind, member[e.author], sb[e.target]})
		case "exit.sign":
			v.sigs[[2]string{member[e.author], sb[e.target]}] = true
		}
	}
	for name, tenure := range rig.serving() {
		if tenure == 1 {
			v.serving[sb[name]] = true
		}
	}
	for _, h := range certHonest {
		b, f := rig.b(certAgent[h]), "none"
		if b.State().Tenure == 1 {
			for i, s := range rig.sbs {
				if strings.HasPrefix(b.Config().SwarmURL, rig.sbURLs[i]) || strings.HasPrefix(b.Config().SwarmURL, s.URL) {
					f = sb[s.Name]
				}
			}
		}
		v.follows[h] = f
	}
	tr := rig.relayTrust()
	if tr.Tenure == 1 && tr.Host != nil {
		v.relayHost = sb[tr.Host.Name]
	}
	if tr.Decided != nil && tr.Decided.Tenure == 1 {
		v.decided = sb[tr.Decided.Target.Name]
	}
	return v
}

// certModel is the same of a model state.
type certModel struct {
	first     string // the first notice's target, or ""
	sigs      map[[2]string]bool
	serving   map[string]bool
	bridge    string
	relayHost string
}

func certState(st tlaState) certModel {
	m := certModel{sigs: map[[2]string]bool{}, serving: map[string]bool{}, bridge: st["bridgeHost"].(string),
		relayHost: st["relayHost"].(string)}
	if ns := st.list("notices"); len(ns) > 0 {
		m.first = tlaRecord(ns[0].(map[string]any)).str("target")
	}
	for _, p := range st.list("sigs") {
		pair := p.([]any)
		m.sigs[[2]string{pair[0].(string), pair[1].(string)}] = true
	}
	for _, s := range strs(st["serving"]) {
		m.serving[s] = true
	}
	return m
}

// compareCert says how the Go side disagrees with the model's state: at a step, where the Go side may be ahead by
// honest steps, or at the end (final), where it must be equal. refused are mallory's posts the relay refused once it
// followed tenure 1, which the model's relay keeps; firstFaulty says whose notice came first in the model.
func compareCert(m certModel, v certView, refused map[[2]string]bool, firstFaulty, final bool) string {
	var diffs []string
	add := func(format string, a ...any) { diffs = append(diffs, fmt.Sprintf(format, a...)) }
	switch {
	case m.first == "" && len(v.notices) > 0:
		add("the relay holds %s's notice for %s before the model's first", v.notices[0].author, v.notices[0].target)
	case m.first != "" && len(v.notices) == 0:
		add("the model's first notice names %s; the relay holds none", m.first)
	case m.first != "" && v.notices[0].target != m.first:
		add("the first notice names %s; the model's %s", v.notices[0].target, m.first)
	case m.first != "" && (v.notices[0].author == "f1") != firstFaulty:
		add("the first notice is %s's; the model's is faulty: %v", v.notices[0].author, firstFaulty)
	}
	if m.first != "" && v.decided != m.first && v.relayHost != m.first {
		add("the relay decided tenure 1 for %q and follows %s; the model's first notice names %s", v.decided,
			v.relayHost, m.first)
	}
	for p := range m.sigs {
		if !v.sigs[p] && !refused[p] && (final || p[0] == "f1") {
			add("the model's signature %v isn't in the relay", p)
		}
	}
	for p := range v.sigs {
		if !m.sigs[p] && (final || p[0] == "f1" || p[1] != m.first) {
			add("the relay holds signature %v, which the model doesn't", p)
		}
	}
	for s := range v.serving {
		if s != m.first || (final && !m.serving[s]) {
			add("%s serves tenure 1; the model serves %v", s, m.serving)
		}
	}
	for s := range m.serving {
		if !v.serving[s] && final {
			add("%s doesn't serve tenure 1, as the model's does", s)
		}
	}
	for h, f := range v.follows {
		if (f != "none" && f != m.first) || (m.bridge != "none" && f != m.bridge) || (final && f != m.bridge) {
			add("%s's bridge follows %s; the model's bridges %s", h, f, m.bridge)
		}
	}
	if (v.relayHost != "none" && v.relayHost != m.first) || (m.relayHost != "none" && v.relayHost != m.relayHost) ||
		(final && v.relayHost != m.relayHost) {
		add("the relay follows %s; the model's %s", v.relayHost, m.relayHost)
	}
	if v.relayHost != "none" {
		n := 0
		for p := range v.sigs {
			if p[1] == v.relayHost {
				n++
			}
		}
		if 3*n < 2*len(certAgent) {
			add("the relay follows %s with %d of %d signatures", v.relayHost, n, len(certAgent))
		}
	}
	sort.Strings(diffs)
	return strings.Join(diffs, "; ")
}

// replayCert drives a RelayCert behavior on a new rig. It returns the divergence, or "".
func replayCert(t *testing.T, tr tlaTrace) string {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig := newCertRig(t, ctx)
	refused := map[[2]string]bool{}
	firstFaulty := false
	const wait = 60 * time.Second
	for i := 1; i < len(tr.states); i++ {
		st, prev := tr.states[i], tr.states[i-1]
		step := st.rec("step")
		m := certState(st)
		if len(prev.list("notices")) == 0 && len(st.list("notices")) > 0 {
			firstFaulty = step.str("a") == "FaultyNotice"
		}
		var why string
		switch a := step.str("a"); a {
		case "FaultyNotice":
			if step.str("root") != "true" || !step["leaf"].(bool) {
				return fmt.Sprintf("step %d: a faulty notice the rig can't post: %v", i, step)
			}
			if kept, err := rig.faultyNotice(step.str("t")); err != nil {
				why = err.Error()
			} else if !kept {
				refused[[2]string{"f1", "notice " + step.str("t")}] = true
			}
		case "FaultySign":
			if kept, err := rig.faultySign(step.str("t")); err != nil {
				why = err.Error()
			} else if !kept {
				refused[[2]string{"f1", step.str("t")}] = true
			}
		case "HonestNotice":
			rig.trigger()
			why = until(wait, func() string {
				for _, n := range rig.view().notices {
					if n.author != "f1" {
						return ""
					}
				}
				return "no honest notice in the relay"
			})
		case "HonestSign":
			rig.trigger()
			who := step.str("m")
			why = until(wait, func() string {
				if !rig.view().sigs[[2]string{who, m.first}] {
					return fmt.Sprintf("%s hasn't signed the exit to %s", who, m.first)
				}
				return ""
			})
		case "HonestServe":
			s := step.str("s")
			why = until(wait, func() string {
				if !rig.view().serving[s] {
					return s + " doesn't serve tenure 1"
				}
				return ""
			})
		case "BridgesFollow":
			why = until(wait, func() string {
				for h, f := range rig.view().follows {
					if f != m.bridge {
						return fmt.Sprintf("%s's bridge follows %s, not %s", h, f, m.bridge)
					}
				}
				return ""
			})
		case "RelayFollow":
			if why = rig.relayFollow(m.relayHost); why == "" {
				why = until(wait, func() string {
					if h := rig.view().relayHost; h != m.relayHost {
						return "the relay follows " + h
					}
					return ""
				})
			}
		default:
			return fmt.Sprintf("step %d: %s, which the rig can't do", i, a)
		}
		if why != "" {
			return fmt.Sprintf("step %d (%v): %s", i, step, why)
		}
		if d := compareCert(m, rig.view(), refused, firstFaulty, false); d != "" {
			return fmt.Sprintf("after step %d (%v): %s", i, step, d)
		}
	}
	last := certState(tr.states[len(tr.states)-1])
	if d := until(wait, func() string { return compareCert(last, rig.view(), refused, firstFaulty, true) }); d != "" {
		return "at the end: " + d
	}
	time.Sleep(time.Second)
	v := rig.view()
	if d := compareCert(last, v, refused, firstFaulty, true); d != "" {
		return "a second after the end: " + d
	}
	t.Logf("%d steps: first notice %v (faulty %v), %d signatures, %d notices, serving %v, bridges and relay follow %s "+
		"and %s; %d of mallory's posts refused after the relay followed", len(tr.states)-1, v.notices[0], firstFaulty,
		len(v.sigs), len(v.notices), v.serving, last.bridge, v.relayHost, len(refused))
	return ""
}

// TestRelayCertTraces replays RelayCert.tla's behaviors (trace/cert.cfg): a faulty voter's notices and signatures for
// either standby, before or after the honest bridges find the host failed, and the relay following the exit by its
// certificate. Every replica, standby and the relay must take the first notice the model's do, sign and serve as it
// does, and end where it ends.
func TestRelayCertTraces(t *testing.T) {
	if raceEnabled {
		t.Skip("too slow under the race detector; CI runs it without")
	}
	traces := exitTraces(t, "RelayCertTrace.tla", "cert")
	for _, tr := range traces {
		t.Run(tr.name, func(t *testing.T) {
			t.Parallel()
			if why := replayCert(t, tr); why != "" {
				var steps []string
				for _, s := range tr.states[1:] {
					steps = append(steps, fmt.Sprint(s["step"]))
				}
				t.Fatalf("diverged from the model: %s\nthe behavior: %s", why, strings.Join(steps, "\n  "))
			}
		})
	}
}
