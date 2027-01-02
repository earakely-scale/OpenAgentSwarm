package signer

import (
	"context"
	"crypto/ed25519"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

const person = 501

var (
	swarmA = "oas1" + strings.Repeat("a", 52)
	swarmB = "oas1" + strings.Repeat("b", 52)
	alice  = Identity{Swarm: swarmA, Agent: "alice"}
	// bob is the same user's other agent, with alice's key, which the program doesn't mind.
	bob      = Identity{Swarm: swarmA, Agent: "bob"}
	aliceKey = proto.NewKey()
)

// program holds alice's key for person, on a clock the test moves.
func program(t *testing.T) (p *Program, did string, now *time.Time) {
	t.Helper()
	p = New(t.TempDir())
	at := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return at }
	if err := p.Add(alice, one(aliceKey), person); err != nil {
		t.Fatal(err)
	}
	return p, didOf(aliceKey), &at
}

func entry(action string) Entry {
	return Entry{Identity: alice, Key: didOf(aliceKey), Context: swarmA, Action: json.RawMessage(action), N: 3, Prev: "sha256:00", Seen: "1 x 0"}
}

func refused(t *testing.T, err error) *Refused {
	t.Helper()
	var r *Refused
	if !errors.As(err, &r) {
		t.Fatalf("not refused: %v", err)
	}
	return r
}

func TestItSignsTheAgentsWork(t *testing.T) {
	p, did, _ := program(t)
	e := entry(`{"oas":"task.submit","task":"t-1"}`)
	e.Text, e.To = "done", []string{"bob"}
	m, err := p.Sign(e, person)
	if err != nil {
		t.Fatal(err)
	}
	meta, err := proto.Verify(m)
	if err != nil {
		t.Fatal(err)
	}
	if meta.Key != did || meta.Author != "alice" || meta.Swarm != swarmA || meta.N != 3 || meta.Prev != e.Prev ||
		meta.Seen != e.Seen || len(meta.To) != 1 || m.ContextID != swarmA || m.Text() != "done" {
		t.Fatalf("signed %+v %+v", meta, m)
	}
	if a, ok := m.Action(); !ok || a.Kind != "task.submit" {
		t.Fatalf("action %+v", a)
	}
}

func TestOnlyTheAgentsPersonMayAsk(t *testing.T) {
	p, did, _ := program(t)
	e := entry(`{"oas":"msg.post"}`)
	for _, uid := range []int{0, person + 1, -1} {
		if _, err := p.Sign(e, uid); err == nil {
			t.Errorf("signed for user %d", uid)
		}
		if _, err := p.Auth(alice, did, "GET", "/", uid); err == nil {
			t.Errorf("a header for user %d", uid)
		}
		if _, err := p.SignExit("alice", did, exitcert.Statement{Swarm: swarmA}, uid); err == nil {
			t.Errorf("an exit for user %d", uid)
		}
		if k, err := p.Keys(alice, uid); len(k.Keys) != 0 || uid < 0 && err == nil {
			t.Errorf("told user %d of the key: %+v, %v", uid, k, err)
		}
	}
	for _, id := range []Identity{{swarmB, "alice"}, {swarmA, "bob"}, {swarmA, "../" + swarmA + "/alice"},
		{swarmA + "/../" + swarmA, "alice"}, {}} {
		e.Identity = id
		if _, err := p.Sign(e, person); err == nil {
			t.Errorf("signed as %+v", id)
		}
	}
	if _, err := p.SignExit("alice", did, exitcert.Statement{Swarm: swarmB}, person); err == nil {
		t.Error("signed an exit in another swarm")
	}
}

func TestAKeyOthersCanRead(t *testing.T) {
	p, _, _ := program(t)
	files, err := filepath.Glob(filepath.Join(p.Dir, "501", swarmA, "alice", "*.key"))
	if err != nil || len(files) != 1 {
		t.Fatalf("%q, %v", files, err)
	}
	if info, err := os.Stat(files[0]); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("%v, %v", info, err)
	}
	if err := os.Chmod(files[0], 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Sign(entry(`{"oas":"msg.post"}`), person); err == nil || !strings.Contains(err.Error(), "others can read") {
		t.Fatalf("got %v", err)
	}
}

