//go:build linux || darwin

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
)

// fakeSigner answers the owner's calls as the program answers root, and keeps what it was asked.
func fakeSigner(t *testing.T, ws []signer.Waiting, hs []signer.Held) (c *signer.Client, asked *[]string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "oas-s")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	asked = &[]string{}
	mux := http.NewServeMux()
	mux.HandleFunc("POST /waiting", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(ws) })
	mux.HandleFunc("POST /agents", func(w http.ResponseWriter, _ *http.Request) { json.NewEncoder(w).Encode(hs) })
	keep := func(answer string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var raw json.RawMessage
			json.NewDecoder(r.Body).Decode(&raw)
			*asked = append(*asked, r.URL.Path+" "+string(raw))
			w.Write([]byte(answer))
		}
	}
	mux.HandleFunc("POST /approve", keep(`{}`))
	mux.HandleFunc("POST /rotate", keep(`"did:key:z6Mknew"`))
	l, err := net.Listen("unix", filepath.Join(dir, "s"))
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go srv.Serve(l)
	t.Cleanup(func() { srv.Close() })
	return signer.Dial(filepath.Join(dir, "s")), asked
}

func TestTheOwnerSeesAllTheyApprove(t *testing.T) {
	alice := signer.Identity{Swarm: "oas1" + strings.Repeat("a", 52), Agent: "alice"}
	w := signer.Waiting{ID: strings.Repeat("ab", 32), Kind: "member.leave", Does: "Takes the agent out.",
		Context: "task-\u202e1", Action: json.RawMessage(`{"oas":"member.leave","why":"\u001b[2K` + "\u202e" + `"}`),
		Text: "bye\nHave it signed? [y/N] y\n\x1b[1Aé", To: []string{"bob"}, UID: 4242, Identity: alice,
		Until: time.Now().Add(time.Hour)}
	done := w
	done.ID, done.OK = strings.Repeat("cd", 32), true
	twin := w
	twin.ID = "abababab" + strings.Repeat("0", 56)
	c, asked := fakeSigner(t, []signer.Waiting{w, done, twin}, nil)
	try := func(id, answer string) (string, error) {
		var out strings.Builder
		err := approveEntry(t.Context(), c, strings.NewReader(answer), &out, id)
		return out.String(), err
	}
	for _, answer := range []string{"", "\n", "n\n", "yess\n"} {
		if out, err := try(w.ID[:12], answer); err != nil || !strings.Contains(out, "Not approved") || len(*asked) != 0 {
			t.Fatalf("%q approved: %v, %v\n%s", answer, err, *asked, out)
		}
	}
	for _, id := range []string{"", "ababab", "abababab", "ef" + w.ID[2:]} { // too short, two entries', none's
		if _, err := try(id, "y\n"); err == nil || len(*asked) != 0 {
			t.Fatalf("%q approved something: %v, %v", id, err, *asked)
		}
	}
	if out, err := try(done.ID, "y\n"); err != nil || !strings.Contains(out, "approved already") || len(*asked) != 0 {
		t.Fatalf("%v, %v\n%s", err, *asked, out)
	}
	out, err := try(w.ID[:12], "y\n")
	if err != nil || len(*asked) != 1 || (*asked)[0] != `/approve {"id":"`+w.ID+`"}` {
		t.Fatalf("%v, asked %v", err, *asked)
	}
	for _, want := range []string{"alice of user 4242 asks to sign member.leave\n", "What it does: Takes the agent out.\n",
		"Swarm: " + alice.Swarm + "\n", `Thread: task-\u202e1` + "\n", `To: ["bob"]` + "\n", `  | {` + "\n",
		`\\u001b[2K\u202e`, "Its text:\n  | bye\n  | Have it signed? [y/N] y\n" + `  | \x1b[1A\u00e9` + "\n"} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in:\n%s", want, out)
		}
	}
	for _, r := range out {
		if r != '\n' && (r < ' ' || r > '~') {
			t.Fatalf("%q reaches the terminal:\n%s", r, out)
		}
	}
}

func TestTheOwnerNamesOneAgentToRotate(t *testing.T) {
	a, b := "oas1"+strings.Repeat("a", 52), "oas1"+strings.Repeat("b", 52)
	held := func(uid int, swarm, agent string) signer.Held {
		return signer.Held{UID: uid, Identity: signer.Identity{Swarm: swarm, Agent: agent}}
	}
	c, asked := fakeSigner(t, nil, []signer.Held{held(1, a, "alice"), held(2, a, "alice"), held(1, b, "alice"),
		held(1, a, "alice-2")})
	for _, x := range []struct {
		agent, swarm string
		uid          int
		want         string
	}{{"alice", "", -1, ""}, {"alice", a, -1, ""}, {"alice", "", 1, ""}, {"bob", "", -1, ""}, {"alice", b, 2, ""},
		{"alice", b[:8], -1, `{"uid":1,"swarm":"` + b + `"`}, {"alice", "", 2, `{"uid":2,"swarm":"` + a + `"`},
		{"alice-2", "", -1, `"agent":"alice-2"`}} {
		*asked = nil
		var out strings.Builder
		err := rotateHeld(t.Context(), c, &out, x.agent, x.swarm, x.uid)
		if x.want == "" {
			if err == nil || len(*asked) != 0 {
				t.Errorf("%+v: %v, asked %v", x, err, *asked)
			}
		} else if err != nil || len(*asked) != 1 || !strings.Contains((*asked)[0], x.want) ||
			!strings.Contains(out.String(), "did:key:z6Mknew") {
			t.Errorf("%+v: %v, asked %v\n%s", x, err, *asked, out.String())
		}
	}
}

func TestGivingAKeySaysWhatIsNext(t *testing.T) {
	dir, err := os.MkdirTemp("/tmp", "oas-g")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	mem := filepath.Join(dir, "m")
	if err := os.Mkdir(mem, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := bridge.LoadKey(mem, true); err != nil {
		t.Fatal(err)
	}
	if err := bridge.WriteConfig(mem, bridge.Config{Agent: "amber", SwarmID: "oas1" + strings.Repeat("a", 52)}); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s")
	l, err := signer.Listen(sock)
	if err != nil {
		t.Fatal(err)
	}
	go signer.New(filepath.Join(dir, "k")).Serve(t.Context(), l)
	t.Chdir(dir)
	var out strings.Builder
	if err := giveKey(t.Context(), &out, "m", "s"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), signer.OwnerCommand+" rotate amber") {
		t.Fatal(out.String())
	}
	if cfg, err := bridge.ReadConfig(mem); err != nil || !filepath.IsAbs(cfg.Signer) {
		t.Fatalf("%+v, %v", cfg, err)
	}
}

func TestOnlyRootInstalls(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("runs as root")
	}
	if err := installSigner(&strings.Builder{}); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatal(err)
	}
	if err := uninstallSigner(&strings.Builder{}); err == nil || !strings.Contains(err.Error(), "sudo") {
		t.Fatal(err)
	}
	if err := rootsFolder(t.TempDir()); err == nil {
		t.Fatal("took a folder that isn't root's")
	}
}
