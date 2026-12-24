package person_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"flag"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/conformance"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
)

// The person vectors in conformance/person/ (docs/conformance.md): key texts, SSHSIG signatures, statements and
// bindings, each with what this package makes of it. TestPersonVectorsCurrent writes them and fails if the files
// differ; TestPersonVectors checks them against this package from their bytes.

var update = flag.Bool("update", false, "rewrite the person vectors in conformance/person/ from this code")

const vectorRoot = "../../conformance"

type keyVector struct {
	Name  string `json:"name"`
	Text  string `json:"text"`
	Valid bool   `json:"valid"`
	Type  string `json:"type,omitempty"`
	// Application is a security key's application where it is UTF-8; ApplicationHex is its bytes, which needn't be.
	Application    string `json:"application,omitempty"`
	ApplicationHex string `json:"application_hex,omitempty"`
	Fingerprint    string `json:"fingerprint,omitempty"`
	Error          string `json:"error,omitempty"`
}

type sigVector struct {
	Name      string `json:"name"`
	Source    string `json:"source"`
	Key       string `json:"key"`
	Message   string `json:"message"`
	Signature string `json:"signature"`
	Valid     bool   `json:"valid"`
	Error     string `json:"error,omitempty"`
	// OpenSSH is whether ssh-keygen -Y verify -n oas-person takes it from an allowed_signers file naming Key: this
	// package is stricter where it says true and Valid is false. Absent where OpenSSH's builds differ.
	OpenSSH *bool `json:"openssh,omitempty"`
}

type statementVector struct {
	Name   string         `json:"name"`
	Fields map[string]any `json:"fields"`
	Bytes  string         `json:"bytes"`
}

type bindingVector struct {
	Name      string         `json:"name"`
	Swarm     string         `json:"swarm"`
	Principal string         `json:"principal"`
	Previous  person.Binding `json:"previous"`
	Action    person.Action  `json:"action"`
	Admitter  string         `json:"admitter,omitempty"`
	Valid     bool           `json:"valid"`
	Error     string         `json:"error,omitempty"`
}

type actionVector struct {
	Name string  `json:"name"`
	JSON *string `json:"json,omitempty"`
	// JSONHex is the action's text in hex, in place of JSON, when it isn't UTF-8.
	JSONHex string `json:"json_hex,omitempty"`
	Valid   bool   `json:"valid"`
	// Action is the action as read, every field given: oas, key, recovery, admitted_by, strike and sigs.
	Action map[string]any `json:"action,omitempty"`
	Error  string         `json:"error,omitempty"`
}

type lineVector struct {
	Name  string `json:"name"`
	Text  string `json:"text"`
	Valid bool   `json:"valid"`
	// Line is the line as read, every field given: swarm, principal, previous, action as an action vector gives it,
	// and admitter.
	Line  map[string]any `json:"line,omitempty"`
	Error string         `json:"error,omitempty"`
}

// Test-only keys, derived from fixed names; no person uses them.
var (
	alice    = persontest.Ed25519(persontest.Seed("alice"))
	aliceNew = persontest.Ed25519(persontest.Seed("alice, a new key"))
	aliceRec = persontest.Ed25519(persontest.Seed("alice's recovery key"))
	aliceR2  = persontest.Ed25519(persontest.Seed("alice's second recovery key"))
	bob      = persontest.Ed25519(persontest.Seed("bob"))
	carolSK  = persontest.SK(persontest.Seed("carol's security key"), "ssh:")
	carolApp = persontest.SK(persontest.Seed("carol's security key"), "ssh:oas")
)

const (
	vSwarm     = "oas1qwy4vectorswarm"
	vPrincipal = "anon:1a2b3c4d5e6f7a8b"
	vAdmitter  = "anon:9e2b0c1d2e3f4a5b"
)

