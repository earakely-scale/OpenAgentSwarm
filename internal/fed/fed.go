// Package fed checks what a rules-6 parent swarm's rules, its members and anyone else check of a child swarm
// (docs/rules-6/federation.md): a child checkpoint under the keys the parent recorded for it, with the map proofs of
// the child's leaves its state root names; that an anchor extends the last; fork evidence; and a cross-swarm reference
// offline. Like exitcert it depends on no state machine, so a light client can run it, and it reads no clock.
package fed

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/gowebpki/jcs"
	"golang.org/x/mod/sumdb/note"
	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/smt"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// Witness is one of a child's witnesses as the parent records it.
type Witness struct {
	Name string `json:"name"`
	VKey string `json:"vkey"`
}

// Standby is one of a child's standbys as the parent records it: the key it hosts with if it takes the child over,
// and the note key it cosigns with.
type Standby struct {
	Name string `json:"name"`
	Key  string `json:"key"`
	VKey string `json:"vkey"`
}

// Keys are the keys the parent holds a child's checkpoints to: its host's, its tenure's, its witness rule and its
// standbys, as the child's state named them at the last anchor (or at its genesis, before the first).
type Keys struct {
	HostKey       string    `json:"host_key"`
	Tenure        int       `json:"tenure,omitempty"`
	Witnesses     []Witness `json:"witnesses"`
	WitnessQuorum int       `json:"witness_quorum"`
	Standbys      []Standby `json:"standbys"`
}

// WitnessRule is the witnesses' keys and how many must cosign; a quorum of 0 means all of them.
func (k Keys) WitnessRule() ([]string, int) {
	var vkeys []string
	for _, w := range k.Witnesses {
		vkeys = append(vkeys, w.VKey)
	}
	q := k.WitnessQuorum
	if q == 0 {
		q = len(vkeys)
	}
	return vkeys, q
}

func (k Keys) sameWitnesses(o Keys) bool {
	a, qa := k.WitnessRule()
	b, qb := o.WitnessRule()
	slices.Sort(a)
	slices.Sort(b)
	return qa == qb && slices.Equal(a, b)
}

// SameWitnesses says whether two keys name one witness rule: the same witnesses, by note key, and the same quorum.
func (k Keys) SameWitnesses(o Keys) bool { return k.sameWitnesses(o) }

// Same says whether two keys hold a checkpoint to the same things: host, tenure, witness rule and standbys' keys.
func (k Keys) Same(o Keys) bool {
	sb := func(k Keys) []string {
		var out []string
		for _, s := range k.Standbys {
			out = append(out, s.Key+" "+s.VKey)
		}
		slices.Sort(out)
		return out
	}
	return k.HostKey == o.HostKey && k.Tenure == o.Tenure && k.sameWitnesses(o) && slices.Equal(sb(k), sb(o))
}

// MajorityQuorum says whether any two of the rule's quorums share a witness: 2·quorum > witnesses. A parent anchors
// only children whose witness rule meets it.
func (k Keys) MajorityQuorum() bool {
	vkeys, q := k.WitnessRule()
	return len(vkeys) > 0 && 2*q > len(vkeys)
}

// Leaf is a leaf of a child's state map and its proof: Value is the leaf's JCS bytes, absent for a key the map doesn't
// hold.
type Leaf struct {
	Key   string          `json:"key"`
	Value json.RawMessage `json:"value,omitempty"`
	Proof smt.Proof       `json:"proof"`
}

// Verify checks the leaf against a state root. The value is checked in its canonical form (JCS), the form the state
// map holds, as the Python checker checks it: a reference a JSON tool reformatted still checks. In a log entry, which is
// canonical whole, the value is canonical already.
func (l Leaf) Verify(root string) error {
	h, err := smt.ParseRoot(root)
	if err != nil {
		return err
	}
	value := l.Value
	if value != nil {
		if value, err = jcs.Transform(value); err != nil {
			return fmt.Errorf("leaf %s: its value: %w", l.Key, err)
		}
	}
	if err := smt.Verify(h, l.Key, l.Value != nil, value, l.Proof); err != nil {
		return fmt.Errorf("leaf %s: %w", l.Key, err)
	}
	return nil
}

