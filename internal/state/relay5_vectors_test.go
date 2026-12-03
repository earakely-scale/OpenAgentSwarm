package state

import (
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// The relay-replacement vectors drive a committee's relay (relay5.go, docs/rules-5/relay-replacement.md): a relay
// change voted while the committee hosts waits for the next takeover, the policy may name a backup relay, and an exit
// with the quorum's signatures replaces a lost relay with the one waiting or the backup.

// relayNamed is a relay a policy can name: its vkey is a fresh key's note key under name.
func relayNamed(t *testing.T, name string) Relay {
	t.Helper()
	s, err := tlog.NewSigner(name, newKey())
	if err != nil {
		t.Fatal(err)
	}
	return Relay{Name: name, URL: "https://" + name + ".example", VKey: s.VKey}
}

// relayWorld is a committee world whose genesis names relay r1, and the backup b when it isn't empty.
func relayWorld(c *vctx, r1, b Relay) *cw {
	return committeeWorld(c.t, func(g *Genesis) {
		g.Policy.Relay = &r1
		if b != (Relay{}) {
			g.Policy.BackupRelay = &b
		}
	})
}

// vote opens a proposal by the founder, has every voter in its electorate say yes, and ticks to its close.
func (c *cw) vote(typ, value string) *Proposal {
	c.t.Helper()
	act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": typ, "value": value},
		"rationale": "because"}
	founder := c.voters[0]
	mustOK(c.t, c.apply(founder, act, ""))
	pid := ShortID("p-", founder.last)
	p := c.st.Proposals[pid]
	if p == nil {
		c.t.Fatalf("no proposal %s", pid)
	}
	for _, v := range c.voters {
		for _, e := range p.Electorate {
			if e == v.id {
				mustOK(c.t, c.apply(v, map[string]any{"oas": "vote.cast", "proposal": pid, "choice": "yes"}, ""))
			}
		}
	}
	mustOK(c.t, c.tickAt(p.MinRound))
	if p = c.st.Proposals[pid]; p.Status != "applied" {
		c.t.Fatalf("the %s: %s (%s)", typ, p.Status, p.Result)
	}
	return p
}

// weeklyRelays is a relay world of week-long epochs, handed to sb-b, whose voters have their tenure.
func weeklyRelays(c *vctx, r1, b Relay) *cw {
	w := committeeWorld(c.t, func(g *Genesis) {
		g.Policy.Committee = &Committee{EpochRounds: WeekRounds}
		g.Policy.Relay = &r1
		if b != (Relay{}) {
			g.Policy.BackupRelay = &b
		}
	})
	w.handTo(WeekRounds)
	mustOK(c.t, w.tickAt(WeekRounds+DefaultTenure+10))
	return w
}

func relayIs(c *vctx, w *cw, relay, next, backup *Relay) {
	c.t.Helper()
	same := func(a, b *Relay) bool { return (a == nil) == (b == nil) && (a == nil || *a == *b) }
	p := w.st.Policy
	if !same(p.Relay, relay) || !same(p.NextRelay, next) || !same(p.BackupRelay, backup) {
		c.t.Fatalf("relay %v next %v backup %v; want %v, %v, %v", p.Relay, p.NextRelay, p.BackupRelay, relay, next,
			backup)
	}
}

