package state

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// The generator writes signed swarm logs for the benchmarks and the property test. It is deterministic: the same
// seed gives the same keys, message ids and entries, so every choice it makes walks maps in sorted order.

type gActor struct {
	id   string
	key  ed25519.PrivateKey
	n    uint64
	last string
}

type genEntry struct {
	id string
	m  proto.Message
}

type genConfig struct {
	rules     int     // the genesis's rules; 0 names none
	password  bool    // a password swarm
	voteAll   bool    // policy voting "all"
	witnesses int     // witnesses named in the genesis (rules 3)
	quorum    int     // their quorum; 0 needs all
	standbys  int     // standbys named in the genesis
	relay     bool    // a relay named in the genesis
	bad       float64 // the share of deliberately broken messages
	tickEvery int     // mean entries between ticks
	roundStep uint64  // mean rounds a tick advances
	lease     uint64  // lease_rounds
	minOpen   uint64
	maxOpen   uint64
	strict    bool   // every entry must be accepted (the benchmark logs)
	story     bool   // mostly work tasks through and sponsor, so members earn votes under rules 3
	v4        bool   // send rules 4's actions too (randomLog4)
	gov       Policy // rules 4's policy fields for the genesis
}

type gen struct {
	seen      bool // its entries name a head under a host too
	r         *rand.Rand
	cfg       genConfig
	st        *State
	host      *gActor
	hostNotes *tlog.Signer
	joinKey   ed25519.PrivateKey
	wits      []*tlog.Signer
	sbKeys    []ed25519.PrivateKey
	members   []*gActor
	byID      map[string]*gActor
	log       []genEntry
	msgs      uint64
	rejected  int
	names     int
	vc        voterCache
	reached   map[string]bool   // rules-4 situations the log reached that the final state doesn't show
	seals     map[string]*gSeal // rules 5: what members' bridges keep of their sealed verdicts, by commitment
	fed       *genFed           // rules 6: the child the generator creates and anchors (gen6_test.go)
	people    *genPeople        // rules 7: the person keys the generator minted (gen7_test.go)
	jr        *rand.Rand        // rules 7: when the jurors' generator acts, apart from r (gen7_test.go)
	pm        *rand.Rand        // rules 7: when the checker permits' generator acts, apart from r (gen7_test.go)
	ff        *rand.Rand        // rules 7: when the federation floor's generator acts, apart from r (fedfloor7_gen_test.go)
	step      func(uint64)      // once members hold the log: what a tick becomes (batch8_test.go)
	batch     []LoggedEntry     // the entries logged since the last one
	before    map[string]string // the members' keys before the first of them
}

// gSeal is what a generated member's bridge keeps of a sealed rules-5 verdict until it reveals it.
type gSeal struct {
	by                   *gActor
	task                 string
	entry                int64
	decision, note, salt string
}

type voterCache struct {
	at   int
	list []*gActor
}

func newGen(seed uint64, cfg genConfig) *gen {
	g := &gen{r: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15)), cfg: cfg, st: New(), byID: map[string]*gActor{},
		reached: map[string]bool{}, jr: rand.New(rand.NewPCG(seed^0x6a09e667f3bcc909, seed)),
		pm: rand.New(rand.NewPCG(seed^0xbb67ae8584caa73b, seed)), ff: rand.New(rand.NewPCG(seed^0x3c6ef372fe94f82b, seed))}
	g.host = &gActor{id: "host", key: g.key()}
	var err error
	if g.hostNotes, err = tlog.NewSigner("gen-host", g.host.key); err != nil {
		panic(err)
	}
	return g
}

func (g *gen) key() ed25519.PrivateKey {
	var seed [32]byte
	for i := 0; i < 32; i += 8 {
		v := g.r.Uint64()
		for j := 0; j < 8; j++ {
			seed[i+j] = byte(v >> (8 * j))
		}
	}
	return ed25519.NewKeyFromSeed(seed[:])
}

func did(k ed25519.PrivateKey) string { return proto.DIDKey(k.Public().(ed25519.PublicKey)) }

func (g *gen) chance(p float64) bool { return g.r.Float64() < p }

func pick[T any](g *gen, list []T) T { return list[g.r.IntN(len(list))] }

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// message builds and signs a message from a with the next chain position.
func (g *gen) message(a *gActor, ctx string, action any, text string) (string, proto.Message) {
	return g.messageAt(a, a.key, ctx, action, text, a.n+1, a.last)
}

func (g *gen) messageAt(a *gActor, key ed25519.PrivateKey, ctx string, action any, text string, n uint64,
	prev string) (string, proto.Message) {
	m := proto.Message{MessageID: fmt.Sprintf("%032x", g.msgs), ContextID: ctx, Role: "ROLE_USER",
		Extensions: []string{proto.ExtURI}}
	g.msgs++
	if g.st.byMembers() {
		action, text = inText(action, text), ""
	}
	if text != "" {
		m.Parts = append(m.Parts, proto.Part{Text: text})
	}
	if action != nil {
		raw, err := json.Marshal(action)
		if err != nil {
			panic(err)
		}
		m.Parts = append(m.Parts, proto.Part{Data: raw})
	}
	meta := proto.Meta{Swarm: g.st.SwarmID, Author: a.id, N: n, Prev: prev}
	if g.st.byMembers() || g.seen {
		meta.Seen = Head(g.final(), [32]byte{1})
	}
	if err := proto.Sign(&m, meta, key); err != nil {
		panic(err)
	}
	id, _, err := proto.ID(m)
	if err != nil {
		panic(err)
	}
	return id, m
}

// final is how many entries the log had before the batch being made.
func (g *gen) final() int64 { return g.st.Entries - int64(len(g.batch)) }