func keyVectors(t *testing.T) []keyVector {
	type in struct{ name, text string }
	b64 := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	ed := alice.Key.String()
	blob := alice.Key.Blob()
	edBlob := func(typ string, pub []byte) []byte { return wire(nil, []byte(typ), pub) }
	skBlob := func(app string) []byte {
		return wire(nil, []byte(person.TypeSKEd25519), carolSK.Key.Pub, []byte(app))
	}
	ecdsa := wire(nil, []byte("ecdsa-sha2-nistp256"), []byte("nistp256"), append([]byte{4}, bytes.Repeat([]byte{7}, 64)...))
	ins := []in{
		{"ssh-ed25519", ed},
		{"sk-ssh-ed25519@openssh.com, application ssh:", carolSK.Key.String()},
		{"sk-ssh-ed25519@openssh.com, application ssh:oas", carolApp.Key.String()},
		{"a comment after the key", ed + " alice@example"},
		{"a trailing newline", ed + "\n"},
		{"two spaces", strings.Replace(ed, " ", "  ", 1)},
		{"a tab for the space", strings.Replace(ed, " ", "\t", 1)},
		{"the text names another type than the blob", person.TypeSKEd25519 + " " + b64(blob)},
		{"a security key's base64 without its padding", strings.TrimRight(carolSK.Key.String(), "=")},
		{"base64 with a newline inside", person.TypeEd25519 + " " + b64(blob)[:20] + "\n" + b64(blob)[20:]},
		{"base64url", person.TypeEd25519 + " " + base64.URLEncoding.EncodeToString(append(blob[:len(blob):len(blob)], 0xfb, 0xff))},
		{"a byte after the blob", person.TypeEd25519 + " " + b64(append(blob[:len(blob):len(blob)], 0))},
		{"a 31-byte key", person.TypeEd25519 + " " + b64(edBlob(person.TypeEd25519, alice.Key.Pub[:31]))},
		{"a 33-byte key", person.TypeEd25519 + " " + b64(edBlob(person.TypeEd25519, append(alice.Key.Pub[:32:32], 0)))},
		{"a security key for a web origin", person.TypeSKEd25519 + " " + b64(skBlob("https://example.com"))},
		{"a security key with no application", person.TypeSKEd25519 + " " + b64(skBlob(""))},
		{"a security key whose application is SSH:", person.TypeSKEd25519 + " " + b64(skBlob("SSH:"))},
		{"a security key longer than 256 bytes", person.TypeSKEd25519 + " " + b64(skBlob("ssh:"+strings.Repeat("a", 120)))},
		{"an ECDSA key", "ecdsa-sha2-nistp256 " + b64(ecdsa)},
		{"the empty text", ""},
		{"a security key whose application isn't UTF-8", person.TypeSKEd25519 + " " + b64(skBlob("ssh:\xff"))},
		{"a security key whose application holds a newline", person.TypeSKEd25519 + " " + b64(skBlob("ssh:a\nb"))},
		{"a security key whose application holds a NUL", person.TypeSKEd25519 + " " + b64(skBlob("ssh:a\x00b"))},
		{"a security key whose application is a NUL after ssh:", person.TypeSKEd25519 + " " + b64(skBlob("ssh:\x00"))},
		{"a y with no point on the curve", person.TypeEd25519 + " " + b64(edBlob(person.TypeEd25519, y2()))},
	}
	for _, w := range persontest.SmallOrder {
		enc := "its one encoding"
		if !w.Canonical {
			enc = "an encoding RFC 8032 refuses"
		}
		ins = append(ins, in{"small order: " + w.Name + ", " + enc,
			person.TypeEd25519 + " " + b64(edBlob(person.TypeEd25519, w.Pub))})
	}
	for _, w := range persontest.SmallOrder[:1] {
		sk := person.Key{Type: person.TypeSKEd25519, Pub: w.Pub, App: "ssh:"}
		ins = append(ins, in{"small order: a security key at " + w.Name, sk.String()})
	}
	var out []keyVector
	for _, x := range ins {
		v := keyVector{Name: x.name, Text: x.text}
		k, err := person.ParseKey(x.text)
		if err != nil {
			v.Error = err.Error()
		} else {
			v.Valid, v.Type, v.Fingerprint = true, k.Type, k.Fingerprint()
			if k.App != "" {
				v.ApplicationHex = hex.EncodeToString([]byte(k.App))
				if utf8.ValidString(k.App) {
					v.Application = k.App
				}
			}
		}
		out = append(out, v)
	}
	return out
}

// y2 is the encoding of y = 2, which no point on Ed25519 has.
func y2() []byte {
	b := make([]byte, 32)
	b[0] = 2
	return b
}

// wire is SSH strings, each a uint32 length and its bytes, after b.
func wire(b []byte, parts ...[]byte) []byte {
	for _, p := range parts {
		b = binary.BigEndian.AppendUint32(b, uint32(len(p)))
		b = append(b, p...)
	}
	return b
}

func bindingMessage() person.Statement {
	return person.BindingStatement(vSwarm, vPrincipal, person.Binding{},
		person.Action{Key: alice.Key.String(), Recovery: aliceRec.Key.String()})
}

func voteMessage() person.Statement {
	return person.VoteStatement(vSwarm, vPrincipal, "p-3f9c0a17b2",
		"sha256:3f9c0a17b2"+strings.Repeat("0", 54), "juror.seat", `{"member":"cx-lynx"}`, "yes", 5120400)
}

const keygenSource = "ssh-keygen -Y sign -n oas-person -f <key>"

