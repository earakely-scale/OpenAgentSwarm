package state

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// rules5Vectors are rules 5's exit certificates: the electorate leaf, the form an exit signature takes, and the
// certificate checked against the state root.
func rules5Vectors() []vector {
	var vs []vector
	for _, f := range []func() []vector{electorateLeafVectors, exitSignatureVectors, certificateVectors,
		edgeVectors5} {
		vs = append(vs, f()...)
	}
	return vs
}

// TestRules5Vectors runs every rules-5 vector under the default and the test profile.
func TestRules5Vectors(t *testing.T) {
	vs := rules5Vectors()
	seen := map[string]bool{}
	for _, v := range vs {
		if seen[v.name] {
			t.Fatalf("two vectors named %q", v.name)
		}
		seen[v.name] = true
	}
	for _, p := range profiles() {
		t.Run(p.name, func(t *testing.T) {
			for _, v := range vs {
				t.Run(v.name, func(t *testing.T) { v.run(&vctx{t: t, p: p}) })
			}
		})
	}
	t.Logf("%d vectors, each under %d profiles", len(vs), len(profiles()))
}

// world5 is c.world on rules 5, with a standby an exit can name. Its founder last spoke at the genesis, before the
// first tick, so it is early once the round passes dormancy_rounds, as it is from the start under the test profile.
func (c *vctx) world5(voting string, n int) (*vw, *actor) {
	sbKey := newKey()
	signer, err := tlog.NewSigner("standby-a", sbKey)
	if err != nil {
		c.t.Fatal(err)
	}
	sb := Standby{Name: "standby-a", URL: "https://standby-a.example", Key: did(sbKey), VKey: signer.VKey}
	v := c.world(voting, n, func(g *Genesis) {
		g.Rules = 5
		g.Policy.Standbys = []Standby{sb}
	})
	return v, &actor{id: "standby-a", key: sbKey}
}

// summary is the electorate leaf, checked against the state's root by its proof.
func (v *vw) summary() exitcert.Summary {
	v.t.Helper()
	sum, ok := v.st.ElectorateSummary()
	root, _ := smt.ParseRoot(v.st.Root())
	_, found, p := v.st.cache.smap.tree.Prove(exitcert.SummaryKey)
	if !ok || !found || smt.Verify(root, exitcert.SummaryKey, true, exitcert.SummaryValue(sum), p) != nil {
		v.t.Fatalf("no electorate leaf proved against the root under rules 5: %+v", sum)
	}
	if why := checkElectorate(v.st); why != "" {
		v.t.Fatal(why)
	}
	return sum
}

// leaf is a principal's agents in the electorate, or nil when it has no leaf.
func (v *vw) leaf(a *actor) []exitcert.Agent {
	v.t.Helper()
	v.st.Root()
	raw, found := v.st.cache.smap.elect.tree.Get(v.st.Members[a.id].Principal)
	if !found {
		return nil
	}
	var l exitcert.Leaf
	if err := json.Unmarshal(raw, &l); err != nil {
		v.t.Fatal(err)
	}
	return l.Agents
}

func (v *vw) counts(active, count int) {
	v.t.Helper()
	if s := v.summary(); s.Active != active || s.Count != count {
		v.t.Fatalf("electorate: %d active of %d, want %d of %d", s.Active, s.Count, active, count)
	}
}