// push logs a message and applies it to the generator's replica, advancing its author's chain if accepted.
func (g *gen) push(a *gActor, id string, m proto.Message) error {
	if g.step != nil {
		meta, _ := m.SwarmMeta()
		act, _ := m.Action()
		if act.Kind == "member.join" {
			if err := g.st.mayLog(id, meta, act, nil, &finalLog{size: g.final(), root: testRoots}); err != nil {
				g.rejected++
				return err
			}
		}
		if len(g.batch) > 0 && act.Kind != "member.join" && g.before[a.id] != meta.Key {
			g.step(0) // the batch's other entries let it in, so it waits for the next
		}
		if len(g.batch) == 0 {
			g.before = map[string]string{}
			for _, mem := range g.st.Members {
				if !mem.Left && !mem.Removed {
					g.before[mem.ID] = mem.Key
				}
			}
		}
		g.st.log, g.st.hadKeys = &finalLog{size: g.final(), root: testRoots}, g.before
		_, refused, err := g.st.ApplyLogged(g.st.Entries, id, m)
		if err != nil {
			g.rejected++
			return err
		}
		g.batch = append(g.batch, LoggedEntry{ID: id, Message: m})
		a.n, a.last = meta.N, id
		return refused
	}
	idx := int64(len(g.log))
	g.log = append(g.log, genEntry{id, m})
	upgrade, rules, gov := g.st.Upgrade, g.st.RulesIn(), g.st.Policy.Governance
	var err error
	if g.cfg.strict {
		_, err = g.st.Apply(idx, id, m)
		if err != nil {
			panic(fmt.Sprintf("strict log, entry %d: %v", idx, err))
		}
	} else {
		_, err = g.st.ApplyTx(idx, id, m)
	}
	if err != nil {
		g.rejected++
		return err
	}
	if upgrade != nil && g.st.Upgrade == nil && g.st.RulesIn() == rules {
		if g.st.Round >= upgrade.LapseRound {
			g.reached["upgrade lapsed"] = true
		} else {
			g.reached["upgrade cancelled"] = true
		}
	}
	if g.st.Policy.Governance != gov {
		g.noteGovernance()
	}
	if a != nil {
		meta, _ := m.SwarmMeta()
		a.n, a.last = meta.N, id
	}
	return nil
}

func (g *gen) send(a *gActor, action any, text string) error {
	action, seal := g.sealReview(a, action)
	ctx := g.st.SwarmID
	id, m := g.message(a, ctx, action, text)
	err := g.push(a, id, m)
	if err == nil && seal != nil {
		if g.seals == nil {
			g.seals = map[string]*gSeal{}
		}
		g.seals[action.(map[string]any)["commitment"].(string)] = seal
	}
	return err
}

// sealReview turns a rules-5 review of a drawn submission that names its decision into the sealed review a bridge
// sends, and returns what the bridge keeps to reveal it; one time in 20 it sends the decision as it is, which the rules
// refuse. Only in a log born on rules 5: a rules-4 log that moves to rules 5 keeps the steps it took before, so that the
// rules-4 golden digest, whose replay stops at the move, still pins the same logs.
func (g *gen) sealReview(a *gActor, action any) (any, *gSeal) {
	act, ok := action.(map[string]any)
	if !ok || act["oas"] != "task.review" || g.cfg.rules < 5 || g.st.RulesIn() < 5 || act["commitment"] != nil {
		return action, nil
	}
	tid, _ := act["task"].(string)
	decision, _ := act["decision"].(string)
	t := g.st.Tasks[tid]
	if t == nil || t.Draw == nil || t.Status != "submitted" || t.Submission == nil || g.chance(0.05) {
		return action, nil
	}
	note, _ := act["note"].(string)
	h := sha256.Sum256([]byte(fmt.Sprintf("gen salt\n%s\n%s\n%d", tid, a.id, len(g.log))))
	seal := &gSeal{by: a, task: tid, entry: t.Submission.Entry, decision: decision, note: note,
		salt: hex.EncodeToString(h[:])}
	out := map[string]any{}
	for k, v := range act {
		if k != "decision" && k != "note" {
			out[k] = v
		}
	}
	out["commitment"] = VerdictCommitment(tid, seal.entry, a.id, decision, seal.salt, g.st.noted(note))
	return out, seal
}

// randomReveal has a member's bridge reveal a sealed rules-5 verdict once its submission's verdicts are being
// revealed, most of the time; now and then it reveals one that doesn't match, which the rules refuse, or one early,
// which strikes it; and a verdict left sealed lapses at the reveal round.
func (g *gen) randomReveal() {
	for _, t := range g.st.SortedTasks() {
		d := t.Draw
		if t.Status != "submitted" || d == nil {
			continue
		}
		for _, v := range d.Verdicts {
			sv := g.seals[v.Commitment]
			if sv == nil || !v.sealed() {
				continue
			}
			decision := sv.decision
			switch {
			case d.Stage == 2 && g.chance(0.85):
			case d.Stage == 2 && g.chance(0.3):
				decision = map[string]string{"accept": "send_back", "send_back": "accept"}[decision]
			case d.Stage < 2 && g.chance(0.04):
				g.reached["verdict disclosed early"] = true
			default:
				continue
			}
			_ = g.send(sv.by, map[string]any{"oas": "task.reveal", "task": sv.task, "submission": sv.entry,
				"decision": decision, "note": sv.note, "salt": sv.salt}, "")
			return
		}
	}
}