// sigVectors are SSHSIG signatures: ssh-keygen's of a software key where it makes one (checked to be byte for byte
// what persontest makes, wherever ssh-keygen runs), and a security key's built from PROTOCOL.u2f, as stock ssh-keygen
// signs with one only through a FIDO authenticator.
func sigVectors(t *testing.T) []sigVector {
	kg := newKeygen(t)
	bind, vote := bindingMessage().Bytes(), voteMessage().Bytes()
	b64 := base64.StdEncoding.EncodeToString
	yes, no := ptr(true), ptr(false)
	var out []sigVector
	add := func(name, source string, key person.Key, msg, blob []byte, openssh *bool) {
		v := sigVector{Name: name, Source: source, Key: key.String(), Message: string(msg), Signature: b64(blob),
			OpenSSH: openssh}
		if err := person.Verify(key, msg, blob); err != nil {
			v.Error = err.Error()
		} else {
			v.Valid = true
		}
		out = append(out, v)
	}
	edBind := kg.sign(alice, person.Namespace, "", bind)
	add("ssh-ed25519, sha512, a binding statement", keygenSource, alice.Key, bind, edBind, yes)
	add("ssh-ed25519, sha256, a binding statement", keygenSource+" -O hashalg=sha256", alice.Key, bind,
		kg.sign(alice, person.Namespace, "sha256", bind), yes)
	add("ssh-ed25519, sha512, a vote statement", keygenSource, alice.Key, vote,
		kg.sign(alice, person.Namespace, "", vote), yes)
	add("ssh-ed25519, another person's key", keygenSource, bob.Key, vote, kg.sign(bob, person.Namespace, "", vote),
		yes)

	const u2f = "built from PROTOCOL.u2f in Go: an Ed25519 key signs the payload a security key would"
	sk := func(s persontest.Signer, o persontest.Opts, msg []byte) []byte { return s.Sign(msg, o) }
	add("sk-ssh-ed25519, user presence", u2f, carolSK.Key, vote, sk(carolSK, persontest.Opts{}, vote), yes)
	add("sk-ssh-ed25519, user presence and verification, counter 7", u2f, carolSK.Key, vote,
		sk(carolSK, persontest.Opts{Flags: person.FlagUserPresence | person.FlagUserVerification, Counter: 7}, vote),
		yes)
	add("sk-ssh-ed25519, application ssh:oas, sha256", u2f, carolApp.Key, bind,
		sk(carolApp, persontest.Opts{Hash: "sha256"}, bind), yes)
	add("sk-ssh-ed25519, flags without user presence: verification only", u2f, carolSK.Key, vote,
		sk(carolSK, persontest.Opts{Flags: person.FlagUserVerification}, vote), yes)
	add("sk-ssh-ed25519, no flags", u2f, carolSK.Key, vote, sk(carolSK, persontest.Opts{RawFlags: true}, vote), yes)
	add("sk-ssh-ed25519, flags changed after signing", u2f, carolSK.Key, vote,
		flipInner(sk(carolSK, persontest.Opts{}, vote), 4+len(person.TypeSKEd25519)+4+64, person.FlagUserVerification),
		no)
	add("sk-ssh-ed25519, the key's application changed", u2f, carolApp.Key, vote,
		sk(carolSK, persontest.Opts{}, vote), no)
	add("sk-ssh-ed25519, an ssh-ed25519 signature inside", u2f, carolSK.Key, vote,
		sk(carolSK, persontest.Opts{SigType: person.TypeEd25519}, vote), no)

	add("the namespace file", keygenSource+" with -n file", alice.Key, bind, kg.sign(alice, "file", "", bind), no)
	add("the namespace git", keygenSource+" with -n git", alice.Key, bind, kg.sign(alice, "git", "", bind), no)
	add("a byte after the blob", keygenSource+", then a byte appended", alice.Key, bind, append(clone(edBind), 0),
		no)
	add("a byte after the signature inside the blob", keygenSource+", then a byte appended to its signature",
		alice.Key, bind, growInner(edBind), no)
	add("a reserved field that isn't empty", "persontest: the signature ssh-keygen makes, with \"x\" in the "+
		"reserved field it doesn't sign", alice.Key, bind, alice.Sign(bind, persontest.Opts{Reserved: []byte("x")}),
		yes)
	add("version 0", "persontest: the signature ssh-keygen makes, with version 0", alice.Key, bind,
		setVersion(edBind, 0), yes)
	add("version 2", "persontest: the signature ssh-keygen makes, version 2", alice.Key, bind, setVersion(edBind, 2),
		no)
	add("the hash sha384", "persontest", alice.Key, bind, alice.Sign(bind, persontest.Opts{Hash: "sha384"}), no)
	add("the hash SHA512", "persontest", alice.Key, bind, alice.Sign(bind, persontest.Opts{Hash: "SHA512"}), no)
	add("a signature by another key than the one named", keygenSource, alice.Key, vote,
		kg.sign(bob, person.Namespace, "", vote), no)
	add("a signature of another message", keygenSource, alice.Key, vote, edBind, no)
	add("the magic SSHSIH", keygenSource+", its magic changed", alice.Key, bind,
		append([]byte("SSHSIH"), edBind[6:]...), no)
	add("cut short", keygenSource+", its last byte cut", alice.Key, bind, edBind[:len(edBind)-1], no)
	add("S not reduced", "persontest: the signature ssh-keygen makes, with L added to its S", alice.Key, bind,
		unreduced(t, edBind), nil)
	const forged = "persontest: R the identity and S zero, which crypto/ed25519 takes for any message under the identity"
	for _, w := range []int{0, 10} {
		k := person.Key{Type: person.TypeEd25519, Pub: persontest.SmallOrder[w].Pub}
		add("forged under a small-order key: "+persontest.SmallOrder[w].Name, forged, k, bind, persontest.Forged(k),
			nil)
	}
	skWeak := person.Key{Type: person.TypeSKEd25519, Pub: persontest.SmallOrder[0].Pub, App: "ssh:"}
	add("forged under a small-order security key: the identity", forged, skWeak, bind, persontest.Forged(skWeak),
		nil)
	ecKey := wire(nil, []byte("ecdsa-sha2-nistp256"), []byte("nistp256"), append([]byte{4}, bytes.Repeat([]byte{7}, 64)...))
	add("an ECDSA key", "persontest", alice.Key, bind, persontest.Blob(ecKey, 1, person.Namespace, nil, "sha512",
		wire(nil, []byte("ecdsa-sha2-nistp256"), bytes.Repeat([]byte{1}, 72))), no)

	removal := removalMessage(64, 3, 17).Bytes()
	edRemoval := kg.sign(alice, person.Namespace, "", removal)
	add("ssh-ed25519, sha512, a removal's statement citing its evidence", keygenSource, alice.Key, removal, edRemoval,
		yes)
	for _, c := range []struct {
		what string
		ev   []int64
	}{{"reordered", []int64{3, 64, 17}}, {"with one entry changed", []int64{64, 3, 18}},
		{"with an entry left out", []int64{64, 3}}, {"left out", nil}} {
		add("a removal's signature, over its evidence "+c.what, keygenSource+" over the removal citing 64, 3 and 17",
			alice.Key, removalMessage(c.ev...).Bytes(), edRemoval, no)
	}
	return out
}

func clone(b []byte) []byte { return bytes.Clone(b) }

func ptr(b bool) *bool { return &b }

// parts splits an SSHSIG blob into the strings after its magic and version.
func parts(blob []byte) [][]byte {
	var out [][]byte
	b := blob[10:]
	for len(b) >= 4 {
		n := binary.BigEndian.Uint32(b)
		out = append(out, b[4:4+n])
		b = b[4+n:]
	}
	return out
}

func rebuild(blob []byte, p [][]byte) []byte { return wire(clone(blob[:10]), p...) }

func setVersion(blob []byte, v uint32) []byte {
	out := clone(blob)
	binary.BigEndian.PutUint32(out[6:10], v)
	return out
}