// AnchorLeaves are the child's leaves an anchor proves, in this order.
var AnchorLeaves = []string{"host_key", "tenure", "policy", "parent"}

// Checked is a child checkpoint whose signatures and leaves check out: the checkpoint, its state root, and the keys
// and parent its state names.
type Checked struct {
	Checkpoint *tlog.Checkpoint
	State      string
	Keys       Keys
	Parent     string
}

// Origin splits a checkpoint origin, <name>/s/<swarm>/<tenure>, into its parts.
func Origin(origin string) (name, swarm string, tenure int, err error) {
	name, rest, ok := strings.Cut(origin, "/s/")
	if !ok || name == "" {
		return "", "", 0, fmt.Errorf("origin %q isn't <name>/s/<swarm>/<tenure>", origin)
	}
	swarm, t, ok := strings.Cut(rest, "/")
	if !ok || swarm == "" {
		return "", "", 0, fmt.Errorf("origin %q isn't <name>/s/<swarm>/<tenure>", origin)
	}
	n, err := strconv.Atoi(t)
	if err != nil || n < 0 || strconv.Itoa(n) != t {
		return "", "", 0, fmt.Errorf("origin %q names no tenure", origin)
	}
	return name, swarm, n, nil
}

// noteText is a signed note's text, without its signature lines.
func noteText(signed []byte) (string, error) {
	i := bytes.Index(signed, []byte("\n\n"))
	if i < 0 {
		return "", errors.New("malformed signed note")
	}
	return string(signed[:i+1]), nil
}

// HostVKey is the note key a host signs a swarm's checkpoints with: its did:key's Ed25519 key under the name the
// checkpoint's origin carries.
func HostVKey(name, hostKey string) (string, error) {
	pub, err := proto.ParseDIDKey(hostKey)
	if err != nil {
		return "", err
	}
	return note.NewEd25519VerifierKey(name, pub)
}

// parseUnder parses a checkpoint of child, checks the host's signature under hostKey and its witness quorum under k,
// and returns it with the name its origin carries.
func parseUnder(signed []byte, child, hostKey string, k Keys) (*tlog.Checkpoint, string, int, error) {
	cp, name, tenure, err := parseHost(signed, child, hostKey)
	if err != nil {
		return nil, "", 0, err
	}
	vkeys, q := k.WitnessRule()
	if len(vkeys) == 0 {
		return nil, "", 0, errors.New("the child names no witnesses")
	}
	if n := tlog.Cosigners(signed, vkeys); n < q {
		return nil, "", 0, fmt.Errorf("the checkpoint carries %d of the %d witness cosignatures it needs", n, q)
	}
	return cp, name, tenure, nil
}

// parseHost parses a checkpoint of child and checks the host's signature under hostKey.
func parseHost(signed []byte, child, hostKey string) (*tlog.Checkpoint, string, int, error) {
	text, err := noteText(signed)
	if err != nil {
		return nil, "", 0, err
	}
	cp, err := tlog.ParseCheckpointText(text)
	if err != nil {
		return nil, "", 0, err
	}
	name, swarm, tenure, err := Origin(cp.Origin)
	if err != nil {
		return nil, "", 0, err
	}
	if swarm != child {
		return nil, "", 0, fmt.Errorf("the checkpoint is of swarm %s, not %s", swarm, child)
	}
	vkey, err := HostVKey(name, hostKey)
	if err != nil {
		return nil, "", 0, fmt.Errorf("host key: %w", err)
	}
	if cp, err = tlog.ParseCheckpoint(signed, vkey); err != nil {
		return nil, "", 0, err
	}
	return cp, name, tenure, nil
}

