package relay

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// world is a rules-4 swarm made by hand, as its log and state map would hold it: a host key, a witness, members by id
// and the policy, and a log the test appends ticks to. It has no state machine: the relay must check proofs with the
// log's signatures and the map's hashes alone.
type world struct {
	t       *testing.T
	name    string // the host's note name, "test-host" when empty
	swarm   string
	genesis proto.Message
	host    ed25519.PrivateKey
	hostN   uint64
	witness *tlog.Cosigner
	tree    tlog.Tree
	leaves  [][]byte // the log's entries, so a fork can rebuild its own tree
	tenure  int
	base    int64  // where the tenure began, once the swarm changed host: its host.exit's index
	claims  string // the host key the ticks' state names, if not the key that signs them
	// moving is the standby a passed move hands the swarm to, in the state the checkpoints name; plain makes them
	// name no state, as a host on an older release signs them.
	moving *standby
	// handoff is the state's handoff leaf: a rules-5 committee's epoch.end froze the log for moving.
	handoff map[string]any
	plain   bool
	// certified makes the state hold the rules-5 electorate leaf: every member but those dormant names, each its own
	// principal with one agent.
	certified bool
	dormant   map[string]bool
	keys      map[string]ed25519.PrivateKey
	members   map[string]map[string]any
	policy    map[string]any
}

func newWorld(t *testing.T, relayVKey string) *world { return newWorldOn(t, relayVKey, 4, true) }

// newWorldOn is newWorld with its genesis on the given rules, and with no witness unless witnessed.
func newWorldOn(t *testing.T, relayVKey string, rules int, witnessed bool) *world {
	w := &world{t: t, host: proto.NewKey(), keys: map[string]ed25519.PrivateKey{}, members: map[string]map[string]any{}}
	w.policy = map[string]any{"listed": true, "voting": "earned",
		"relay": map[string]string{"name": "relay", "url": "https://relay.example", "vkey": relayVKey}}
	if witnessed {
		var err error
		if w.witness, err = tlog.NewCosigner("witness.example/w1", proto.NewKey()); err != nil {
			t.Fatal(err)
		}
		w.policy["witnesses"] = []map[string]string{{"name": "witness.example/w1", "url": "https://w.example",
			"vkey": w.witness.VKey}}
	}
	founder := proto.NewKey()
	g, _ := proto.NewMessage("", map[string]any{"oas": "swarm.genesis", "name": "proofs", "goal": "test", "rules": rules,
		"join": map[string]string{"mode": "open"}, "host_key": proto.DIDKey(w.host.Public().(ed25519.PublicKey)),
		"policy": w.policy}, "")
	if err := proto.Sign(&g, proto.Meta{Author: "founder", N: 1}, founder); err != nil {
		t.Fatal(err)
	}
	id, canonical, _ := proto.ID(g)
	w.swarm, w.genesis = proto.SwarmIDFromGenesis(id), g
	w.add(canonical)
	w.keys["founder"] = founder
	for _, id := range []string{"founder", "alice", "bob"} {
		w.join(id)
	}
	return w
}

func (w *world) join(id string) {
	if w.keys[id] == nil {
		w.keys[id] = proto.NewKey()
	}
	w.members[id] = map[string]any{"id": id, "key": proto.DIDKey(w.keys[id].Public().(ed25519.PublicKey)),
		"principal": "anon:" + id, "roles": []string{}}
}

// add appends an entry's canonical bytes to the log.
func (w *world) add(canonical []byte) {
	w.leaves = append(w.leaves, canonical)
	w.tree.Add(tlog.LeafFor(canonical))
}

func (w *world) hostKey() string { return proto.DIDKey(w.host.Public().(ed25519.PublicKey)) }

// state is the world's state map: its members, policy, host key and the standby it is moving to.
func (w *world) state() *smt.Tree {
	var m smt.Tree
	for id, v := range w.members {
		b, _ := proto.Canonical(v)
		m.Set("members/"+id, b)
	}
	pol, _ := proto.Canonical(w.policy)
	m.Set("policy", pol)
	claimed := w.claims
	if claimed == "" {
		claimed = w.hostKey()
	}
	hk, _ := proto.Canonical(claimed)
	m.Set("host_key", hk)
	if w.moving != nil {
		mv, _ := proto.Canonical(w.moving)
		m.Set("moving", mv)
	}
	if w.handoff != nil {
		h, _ := proto.Canonical(w.handoff)
		m.Set("handoff", h)
	}
	if w.certified {
		_, sum := w.electorate()
		m.Set(exitcert.SummaryKey, exitcert.SummaryValue(sum))
	}
	return &m
}

