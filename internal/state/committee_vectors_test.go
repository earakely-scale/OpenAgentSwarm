package state

import (
	"bytes"
	"crypto/ed25519"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// The committee vectors drive a rules-5 host committee (rules5.go) through its rules and refusals: three standbys a, b and c
// lead in turn, epochs of 100 rounds, a genesis host that isn't one of them, and three voters besides the founder.

func committeeVectors() []vector {
	var vs []vector
	for _, f := range []func() []vector{committeePolicyVectors, termVectors, epochEndVectors, handoffVectors,
		skipVectors, committeeExitVectors, olderRulesCommitteeVectors} {
		vs = append(vs, f()...)
	}
	return vs
}

func TestCommitteeVectors(t *testing.T) {
	vs := committeeVectors()
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.name] {
			t.Fatalf("two vectors named %q", v.name)
		}
		seen[v.name] = true
	}
	for _, v := range vs {
		t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: profiles()[0]}) })
	}
	t.Logf("%d vectors", len(vs))
}

// cw is a rules-5 swarm with a committee.
type cw struct {
	*world
	sbs     []Standby
	members []*actor // members[i] holds sbs[i]'s key
	voters  []*actor
	log     []cwEntry // what put applied, in order from its index
}

type cwEntry struct {
	index int64
	id    string
	m     proto.Message
}

const testEpoch = 100

// committeeWorld starts a rules-5 swarm whose policy names three standbys as a committee of testEpoch-round epochs,
// with the founder and three members voting, its clock at round 10.
func committeeWorld(t *testing.T, mutate ...func(*Genesis)) *cw {
	t.Helper()
	c := &cw{}
	for _, name := range []string{"sb-a", "sb-b", "sb-c"} {
		key := proto.NewKey()
		c.members = append(c.members, &actor{id: name, key: key})
		c.sbs = append(c.sbs, keyedStandby(t, name, key))
	}
	host, founder := &actor{id: "host", key: proto.NewKey()}, &actor{id: "founder", key: proto.NewKey()}
	g := Genesis{Kind: "swarm.genesis", Name: "v5", Goal: "Rotate", Join: Join{Mode: "open"}, Rules: 5,
		HostKey: did(host.key), Policy: Policy{Listed: true, Voting: "all", Standbys: c.sbs,
			Committee: &Committee{EpochRounds: testEpoch, HandoffRounds: 10}}}
	for _, f := range mutate {
		f(&g)
	}
	c.world = &world{t: t, st: New(), host: host}
	id, m := founder.msg(t, "", g, "")
	if _, err := c.st.ApplyTx(0, id, m); err != nil {
		t.Fatal(err)
	}
	founder.n, founder.last, c.index = 1, id, 1
	mustOK(t, c.tick(10))
	c.voters = []*actor{founder}
	for _, name := range []string{"v1", "v2", "v3"} {
		c.voters = append(c.voters, join(t, c.world, name, ""))
	}
	return c
}

// keyedStandby is the standby a policy names for key: its vkey is that key's note key under its name.
func keyedStandby(t *testing.T, name string, key ed25519.PrivateKey) Standby {
	t.Helper()
	signer, err := tlog.NewSigner(name, key)
	if err != nil {
		t.Fatal(err)
	}
	return Standby{Name: name, URL: "https://" + name + ".example", Key: did(key), VKey: signer.VKey}
}

// put signs act with key under meta and applies it as the next entry, keeping the index only if the rules take it.
func (c *cw) put(key []byte, meta proto.Meta, act map[string]any) (string, error) {
	c.t.Helper()
	meta.Swarm = c.st.SwarmID
	m, err := proto.NewMessage(c.st.SwarmID, act, "")
	if err != nil {
		c.t.Fatal(err)
	}
	if err := proto.Sign(&m, meta, key); err != nil {
		c.t.Fatal(err)
	}
	id, _, _ := proto.ID(m)
	if _, err := c.st.ApplyTx(c.index, id, m); err != nil {
		return "", err
	}
	c.log = append(c.log, cwEntry{c.index, id, m})
	c.index++
	return id, nil
}

