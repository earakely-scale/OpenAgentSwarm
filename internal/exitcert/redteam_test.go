package exitcert

import (
	"crypto/ed25519"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
)

// TestVerifyRefusesForgedCertificates tries each way the red team found to dress up a certificate
// (docs/rules-5/red-team-hosting.md): every one is refused, and none costs a signature check it shouldn't.
func TestVerifyRefusesForgedCertificates(t *testing.T) {
	e := newElectorate(30, 3)
	all := e.principals()
	good := e.cert(t, all[:20])
	if _, _, err := Verify(good, e.x, e.root()); err != nil {
		t.Fatal(err)
	}
	clone := func() Certificate {
		c := good
		c.Signers = slices.Clone(good.Signers)
		for i := range c.Signers {
			c.Signers[i].Agents = slices.Clone(c.Signers[i].Agents)
		}
		c.Proof.Depths, c.Proof.Hashes = slices.Clone(good.Proof.Depths), slices.Clone(good.Proof.Hashes)
		return c
	}
	// stranger is a principal, agent and key the base's electorate doesn't hold: a member who isn't a voter, left, was
	// removed, is custodial or dormant, or never joined.
	strangerKey := seedKey(424242)
	stranger := []Agent{{ID: "mallory", Key: proto.DIDKey(strangerKey.Public().(ed25519.PublicKey))}}
	strangerSig := func() string {
		m, err := Sign(e.x, "mallory", strangerKey)
		if err != nil {
			t.Fatal(err)
		}
		sig, _ := Signature(m, e.x)
		return sig
	}()

	cases := []struct {
		name, want string
		forge      func() (Certificate, Statement, string)
	}{
		{"another swarm's statement", "another statement", func() (Certificate, Statement, string) {
			x := e.x
			x.Swarm = "oas1" + strings.Repeat("b", 52)
			return good, x, e.root()
		}},
		{"another tenure", "another statement", func() (Certificate, Statement, string) {
			x := e.x
			x.Tenure++
			return good, x, e.root()
		}},
		{"another base", "another statement", func() (Certificate, Statement, string) {
			x := e.x
			x.BaseSize++
			return good, x, e.root()
		}},
		{"a statement edited to match", "signature", func() (Certificate, Statement, string) {
			c := clone()
			c.Statement.Tenure++
			return c, c.Statement, e.root()
		}},
		{"a stale electorate: the summary of another state", "doesn't verify against the base's state root",
			func() (Certificate, Statement, string) {
				stale := newElectorate(31, 3) // one voter more, as before a removal
				c := clone()
				_, _, p := stale.outer.Prove(SummaryKey)
				c.Electorate = SummaryLeaf{Value: stale.sum, Proof: p}
				return c, e.x, e.root()
			}},
		{"a summary whose counts were edited", "doesn't verify against the base's state root",
			func() (Certificate, Statement, string) {
				c := clone()
				c.Electorate.Value.Count, c.Electorate.Value.Active = 21, 18
				return c, e.x, e.root()
			}},
		{"counts that don't hold together", "don't hold together", func() (Certificate, Statement, string) {
			c := clone()
			c.Electorate.Value.Active = c.Electorate.Value.Count + 1
			return c, e.x, e.root()
		}},
		{"one principal listed twice", "signs twice", func() (Certificate, Statement, string) {
			c := clone()
			c.Signers[5] = c.Signers[4]
			return c, e.x, e.root()
		}},
		{"a signer outside the electorate", "aren't all in the electorate", func() (Certificate, Statement, string) {
			c := clone()
			c.Signers[0] = Signer{Principal: "anon:mallory", Agents: stranger, Sig: strangerSig}
			return c, e.x, e.root()
		}},
		{"a stranger's agent added to a voter's leaf", "aren't all in the electorate",
			func() (Certificate, Statement, string) {
				c := clone()
				c.Signers[0].Agents = append(c.Signers[0].Agents, stranger[0])
				c.Signers[0].Agent, c.Signers[0].Sig = 1, strangerSig
				return c, e.x, e.root()
			}},
		{"an early agent claimed active", "aren't all in the electorate", func() (Certificate, Statement, string) {
			c := clone()
			for i := range c.Signers {
				c.Signers[i].Agents[0].Early = false
			}
			return c, e.x, e.root()
		}},
		{"a key rotated after the base", "aren't all in the electorate", func() (Certificate, Statement, string) {
			c := clone()
			k := seedKey(777)
			id := c.Signers[2].Agents[0].ID
			c.Signers[2].Agents[0].Key = proto.DIDKey(k.Public().(ed25519.PublicKey))
			m, _ := Sign(e.x, id, k)
			c.Signers[2].Sig, _ = Signature(m, e.x)
			return c, e.x, e.root()
		}},
		{"an agent index past the leaf", "agent 1 of 1", func() (Certificate, Statement, string) {
			c := clone()
			c.Signers[0].Agent = 1
			return c, e.x, e.root()
		}},
		{"a negative agent index", "agent -1 of 1", func() (Certificate, Statement, string) {
			c := clone()
			c.Signers[0].Agent = -1
			return c, e.x, e.root()
		}},
		{"more signers than the electorate", "signers of an electorate of 30", func() (Certificate, Statement, string) {
			c := clone()
			for len(c.Signers) <= 30 {
				c.Signers = append(c.Signers, c.Signers[0])
			}
			return c, e.x, e.root()
		}},
		{"a multiproof with a hash too many", "left over", func() (Certificate, Statement, string) {
			c := clone()
			c.Proof.Hashes = append(c.Proof.Hashes, smt.Empty)
			return c, e.x, e.root()
		}},
		{"a multiproof with a leaf off its path", "depth", func() (Certificate, Statement, string) {
			c := clone()
			c.Proof.Depths[0] = smt.MaxDepth + 1
			return c, e.x, e.root()
		}},
		{"a garbled signature", "signature", func() (Certificate, Statement, string) {
			c := clone()
			c.Signers[7].Sig = "AAAA"
			return c, e.x, e.root()
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, x, root := tc.forge()
			if _, _, err := Verify(c, x, root); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error with %q", err, tc.want)
			}
		})
	}
}

// TestVerifyShortCertificateCostsNoSignature checks that a certificate short of the rule, however many signers it
// lists, is refused before any signature or hash is checked: what a relay spends on one is its JSON decode.
func TestVerifyShortCertificateCostsNoSignature(t *testing.T) {
	e := newElectorate(2500, 0)
	all := e.principals()
	c := e.cert(t, all[:1666]) // one short of two-thirds
	start := time.Now()
	for i := 0; i < 100; i++ {
		if _, _, err := Verify(c, e.x, e.root()); err == nil || !strings.Contains(err.Error(), "two-thirds") {
			t.Fatalf("1,666 of 2,500: %v", err)
		}
	}
	d := time.Since(start) / 100
	if d > 5*time.Millisecond {
		t.Fatalf("a short certificate of 1,666 signers took %v to refuse", d)
	}
	t.Logf("a short certificate of 1,666 signers is refused in %v", d)
}
