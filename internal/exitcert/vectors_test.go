package exitcert

import (
	"flag"
	"slices"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/conformance"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

var update = flag.Bool("update", false, "rewrite the exit certificate vectors in conformance/ from this code")

type certVector struct {
	Name        string      `json:"name"`
	StateRoot   string      `json:"state_root"`
	Statement   Statement   `json:"statement"`
	Certificate Certificate `json:"certificate"`
	Valid       bool        `json:"valid"`
	First       int         `json:"first,omitempty"`
	Signers     int         `json:"signers,omitempty"`
}

// TestCertificateVectorsCurrent writes conformance/exit/certificates.json, exit certificates checked against a base's
// state root, valid and tampered, and fails when the file differs; -update rewrites it. The keys are fixed seeds and
// Ed25519 signatures are deterministic, so the file is too.
func TestCertificateVectorsCurrent(t *testing.T) {
	var out []certVector
	add := func(name string, e *electorate, c Certificate, x Statement, root string) {
		t.Helper()
		n1, n2, err := Verify(c, x, root)
		v := certVector{Name: name, StateRoot: root, Statement: x, Certificate: c, Valid: err == nil}
		if err == nil {
			v.First, v.Signers = n1, n2
		}
		out = append(out, v)
	}
	for _, tc := range []struct {
		name         string
		n, early, by int
	}{{"3 voters, 2 sign", 3, 0, 2}, {"10 voters, 2 of them early, 7 sign", 10, 2, 7}, {"30 voters, 20 sign", 30, 0, 20}} {
		e := newElectorate(tc.n, tc.early)
		c := e.cert(t, e.principals()[:tc.by])
		if _, _, err := Verify(c, e.x, e.root()); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		add(tc.name, e, c, e.x, e.root())
	}
	e := newElectorate(10, 2)
	all := e.principals()
	good := e.cert(t, all[:7])
	clone := func() Certificate {
		c := good
		c.Signers = make([]Signer, len(good.Signers))
		for i, s := range good.Signers {
			s.Agents = slices.Clone(s.Agents)
			c.Signers[i] = s
		}
		c.Proof = smt.MultiProof{Depths: slices.Clone(good.Proof.Depths), Hashes: slices.Clone(good.Proof.Hashes)}
		return c
	}
	bad := func(name string, change func(c *Certificate, x *Statement, root *string)) {
		c, x, root := clone(), e.x, e.root()
		change(&c, &x, &root)
		if _, _, err := Verify(c, x, root); err == nil {
			t.Fatalf("%s verified", name)
		}
		add(name, e, c, x, root)
	}
	bad("a forged signature", func(c *Certificate, _ *Statement, _ *string) {
		b := []byte(c.Signers[2].Sig)
		b[10] ^= 1
		c.Signers[2].Sig = string(b)
	})
	bad("short of two-thirds", func(c *Certificate, _ *Statement, _ *string) {
		*c = e.cert(t, all[:6])
	})
	bad("a principal twice", func(c *Certificate, _ *Statement, _ *string) {
		c.Signers = append(c.Signers, c.Signers[0])
	})
	bad("a signer outside the electorate", func(c *Certificate, _ *Statement, _ *string) {
		k := seedKey(500)
		m, _ := Sign(e.x, "agent-0500", k)
		meta, _ := m.SwarmMeta()
		sig, _ := cutHeader(meta.Sig)
		c.Signers[3] = Signer{Principal: "anon:feedfacefeedface", Agents: []Agent{{ID: "agent-0500", Key: meta.Key}},
			Sig: sig}
	})
	bad("an early agent passed off as active", func(c *Certificate, _ *Statement, _ *string) {
		for i := range c.Signers {
			if c.Signers[i].Agents[0].Early {
				c.Signers[i].Agents[0].Early = false
				return
			}
		}
		t.Fatal("no early signer")
	})
	bad("an inflated electorate", func(c *Certificate, _ *Statement, _ *string) { c.Electorate.Value.Count++ })
	bad("another statement", func(_ *Certificate, x *Statement, _ *string) { x.Target.Name = "standby-c" })
	bad("the statement of another tenure", func(c *Certificate, x *Statement, _ *string) {
		x.Tenure++
		c.Statement.Tenure++
	})
	bad("another state's root", func(_ *Certificate, _ *Statement, root *string) {
		*root = newElectorate(9, 0).root()
	})
	bad("an agent its leaf lacks", func(c *Certificate, _ *Statement, _ *string) { c.Signers[1].Agent = 1 })
	bad("a multiproof hash changed", func(c *Certificate, _ *Statement, _ *string) { c.Proof.Hashes[0][0] ^= 1 })
	bad("a signature over a message with a random id", func(c *Certificate, _ *Statement, _ *string) {
		a := c.Signers[4].Agents[0]
		m, _ := proto.NewMessage(e.x.Swarm, action{"exit.sign", e.x}, "")
		m.MessageID = "00112233445566778899aabbccddeeff"
		proto.Sign(&m, proto.Meta{Swarm: e.x.Swarm, Author: a.ID}, e.keys[a.ID])
		meta, _ := m.SwarmMeta()
		c.Signers[4].Sig, _ = cutHeader(meta.Sig)
	})
	files := map[string][]byte{"exit/certificates.json": conformance.Encode(map[string]any{"format": conformance.Format,
		"kind": "exit-certificate", "description": "Rules 5's exit certificates, each checked against the state root " +
			"its base's checkpoint names and the statement expected: valid ones with the signers each count holds " +
			"(first: those whose agent isn't early), and tampered ones.", "vectors": out})}
	if err := conformance.Sync("../../conformance", files, *update, "exit"); err != nil {
		t.Fatal(err)
	}
}