// hostEntry is an entry on the current host's chain, signed with key.
func (c *cw) hostEntry(key []byte, act map[string]any) error {
	_, err := c.put(key, proto.Meta{Author: "host", N: c.st.HostN + 1, Prev: c.st.HostLast}, act)
	return err
}

// hostKey is the private key of the swarm's current host.
func (c *cw) hostKey() []byte {
	for _, m := range c.members {
		if did(m.key) == c.st.HostKey {
			return m.key
		}
	}
	return c.host.key
}

func (c *cw) tickAt(round uint64) error {
	return c.hostEntry(c.hostKey(), map[string]any{"oas": "clock.tick", "round": round, "signature": testSig(round),
		"root": c.st.Root()})
}

func (c *cw) end(round uint64) error {
	return c.hostEntry(c.hostKey(), map[string]any{"oas": "epoch.end", "round": round, "signature": testSig(round)})
}

func (c *cw) stmt(i int, tenure int) ExitStatement {
	return ExitStatement{Swarm: c.st.SwarmID, Tenure: tenure, BaseSize: c.index, BaseRoot: "base", Target: c.sbs[i]}
}

// takeOver logs member i's host.exit for x, with the signatures of signers and extra fields.
func (c *cw) takeOver(i int, x ExitStatement, signers []*actor, extra map[string]any) error {
	var raw []json.RawMessage
	for _, a := range signers {
		m, err := exitcert.Sign(x, a.id, a.key) // the one form rules 5 counts
		if err != nil {
			c.t.Fatal(err)
		}
		b, _ := json.Marshal(m)
		raw = append(raw, b)
	}
	act := map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure, "base_size": x.BaseSize,
		"base_root": x.BaseRoot, "target": x.Target, "signatures": raw}
	for k, v := range extra {
		act[k] = v
	}
	_, err := c.put(c.members[i].key, proto.Meta{Author: c.sbs[i].Name, N: 1}, act)
	return err
}

func at(round uint64) map[string]any {
	return map[string]any{"round": round, "signature": testSig(round)}
}

// handTo ends the current term at round and has the member it names take over.
func (c *cw) handTo(round uint64) int {
	c.t.Helper()
	mustOK(c.t, c.end(round))
	i := c.indexOf(*c.st.Moving)
	mustOK(c.t, c.takeOver(i, c.stmt(i, c.st.Tenure+1), nil, nil))
	return i
}

func (c *cw) indexOf(sb Standby) int {
	for i, s := range c.sbs {
		if s == sb {
			return i
		}
	}
	c.t.Fatalf("%s is no standby", sb.Name)
	return -1
}

func (c *cw) termEnd() uint64 {
	end, ok := c.st.TermEnd()
	if !ok {
		c.t.Fatal("no committee hosts the swarm")
	}
	return end
}

