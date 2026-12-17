package conformance

import (
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"math"
	"math/big"
	"math/rand/v2"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gowebpki/jcs"
	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// TestVectorsCurrent writes the wire and log vectors in conformance/ from this code and fails if the files differ;
// with -update it rewrites them. Every expected outcome in them is what this code computes.

var update = flag.Bool("update", false, "rewrite the wire and log vectors in conformance/ from this code")

const root = "../../conformance"

func TestVectorsCurrent(t *testing.T) {
	files := map[string][]byte{}
	add := func(name, kind, desc string, vectors any, extra ...any) {
		f := map[string]any{"format": Format, "kind": kind, "description": desc, "vectors": vectors}
		for i := 0; i+1 < len(extra); i += 2 {
			f[extra[i].(string)] = extra[i+1]
		}
		files[name] = Encode(f)
	}
	add("wire/jcs.json", "jcs", "JSON texts and their RFC 8785 canonical form, or an error for a text JCS refuses.",
		jcsVectors(t))
	add("wire/jcs-numbers.json", "jcs-number", "IEEE 754 doubles, by their bits, and the ECMAScript form RFC 8785 "+
		"writes them in; NaN and the infinities are errors.", numberVectors(t))
	add("wire/did-key.json", "did-key", "Ed25519 public keys and their did:key ids, and ids that aren't Ed25519 "+
		"did:keys.", didVectors())
	add("wire/ed25519.json", "ed25519", "Ed25519 (RFC 8032) signatures from seeds, and signatures that must not "+
		"verify.", ed25519Vectors())
	add("wire/message-ids.json", "message-id", "Messages as JSON in any form, their canonical bytes (the log "+
		"entry) and their id, the SHA-256 of those bytes.", messageIDVectors(t))
	add("wire/swarm-ids.json", "swarm-id", "Genesis messages, their ids and the swarm ids derived from them.",
		swarmIDVectors(t))
	add("wire/message-signatures.json", "message-signature", "Signed messages and whether the detached JWS in "+
		"their swarm metadata verifies; valid ones carry the payload it signs.", signatureVectors(t))
	add("log/hashes.json", "rfc6962-hash", "RFC 6962 leaf and node hashes, and the roots of every prefix of a "+
		"list of leaves.", hashVectors())
	add("log/inclusion.json", "inclusion-proof", "Inclusion proofs of a leaf at an index in a tree of a size "+
		"and root, valid and tampered.", inclusionVectors(t))
	add("log/consistency.json", "consistency-proof", "Consistency proofs between two tree sizes and roots, "+
		"valid and tampered.", consistencyVectors(t))
	add("log/checkpoints.json", "checkpoint", "Signed-note checkpoints, checked against the host's key and any "+
		"witness keys: valid ones with what they say, others with why not.", checkpointVectors(t))
	add("log/cosignatures.json", "cosignature", "Verifier keys, cosignature/v1 signed messages, and how many of "+
		"a list of witness keys cosigned a checkpoint.", cosignatureVectors(t))
	leaves, tiles := tileVectors(t)
	add("log/tiles.json", "tile", "c2sp.org/tlog-tiles paths, and the tiles and entry bundles of a log of the "+
		"given leaves.", tiles, "leaves", leaves)
	if err := Sync(root, files, *update, "log"); err != nil {
		t.Fatal(err)
	}
}

// key is a fixed Ed25519 key for name, so the vectors come out the same every time.
func key(name string) ed25519.PrivateKey {
	seed := sha256.Sum256([]byte("oas-conformance/" + name))
	return ed25519.NewKeyFromSeed(seed[:])
}

func pub(k ed25519.PrivateKey) ed25519.PublicKey { return k.Public().(ed25519.PublicKey) }

func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// JCS

type jcsVector struct {
	Name     string `json:"name"`
	Input    string `json:"input,omitempty"`
	InputHex string `json:"input_hex,omitempty"`
	Output   string `json:"output,omitempty"`
	Error    string `json:"error,omitempty"`
}

func jcsVectors(t *testing.T) []jcsVector {
	// The inputs write each JSON escape of a code unit with %u in place of its backslash and u.
	cases := []struct{ name, in string }{
		{"rfc8785 3.2.2 example", `{"numbers": [333333333.33333329, 1E30, 4.50, 2e-3, 0.000000000000000000000000001], ` +
			`"string": "%u20ac$%u000F%u000aA'%u0042%u0022%u005c\\\"\/", "literals": [null, true, false]}`},
		{"rfc8785 3.2.3 sorting", `{"%u20ac": "Euro Sign", "\r": "Carriage Return", "%ufb33": "Hebrew Letter Dalet ` +
			`With Dagesh", "1": "One", "%ud83d%ude00": "Emoji: Grinning Face", "%u0080": "Control", "%u00f6": ` +
			`"Latin Small Letter O With Diaeresis"}`},
		{"empty object", `{}`},
		{"empty array", `[ ]`},
		{"whitespace", " \t\r\n{ \"b\" : [ 1 , 2 ] ,\n\"a\" : { } }\n "},
		{"nested", `{"z":{"b":[{"d":1,"c":2}],"a":null},"a":[[],[{}]]}`},
		{"keys by UTF-16 code units, not code points", `{"%ud83d%ude00":1,"%uffff":2,"%ue000":3,"%u00e9":4,"z":5}`},
		{"string escapes", `["\b\f\n\r\t", "%u0000%u0001%u001f", "%u007f", "\/", "\"\\", "%u0041%u00e9"]`},
		{"non-ASCII stays literal", `["é✓𝄞", "%u00e9%u2713%ud834%udd1e", "%u2028%u2029", "<>&", "%u003c%u003e%u0026"]`},
		{"integers", `[0, -0, 1, -1, 9007199254740991, 9007199254740992, 9007199254740993, 1000000, 100]`},
		{"decimals and exponents", `[1.0, 1.5e1, 0.1, 1e21, 1e20, 1e-6, 1e-7, 123e-2, -1.5e300, 5E-324, 2.5e+5]`},
		{"big integer rounds as a double", `[123456789012345678901234567890]`},
		{"literals", `[true,false,null]`},
		{"top-level string", `"x"`},
		{"top-level number", `1.50`},
		{"a message", `{"role":"ROLE_USER","messageId":"00","parts":[{"text":"hi %u003cb%u003e"}],` +
			`"extensions":["https://github.com/earakely-scale/OpenAgentSwarm/ext/swarm/v1"],"metadata":{}}`},
		{"duplicate key", `{"a":1,"a":2}`},
		{"duplicate key after unescaping", `{"a":1,"%u0061":2}`},
		{"a challenge naming its log twice", `{"oas":"task.challenge","log":{"digest":"sha256:` +
			strings.Repeat("ab", 32) + `"},"log":{}}`},
		{"lone high surrogate", `["%ud800"]`},
		{"lone low surrogate", `["%udc00"]`},
		{"high surrogate then not a low one", `["%ud800%u0041"]`},
		{"trailing comma", `[1,2,]`},
		{"leading zero", `[01]`},
		{"NaN", `[NaN]`},
		{"number out of range", `[1e400]`},
		{"single quotes", `{'a':1}`},
		{"unterminated", `{"a":1`},
		{"trailing data", `{"a":1}x`},
		{"bad escape", `["\x"]`},
	}
	var out []jcsVector
	for _, c := range cases {
		out = append(out, jcsCase(c.name, []byte(strings.ReplaceAll(c.in, "%u", `\u`))))
	}
	for _, c := range []struct {
		name string
		in   []byte
	}{
		{"invalid UTF-8 in a string", []byte("[\"a\xffb\"]")},
		{"overlong UTF-8", []byte("[\"\xc0\xaf\"]")},
		{"UTF-8 surrogate", []byte("[\"\xed\xa0\x80\"]")},
	} {
		v := jcsCase(c.name, c.in)
		v.Input, v.InputHex = "", hex.EncodeToString(c.in)
		out = append(out, v)
	}
	for _, v := range out {
		if v.Error == "" && v.Output == "" {
			t.Fatalf("jcs %s: no output", v.Name)
		}
	}
	return out
}

func jcsCase(name string, in []byte) jcsVector {
	v := jcsVector{Name: name, Input: string(in)}
	out, err := jcs.Transform(in)
	if err != nil {
		v.Error = err.Error()
	} else {
		v.Output = string(out)
	}
	return v
}

type numberVector struct {
	Bits   string `json:"bits"`
	Output string `json:"output,omitempty"`
	Error  string `json:"error,omitempty"`
}

func numberVectors(t *testing.T) []numberVector {
	// RFC 8785 appendix B, with the form it gives each.
	rfc := []struct{ bits, want string }{
		{"0000000000000000", "0"}, {"8000000000000000", "0"}, {"0000000000000001", "5e-324"},
		{"8000000000000001", "-5e-324"}, {"7fefffffffffffff", "1.7976931348623157e+308"},
		{"ffefffffffffffff", "-1.7976931348623157e+308"}, {"4340000000000000", "9007199254740992"},
		{"c340000000000000", "-9007199254740992"}, {"4430000000000000", "295147905179352830000"},
		{"7fffffffffffffff", ""}, {"7ff0000000000000", ""}, {"44b52d02c7e14af5", "9.999999999999997e+22"},
		{"44b52d02c7e14af6", "1e+23"}, {"44b52d02c7e14af7", "1.0000000000000001e+23"},
		{"444b1ae4d6e2ef4e", "999999999999999700000"}, {"444b1ae4d6e2ef4f", "999999999999999900000"},
		{"444b1ae4d6e2ef50", "1e+21"}, {"3eb0c6f7a0b5ed8c", "9.999999999999997e-7"},
		{"3eb0c6f7a0b5ed8d", "0.000001"}, {"41b3de4355555553", "333333333.3333332"},
		{"41b3de4355555554", "333333333.33333325"}, {"41b3de4355555555", "333333333.3333333"},
		{"41b3de4355555556", "333333333.3333334"}, {"41b3de4355555557", "333333333.33333343"},
		{"becbf647612f3696", "-0.0000033333333333333333"}, {"43143ff3c1cb0959", "1424953923781206.2"},
	}
	var out []numberVector
	for _, c := range rfc {
		v := numberVector{Bits: c.bits}
		b, _ := hex.DecodeString(c.bits)
		s, err := jcs.NumberToJSON(math.Float64frombits(binary.BigEndian.Uint64(b)))
		if err != nil {
			v.Error = err.Error()
		} else {
			v.Output = s
		}
		if v.Output != c.want || (c.want == "") != (err != nil) {
			t.Fatalf("JCS writes %s as %q (%v); RFC 8785 says %q", c.bits, s, err, c.want)
		}
		out = append(out, v)
	}
	r := rand.New(rand.NewPCG(8785, 1))
	for len(out) < 300 {
		var f float64
		switch len(out) % 4 {
		case 0: // any bits
			f = math.Float64frombits(r.Uint64())
		case 1: // around the boundaries of the plain form
			f, _ = strconv.ParseFloat(fmt.Sprintf("%d.%de%d", 1+r.IntN(9), r.Int64N(1e16), r.IntN(50)-25), 64)
		case 2: // integers
			f = float64(r.Int64N(1<<62)) / float64(int64(1)<<r.IntN(60))
		case 3: // short decimals
			f, _ = strconv.ParseFloat(fmt.Sprintf("%de-%d", r.IntN(2000000)-1000000, r.IntN(12)), 64)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			continue
		}
		s, err := jcs.NumberToJSON(f)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, numberVector{Bits: fmt.Sprintf("%016x", math.Float64bits(f)), Output: s})
	}
	return out
}