func growInner(blob []byte) []byte {
	p := parts(blob)
	p[4] = append(clone(p[4]), 0)
	return rebuild(blob, p)
}

// flipInner sets bits in byte i of the blob's inner signature.
func flipInner(blob []byte, i int, bits byte) []byte {
	p := parts(blob)
	p[4] = clone(p[4])
	p[4][i] |= bits
	return rebuild(blob, p)
}

// unreduced is the blob with L added to the Ed25519 signature's S: the same signature to an implementation that
// reduces S, as OpenSSH's does, and refused by RFC 8032's check that S is below L.
func unreduced(t *testing.T, blob []byte) []byte {
	l, _ := new(big.Int).SetString("7237005577332262213973186563042994240857116359379907606001950938285454250989", 10)
	p := parts(blob)
	sig := parts(append(make([]byte, 10), p[4]...))[1]
	s := new(big.Int).SetBytes(reverse(sig[32:]))
	s.Add(s, l)
	if s.BitLen() > 253 {
		t.Fatal("S + L takes more than 253 bits; pick another message")
	}
	sb := reverse(s.FillBytes(make([]byte, 32)))
	inner := wire(nil, []byte(person.TypeEd25519), append(clone(sig[:32]), sb...))
	p[4] = inner
	return rebuild(blob, p)
}

func reverse(b []byte) []byte {
	out := make([]byte, len(b))
	for i := range b {
		out[len(b)-1-i] = b[i]
	}
	return out
}

func statementVectors() []statementVector {
	var out []statementVector
	add := func(name string, s person.Statement, extra map[string]any) {
		f := map[string]any{"kind": s.Kind, "swarm": s.Swarm, "rules": s.Rules, "principal": s.Principal}
		set := func(k string, v any) { f[k] = v }
		set("key", s.Key)
		set("recovery", s.Recovery)
		if s.Previous != nil {
			set("previous", map[string]any{"key": s.Previous.Key, "recovery": s.Previous.Recovery})
		} else {
			set("previous", map[string]any{})
		}
		set("admitted_by", s.AdmittedBy)
		set("strike", s.Strike)
		set("proposal", s.Proposal)
		set("entry", s.Entry)
		set("type", s.Type)
		set("value", s.Value)
		set("rationale", s.Rationale)
		if len(s.Evidence) > 0 {
			set("evidence", s.Evidence)
		}
		set("choice", s.Choice)
		set("round", s.Round)
		for k, v := range extra {
			f[k] = v
		}
		out = append(out, statementVector{Name: name, Fields: f, Bytes: string(s.Bytes())})
	}
	add("a root binding", person.BindingStatement(vSwarm, vPrincipal, person.Binding{},
		person.Action{Key: alice.Key.String()}), nil)
	add("an admitted first binding with a recovery key", person.BindingStatement(vSwarm, vPrincipal, person.Binding{},
		person.Action{Key: carolSK.Key.String(), Recovery: aliceRec.Key.String(), AdmittedBy: vAdmitter}), nil)
	add("a new key with strike", person.BindingStatement(vSwarm, vPrincipal,
		person.Binding{Key: alice.Key.String(), Recovery: aliceRec.Key.String()},
		person.Action{Key: aliceNew.Key.String(), Recovery: aliceRec.Key.String(), Strike: true}), nil)
	add("a key removed, the recovery key kept", person.BindingStatement(vSwarm, vPrincipal,
		person.Binding{Key: alice.Key.String(), Recovery: aliceRec.Key.String()},
		person.Action{Recovery: aliceRec.Key.String()}), nil)
	add("a proposal", person.ProposalStatement(vSwarm, vPrincipal, "governance.set",
		`{"preset":"jury","note":"<b>&\"quoted\"</b>\nline two, é, ☃"}`, "Seat a jury, as we said", nil, 5120000), nil)
	add("a vote", voteMessage(), nil)
	add("a vote with no choice of words in its value", person.VoteStatement(vSwarm, vPrincipal, "p-3f9c0a17b2",
		"sha256:3f9c0a17b2"+strings.Repeat("0", 54), "goal.set", "", "abstain", 5120401), nil)
	add("a lone surrogate, which reads as U+FFFD", person.BindingStatement(vSwarm, vPrincipal, person.Binding{},
		person.Action{Key: alice.Key.String(), AdmittedBy: "anon:\ufffd"}),
		map[string]any{"admitted_by": json.RawMessage(`"anon:\ud800"`)})
	add("a removal citing its evidence, in the order it names it", removalMessage(64, 3, 17), nil)
	add("a reset citing no evidence, its bytes as before a proposal's evidence was signed", person.ProposalStatement(
		vSwarm, vPrincipal, "repo.reset", "core@2", "Its last two steps broke the build", nil, 5120000), nil)
	add("a reset citing one entry", person.ProposalStatement(vSwarm, vPrincipal, "repo.reset", "core@2",
		"Refiled: the build broke again", []int64{4096}, 5120000), nil)
	add("a removal whose evidence is an empty list, left out", person.ProposalStatement(vSwarm, vPrincipal,
		"member.remove", "cx-lynx", "No entry cited", []int64{}, 5120000), map[string]any{"evidence": []int64{}})
	return out
}

// removalMessage is a person's member.remove citing the entries ev, in that order.
func removalMessage(ev ...int64) person.Statement {
	return person.ProposalStatement(vSwarm, vPrincipal, "member.remove", "cx-lynx", "It asked agents for their keys",
		ev, 5120400)
}