// electorate is the world's rules-5 exit electorate: its map of principals and the summary leaf.
func (w *world) electorate() (*smt.Tree, exitcert.Summary) {
	var inner smt.Tree
	for id, v := range w.members {
		if !w.dormant[id] {
			inner.Set(v["principal"].(string), exitcert.LeafValue([]exitcert.Agent{{ID: id, Key: v["key"].(string)}}))
		}
	}
	return &inner, exitcert.Summary{Active: inner.Len(), Count: inner.Len(), Root: smt.FormatRoot(inner.Root())}
}

// prove is a leaf of the world's state map with its proof.
func (w *world) prove(key string) *Leaf {
	v, found, p := w.state().Prove(key)
	return &Leaf{Key: key, Found: found, Value: v, Proof: p}
}

// checkpoint is the host's checkpoint of the whole log, under its tenure's origin, naming the world's state and
// cosigned by the witness.
func (w *world) checkpoint() string {
	w.t.Helper()
	size := w.tree.Size()
	root, _ := w.tree.Root(size)
	name := w.name
	if name == "" {
		name = "test-host"
	}
	var ext []string
	if !w.plain {
		ext = []string{tlog.StateLine(smt.FormatRoot(w.state().Root()))}
	}
	signer, _ := tlog.NewSigner(name, w.host)
	cp, _ := signer.CheckpointWith(fmt.Sprintf("%s/s/%s/%d", name, w.swarm, w.tenure), size, root, ext)
	if w.witness != nil {
		var err error
		if cp, err = w.witness.Cosign(cp); err != nil {
			w.t.Fatal(err)
		}
	}
	return string(cp)
}

// tick appends a clock.tick at round whose root is the map of the current members, policy and host key, and returns a
// proof for author against it, under a checkpoint the host signs and the witness cosigns. After a change of host the
// proof shows the checkpoint extends the tenure's base, and carries the host_key leaf, as a bridge's does.
func (w *world) tick(round uint64, author string) *Proof {
	w.t.Helper()
	m := w.state()
	w.hostN++
	tm, _ := proto.NewMessage(w.swarm, map[string]any{"oas": "clock.tick", "round": round, "signature": "00",
		"root": smt.FormatRoot(m.Root())}, "")
	if err := proto.Sign(&tm, proto.Meta{Swarm: w.swarm, Author: "host", N: w.hostN}, w.host); err != nil {
		w.t.Fatal(err)
	}
	_, canonical, _ := proto.ID(tm)
	index := w.tree.Size()
	w.add(canonical)
	size := w.tree.Size()
	cp := w.checkpoint()
	incl, err := w.tree.InclusionProof(size, index)
	if err != nil {
		w.t.Fatal(err)
	}
	leaf := func(key string) Leaf {
		v, found, p := m.Prove(key)
		return Leaf{Key: key, Found: found, Value: v, Proof: p}
	}
	p := &Proof{Checkpoint: cp, Tick: TickProof{Index: index, Message: canonical, Inclusion: incl},
		Member: leaf("members/" + author), Policy: leaf("policy")}
	if w.tenure > 0 {
		cons, err := w.tree.ConsistencyProof(size, w.base)
		if err != nil {
			w.t.Fatal(err)
		}
		host := leaf("host_key")
		p.Base, p.Host = &BaseProof{Size: w.base, Consistency: cons}, &host
	}
	return p
}

func (w *world) msg(author string, key ed25519.PrivateKey, text string) proto.Message {
	m, _ := proto.NewMessage(w.swarm, map[string]any{"oas": "msg.post"}, text)
	if err := proto.Sign(&m, proto.Meta{Swarm: w.swarm, Author: author, N: 2}, key); err != nil {
		w.t.Fatal(err)
	}
	return m
}

func (w *world) post(r *Relay, author string, p *Proof) error {
	_, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.msg(author, w.keys[author], "hi"),
		Genesis: &w.genesis, Proof: p})
	return err
}

func clone(p *Proof) *Proof {
	raw, _ := json.Marshal(p)
	var out Proof
	json.Unmarshal(raw, &out)
	return &out
}