// did:key and Ed25519

type didVector struct {
	PublicKey string `json:"public_key,omitempty"`
	DID       string `json:"did"`
	Error     string `json:"error,omitempty"`
}

func didVectors() []didVector {
	var out []didVector
	for _, name := range []string{"alice", "bob", "carol", "host", "standby"} {
		p := pub(key(name))
		out = append(out, didVector{PublicKey: hex.EncodeToString(p), DID: proto.DIDKey(p)})
	}
	zero := make([]byte, 32)
	out = append(out, didVector{PublicKey: hex.EncodeToString(zero), DID: proto.DIDKey(zero)})
	b58 := func(prefix []byte, n int) string {
		raw := append(append([]byte{}, prefix...), make([]byte, n)...)
		copy(raw[len(prefix):], pub(key("alice")))
		return "did:key:z" + base58(raw)
	}
	for _, d := range []string{
		b58([]byte{0xed, 0x01}, 31),
		b58([]byte{0xed, 0x01}, 33),
		b58([]byte{0xec, 0x01}, 32),
		b58([]byte{0xed}, 32),
		b58([]byte{0x01, 0xed}, 32),
		"did:key:f" + hex.EncodeToString(append([]byte{0xed, 0x01}, pub(key("alice"))...)),
		"did:key:z6Mk0OIl",
		"did:key:z",
		"did:web:example.com",
		"",
	} {
		_, err := proto.ParseDIDKey(d)
		if err == nil {
			panic("expected an error for " + d)
		}
		out = append(out, didVector{DID: d, Error: err.Error()})
	}
	return out
}

