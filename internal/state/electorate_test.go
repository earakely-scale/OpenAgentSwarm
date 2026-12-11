package state

import (
	"crypto/ed25519"
	"fmt"
	"math/rand/v2"
	"os"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

type refElectorate struct {
	summary exitcert.Summary
	leaves  map[string][]exitcert.Agent
}

// referenceElectorate is the electorate leaf as the exit rule's own code gives it, from scratch: the principals of
// exitElectorate(true), each agent early when exitElectorate(false) leaves it out, and the first count's size.
func referenceElectorate(s *State) refElectorate {
	second, first := s.exitElectorate(true), s.exitElectorate(false)
	ref := refElectorate{leaves: map[string][]exitcert.Agent{}}
	values := map[string][]byte{}
	for p, ids := range second {
		ids = slices.Sorted(slices.Values(ids))
		var agents []exitcert.Agent
		for _, id := range ids {
			agents = append(agents, exitcert.Agent{ID: id, Key: s.Members[id].Key, Early: !slices.Contains(first[p], id)})
		}
		ref.leaves[p] = agents
		values[p] = exitcert.LeafValue(agents)
	}
	ref.summary = exitcert.Summary{Active: len(first), Count: len(second), Root: smt.FormatRoot(smt.RootOf(values))}
	return ref
}

// checkElectorate compares the electorate the state map follows with the exit rule's, leaf by leaf.
func checkElectorate(s *State) string {
	got, ok := s.ElectorateSummary()
	if !ok {
		return "no electorate leaf under rules 5"
	}
	ref := referenceElectorate(s)
	if got != ref.summary {
		e := s.cache.smap.elect
		for p, want := range ref.leaves {
			if v, found := e.tree.Get(p); !found || string(v) != string(exitcert.LeafValue(want)) {
				return fmt.Sprintf("principal %s: the map holds %s, the exit rule %s", p, v, exitcert.LeafValue(want))
			}
		}
		return fmt.Sprintf("summary %+v, the exit rule's %+v", got, ref.summary)
	}
	return ""
}

// TestPropertyRules5 replays random logs on rules 5 as TestPropertyRules4 does rules 4's, and after every entry checks
// that the electorate leaf the map follows by its deadline queue is the one the exit rule's code gives from scratch:
// the same principals, agents, keys and early agents, and both counts. freshRoot builds the leaf the same way, so every
// root the replays compare checks it too.
func TestPropertyRules5(t *testing.T) {
	logs, entries := envInt("OAS_PROPERTY_LOGS5", 200), envInt("OAS_PROPERTY_ENTRIES5", 150)
	if raceEnabled && os.Getenv("OAS_PROPERTY_LOGS5") == "" {
		logs = 6
	}
	var next, total, checked, settledWork, rebuilt, exits atomic.Int64
	var mu sync.Mutex
	var failures []string
	fail := func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		if len(failures) < 5 {
			failures = append(failures, msg)
		}
	}
	var wg sync.WaitGroup
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				seed := uint64(next.Add(1))
				if seed > uint64(logs) {
					return
				}
				g := randomLogRules(seed, entries, 5)
				plain, _ := replayFast(g.log, false, seed)
				shuffled, problem := replayFast(g.log, true, seed)
				if problem != "" {
					fail(fmt.Sprintf("seed %d: %s", seed, problem))
				}
				if i, diff := compareSteps(plain, shuffled); i >= 0 {
					fail(fmt.Sprintf("seed %d, entry %d (%s): two replays differ:\n%s", seed, i, kindOf(g.log[i]), diff))
				}
				st := New()
				var last *electorate
				for i, e := range g.log {
					if _, err := st.ApplyTx(int64(i), e.id, e.m); err == nil && kindOf(e) == "host.exit" {
						exits.Add(1)
					}
					if st.RulesIn() < 5 {
						continue
					}
					if why := checkElectorate(st); why != "" {
						fail(fmt.Sprintf("seed %d, after entry %d (%s): %s", seed, i, kindOf(e), why))
						break
					}
					if el := st.cache.smap.elect; el != last && last != nil {
						rebuilt.Add(1)
						last = el
					} else {
						settledWork.Add(int64(el.settled))
						last = el
					}
					checked.Add(1)
				}
				if got, want := st.Root(), freshRoot(st); got != want {
					fail(fmt.Sprintf("seed %d: root %s, rebuilt from the exit rule %s", seed, got, want))
				}
				total.Add(int64(len(g.log)))
			}
		}()
	}
	wg.Wait()
	for _, f := range failures {
		t.Error(f)
	}
	t.Logf("%d rules-5 logs, %d entries, the electorate checked after %d of them (%d exits taken); settling looked "+
		"at %d principals in all, and rebuilt %d times", logs, total.Load(), checked.Load(), exits.Load(),
		settledWork.Load(), rebuilt.Load())
}