// readLeaves parses a signed checkpoint's text, its state root and the leaves an anchor proves under it (host_key,
// tenure, policy and parent, in that order), and returns the keys and parent they name. It checks no signature.
func readLeaves(signed []byte, leaves []Leaf) (state string, got Keys, parent string, err error) {
	text, err := noteText(signed)
	if err != nil {
		return "", got, "", err
	}
	cp, err := tlog.ParseCheckpointText(text)
	if err != nil {
		return "", got, "", err
	}
	if state, err = cp.StateRoot(); err != nil {
		return "", got, "", err
	}
	if state == "" {
		return "", got, "", errors.New("the checkpoint names no state root")
	}
	if len(leaves) != len(AnchorLeaves) {
		return "", got, "", fmt.Errorf("an anchor proves the leaves %s", strings.Join(AnchorLeaves, ", "))
	}
	for i, l := range leaves {
		if l.Key != AnchorLeaves[i] {
			return "", got, "", fmt.Errorf("an anchor proves the leaves %s, in order", strings.Join(AnchorLeaves, ", "))
		}
		if err := l.Verify(state); err != nil {
			return "", got, "", err
		}
	}
	var hostKey *string
	if leaves[0].Value == nil || json.Unmarshal(leaves[0].Value, &hostKey) != nil || hostKey == nil {
		return "", got, "", errors.New("the child's host_key leaf isn't a key")
	}
	got.HostKey = *hostKey
	if leaves[1].Value != nil && (json.Unmarshal(leaves[1].Value, &got.Tenure) != nil || !isCount(got.Tenure)) {
		return "", got, "", errors.New("the child's tenure leaf isn't a tenure")
	}
	var ok bool
	if got.Witnesses, got.WitnessQuorum, got.Standbys, ok = readPolicy(leaves[2].Value); !ok {
		return "", got, "", errors.New("the child's policy leaf isn't a policy")
	}
	if leaves[3].Value != nil && json.Unmarshal(leaves[3].Value, &parent) != nil {
		return "", got, "", errors.New("the child's parent leaf isn't a swarm id")
	}
	return state, got, parent, nil
}

// isCount says whether n is a count a leaf may hold: from 0 to 2^53, the integers JCS writes exactly.
func isCount(n int) bool { return n >= 0 && n <= 1<<53 }

// readPolicy reads the witnesses, witness quorum and standbys of a child's policy leaf by their exact names, as the
// rules read a cited child task and the Python checker reads every leaf: a key that names one of them only up to case,
// or under Unicode folding, is no such field, and the policy's other fields are left unread. The policy is an object;
// a field that is absent or null is empty; a witness or standby is an object, and its name and keys are strings.
func readPolicy(raw json.RawMessage) (ws []Witness, quorum int, sbs []Standby, ok bool) {
	pol, err := object(raw)
	if raw == nil || err != nil || pol == nil {
		return nil, 0, nil, false
	}
	var rawWs, rawSbs []json.RawMessage
	if fields(pol, map[string]any{"witnesses": &rawWs, "witness_quorum": &quorum, "standbys": &rawSbs}) != nil ||
		!isCount(quorum) {
		return nil, 0, nil, false
	}
	for _, r := range rawWs {
		var w Witness
		m, err := object(r)
		if err != nil || m == nil || fields(m, map[string]any{"name": &w.Name, "vkey": &w.VKey}) != nil {
			return nil, 0, nil, false
		}
		ws = append(ws, w)
	}
	for _, r := range rawSbs {
		var sb Standby
		m, err := object(r)
		if err != nil || m == nil || fields(m, map[string]any{"name": &sb.Name, "key": &sb.Key, "vkey": &sb.VKey}) != nil {
			return nil, 0, nil, false
		}
		sbs = append(sbs, sb)
	}
	return ws, quorum, sbs, true
}

// ProvedKeys is the keys a checkpoint's own leaves name, for a parent's voters to take a child's checkpoint on its own
// word (a rebind or an adoption): CheckAnchor under them then checks that the checkpoint is signed and cosigned as
// its own state says it must be.
func ProvedKeys(signed []byte, leaves []Leaf) (Keys, error) {
	_, k, _, err := readLeaves(signed, leaves)
	return k, err
}

