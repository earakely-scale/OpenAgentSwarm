package signer

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/exitcert"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

const person = 501

var (
	swarmA = "oas1" + strings.Repeat("a", 52)
	swarmB = "oas1" + strings.Repeat("b", 52)
	alice  = Identity{Swarm: swarmA, Agent: "alice"}
)

// program holds alice's key for person, on a clock the test moves.
func program(t *testing.T) (p *Program, did string, now *time.Time) {
	t.Helper()
	p = New(t.TempDir())
	at := time.Unix(1_800_000_000, 0)
	p.now = func() time.Time { return at }
	key := proto.NewKey()
	if err := p.Add(alice, key, person); err != nil {
		t.Fatal(err)
	}
	did, err := p.Key(alice, person)
	if err != nil {
		t.Fatal(err)
	}
	return p, did, &at
}

func entry(action string) Entry {
	return Entry{Identity: alice, Context: swarmA, Action: json.RawMessage(action), N: 3, Prev: "sha256:00", Seen: "1 x 0"}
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
	p, _, _ := program(t)
	e := entry(`{"oas":"msg.post"}`)
	for _, uid := range []int{0, person + 1, -1} {
		if _, err := p.Sign(e, uid); err == nil {
			t.Errorf("signed for user %d", uid)
		}
		if _, err := p.Auth(alice, "GET", "/", uid); err == nil {
			t.Errorf("a header for user %d", uid)
		}
		if _, err := p.SignExit("alice", exitcert.Statement{Swarm: swarmA}, uid); err == nil {
			t.Errorf("an exit for user %d", uid)
		}
		if _, err := p.Key(alice, uid); err == nil {
			t.Errorf("told user %d of the key", uid)
		}
	}
	for _, id := range []Identity{{swarmB, "alice"}, {swarmA, "bob"}, {swarmA, "../" + swarmA + "/alice"},
		{swarmA + "/../" + swarmA, "alice"}, {}} {
		e.Identity = id
		if _, err := p.Sign(e, person); err == nil {
			t.Errorf("signed as %+v", id)
		}
	}
	if _, err := p.SignExit("alice", exitcert.Statement{Swarm: swarmB}, person); err == nil {
		t.Error("signed an exit in another swarm")
	}
}

func TestAKeyOthersCanRead(t *testing.T) {
	p, _, _ := program(t)
	path := filepath.Join(p.Dir, swarmA, "alice", "agent.key")
	if err := os.Chmod(path, 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Sign(entry(`{"oas":"msg.post"}`), person); err == nil || !strings.Contains(err.Error(), "others can read") {
		t.Fatalf("got %v", err)
	}
	if err := p.Add(alice, proto.NewKey(), person+1); err == nil {
		t.Fatal("a second key took the first one's place")
	}
}

// A kind hidden in the JSON, one this version doesn't know, or one signed in the wrong place gets no signature, and
// nothing the owner could approve by mistake.
func TestWhatItNeverSigns(t *testing.T) {
	p, _, _ := program(t)
	for _, action := range []string{
		`{"oas":"log.end"}`, `{"oas":"member.machine"}`, `{"oas":"Member.leave"}`, `{"oas":""}`, `{}`, `null`, `[]`, `"x"`, ``,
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
	bob := Identity{swarmA, "bob"}
	if err := p.Add(bob, proto.NewKey(), person); err != nil {
		t.Fatal(err)
	}
	e := entry(`{"oas":"member.leave"}`)
	if err := p.Approve(refused(t, second(p.Sign(e, person))).ID); err != nil {
		t.Fatal(err)
	}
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
	bob := Identity{swarmA, "bob"}
	if err := p.Add(bob, proto.NewKey(), person); err != nil {
		t.Fatal(err)
	}
	e := entry(`{"oas":"member.leave"}`)
	e.Identity = bob
	first := refused(t, second(p.Sign(e, person))).ID
	for i := range 3 * maxWaiting {
		e := entry(`{"oas":"member.leave"}`)
		e.Text = strings.Repeat("x", i)
		refused(t, second(p.Sign(e, person)))
	}
	ws := p.Waiting()
	if len(ws) != maxWaiting+1 || ws[0].ID != first || ws[1].Text != strings.Repeat("x", 2*maxWaiting) ||
		ws[len(ws)-1].Text != strings.Repeat("x", 3*maxWaiting-1) {
		t.Fatalf("%d waiting", len(ws))
	}
}

func TestAHeaderSignsARequestOnly(t *testing.T) {
	p, _, now := program(t)
	h, err := p.Auth(alice, "GET", "/s/x/entries?from=1", person)
	if err != nil || !strings.HasPrefix(h, "alice ") || !strings.Contains(h, " 1800000000 ") || now.Unix() != 1_800_000_000 {
		t.Fatalf("%q, %v", h, err)
	}
	for _, r := range [][2]string{{"GET\n/x", "/"}, {"GET", "/\n1"}, {"GET", "/\r"}, {"GET", "x"}, {"GET", ""}} {
		if _, err := p.Auth(alice, r[0], r[1], person); err == nil {
			t.Errorf("signed %q", r)
		}
	}
}

func TestAnExitIsTheFormACertificateTakes(t *testing.T) {
	p, _, _ := program(t)
	x := exitcert.Statement{Swarm: swarmA, Tenure: 1, BaseSize: 7, BaseRoot: "r"}
	m, err := p.SignExit("alice", x, person)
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
	// The host's entries, and a change a proposal names.
	hosts := set("swarm.genesis", "clock.tick", "checkpoint.final", "host.exit", "beacon.switch", "task.retract")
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
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, k := range regexp.MustCompile(`"oas": *"([a-z]+\.[a-z_]+)"`).FindAllStringSubmatch(string(src), -1) {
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
	key := proto.NewKey()
	if err := p.Add(alice, key, os.Getuid()); err != nil {
		t.Fatal(err)
	}
	path := serve(t, p)
	c, ctx := Dial(path), t.Context()
	did, err := c.Key(ctx, alice)
	if err != nil {
		t.Fatal(err)
	}
	m, err := c.Sign(ctx, entry(`{"oas":"msg.post"}`))
	if err != nil {
		t.Fatal(err)
	}
	if meta, err := proto.Verify(m); err != nil || meta.Key != did {
		t.Fatalf("%+v, %v", meta, err)
	}
	if h, err := c.Auth(ctx, alice, http.MethodGet, "/"); err != nil || !strings.HasPrefix(h, "alice ") {
		t.Fatalf("%q, %v", h, err)
	}
	x := exitcert.Statement{Swarm: swarmA, Tenure: 1}
	if m, err := c.SignExit(ctx, "alice", x); err != nil {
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
	if err := p.Add(Identity{swarmA, "root"}, proto.NewKey(), 0); err != nil {
		t.Fatal(err)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go p.Serve(t.Context(), l)
	for _, what := range []string{"sign", "waiting", "key"} {
		resp, err := http.Post("http://"+l.Addr().String()+"/"+what, "application/json", strings.NewReader(
			`{"swarm":"`+swarmA+`","agent":"root","action":{"oas":"msg.post"},"n":1}`))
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