func (g *gen) genesis() {
	founder := &gActor{id: "founder", key: g.key()}
	p := Policy{Listed: g.chance(0.5), MinOpen: g.cfg.minOpen, MaxOpen: g.cfg.maxOpen, Lease: g.cfg.lease}
	if g.cfg.voteAll {
		p.Voting = "all"
	}
	for i := 0; i < g.cfg.witnesses; i++ {
		w, err := tlog.NewSigner(fmt.Sprintf("w-%d", i), g.key())
		if err != nil {
			panic(err)
		}
		g.wits = append(g.wits, w)
		p.Witnesses = append(p.Witnesses, Witness{Name: w.Name, URL: "https://" + w.Name + ".example", VKey: w.VKey})
	}
	p.WitnessQuorum = g.cfg.quorum
	if g.cfg.v4 {
		gv := g.cfg.gov
		p.Windows, p.Tenure, p.Dormancy, p.SponsorEvery = gv.Windows, gv.Tenure, gv.Dormancy, gv.SponsorEvery
		p.GoalCooldown, p.Extension, p.Reconfirm, p.UpgradeLapse = gv.GoalCooldown, gv.Extension, gv.Reconfirm,
			gv.UpgradeLapse
		p.Vouching = gv.Vouching
		if g.cfg.rules >= 5 {
			p.Audit, p.Review = gv.Audit, gv.Review
		}
		if g.cfg.rules >= 6 {
			p.Federation = gv.Federation
		}
	}
	for i := 0; i < g.cfg.standbys; i++ {
		p.Standbys = append(p.Standbys, g.standby(i))
	}
	if g.cfg.relay {
		r, _ := tlog.NewSigner("relay", g.key())
		p.Relay = &Relay{Name: "relay", URL: "https://relay.example", VKey: r.VKey}
	}
	gen := Genesis{Kind: "swarm.genesis", Name: "gen", Goal: "Replay a generated swarm", Rules: g.cfg.rules,
		Join: Join{Mode: "open"}, Policy: p, HostKey: did(g.host.key), Harness: "gen",
		Profile: Profile{Description: "the founder", Skills: []string{"go"}}, Tags: []string{"gen"}}
	if g.cfg.password {
		g.joinKey = g.key()
		gen.Join = Join{Mode: "password", Salt: "c2FsdA", Key: did(g.joinKey)}
	}
	id, m := g.message(founder, "", gen, "")
	if err := g.push(founder, id, m); err != nil {
		panic(err)
	}
	g.members = append(g.members, founder)
	g.byID[founder.id] = founder
}

// standby i's description; its key is the i-th generated one, so a later exit can sign with it.
func (g *gen) standby(i int) Standby {
	for len(g.sbKeys) <= i {
		g.sbKeys = append(g.sbKeys, g.key())
	}
	name := fmt.Sprintf("sb-%d", i)
	s, err := tlog.NewSigner(name, g.sbKeys[i])
	if err != nil {
		panic(err)
	}
	return Standby{Name: name, URL: "https://" + name + ".example", Key: did(g.sbKeys[i]), VKey: s.VKey}
}

func (g *gen) tick(advance uint64) error {
	round := g.st.Round + advance
	if g.step != nil {
		g.step(round)
		return nil
	}
	return g.send(g.host, map[string]any{"oas": "clock.tick", "round": round, "signature": g.tickSig(round),
		"root": g.st.Root()}, "")
}

// tickSig is a tick's signature: the test beacon's under rules 4, which verify it, and a placeholder before.
func (g *gen) tickSig(round uint64) string {
	if g.st.RulesIn() < 4 {
		return "00"
	}
	return testSig(round)
}

func (g *gen) newName() string {
	g.names++
	return fmt.Sprintf("m%d-%s", g.names, []string{"ant", "bee", "cat", "doe", "eel"}[g.names%5])
}

func (g *gen) join(name string) (*gActor, error) {
	a := &gActor{id: name, key: g.key()}
	act := map[string]any{"oas": "member.join", "harness": "gen",
		"profile": map[string]any{"description": "member " + name, "skills": []string{"go", "tests"}}}
	if g.joinKey != nil {
		act["proof"] = fmt.Sprintf("%x", ed25519.Sign(g.joinKey, JoinStatement(g.st.SwarmID, did(a.key))))
	}
	err := g.send(a, act, "")
	if err == nil {
		g.members = append(g.members, a)
		g.byID[a.id] = a
	}
	return a, err
}

func (g *gen) current() []*gActor {
	var out []*gActor
	for _, a := range g.members {
		if m := g.st.Members[a.id]; m != nil && !m.Left && !m.Removed {
			out = append(out, a)
		}
	}
	return out
}

func (g *gen) voters() []*gActor {
	var out []*gActor
	for _, id := range g.st.Voters() {
		if a := g.byID[id]; a != nil {
			out = append(out, a)
		}
	}
	return out
}

func (g *gen) tasksWith(status string) []*Task {
	var out []*Task
	for _, id := range sortedKeys(g.st.Tasks) {
		if t := g.st.Tasks[id]; status == "" || t.Status == status {
			out = append(out, t)
		}
	}
	return out
}

func (g *gen) digest() string { return fmt.Sprintf("sha256:%064x", g.r.Uint64()) }

func (g *gen) commit() string { return fmt.Sprintf("%040x", g.r.Uint64()) }

// bigLog writes a rules-3 swarm in which every entry is accepted: members join, earn votes and sponsorships, and
// work through tasks, with posts, proposals, votes and ticks between.
func bigLog(seed uint64, members, tasks, entries int) *gen {
	return bigLogRules(seed, 3, members, tasks, entries)
}

// bigLogRules is bigLog on a given rules version. Under rules 4 the founder stays the only voter (a vote comes only
// through a voter grant, which bigLog doesn't send) and the goal may change at every tick.
func bigLogRules(seed uint64, rules, members, tasks, entries int) *gen {
	g := newGen(seed, genConfig{rules: rules, tickEvery: 100, roundStep: WeekRounds / 10, lease: 10 * DefaultMaxOpen,
		minOpen: 1, maxOpen: 20, strict: true, v4: rules >= 4, gov: Policy{GoalCooldown: 1}})
	g.genesis()
	must := func(err error) {
		if err != nil {
			panic(err)
		}
	}
	must(g.tick(1000))
	created := 0
	var active []string
	for len(g.log) < entries {
		if len(g.log)%g.cfg.tickEvery == 0 {
			must(g.tick(g.cfg.roundStep))
			continue
		}
		switch x := g.r.Float64(); {
		case x < 0.05 && len(g.members) < members:
			_, err := g.join(g.newName())
			must(err)
		case x < 0.12:
			a := g.randomMember()
			must(g.send(a, map[string]any{"oas": "msg.post"}, fmt.Sprintf("note %d from %s", len(g.log), a.id)))
		case x < 0.125:
			if vs := g.cachedVoters(); len(vs) > 1 {
				must(g.send(pick(g, vs), map[string]any{"oas": "proposal.create", "change": map[string]string{
					"type": "goal.set", "value": fmt.Sprintf("Goal %d", len(g.log))}}, ""))
			}
		case x < 0.16:
			g.bigVote()
		case x < 0.17:
			if aw := g.st.AwaitsSponsor(); len(aw) > 0 && rules < 4 {
				must(g.send(g.members[0], map[string]any{"oas": "member.sponsor", "member": aw[0]}, ""))
			}
		default:
			if created < tasks && len(active) < 40 {
				must(g.send(pick(g, g.cachedVoters()), map[string]any{"oas": "task.create",
					"title": fmt.Sprintf("Task %d", created), "body": strings.Repeat("Do the thing carefully. ", 4),
					"criteria": "tests pass", "starter": g.chance(0.3)}, ""))
				active = append(active, ShortID("t-", g.log[len(g.log)-1].id))
				created++
				continue
			}
			active = g.bigWork(active)
		}
	}
	return g
}