// CheckAnchor checks a child checkpoint for an anchor under the keys the parent recorded, k: its origin names child; its
// state root's leaves (host_key, tenure, policy and parent, in that order) verify; its tenure is k's or later, and its
// host is k's host in k's tenure or, in a later one, one of k's standbys; k's witness quorum cosigns it, and the
// quorum of the witnesses its policy names too when they differ (a handover); and at least standbys of k's standbys,
// other than its host, cosign it. It returns the keys the checkpoint's state names, which the parent records next.
func CheckAnchor(child string, k Keys, standbys int, signed []byte, leaves []Leaf) (*Checked, error) {
	state, got, parent, err := readLeaves(signed, leaves)
	if err != nil {
		return nil, err
	}
	if err := hostFollows(k, got); err != nil {
		return nil, err
	}
	cp, _, tenure, err := parseUnder(signed, child, got.HostKey, k)
	if err != nil {
		return nil, err
	}
	if tenure != got.Tenure {
		return nil, fmt.Errorf("the checkpoint's origin is tenure %d and its state tenure %d", tenure, got.Tenure)
	}
	if !got.sameWitnesses(k) {
		vkeys, q := got.WitnessRule()
		if len(vkeys) == 0 {
			return nil, errors.New("the child's policy names no witnesses")
		}
		if n := tlog.Cosigners(signed, vkeys); n < q {
			return nil, fmt.Errorf("the child names new witnesses, and the checkpoint carries %d of the %d cosignatures "+
				"of theirs a handover needs", n, q)
		}
	}
	var sbs []string
	for _, sb := range k.Standbys {
		if sb.Key != got.HostKey {
			sbs = append(sbs, sb.VKey)
		}
	}
	if n := tlog.Cosigners(signed, sbs); n < standbys {
		return nil, fmt.Errorf("the checkpoint carries %d of the %d standby cosignatures an anchor needs", n, standbys)
	}
	return &Checked{Checkpoint: cp, State: state, Keys: got, Parent: parent}, nil
}

// hostFollows checks that the host and tenure a checkpoint's state names, got, follow the keys k held: k's host in
// k's tenure, or one of k's standbys in a later one.
// ErrAnotherHost is a checkpoint whose state names another host than the keys it is checked under, in their tenure.
var ErrAnotherHost = errors.New("the checkpoint's state names another host in the tenure the parent holds")

func hostFollows(k, got Keys) error {
	if got.Tenure < k.Tenure {
		return fmt.Errorf("the checkpoint's state is at tenure %d, before the %d the parent holds", got.Tenure, k.Tenure)
	}
	switch {
	case got.Tenure == k.Tenure && got.HostKey != k.HostKey:
		return ErrAnotherHost
	case got.Tenure > k.Tenure && !slices.ContainsFunc(k.Standbys, func(s Standby) bool { return s.Key == got.HostKey }):
		return errors.New("the checkpoint's state names a host that isn't one of the standbys the parent holds")
	}
	return nil
}

// CheckOwn checks a swarm's checkpoint for its own light client, a person's device reading a proposal, under the keys
// it holds, k: as CheckAnchor with no standbys for a swarm with witnesses, and on its host's signature alone for a
// swarm with none, which is all such a swarm's checkpoints carry (the witnesses its state names since, if any, must
// cosign).
func CheckOwn(swarm string, k Keys, signed []byte, leaves []Leaf) (*Checked, error) {
	if vkeys, _ := k.WitnessRule(); len(vkeys) > 0 {
		return CheckAnchor(swarm, k, 0, signed, leaves)
	}
	state, got, parent, err := readLeaves(signed, leaves)
	if err != nil {
		return nil, err
	}
	if err := hostFollows(k, got); err != nil {
		return nil, err
	}
	cp, _, tenure, err := parseHost(signed, swarm, got.HostKey)
	if err != nil {
		return nil, err
	}
	if tenure != got.Tenure {
		return nil, fmt.Errorf("the checkpoint's origin is tenure %d and its state tenure %d", tenure, got.Tenure)
	}
	if vkeys, q := got.WitnessRule(); len(vkeys) > 0 {
		if n := tlog.Cosigners(signed, vkeys); n < q {
			return nil, fmt.Errorf("the swarm names witnesses, and the checkpoint carries %d of the %d cosignatures "+
				"of theirs it needs", n, q)
		}
	}
	return &Checked{Checkpoint: cp, State: state, Keys: got, Parent: parent}, nil
}