func base58(b []byte) string {
	const alphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"
	x := new(big.Int).SetBytes(b)
	var out []byte
	mod := new(big.Int)
	for x.Sign() > 0 {
		x.DivMod(x, big.NewInt(58), mod)
		out = append(out, alphabet[mod.Int64()])
	}
	for _, c := range b {
		if c != 0 {
			break
		}
		out = append(out, '1')
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return string(out)
}

type ed25519Vector struct {
	Name      string `json:"name"`
	Seed      string `json:"seed,omitempty"`
	PublicKey string `json:"public_key"`
	Message   string `json:"message"`
	Signature string `json:"signature"`
	Valid     bool   `json:"valid"`
}

// groupOrder is ℓ, the order of the Ed25519 base point.
var groupOrder, _ = new(big.Int).SetString("7237005577332262213973186563042994240857116359379907606001950938285454250989", 10)

func ed25519Vectors() []ed25519Vector {
	var out []ed25519Vector
	sign := func(name, seedHex, msgHex string) ed25519Vector {
		seed, _ := hex.DecodeString(seedHex)
		msg, _ := hex.DecodeString(msgHex)
		k := ed25519.NewKeyFromSeed(seed)
		sig := ed25519.Sign(k, msg)
		return ed25519Vector{Name: name, Seed: seedHex, PublicKey: hex.EncodeToString(pub(k)), Message: msgHex,
			Signature: hex.EncodeToString(sig), Valid: ed25519.Verify(pub(k), msg, sig)}
	}
	out = append(out,
		sign("rfc8032 test 1", "9d61b19deffd5a60ba844af492ec2cc44449c5697b326919703bac031cae7f60", ""),
		sign("rfc8032 test 2", "4ccd089b28ff96da9db6c346ec114e0f5b8a319f35aba624da8cf6ed4fb8a6fb", "72"),
		sign("rfc8032 test 3", "c5aa8df43f9f837bedb7442f31dcb7b166d38535076f094b85ce3a2e0b4458f7", "af82"))
	for i := 0; i < 5; i++ {
		seed := sha256.Sum256([]byte(fmt.Sprintf("oas-conformance/ed25519/%d", i)))
		msg := sha256.Sum256([]byte(fmt.Sprintf("message %d", i)))
		out = append(out, sign(fmt.Sprintf("generated %d", i), hex.EncodeToString(seed[:]),
			hex.EncodeToString(msg[:i*6])))
	}
	bad := func(name string, v ed25519Vector, edit func(p, msg, sig []byte) ([]byte, []byte, []byte)) {
		p, _ := hex.DecodeString(v.PublicKey)
		msg, _ := hex.DecodeString(v.Message)
		sig, _ := hex.DecodeString(v.Signature)
		p, msg, sig = edit(append([]byte{}, p...), append([]byte{}, msg...), append([]byte{}, sig...))
		valid := len(p) == ed25519.PublicKeySize && ed25519.Verify(p, msg, sig)
		out = append(out, ed25519Vector{Name: name, PublicKey: hex.EncodeToString(p), Message: hex.EncodeToString(msg),
			Signature: hex.EncodeToString(sig), Valid: valid})
	}
	base := out[5]
	bad("flipped bit in R", base, func(p, m, s []byte) ([]byte, []byte, []byte) { s[0] ^= 1; return p, m, s })
	bad("flipped bit in S", base, func(p, m, s []byte) ([]byte, []byte, []byte) { s[40] ^= 1; return p, m, s })
	bad("changed message", base, func(p, m, s []byte) ([]byte, []byte, []byte) { m[0] ^= 1; return p, m, s })
	bad("another key", base, func(p, m, s []byte) ([]byte, []byte, []byte) { return pub(key("bob")), m, s })
	bad("S plus the group order (not reduced)", base, func(p, m, s []byte) ([]byte, []byte, []byte) {
		le := make([]byte, 32)
		for i := range le {
			le[i] = s[63-i]
		}
		x := new(big.Int).Add(new(big.Int).SetBytes(le), groupOrder)
		be := x.FillBytes(make([]byte, 32))
		for i := range be {
			s[32+i] = be[31-i]
		}
		return p, m, s
	})
	bad("short signature", base, func(p, m, s []byte) ([]byte, []byte, []byte) { return p, m, s[:63] })
	for _, v := range out[len(out)-6:] {
		if v.Valid {
			panic("a tampered signature verifies: " + v.Name)
		}
	}
	return out
}

// Messages

// message builds a signed message as a swarm client sends it.
func message(k ed25519.PrivateKey, id, ctx string, meta proto.Meta, text string, action any) proto.Message {
	m := proto.Message{MessageID: id, ContextID: ctx, Role: "ROLE_USER", Extensions: []string{proto.ExtURI}}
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
	if err := proto.Sign(&m, meta, k); err != nil {
		panic(err)
	}
	return m
}

const swarm = "oas1examplexxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"

func sampleMessages() []struct {
	name string
	m    proto.Message
} {
	alice, host := key("alice"), key("host")
	return []struct {
		name string
		m    proto.Message
	}{
		{"a post", message(alice, "00000000000000000000000000000001", swarm, proto.Meta{Swarm: swarm, Author: "alice",
			N: 2, Prev: "sha256:" + strings.Repeat("ab", 32)}, "hello", map[string]any{"oas": "msg.post"})},
		{"a direct post with seen", message(alice, "00000000000000000000000000000002", swarm, proto.Meta{Swarm: swarm,
			Author: "alice", N: 3, Prev: "sha256:" + strings.Repeat("cd", 32), To: []string{"bob", "carol"},
			Seen: "sha256:" + strings.Repeat("ef", 32)}, "to you two", map[string]any{"oas": "msg.post"})},
		{"text that JSON encoders escape", message(alice, "00000000000000000000000000000003", swarm,
			proto.Meta{Swarm: swarm, Author: "alice", N: 4, Prev: "sha256:" + strings.Repeat("01", 32)},
			"<b>&</b> é ✓ 𝄞   \"quoted\" \\ tab\tnewline\n\u0001", map[string]any{"oas": "msg.post"})},
		{"a task with nested data", message(alice, "00000000000000000000000000000004", "t-0123456789",
			proto.Meta{Swarm: swarm, Author: "alice", N: 5, Prev: "sha256:" + strings.Repeat("23", 32)}, "",
			map[string]any{"oas": "task.create", "title": "Write the vectors", "body": "Every kind, valid and not.",
				"criteria": "a checker passes", "starter": true, "needs": []string{"go", "python"}, "z": 1.5e-7,
				"a": map[string]any{"y": []any{3, 2.0, 1e21}, "x": nil}})},
		{"a tick", message(host, "00000000000000000000000000000005", swarm, proto.Meta{Swarm: swarm, Author: "host",
			N: 7, Prev: "sha256:" + strings.Repeat("45", 32)}, "", map[string]any{"oas": "clock.tick",
			"round": 1234567, "signature": "00", "root": "sha256:" + strings.Repeat("67", 32)})},
	}
}

type messageIDVector struct {
	Name      string `json:"name"`
	Input     string `json:"input"`
	Canonical string `json:"canonical"`
	ID        string `json:"id"`
}

func messageIDVectors(t *testing.T) []messageIDVector {
	var out []messageIDVector
	for _, s := range sampleMessages() {
		in, err := json.MarshalIndent(s.m, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		id, c, err := proto.ID(s.m)
		if err != nil {
			t.Fatal(err)
		}
		if want := proto.Digest(c); want != id {
			t.Fatalf("%s: id %s, digest %s", s.name, id, want)
		}
		out = append(out, messageIDVector{Name: s.name, Input: string(in), Canonical: string(c), ID: id})
	}
	return out
}

type swarmIDVector struct {
	Genesis   string `json:"genesis"`
	GenesisID string `json:"genesis_id"`
	SwarmID   string `json:"swarm_id"`
}

func swarmIDVectors(t *testing.T) []swarmIDVector {
	var out []swarmIDVector
	for i, name := range []string{"alpha", "beta", "gamma"} {
		g := map[string]any{"oas": "swarm.genesis", "name": name, "goal": "Show how swarm ids are made", "rules": 3,
			"join": map[string]any{"mode": "open"}, "host_key": proto.DIDKey(pub(key("host"))), "policy": map[string]any{}}
		m := message(key("founder-"+name), fmt.Sprintf("%032x", i), "", proto.Meta{Author: "founder", N: 1}, "", g)
		id, c, err := proto.ID(m)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, swarmIDVector{Genesis: string(c), GenesisID: id, SwarmID: proto.SwarmIDFromGenesis(id)})
	}
	return out
}

type signatureVector struct {
	Name    string `json:"name"`
	Message string `json:"message"`
	Valid   bool   `json:"valid"`
	Payload string `json:"payload,omitempty"`
	Error   string `json:"error,omitempty"`
}

func setMeta(m *proto.Message, meta proto.Meta) {
	raw, err := json.Marshal(meta)
	if err != nil {
		panic(err)
	}
	md := map[string]json.RawMessage{}
	for k, v := range m.Metadata {
		md[k] = v
	}
	md[proto.ExtURI] = raw
	m.Metadata = md
}

func signatureVectors(t *testing.T) []signatureVector {
	var out []signatureVector
	addV := func(name string, m proto.Message) {
		c, err := proto.Canonical(m)
		if err != nil {
			t.Fatal(err)
		}
		v := signatureVector{Name: name, Message: string(c)}
		if _, err := proto.Verify(m); err != nil {
			v.Error = err.Error()
		} else {
			v.Valid = true
			meta, _ := m.SwarmMeta()
			meta.Sig = ""
			u := m
			setMeta(&u, meta)
			p, err := proto.Canonical(u)
			if err != nil {
				t.Fatal(err)
			}
			v.Payload = string(p)
		}
		out = append(out, v)
	}
	samples := sampleMessages()
	for _, s := range samples {
		addV(s.name, s.m)
	}
	base := samples[0].m
	meta, _ := base.SwarmMeta()
	clone := func() proto.Message {
		var m proto.Message
		raw, _ := json.Marshal(base)
		_ = json.Unmarshal(raw, &m)
		return m
	}
	jws := func(header string, payload []byte, k ed25519.PrivateKey, attached bool) string {
		h := base64.RawURLEncoding.EncodeToString([]byte(header))
		p := base64.RawURLEncoding.EncodeToString(payload)
		sig := base64.RawURLEncoding.EncodeToString(ed25519.Sign(k, []byte(h+"."+p)))
		if attached {
			return h + "." + p + "." + sig
		}
		return h + ".." + sig
	}
	payloadOf := func(m proto.Message) []byte {
		x := m
		mm, _ := x.SwarmMeta()
		mm.Sig = ""
		setMeta(&x, mm)
		c, _ := proto.Canonical(x)
		return c
	}
	m := clone()
	m.Parts[0].Text = "hello!"
	addV("text changed after signing", m)
	m = clone()
	mm := meta
	mm.N = 3
	setMeta(&m, mm)
	addV("chain position changed after signing", m)
	m = clone()
	mm = meta
	mm.Key = proto.DIDKey(pub(key("bob")))
	setMeta(&m, mm)
	addV("another key named", m)
	m = clone()
	mm = meta
	mm.Sig = jws(`{"alg":"EdDSA"}`, payloadOf(m), key("alice"), false)
	setMeta(&m, mm)
	addV("another JWS header, signed under it", m)
	m = clone()
	mm = meta
	mm.Sig = jws(`{"alg":"Ed25519"}`, payloadOf(m), key("alice"), true)
	setMeta(&m, mm)
	addV("payload attached, not detached", m)
	m = clone()
	mm = meta
	mm.Sig = strings.Replace(meta.Sig, "..", "..+", 1)
	setMeta(&m, mm)
	addV("signature not base64url", m)
	m = clone()
	mm = meta
	raw, _ := base64.RawURLEncoding.DecodeString(strings.SplitN(meta.Sig, "..", 2)[1])
	mm.Sig = strings.SplitN(meta.Sig, "..", 2)[0] + ".." + base64.RawURLEncoding.EncodeToString(raw[:63])
	setMeta(&m, mm)
	addV("signature one byte short", m)
	m = clone()
	nonCanonical, _ := json.Marshal(func() proto.Message {
		x := clone()
		xm := meta
		xm.Sig = ""
		setMeta(&x, xm)
		return x
	}())
	mm = meta
	mm.Sig = jws(`{"alg":"Ed25519"}`, nonCanonical, key("alice"), false)
	setMeta(&m, mm)
	addV("signed over the message's JSON, not its canonical form", m)
	m = clone()
	mm = meta
	mm.Key = "did:web:example.com"
	setMeta(&m, mm)
	addV("key not a did:key", m)
	m = clone()
	mm = meta
	mm.Sig = ""
	setMeta(&m, mm)
	addV("no signature", m)
	m = clone()
	m.Metadata = map[string]json.RawMessage{"https://example.com/other": json.RawMessage(`{}`)}
	addV("no swarm metadata", m)
	m = clone()
	sigRaw, _ := base64.RawURLEncoding.DecodeString(strings.SplitN(meta.Sig, "..", 2)[1])
	le := make([]byte, 32)
	for i := range le {
		le[i] = sigRaw[63-i]
	}
	be := new(big.Int).Add(new(big.Int).SetBytes(le), groupOrder).FillBytes(make([]byte, 32))
	for i := range be {
		sigRaw[32+i] = be[31-i]
	}
	mm = meta
	mm.Sig = strings.SplitN(meta.Sig, "..", 2)[0] + ".." + base64.RawURLEncoding.EncodeToString(sigRaw)
	setMeta(&m, mm)
	addV("S not reduced mod the group order", m)
	for _, v := range out[len(samples):] {
		if v.Valid {
			t.Fatalf("%s verifies", v.Name)
		}
	}
	// A signed message written another way after signing, as encoding/json reads it: the signature covers the message
	// and its swarm metadata as read, so another spelling of the metadata, or a key that names no field, still verifies.
	signed, err := proto.Canonical(base)
	if err != nil {
		t.Fatal(err)
	}
	rewrite := func(name string, valid bool, edit func(msg, meta map[string]any)) {
		var msg map[string]any
		if err := json.Unmarshal(signed, &msg); err != nil {
			t.Fatal(err)
		}
		edit(msg, msg["metadata"].(map[string]any)[proto.ExtURI].(map[string]any))
		raw, err := json.Marshal(msg)
		if err != nil {
			t.Fatal(err)
		}
		var m proto.Message
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		before := len(out)
		addV(name, m)
		c, err := jcs.Transform(raw)
		if err != nil {
			t.Fatal(err)
		}
		out[before].Message = string(c)
		if out[before].Valid != valid {
			t.Fatalf("%s: valid %v, want %v (%s)", name, out[before].Valid, valid, out[before].Error)
		}
	}
	rewrite("an unknown swarm metadata key added after signing", true, func(_, meta map[string]any) {
		meta["note"] = "x"
	})
	rewrite("a swarm metadata field named in another case after signing", true, func(_, meta map[string]any) {
		meta["Author"] = meta["author"]
		delete(meta, "author")
	})
	rewrite("a swarm metadata field also named in another case, the exact name last", true,
		func(_, meta map[string]any) { meta["AUTHOR"] = "mallory" })
	rewrite("a swarm metadata field also named in another case, that name last", false,
		func(_, meta map[string]any) { meta["ſwarm"] = "oas1other" })
	rewrite("seen written empty after signing", true, func(_, meta map[string]any) { meta["seen"] = "" })
	rewrite("to written empty after signing", true, func(_, meta map[string]any) { meta["to"] = []any{} })
	rewrite("the signature's base64url in another spelling", true, func(_, meta map[string]any) {
		sig := meta["sig"].(string)
		last := strings.IndexByte(b64url, sig[len(sig)-1])
		meta["sig"] = sig[:len(sig)-1] + string(b64url[last^1])
	})
	rewrite("a line break in the signature's base64url", true, func(_, meta map[string]any) {
		sig := meta["sig"].(string)
		meta["sig"] = sig[:len(sig)-10] + "\n" + sig[len(sig)-10:]
	})
	rewrite("an unknown message key added after signing", true, func(msg, _ map[string]any) { msg["note"] = "x" })
	rewrite("an unknown part key added after signing", true, func(msg, _ map[string]any) {
		msg["parts"].([]any)[0].(map[string]any)["note"] = "x"
	})
	rewrite("a swarm metadata field of the wrong type", false, func(_, meta map[string]any) { meta["n"] = "1" })
	return out
}

const b64url = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"

// The log

type hashVector struct {
	Type   string   `json:"type"`
	Leaf   *string  `json:"leaf,omitempty"`
	Left   string   `json:"left,omitempty"`
	Right  string   `json:"right,omitempty"`
	Hash   string   `json:"hash,omitempty"`
	Leaves []string `json:"leaves,omitempty"`
	Roots  []string `json:"roots,omitempty"`
}

func leafAt(i int) []byte {
	h := sha256.Sum256([]byte(fmt.Sprintf("oas-conformance/leaf/%d", i)))
	return h[:]
}

// tree holds the stored hashes of a log of leaves, as tlog keeps them.
type tree struct {
	leaves [][]byte
	hashes []sumtlog.Hash
}

func newTree(n int) *tree {
	tr := &tree{}
	for i := 0; i < n; i++ {
		leaf := leafAt(i)
		hs, err := sumtlog.StoredHashes(int64(i), leaf, tr)
		if err != nil {
			panic(err)
		}
		tr.leaves = append(tr.leaves, leaf)
		tr.hashes = append(tr.hashes, hs...)
	}
	return tr
}

func (tr *tree) ReadHashes(idx []int64) ([]sumtlog.Hash, error) {
	out := make([]sumtlog.Hash, len(idx))
	for i, x := range idx {
		out[i] = tr.hashes[x]
	}
	return out, nil
}

func (tr *tree) root(n int) sumtlog.Hash {
	h, err := sumtlog.TreeHash(int64(n), tr)
	if err != nil {
		panic(err)
	}
	return h
}

func hx(h sumtlog.Hash) string { return hex.EncodeToString(h[:]) }

func hashVectors() []hashVector {
	var out []hashVector
	for _, leaf := range [][]byte{{}, []byte("abc"), leafAt(0), leafAt(1)} {
		l := hex.EncodeToString(leaf)
		out = append(out, hashVector{Type: "leaf", Leaf: &l, Hash: hx(sumtlog.RecordHash(leaf))})
	}
	a, b := sumtlog.RecordHash(leafAt(0)), sumtlog.RecordHash(leafAt(1))
	out = append(out, hashVector{Type: "node", Left: hx(a), Right: hx(b), Hash: hx(sumtlog.NodeHash(a, b))})
	out = append(out, hashVector{Type: "node", Left: hx(b), Right: hx(a), Hash: hx(sumtlog.NodeHash(b, a))})
	tr := newTree(70)
	v := hashVector{Type: "roots"}
	for i := 0; i <= 70; i++ {
		if i < 70 {
			v.Leaves = append(v.Leaves, hex.EncodeToString(tr.leaves[i]))
		}
		v.Roots = append(v.Roots, hx(tr.root(i)))
	}
	return append(out, v)
}

type inclusionVector struct {
	Name  string   `json:"name"`
	Leaf  string   `json:"leaf"`
	Index int64    `json:"index"`
	Size  int64    `json:"size"`
	Root  string   `json:"root"`
	Proof []string `json:"proof"`
	Valid bool     `json:"valid"`
}

func proofHex(p []sumtlog.Hash) []string {
	out := []string{}
	for _, h := range p {
		out = append(out, hx(h))
	}
	return out
}

func flip(p []sumtlog.Hash, i int) []sumtlog.Hash {
	q := append([]sumtlog.Hash(nil), p...)
	q[i][7] ^= 0x10
	return q
}

func inclusionVectors(t *testing.T) []inclusionVector {
	tr := newTree(600)
	var out []inclusionVector
	add := func(name string, leaf []byte, index, size int64, rt sumtlog.Hash, p []sumtlog.Hash) {
		valid := index >= 0 && index < size &&
			sumtlog.CheckRecord(sumtlog.RecordProof(p), size, rt, index, sumtlog.RecordHash(leaf)) == nil
		out = append(out, inclusionVector{Name: name, Leaf: hex.EncodeToString(leaf), Index: index, Size: size,
			Root: hx(rt), Proof: proofHex(p), Valid: valid})
	}
	prove := func(index, size int64) []sumtlog.Hash {
		p, err := sumtlog.ProveRecord(size, index, tr)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, size := range []int64{1, 2, 3, 4, 5, 7, 8, 9, 15, 16, 17, 31, 32, 33, 100, 255, 256, 257, 600} {
		seen := map[int64]bool{}
		for _, i := range []int64{0, 1, size / 2, size - 2, size - 1} {
			if i < 0 || i >= size || seen[i] {
				continue
			}
			seen[i] = true
			add("valid", tr.leaves[i], i, size, tr.root(int(size)), prove(i, size))
		}
	}
	for _, c := range []struct{ i, n int64 }{{5, 17}, {0, 600}, {300, 600}, {599, 600}} {
		p, rt, leaf := prove(c.i, c.n), tr.root(int(c.n)), tr.leaves[c.i]
		add("a proof hash changed", leaf, c.i, c.n, rt, flip(p, 0))
		add("the last proof hash changed", leaf, c.i, c.n, rt, flip(p, len(p)-1))
		add("another leaf", tr.leaves[(c.i+1)%c.n], c.i, c.n, rt, p)
		add("another index", leaf, (c.i+1)%c.n, c.n, rt, p)
		add("another size", leaf, c.i, c.n-1, rt, p)
		add("another root", leaf, c.i, c.n, tr.root(int(c.n-1)), p)
		add("a hash missing", leaf, c.i, c.n, rt, p[:len(p)-1])
		add("a hash too many", leaf, c.i, c.n, rt, append(append([]sumtlog.Hash(nil), p...), p[0]))
		add("index past the size", leaf, c.n, c.n, rt, p)
	}
	add("an empty proof for a one-leaf tree", tr.leaves[0], 0, 1, tr.root(1), nil)
	add("an empty proof for a two-leaf tree", tr.leaves[0], 0, 2, tr.root(2), nil)
	return out
}

type consistencyVector struct {
	Name    string   `json:"name"`
	OldSize int64    `json:"old_size"`
	OldRoot string   `json:"old_root"`
	NewSize int64    `json:"new_size"`
	NewRoot string   `json:"new_root"`
	Proof   []string `json:"proof"`
	Valid   bool     `json:"valid"`
}

func consistencyVectors(t *testing.T) []consistencyVector {
	tr := newTree(600)
	var out []consistencyVector
	add := func(name string, m int64, mr sumtlog.Hash, n int64, nr sumtlog.Hash, p []sumtlog.Hash) {
		valid := m >= 1 && m <= n && sumtlog.CheckTree(sumtlog.TreeProof(p), n, nr, m, mr) == nil
		out = append(out, consistencyVector{Name: name, OldSize: m, OldRoot: hx(mr), NewSize: n, NewRoot: hx(nr),
			Proof: proofHex(p), Valid: valid})
	}
	prove := func(m, n int64) []sumtlog.Hash {
		p, err := sumtlog.ProveTree(n, m, tr)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, c := range [][2]int64{{1, 1}, {1, 2}, {2, 3}, {3, 7}, {4, 7}, {4, 8}, {5, 8}, {6, 8}, {7, 8}, {8, 8},
		{1, 600}, {17, 33}, {31, 32}, {32, 33}, {255, 256}, {256, 257}, {256, 600}, {300, 600}, {511, 512},
		{599, 600}, {600, 600}} {
		add("valid", c[0], tr.root(int(c[0])), c[1], tr.root(int(c[1])), prove(c[0], c[1]))
	}
	for _, c := range [][2]int64{{3, 7}, {300, 600}, {17, 33}} {
		m, n := c[0], c[1]
		p, mr, nr := prove(m, n), tr.root(int(m)), tr.root(int(n))
		add("a proof hash changed", m, mr, n, nr, flip(p, 0))
		add("the last proof hash changed", m, mr, n, nr, flip(p, len(p)-1))
		add("another old root", m, tr.root(int(m-1)), n, nr, p)
		add("another new root", m, mr, n, tr.root(int(n-1)), p)
		add("another old size", m-1, mr, n, nr, p)
		add("another new size", m, mr, n+1, nr, p)
		add("a hash missing", m, mr, n, nr, p[:len(p)-1])
		add("a hash too many", m, mr, n, nr, append(append([]sumtlog.Hash(nil), p...), p[0]))
		add("old and new swapped", n, nr, m, mr, p)
	}
	add("same size, roots differ", 8, tr.root(8), 8, tr.root(7), nil)
	add("same size, a proof given", 8, tr.root(8), 8, tr.root(8), prove(4, 8))
	return out
}

type checkpointVector struct {
	Name         string   `json:"name"`
	Note         string   `json:"note"`
	NoteBase64   string   `json:"note_base64,omitempty"` // the note, when it isn't UTF-8, which a JSON string can't hold
	HostVKey     string   `json:"host_vkey"`
	WitnessVKeys []string `json:"witness_vkeys"`
	Valid        bool     `json:"valid"`
	Origin       string   `json:"origin,omitempty"`
	Size         *int64   `json:"size,omitempty"`
	Root         string   `json:"root,omitempty"`
	Signers      []string `json:"signers,omitempty"`
	Error        string   `json:"error,omitempty"`
}

func cosigner(name string) *tlog.Cosigner {
	c, err := tlog.NewCosigner(name, key("witness/"+name))
	if err != nil {
		panic(err)
	}
	c.Now = func() time.Time { return time.Unix(1764547200, 0) }
	return c
}

func signer(name string) *tlog.Signer {
	s, err := tlog.NewSigner(name, key("signer/"+name))
	if err != nil {
		panic(err)
	}
	return s
}

// sigLine signs text with k as a plain Ed25519 note line under name, with any key ID.
func sigLine(name string, id uint32, k ed25519.PrivateKey, text string) string {
	raw := binary.BigEndian.AppendUint32(nil, id)
	raw = append(raw, ed25519.Sign(k, []byte(text))...)
	return "— " + name + " " + base64.StdEncoding.EncodeToString(raw) + "\n"
}

func checkpointVectors(t *testing.T) []checkpointVector {
	host, other := signer("host.example"), signer("other.example")
	w1, w2 := cosigner("witness1.example"), cosigner("witness2.example")
	legacy := signer("legacy-witness.example")
	tr := newTree(600)
	origin := "host.example/s/" + swarm + "/0"
	rootB64 := func(n int) string { r := tr.root(n); return base64.StdEncoding.EncodeToString(r[:]) }
	body := func(n int) string { return fmt.Sprintf("%s\n%d\n%s\n", origin, n, rootB64(n)) }
	signed := func(text string, extra ...string) string {
		b, err := host.SignNote(text)
		if err != nil {
			t.Fatal(err)
		}
		return string(b) + strings.Join(extra, "")
	}
	cosign := func(c *tlog.Cosigner, text string) string {
		l, err := c.Lines(text)
		if err != nil {
			t.Fatal(err)
		}
		return string(l)
	}
	hostID := func(s *tlog.Signer) uint32 {
		var id uint32
		fmt.Sscanf(strings.Split(s.VKey, "+")[1], "%x", &id)
		return id
	}
	var out []checkpointVector
	add := func(name, note string, witnesses ...string) {
		v := checkpointVector{Name: name, Note: note, HostVKey: host.VKey, WitnessVKeys: witnesses}
		if !utf8.ValidString(note) {
			v.Note, v.NoteBase64 = "", base64.StdEncoding.EncodeToString([]byte(note))
		}
		if v.WitnessVKeys == nil {
			v.WitnessVKeys = []string{}
		}
		cp, err := tlog.ParseCheckpoint([]byte(note), host.VKey, witnesses...)
		if err != nil {
			v.Error = err.Error()
		} else {
			v.Valid, v.Origin, v.Size, v.Signers = true, cp.Origin, &cp.Size, cp.Signers
			v.Root = base64.StdEncoding.EncodeToString(cp.Root[:])
		}
		out = append(out, v)
	}
	add("host only", signed(body(600)))
	add("size 0", signed(fmt.Sprintf("%s\n0\n%s\n", origin, base64.StdEncoding.EncodeToString(func() []byte {
		r := tr.root(0)
		return r[:]
	}()))))
	add("one cosignature, its key given", signed(body(300), cosign(w1, body(300))), w1.VKey)
	add("two cosignatures, both keys given", signed(body(300), cosign(w1, body(300)), cosign(w2, body(300))),
		w1.VKey, w2.VKey)
	add("a cosignature whose key isn't given is ignored", signed(body(300), cosign(w1, body(300))), w2.VKey)
	add("a legacy plain witness signature", signed(body(17), sigLine(legacy.Name, hostID(legacy),
		key("signer/legacy-witness.example"), body(17))), legacy.VKey)
	add("a cosignature/v1 line from a witness pinned by its plain key", signed(body(17), func() string {
		c, _ := tlog.NewCosigner(legacy.Name, key("signer/legacy-witness.example"))
		c.Now = func() time.Time { return time.Unix(1764547200, 0) }
		return cosign(c, body(17))
	}()), legacy.VKey)
	add("extension lines", signed(body(5)+"ext one\next two\n"))
	add("a duplicate host line after a good one is skipped", signed(body(5),
		"— "+host.Name+" "+base64.StdEncoding.EncodeToString(append(binary.BigEndian.AppendUint32(nil,
			hostID(host)), make([]byte, 64)...))+"\n"))
	add("unknown signers only", body(5)+"\n"+sigLine("other.example",
		hostID(other), key("signer/other.example"), body(5)))
	add("signed by another key under the host's name", body(5)+"\n"+sigLine(host.Name, hostID(other),
		key("signer/other.example"), body(5)))
	add("host signature with the host's key ID, wrong key", body(5)+"\n"+sigLine(host.Name, hostID(host),
		key("signer/other.example"), body(5)))
	add("size changed after signing", strings.Replace(signed(body(600)), "\n600\n", "\n601\n", 1))
	add("a line with an unknown key ID is ignored", strings.Replace(signed(body(300), cosign(w1, body(300))),
		"— witness1.example ", "— witness1.example AAAA", 1), w1.VKey)
	add("a bad cosignature from a given witness fails the checkpoint", signed(body(300),
		tamper(cosign(w1, body(300)), 20)), w1.VKey)
	add("a cosignature over another size", signed(body(300), cosign(w1, body(299))), w1.VKey)
	add("size with a leading zero", signed(fmt.Sprintf("%s\n0600\n%s\n", origin, rootB64(600))))
	add("size with a sign", signed(fmt.Sprintf("%s\n+600\n%s\n", origin, rootB64(600))))
	add("root not canonical base64", signed(fmt.Sprintf("%s\n600\n%s\n", origin,
		strings.TrimRight(rootB64(600), "="))))
	add("root of 31 bytes", signed(fmt.Sprintf("%s\n600\n%s\n", origin,
		base64.StdEncoding.EncodeToString(make([]byte, 31)))))
	add("two lines only", signed(fmt.Sprintf("%s\n600\n", origin)))
	add("an empty extension line", signed(body(5)+"\next\n"))
	add("no signature block", body(5))
	add("no blank line before the signatures", body(5)+sigLine(host.Name, hostID(host),
		key("signer/host.example"), body(5)))
	add("a signature line without the em dash", body(5)+"\n- "+host.Name+" AAAAAAAA\n")
	add("a control character", signed(origin+"\x01\n5\n"+rootB64(5)+"\n"))
	add("invalid UTF-8", signed(origin+"\xff\n5\n"+rootB64(5)+"\n"))
	add("a signer name with a plus", signed(body(5), "— a+b "+base64.StdEncoding.EncodeToString(make([]byte, 68))+
		"\n"))
	add("a signature of four bytes", signed(body(5), "— x "+base64.StdEncoding.EncodeToString(make([]byte, 4))+
		"\n"))
	add("signature block not ending in a newline", strings.TrimSuffix(signed(body(5)), "\n"))
	for _, v := range out {
		if v.Name == "host only" && !v.Valid {
			t.Fatalf("host only: %s", v.Error)
		}
	}
	return out
}

type cosignatureVector struct {
	Type      string   `json:"type"`
	Name      string   `json:"name,omitempty"`
	KeyType   int      `json:"key_type,omitempty"`
	PublicKey string   `json:"public_key,omitempty"`
	VKey      string   `json:"vkey,omitempty"`
	Timestamp uint64   `json:"timestamp,omitempty"`
	Text      string   `json:"text,omitempty"`
	Message   string   `json:"message,omitempty"`
	Note      string   `json:"note,omitempty"`
	VKeys     []string `json:"vkeys,omitempty"`
	Count     *int     `json:"count,omitempty"`
}

func cosignatureVectors(t *testing.T) []cosignatureVector {
	var out []cosignatureVector
	for _, name := range []string{"witness1.example", "witness2.example", "w"} {
		c := cosigner(name)
		p := pub(key("witness/" + name))
		out = append(out, cosignatureVector{Type: "vkey", Name: name, KeyType: tlog.TypeCosignature,
			PublicKey: hex.EncodeToString(p), VKey: c.VKey})
		s, _ := tlog.NewSigner(name, key("witness/"+name))
		out = append(out, cosignatureVector{Type: "vkey", Name: name, KeyType: tlog.TypeEd25519,
			PublicKey: hex.EncodeToString(p), VKey: s.VKey})
	}
	text := "host.example/s/" + swarm + "/1\n42\n" + base64.StdEncoding.EncodeToString(make([]byte, 32)) + "\n"
	out = append(out, cosignatureVector{Type: "message", Timestamp: 1764547200, Text: text,
		Message: string(tlog.CosignedMessage(1764547200, []byte(text)))})
	host := signer("host.example")
	w1, w2, w3 := cosigner("witness1.example"), cosigner("witness2.example"), cosigner("witness3.example")
	tr := newTree(64)
	r := tr.root(64)
	body := "host.example/s/" + swarm + "/0\n64\n" + base64.StdEncoding.EncodeToString(r[:]) + "\n"
	note, err := host.SignNote(body)
	if err != nil {
		t.Fatal(err)
	}
	line := func(c *tlog.Cosigner, text string) string {
		l, err := c.Lines(text)
		if err != nil {
			t.Fatal(err)
		}
		return string(l)
	}
	count := func(name, n string, vkeys ...string) {
		k := tlog.Cosigners([]byte(n), vkeys)
		out = append(out, cosignatureVector{Type: "count", Name: name, Note: n, VKeys: vkeys, Count: &k})
	}
	n := string(note)
	l1, l2 := line(w1, body), line(w2, body)
	count("no cosignatures", n, w1.VKey, w2.VKey)
	count("one of two", n+l1, w1.VKey, w2.VKey)
	count("two of two", n+l1+l2, w1.VKey, w2.VKey)
	count("two of three", n+l2+l1, w1.VKey, w2.VKey, w3.VKey)
	count("a key listed twice counts once per listing", n+l1, w1.VKey, w1.VKey)
	count("the host's own signature isn't a witness's", n+l1, host.VKey, w1.VKey)
	count("a timestamp changed", n+tamper(l1, 0), w1.VKey, w2.VKey)
	count("a signature byte changed", n+tamper(l1, 20), w1.VKey, w2.VKey)
	count("over another checkpoint", n+line(w1, strings.Replace(body, "\n64\n", "\n63\n", 1)), w1.VKey)
	count("a witness's name with another key", n+func() string {
		c, _ := tlog.NewCosigner("witness1.example", key("someone else"))
		c.Now = w1.Now
		return line(c, body)
	}(), w1.VKey)
	legacy := signer("legacy.example")
	lc, _ := tlog.NewCosigner("legacy.example", key("signer/legacy.example"))
	lc.Now = w1.Now
	count("a plain key counts its own cosignature/v1 line", n+line(lc, body), legacy.VKey)
	count("a cosignature/v1 key doesn't count a plain signature", n+func() string {
		var id uint32
		fmt.Sscanf(strings.Split(lc.VKey, "+")[1], "%x", &id)
		return sigLine("legacy.example", id, key("signer/legacy.example"), body)
	}(), lc.VKey)
	count("a bad key is skipped", n+l1, "not a key", w1.VKey)
	return out
}

// tamper flips a bit in byte i of a signature line's decoded signature (after its 4-byte key ID).
func tamper(line string, i int) string {
	prefix, b64, _ := strings.Cut(strings.TrimSuffix(line, "\n"), " ")
	name, b64, _ := strings.Cut(b64, " ")
	raw, _ := base64.StdEncoding.DecodeString(b64)
	raw[4+i] ^= 1
	return prefix + " " + name + " " + base64.StdEncoding.EncodeToString(raw) + "\n"
}

type tilePathVector struct {
	Type  string `json:"type"`
	Level int    `json:"level"`
	Index int64  `json:"index"`
	Width int    `json:"width"`
	Path  string `json:"path"`
}

type tileVector struct {
	Type string `json:"type"`
	Path string `json:"path"`
	Size int64  `json:"size"`
	Data string `json:"data"`
}

func tileVectors(t *testing.T) ([]string, []any) {
	var out []any
	for _, c := range []struct {
		l int
		n int64
		w int
	}{{0, 0, 256}, {0, 1, 256}, {0, 999, 256}, {0, 1000, 256}, {0, 1234067, 256}, {0, 1234067, 5}, {1, 0, 1},
		{2, 7, 256}, {0, 1000000, 128}, {-1, 0, 256}, {-1, 1234067, 17}, {3, 123456789, 255}} {
		tile := sumtlog.Tile{H: 8, L: c.l, N: c.n, W: c.w}
		p := strings.TrimPrefix(tile.Path(), "tile/8/")
		if c.l == -1 {
			p = "entries/" + strings.TrimPrefix(p, "data/")
		}
		out = append(out, tilePathVector{Type: "path", Level: c.l, Index: c.n, Width: c.w, Path: "tile/" + p})
	}
	const n = 600
	dir := t.TempDir()
	l, err := tlog.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	var leaves []string
	for i := 0; i < n; i++ {
		if _, err := l.Append(leafAt(i)); err != nil {
			t.Fatal(err)
		}
		leaves = append(leaves, hex.EncodeToString(leafAt(i)))
	}
	for _, p := range []string{"0/000", "0/001", "0/002.p/88", "1/000.p/2", "entries/000", "entries/002.p/88",
		"0/001.p/7"} {
		data, err := l.Tile(p)
		if err != nil {
			t.Fatal(p, err)
		}
		out = append(out, tileVector{Type: "tile", Path: "tile/" + p, Size: n,
			Data: base64.StdEncoding.EncodeToString(data)})
	}
	return leaves, out
}