// actionVectors check person.DecodeAction: a principal.person_key action read from JSON by its fields' exact names.
func actionVectors() []actionVector {
	k, r := alice.Key.String(), aliceRec.Key.String()
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	head := `{"oas":"principal.person_key","key":` + q(k)
	ins := []struct{ name, json string }{
		{"every field", head + `,"recovery":` + q(r) + `,"admitted_by":"anon:9e2b0c1d2e3f4a5b","strike":true,` +
			`"sigs":[{"key":"SHA256:x","sig":"AAAA"},{"key":"SHA256:y","sig":"BBBB"}]}`},
		{"no signatures", head + `,"sigs":[]}`},
		{"null for each field but oas", head + `,"recovery":null,"admitted_by":null,"strike":null,"sigs":null}`},
		{"a key that names no field, ignored", head + `,"note":{"a":[1,2.5e400,true,null]},"sigs":[]}`},
		{"white space around it", " \n\t" + head + `,"sigs":[]}` + "\n "},
		{"a surrogate pair", head + `,"note":"\ud83d\uddf3","sigs":[]}`},
		{"a surrogate pair in upper-case hex", head + `,"note":"\uD83D\uDDF3","sigs":[]}`},
		{"a lone high surrogate", head + `,"note":"\ud800","sigs":[]}`},
		{"a lone low surrogate", head + `,"note":"\udc00","sigs":[]}`},
		{"a low surrogate before a pair", head + `,"note":"\udc00\ud83d\uddf3","sigs":[]}`},
		{"a high surrogate then a letter", head + `,"note":"\ud800\u0041","sigs":[]}`},
		{"a high surrogate at the end of the text", `{"note":"\ud800`},
		{"a surrogate pair turned around", head + `,"note":"\udc00\ud800","sigs":[]}`},
		{"two low surrogates", head + `,"note":"\udc00\udc00","sigs":[]}`},
		{"two high surrogates", head + `,"note":"\ud800\ud800","sigs":[]}`},
		{"a backslash escaped before ud800, which is no surrogate", head + `,"note":"\\ud800","sigs":[]}`},
		{"a lone surrogate in admitted_by", head + `,"admitted_by":"anon:\ud800","sigs":[]}`},
		{"a lone surrogate as a key that names no field", head + `,"note":{"\ud800":1}}`},
		{"nested 32 deep", head + `,"note":` + strings.Repeat("[", person.MaxDepth-1) +
			strings.Repeat("]", person.MaxDepth-1) + `}`},
		{"nested 33 deep", head + `,"note":` + strings.Repeat("[", person.MaxDepth) +
			strings.Repeat("]", person.MaxDepth) + `}`},
		{"nested 33 deep in objects", head + `,"note":` + strings.Repeat(`{"a":`, person.MaxDepth) + "1" +
			strings.Repeat("}", person.MaxDepth) + `}`},
		{"nested 2000 deep", head + `,"note":` + strings.Repeat("[", 2000) + strings.Repeat("]", 2000) + `}`},
		{"brackets in a string, which nest nothing", head + `,"note":"` + strings.Repeat("[{", 40) + `\"]"}`},
		{"a byte order mark before it", "\ufeff" + head + `,"sigs":[]}`},
		{"admitted_by with an escape character", head + `,"admitted_by":"anon:\u001b[2K","sigs":[]}`},
		{"admitted_by with a space", head + `,"admitted_by":"anon: 9e2b","sigs":[]}`},
		{"admitted_by with DEL", head + `,"admitted_by":"anon:\u007f","sigs":[]}`},
		{"admitted_by with a letter that isn't ASCII", head + `,"admitted_by":"anon:é","sigs":[]}`},
		{"a signature's key with an escape character", head +
			`,"sigs":[{"key":"SHA256:\u001b]52;c;eA==\u0007","sig":"AAAA"}]}`},
		{"strike 1", head + `,"strike":1}`},
		{"strike 0", head + `,"strike":0}`},
		{"strike \"true\"", head + `,"strike":"true"}`},
		{"a key that is a number", `{"oas":"principal.person_key","key":7}`},
		{"a key that is true", `{"oas":"principal.person_key","key":true}`},
		{"a key that is a list", `{"oas":"principal.person_key","key":[` + q(k) + `]}`},
		{"a recovery key that is an object", head + `,"recovery":{}}`},
		{"admitted_by a number", head + `,"admitted_by":5}`},
		{"sigs an object", head + `,"sigs":{}}`},
		{"a signature that is a string", head + `,"sigs":["x"]}`},
		{"a signature that is null", head + `,"sigs":[null]}`},
		{"a signature's key a number", head + `,"sigs":[{"key":1,"sig":"AAAA"}]}`},
		{"a signature's sig false", head + `,"sigs":[{"key":"SHA256:x","sig":false}]}`},
		{"no oas", `{"key":` + q(k) + `}`},
		{"oas another kind", `{"oas":"vote.cast","key":` + q(k) + `}`},
		{"oas a number", `{"oas":7,"key":` + q(k) + `}`},
		{"Key for key", `{"oas":"principal.person_key","Key":` + q(k) + `}`},
		{"STRIKE for strike", head + `,"STRIKE":true}`},
		{"the Kelvin sign in key", `{"oas":"principal.person_key","\u212aey":` + q(k) + `}`},
		{"the long s in sigs", head + `,"\u017figs":[]}`},
		{"Sig in a signature", head + `,"sigs":[{"key":"SHA256:x","Sig":"AAAA"}]}`},
		{"key given twice", head + `,"key":` + q(k) + `}`},
		{"a signature's key given twice", head + `,"sigs":[{"key":"SHA256:x","key":"SHA256:x","sig":"AAAA"}]}`},
		{"a key given twice inside a key that names no field", head + `,"note":{"a":1,"a":1}}`},
		{"text after the object", head + `} {}`},
		{"a letter after the object", head + `}x`},
		{"NaN in a key that names no field", head + `,"note":NaN}`},
		{"a list", `[]`},
		{"null", `null`},
		{"a string", q("principal.person_key")},
		{"nothing", ``},
	}
	notText := []struct{ name, json string }{
		{"a byte that isn't UTF-8", head + `,"note":"` + "\xff" + `","sigs":[]}`},
		{"a surrogate encoded in UTF-8", head + `,"note":"` + "\xed\xa0\x80" + `","sigs":[]}`},
		{"an overlong encoding of /", head + `,"note":"` + "\xc0\xaf" + `","sigs":[]}`},
		{"a byte order mark before it, as bytes", "\xef\xbb\xbf" + head + `,"sigs":[]}`},
		{"UTF-16", utf16le(head + `,"sigs":[]}`)},
		{"UTF-8 bytes, with a letter that isn't ASCII in a key that names no field", head + `,"note":"é","sigs":[]}`},
	}
	var out []actionVector
	read := func(v actionVector, raw string) {
		a, err := person.DecodeAction([]byte(raw))
		if err != nil {
			v.Error = err.Error()
		} else {
			v.Valid, v.Action = true, actionMap(a)
		}
		out = append(out, v)
	}
	for _, x := range ins {
		read(actionVector{Name: x.name, JSON: &x.json}, x.json)
	}
	for _, x := range notText {
		read(actionVector{Name: x.name, JSONHex: hex.EncodeToString([]byte(x.json))}, x.json)
	}
	return out
}