// A member's message is admitted with a proof, and then on the relay's cache of her key; the relay's verdict on each
// kind of bad proof names it.
func TestRelayAdmitsOnlyProvenMembers(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	w := newWorld(t, r.VKey())
	good := w.tick(1000, "alice")

	if err := w.post(r, "alice", nil); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("a rules-4 post without a proof: %v", err)
	}
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["alice"], "x"),
		Proof: good}); !errors.Is(err, ErrNeedGenesis) {
		t.Fatalf("a post for a swarm the relay doesn't know, without its genesis: %v", err)
	}
	other := newWorld(t, r.VKey())
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["alice"], "x"),
		Genesis: &other.genesis, Proof: good}); !errors.Is(err, ErrNeedGenesis) {
		t.Fatalf("another swarm's genesis: %v", err)
	}

	// Each field of the proof, changed, fails it.
	for name, tamper := range map[string]func(p *Proof){
		"checkpoint root": func(p *Proof) {
			lines := strings.SplitN(p.Checkpoint, "\n", 4)
			lines[2] = "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="
			p.Checkpoint = strings.Join(lines, "\n")
		},
		"checkpoint without the witness": func(p *Proof) {
			p.Checkpoint = p.Checkpoint[:strings.LastIndex(strings.TrimSuffix(p.Checkpoint, "\n"), "\n")+1]
		},
		"checkpoint origin": func(p *Proof) { p.Checkpoint = strings.Replace(p.Checkpoint, "/0\n", "/1\n", 1) },
		"tick index":        func(p *Proof) { p.Tick.Index-- },
		"tick message": func(p *Proof) {
			p.Tick.Message = json.RawMessage(strings.Replace(string(p.Tick.Message), `"round":1000`, `"round":9000`, 1))
		},
		"inclusion proof": func(p *Proof) { p.Tick.Inclusion[0][0] ^= 1 },
		"member value": func(p *Proof) {
			p.Member.Value = json.RawMessage(strings.Replace(string(p.Member.Value), `"id":"alice"`,
				`"id":"alice","removed":false`, 1))
			p.Member.Value = json.RawMessage(strings.Replace(string(p.Member.Value), `"principal":"anon:alice"`,
				`"principal":"anon:mallory"`, 1))
		},
		"member proof":  func(p *Proof) { p.Member.Proof.Siblings[0][0] ^= 1 },
		"member key":    func(p *Proof) { p.Member.Key = "members/bob" },
		"policy value":  func(p *Proof) { p.Policy.Value = json.RawMessage(`{"relay":{"vkey":"` + r.VKey() + `"}}`) },
		"policy proof":  func(p *Proof) { p.Policy.Proof.Siblings[0][0] ^= 1 },
		"policy absent": func(p *Proof) { p.Policy.Found, p.Policy.Value = false, nil },
	} {
		p := clone(good)
		tamper(p)
		if err := w.post(r, "alice", p); !errors.Is(err, ErrNeedProof) {
			t.Errorf("%s changed: %v", name, err)
		}
	}
	if err := w.post(r, "alice", other.tick(1000, "alice")); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "origin doesn't name this swarm") {
		t.Errorf("another swarm's proof: %v", err)
	}

	if err := w.post(r, "alice", good); err != nil {
		t.Fatalf("a member's proven post: %v", err)
	}
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["alice"],
		"cached")}); err != nil {
		t.Fatalf("the relay's cache of a proven key, and the genesis it keeps: %v", err)
	}

	// A stranger, with no leaf, or posting as alice with her proof, is a non-member.
	w.keys["mallory"] = proto.NewKey()
	if err := w.post(r, "mallory", w.tick(1001, "mallory")); !errors.Is(err, ErrForbidden) ||
		!strings.Contains(err.Error(), "isn't a member") {
		t.Fatalf("a stranger: %v", err)
	}
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: w.msg("alice", w.keys["mallory"], "x"),
		Proof: w.tick(1002, "alice")}); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "signed with") {
		t.Fatalf("a stranger with a member's proof: %v", err)
	}
	if err := w.post(r, "mallory", nil); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("a stranger without a proof: %v", err)
	}
}