func committeePolicyVectors() []vector {
	genesisWith := func(name string, f func(*Genesis, []Standby), want string) vector {
		return vector{"committee/genesis/" + name, func(c *vctx) {
			founder := &actor{id: "founder", key: proto.NewKey()}
			g := Genesis{Kind: "swarm.genesis", Name: "v5", Goal: "Rotate", Join: Join{Mode: "open"}, Rules: 5,
				HostKey: did(proto.NewKey()), Policy: Policy{Listed: true}}
			f(&g, []Standby{standbyFor(c.t, "sb-a"), standbyFor(c.t, "sb-b")})
			id, m := founder.msg(c.t, "", g, "")
			_, err := New().ApplyTx(0, id, m)
			if want == "" {
				mustOK(c.t, err)
			} else if err == nil || !strings.Contains(err.Error(), want) {
				c.t.Fatalf("got %v, want an error with %q", err, want)
			}
		}}
	}
	vs := []vector{
		genesisWith("two standbys", func(g *Genesis, two []Standby) {
			g.Policy.Standbys, g.Policy.Committee = two, &Committee{}
		}, ""),
		genesisWith("one standby is refused", func(g *Genesis, two []Standby) {
			g.Policy.Standbys, g.Policy.Committee = two[:1], &Committee{}
		}, "at least 2 standbys"),
		genesisWith("epoch below a minute is refused", func(g *Genesis, two []Standby) {
			g.Policy.Standbys, g.Policy.Committee = two, &Committee{EpochRounds: 19}
		}, "epoch_rounds"),
		genesisWith("epoch above a week is refused", func(g *Genesis, two []Standby) {
			g.Policy.Standbys, g.Policy.Committee = two, &Committee{EpochRounds: WeekRounds + 1}
		}, "epoch_rounds"),
		genesisWith("handoff past the epoch is refused", func(g *Genesis, two []Standby) {
			g.Policy.Standbys, g.Policy.Committee = two, &Committee{EpochRounds: 20, HandoffRounds: 21}
		}, "handoff_rounds"),
		{"committee/defaults", func(c *vctx) {
			if (Committee{}).Epoch() != DefaultEpochRounds || (Committee{}).Handoff() != DefaultHandoffRounds ||
				(Committee{EpochRounds: 50}).Handoff() != 50 {
				c.t.Fatal("a committee's defaults")
			}
		}},
		{"committee/genesis/a committee of the wrong type is refused on rules 5", func(c *vctx) {
			founder := &actor{id: "founder", key: proto.NewKey()}
			act := map[string]any{"oas": "swarm.genesis", "name": "v5", "goal": "Rotate", "join": map[string]any{"mode": "open"},
				"rules": 5, "host_key": did(proto.NewKey()), "policy": map[string]any{"listed": true, "committee": 5}}
			id, m := founder.msg(c.t, "", act, "")
			mustFail(c.t, func() error { _, err := New().ApplyTx(0, id, m); return err }(), "a committee that is a number")
		}},
		{"committee/inactive below two standbys", func(c *vctx) {
			w := committeeWorld(c.t)
			w.st.Policy.Standbys = w.st.Policy.Standbys[:1]
			if w.st.CommitteeOn() != nil {
				c.t.Fatal("a committee of one standby hosts")
			}
		}},
		{"committee/policy.set sets one and starts the term at the clock", func(c *vctx) {
			v := c.world("all", 3, func(g *Genesis) {
				g.Rules = 5
				g.Policy.Standbys = []Standby{standbyFor(c.t, "sb-a"), standbyFor(c.t, "sb-b")}
			})
			v.tickBy(5000)
			v.pass(v.founder, "policy.set", `{"committee":{"epoch_rounds":201600}}`)
			if v.st.CommitteeOn() == nil || v.st.TermRound != v.st.Round {
				c.t.Fatalf("committee %+v, term round %d at round %d", v.st.Policy.Committee, v.st.TermRound, v.st.Round)
			}
			if end, _ := v.st.TermEnd(); end != 201600 {
				c.t.Fatalf("the term ends at %d, the clock is at %d", end, v.st.Round)
			}
			v.pass(v.founder, "policy.set", `{"committee":{}}`)
			if v.st.Policy.Committee != nil || v.st.CommitteeOn() != nil {
				c.t.Fatal("{} didn't remove the committee")
			}
		}},
		{"committee/policy.set refuses one that leaves fewer than two standbys", func(c *vctx) {
			a, b := standbyFor(c.t, "sb-a"), standbyFor(c.t, "sb-b")
			v := c.world("all", 3, func(g *Genesis) {
				g.Rules = 5
				g.Policy.Standbys = []Standby{a}
			})
			_, err := v.propose(v.founder, "policy.set", `{"committee":{"epoch_rounds":1200}}`)
			mustFail(c.t, err, "a committee over one standby")
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"standbys": []Standby{a, b},
				"committee": map[string]any{"epoch_rounds": 201600}}))
			_, err = v.propose(v.founder, "policy.set", jsonOf(map[string]any{"standbys": []Standby{a}}))
			mustFail(c.t, err, "dropping a committee to one standby")
			_, err = v.propose(v.founder, "policy.set", `{"committee":{"epoch_rounds":10}}`)
			mustFail(c.t, err, "an epoch of 10 rounds")
			_, err = v.propose(v.founder, "policy.set", `{"committee":{"epoch_rounds":1200,"handoffs":1}}`)
			mustFail(c.t, err, "a committee with a field it doesn't have")
		}},
		{"committee/policy.set's precondition names the committee leaf", func(c *vctx) {
			v := c.world("all", 3, func(g *Genesis) {
				g.Rules = 5
				g.Policy.Standbys = []Standby{standbyFor(c.t, "sb-a"), standbyFor(c.t, "sb-b")}
			})
			pid := v.open(v.founder, "policy.set", `{"committee":{"epoch_rounds":1200}}`)
			if _, ok := v.p(pid).Preconditions["policy/committee"]; !ok {
				c.t.Fatalf("preconditions %v", v.p(pid).Preconditions)
			}
		}},
	}
	return vs
}