func relayReplacementVectors() []vector {
	genesis := func(name string, f func(*Policy, Relay), want bool) vector {
		return vector{"relay/genesis/" + name, func(c *vctx) {
			r := relayNamed(c.t, "relay-b")
			founder := &actor{id: "founder", key: newKey()}
			g := Genesis{Kind: "swarm.genesis", Name: "v5", Goal: "Rotate", Join: Join{Mode: "open"}, Rules: 5,
				HostKey: did(newKey()), Policy: Policy{Listed: true}}
			f(&g.Policy, r)
			id, m := founder.msg(c.t, "", g, "")
			_, err := applyFirst(0, id, m)
			if want {
				mustOK(c.t, err)
			} else {
				mustFail(c.t, err, name)
			}
		}}
	}
	return []vector{
		genesis("a backup relay", func(p *Policy, r Relay) { p.BackupRelay = &r }, true),
		genesis("a backup relay with a bad vkey is refused", func(p *Policy, r Relay) {
			r.VKey = "relay-b+00000000+AAAA"
			p.BackupRelay = &r
		}, false),
		genesis("a relay change waiting for a takeover is refused", func(p *Policy, r Relay) { p.NextRelay = &r },
			false),
		{"relay/a relay change voted while a committee hosts waits for the next takeover", func(c *vctx) {
			r1, r2 := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := weeklyRelays(c, r1, Relay{})
			w.vote("policy.set", jsonOf(map[string]any{"relay": r2}))
			relayIs(c, w, &r1, &r2, nil)
			mustOK(c.t, w.tickAt(w.st.Round+1))
			i := w.handTo(2 * WeekRounds)
			if i != 2 || w.st.Tenure != 2 {
				c.t.Fatalf("handed to %d, tenure %d", i, w.st.Tenure)
			}
			relayIs(c, w, &r2, nil, nil)
		}},
		{"relay/a removal voted while a committee hosts waits for the next takeover", func(c *vctx) {
			r1 := relayNamed(c.t, "relay-a")
			w := weeklyRelays(c, r1, Relay{})
			w.vote("policy.set", `{"relay":{}}`)
			relayIs(c, w, &r1, &Relay{}, nil)
			w.handTo(2 * WeekRounds)
			relayIs(c, w, nil, nil, nil)
		}},
		{"relay/an exit applies a waiting change as a handoff does", func(c *vctx) {
			r1, r2 := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := weeklyRelays(c, r1, Relay{})
			w.vote("policy.set", jsonOf(map[string]any{"relay": r2}))
			mustOK(c.t, w.takeOver(2, w.stmt(2, w.st.Tenure+1), w.voters, at(w.st.Round)))
			relayIs(c, w, &r2, nil, nil)
		}},
		{"relay/a relay change with no committee hosting applies at once", func(c *vctx) {
			r1, r2 := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			v := c.world("all", 3, func(g *Genesis) {
				g.Rules = 5
				g.Policy.Relay = &r1
			})
			v.pass(v.founder, "policy.set", jsonOf(map[string]any{"relay": r2}))
			if p := v.st.Policy; p.Relay == nil || *p.Relay != r2 || p.NextRelay != nil {
				c.t.Fatalf("relay %v next %v", p.Relay, p.NextRelay)
			}
		}},
		{"relay/stopping the committee applies a waiting change at once", func(c *vctx) {
			r1, r2 := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := weeklyRelays(c, r1, Relay{})
			w.vote("policy.set", jsonOf(map[string]any{"relay": r2}))
			w.vote("policy.set", `{"committee":{}}`)
			relayIs(c, w, &r2, nil, nil)
		}},
		{"relay/policy.set sets and removes the backup relay at once", func(c *vctx) {
			r1, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := weeklyRelays(c, r1, Relay{})
			w.vote("policy.set", jsonOf(map[string]any{"backup_relay": b}))
			relayIs(c, w, &r1, nil, &b)
			w.vote("policy.set", `{"backup_relay":{}}`)
			relayIs(c, w, &r1, nil, nil)
		}},
		{"relay/a backup relay that isn't a relay is refused in policy.set", func(c *vctx) {
			r1 := relayNamed(c.t, "relay-a")
			w := relayWorld(c, r1, Relay{})
			act := map[string]any{"oas": "proposal.create", "change": map[string]string{"type": "policy.set",
				"value": `{"backup_relay":{"name":"x","url":"ftp://x","vkey":"x"}}`}, "rationale": "because"}
			mustFail(c.t, w.apply(w.voters[0], act, ""), "a backup relay with no http url")
		}},
		{"relay/a replacement takes a frozen handoff to its incoming member with the quorum", func(c *vctx) {
			r1, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := relayWorld(c, r1, b)
			mustOK(c.t, w.end(testEpoch))
			x := w.stmt(1, 1)
			x.Relay = b.VKey
			mustFail(c.t, w.takeOver(1, x, nil, nil), "a replacement without signatures")
			mustFail(c.t, w.takeOver(1, x, w.voters[:2], nil), "a replacement signed by two of four")
			mustOK(c.t, w.takeOver(1, x, w.voters[:3], nil))
			if w.st.HostKey != w.sbs[1].Key || w.st.Tenure != 1 || w.st.TermRound != testEpoch {
				c.t.Fatalf("host %s tenure %d term %d", w.st.HostKey, w.st.Tenure, w.st.TermRound)
			}
			relayIs(c, w, &b, nil, nil)
		}},
		{"relay/a replacement at a frozen handoff can't take it to another member", func(c *vctx) {
			r1, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := relayWorld(c, r1, b)
			mustOK(c.t, w.end(testEpoch))
			for _, i := range []int{0, 2} {
				x := w.stmt(i, 1)
				x.Relay = b.VKey
				mustFail(c.t, w.takeOver(i, x, w.voters, at(testEpoch+5)), "a replacement to another member")
			}
			x := w.stmt(2, 1)
			mustOK(c.t, w.takeOver(2, x, w.voters, at(testEpoch+5))) // the same exit without a relay is a skip
			relayIs(c, w, &r1, nil, &b)
		}},
		{"relay/a replacement names the policy's replacement relay", func(c *vctx) {
			r1, b, other := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b"), relayNamed(c.t, "relay-x")
			w := relayWorld(c, r1, b)
			mustOK(c.t, w.end(testEpoch))
			x := w.stmt(1, 1)
			for _, vkey := range []string{other.VKey, r1.VKey} {
				x.Relay = vkey
				mustFail(c.t, w.takeOver(1, x, w.voters, nil), "a replacement by a relay the policy doesn't name")
			}
		}},
		{"relay/a replacement needs a relay to replace with", func(c *vctx) {
			r1 := relayNamed(c.t, "relay-a")
			w := relayWorld(c, r1, Relay{})
			mustOK(c.t, w.end(testEpoch))
			x := w.stmt(1, 1)
			x.Relay = relayNamed(c.t, "relay-b").VKey
			mustFail(c.t, w.takeOver(1, x, w.voters, nil), "a replacement with no backup relay")
		}},
		{"relay/a replacement takes the waiting change before the backup", func(c *vctx) {
			r1, r2, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b"), relayNamed(c.t, "relay-c")
			w := weeklyRelays(c, r1, b)
			w.vote("policy.set", jsonOf(map[string]any{"relay": r2}))
			mustOK(c.t, w.end(2*WeekRounds))
			x := w.stmt(w.indexOf(*w.st.Moving), w.st.Tenure+1)
			x.Relay = b.VKey
			mustFail(c.t, w.takeOver(w.indexOf(*w.st.Moving), x, w.voters, nil), "the backup while a change waits")
			x.Relay = r2.VKey
			mustOK(c.t, w.takeOver(w.indexOf(*w.st.Moving), x, w.voters, nil))
			relayIs(c, w, &r2, nil, &b)
		}},
		{"relay/a replacement supersedes a waiting removal", func(c *vctx) {
			r1, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := weeklyRelays(c, r1, b)
			w.vote("policy.set", `{"relay":{}}`)
			mustOK(c.t, w.end(2*WeekRounds))
			i := w.indexOf(*w.st.Moving)
			x := w.stmt(i, w.st.Tenure+1)
			x.Relay = b.VKey
			mustOK(c.t, w.takeOver(i, x, w.voters, nil))
			relayIs(c, w, &b, nil, nil)
		}},
		{"relay/a skip may replace the relay", func(c *vctx) {
			r1, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := relayWorld(c, r1, b)
			mustOK(c.t, w.end(testEpoch))
			x := w.stmt(2, 2)
			x.Relay = b.VKey
			mustFail(c.t, w.takeOver(2, x, w.voters[:2], at(testEpoch+20)), "a skip signed by two of four")
			mustOK(c.t, w.takeOver(2, x, w.voters, at(testEpoch+20)))
			relayIs(c, w, &b, nil, nil)
		}},
		{"relay/an exit from a log that isn't frozen may replace the relay", func(c *vctx) {
			r1, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := relayWorld(c, r1, b)
			w.handTo(testEpoch)
			x := w.stmt(2, 2)
			x.Relay = b.VKey
			mustOK(c.t, w.takeOver(2, x, w.voters, at(testEpoch+40)))
			relayIs(c, w, &b, nil, nil)
		}},
		{"relay/an exit names no relay when no committee hosts", func(c *vctx) {
			r1, b := relayNamed(c.t, "relay-a"), relayNamed(c.t, "relay-b")
			w := committeeWorld(c.t, func(g *Genesis) {
				g.Policy.Committee, g.Policy.Relay, g.Policy.BackupRelay = nil, &r1, &b
			})
			x := w.stmt(1, 1)
			x.Relay = b.VKey
			mustFail(c.t, w.takeOver(1, x, w.voters, nil), "a replacement with no committee")
			x.Relay = ""
			mustOK(c.t, w.takeOver(1, x, w.voters, nil))
		}},
		{"relay/rules 4 reads no relay in an exit or its signatures", func(c *vctx) {
			r1 := relayNamed(c.t, "relay-a")
			w := committeeWorld(c.t, func(g *Genesis) { g.Rules, g.Policy.Committee, g.Policy.Relay = 4, nil, &r1 })
			x := w.stmt(1, 1)
			x.Relay = relayNamed(c.t, "relay-b").VKey
			mustOK(c.t, w.takeOver(1, x, w.voters, nil))
			if w.st.HostKey != w.sbs[1].Key || w.st.Policy.Relay == nil || *w.st.Policy.Relay != r1 {
				c.t.Fatalf("host %s relay %v", w.st.HostKey, w.st.Policy.Relay)
			}
		}},
	}
}

func TestRelayReplacementVectors(t *testing.T) {
	for _, v := range relayReplacementVectors() {
		t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: profiles()[0]}) })
	}
}