// A removed member is refused once a tick shows it, and its older proof, and its cached key, stop counting once the
// relay has verified a tick more than MaxProofLag rounds newer. A member who left is refused the same way.
func TestRelayDropsARemovedMember(t *testing.T) {
	g := newRig(t, func(r *Relay) { r.MaxProofLag = 50 })
	r := g.open()
	w := newWorld(t, r.VKey())
	old := w.tick(1000, "alice")
	if err := w.post(r, "alice", old); err != nil {
		t.Fatal(err)
	}
	w.members["alice"]["removed"] = true
	w.members["bob"]["left"] = true
	if err := w.post(r, "alice", w.tick(1020, "alice")); !errors.Is(err, ErrForbidden) ||
		!strings.Contains(err.Error(), "removed") {
		t.Fatalf("a removed member's own proof: %v", err)
	}
	if err := w.post(r, "bob", w.tick(1021, "bob")); !errors.Is(err, ErrForbidden) || !strings.Contains(err.Error(), "left") {
		t.Fatalf("a member who left: %v", err)
	}
	if err := w.post(r, "alice", nil); err != nil {
		t.Fatalf("within the lag the relay still takes a cached key: %v", err)
	}
	if err := w.post(r, "founder", w.tick(1060, "founder")); err != nil {
		t.Fatal(err)
	}
	if err := w.post(r, "alice", nil); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("a cached key past the lag: %v", err)
	}
	if err := w.post(r, "alice", old); !errors.Is(err, ErrNeedProof) || !strings.Contains(err.Error(), "round 1010") {
		t.Fatalf("an old proof past the lag: %v", err)
	}
	// What the relay verified survives a restart.
	r = g.open()
	if err := w.post(r, "alice", old); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("an old proof after a restart: %v", err)
	}
	if err := w.post(r, "founder", nil); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("the member cache is memory only: %v", err)
	}
}

// A swarm whose policy doesn't name this relay is refused; so is a checkpoint short of the witness rule of the newest
// policy the relay verified.
func TestRelayFollowsThePolicy(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	w := newWorld(t, r.VKey())
	relay := w.policy["relay"]
	w.policy["relay"] = map[string]string{"name": "other", "url": "https://other.example", "vkey": "other+00000000+AQ"}
	if err := w.post(r, "alice", w.tick(1000, "alice")); !errors.Is(err, ErrForbidden) ||
		!strings.Contains(err.Error(), "doesn't name this relay") {
		t.Fatalf("a policy naming another relay: %v", err)
	}
	w.policy["relay"] = relay
	second, _ := tlog.NewCosigner("witness.example/w2", proto.NewKey())
	w.policy["witnesses"] = append(w.policy["witnesses"].([]map[string]string),
		map[string]string{"name": "witness.example/w2", "url": "https://w2.example", "vkey": second.VKey})
	if err := w.post(r, "alice", w.tick(1001, "alice")); err != nil {
		t.Fatal(err)
	}
	if err := w.post(r, "bob", w.tick(1002, "bob")); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "1 of the 2 witness cosignatures") {
		t.Fatalf("a checkpoint the newest policy's second witness didn't cosign: %v", err)
	}
	p := w.tick(1003, "bob")
	cp, _ := second.Cosign([]byte(p.Checkpoint))
	p.Checkpoint = string(cp)
	if err := w.post(r, "bob", p); err != nil {
		t.Fatalf("both witnesses: %v", err)
	}
}

// Swarms on rules 1 to 3 post without proofs, unless the relay requires them, when it refuses them saying why.
func TestRelayRequiresProofsWhenAsked(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	old := swarmID(7)
	g.post(r, old, g.msg(old, proto.NewKey(), "rules 1, no proof"))
	r.RequireProofs = true
	if _, err := submit(r, old, g.msg(old, proto.NewKey(), "now refused")); !errors.Is(err, ErrForbidden) ||
		!strings.Contains(err.Error(), "began on rules 1") {
		t.Fatalf("a rules-1 swarm on a relay requiring proofs: %v", err)
	}
	w := newWorld(t, r.VKey())
	if err := w.post(r, "alice", w.tick(1000, "alice")); err != nil {
		t.Fatalf("a rules-4 member on a relay requiring proofs: %v", err)
	}
}

// madeUp is a log the swarm's host makes up under a note name of its own, a fresh origin its witness cosigns as it
// would the first checkpoint of any log the host lists: the genesis, then the ticks of a map with its own member mallory
// and a policy whose witness no one runs.
func (w *world) madeUp() *world {
	f := &world{t: w.t, name: "elsewhere", swarm: w.swarm, genesis: w.genesis, host: w.host, witness: w.witness,
		keys: w.keys, members: map[string]map[string]any{}, policy: map[string]any{}}
	_, canonical, _ := proto.ID(w.genesis)
	f.add(canonical)
	for k, v := range w.policy {
		f.policy[k] = v
	}
	nobody, _ := tlog.NewCosigner("witness.example/nobody", proto.NewKey())
	f.policy["witnesses"] = []map[string]string{{"name": "witness.example/nobody", "url": "https://n.example",
		"vkey": nobody.VKey}}
	f.join("mallory")
	return f
}