// DecodeProof reads a consistency proof's base64 hashes.
func DecodeProof(hashes []string) (sumtlog.TreeProof, error) {
	var p sumtlog.TreeProof
	for _, s := range hashes {
		h, err := tlog.ParseHash(s)
		if err != nil {
			return nil, err
		}
		p = append(p, h)
	}
	return p, nil
}

// EncodeProof writes a consistency proof's hashes in base64.
func EncodeProof(p sumtlog.TreeProof) []string {
	out := make([]string, len(p))
	for i, h := range p {
		out[i] = base64.StdEncoding.EncodeToString(h[:])
	}
	return out
}

// Extends checks that a checkpoint extends the last anchor (oldSize, oldRoot) by its consistency proof; any checkpoint
// extends a size of 0.
func Extends(oldSize int64, oldRoot sumtlog.Hash, cp *tlog.Checkpoint, proof []string) error {
	if oldSize == 0 {
		return nil
	}
	if cp.Size <= oldSize {
		return fmt.Errorf("an anchor must be past size %d, not %d", oldSize, cp.Size)
	}
	p, err := DecodeProof(proof)
	if err != nil {
		return err
	}
	if err := tlog.CheckConsistency(p, cp.Size, cp.Root, oldSize, oldRoot); err != nil {
		return fmt.Errorf("the checkpoint doesn't extend the last anchor: %w", err)
	}
	return nil
}

// CheckFork checks fork evidence: two checkpoints of child's tenure under k (its host's signature and witness quorum)
// that no consistency proof joins. With a the smaller (or equal) size, they are a fork when the sizes are equal and the
// roots differ, or when proof, an RFC 6962 consistency proof from a's size to b's whose first hash is the subtree at
// a's size even where that size is a power of two (ForkProof), yields b's root and another root than a's at a's size.
func CheckFork(child string, k Keys, a, b []byte, proof []string) error {
	ca, _, ta, err := parseUnder(a, child, k.HostKey, k)
	if err != nil {
		return fmt.Errorf("first checkpoint: %w", err)
	}
	cb, _, tb, err := parseUnder(b, child, k.HostKey, k)
	if err != nil {
		return fmt.Errorf("second checkpoint: %w", err)
	}
	if ta != k.Tenure || tb != k.Tenure {
		return fmt.Errorf("fork evidence is of tenure %d, the one the parent holds", k.Tenure)
	}
	if ca.Size > cb.Size {
		ca, cb = cb, ca
	}
	if ca.Size == cb.Size {
		if ca.Root == cb.Root {
			return errors.New("the checkpoints agree")
		}
		return nil
	}
	p, err := DecodeProof(proof)
	if err != nil {
		return err
	}
	old, root, err := roots(p, ca.Size, cb.Size)
	if err != nil {
		return err
	}
	if root != cb.Root {
		return errors.New("the proof doesn't yield the larger checkpoint's root")
	}
	if old == ca.Root {
		return errors.New("the larger checkpoint extends the smaller")
	}
	return nil
}

// Fork is a child.fork's evidence: two checkpoints of one tenure of the child that no consistency proof joins, and the
// proof from the smaller's size in the larger's history (fed.CheckFork).
type Fork struct {
	Child       string   `json:"child"`
	A           string   `json:"a"`
	B           string   `json:"b"`
	Consistency []string `json:"consistency,omitempty"`
}