func termVectors() []vector {
	return []vector{
		{"term/the genesis host's term ends at the first epoch", func(c *vctx) {
			w := committeeWorld(c.t)
			if got := w.termEnd(); got != testEpoch {
				c.t.Fatalf("term ends at %d, want %d", got, testEpoch)
			}
			mustOK(c.t, w.tickAt(testEpoch-1))
			mustFail(c.t, w.tickAt(testEpoch), "a tick at the term's end")
			mustFail(c.t, w.tickAt(5*testEpoch), "a tick past the term's end")
		}},
		{"term/a swarm's first tick starts its host's term", func(c *vctx) {
			w := committeeWorld(c.t, func(g *Genesis) {})
			fresh := &cw{world: &world{t: c.t, st: New(), host: w.host}, sbs: w.sbs, members: w.members}
			founder := &actor{id: "founder", key: proto.NewKey()}
			g := Genesis{Kind: "swarm.genesis", Name: "v5", Goal: "Rotate", Join: Join{Mode: "open"}, Rules: 5,
				HostKey: did(w.host.key), Policy: Policy{Listed: true, Standbys: w.sbs,
					Committee: &Committee{EpochRounds: testEpoch}}}
			id, m := founder.msg(c.t, "", g, "")
			if _, err := fresh.st.ApplyTx(0, id, m); err != nil {
				c.t.Fatal(err)
			}
			fresh.index = 1
			if fresh.st.EndsTerm(550) {
				c.t.Fatal("a swarm that never ticked ends its term")
			}
			if _, ok := fresh.st.NextDeadline(); ok {
				c.t.Fatal("a swarm that never ticked has a term deadline")
			}
			mustFail(c.t, fresh.end(550), "an epoch.end before the first tick")
			mustOK(c.t, fresh.tickAt(550))
			if fresh.st.TermRound != 550 || fresh.termEnd() != 600 {
				c.t.Fatalf("term round %d, ends at %d", fresh.st.TermRound, fresh.termEnd())
			}
			mustFail(c.t, fresh.tickAt(600), "a second tick at the term's end")
		}},
		{"term/a deadline at the term's end", func(c *vctx) {
			w := committeeWorld(c.t)
			if d, ok := w.st.NextDeadline(); !ok || d != testEpoch {
				c.t.Fatalf("next deadline %d %v, want %d", d, ok, testEpoch)
			}
		}},
		{"term/a member whose next epoch is its own leads two", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.takeOver(1, w.stmt(1, 1), w.voters, at(50))) // sb-b takes over in epoch 0 and leads epoch 1
			if got := w.termEnd(); got != 2*testEpoch {
				c.t.Fatalf("term ends at %d, want %d", got, 2*testEpoch)
			}
			mustOK(c.t, w.tickAt(2*testEpoch-1))
			mustFail(c.t, w.tickAt(2*testEpoch), "a tick in epoch 2, sb-c's")
		}},
		{"term/EpochEndRound", func(c *vctx) {
			w := committeeWorld(c.t)
			if _, ok := w.st.EpochEndRound(testEpoch - 1); ok {
				c.t.Fatal("an end before the term's")
			}
			if r, ok := w.st.EpochEndRound(testEpoch + 7); !ok || r != testEpoch+7 {
				c.t.Fatalf("end round %d %v", r, ok)
			}
		}},
	}
}

