package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/host"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/relay"
	"github.com/earakely-scale/OpenAgentSwarm/internal/standby"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Trace validation of formal/exit: behaviors TLC draws from the models (RelayCertTrace.tla, ExitTakeoverTrace.tla)
// replayed on a real host, relay, standbys and bridges. The environment's and the faulty members' steps are done as the
// trace says; an honest step is waited for, since the Go code takes it on its own, and may come earlier than the trace
// has it. After each step what the Go side shows must agree with the model's state; at the end, once the Go side
// settles, it must equal it. The refinement mapping is in formal/exit/README.md.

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

// relayExit is a notice or signature of tenure 1 in the relay, in its order: its kind, author, target and base.
type relayExit struct {
	kind, author, target string
	base                 int64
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
			out = append(out, relayExit{a.Kind, meta.Author, x.Target.Name, x.BaseSize})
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
			v.notices = append(v.notices, relayExit{e.kind, member[e.author], sb[e.target], e.base})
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

// ExitTakeover.tla's members and standbys, as the rig names them.
var (
	takeoverAgent   = map[string]string{"m1": "founder", "m2": "alice", "m3": "bob"}
	takeoverStandby = map[string]int{"s1": 0, "s2": 1}
)

// takeoverRig is a rules-5 swarm of three voters on a host that ticks only when the replay appends, so the model's log
// positions are the host's sizes: g[L] is the size of the model's log of length L. Each member's bridge reaches the host
// through its own withholder, which serves entries only up to what the model's Fetch gave it. The standbys' copies
// follow the host directly, as the model's copies fetch on their own, or with held copies each through a withholder
// too, up to what CopyFetch gave it. chain is each member's place in its author chain, for the messages the replay
// sends on its behalf.
type takeoverRig struct {
	*exitRig
	sw     *host.Swarm
	wh     map[string]*withholder
	sbWh   []*withholder
	chain  map[string]state.Member
	sbSrv  []*httptest.Server
	sbLazy []*lazy
	sbDir  []string
	drand  string
	g      []int64
}

func newTakeoverRig(t *testing.T, ctx context.Context, standbys int, held bool) *takeoverRig {
	t.Helper()
	drandURL := fakeDrand(t)
	hostCtx, killHost := context.WithCancel(ctx)
	r := startHostConfig(t, host.Config{Dir: t.TempDir(), Name: "test-host", Key: proto.NewKey(), DrandURL: drandURL,
		AllowCreate: true, DisableTicks: true})
	goWait(t, hostCtx, func(ctx context.Context) { r.h.Run(ctx) })
	relayDir := t.TempDir()
	rl, err := relay.Open(relayDir, "relay-1", drandURL)
	if err != nil {
		t.Fatal(err)
	}
	relaySrv := httptest.NewServer(rl.Handler())
	t.Cleanup(relaySrv.Close)
	rig := &takeoverRig{exitRig: &exitRig{t: t, ctx: ctx, host: r, killHost: killHost, relayURL: relaySrv.URL,
		relayDir: relayDir, members: map[string]*rigMember{}}, wh: map[string]*withholder{}, drand: drandURL}
	for i := 0; i < standbys; i++ {
		name := fmt.Sprintf("standby-%c", 'a'+i)
		l := &lazy{h: http.NotFoundHandler()}
		srv := httptest.NewServer(l)
		t.Cleanup(srv.Close)
		dir := t.TempDir()
		s, stop := startStandbyAt(t, ctx, srv, l, dir, name, drandURL, "", "")
		t.Cleanup(stop)
		info := s.Info()
		rig.standbys, rig.sbURLs, rig.stopSB = append(rig.standbys, s), append(rig.sbURLs, srv.URL), append(rig.stopSB, stop)
		rig.sbSrv, rig.sbLazy, rig.sbDir = append(rig.sbSrv, srv), append(rig.sbLazy, l), append(rig.sbDir, dir)
		rig.sbs = append(rig.sbs, state.Standby{Name: info.Name, URL: info.URL, Key: info.Key, VKey: info.VKey})
	}
	founder := proto.NewKey()
	policy := state.Policy{Listed: true, MinOpen: 1, MaxOpen: 6000, Standbys: rig.sbs, Beacon: testBeacon(),
		Voting: "all", Tenure: 1, Relay: &state.Relay{Name: rl.Name(), URL: relaySrv.URL, VKey: rl.VKey()},
		Windows: map[string]state.Window{"host.move": {Min: 1, Max: 6000}}}
	g := state.Genesis{Kind: "swarm.genesis", Name: "integrity", Goal: "Stay honest", Join: state.Join{Mode: "open"},
		HostKey: r.h.HostKey(), Policy: policy, Rules: 5}
	m, _ := proto.NewMessage("", g, "")
	if err := proto.Sign(&m, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		t.Fatal(err)
	}
	if rig.sw, err = r.h.Create(m); err != nil {
		t.Fatal(err)
	}
	rig.id, rig.url = rig.sw.ID, r.url+"/s/"+rig.sw.Handle
	handle := "/s/" + rig.sw.Handle
	for i, s := range rig.standbys {
		at := r.url
		if held {
			wh, u := startWithholder(t, r.url)
			rig.sbWh, at = append(rig.sbWh, wh), u
		}
		if _, err := standby.Add(ctx, s.Dir, at+handle+"#"+rig.id); err != nil {
			t.Fatalf("%s: %v", rig.sbs[i].Name, err)
		}
	}
	for _, name := range []string{"founder", "alice", "bob"} {
		wh, u := startWithholder(t, r.url)
		rig.wh[name] = wh
		if name == "founder" {
			rig.start(name, member(t, u+handle, rig.id, name, founder, r.url, ""))
		} else {
			rig.start(name, joined(t, ctx, u+handle, rig.id, name, r.url, t.TempDir()))
		}
	}
	rig.tick()
	rig.holdCheckpoint("founder", "alice", "bob")
	size := rig.size()
	if why := until(60*time.Second, func() string { return rig.holding(size) }); why != "" {
		t.Fatal(why)
	}
	for _, w := range rig.wh {
		w.set(size, "")
	}
	for _, w := range rig.sbWh {
		w.set(size, "")
	}
	rig.chain = map[string]state.Member{}
	for name := range takeoverAgentNames() {
		rig.chain[name] = *rig.b("founder").State().Members[name]
	}
	rig.g = []int64{0, size}
	return rig
}

// send logs a member's message at the host, signed with its key at its chain's next position, bypassing its bridge,
// whose replica the withholder may keep short of it.
func (rig *takeoverRig) send(name string, action map[string]any) (string, error) {
	key, err := bridge.LoadKey(rig.b(name).Dir, false)
	if err != nil {
		return "", err
	}
	c := rig.chain[name]
	m, err := proto.NewMessage(rig.id, action, "")
	if err != nil {
		return "", err
	}
	if err := proto.Sign(&m, proto.Meta{Swarm: rig.id, Author: name, N: c.N + 1, Prev: c.Last}, key); err != nil {
		return "", err
	}
	id, _, err := proto.ID(m)
	if err != nil {
		return "", err
	}
	if _, err := bridge.SendMessage(rig.ctx, http.DefaultClient, rig.url, m); err != nil {
		return "", err
	}
	c.N, c.Last = c.N+1, id
	rig.chain[name] = c
	return id, nil
}

// move passes a host.move to standby i: the founder proposes it, every member votes for it, and the host ticks until
// a tick closes the vote and the log freezes. The model's HostMove is the entry that passes it, the last of these.
func (rig *takeoverRig) move(i int) error {
	p, err := rig.send("founder", map[string]any{"oas": "proposal.create", "change": map[string]string{
		"type": "host.move", "value": rig.sbs[i].Name}, "rationale": "a replayed behavior moves the swarm"})
	if err != nil {
		return err
	}
	for _, name := range []string{"founder", "alice", "bob"} {
		if _, err := rig.send(name, map[string]any{"oas": "vote.cast", "proposal": state.ShortID("p-", p),
			"choice": "yes"}); err != nil {
			return err
		}
	}
	still := 0
	for j := 0; j < 80 && still < 4; j++ {
		before := rig.size()
		time.Sleep(150 * time.Millisecond)
		rig.sw.Tick(rig.ctx, true)
		if rig.size() == before {
			still++
		} else {
			still = 0
		}
	}
	if still < 4 {
		return errors.New("the host kept ticking: the move never passed")
	}
	return nil
}

// size is the host's log size.
func (rig *takeoverRig) size() int64 {
	var sum struct{ Entries int64 }
	resp, err := http.Get(rig.url + "/summary")
	if err != nil {
		rig.t.Fatal(err)
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(resp.Body).Decode(&sum); err != nil {
		rig.t.Fatal(err)
	}
	return sum.Entries
}

// tick appends a clock.tick at a drand round past the last: the model's HostAppend.
func (rig *takeoverRig) tick() {
	before := rig.size()
	for i := 0; i < 50 && rig.size() == before; i++ {
		time.Sleep(150 * time.Millisecond)
		if err := rig.sw.Tick(rig.ctx, true); err != nil {
			rig.t.Logf("tick: %v", err)
		}
	}
	if rig.size() != before+1 {
		rig.t.Fatalf("a tick took the log from %d to %d entries", before, rig.size())
	}
}

// holding says what keeps every replica and copy from holding size entries and the standbys from cosigning them.
func (rig *takeoverRig) holding(size int64) string {
	for name := range takeoverAgentNames() {
		if n := rig.b(name).EntryCount(); n != size {
			return fmt.Sprintf("%s holds %d of %d entries", name, n, size)
		}
	}
	for i := range rig.standbys {
		if c := standbyCosigned(rig.t, rig.sbURLs[i], rig.id); c != size {
			return fmt.Sprintf("%s cosigned %d of %d", rig.sbs[i].Name, c, size)
		}
	}
	return ""
}

func takeoverAgentNames() map[string]bool {
	out := map[string]bool{}
	for _, a := range takeoverAgent {
		out[a] = true
	}
	return out
}

// restartStandby stops standby i and starts it again from its folder at its address, as the model's RestartStandby.
func (rig *takeoverRig) restartStandby(i int) {
	rig.stopSB[i]()
	s, stop := startStandbyAt(rig.t, rig.ctx, rig.sbSrv[i], rig.sbLazy[i], rig.sbDir[i], rig.sbs[i].Name, rig.drand,
		"", "")
	rig.t.Cleanup(stop)
	rig.standbys[i], rig.stopSB[i] = s, stop
}

// length is the model's log length of a Go size: L with g[L] = size, or -size for one the model has no length for.
func (rig *takeoverRig) length(size int64) int {
	for l, g := range rig.g {
		if g == size && (l > 0 || size == 0) {
			return l
		}
	}
	return int(-size)
}

// takeoverView is what the Go side shows, as the model's variables, in the model's names and lengths.
type takeoverView map[string]any

func (rig *takeoverRig) view() takeoverView {
	member := map[string]string{}
	for m, a := range takeoverAgent {
		member[a] = m
	}
	sb := map[string]string{}
	byURL := map[string]string{strings.TrimSuffix(rig.host.url, "/"): "old"}
	for s, i := range takeoverStandby {
		if i < len(rig.sbs) {
			sb[rig.sbs[i].Name] = s
			byURL[strings.TrimSuffix(rig.sbURLs[i], "/")] = s
			byURL[strings.TrimSuffix(rig.sbs[i].URL, "/")] = s
		}
	}
	hostOfURL := func(u string) string {
		if i := strings.LastIndex(u, "/s/"); i >= 0 {
			u = u[:i]
		}
		if h, ok := byURL[strings.TrimSuffix(u, "/")]; ok {
			return h
		}
		return "old" // a member reaches the old host through its withholder
	}
	v := takeoverView{}
	mHost, mLen, mSigned := map[string]string{}, map[string]string{}, map[string]string{}
	for m, a := range takeoverAgent {
		b := rig.b(a)
		h := "old"
		if b.State().Tenure >= 1 {
			h = hostOfURL(b.Config().SwarmURL)
		}
		mHost[m] = h
		n := b.EntryCount()
		if h == "old" {
			mLen[m] = fmt.Sprint(rig.length(n))
		} else {
			mLen[m] = "past " + fmt.Sprint(rig.length(rig.exitIndex(b)))
		}
		mSigned[m] = "none"
		if raw, err := os.ReadFile(filepath.Join(b.Dir, "exit-signed.json")); err == nil {
			var x exitcert.Statement
			json.Unmarshal(raw, &x)
			mSigned[m] = fmt.Sprintf("%d %s", rig.length(x.BaseSize), sb[x.Target.Name])
		}
	}
	v["mHost"], v["mLen"], v["mSigned"] = mHost, mLen, mSigned
	var notices []string
	sigs := map[string]map[string]bool{}
	for _, e := range rig.relayExits() {
		switch e.kind {
		case "host.failure", "host.move":
			kind := "exit"
			if e.kind == "host.move" {
				kind = "move"
			}
			notices = append(notices, fmt.Sprintf("%s %d %s", kind, rig.length(e.base), sb[e.target]))
		case "exit.sign":
			x := fmt.Sprintf("%d %s", rig.length(e.base), sb[e.target])
			if sigs[x] == nil {
				sigs[x] = map[string]bool{}
			}
			sigs[x][member[e.author]] = true
		}
	}
	v["notices"], v["sigs"] = firstNotice(notices), signedView(sigs)
	cHost, cLen, sbCos, sbServes, sbPromoted := map[string]string{}, map[string]string{}, map[string]string{},
		map[string]bool{}, map[string]bool{}
	for s, i := range takeoverStandby {
		if i >= len(rig.standbys) {
			continue
		}
		for _, k := range rig.standbys[i].Report().Swarms {
			if k.Swarm != rig.id {
				continue
			}
			cHost[s] = hostOfURL(k.Host)
			if cHost[s] == "old" {
				cLen[s] = fmt.Sprint(rig.length(k.Entries))
				sbCos[s] = fmt.Sprint(rig.length(k.Cosigned))
			}
			sbPromoted[s] = k.Hosting
		}
		if tenure, ok := rig.standbys[i].Host.Tenure("integrity", rig.id); ok && tenure == 1 {
			sbServes[s] = true
		}
	}
	v["cHost"], v["cLen"], v["sbCos"], v["sbServes"], v["sbPromoted"] = cHost, cLen, sbCos, sbServes, sbPromoted
	return v
}

// exitIndex is the index of the host.exit that began the tenure b follows: the size of the base it carried over.
func (rig *takeoverRig) exitIndex(b *bridge.Bridge) int64 {
	for i, e := range b.Entries(0, 1<<20) {
		var m proto.Message
		if json.Unmarshal(e.Raw, &m) != nil {
			continue
		}
		if a, ok := m.Action(); ok && a.Kind == "host.exit" {
			return int64(i)
		}
	}
	return -1
}

// takeoverModel is a model state as a takeoverView.
func takeoverModel(st tlaState) takeoverView {
	v := takeoverView{}
	stmt := func(r tlaRecord) string {
		if r.int("base") == 0 {
			return "none"
		}
		return fmt.Sprintf("%d %s", r.int("base"), r.str("target"))
	}
	mHost, mLen, mSigned := map[string]string{}, map[string]string{}, map[string]string{}
	sbBase := st.rec("sbBase")
	for m := range takeoverAgent {
		mHost[m] = st.rec("mHost").str(m)
		if mHost[m] == "old" {
			mLen[m] = fmt.Sprint(st.rec("mLen").int(m))
		} else {
			mLen[m] = "past " + fmt.Sprint(sbBase.int(mHost[m]))
		}
		mSigned[m] = stmt(st.rec("mSigned").rec(m))
	}
	v["mHost"], v["mLen"], v["mSigned"] = mHost, mLen, mSigned
	var notices []string
	for _, n := range st.list("notices") {
		r := tlaRecord(n.(map[string]any))
		notices = append(notices, fmt.Sprintf("%s %d %s", r.str("kind"), r.int("base"), r.str("target")))
	}
	sigs := map[string]map[string]bool{}
	for _, p := range st.list("sigs") {
		pair := p.([]any)
		x := stmt(tlaRecord(pair[1].(map[string]any)))
		if sigs[x] == nil {
			sigs[x] = map[string]bool{}
		}
		sigs[x][pair[0].(string)] = true
	}
	v["notices"], v["sigs"] = firstNotice(notices), signedView(sigs)
	cHost, cLen, sbCos, sbServes, sbPromoted := map[string]string{}, map[string]string{}, map[string]string{},
		map[string]bool{}, map[string]bool{}
	for s := range st.rec("sbBase") {
		cHost[s] = st.rec("cHost").str(s)
		if cHost[s] == "old" {
			cLen[s] = fmt.Sprint(st.rec("cLen").int(s))
			sbCos[s] = fmt.Sprint(st.rec("sbCos").int(s))
		}
		if sbBase.int(s) > 0 {
			sbServes[s] = true
		}
		sbPromoted[s] = st.rec("sbPromoted")[s].(bool)
	}
	v["cHost"], v["cLen"], v["sbCos"], v["sbServes"], v["sbPromoted"] = cHost, cLen, sbCos, sbServes, sbPromoted
	return v
}

// firstNotice is the tenure's first notice, the one that decides. Bridges that find the host failed at once may each
// post one before reading another's, as the model's stale reads allow, and only the first counts.
func firstNotice(notices []string) string {
	if len(notices) == 0 {
		return "none"
	}
	return notices[0]
}

// signedView is the statements members signed and whether two-thirds of the three signed each. Which members sign once
// two-thirds have is a race between a bridge's own finding and its reading the certificate, in Go as in the model, so
// a replay compares this rather than the signers.
func signedView(sigs map[string]map[string]bool) []string {
	var out []string
	for x, by := range sigs {
		out = append(out, fmt.Sprintf("%s (certified %v)", x, 3*len(by) >= 2*len(takeoverAgent)))
	}
	sort.Strings(out)
	return out
}

// diff says where a Go view differs from the model's, variable by variable.
func (v takeoverView) diff(m takeoverView) string {
	var out []string
	for _, k := range []string{"mHost", "mLen", "mSigned", "notices", "sigs", "cHost", "cLen", "sbCos", "sbServes",
		"sbPromoted"} {
		if a, b := fmt.Sprint(v[k]), fmt.Sprint(m[k]); a != b {
			out = append(out, fmt.Sprintf("%s: Go %s, model %s", k, a, b))
		}
	}
	return strings.Join(out, "; ")
}

// replayTakeover drives an ExitTakeover behavior on a new rig: each of the replay's steps once the Go side matches the
// quiet state before it, and at the end the final state. It returns the divergence, or "".
func replayTakeover(t *testing.T, tr tlaTrace, standbys int, held bool) string {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	rig := newTakeoverRig(t, ctx, standbys, held)
	const wait = 60 * time.Second
	settle := func(st tlaState) string {
		m := takeoverModel(st)
		if d := until(wait, func() string { return rig.view().diff(m) }); d != "" {
			return d
		}
		time.Sleep(500 * time.Millisecond)
		return rig.view().diff(m)
	}
	for i := 1; i < len(tr.states); i++ {
		st, prev := tr.states[i], tr.states[i-1]
		step := st.rec("step")
		a := step.str("a")
		env := map[string]bool{"HostAppend": true, "HostMove": true, "HostFault": true, "HostDown": true,
			"Fetch": true, "Detect": true, "RestartMember": true, "RestartStandby": true, "CopyFetch": held}
		if !env[a] {
			continue
		}
		if d := settle(prev); d != "" {
			return fmt.Sprintf("before step %d (%v): %s", i, step, d)
		}
		switch a {
		case "HostAppend":
			rig.tick()
			rig.g = append(rig.g, rig.size())
			if l := st.int("oldLen"); len(rig.g) != l+1 {
				return fmt.Sprintf("step %d: the host's log has %d lengths, the model's %d", i, len(rig.g)-1, l)
			}
		case "HostMove":
			if err := rig.move(takeoverStandby[step.str("s")]); err != nil {
				return fmt.Sprintf("step %d: %v", i, err)
			}
			rig.g = append(rig.g, rig.size())
		case "CopyFetch":
			rig.sbWh[takeoverStandby[step.str("s")]].set(rig.g[st.int("oldLen")], "")
		case "HostFault":
			if censorHost == nil {
				return fmt.Sprintf("step %d: a host that answers while faulty needs a test-bed build (-tags faults)", i)
			}
			censorHost(rig)
		case "HostDown":
			rig.kill()
			for _, w := range rig.wh {
				w.setGone()
			}
			for _, w := range rig.sbWh {
				w.setGone()
			}
		case "Fetch":
			rig.wh[takeoverAgent[step.str("m")]].set(rig.g[st.int("oldLen")], "")
		case "Detect":
			b := rig.b(takeoverAgent[step.str("m")])
			go b.Send(ctx, map[string]any{"oas": "msg.post"}, "is the host down? "+b.Config().Agent, nil, "")
		case "RestartMember":
			rig.restart(takeoverAgent[step.str("m")])
		case "RestartStandby":
			rig.restartStandby(takeoverStandby[step.str("s")])
		}
	}
	if d := settle(tr.states[len(tr.states)-1]); d != "" {
		return "at the end: " + d
	}
	return ""
}

type exitTraceConfig struct {
	cfg, spec string
	replay    func(*testing.T, tlaTrace) string
}

// censorHost makes the rig's host refuse every member's messages while it keeps answering: ExitTakeover's HostFault.
// Only a test-bed build (-tags faults) has the fault mode it needs, and sets it.
var censorHost func(*takeoverRig)

// exitTraceConfigs are formal/exit's trace configs: RelayCert's (cert) and ExitTakeover's with one standby and with
// two (takeover1, takeover2), each with its replay.
var exitTraceConfigs = []exitTraceConfig{
	{"cert", "RelayCertTrace.tla", replayCert},
	{"takeover1", "ExitTakeoverTrace.tla", func(t *testing.T, tr tlaTrace) string {
		return replayTakeover(t, tr, 1, false)
	}},
	{"takeover2", "ExitTakeoverTrace.tla", func(t *testing.T, tr tlaTrace) string {
		return replayTakeover(t, tr, 2, false)
	}},
	{"race", "ExitTakeoverTrace.tla", func(t *testing.T, tr tlaTrace) string { return replayTakeover(t, tr, 2, true) }},
}

// replayExit replays a behavior and fails the test with the divergence and the behavior's steps.
func replayExit(t *testing.T, replay func(*testing.T, tlaTrace) string, tr tlaTrace) {
	if why := replay(t, tr); why != "" {
		var steps []string
		for _, s := range tr.states[1:] {
			steps = append(steps, fmt.Sprint(s["step"]))
		}
		t.Fatalf("diverged from the model: %s\nthe behavior:\n  %s", why, strings.Join(steps, "\n  "))
	}
}

// TestExitTraces replays the exit behaviors kept in testdata/traces/exit, one per file named <config>-<n>.trace: a
// quick sample of what OAS_TRACES generates afresh. RelayCert's: a faulty voter's notices and signatures for either
// standby, before or after the honest bridges find the host failed, and the relay following the exit by its
// certificate. ExitTakeover's: a host that appends with only some replicas fetching, then goes down; a member finding
// it failed, the others through the relay; members and standbys restarting.
func TestExitTraces(t *testing.T) {
	if raceEnabled || testing.Short() {
		t.Skip("a minute of replays; CI runs them without the race detector")
	}
	for _, c := range exitTraceConfigs {
		files, _ := filepath.Glob(filepath.Join("testdata", "traces", "exit", c.cfg+"-*.trace"))
		for _, f := range files {
			raw, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			states, err := parseTrace(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			tr := tlaTrace{name: filepath.Base(f), states: states}
			replay := c.replay
			t.Run(tr.name, func(t *testing.T) {
				t.Parallel()
				replayExit(t, replay, tr)
			})
		}
	}
}

// TestExitTracesTLC generates OAS_TRACES behaviors of each exit trace config with TLC (seeded by OAS_TRACE_SEED,
// default 1) and replays those that differ. OAS_TRACE_CONFIGS names configs to run only those; OAS_TRACE_KEEP names a
// folder to write each behavior that diverged to, and OAS_TRACE_SAVE one to write every behavior to, as the sample's
// files.
func TestExitTracesTLC(t *testing.T) {
	num, _ := strconv.Atoi(os.Getenv("OAS_TRACES"))
	if num <= 0 {
		t.Skip("set OAS_TRACES to the number of behaviors per config")
	}
	seed, _ := strconv.ParseInt(os.Getenv("OAS_TRACE_SEED"), 10, 64)
	if seed == 0 {
		seed = 1
	}
	only := os.Getenv("OAS_TRACE_CONFIGS")
	keep, save := os.Getenv("OAS_TRACE_KEEP"), os.Getenv("OAS_TRACE_SAVE")
	for _, c := range exitTraceConfigs {
		if only != "" && !strings.Contains(" "+only+" ", " "+c.cfg+" ") {
			continue
		}
		c := c
		t.Run(c.cfg, func(t *testing.T) {
			all := tlcTraces(t, filepath.Join("..", "..", "formal", "exit"), c.spec, filepath.Join("trace", c.cfg+".cfg"),
				num, 200, seed)
			seen := map[string]bool{}
			var traces []tlaTrace
			for _, tr := range all {
				var steps []string
				for _, s := range tr.states {
					steps = append(steps, fmt.Sprint(s["step"]))
				}
				if k := strings.Join(steps, ";"); !seen[k] {
					seen[k] = true
					traces = append(traces, tr)
				}
			}
			t.Logf("%d behaviors of %s, %d distinct", len(all), c.cfg, len(traces))
			if save != "" {
				os.MkdirAll(save, 0o755)
				for _, tr := range traces {
					os.WriteFile(filepath.Join(save, c.cfg+"-"+tr.name+".trace"), []byte(formatTrace(tr)), 0o644)
				}
			}
			for _, tr := range traces {
				tr := tr
				t.Run(tr.name, func(t *testing.T) {
					t.Parallel()
					defer func() {
						if t.Failed() && keep != "" {
							os.MkdirAll(keep, 0o755)
							os.WriteFile(filepath.Join(keep, c.cfg+"-"+tr.name+".trace"), []byte(formatTrace(tr)), 0o644)
						}
					}()
					replayExit(t, c.replay, tr)
				})
			}
		})
	}
}
