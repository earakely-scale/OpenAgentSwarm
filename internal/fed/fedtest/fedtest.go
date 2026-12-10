// Package fedtest builds child swarms' checkpoints and leaves for tests of rules-6 federation: a log of made-up
// entries, a state map with the leaves an anchor proves and any others a test sets, a host, witnesses and standbys
// that sign deterministically.
package fedtest

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"time"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/fed"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Signer is a key with the name it signs notes under.
type Signer struct {
	Name string
	Priv ed25519.PrivateKey
}

// DIDKey is the signer's did:key.
func (s Signer) DIDKey() string { return proto.DIDKey(s.Priv.Public().(ed25519.PublicKey)) }

// NoteVKey is the signer's plain note key.
func (s Signer) NoteVKey() string {
	v, err := fed.HostVKey(s.Name, s.DIDKey())
	if err != nil {
		panic(err)
	}
	return v
}

// CosignVKey is the signer's cosignature/v1 key.
func (s Signer) CosignVKey() string {
	c, err := tlog.NewCosigner(s.Name, s.Priv)
	if err != nil {
		panic(err)
	}
	return c.VKey
}

// Key derives a signer from a seed string, so tests and vectors sign the same bytes every run.
func Key(name, seed string) Signer {
	h := sha256.Sum256([]byte("fedtest\n" + seed))
	return Signer{Name: name, Priv: ed25519.NewKeyFromSeed(h[:])}
}

// Child is a made-up child swarm: its log, its state map, and its signers.
type Child struct {
	Swarm     string
	Host      Signer
	Tenure    int
	Witnesses []Signer
	Quorum    int
	Standbys  []Signer
	Parent    string
	Log       sumtlog.HashReaderFunc
	hashes    []sumtlog.Hash
	size      int64
	State     smt.Tree
	// At is the cosignatures' timestamp.
	At int64
}

// New starts a child of parent with a host, n witnesses of which quorum must cosign, and m standbys.
func New(swarm, parent, seed string, n, quorum, m int) *Child {
	c := &Child{Swarm: swarm, Parent: parent, Host: Key("host.example", seed+"/host"), Quorum: quorum, At: 1700000000}
	for i := range n {
		c.Witnesses = append(c.Witnesses, Key(fmt.Sprintf("w%d.example", i+1), fmt.Sprintf("%s/w%d", seed, i)))
	}
	for i := range m {
		c.Standbys = append(c.Standbys, Key(fmt.Sprintf("s%d.example", i+1), fmt.Sprintf("%s/s%d", seed, i)))
	}
	c.Log = func(idx []int64) ([]sumtlog.Hash, error) {
		out := make([]sumtlog.Hash, len(idx))
		for i, x := range idx {
			out[i] = c.hashes[x]
		}
		return out, nil
	}
	c.Sync()
	return c
}

// Keys are the child's keys as a parent records them.
func (c *Child) Keys() fed.Keys {
	k := fed.Keys{HostKey: c.Host.DIDKey(), Tenure: c.Tenure, WitnessQuorum: c.Quorum}
	for _, w := range c.Witnesses {
		k.Witnesses = append(k.Witnesses, fed.Witness{Name: w.Name, VKey: w.CosignVKey()})
	}
	for _, s := range c.Standbys {
		k.Standbys = append(k.Standbys, fed.Standby{Name: s.Name, Key: s.DIDKey(), VKey: s.NoteVKey()})
	}
	return k
}

// Policy is the child's policy leaf: its standbys, witnesses and quorum, as a swarm's policy writes them.
func (c *Child) Policy() []byte {
	type standby struct {
		Name string `json:"name"`
		URL  string `json:"url"`
		Key  string `json:"key"`
		VKey string `json:"vkey"`
	}
	type witness struct {
		Name string `json:"name"`
		URL  string `json:"url"`
		VKey string `json:"vkey"`
	}
	p := struct {
		Listed    bool      `json:"listed"`
		Standbys  []standby `json:"standbys,omitempty"`
		Witnesses []witness `json:"witnesses,omitempty"`
		Quorum    int       `json:"witness_quorum,omitempty"`
	}{Quorum: c.Quorum}
	for _, s := range c.Standbys {
		p.Standbys = append(p.Standbys, standby{s.Name, "https://" + s.Name, s.DIDKey(), s.NoteVKey()})
	}
	for _, w := range c.Witnesses {
		p.Witnesses = append(p.Witnesses, witness{w.Name, "https://" + w.Name, w.CosignVKey()})
	}
	return canonical(p)
}