func electorateLeafVectors() []vector {
	return []vector{
		{"electorate/one leaf per voting principal", func(c *vctx) {
			v, _ := c.world5("all", 3)
			v.post(v.founder)
			v.counts(4, 4)
			m := v.by["m01"]
			if l := v.leaf(m); len(l) != 1 || l[0].ID != "m01" || l[0].Key != did(m.key) || l[0].Early {
				c.t.Fatalf("m01's leaf: %+v", l)
			}
		}},
		{"electorate/rules 4 has no electorate leaf", func(c *vctx) {
			v := c.world("all", 3)
			if _, ok := v.st.ElectorateSummary(); ok {
				c.t.Fatal("a rules-4 state holds an electorate leaf")
			}
			if strings.Contains(string(mustCanonical(v.st)), `"electorate"`) {
				c.t.Fatal("the electorate is in the state's JSON")
			}
		}},
		{"electorate/a principal's agents share its leaf", func(c *vctx) {
			v, _ := c.world5("all", 2)
			second := v.joinUnder("m00-b", v.by["m00"])
			v.post(v.founder)
			v.counts(3, 3)
			if l := v.leaf(second); len(l) != 2 || l[0].ID != "m00" || l[1].ID != "m00-b" {
				c.t.Fatalf("m00's leaf with its second agent: %+v", l)
			}
		}},
		{"electorate/non-voters, custodial agents and those who left have no leaf", func(c *vctx) {
			v, _ := c.world5("", 0)
			joiner := v.join("joiner")
			custodial := v.join("held", map[string]any{"custodial": true})
			v.post(v.founder)
			v.counts(1, 1)
			if v.leaf(joiner) != nil || v.leaf(custodial) != nil {
				c.t.Fatal("a non-voter has a leaf")
			}
			w, _ := c.world5("all", 2)
			w.post(w.founder)
			mustOK(c.t, w.apply(w.by["m01"], map[string]any{"oas": "member.leave"}, ""))
			w.counts(2, 2)
			if w.leaf(w.by["m01"]) != nil {
				c.t.Fatal("an agent that left has a leaf")
			}
		}},
		{"electorate/dormant at its deadline, awake when it speaks", func(c *vctx) {
			v, _ := c.world5("all", 2)
			v.post(v.founder)
			m := v.by["m01"]
			last := v.st.Members[m.id].LastActive
			v.post(v.founder, v.by["m00"])
			v.tickTo(last + v.st.dormancy())
			v.post(v.founder, v.by["m00"])
			v.counts(3, 3)
			v.tickTo(last + v.st.dormancy() + 1)
			v.counts(2, 2)
			if v.leaf(m) != nil {
				c.t.Fatal("a dormant agent keeps its leaf")
			}
			v.post(m)
			v.counts(3, 3)
		}},
		{"electorate/an agent last active before the first tick is early", func(c *vctx) {
			v, _ := c.world5("all", 2)
			if v.st.Members["founder"].LastActive != 0 {
				c.t.Fatal("the founder spoke after the first tick")
			}
			v.tickTo(v.st.dormancy() + 1)
			v.counts(2, 3)
			if l := v.leaf(v.founder); len(l) != 1 || !l[0].Early {
				c.t.Fatalf("the founder's leaf: %+v", l)
			}
			v.post(v.founder)
			if l := v.leaf(v.founder); len(l) != 1 || l[0].Early {
				c.t.Fatalf("the founder's leaf once it spoke: %+v", l)
			}
		}},
		{"electorate/a rotated key replaces the leaf's", func(c *vctx) {
			v, _ := c.world5("all", 1)
			m := v.by["m00"]
			fresh := newKey()
			mustOK(c.t, v.apply(m, v.rotation(m, "", fresh), ""))
			m.key = fresh
			v.summary()
			if l := v.leaf(m); len(l) != 1 || l[0].Key != did(fresh) {
				c.t.Fatalf("m00's leaf after its rotation: %+v", l)
			}
		}},
	}
}

func (v *vw) statement() ExitStatement {
	return ExitStatement{Swarm: v.st.SwarmID, Tenure: v.st.Tenure + 1, BaseSize: v.index, BaseRoot: "cm9vdA==",
		Target: v.st.Policy.Standbys[0]}
}

func exitSignatureVectors() []vector {
	return []vector{
		{"exit/rules 5 counts only the certificate's form of exit.sign", func(c *vctx) {
			v, _ := c.world5("all", 2)
			x := v.statement()
			canonical := func(a *actor) proto.Message {
				m, err := exitcert.Sign(x, a.id, a.key)
				mustOK(c.t, err)
				return m
			}
			loose := []proto.Message{exitSign(c.t, v.founder, x), exitSign(c.t, v.by["m00"], x)}
			if _, _, ok := v.st.ExitQuorum(x, loose); ok {
				c.t.Fatal("rules 5 counted exit.sign messages with random ids")
			}
			if _, _, ok := v.st.ExitQuorum(x, []proto.Message{canonical(v.founder), canonical(v.by["m00"])}); !ok {
				c.t.Fatal("rules 5 refused two of three exit signatures in the certificate's form")
			}
			r4 := c.world("all", 2)
			y := ExitStatement{Swarm: r4.st.SwarmID, Tenure: 1, BaseSize: r4.index, BaseRoot: "cm9vdA=="}
			if _, _, ok := r4.st.ExitQuorum(y, []proto.Message{exitSign(c.t, r4.founder, y),
				exitSign(c.t, r4.by["m00"], y)}); !ok {
				c.t.Fatal("rules 4 stopped counting exit.sign messages with random ids")
			}
		}},
		{"exit/a host.exit with the certificate's signatures takes the swarm over", func(c *vctx) {
			v, sb := c.world5("all", 2)
			x := v.statement()
			var sigs []json.RawMessage
			for _, a := range []*actor{v.founder, v.by["m01"]} {
				m, err := exitcert.Sign(x, a.id, a.key)
				mustOK(c.t, err)
				raw, _ := json.Marshal(m)
				sigs = append(sigs, raw)
			}
			mustOK(c.t, v.apply(sb, map[string]any{"oas": "host.exit", "swarm": x.Swarm, "tenure": x.Tenure,
				"base_size": x.BaseSize, "base_root": x.BaseRoot, "target": x.Target, "signatures": sigs}, ""))
			if v.st.Tenure != 1 || v.st.HostKey != did(sb.key) {
				c.t.Fatalf("after the exit: tenure %d, host %s", v.st.Tenure, v.st.HostKey)
			}
		}},
	}
}