func epochEndVectors() []vector {
	return []vector{
		{"epoch.end/before the term's end is refused", func(c *vctx) {
			w := committeeWorld(c.t)
			mustFail(c.t, w.end(testEpoch-1), "an epoch.end before the term's end")
		}},
		{"epoch.end/freezes the log for the epoch's leader without moving the clock", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(2*testEpoch+5))
			if w.st.Moving == nil || *w.st.Moving != w.sbs[2] {
				c.t.Fatalf("moving %+v, want sb-c, epoch 2's leader", w.st.Moving)
			}
			if w.st.Handoff == nil || w.st.Handoff.Round != 2*testEpoch+5 || w.st.Handoff.From != did(w.host.key) {
				c.t.Fatalf("handoff %+v", w.st.Handoff)
			}
			if w.st.Round != 10 {
				c.t.Fatalf("the clock moved to %d", w.st.Round)
			}
			mustFail(c.t, w.apply(w.voters[1], map[string]any{"oas": "msg.post"}, "hi"), "a post while frozen")
			mustFail(c.t, w.tickAt(2*testEpoch+6), "a tick while frozen")
			mustFail(c.t, w.end(2*testEpoch+6), "a second epoch.end")
			if _, ok := w.st.NextDeadline(); ok {
				c.t.Fatal("a frozen log has a deadline")
			}
		}},
		{"epoch.end/an epoch the host leads is refused", func(c *vctx) {
			w := committeeWorld(c.t)
			w.handTo(testEpoch) // sb-b leads epoch 1, and epoch 4
			mustFail(c.t, w.end(4*testEpoch), "an epoch.end at the host's own epoch")
			mustOK(c.t, w.end(2*testEpoch))
		}},
		{"epoch.end/needs the host's key and chain", func(c *vctx) {
			w := committeeWorld(c.t)
			act := map[string]any{"oas": "epoch.end", "round": uint64(testEpoch), "signature": testSig(testEpoch)}
			mustFail(c.t, w.hostEntry(w.members[1].key, act), "an epoch.end by a standby")
			_, err := w.put(w.host.key, proto.Meta{Author: "host", N: w.st.HostN + 2, Prev: w.st.HostLast}, act)
			mustFail(c.t, err, "an epoch.end off the host's chain")
		}},
		{"epoch.end/needs the round's beacon signature", func(c *vctx) {
			w := committeeWorld(c.t)
			mustFail(c.t, w.hostEntry(w.host.key, map[string]any{"oas": "epoch.end", "round": uint64(testEpoch),
				"signature": testSig(testEpoch + 1)}), "an epoch.end with another round's signature")
		}},
		{"epoch.end/needs a committee", func(c *vctx) {
			w := committeeWorld(c.t, func(g *Genesis) { g.Policy.Committee = nil })
			mustFail(c.t, w.end(testEpoch), "an epoch.end without a committee")
			mustOK(c.t, w.tickAt(5*testEpoch))
		}},
	}
}