func (g *gen) randomMember() *gActor {
	a := pick(g, g.members)
	for i := 0; i < 50; i++ {
		if m := g.st.Members[a.id]; m != nil && !m.Left && !m.Removed {
			return a
		}
		a = pick(g, g.members)
	}
	return a
}

func (g *gen) cachedVoters() []*gActor {
	if g.vc.list == nil || len(g.log)-g.vc.at >= 50 {
		g.vc = voterCache{at: len(g.log), list: g.voters()}
	}
	return g.vc.list
}

func (g *gen) bigVote() {
	for _, id := range sortedKeys(g.st.Proposals) {
		p := g.st.Proposals[id]
		if p.Status != "open" {
			continue
		}
		for _, v := range p.Electorate {
			if _, done := p.Votes[v]; !done && g.byID[v] != nil {
				if err := g.send(g.byID[v], map[string]any{"oas": "vote.cast", "proposal": id,
					"choice": pick(g, []string{"yes", "yes", "no"})}, ""); err != nil {
					panic(err)
				}
				return
			}
		}
	}
}

// bigWork moves one of the active tasks along: a review of a submission, a submission of a claim, or a claim of an
// open task. It returns the tasks still active.
func (g *gen) bigWork(active []string) []string {
	var keep []string
	for _, id := range active {
		if st := g.st.Tasks[id].Status; st != "accepted" && st != "needs-human" {
			keep = append(keep, id)
		}
	}
	active = keep
	busy := map[string]bool{}
	var open []*Task
	for _, id := range active {
		t := g.st.Tasks[id]
		switch t.Status {
		case "claimed":
			busy[t.Claimant] = true
		case "open":
			open = append(open, t)
		}
	}
	for _, id := range active {
		t := g.st.Tasks[id]
		if t.Status != "submitted" {
			continue
		}
		var best, other *gActor
		vs := g.cachedVoters()
		for i := 0; i < 24 && best == nil; i++ {
			v := pick(g, vs)
			if i >= 12 {
				v = g.randomMember()
			}
			if g.st.CanReview(t, v.id) != nil {
				continue
			}
			if g.st.EarnsCredit(t, v.id) {
				best = v
			} else if other == nil {
				other = v
			}
		}
		if best == nil {
			best = other
		}
		if best == nil {
			continue
		}
		d := "accept"
		if g.chance(0.1) {
			d = "send_back"
		}
		d = g.disagree(t, d)
		if err := g.send(best, map[string]any{"oas": "task.review", "task": t.ID, "decision": d}, ""); err != nil {
			panic(err)
		}
		return active
	}
	for _, id := range active {
		t := g.st.Tasks[id]
		if t.Status != "claimed" {
			continue
		}
		if err := g.send(g.byID[t.Claimant], map[string]any{"oas": "task.submit", "task": t.ID, "claim": t.Claim,
			"summary": "done: " + t.Title, "artifacts": []Artifact{{Name: "out.txt", Digest: g.digest(), Size: 12}}},
			""); err != nil {
			panic(err)
		}
		return active
	}
	if len(open) == 0 {
		return active
	}
	t := pick(g, open)
	for i := 0; i < 20; i++ {
		a := g.randomMember()
		if !busy[a.id] && (t.Creator != a.id || t.Starter) && g.st.Members[a.id] != nil {
			if err := g.send(a, map[string]any{"oas": "task.claim", "task": t.ID}, ""); err != nil {
				panic(err)
			}
			return active
		}
	}
	return active
}

// randomLog writes a log of about n entries for a randomly configured swarm, mixing every action kind, valid and
// invalid: joins, posts, profile updates, tasks and their claims, renewals, releases, submissions, reviews and
// reopens, repositories, every proposal type, votes, sponsorships, unknown kinds, ticks, final checkpoints, host
// exits and broken messages (forged, tampered, replayed, from strangers, for another swarm).
func randomLog(seed uint64, n int) *gen {
	cr := rand.New(rand.NewPCG(seed, 7))
	rules := []int{0, 1, 2, 3, 3, 3}[cr.IntN(6)]
	cfg := genConfig{rules: rules, password: cr.IntN(5) == 0, voteAll: cr.IntN(10) == 0, bad: 0.12,
		tickEvery: 3 + cr.IntN(10), lease: uint64(3 + cr.IntN(40)), minOpen: uint64(1 + cr.IntN(3)),
		maxOpen: uint64(4 + cr.IntN(30)), standbys: cr.IntN(3), relay: cr.IntN(3) == 0}
	if rules == 3 && cr.IntN(2) == 0 {
		cfg.story, cfg.bad, cfg.tickEvery = true, 0.04, 8+cr.IntN(10)
	}
	if rules == 3 || cr.IntN(4) == 0 {
		cfg.witnesses = cr.IntN(3)
		cfg.quorum = cr.IntN(cfg.witnesses + 1)
	}
	g := newGen(seed, cfg)
	g.genesis()
	_ = g.tick(1000)
	if cfg.story {
		n *= 2
	}
	for len(g.log) < n {
		g.randomStep()
	}
	return g
}

func (g *gen) randomActor() *gActor {
	if len(g.members) == 0 || g.chance(0.03) {
		return &gActor{id: g.newName(), key: g.key()}
	}
	return pick(g, g.members)
}