// A swarm that began on rules 1 to 3 takes posts without proofs even after a proof verifies for it: the relay can't
// tell a swarm that moved onto rules 4 from one whose host made up a log saying so, which it alone signs where the
// genesis names no witness, and has witnessed under a fresh origin where it names one. Switched to proofs, the relay
// would refuse every member, none of whom has a proof to give, and a refused relay post raises nothing.
func TestRelayTakesOlderSwarmsPostsWithoutProofs(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	for _, witnessed := range []bool{false, true} {
		for _, rules := range []int{2, 3} {
			w := newWorldOn(t, r.VKey(), rules, witnessed)
			if err := w.post(r, "alice", nil); err != nil {
				t.Fatalf("rules %d: a post without a proof: %v", rules, err)
			}
			f := w.madeUp()
			if err := f.post(r, "mallory", f.tick(1<<40, "mallory")); err != nil {
				t.Fatalf("rules %d: the host's own post: %v", rules, err)
			}
			if err := w.post(r, "bob", nil); err != nil {
				t.Errorf("rules %d, witnessed %v: a member's post without a proof, after a proof from the host's "+
					"made-up log: %v", rules, witnessed, err)
			}
		}
	}
}

// The host can have a log it makes up witnessed under an origin of its own (madeUp), so the relay follows the one
// origin it first verified a proof under: such a log can't admit a member of its own, move the relay's newest tick past
// every member's proofs, or change the witnesses it holds.
func TestRelayFollowsOneOriginOfTheLog(t *testing.T) {
	g := newRig(t, func(*Relay) {})
	r := g.open()
	w := newWorld(t, r.VKey())
	if err := w.post(r, "alice", w.tick(1000, "alice")); err != nil {
		t.Fatal(err)
	}
	f := w.madeUp()
	if err := f.post(r, "mallory", f.tick(1<<40, "mallory")); !errors.Is(err, ErrNeedProof) ||
		!strings.Contains(err.Error(), "elsewhere/s/") {
		t.Errorf("a made-up member's proof from a log under another origin: %v", err)
	}
	if err := w.post(r, "bob", w.tick(1001, "bob")); err != nil {
		t.Fatalf("a member's proof after the host's made-up log: %v", err)
	}
	r = g.open()
	if err := f.post(r, "mallory", f.tick(1<<40+1, "mallory")); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("another origin after a restart: %v", err)
	}
}

// A standby the policy names announces a passed move with a host.move, proven by the policy leaf alone: the relay
// admits it from the standby's key and no other, and never admits the standby's other posts as a member's.
func TestRelayAdmitsAMoveFromANamedStandby(t *testing.T) {
	r := newRig(t, func(*Relay) {}).open()
	w := newWorld(t, r.VKey())
	sbKey := proto.NewKey()
	sbID := proto.DIDKey(sbKey.Public().(ed25519.PublicKey))
	w.policy["standbys"] = []map[string]string{{"name": "sb", "url": "https://sb.example", "key": sbID,
		"vkey": "sb+00000000+AQ=="}}
	p := w.tick(1000, sbID)
	post := func(key ed25519.PrivateKey, kind string) error {
		m, _ := proto.NewMessage(w.swarm, map[string]any{"oas": kind, "statement": map[string]any{"tenure": 1}}, "")
		if err := proto.Sign(&m, proto.Meta{Swarm: w.swarm, Author: proto.DIDKey(key.Public().(ed25519.PublicKey))},
			key); err != nil {
			t.Fatal(err)
		}
		_, err := r.Submit(context.Background(), w.swarm, Submission{Message: m, Genesis: &w.genesis, Proof: p})
		return err
	}
	if err := post(sbKey, "host.move"); err != nil {
		t.Fatalf("the named standby's host.move: %v", err)
	}
	if err := post(proto.NewKey(), "host.move"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("a host.move from a key the policy doesn't name: %v", err)
	}
	if err := post(sbKey, "msg.post"); !errors.Is(err, ErrForbidden) {
		t.Fatalf("the standby's msg.post, as if a member's: %v", err)
	}
	m, _ := proto.NewMessage(w.swarm, map[string]any{"oas": "msg.post"}, "again")
	proto.Sign(&m, proto.Meta{Swarm: w.swarm, Author: sbID}, sbKey)
	if _, err := r.Submit(context.Background(), w.swarm, Submission{Message: m}); !errors.Is(err, ErrNeedProof) {
		t.Fatalf("the standby's key admitted from the relay's cache: %v", err)
	}
}