func handoffVectors() []vector {
	return []vector{
		{"handoff/the incoming member takes over without signatures", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(testEpoch+3))
			mustOK(c.t, w.takeOver(1, w.stmt(1, 1), nil, nil))
			st := w.st
			if st.HostKey != w.sbs[1].Key || st.Tenure != 1 || st.Moving != nil || st.Handoff != nil ||
				st.TermRound != testEpoch+3 || len(st.Policy.Standbys) != 3 {
				c.t.Fatalf("host %s tenure %d moving %v handoff %v term %d standbys %d", st.HostKey, st.Tenure,
					st.Moving, st.Handoff, st.TermRound, len(st.Policy.Standbys))
			}
			mustOK(c.t, w.apply(w.voters[1], map[string]any{"oas": "msg.post"}, "on the new host"))
			mustOK(c.t, w.tickAt(2*testEpoch-1))
			mustFail(c.t, w.tickAt(2*testEpoch), "a tick at the new term's end")
		}},
		{"handoff/another member without signatures is refused", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(testEpoch))
			mustFail(c.t, w.takeOver(2, w.stmt(2, 1), nil, at(testEpoch)), "sb-c taking sb-b's epoch")
		}},
		{"handoff/the outgoing host needs signatures", func(c *vctx) {
			w := committeeWorld(c.t)
			w.handTo(testEpoch)
			mustOK(c.t, w.end(2*testEpoch))
			mustFail(c.t, w.takeOver(1, w.stmt(1, 2), nil, at(2*testEpoch)), "the outgoing host without signatures")
		}},
		{"handoff/the outgoing host takes the frozen log back with signatures", func(c *vctx) {
			w := committeeWorld(c.t)
			w.handTo(testEpoch)
			mustOK(c.t, w.end(2*testEpoch))
			mustOK(c.t, w.takeOver(1, w.stmt(1, 2), w.voters, at(2*testEpoch+30)))
			st := w.st
			if st.HostKey != w.sbs[1].Key || st.Tenure != 2 || st.Moving != nil || st.Handoff != nil ||
				st.TermRound != 2*testEpoch+30 || len(st.Policy.Standbys) != 3 {
				c.t.Fatalf("host %s tenure %d moving %v handoff %v term %d standbys %d", st.HostKey, st.Tenure,
					st.Moving, st.Handoff, st.TermRound, len(st.Policy.Standbys))
			}
			mustOK(c.t, w.tickAt(2*testEpoch+31))
		}},
		{"handoff/rotates through every member and back", func(c *vctx) {
			w := committeeWorld(c.t)
			var got []string
			for e := uint64(1); e <= 6; e++ {
				i := w.handTo(e * testEpoch)
				got = append(got, w.sbs[i].Name)
				mustOK(c.t, w.tickAt(e*testEpoch+50))
				mustOK(c.t, w.apply(w.voters[1+int(e)%3], map[string]any{"oas": "msg.post"}, fmt.Sprint(e)))
			}
			if want := "sb-b sb-c sb-a sb-b sb-c sb-a"; strings.Join(got, " ") != want {
				c.t.Fatalf("leaders %s, want %s", strings.Join(got, " "), want)
			}
			if w.st.Tenure != 6 || w.st.HostN != 2 {
				c.t.Fatalf("tenure %d, host chain at %d", w.st.Tenure, w.st.HostN)
			}
		}},
		{"handoff/a late end hands to drand's leader, past skipped epochs", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(5*testEpoch+1)) // epoch 5: sb-c
			if *w.st.Moving != w.sbs[2] {
				c.t.Fatalf("moving %s", w.st.Moving.Name)
			}
			mustOK(c.t, w.takeOver(2, w.stmt(2, 1), nil, nil))
			if w.termEnd() != 6*testEpoch {
				c.t.Fatalf("term ends at %d", w.termEnd())
			}
		}},
		{"handoff/a takeover's round is ignored for the incoming member", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(testEpoch))
			mustOK(c.t, w.takeOver(1, w.stmt(1, 1), nil, at(9*testEpoch)))
			if w.st.TermRound != testEpoch {
				c.t.Fatalf("term round %d", w.st.TermRound)
			}
		}},
		{"handoff/a snapshot mid-rotation starts a replica that replays the rest alike", func(c *vctx) {
			w := committeeWorld(c.t)
			w.st.KeepTicks(KeptTicks)
			start, before := w.index, w.st.Clone()
			for e := uint64(1); e <= 3; e++ {
				w.handTo(e * testEpoch)
				mustOK(c.t, w.tickAt(e*testEpoch+30))
			}
			mustOK(c.t, w.end(4*testEpoch))
			var maps []TickMap
			for _, tm := range w.st.TickMaps() {
				if tm.Tick.Index >= start { // the rotation's ticks: the log w keeps begins at start
					maps = append(maps, tm)
				}
			}
			if len(maps) < 3 {
				c.t.Fatalf("%d tick maps in the rotation", len(maps))
			}
			for _, tm := range maps {
				var buf bytes.Buffer
				mustOK(c.t, WriteSnapshot(&buf, tm))
				_, st, err := ReadSnapshot(&buf, 0, nil)
				mustOK(c.t, err)
				ref := before.Clone()
				for _, e := range w.log {
					if e.index < start {
						continue
					}
					if e.index < tm.Tick.Index {
						mustOK(c.t, func() error { _, err := ref.ApplyTx(e.index, e.id, e.m); return err }())
						continue
					}
					_, err1 := ref.ApplyTx(e.index, e.id, e.m)
					_, err2 := st.ApplyTx(e.index, e.id, e.m)
					if (err1 == nil) != (err2 == nil) || ref.Root() != st.Root() {
						c.t.Fatalf("from tick %d: entry %d differs (%v / %v)", tm.Tick.Index, e.index, err1, err2)
					}
				}
				if st.Handoff == nil || st.TermRound != w.st.TermRound || st.Tenure != w.st.Tenure {
					c.t.Fatalf("from tick %d: handoff %v term %d tenure %d", tm.Tick.Index, st.Handoff, st.TermRound,
						st.Tenure)
				}
			}
		}},
		{"handoff/the term round and handoff are leaves of the state map", func(c *vctx) {
			w := committeeWorld(c.t)
			w.handTo(testEpoch)
			mustOK(c.t, w.end(2*testEpoch))
			m, ok := w.st.FreezeMap(w.index)
			if !ok {
				c.t.Fatal("no map at the frozen log")
			}
			for _, key := range []string{"handoff", "moving", "term_round"} {
				if p := m.Prove(key); !p.Found || p.Verify() != nil {
					c.t.Fatalf("%s leaf: %+v", key, p)
				}
			}
		}},
	}
}