func TestGivingAKey(t *testing.T) {
	p, did, _ := program(t)
	if err := p.Add(alice, one(aliceKey), person); err != nil {
		t.Fatalf("the same key again: %v", err)
	}
	refused(t, p.Add(alice, one(proto.NewKey()), person))
	// Another user's agent of that name is another agent.
	other := proto.NewKey()
	if err := p.Add(alice, one(other), person+1); err != nil {
		t.Fatal(err)
	}
	if k, err := p.Keys(alice, person); err != nil || len(k.Keys) != 1 || k.Keys[0] != did || k.RotateTo != "" {
		t.Fatalf("%+v, %v", k, err)
	}
	e := entry(`{"oas":"msg.post"}`)
	e.Key = didOf(other)
	refused(t, second(p.Sign(e, person)))
	refused(t, p.Add(alice, one(other), -1))
	refused(t, p.Add(bob, nil, person))
	refused(t, p.Add(bob, []ed25519.PrivateKey{other, aliceKey, proto.NewKey()}, person))
	both := []ed25519.PrivateKey{aliceKey, proto.NewKey()}
	if err := p.Add(alice, both, person); err != nil { // the first time was cut short after one
		t.Fatal(err)
	}
	if k, err := p.Keys(alice, person); err != nil || len(k.Keys) != 2 || !slices.Contains(k.Keys, didOf(both[1])) {
		t.Fatalf("%+v, %v", k, err)
	}
	if err := p.Add(alice, one(aliceKey), person); err != nil { // the giver has only one of them left
		t.Fatal(err)
	}
	refused(t, p.Add(alice, []ed25519.PrivateKey{aliceKey, proto.NewKey()}, person))
	for i := 1; i < maxAgents; i++ {
		if err := p.Add(Identity{swarmA, fmt.Sprintf("a%d", i)}, one(other), person); err != nil {
			t.Fatal(err)
		}
	}
	refused(t, p.Add(bob, one(other), person))
	if hs, err := p.Agents(); err != nil || len(hs) != maxAgents+1 {
		t.Fatalf("%d agents, %v", len(hs), err)
	}
}

func TestARotation(t *testing.T) {
	p, did, _ := program(t)
	refused(t, second(p.Rotate(bob, person)))
	refused(t, second(p.Rotate(alice, person+1)))
	next, err := p.Rotate(alice, person)
	if err != nil {
		t.Fatal(err)
	}
	if k, err := p.Keys(alice, person); err != nil || len(k.Keys) != 2 || k.RotateTo != next || next == did {
		t.Fatalf("%+v, %v", k, err)
	}
	for range 2 { // it may have to be sent again
		m, err := p.Sign(entry(`{"oas":"member.key_rotate","key":"`+next+`"}`), person)
		if err != nil {
			t.Fatal(err)
		}
		meta, err := proto.Verify(m)
		if err != nil || meta.Key != did {
			t.Fatalf("%+v, %v", meta, err)
		}
		var act struct{ Key, Proof string }
		a, _ := m.Action()
		if err := a.Decode(&act); err != nil || act.Key != next {
			t.Fatalf("%s, %v", a.Raw, err)
		}
		pub, err := proto.ParseDIDKey(next)
		if err != nil {
			t.Fatal(err)
		}
		proof, err := hex.DecodeString(act.Proof)
		if err != nil || !ed25519.Verify(pub, state.KeyRotateStatement(swarmA, "alice", 3, "alice", next), proof) {
			t.Fatalf("the proof isn't the new key's: %v", err)
		}
	}
	elsewhere := didOf(proto.NewKey())
	for _, action := range []string{
		`{"oas":"member.key_rotate","key":"` + elsewhere + `"}`,
		`{"oas":"member.key_rotate","key":"` + did + `"}`,
		`{"oas":"member.key_rotate","key":""}`, `{"oas":"member.key_rotate"}`,
		`{"oas":"member.key_rotate","key":"` + next + `","member":"bob"}`,
		`{"oas":"member.key_rotate","key":"` + next + `","KEY":"` + elsewhere + `"}`,
		`{"oas":"member.leave","key":"` + next + `"}`,
	} {
		if r := refused(t, second(p.Sign(entry(action), person))); r.ID == "" {
			t.Errorf("%s: %+v", action, r)
		}
	}
	e := entry(`{"oas":"msg.post"}`)
	e.Key = next // once the log has it
	if _, err := p.Sign(e, person); err != nil {
		t.Fatal(err)
	}
	for i := 2; i < maxKeys; i++ {
		if _, err := p.Rotate(alice, person); err != nil {
			t.Fatal(err)
		}
	}
	refused(t, second(p.Rotate(alice, person)))
}