func certificateVectors() []vector {
	sign := func(c *vctx, x ExitStatement, as ...*actor) []proto.Message {
		var out []proto.Message
		for _, a := range as {
			m, err := exitcert.Sign(x, a.id, a.key)
			mustOK(c.t, err)
			out = append(out, m)
		}
		return out
	}
	return []vector{
		{"certificate/two-thirds verify against the base's root", func(c *vctx) {
			v, _ := c.world5("all", 5)
			v.post(v.founder)
			x := v.statement()
			cert, err := v.st.ExitCertificate(x, sign(c, x, v.founder, v.by["m00"], v.by["m01"], v.by["m02"]))
			mustOK(c.t, err)
			if n1, n2, err := exitcert.Verify(*cert, x, v.st.Root()); err != nil || n1 != 4 || n2 != 4 {
				c.t.Fatalf("four of six: %d/%d %v", n1, n2, err)
			}
			raw, _ := json.Marshal(cert)
			var back exitcert.Certificate
			mustOK(c.t, json.Unmarshal(raw, &back))
			if _, _, err := exitcert.Verify(back, x, v.st.Root()); err != nil {
				c.t.Fatalf("after JSON: %v", err)
			}
		}},
		{"certificate/short of two-thirds builds none", func(c *vctx) {
			v, _ := c.world5("all", 5)
			x := v.statement()
			_, err := v.st.ExitCertificate(x, sign(c, x, v.founder, v.by["m00"], v.by["m01"]))
			mustFailWith(c.t, err, "two-thirds")
		}},
		{"certificate/one signature per principal", func(c *vctx) {
			v, _ := c.world5("all", 2)
			second := v.joinUnder("m00-b", v.by["m00"])
			x := v.statement()
			cert, err := v.st.ExitCertificate(x, sign(c, x, v.by["m00"], second, v.founder))
			mustOK(c.t, err)
			if len(cert.Signers) != 2 {
				c.t.Fatalf("%d signers for two principals", len(cert.Signers))
			}
		}},
		{"certificate/a dormant signer isn't counted", func(c *vctx) {
			v, _ := c.world5("all", 2)
			last := v.st.Members["m01"].LastActive
			v.tickTo(last + v.st.dormancy() + 1)
			v.post(v.founder, v.by["m00"])
			x := v.statement()
			cert, err := v.st.ExitCertificate(x, sign(c, x, v.founder, v.by["m01"]))
			if err == nil {
				c.t.Fatalf("a certificate counting a dormant signer: %+v", cert.Signers)
			}
			if _, err := v.st.ExitCertificate(x, sign(c, x, v.founder, v.by["m00"])); err != nil {
				c.t.Fatalf("the two active voters: %v", err)
			}
		}},
		{"certificate/stale once the electorate changes", func(c *vctx) {
			v, _ := c.world5("all", 3)
			x := v.statement()
			cert, err := v.st.ExitCertificate(x, sign(c, x, v.founder, v.by["m00"], v.by["m01"]))
			mustOK(c.t, err)
			base := v.st.Root()
			mustOK(c.t, v.apply(v.by["m02"], map[string]any{"oas": "member.leave"}, ""))
			if _, _, err := exitcert.Verify(*cert, x, v.st.Root()); err == nil {
				c.t.Fatal("a certificate verifies against a later state whose electorate changed")
			}
			if _, _, err := exitcert.Verify(*cert, x, base); err != nil {
				c.t.Fatalf("against its base: %v", err)
			}
		}},
	}
}