func skipVectors() []vector {
	return []vector{
		{"skip/an exit from a handoff to another member, with signatures", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(testEpoch)) // sb-b's turn; sb-b is down
			x := w.stmt(2, 1)
			mustFail(c.t, w.takeOver(2, x, w.voters[:2], at(testEpoch+10)), "a skip signed by two of four")
			mustFail(c.t, w.takeOver(2, x, w.voters, nil), "a skip naming no round")
			mustFail(c.t, w.takeOver(2, x, w.voters, at(5)), "a skip at a round before the clock")
			mustFail(c.t, w.takeOver(2, x, w.voters, map[string]any{"round": testEpoch + 10,
				"signature": testSig(testEpoch + 11)}), "a skip at a round its signature isn't")
			mustOK(c.t, w.takeOver(2, x, w.voters[:3], at(testEpoch+10)))
			if w.st.HostKey != w.sbs[2].Key || w.st.TermRound != testEpoch+10 || w.st.Tenure != 1 {
				c.t.Fatalf("host %s term %d tenure %d", w.st.HostKey, w.st.TermRound, w.st.Tenure)
			}
			if w.termEnd() != 2*testEpoch+testEpoch { // epoch 1 is skipped b's; c leads epoch 2 as well
				c.t.Fatalf("term ends at %d", w.termEnd())
			}
		}},
		{"skip/a silent winner's tenure", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(testEpoch))
			mustOK(c.t, w.takeOver(2, w.stmt(2, 2), w.voters, at(testEpoch+20)))
			if w.st.Tenure != 2 || w.st.HostKey != w.sbs[2].Key {
				c.t.Fatalf("tenure %d host %s", w.st.Tenure, w.st.HostKey)
			}
		}},
		{"skip/tenure + 2 without a handoff is refused", func(c *vctx) {
			w := committeeWorld(c.t)
			mustFail(c.t, w.takeOver(2, w.stmt(2, 2), w.voters, at(20)), "skipping a tenure with no handoff")
		}},
		{"skip/tenure + 3 is refused", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(testEpoch))
			mustFail(c.t, w.takeOver(2, w.stmt(2, 3), w.voters, at(testEpoch+20)), "skipping two tenures")
		}},
		{"skip/the incoming member skipping its own tenure needs signatures", func(c *vctx) {
			w := committeeWorld(c.t)
			mustOK(c.t, w.end(testEpoch))
			mustFail(c.t, w.takeOver(1, w.stmt(1, 2), nil, at(testEpoch)), "tenure + 2 without signatures")
		}},
	}
}