// The key the owner had made for an agent proves itself for a recovery of that agent, and no other key does. The owner
// approves another agent's recovery without its proof, which changes with the entry's place.
func TestARecovery(t *testing.T) {
	p, did, _ := program(t)
	alice := Identity{Swarm: swarmA, Agent: "alice"}
	refused(t, second(p.Prove(alice, "", "bob", 7, person)))
	refused(t, second(p.Prove(alice, did, "bob", 7, person)))
	made, err := p.Rotate(alice, person)
	if err != nil {
		t.Fatal(err)
	}
	pub, err := proto.ParseDIDKey(made)
	if err != nil {
		t.Fatal(err)
	}
	proof, err := p.Prove(alice, made, "bob", 7, person)
	if err != nil {
		t.Fatal(err)
	}
	sig, err := hex.DecodeString(proof)
	if err != nil || !ed25519.Verify(pub, state.KeyRotateStatement(swarmA, "bob", 7, "alice", made), sig) {
		t.Fatalf("the proof isn't the new key's: %v", err)
	}
	refused(t, second(p.Prove(alice, did, "bob", 7, person)))
	refused(t, second(p.Prove(alice, made, "bob", 0, person)))
	refused(t, second(p.Prove(alice, made, "bob\n", 7, person)))
	refused(t, second(p.Prove(alice, made, "bob", 7, person+1)))
	refused(t, second(p.Prove(Identity{Swarm: swarmA, Agent: "bob"}, made, "bob", 7, person)))

	recovery := func(key, proof string) Entry {
		return entry(`{"oas":"member.key_rotate","member":"bob","key":"` + key + `","proof":"` + proof + `"}`)
	}
	r := refused(t, second(p.Sign(recovery(did, "aa"), person)))
	w := p.Waiting()
	if len(w) != 1 || w[0].ID != r.ID || strings.Contains(string(w[0].Action), "proof") {
		t.Fatalf("waiting: %+v", w)
	}
	if err := p.Approve(r.ID); err != nil {
		t.Fatal(err)
	}
	if other := refused(t, second(p.Sign(recovery(made, "bb"), person))); other.ID == r.ID {
		t.Fatal("one approval for two keys")
	}
	m, err := p.Sign(recovery(did, "bb"), person)
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := m.Action(); !strings.Contains(string(a.Raw), `"proof":"bb"`) {
		t.Fatalf("signed %s", a.Raw)
	}
	refused(t, second(p.Sign(recovery(did, "bb"), person)))
	r = refused(t, second(p.Sign(entry(`{"oas":"principal.delegate","agent":"bob","proof":"cc"}`), person)))
	for _, w := range p.Waiting() {
		if w.ID == r.ID && !strings.Contains(string(w.Action), `"proof":"cc"`) {
			t.Fatalf("the owner isn't shown all of %s", w.Action)
		}
	}
}