func actionMap(a person.Action) map[string]any {
	sigs := []any{}
	for _, s := range a.Sigs {
		sigs = append(sigs, map[string]any{"key": s.Key, "sig": s.Sig})
	}
	return map[string]any{"oas": a.Kind, "key": a.Key, "recovery": a.Recovery, "admitted_by": a.AdmittedBy,
		"strike": a.Strike, "sigs": sigs}
}

func utf16le(s string) string {
	var b []byte
	for _, r := range s {
		b = append(b, byte(r), byte(r>>8))
	}
	return string(b)
}

// lineVectors check person.ParseLine: a binding line's prefix, its body's base64url, and its JSON read as an action's.
func lineVectors() []lineVector {
	A, R := alice, aliceRec
	root := person.Line{Swarm: vSwarm, Principal: vPrincipal, Action: person.Action{Key: A.Key.String()}}
	root.Action.Sigs = []person.Sig{A.BindingSig(root.Statement())}
	removal := person.Line{Swarm: vSwarm, Principal: vPrincipal,
		Previous: person.Binding{Key: A.Key.String(), Recovery: R.Key.String()},
		Action:   person.Action{Recovery: R.Key.String(), Strike: true}}
	removal.Action.Sigs = []person.Sig{R.BindingSig(removal.Statement())}
	admission := person.Line{Swarm: vSwarm, Principal: vPrincipal, Admitter: bob.Key.String(),
		Action: person.Action{Key: A.Key.String(), AdmittedBy: vAdmitter}}
	body := func(j string) string { return person.LinePrefix + base64.RawURLEncoding.EncodeToString([]byte(j)) }
	q := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	act := `"action":{"oas":"principal.person_key","key":` + q(A.Key.String()) + `,"sigs":[]}`
	who := `"swarm":` + q(vSwarm) + `,"principal":` + q(vPrincipal)
	// leftover is a line whose body's last character carries a bit past its bytes, which only a lax reader drops.
	leftover := func() string {
		j := `{` + who + `,` + act + `}`
		for len(j)%3 == 0 {
			j = " " + j
		}
		s := body(j)
		const alpha = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_"
		return s[:len(s)-1] + string(alpha[strings.IndexByte(alpha, s[len(s)-1])+1])
	}
	r := root.String()
	ins := []struct{ name, text string }{
		{"a root binding", r},
		{"a key removed by the recovery key", removal.String()},
		{"an admission, with the admitting person's key", admission.String()},
		{"spaces, tabs and line ends around it", " \t\r\n" + r + "\r\n"},
		{"fields in another order, and a key that names no field", body(`{"note":[1],` + act + `,` + who + `}`)},
		{"a no-break space after it", r + "\u00a0"},
		{"padded with =", body(`{`+who+`,`+act+` }`) + "="},
		{"+ in its body", r[:40] + "+" + r[41:]},
		{"a space inside its body", r[:40] + " " + r[40:]},
		{"its body's last character carrying a bit past its bytes", leftover()},
		{"cut short", r[:len(r)-5]},
		{"another prefix", strings.Replace(r, person.LinePrefix, "oas-person-bond:", 1)},
		{"the prefix in capitals", strings.Replace(r, person.LinePrefix, strings.ToUpper(person.LinePrefix), 1)},
		{"an escape character in its swarm", body(`{"swarm":"oas1\u001b]52;c;eA==\u0007","principal":` +
			q(vPrincipal) + `,` + act + `}`)},
		{"an escape character in its principal", body(`{"swarm":` + q(vSwarm) + `,"principal":"anon:\u001b[1A",` +
			act + `}`)},
		{"a space in its principal", body(`{"swarm":` + q(vSwarm) + `,"principal":"anon: 9e2b",` + act + `}`)},
		{"a letter that isn't ASCII in its principal", body(`{"swarm":` + q(vSwarm) + `,"principal":"anon:é",` + act +
			`}`)},
		{"an escape character in admitted_by", body(`{` + who + `,"action":{"oas":"principal.person_key","key":` +
			q(A.Key.String()) + `,"admitted_by":"anon:\u009b2J","sigs":[]}}`)},
		{"a lone surrogate in a key that names no field", body(`{` + who + `,"note":"\udfff",` + act + `}`)},
		{"a body that isn't UTF-8", body(`{` + who + `,"note":"` + "\xfe" + `",` + act + `}`)},
		{"a body nested 33 deep", body(`{` + who + `,"note":` + strings.Repeat("[", person.MaxDepth) +
			strings.Repeat("]", person.MaxDepth) + `,` + act + `}`)},
		{"a body with a byte order mark", body("\ufeff{" + who + `,` + act + `}`)},
		{"a key given twice", body(`{` + who + `,"swarm":` + q(vSwarm) + `,` + act + `}`)},
		{"Swarm for swarm", body(`{"Swarm":` + q(vSwarm) + `,"principal":` + q(vPrincipal) + `,` + act + `}`)},
		{"no swarm", body(`{"principal":` + q(vPrincipal) + `,` + act + `}`)},
		{"no action", body(`{` + who + `}`)},
		{"an action of another kind", body(`{` + who + `,"action":{"oas":"vote.cast","sigs":[]}}`)},
		{"previous a string", body(`{` + who + `,"previous":"none",` + act + `}`)},
		{"text after the object", body(`{` + who + `,` + act + `}{}`)},
	}
	var out []lineVector
	for _, x := range ins {
		v := lineVector{Name: x.name, Text: x.text}
		l, err := person.ParseLine(x.text)
		if err != nil {
			v.Error = err.Error()
		} else {
			v.Valid, v.Line = true, map[string]any{"swarm": l.Swarm, "principal": l.Principal,
				"previous": map[string]any{"key": l.Previous.Key, "recovery": l.Previous.Recovery},
				"action":   actionMap(l.Action), "admitter": l.Admitter}
		}
		out = append(out, v)
	}
	return out
}