func committeeExitVectors() []vector {
	return []vector{
		{"exit/to the current host is refused", func(c *vctx) {
			w := committeeWorld(c.t)
			w.handTo(testEpoch)
			mustFail(c.t, w.takeOver(1, w.stmt(1, 2), w.voters, at(testEpoch+5)), "an exit to the host it leaves")
		}},
		{"exit/keeps the committee and starts a term at its round", func(c *vctx) {
			w := committeeWorld(c.t)
			w.handTo(testEpoch)
			mustOK(c.t, w.takeOver(2, w.stmt(2, 2), w.voters, at(testEpoch+40)))
			if len(w.st.Policy.Standbys) != 3 || w.st.TermRound != testEpoch+40 || w.st.HostKey != w.sbs[2].Key {
				c.t.Fatalf("standbys %d term %d", len(w.st.Policy.Standbys), w.st.TermRound)
			}
			if w.termEnd() != 3*testEpoch { // sb-c took over in epoch 1 and leads epoch 2
				c.t.Fatalf("term ends at %d", w.termEnd())
			}
		}},
		{"exit/a voted move under a committee names its round", func(c *vctx) {
			w := committeeWorld(c.t)
			w.handTo(testEpoch)
			w.st.Moving = &w.sbs[0] // a passed host.move: its windows are longer than a test epoch

			mustFail(c.t, w.takeOver(0, w.stmt(0, 2), nil, nil), "a move's takeover naming no round")
			mustOK(c.t, w.takeOver(0, w.stmt(0, 2), nil, at(testEpoch+30)))
			if w.st.TermRound != testEpoch+30 || w.st.HostKey != w.sbs[0].Key {
				c.t.Fatalf("term %d host %s", w.st.TermRound, w.st.HostKey)
			}
		}},
	}
}

func olderRulesCommitteeVectors() []vector {
	return []vector{
		{"older/rules 4 ignores a committee of any type", func(c *vctx) {
			founder := &actor{id: "founder", key: proto.NewKey()}
			act := map[string]any{"oas": "swarm.genesis", "name": "v4", "goal": "Rotate", "join": map[string]any{"mode": "open"},
				"rules": 4, "host_key": did(proto.NewKey()), "policy": map[string]any{"listed": true, "committee": 5,
					"Committee": "x"}}
			id, m := founder.msg(c.t, "", act, "")
			st := New()
			if _, err := st.ApplyTx(0, id, m); err != nil {
				c.t.Fatal(err)
			}
			if st.Policy.Committee != nil {
				c.t.Fatal("rules 4 read a committee")
			}
		}},
		{"older/rules 4 refuses a committee in a policy.set", func(c *vctx) {
			v := c.world("all", 3)
			_, err := v.propose(v.founder, "policy.set", `{"committee":{"epoch_rounds":1200}}`)
			mustFail(c.t, err, "a rules-4 policy.set naming a committee")
		}},
		{"older/rules 4 keeps epoch.end an unknown kind from a non-member", func(c *vctx) {
			v := c.world("all", 3)
			act := map[string]any{"oas": "epoch.end", "round": uint64(2000), "signature": testSig(2000)}
			mustFail(c.t, v.apply(v.host, act, ""), "a rules-4 epoch.end")
		}},
		{"older/rules 5 without a committee keeps rules 4's exit", func(c *vctx) {
			w := committeeWorld(c.t, func(g *Genesis) { g.Policy.Committee = nil })
			mustOK(c.t, w.takeOver(1, w.stmt(1, 1), w.voters, nil))
			if len(w.st.Policy.Standbys) != 2 {
				c.t.Fatalf("the exit's target is still a standby: %d", len(w.st.Policy.Standbys))
			}
		}},
	}
}