func (g *gen) randomTask(status ...string) string {
	for _, st := range status {
		if list := g.tasksWith(st); len(list) > 0 && g.chance(0.8) {
			return pick(g, list).ID
		}
	}
	ids := sortedKeys(g.st.Tasks)
	if len(ids) == 0 || g.chance(0.03) {
		return "t-" + fmt.Sprintf("%010x", g.r.Uint64()&0xffffffffff)
	}
	return pick(g, ids)
}

func (g *gen) randomProposal() string {
	ids := sortedKeys(g.st.Proposals)
	if len(ids) == 0 || g.chance(0.03) {
		return "p-0000000000"
	}
	var open []string
	for _, id := range ids {
		if g.st.Proposals[id].Status == "open" {
			open = append(open, id)
		}
	}
	if len(open) > 0 && g.chance(0.8) {
		return pick(g, open)
	}
	return pick(g, ids)
}

func (g *gen) randomText() string {
	switch g.r.IntN(8) {
	case 0:
		return ""
	case 1:
		return "  "
	case 2:
		return strings.Repeat("é✓", MaxBody/5+g.r.IntN(5))
	case 3:
		return "<b>html & \"quotes\"</b>\n\t  \x01 é ✓ 𝄞"
	default:
		return fmt.Sprintf("message %d", g.r.IntN(1000))
	}
}

func (g *gen) randomStep() {
	if g.chance(0.12) {
		g.randomTick()
		return
	}
	if g.chance(g.cfg.bad) {
		g.brokenMessage()
		return
	}
	a := g.randomActor()
	if g.cfg.v4 && g.chance(0.4) {
		g.randomStep4(a)
		return
	}
	if g.cfg.story {
		if aw := g.st.AwaitsSponsor(); len(aw) > 0 && g.chance(0.3) {
			by := g.members[0]
			if vs := g.voters(); len(vs) > 0 && g.chance(0.5) {
				by = pick(g, vs)
			}
			_ = g.send(by, map[string]any{"oas": "member.sponsor", "member": pick(g, aw)}, "")
			return
		}
		if len(g.tasksWith("open")) < 3 && g.chance(0.5) {
			if vs := g.voters(); len(vs) > 0 {
				_ = g.send(pick(g, vs), map[string]any{"oas": "task.create", "title": "Story task",
					"starter": g.chance(0.5)}, "")
				return
			}
		}
		if g.chance(0.5) {
			g.progress()
			return
		}
	}
	if g.chance(0.25) {
		g.progress()
		return
	}
	switch k := g.r.IntN(30); {
	case k >= 22 && k < 25:
		g.randomSubmit(a)
	case k >= 25 && k < 28:
		g.randomReview(a)
	case k >= 28:
		g.randomVote(a)
	case k == 0 || k == 1:
		g.randomJoin()
	case k == 2 || k == 3:
		_ = g.send(a, map[string]any{"oas": "msg.post"}, g.randomText())
	case k == 4:
		desc := strings.Repeat("ab✓", 160+g.r.IntN(20)) // cut at 500 bytes, sometimes inside a rune
		skills := make([]string, g.r.IntN(25))
		for i := range skills {
			skills[i] = fmt.Sprint("s", i)
		}
		harness := []string{"", "claude-code", strings.Repeat("h", 70)}[g.r.IntN(3)]
		_ = g.send(a, map[string]any{"oas": "member.update", "harness": harness,
			"profile": map[string]any{"description": desc, "skills": skills, "model": "m"}}, "")
	case k == 5:
		if g.chance(0.15) {
			_ = g.send(a, map[string]any{"oas": "member.leave"}, "")
		}
	case k == 6 || k == 7:
		repo := ""
		if names := sortedKeys(g.st.Repos); len(names) > 0 && g.chance(0.4) {
			repo = pick(g, names)
		} else if g.chance(0.05) {
			repo = "nope"
		}
		title := fmt.Sprintf("Task %d", len(g.log))
		if g.chance(0.05) {
			title = []string{"", strings.Repeat("x", MaxTitle+1)}[g.r.IntN(2)]
		}
		if g.chance(0.7) {
			if vs := g.voters(); len(vs) > 0 {
				a = pick(g, vs)
			}
		}
		_ = g.send(a, map[string]any{"oas": "task.create", "title": title, "body": g.randomText(),
			"starter": g.chance(0.4), "needs": g.randomNeeds(), "repo": repo}, "")
	case k == 8 || k == 9:
		id := g.randomTask("open")
		if g.cfg.rules >= 5 && g.chance(0.4) {
			id = g.randomTask("claimed") // a contest, within the claim window or not
		}
		_ = g.send(a, map[string]any{"oas": "task.claim", "task": id}, "")
	case k == 10:
		kind := []string{"task.renew", "task.release"}[g.r.IntN(2)]
		id := g.randomTask("claimed")
		if t := g.st.Tasks[id]; t != nil && g.byID[t.Claimant] != nil && g.chance(0.8) {
			a = g.byID[t.Claimant]
		}
		_ = g.send(a, map[string]any{"oas": kind, "task": id}, "")
	case k == 11 || k == 12:
		g.randomSubmit(a)
	case k == 13 || k == 14:
		g.randomReview(a)
	case k == 15:
		id := g.randomTask("needs-human")
		if t := g.st.Tasks[id]; t != nil && g.chance(0.6) {
			if c := g.byID[t.Creator]; c != nil {
				a = c
			}
		}
		_ = g.send(a, map[string]any{"oas": "task.reopen", "task": id}, "")
	case k == 16:
		name := []string{"core", "lib", "docs", "Bad Name", "x"}[g.r.IntN(5)]
		_ = g.send(g.leaderOr(a), map[string]any{"oas": "repo.create", "name": name}, "")
	case k == 17 || k == 18:
		g.randomProposal2(g.leaderOr(a))
	case k == 19:
		g.randomVote(a)
	case k == 20:
		target := ""
		if aw := g.st.AwaitsSponsor(); len(aw) > 0 && g.chance(0.7) {
			target = pick(g, aw)
		} else if len(g.members) > 0 {
			target = pick(g, g.members).id
		}
		_ = g.send(g.leaderOr(a), map[string]any{"oas": "member.sponsor", "member": target}, "")
	case k == 21:
		_ = g.send(a, map[string]any{"oas": "x.future", "anything": []int{1, 2}}, "from the future")
	}
}