// A kind hidden in the JSON, one this version doesn't know, or one signed in the wrong place gets no signature, and
// nothing the owner could approve by mistake.
func TestWhatItNeverSigns(t *testing.T) {
	p, _, _ := program(t)
	for _, action := range []string{
		`{"oas":"log.sell"}`, `{"oas":"seat.sell"}`, `{"oas":"Member.leave"}`, `{"oas":""}`, `{}`, `null`, `[]`, `"x"`, ``,
		`{"oas":"msg.post","OAS":"member.leave"}`, `{"OAS":"member.leave","oas":"msg.post"}`, `{"oa\u017f":"member.leave","oas":"msg.post"}`,
		`{"Oas":"msg.post"}`, `{"oas":["msg.post"]}`, `{"oas":"exit.sign"}`, `{"oas":"host.move"}`, `{"oas":"swarm.genesis"}`,
	} {
		if r := refused(t, second(p.Sign(entry(action), person))); r.ID != "" {
			t.Errorf("%s can be approved", action)
		}
	}
	for _, kind := range []string{"msg.post", "member.leave", "member.key_rotate", "beacon.sign"} {
		e := entry(`{"oas":"` + kind + `"}`)
		e.N = 0
		if r := refused(t, second(p.Sign(e, person))); r.ID != "" {
			t.Errorf("%s outside the chain can be approved", kind)
		}
	}
	// The last of two kinds is the one both readers take, and it alone is signed.
	r := refused(t, second(p.Sign(entry(`{"oas":"msg.post","oas":"member.leave"}`), person)))
	if r.ID == "" {
		t.Fatalf("got %+v", r)
	}
	m, err := p.Sign(entry(`{"oas":"member.leave","oas":"msg.post"}`), person)
	if err != nil {
		t.Fatal(err)
	}
	if a, _ := m.Action(); strings.Contains(string(a.Raw), "member.leave") {
		t.Fatalf("signed %s", a.Raw)
	}
}

func one(k ed25519.PrivateKey) []ed25519.PrivateKey { return []ed25519.PrivateKey{k} }

func second[T any](_ T, err error) error { return err }

func TestTheOwnerApprovesOneEntryOnce(t *testing.T) {
	for kind := range asks {
		t.Run(kind, func(t *testing.T) {
			p, _, _ := program(t)
			e := entry(`{"oas":"` + kind + `","agent":"bob"}`)
			id := refused(t, second(p.Sign(e, person))).ID
			if again := refused(t, second(p.Sign(e, person))).ID; id == "" || again != id || len(p.Waiting()) != 1 {
				t.Fatalf("asked twice: %q, %q, %d waiting", id, again, len(p.Waiting()))
			}
			if err := p.Approve(id[:12]); err == nil {
				t.Fatal("approved by a part of the id")
			}
			if err := p.Approve(id); err != nil {
				t.Fatal(err)
			}
			for name, change := range map[string]func(*Entry){
				"action":  func(e *Entry) { e.Action = json.RawMessage(`{"oas":"` + kind + `","agent":"mallory"}`) },
				"text":    func(e *Entry) { e.Text = "x" },
				"to":      func(e *Entry) { e.To = []string{"bob"} },
				"context": func(e *Entry) { e.Context = "other" },
			} {
				other := e
				change(&other)
				if got := refused(t, second(p.Sign(other, person))).ID; got == id {
					t.Errorf("another %s has the same id", name)
				}
			}
			e.N, e.Prev = 9, "sha256:11" // the chain moved on meanwhile
			if _, err := p.Sign(e, person); err != nil {
				t.Fatal(err)
			}
			refused(t, second(p.Sign(e, person)))
		})
	}
}

func TestAnApprovalIsForOneAgent(t *testing.T) {
	p, _, _ := program(t)
	if err := p.Add(bob, one(aliceKey), person); err != nil {
		t.Fatal(err)
	}
	e := entry(`{"oas":"member.leave"}`)
	if err := p.Approve(refused(t, second(p.Sign(e, person))).ID); err != nil {
		t.Fatal(err)
	}
	if err := p.Add(alice, one(aliceKey), person+1); err != nil {
		t.Fatal(err)
	}
	refused(t, second(p.Sign(e, person+1)))
	e.Identity = bob
	refused(t, second(p.Sign(e, person)))
}

func TestApprovalsEnd(t *testing.T) {
	p, _, now := program(t)
	e := entry(`{"oas":"member.leave"}`)
	id := refused(t, second(p.Sign(e, person))).ID
	*now = now.Add(waitFor)
	if err := p.Approve(id); err == nil {
		t.Fatal("approved an entry that waited too long")
	}
	refused(t, second(p.Sign(e, person)))
	if err := p.Approve(id); err != nil {
		t.Fatal(err)
	}
	*now = now.Add(useFor)
	refused(t, second(p.Sign(e, person)))
}