func canonical(v any) []byte {
	b, err := proto.Canonical(v)
	if err != nil {
		panic(err)
	}
	return b
}

// Sync writes the leaves an anchor proves from the child's fields into its state map.
func (c *Child) Sync() {
	c.State.Set("host_key", canonical(c.Host.DIDKey()))
	if c.Tenure > 0 {
		c.State.Set("tenure", canonical(c.Tenure))
	} else {
		c.State.Delete("tenure")
	}
	c.State.Set("policy", c.Policy())
	if c.Parent != "" {
		c.State.Set("parent", canonical(c.Parent))
	} else {
		c.State.Delete("parent")
	}
}

// Append logs n made-up entries, each named by tag and its index.
func (c *Child) Append(tag string, n int) {
	for range n {
		leaf := sha256.Sum256(fmt.Appendf(nil, "%s %d", tag, c.size))
		hs, err := sumtlog.StoredHashes(c.size, leaf[:], c.Log)
		if err != nil {
			panic(err)
		}
		c.hashes = append(c.hashes, hs...)
		c.size++
	}
}

// Size is the log's size.
func (c *Child) Size() int64 { return c.size }

// Root is the log's root at size n.
func (c *Child) Root(n int64) sumtlog.Hash {
	h, err := sumtlog.TreeHash(n, c.Log)
	if err != nil {
		panic(err)
	}
	return h
}

// StateRoot is the state map's root.
func (c *Child) StateRoot() string { return smt.FormatRoot(c.State.Root()) }

// Checkpoint is the child's host's checkpoint of its log now, with the state map's root, cosigned by its first
// witnesses witnesses and first standbys standbys.
func (c *Child) Checkpoint(witnesses, standbys int) []byte {
	host, err := tlog.NewSigner(c.Host.Name, c.Host.Priv)
	if err != nil {
		panic(err)
	}
	origin := fmt.Sprintf("%s/s/%s/%d", c.Host.Name, c.Swarm, c.Tenure)
	signed, err := host.CheckpointWith(origin, c.size, c.Root(c.size), []string{tlog.StateLine(c.StateRoot())})
	if err != nil {
		panic(err)
	}
	for _, w := range c.Witnesses[:witnesses] {
		cs, err := tlog.NewCosigner(w.Name, w.Priv)
		if err != nil {
			panic(err)
		}
		cs.Now = func() time.Time { return time.Unix(c.At, 0) }
		if signed, err = cs.Cosign(signed); err != nil {
			panic(err)
		}
	}
	for _, s := range c.Standbys[:standbys] {
		sb, err := tlog.NewSigner(s.Name, s.Priv)
		if err != nil {
			panic(err)
		}
		if signed, err = sb.Cosign(signed); err != nil {
			panic(err)
		}
	}
	return signed
}

// Leaves proves keys in the state map.
func (c *Child) Leaves(keys ...string) []fed.Leaf {
	var out []fed.Leaf
	for _, k := range keys {
		v, found, p := c.State.Prove(k)
		l := fed.Leaf{Key: k, Proof: p}
		if found {
			l.Value = json.RawMessage(v)
		}
		out = append(out, l)
	}
	return out
}

// AnchorLeaves proves the leaves an anchor carries.
func (c *Child) AnchorLeaves() []fed.Leaf { return c.Leaves(fed.AnchorLeaves...) }

// Consistency is the consistency proof from size m to the log's size, in base64; none from 0 or from the log's size
// or past it.
func (c *Child) Consistency(m int64) []string {
	if m == 0 || m >= c.size {
		return nil
	}
	p, err := sumtlog.ProveTree(c.size, m, c.Log)
	if err != nil {
		panic(err)
	}
	return fed.EncodeProof(p)
}

// Truncate cuts the log back to its first n entries, as an exit to a standby from a base of n does.
func (c *Child) Truncate(n int64) {
	if n >= c.size {
		return
	}
	c.hashes = c.hashes[:sumtlog.StoredHashCount(n)]
	c.size = n
}