// TestExitCertificateMatchesExitQuorum signs random exits at random points of random rules-5 logs, from voters,
// dormant and early agents, members who aren't voters, foreign keys and other statements, in the form rules 5 counts
// and in others, and checks that a certificate is built exactly when ExitQuorum passes, that it verifies against the
// state's root with ExitQuorum's counts, and that tampering with it in any way fails.
func TestExitCertificateMatchesExitQuorum(t *testing.T) {
	logs := envInt("OAS_CERT_LOGS", 120)
	if raceEnabled && os.Getenv("OAS_CERT_LOGS") == "" {
		logs = 4
	}
	var next, cases, passed, tampered atomic.Int64
	var mu sync.Mutex
	var failures []string
	fail := func(msg string) {
		mu.Lock()
		defer mu.Unlock()
		if len(failures) < 5 {
			failures = append(failures, msg)
		}
	}
	var wg sync.WaitGroup
	for w := 0; w < runtime.GOMAXPROCS(0); w++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				seed := uint64(next.Add(1))
				if seed > uint64(logs) {
					return
				}
				r := rand.New(rand.NewPCG(seed, 5))
				g := newGen4(seed, 5)
				var prevRoot string
				for len(g.log) < 200 {
					g.randomStep()
					if r.IntN(8) != 0 || g.st.RulesIn() < 5 {
						continue
					}
					cases.Add(1)
					root := g.st.Root()
					x := ExitStatement{Swarm: g.st.SwarmID, Tenure: g.st.Tenure + 1, BaseSize: int64(len(g.log)),
						BaseRoot: fmt.Sprintf("root-%d", r.IntN(3)), Target: Standby{Name: "sb", URL: "https://sb.test",
							Key: proto.DIDKey(g.key().Public().(ed25519.PublicKey)), VKey: "sb+0+AQ"}}
					sigs := randomExitSigs(r, g, x)
					_, _, ok := g.st.ExitQuorum(x, sigs)
					c, err := g.st.ExitCertificate(x, sigs)
					if ok != (err == nil) {
						fail(fmt.Sprintf("seed %d, entry %d: ExitQuorum says %v, ExitCertificate %v", seed, len(g.log),
							ok, err))
						continue
					}
					if !ok {
						continue
					}
					passed.Add(1)
					n1, n2, err := exitcert.Verify(*c, x, root)
					want1 := len(g.st.exitSigners(x, sigs, g.st.exitElectorate(false)))
					want2 := len(g.st.exitSigners(x, sigs, g.st.exitElectorate(true)))
					if err != nil || n1 != want1 || n2 != want2 {
						fail(fmt.Sprintf("seed %d, entry %d: the certificate gives %d/%d signers and %v; the rule "+
							"counts %d/%d", seed, len(g.log), n1, n2, err, want1, want2))
						continue
					}
					for _, bad := range tamperCert(r, *c, g, x) {
						tampered.Add(1)
						if _, _, err := exitcert.Verify(bad.c, bad.x, root); err == nil {
							fail(fmt.Sprintf("seed %d, entry %d: a certificate %s still verifies", seed, len(g.log),
								bad.what))
						}
					}
					if prevRoot != "" && prevRoot != root {
						tampered.Add(1)
						if _, _, err := exitcert.Verify(*c, x, prevRoot); err == nil {
							fail(fmt.Sprintf("seed %d, entry %d: a certificate verifies against an earlier state",
								seed, len(g.log)))
						}
					}
					prevRoot = root
				}
			}
		}()
	}
	wg.Wait()
	for _, f := range failures {
		t.Error(f)
	}
	if passed.Load() == 0 {
		t.Error("no exit passed: the test checks nothing")
	}
	t.Logf("%d logs, %d exits signed, %d passing, %d tampered certificates refused", logs, cases.Load(),
		passed.Load(), tampered.Load())
}