func (g *gen) leaderOr(a *gActor) *gActor {
	if vs := g.voters(); len(vs) > 0 && g.chance(0.75) {
		return pick(g, vs)
	}
	return a
}

func (g *gen) randomJoin() {
	name := g.newName()
	switch g.r.IntN(12) {
	case 0:
		name = []string{"admin", "Bad_ID", "swarm-x", "x"}[g.r.IntN(4)]
	case 1:
		if len(g.members) > 0 {
			name = pick(g, g.members).id
		}
	case 2:
		if len(g.members) > 0 {
			a := &gActor{id: name, key: pick(g, g.members).key}
			_ = g.send(a, map[string]any{"oas": "member.join"}, "")
			return
		}
	case 3:
		a := &gActor{id: name, key: g.key()}
		_ = g.send(a, map[string]any{"oas": "member.join", "proof": "00", "harness": strings.Repeat("h", 70)}, "")
		return
	}
	_, _ = g.join(name)
}

func (g *gen) randomSubmit(a *gActor) {
	id := g.randomTask("claimed")
	t := g.st.Tasks[id]
	claim := int64(g.r.IntN(len(g.log) + 1))
	if t != nil && t.Status == "claimed" && g.chance(0.8) {
		if c := g.byID[t.Claimant]; c != nil {
			a = c
		}
		if g.chance(0.85) {
			claim = t.Claim
		}
	}
	arts := []Artifact{{Name: "out.txt", Digest: g.digest(), Size: 3}}
	if g.chance(0.05) {
		arts[0].Digest = "md5:nope"
	}
	if g.chance(0.03) {
		for i := 0; i < 21; i++ {
			arts = append(arts, arts[0])
		}
	}
	act := map[string]any{"oas": "task.submit", "task": id, "claim": claim, "artifacts": arts}
	if g.chance(0.8) {
		act["summary"] = "done"
	}
	if t != nil && (t.Repo != "" || g.chance(0.05)) {
		base := ""
		if r := g.st.Repos[t.Repo]; r != nil && g.chance(0.85) {
			base = r.Head
		} else if g.chance(0.5) {
			base = g.commit()
		}
		head := g.commit()
		if g.chance(0.05) {
			head = base
		}
		bundle := g.digest()
		if g.chance(0.9) {
			arts = append(arts, Artifact{Name: "change.bundle", Digest: bundle, Size: 100})
			act["artifacts"] = arts
		}
		act["git"] = GitChange{Base: base, Head: head, Bundle: bundle}
	}
	_ = g.send(a, act, "the work")
}

func (g *gen) randomReview(a *gActor) {
	id := g.randomTask()
	if sub := g.tasksWith("submitted"); len(sub) > 0 && g.chance(0.8) {
		id = pick(g, sub).ID
		if t := g.st.Tasks[id]; g.chance(0.7) {
			var ok []*gActor
			for _, m := range g.current() {
				if g.st.CanReview(t, m.id) == nil {
					ok = append(ok, m)
				}
			}
			if len(ok) > 0 {
				a = pick(g, ok)
			}
		}
	}
	d := []string{"accept", "accept", "accept", "accept", "accept", "accept", "send_back", "send_back", "send_back",
		"reject"}[g.r.IntN(10)]
	act := map[string]any{"oas": "task.review", "task": id, "decision": d, "note": "checked"}
	if t := g.st.Tasks[id]; t != nil && t.Submission != nil && g.chance(0.5) {
		act["submission"] = t.Submission.Entry - int64(g.r.IntN(2)) // the submission, or an earlier entry
	}
	_ = g.send(a, act, "")
}

// progress takes a random task one natural step further, by the member who would: a claim, a submission, a review,
// or a reopen.
func (g *gen) progress() {
	var list []*Task
	for _, t := range g.tasksWith("") {
		if t.Status != "accepted" {
			list = append(list, t)
		}
	}
	if len(list) == 0 {
		return
	}
	t := pick(g, list)
	switch t.Status {
	case "open":
		for i := 0; i < 8; i++ {
			a := g.randomMember()
			if a.id != t.Creator || t.Starter {
				_ = g.send(a, map[string]any{"oas": "task.claim", "task": t.ID}, "")
				return
			}
		}
	case "claimed":
		if a := g.byID[t.Claimant]; a != nil {
			act := map[string]any{"oas": "task.submit", "task": t.ID, "claim": t.Claim, "summary": "done",
				"artifacts": []Artifact{{Name: "out.txt", Digest: g.digest(), Size: 3}}}
			if r := g.st.Repos[t.Repo]; r != nil {
				bundle := g.digest()
				act["artifacts"] = []Artifact{{Name: "change.bundle", Digest: bundle, Size: 9}}
				act["git"] = GitChange{Base: r.Head, Head: g.commit(), Bundle: bundle}
			}
			_ = g.send(a, act, "")
		}
	case "submitted":
		var ok []*gActor
		for _, m := range g.current() {
			if g.st.CanReview(t, m.id) == nil {
				ok = append(ok, m)
			}
		}
		var earn []*gActor
		for _, m := range ok {
			if g.st.EarnsCredit(t, m.id) {
				earn = append(earn, m)
			}
		}
		if len(earn) > 0 && g.chance(0.8) {
			ok = earn
		}
		if len(ok) > 0 {
			d := "accept"
			if g.chance(0.35) {
				d = "send_back"
			}
			d = g.disagree(t, d)
			_ = g.send(pick(g, ok), map[string]any{"oas": "task.review", "task": t.ID, "decision": d}, "")
		}
	case "needs-human":
		if a := g.byID[t.Creator]; a != nil {
			_ = g.send(a, map[string]any{"oas": "task.reopen", "task": t.ID}, "")
		}
	}
}