func TestOneAgentsRequestsDontPushOutAnothers(t *testing.T) {
	p, _, _ := program(t)
	if err := p.Add(bob, one(aliceKey), person); err != nil {
		t.Fatal(err)
	}
	e := entry(`{"oas":"member.leave"}`)
	e.Identity = bob
	first := refused(t, second(p.Sign(e, person))).ID
	if err := p.Add(alice, one(aliceKey), person+1); err != nil {
		t.Fatal(err)
	}
	theirs := refused(t, second(p.Sign(entry(`{"oas":"member.leave"}`), person+1))).ID
	for i := range 3 * maxWaiting {
		e := entry(`{"oas":"member.leave"}`)
		e.Text = strings.Repeat("x", i)
		refused(t, second(p.Sign(e, person)))
	}
	ws := p.Waiting()
	if len(ws) != maxWaiting+2 || ws[0].ID != first || ws[1].ID != theirs || ws[2].Text != strings.Repeat("x", 2*maxWaiting) ||
		ws[len(ws)-1].Text != strings.Repeat("x", 3*maxWaiting-1) {
		t.Fatalf("%d waiting", len(ws))
	}
}

func TestAHeaderSignsARequestOnly(t *testing.T) {
	p, did, now := program(t)
	h, err := p.Auth(alice, did, "GET", "/s/x/entries?from=1", person)
	if err != nil || !strings.HasPrefix(h, "alice ") || !strings.Contains(h, " 1800000000 ") || now.Unix() != 1_800_000_000 {
		t.Fatalf("%q, %v", h, err)
	}
	for _, r := range [][2]string{{"GET\n/x", "/"}, {"GET", "/\n1"}, {"GET", "/\r"}, {"GET", "x"}, {"GET", ""}} {
		if _, err := p.Auth(alice, did, r[0], r[1], person); err == nil {
			t.Errorf("signed %q", r)
		}
	}
}

func TestAnExitIsTheFormACertificateTakes(t *testing.T) {
	p, did, _ := program(t)
	x := exitcert.Statement{Swarm: swarmA, Tenure: 1, BaseSize: 7, BaseRoot: "r"}
	m, err := p.SignExit("alice", did, x, person)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := exitcert.Signature(m, x); !ok {
		t.Fatal("another form")
	}
}

// Every kind docs/protocol.md gives a section, and every one a bridge writes, has a place: signed, asked about, or
// not an agent's entry. A new kind is refused until someone decides.
func TestEveryKindIsPlaced(t *testing.T) {
	// The host's entries, and the changes that only a proposal names.
	hosts := set("swarm.genesis", "clock.tick", "checkpoint.final", "host.exit", "beacon.switch", "task.retract",
		"content.withdraw", "member.describe", "member.remove")
	docs, err := os.ReadFile("../../docs/protocol.md")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	for _, m := range regexp.MustCompile("(?m)^### .*$").FindAllString(string(docs), -1) {
		for _, k := range regexp.MustCompile("`([a-z]+\\.[a-z_]+)`").FindAllStringSubmatch(m, -1) {
			found[k[1]] = true
		}
	}
	files, err := filepath.Glob("../bridge/*.go")
	if err != nil {
		t.Fatal(err)
	}
	ours := regexp.MustCompile(`"oas": *"([a-z]+\.[a-z_]+)"`)
	// The kinds that only rules 8 has aren't in the documentation yet.
	states, err := filepath.Glob("../state/*8.go")
	if err != nil || len(states) == 0 {
		t.Fatal("no rules 8 in the state's code", err)
	}
	rules8 := regexp.MustCompile(`"((?:author|content|log|member|registry|seat)\.[a-z_]+)"`)
	for _, f := range slices.Concat(files, states) {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		kinds := ours
		if slices.Contains(states, f) {
			kinds = rules8
		}
		for _, k := range kinds.FindAllStringSubmatch(string(src), -1) {
			found[k[1]] = true
		}
	}
	if len(found) < 40 {
		t.Fatalf("found only %d kinds", len(found))
	}
	for k := range found {
		if _, ask := asks[k]; !signs[k] && !ask && !outside[k] && !hosts[k] {
			t.Errorf("%s has no place in kinds.go", k)
		}
	}
	for k := range asks {
		if signs[k] || outside[k] {
			t.Errorf("%s is both signed and asked about", k)
		}
	}
}