// randomExitSigs signs x from a random share of the swarm's agents, mostly in the form rules 5 counts, some in
// another form, for another statement, with a key not the agent's, or twice.
func randomExitSigs(r *rand.Rand, g *gen, x ExitStatement) []proto.Message {
	share := r.Float64()
	var sigs []proto.Message
	for _, a := range g.members {
		if r.Float64() > share {
			continue
		}
		key, stmt := a.key, x
		switch r.IntN(14) {
		case 0:
			key = g.key()
		case 1:
			stmt.Tenure++
		case 2:
			m, _ := newMessage(x.Swarm, map[string]any{"oas": "exit.sign", "swarm": x.Swarm,
				"tenure": x.Tenure, "base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target}, "")
			if proto.Sign(&m, proto.Meta{Swarm: x.Swarm, Author: a.id}, a.key) == nil {
				sigs = append(sigs, m)
			}
			continue
		case 3:
			m, _ := exitcert.Sign(x, a.id, a.key)
			sigs = append(sigs, m)
		}
		m, err := exitcert.Sign(stmt, a.id, key)
		if err != nil {
			panic(err)
		}
		sigs = append(sigs, m)
	}
	r.Shuffle(len(sigs), func(i, j int) { sigs[i], sigs[j] = sigs[j], sigs[i] })
	return sigs
}

type badCert struct {
	what string
	c    exitcert.Certificate
	x    ExitStatement
}

func tamperCert(r *rand.Rand, c exitcert.Certificate, g *gen, x ExitStatement) []badCert {
	clone := func() exitcert.Certificate {
		d := c
		d.Signers = make([]exitcert.Signer, len(c.Signers))
		for i, sg := range c.Signers {
			sg.Agents = slices.Clone(sg.Agents)
			d.Signers[i] = sg
		}
		d.Proof.Depths = slices.Clone(c.Proof.Depths)
		d.Proof.Hashes = slices.Clone(c.Proof.Hashes)
		d.Electorate.Proof.Siblings = slices.Clone(c.Electorate.Proof.Siblings)
		return d
	}
	var out []badCert
	i := r.IntN(len(c.Signers))
	{
		d := clone()
		sig := []byte(d.Signers[i].Sig)
		sig[r.IntN(len(sig)-2)] ^= 1
		d.Signers[i].Sig = string(sig)
		out = append(out, badCert{"with a forged signature", d, x})
	}
	{
		d := clone()
		d.Signers = append(d.Signers, d.Signers[i])
		out = append(out, badCert{"naming a principal twice", d, x})
	}
	{
		d := clone()
		d.Signers[i].Principal = "anon:0000000000000000"
		out = append(out, badCert{"with a signer outside the electorate", d, x})
	}
	{
		d := clone()
		a := &d.Signers[i].Agents[d.Signers[i].Agent]
		a.Early = !a.Early
		out = append(out, badCert{"with an agent's early flag flipped", d, x})
	}
	{
		d := clone()
		other := g.key()
		d.Signers[i].Agents[d.Signers[i].Agent].Key = proto.DIDKey(other.Public().(ed25519.PublicKey))
		m, _ := exitcert.Sign(x, d.Signers[i].Agents[d.Signers[i].Agent].ID, other)
		meta, _ := m.SwarmMeta()
		d.Signers[i].Sig = meta.Sig[strings.LastIndex(meta.Sig, ".")+1:]
		out = append(out, badCert{"signed by a key the electorate doesn't hold", d, x})
	}
	{
		d := clone()
		d.Signers[i].Agent = len(d.Signers[i].Agents)
		out = append(out, badCert{"naming an agent its leaf lacks", d, x})
	}
	{
		d := clone()
		d.Signers[i].Agents = append(d.Signers[i].Agents, exitcert.Agent{ID: "zz-extra", Key: d.Signers[i].Agents[0].Key})
		out = append(out, badCert{"with an agent added to a leaf", d, x})
	}
	{
		d := clone()
		d.Electorate.Value.Count++
		out = append(out, badCert{"with the electorate inflated", d, x})
		d = clone()
		d.Electorate.Value.Count, d.Electorate.Value.Active = len(d.Signers), len(d.Signers)
		if d.Electorate.Value != c.Electorate.Value {
			out = append(out, badCert{"with the electorate deflated to its signers", d, x})
		}
	}
	{
		d := clone()
		d.Statement.Tenure++
		y := x
		y.Tenure++
		out = append(out, badCert{"replayed into another tenure", d, y})
		out = append(out, badCert{"of another statement", clone(), y})
	}
	if need := (2*c.Electorate.Value.Count + 2) / 3; need >= 2 {
		d := clone()
		keep := d.Signers[:min(need-1, len(d.Signers))]
		var names []string
		for _, sg := range keep {
			names = append(names, sg.Principal)
		}
		if _, mp, err := g.st.cache.smap.elect.tree.ProveMulti(names); err == nil &&
			!exitcert.Passes(c.Electorate.Value, countFirst(keep), len(keep)) {
			d.Signers, d.Proof = keep, mp
			out = append(out, badCert{"short of two-thirds", d, x})
		}
	}
	if len(c.Proof.Hashes) > 0 {
		d := clone()
		d.Proof.Hashes[r.IntN(len(d.Proof.Hashes))][r.IntN(32)] ^= 1
		out = append(out, badCert{"with a multiproof hash changed", d, x})
	}
	return out
}

func countFirst(signers []exitcert.Signer) int {
	n := 0
	for _, sg := range signers {
		if !sg.Agents[sg.Agent].Early {
			n++
		}
	}
	return n
}

// TestElectorateSettlesOnlyWhatChanged builds a rules-5 state of 2,000 voters and checks that a root after one member
// changed looks at one principal, a root after the round passed some agents' deadlines looks at those alone, and a
// root after nothing changed at none: the electorate is never rehashed whole.
func TestElectorateSettlesOnlyWhatChanged(t *testing.T) {
	st := New()
	st.SwarmID, st.Rules, st.Founder, st.Round = "oas1test", 5, "m0000", 5000
	st.Policy.Voting, st.Policy.Dormancy = "all", 1000
	r := rand.New(rand.NewPCG(1, 2))
	for i := 0; i < 2000; i++ {
		id := fmt.Sprintf("m%04d", i)
		key := proto.DIDKey(ed25519.NewKeyFromSeed(append(make([]byte, 28), byte(i>>8), byte(i), 0, 1)).Public().(ed25519.PublicKey))
		st.Members[id] = &Member{ID: id, Key: key, Principal: fmt.Sprintf("anon:%016x", i/2), Roles: []string{},
			LastActive: 4000 + uint64(r.IntN(1000))}
		st.Keys[key] = id
	}
	st.Root()
	e := st.cache.smap.elect
	if e.settled != 1000 {
		t.Fatalf("the first root built %d principals, want 1000", e.settled)
	}
	if why := checkElectorate(st); why != "" {
		t.Fatal(why)
	}
	st.Root()
	if e.settled != 0 {
		t.Fatalf("a root with nothing changed looked at %d principals", e.settled)
	}
	m := st.Members["m0042"]
	m.LastActive = st.Round
	st.cache.changed(byMember, m.ID)
	st.Root()
	if e.settled != 1 {
		t.Fatalf("a root after one member changed looked at %d principals", e.settled)
	}
	due := map[string]bool{}
	st.Round = 5050
	for _, m := range st.Members {
		if m.LastActive+1000 < st.Round {
			due[m.Principal] = true
		}
	}
	st.Root()
	if e.settled != len(due) || len(due) == 0 {
		t.Fatalf("a root after the round passed %d principals' deadlines looked at %d", len(due), e.settled)
	}
	if why := checkElectorate(st); why != "" {
		t.Fatal(why)
	}
	st.Policy.Dormancy = 2000
	st.Root()
	if e = st.cache.smap.elect; e.settled != 1000 {
		t.Fatalf("a change of dormancy_rounds rebuilt %d principals, want all 1000", e.settled)
	}
	if why := checkElectorate(st); why != "" {
		t.Fatal(why)
	}
}