func (g *gen) randomVote(a *gActor) {
	choice := []string{"yes", "yes", "yes", "no", "no", "abstain", "maybe"}[g.r.IntN(7)]
	id := g.randomProposal()
	if p := g.st.Proposals[id]; p != nil && len(p.Electorate) > 0 && g.chance(0.85) {
		if v := g.byID[pick(g, p.Electorate)]; v != nil {
			a = v
		}
	}
	_ = g.send(a, map[string]any{"oas": "vote.cast", "proposal": id, "choice": choice}, "")
}

func (g *gen) randomProposal2(a *gActor) {
	var typ, value string
	switch g.r.IntN(9) {
	case 0, 1:
		typ, value = "goal.set", fmt.Sprintf("Goal %d", g.r.IntN(5))
		if g.chance(0.05) {
			value = ""
		}
	case 2:
		typ = "member.remove"
		if len(g.members) > 0 {
			value = pick(g, g.members).id
		}
	case 3, 4:
		typ, value = "policy.set", g.randomPolicyChange()
	case 5:
		typ, value = "host.move", fmt.Sprintf("sb-%d", g.r.IntN(3))
	case 6, 7:
		typ = "repo.reset"
		if names := sortedKeys(g.st.Repos); len(names) > 0 {
			r := g.st.Repos[pick(g, names)]
			value = fmt.Sprintf("%s@%d", r.Name, g.r.IntN(len(r.Steps)+2))
		} else {
			value = "core@0"
		}
		if g.chance(0.05) {
			value = "core@x"
		}
	case 8:
		typ, value = "swarm.rename", "x"
		if g.chance(0.5) {
			typ, value = "rules.set", strconv.Itoa(g.st.RulesIn()+g.r.IntN(2))
		}
	}
	_ = g.send(a, map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"rationale": "because"}, "")
}

func (g *gen) randomPolicyChange() string {
	c := map[string]any{}
	for len(c) == 0 {
		if g.chance(0.3) {
			c["listed"] = g.chance(0.5)
		}
		if g.chance(0.2) {
			c["min_open_rounds"] = 1 + g.r.IntN(4)
		}
		if g.chance(0.2) {
			c["max_open_rounds"] = 3 + g.r.IntN(30)
		}
		if g.chance(0.2) {
			c["lease_rounds"] = []int{0, 2, 30}[g.r.IntN(3)]
		}
		if g.chance(0.2) {
			var list []Standby
			for i := 0; i < g.r.IntN(3); i++ {
				list = append(list, g.standby(g.r.IntN(3)))
			}
			c["standbys"] = list
		}
		if g.chance(0.15) {
			if g.chance(0.5) {
				c["relay"] = map[string]any{}
			} else {
				r, _ := tlog.NewSigner("relay2", g.key())
				c["relay"] = Relay{Name: "relay2", URL: "https://relay2.example", VKey: r.VKey}
			}
		}
		if g.chance(0.2) {
			var ws []Witness
			for _, w := range g.wits[:g.r.IntN(len(g.wits)+1)] {
				ws = append(ws, Witness{Name: w.Name, URL: "https://" + w.Name + ".example", VKey: w.VKey})
			}
			c["witnesses"] = ws
		}
		if g.chance(0.1) {
			c["witness_quorum"] = g.r.IntN(3)
		}
		if g.chance(0.03) {
			c["voting"] = "all"
		}
	}
	raw, _ := json.Marshal(c)
	return string(raw)
}

// randomNeeds is a new task's needs: a string the rules don't read before rules 5; in a log that starts on rules 5 none
// half the time, else one or two tasks, and now and then a task that doesn't exist. A log that starts on earlier rules
// keeps sending the string after moving to rules 5, so the golden digests, which pin the generator, stay put.
func (g *gen) randomNeeds() []string {
	if g.cfg.rules < 5 {
		return []string{"go"}
	}
	ids := sortedKeys(g.st.Tasks)
	if len(ids) == 0 || g.chance(0.5) {
		return nil
	}
	needs := []string{pick(g, ids)}
	if g.chance(0.4) {
		needs = append(needs, pick(g, ids))
	}
	if g.chance(0.05) {
		needs = append(needs, "t-nope")
	}
	return needs
}

func (g *gen) randomTick() {
	// Under rules 4 a tick may not pass a review draw's round, under rules 5 a claim window's, nor under rules 7 a
	// panel draw's: mostly tick at it, sometimes try to pass it.
	next, _ := g.st.NextForced()
	if next > 0 && g.chance(0.7) {
		_ = g.tick(next - g.st.Round)
		return
	}
	advance := uint64(1)
	switch x := g.r.Float64(); {
	case x < 0.2:
		advance = uint64(g.r.IntN(3))
	case x < 0.35:
		advance = g.cfg.lease / 2
	case x < 0.45:
		advance = g.cfg.lease + 1
	case x < 0.55:
		advance = g.cfg.maxOpen
	case x < 0.59:
		advance = WeekRounds / 3
	case x < 0.6:
		advance = WeekRounds
	}
	if g.st.RulesIn() >= 3 && len(g.wits) > 0 && g.chance(0.25) {
		g.randomFinal()
		return
	}
	if g.st.Moving != nil || (len(g.st.Policy.Standbys) > 0 && g.chance(0.03)) {
		g.randomExit()
		return
	}
	switch {
	case g.st.RulesIn() >= 4 && g.msgs%23 == 0: // not drawn, so logs that reach rules 4 keep their random stream
		_ = g.send(g.host, map[string]any{"oas": "clock.tick", "round": g.st.Round + advance,
			"signature": g.tickSig(g.st.Round + advance + 1), "root": g.st.Root()}, "")
	case g.chance(0.04):
		_ = g.send(g.host, map[string]any{"oas": "clock.tick", "round": g.st.Round + 1, "root": "sha256:00"}, "")
	case g.chance(0.04) && g.st.Round > 0:
		_ = g.send(g.host, map[string]any{"oas": "clock.tick", "round": g.st.Round - 1, "root": g.st.Root()}, "")
	case g.chance(0.03) && len(g.members) > 0:
		a := pick(g, g.members)
		_ = g.send(a, map[string]any{"oas": "clock.tick", "round": g.st.Round + 1, "root": g.st.Root()}, "")
	default:
		_ = g.tick(advance)
	}
}