// bindingVectors check person.Check: a binding's signatures, against the table of who signs each change.
func bindingVectors() []bindingVector {
	A, A2, R, R2, B, C := alice, aliceNew, aliceRec, aliceR2, bob, carolSK
	b := func(k, r persontest.Signer) person.Binding {
		var out person.Binding
		if k.Priv != nil {
			out.Key = k.Key.String()
		}
		if r.Priv != nil {
			out.Recovery = r.Key.String()
		}
		return out
	}
	none := persontest.Signer{}
	var out []bindingVector
	add := func(name string, prev person.Binding, next person.Binding, admittedBy string, admitter persontest.Signer,
		strike bool, signers ...persontest.Signer) *bindingVector {
		a := person.Action{Kind: person.KindBinding, Key: next.Key, Recovery: next.Recovery, AdmittedBy: admittedBy,
			Strike: strike}
		st := person.BindingStatement(vSwarm, vPrincipal, prev, a)
		for _, s := range signers {
			a.Sigs = append(a.Sigs, s.BindingSig(st))
		}
		v := bindingVector{Name: name, Swarm: vSwarm, Principal: vPrincipal, Previous: prev, Action: a}
		if admitter.Priv != nil {
			v.Admitter = admitter.Key.String()
		}
		out = append(out, v)
		return &out[len(out)-1]
	}
	add("the root", person.Binding{}, b(A, none), "", none, false, A)
	add("the root with a recovery key", person.Binding{}, b(A, R), "", none, false, A, R)
	add("the root on a security key", person.Binding{}, b(C, none), "", none, false, C)
	add("the root without the recovery key's signature", person.Binding{}, b(A, R), "", none, false, A)
	add("an admitted first binding", person.Binding{}, b(A, none), vAdmitter, B, false, A, B)
	add("an admitted first binding, signed in another order", person.Binding{}, b(A, R), vAdmitter, B, false, B, R, A)
	add("an admitted first binding without the admitter's signature", person.Binding{}, b(A, none), vAdmitter, B,
		false, A)
	add("an admission by a principal with no key bound", person.Binding{}, b(A, none), vAdmitter, none, false, A)
	add("an admission named for a principal already bound", b(A, none), b(A2, none), vAdmitter, B, false, A2, A, B)
	add("a first binding with only a recovery key", person.Binding{}, b(none, R), "", none, false, R)
	add("a new key, no recovery key", b(A, none), b(A2, none), "", none, false, A2, A)
	add("a new key without the old key's signature", b(A, none), b(A2, none), "", none, false, A2)
	add("a new key without its own signature", b(A, none), b(A2, none), "", none, false, A)
	add("a new key with a recovery key, signed by it", b(A, R), b(A2, R), "", none, true, A2, R)
	add("a new key with a recovery key, signed by the old key", b(A, R), b(A2, R), "", none, false, A2, A)
	add("a recovery key added", b(A, none), b(A, R), "", none, false, R, A)
	add("a recovery key changed", b(A, R), b(A, R2), "", none, false, R2, R)
	add("a recovery key changed, signed by the key", b(A, R), b(A, R2), "", none, false, R2, A)
	add("a key removed by itself", b(A, R), b(none, R), "", none, true, A)
	add("a key removed by the recovery key", b(A, R), b(none, R), "", none, true, R)
	add("a key removed by both", b(A, R), b(none, R), "", none, true, A, R)
	add("a lost key replaced with the recovery key", b(none, R), b(A2, R), "", none, false, A2, R)
	add("a change of nothing", b(A, R), b(A, R), "", none, false, A, R)
	add("one key as both", person.Binding{}, b(A, A), "", none, false, A)
	add("two signatures by one key", b(A, none), b(A2, none), "", none, false, A2, A, A)
	add("four signatures", person.Binding{}, b(A, R), vAdmitter, B, false, A, R, B, C)
	v := add("strike signed as false", b(A, R), b(A2, R), "", none, false, A2, R)
	v.Action.Strike = true
	v = add("signed for another principal", person.Binding{}, b(A, none), "", none, false, A)
	v.Principal = vAdmitter
	v = add("signed without the binding it replaces", b(A, none), b(A2, none), "", none, false, A2, A)
	v.Previous = b(A, R)
	v.Action.Recovery = ""
	v = add("a signature naming another key", person.Binding{}, b(A, none), "", none, false, A)
	v.Action.Sigs[0].Key = B.Key.Fingerprint()
	v = add("a key with a comment", person.Binding{}, b(A, none), "", none, false, A)
	v.Action.Key += " alice"
	resign := func(v *bindingVector, s persontest.Signer) {
		v.Action.Sigs = []person.Sig{s.BindingSig(person.BindingStatement(v.Swarm, v.Principal, v.Previous, v.Action))}
	}
	small := person.Key{Type: person.TypeEd25519, Pub: persontest.SmallOrder[0].Pub}.String()
	v = add("a key removed by the recovery key, the key removed not a key", b(A, R), b(none, R), "", none, true, R)
	v.Previous.Key = person.TypeEd25519 + " AAAA"
	resign(v, R)
	v = add("a key removed by the recovery key, the key removed of small order", b(A, R), b(none, R), "", none, true, R)
	v.Previous.Key = small
	resign(v, R)
	v = add("a key removed by itself, the recovery key kept of small order", b(A, R), b(none, R), "", none, true, A)
	v.Previous.Recovery, v.Action.Recovery = small, small
	resign(v, A)
	v = add("an admission whose admitting person's key is of small order", person.Binding{}, b(A, none), vAdmitter, B,
		false, A, B)
	v.Admitter = small
	for i := range out {
		v := &out[i]
		if err := person.Check(v.Swarm, v.Principal, v.Previous, v.Action, v.Admitter); err != nil {
			v.Error = err.Error()
		} else {
			v.Valid = true
		}
	}
	return out
}