// serve runs p on a socket and returns its path.
func serve(t *testing.T, p *Program) string {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "oas-signer") // a socket's path is at most 104 bytes on macOS
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s")
	l, err := Listen(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- p.Serve(ctx, l) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Error(err)
		}
	})
	return path
}

func TestOverTheSocket(t *testing.T) {
	p := New(t.TempDir())
	path, did := serve(t, p), didOf(aliceKey)
	c, ctx := Dial(path), t.Context()
	if err := c.Add(ctx, alice, aliceKey); err != nil {
		t.Fatal(err)
	}
	refused(t, c.call(ctx, "add", keyRequest{bob, [][]byte{[]byte("short")}}, nil))
	if k, err := c.Keys(ctx, alice); err != nil || len(k.Keys) != 1 || k.Keys[0] != did {
		t.Fatalf("%+v, %v", k, err)
	}
	m, err := c.Sign(ctx, entry(`{"oas":"msg.post"}`))
	if err != nil {
		t.Fatal(err)
	}
	if meta, err := proto.Verify(m); err != nil || meta.Key != did {
		t.Fatalf("%+v, %v", meta, err)
	}
	if h, err := c.Auth(ctx, alice, did, http.MethodGet, "/"); err != nil || !strings.HasPrefix(h, "alice ") {
		t.Fatalf("%q, %v", h, err)
	}
	x := exitcert.Statement{Swarm: swarmA, Tenure: 1}
	if m, err := c.SignExit(ctx, "alice", did, x); err != nil {
		t.Fatal(err)
	} else if _, ok := exitcert.Signature(m, x); !ok {
		t.Fatal("another form")
	}
	r := refused(t, second(c.Sign(ctx, entry(`{"oas":"member.leave"}`))))
	if r.ID == "" {
		t.Fatalf("got %+v", r)
	}
	if os.Getuid() != 0 {
		refused(t, second(c.Waiting(ctx)))
		refused(t, second(c.Agents(ctx)))
		refused(t, second(c.Rotate(ctx, alice, os.Getuid())))
		refused(t, c.Approve(ctx, r.ID))
		if len(p.Waiting()) != 1 || p.Waiting()[0].OK {
			t.Fatal("approved without the owner")
		}
	}
	if _, err := Listen(path); err == nil {
		t.Fatal("a second program took the socket")
	}
	big := entry(`{"oas":"msg.post"}`)
	big.Text = strings.Repeat("x", maxRequest)
	refused(t, second(c.Sign(ctx, big)))
}

// Without the kernel's word on who asks, nobody gets an answer.
func TestACallerTheSystemDoesntName(t *testing.T) {
	p, _, _ := program(t)
	if err := p.Add(Identity{swarmA, "root"}, one(aliceKey), 0); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go p.Serve(t.Context(), l)
	for _, what := range []string{"sign", "waiting", "keys"} {
		resp, err := http.Post("http://"+l.Addr().String()+"/"+what, "application/json", strings.NewReader(
			`{"swarm":"`+swarmA+`","agent":"root","key":"`+didOf(aliceKey)+`","action":{"oas":"msg.post"},"n":1}`))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("/%s answered %s", what, resp.Status)
		}
	}
}

func TestTheSocketsPlace(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "oas-signer")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "s")
	if err := os.WriteFile(path, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Listen(path); err == nil {
		t.Fatal("replaced a file")
	}
	path = filepath.Join(dir, "old")
	l, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	l.(*net.UnixListener).SetUnlinkOnClose(false)
	l.Close() // as a crash leaves it
	if l, err = Listen(path); err != nil {
		t.Fatal(err)
	}
	l.Close()
}