// BuildFork makes fork evidence from a checkpoint the parent anchored and a final checkpoint at least as large of
// another history, whose tree r reads: what a child's replica holds when its parent anchored a root its entries don't
// give. It checks the evidence as the parent's rules will.
func BuildFork(child string, k Keys, anchored, own []byte, r sumtlog.HashReader) (*Fork, error) {
	ca, _, _, err := parseUnder(anchored, child, k.HostKey, k)
	if err != nil {
		return nil, fmt.Errorf("the anchored checkpoint: %w", err)
	}
	cb, _, _, err := parseUnder(own, child, k.HostKey, k)
	if err != nil {
		return nil, fmt.Errorf("this replica's checkpoint: %w", err)
	}
	if cb.Size < ca.Size {
		return nil, fmt.Errorf("this replica's checkpoint, at %d, is below the anchored one at %d", cb.Size, ca.Size)
	}
	f := &Fork{Child: child, A: string(anchored), B: string(own)}
	if cb.Size > ca.Size {
		p, err := ForkProof(ca.Size, cb.Size, r)
		if err != nil {
			return nil, err
		}
		f.Consistency = EncodeProof(p)
	}
	if err := CheckFork(child, k, anchored, own, f.Consistency); err != nil {
		return nil, err
	}
	return f, nil
}

// roots runs RFC 9162's consistency verification (2.1.4.2) from size m to n over a path whose first hash is the
// subtree at m, and returns the two roots it computes.
func roots(path sumtlog.TreeProof, m, n int64) (old, root sumtlog.Hash, err error) {
	if m <= 0 || m >= n || len(path) == 0 {
		return old, root, errors.New("malformed consistency proof")
	}
	fn, sn := m-1, n-1
	for fn&1 == 1 {
		fn, sn = fn>>1, sn>>1
	}
	fr, sr := path[0], path[0]
	for _, c := range path[1:] {
		if sn == 0 {
			return old, root, errors.New("malformed consistency proof")
		}
		if fn&1 == 1 || fn == sn {
			fr, sr = node(c, fr), node(c, sr)
			if fn&1 == 0 {
				for fn&1 == 0 && fn != 0 {
					fn, sn = fn>>1, sn>>1
				}
			}
		} else {
			sr = node(sr, c)
		}
		fn, sn = fn>>1, sn>>1
	}
	if sn != 0 {
		return old, root, errors.New("malformed consistency proof")
	}
	return fr, sr, nil
}

func node(l, r sumtlog.Hash) sumtlog.Hash {
	var b [65]byte
	b[0] = 1
	copy(b[1:], l[:])
	copy(b[33:], r[:])
	return sha256.Sum256(b[:])
}

// ForkProof is the path CheckFork takes from size m to n of a tree: its consistency proof, with the subtree at m put
// first where m is a power of two (RFC 9162 leaves it out there, since a verifier of consistency holds it).
func ForkProof(m, n int64, r sumtlog.HashReader) (sumtlog.TreeProof, error) {
	p, err := sumtlog.ProveTree(n, m, r)
	if err != nil {
		return nil, err
	}
	if m&(m-1) == 0 {
		h, err := sumtlog.TreeHash(m, r)
		if err != nil {
			return nil, err
		}
		p = append(sumtlog.TreeProof{h}, p...)
	}
	return p, nil
}

// MergeLines adds to a signed note the signature lines of each copy of the same note text that it lacks, one line per
// key name and key ID: a standby's copy of a checkpoint and a member's carry the same host and witness lines in any
// order, so neither need extend the other's bytes.
func MergeLines(signed []byte, copies ...[]byte) []byte {
	text, err := noteText(signed)
	if err != nil {
		return signed
	}
	out := append([]byte(nil), signed...)
	have := map[string]bool{}
	key := func(line string) string {
		name, rest, _ := strings.Cut(strings.TrimPrefix(line, "— "), " ")
		sig, err := base64.StdEncoding.DecodeString(rest)
		if err != nil || len(sig) < 4 {
			return ""
		}
		return name + " " + string(sig[:4])
	}
	lines := func(b []byte) []string {
		return strings.SplitAfter(strings.TrimSuffix(string(b[len(text)+1:]), "\n"), "\n")
	}
	for _, l := range lines(signed) {
		have[key(strings.TrimSuffix(l, "\n"))] = true
	}
	for _, c := range copies {
		if t, err := noteText(c); err != nil || t != text {
			continue
		}
		for _, l := range lines(c) {
			l = strings.TrimSuffix(l, "\n")
			if k := key(l); k != "" && strings.HasPrefix(l, "— ") && !have[k] {
				have[k] = true
				out = append(out, l+"\n"...)
			}
		}
	}
	return out
}