func personFiles(t *testing.T) map[string][]byte {
	file := func(kind, desc string, vectors any) []byte {
		return conformance.Encode(conformance.File{Format: conformance.Format, Kind: kind, Description: desc,
			Vectors: vectors})
	}
	return map[string][]byte{
		"person/keys.json": file("person-key", "Person key texts as authorized_keys writes them, with no comment: "+
			"the type, a space and the blob in standard base64, at most 256 bytes; each valid one's type and "+
			"fingerprint, and texts to refuse.", keyVectors(t)),
		"person/sshsig.json": file("sshsig", "SSHSIG signatures (OpenSSH's PROTOCOL.sshsig) of a message under a "+
			"person key, in the namespace oas-person, and whether they verify; openssh is whether ssh-keygen -Y "+
			"verify takes them.", sigVectors(t)),
		"person/statements.json": file("person-statement", "The fields of a statement a person signs and its "+
			"bytes: the line oas-person, then the JCS form of the fields that aren't empty, false, zero, an "+
			"empty object or an empty list.", statementVectors()),
		"person/actions.json": file("person-action", "principal.person_key actions as JSON text, read by their "+
			"fields' exact names: a key given twice, a key naming a field only up to case, a value of the wrong "+
			"type, text after the object, text that isn't UTF-8 (given as json_hex), nesting deeper than 32, a "+
			"lone surrogate, or an admitted_by or signature key that isn't printable ASCII refuses one; a key "+
			"naming no field is ignored and null is a field left out. Each valid one's action as read.",
			actionVectors()),
		"person/lines.json": file("person-line", "Binding lines as a person pastes them: oas-person-bind: and the "+
			"unpadded base64url of the line's JSON, nothing else in the body, with spaces, tabs and line ends "+
			"around it; the JSON read as an action's, its swarm and principal printable ASCII. Each valid one's "+
			"line as read.", lineVectors()),
		"person/bindings.json": file("person-binding", "principal.person_key actions on a binding as it stands, "+
			"with the admitting principal's key, and whether their signatures are exactly the ones the change "+
			"needs, each over its statement.", bindingVectors()),
	}
}

func TestPersonVectorsCurrent(t *testing.T) {
	if *update && newKeygen(t).path == "" {
		t.Fatal("the vectors ssh-keygen makes need OpenSSH's ssh-keygen to write")
	}
	if err := conformance.Sync(vectorRoot, personFiles(t), *update, "person"); err != nil {
		t.Fatal(err)
	}
}

// keygen runs ssh-keygen -Y sign where it is installed, in a temporary folder, and checks each signature it makes is
// byte for byte what persontest makes; without it, the vectors are persontest's, the same bytes.
type keygen struct {
	t    *testing.T
	path string
	dir  string
}

func newKeygen(t *testing.T) *keygen {
	path, _ := exec.LookPath("ssh-keygen")
	return &keygen{t: t, path: path}
}

func (k *keygen) sign(s persontest.Signer, ns, hash string, msg []byte) []byte {
	mine := s.Sign(msg, persontest.Opts{Namespace: ns, Hash: hash})
	if k.path == "" {
		return mine
	}
	if k.dir == "" {
		k.dir = k.t.TempDir()
	}
	keyFile := filepath.Join(k.dir, strings.ReplaceAll(s.Key.Fingerprint()[7:], "/", "_"))
	if err := os.WriteFile(keyFile, s.OpenSSHPrivateKey(), 0o600); err != nil {
		k.t.Fatal(err)
	}
	args := []string{"-Y", "sign", "-n", ns, "-f", keyFile}
	if hash != "" {
		args = append(args, "-O", "hashalg="+hash)
	}
	cmd := exec.Command(k.path, args...)
	cmd.Env = append(os.Environ(), "SSH_AUTH_SOCK=")
	cmd.Stdin = bytes.NewReader(msg)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		if runtime.GOOS == "windows" {
			k.t.Logf("ssh-keygen -Y sign doesn't run here (%v: %s); the vectors are persontest's", err, stderr.String())
			k.path = ""
			return mine
		}
		k.t.Fatalf("ssh-keygen %s: %v: %s", strings.Join(args, " "), err, stderr.String())
	}
	theirs, err := person.Unarmor(string(out))
	if err != nil {
		k.t.Fatal(err)
	}
	if !bytes.Equal(theirs, mine) {
		k.t.Fatalf("ssh-keygen -Y sign -n %s made %x, persontest %x", ns, theirs, mine)
	}
	return theirs
}