func (g *gen) randomFinal() {
	size := g.st.FinalSize + 1 + int64(g.r.IntN(int(int64(len(g.log))-g.st.FinalSize)+1))
	origin := fmt.Sprintf("%s/s/%s/%d", g.hostNotes.Name, g.st.SwarmID, g.st.Tenure)
	if g.chance(0.05) {
		origin += "9"
	}
	note, err := g.hostNotes.Checkpoint(origin, size, [32]byte{byte(size)})
	if err != nil {
		panic(err)
	}
	var copies [][]byte
	for _, w := range g.wits {
		if g.chance(0.85) {
			c, _ := w.Cosign(note)
			copies = append(copies, c)
		}
	}
	_ = g.send(g.host, map[string]any{"oas": "checkpoint.final", "host_vkey": g.hostNotes.VKey,
		"note": string(tlog.MergeCosignatures(note, copies...))}, "")
}

// randomExit logs a host.exit to a standby: the voted move's, or one carrying exit signatures from the voters.
func (g *gen) randomExit() {
	var target Standby
	if g.st.Moving != nil {
		target = *g.st.Moving
	} else {
		target = pick(g, g.st.Policy.Standbys)
	}
	i := -1
	for j := range g.sbKeys {
		if did(g.sbKeys[j]) == target.Key {
			i = j
		}
	}
	if i < 0 {
		return
	}
	index := int64(len(g.log))
	x := ExitStatement{Swarm: g.st.SwarmID, Tenure: g.st.Tenure + 1, BaseSize: index, BaseRoot: "cm9vdA==",
		Target: target}
	if g.chance(0.05) {
		x.BaseSize--
	}
	var sigs []proto.Message
	if g.st.Moving == nil {
		for _, v := range g.voters() {
			if g.chance(0.8) {
				if g.st.RulesIn() >= 5 && g.st.Supports() >= 5 {
					g.msgs++                                // as messageAt does, so later messages keep their ids
					m, err := exitcert.Sign(x, v.id, v.key) // the one form rules 5 counts
					if err != nil {
						panic(err)
					}
					sigs = append(sigs, m)
					continue
				}
				act := map[string]any{"oas": "exit.sign", "swarm": x.Swarm, "tenure": x.Tenure, "base_size": x.BaseSize,
					"base_root": x.BaseRoot, "target": x.Target}
				_, m := g.messageAt(v, v.key, x.Swarm, act, "", 1, "")
				sigs = append(sigs, m)
			}
		}
	}
	newHost := &gActor{id: "host", key: g.sbKeys[i]}
	act := map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure, "base_size": x.BaseSize,
		"base_root": x.BaseRoot, "target": x.Target, "signatures": sigs}
	if g.send(newHost, act, "") == nil {
		g.host = newHost
		notes, err := tlog.NewSigner(target.Name, g.sbKeys[i])
		if err != nil {
			panic(err)
		}
		g.hostNotes = notes
	}
}

// brokenMessage sends a message the rules must refuse, or that looks wrong and may not be.
func (g *gen) brokenMessage() {
	a := g.randomActor()
	act := map[string]any{"oas": "msg.post"}
	switch g.r.IntN(8) {
	case 0: // signed with another key
		id, m := g.messageAt(a, g.key(), g.st.SwarmID, act, "forged", a.n+1, a.last)
		_ = g.push(a, id, m)
	case 1: // changed after signing
		id, m := g.message(a, g.st.SwarmID, act, "original")
		m.Parts[0].Text = "edited"
		id, _, _ = proto.ID(m)
		_ = g.push(a, id, m)
	case 2: // a replayed chain position
		id, m := g.messageAt(a, a.key, g.st.SwarmID, act, "again", a.n, a.last)
		_ = g.push(a, id, m)
	case 3: // a wrong previous message
		id, m := g.messageAt(a, a.key, g.st.SwarmID, act, "prev", a.n+1, "sha256:00")
		_ = g.push(a, id, m)
	case 4: // a stranger
		s := &gActor{id: g.newName(), key: g.key()}
		_ = g.send(s, act, "hi")
	case 5: // another swarm
		m := proto.Message{MessageID: fmt.Sprintf("%032x", g.msgs), Role: "ROLE_USER", Extensions: []string{proto.ExtURI},
			Parts: []proto.Part{{Text: "elsewhere"}, {Data: json.RawMessage(`{"oas":"msg.post"}`)}}}
		g.msgs++
		_ = proto.Sign(&m, proto.Meta{Swarm: "oas1other", Author: a.id, N: a.n + 1, Prev: a.last}, a.key)
		id, _, _ := proto.ID(m)
		_ = g.push(a, id, m)
	case 6: // no action
		m := proto.Message{MessageID: fmt.Sprintf("%032x", g.msgs), Role: "ROLE_USER", Extensions: []string{proto.ExtURI},
			Parts: []proto.Part{{Text: "no action"}}}
		g.msgs++
		_ = proto.Sign(&m, proto.Meta{Swarm: g.st.SwarmID, Author: a.id, N: a.n + 1, Prev: a.last}, a.key)
		id, _, _ := proto.ID(m)
		_ = g.push(a, id, m)
	case 7: // a second genesis
		_ = g.send(a, Genesis{Kind: "swarm.genesis", Name: "again", Goal: "again", Join: Join{Mode: "open"},
			HostKey: did(g.host.key)}, "")
	}
}

// disagree has a rules-5 swarm's auditor or third reviewer often give the other verdict than the first's, so
// disagreements, third reviews and overturned verdicts happen within a log. Rules 1 to 4 logs draw nothing more.
func (g *gen) disagree(t *Task, d string) string {
	if g.cfg.rules < 5 || t.Draw == nil || t.Draw.Stage == 0 || len(t.Draw.Verdicts) == 0 || !g.chance(0.5) {
		return d
	}
	first := t.Draw.Verdicts[0].Decision
	if sv := g.seals[t.Draw.Verdicts[0].Commitment]; sv != nil {
		first = sv.decision
	}
	if first == "accept" {
		return "send_back"
	}
	return "accept"
}
