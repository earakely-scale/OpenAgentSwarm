package witness

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// testLog is a log a test grows and signs checkpoints of, as a host does.
type testLog struct {
	t      *testing.T
	origin string
	signer *tlog.Signer
	log    *tlog.Log
}

func newTestLog(t *testing.T, name, origin string) *testLog {
	t.Helper()
	s, err := tlog.NewSigner(name, proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	l, err := tlog.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return &testLog{t: t, origin: origin, signer: s, log: l}
}

func (l *testLog) grow(n int) {
	for i := 0; i < n; i++ {
		if _, err := l.log.Append(tlog.LeafFor([]byte{byte(l.log.Size()), byte(i)})); err != nil {
			l.t.Fatal(err)
		}
	}
}

func (l *testLog) checkpoint() []byte {
	n := l.log.Size()
	root, err := l.log.Root(n)
	if err != nil {
		l.t.Fatal(err)
	}
	cp, err := l.signer.Checkpoint(l.origin, n, root)
	if err != nil {
		l.t.Fatal(err)
	}
	return cp
}

func (l *testLog) request(old int64) []byte {
	var proof sumtlog.TreeProof
	if n := l.log.Size(); old > 0 && old < n {
		p, err := l.log.ConsistencyProof(n, old)
		if err != nil {
			l.t.Fatal(err)
		}
		proof = p
	}
	return tlog.AddCheckpointRequest(old, proof, l.checkpoint())
}

func post(t *testing.T, url string, body []byte) (int, string, string) {
	t.Helper()
	resp, err := http.Post(url+"/add-checkpoint", "text/plain", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	out, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header.Get("Content-Type"), string(out)
}

func newWitness(t *testing.T, dir string) (*Witness, string) {
	t.Helper()
	return newWitnessKey(t, dir, proto.NewKey())
}

func newWitnessKey(t *testing.T, dir string, key ed25519.PrivateKey) (*Witness, string) {
	t.Helper()
	w, err := New(dir, "witness.example/w1", key)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(w.Handler())
	t.Cleanup(srv.Close)
	return w, srv.URL
}

// TestAddCheckpointWire drives the witness with c2sp.org/tlog-witness requests written out byte by byte and checks
// each status the spec gives: 404 for a log it doesn't know, 403 for a checkpoint without a trusted signature, 400 for
// a malformed request or an old size past the checkpoint, 409 with its size, 422 for an inconsistent checkpoint,
// and 200 with a cosignature/v1 line.
func TestAddCheckpointWire(t *testing.T) {
	key := proto.NewKey()
	w, url := newWitnessKey(t, t.TempDir(), key)
	l := newTestLog(t, "log.example", "log.example/s/one/0")
	l.grow(5)

	if code, _, _ := post(t, url, l.request(0)); code != http.StatusNotFound {
		t.Fatalf("an unknown log: %d", code)
	}
	if err := w.AddLog(l.origin, l.signer.VKey); err != nil {
		t.Fatal(err)
	}
	impostor := newTestLog(t, "log.example", l.origin)
	impostor.grow(5)
	if code, _, _ := post(t, url, impostor.request(0)); code != http.StatusForbidden {
		t.Fatalf("a checkpoint signed by another key: %d", code)
	}
	cp := string(l.checkpoint())
	text, line, _ := strings.Cut(cp, "\n— log.example ")
	sig, _ := base64.StdEncoding.DecodeString(strings.TrimSuffix(line, "\n"))
	sig[len(sig)-1] ^= 1
	broken := text + "\n— log.example " + base64.StdEncoding.EncodeToString(sig) + "\n"
	if code, _, _ := post(t, url, []byte("old 0\n\n"+broken)); code != http.StatusForbidden {
		t.Fatalf("a trusted key's signature that doesn't verify: %d", code)
	}
	for _, bad := range []string{"old 00\n\n" + cp, "old 6\n\n" + cp, cp, "old 0\nnot base64\n\n" + cp} {
		if code, _, _ := post(t, url, []byte(bad)); code != http.StatusBadRequest {
			t.Fatalf("%q: %d", bad[:10], code)
		}
	}
	if code, _, _ := post(t, url, l.request(3)); code != http.StatusConflict {
		t.Fatalf("a wrong old size: %d", code)
	}

	code, ctype, out := post(t, url, l.request(0))
	if code != http.StatusOK || !strings.HasPrefix(out, "— witness.example/w1 ") || strings.Count(out, "\n") != 1 {
		t.Fatalf("first cosignature: %d %q", code, out)
	}
	if !strings.HasPrefix(ctype, "text/plain") {
		t.Fatalf("content type %q", ctype)
	}
	cosigned, err := tlog.AddCosignatures([]byte(cp), []byte(out), w.VKey())
	if err != nil || tlog.Cosigners(cosigned, []string{w.VKey()}) != 1 {
		t.Fatalf("the answer doesn't verify as the witness's cosignature: %v", err)
	}

	code, ctype, out = post(t, url, l.request(0))
	if code != http.StatusConflict || ctype != "text/x.tlog.size" || out != "5\n" {
		t.Fatalf("a stale old size: %d %q %q", code, ctype, out)
	}
	if code, _, out := post(t, url, l.request(5)); code != http.StatusOK {
		t.Fatalf("the same checkpoint again: %d %s", code, out)
	}

	fork := newTestLog(t, "log.example", l.origin)
	fork.signer = l.signer
	fork.grow(4)
	fork.log.Append(tlog.LeafFor([]byte("another history")))
	if code, _, _ := post(t, url, tlog.AddCheckpointRequest(5, nil, fork.checkpoint())); code != http.StatusUnprocessableEntity {
		t.Fatalf("a checkpoint at a size it already cosigned with another root: %d", code)
	}
	fork.grow(2)
	forkProof, _ := fork.log.ConsistencyProof(fork.log.Size(), 5)
	if code, _, _ := post(t, url, tlog.AddCheckpointRequest(5, forkProof, fork.checkpoint())); code != http.StatusUnprocessableEntity {
		t.Fatalf("a checkpoint that doesn't extend the one cosigned: %d", code)
	}

	l.grow(4)
	if code, _, _ := post(t, url, l.request(5)); code != http.StatusOK {
		t.Fatalf("an honest extension: %d", code)
	}

	// The witness's record survives a restart, and it answers the next request from the size it last cosigned.
	w2, err := New(w.dir, "witness.example/w1", key)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := w2.Add(context.Background(), l.request(5)); err == nil {
		t.Fatal("after a restart the witness forgot the size it cosigned")
	} else if c, ok := err.(ErrConflict); !ok || c.Size != 9 {
		t.Fatalf("after a restart: %v", err)
	}
}

func TestEmptyTrees(t *testing.T) {
	w, url := newWitness(t, t.TempDir())
	l := newTestLog(t, "log.example", "log.example")
	w.AddLog(l.origin, l.signer.VKey)
	bogus, _ := l.signer.Checkpoint(l.origin, 0, sumtlog.Hash{1})
	if code, _, _ := post(t, url, tlog.AddCheckpointRequest(0, nil, bogus)); code != http.StatusUnprocessableEntity {
		t.Fatalf("a size-0 checkpoint with a root other than the empty tree's: %d", code)
	}
	if code, _, out := post(t, url, l.request(0)); code != http.StatusOK {
		t.Fatalf("the empty tree: %d %s", code, out)
	}
	l.grow(3)
	if code, _, _ := post(t, url, tlog.AddCheckpointRequest(0, sumtlog.TreeProof{{1}}, l.checkpoint())); code != http.StatusUnprocessableEntity {
		t.Fatalf("a proof from size 0: %d", code)
	}
	if code, _, _ := post(t, url, l.request(0)); code != http.StatusOK {
		t.Fatal("from the empty tree to 3")
	}
}

// TestMonitoringCheckpoint reads the latest cosigned checkpoint at <origin hash>/checkpoint.
func TestMonitoringCheckpoint(t *testing.T) {
	w, url := newWitness(t, t.TempDir())
	l := newTestLog(t, "log.example", "log.example/s/one/0")
	w.AddLog(l.origin, l.signer.VKey)
	sum := sha256.Sum256([]byte(l.origin))
	get := func() (int, []byte) {
		resp, err := http.Get(url + "/" + hex.EncodeToString(sum[:]) + "/checkpoint")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, raw
	}
	if code, _ := get(); code != http.StatusNoContent {
		t.Fatalf("a log it knows, before any cosignature: %d", code)
	}
	other := sha256.Sum256([]byte("log.example/s/two/0"))
	if resp, err := http.Get(url + "/" + hex.EncodeToString(other[:]) + "/checkpoint"); err != nil ||
		resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a log it doesn't know: %v %v", resp, err)
	}
	l.grow(2)
	if code, _, _ := post(t, url, l.request(0)); code != http.StatusOK {
		t.Fatal(code)
	}
	code, raw := get()
	cp, err := tlog.ParseCheckpoint(raw, l.signer.VKey, w.VKey())
	if code != http.StatusOK || err != nil || cp.Size != 2 || len(cp.Signers) != 2 {
		t.Fatalf("%d %v %+v\n%s", code, err, cp, raw)
	}
}

// TestWitnessFollowsAHostsListsByDefault checks that a witness given only a host's list also reads, by default, the
// lists the host names at /witness/lists, a relay's among them, so it learns the relay's mailbox of a swarm and
// cosigns it on the relay's first request; and that it says so at /witness/sources. With following off it reads only
// the host's list and refuses the mailbox, which held a rules-5 committee's first handoff for good.
func TestWitnessFollowsAHostsListsByDefault(t *testing.T) {
	host := newTestLog(t, "host.example", "host.example/s/one/0")
	relayLog := newTestLog(t, "relay.example", "relay.example/r/oas1swarm")
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("GET /host/witness/logs", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "logs/v0\nvkey "+host.signer.VKey+"\norigin "+host.origin+"\n")
	})
	mux.HandleFunc("GET /host/witness/lists", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, srv.URL+"/relay/witness/logs\n")
	})
	mux.HandleFunc("GET /relay/witness/logs", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "logs/v0\nvkey "+relayLog.signer.VKey+"\norigin "+relayLog.origin+"\n")
	})
	relayLog.grow(1)
	for _, follow := range []bool{true, false} {
		w, url := newWitness(t, t.TempDir())
		w.FollowLists = follow
		w.AddLogList(context.Background(), srv.URL+"/host/witness/logs")
		code, _, out := post(t, url, relayLog.request(0))
		if follow != (code == http.StatusOK) {
			t.Fatalf("following lists %v: the relay's mailbox got %d %s", follow, code, out)
		}
		resp, err := http.Get(url + "/witness/sources")
		if err != nil {
			t.Fatal(err)
		}
		var src Sources
		json.NewDecoder(resp.Body).Decode(&src)
		resp.Body.Close()
		want := []string{srv.URL + "/host/witness/logs"}
		if follow {
			want = append(want, srv.URL+"/relay/witness/logs")
		}
		if src.FollowLists != follow || strings.Join(src.Lists, " ") != strings.Join(want, " ") {
			t.Fatalf("following lists %v: sources %+v", follow, src)
		}
	}
	if w, _ := newWitness(t, t.TempDir()); !w.FollowLists {
		t.Fatal("a new witness doesn't follow its hosts' lists")
	}
}

func TestLogLists(t *testing.T) {
	a := newTestLog(t, "a.example", "a.example/s/one/0")
	b := newTestLog(t, "b.example", "b.example/s/two/0")
	list := "# a host's swarms\n\nlogs/v0\nvkey " + a.signer.VKey + "\norigin " + a.origin + "\nqpd 1440\n" +
		"vkey " + a.signer.VKey + "\norigin " + b.origin + "\n" + // another host's swarm: refused
		"vkey " + b.signer.VKey + "\n" + // origin defaults to the key's name
		"vkey not-a-key\n"
	logs, err := ParseLogList([]byte(list))
	if err != nil || len(logs) != 3 || logs[0].Origin != a.origin || logs[2].Origin != "b.example" {
		t.Fatalf("%v %+v", err, logs)
	}
	for _, bad := range []string{"logs/v1\n", "logs/v0\norigin x\n"} {
		if _, err := ParseLogList([]byte(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}

	served := "logs/v0\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, served) }))
	defer srv.Close()
	file := filepath.Join(t.TempDir(), "list")
	os.WriteFile(file, []byte(list), 0o600)
	w, url := newWitness(t, t.TempDir())
	ctx := context.Background()
	w.AddLogList(ctx, file)
	w.AddLogList(ctx, srv.URL)
	if w.keys(a.origin) == nil || w.keys(b.origin) != nil || w.keys("b.example") == nil {
		t.Fatalf("from the file: %v", w.logs)
	}

	// A log the host creates after the last read is learned when its first checkpoint arrives.
	c := newTestLog(t, "a.example", "a.example/s/three/0")
	c.signer = a.signer
	served = "logs/v0\nvkey " + a.signer.VKey + "\norigin " + c.origin + "\n"
	c.grow(1)
	if code, _, out := post(t, url, c.request(0)); code != http.StatusOK {
		t.Fatalf("a new log on the list: %d %s", code, out)
	}

	// A list never changes the keys of a log the witness knows.
	served = "logs/v0\nvkey " + b.signer.VKey + "\norigin " + a.origin + "\n"
	w.Pull(ctx)
	if keys := w.keys(a.origin); len(keys) != 1 || keys[0] != a.signer.VKey {
		t.Fatalf("a list changed a known log's keys: %v", keys)
	}
}

// TestOldStateCarriesOver reads the logs.json of a witness from before the standard API, which pinned each log's host
// key on first sight, and keeps witnessing those logs from the size it had cosigned.
func TestOldStateCarriesOver(t *testing.T) {
	dir := t.TempDir()
	l := newTestLog(t, "log.example", "log.example/s/one/0")
	l.grow(4)
	root, _ := l.log.Root(4)
	old, _ := json.Marshal(map[string]any{l.origin: map[string]any{"host_vkey": l.signer.VKey, "size": 4, "root": root}})
	os.WriteFile(filepath.Join(dir, "logs.json"), old, 0o600)
	_, url := newWitness(t, dir)
	l.grow(2)
	if code, _, out := post(t, url, l.request(4)); code != http.StatusOK {
		t.Fatalf("%d %s", code, out)
	}
}

func TestInfo(t *testing.T) {
	w, url := newWitness(t, t.TempDir())
	resp, err := http.Get(url + "/info")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var in struct{ Name, VKey string }
	json.NewDecoder(resp.Body).Decode(&in)
	if in.VKey != w.VKey() || in.Name != "witness.example/w1" || !strings.Contains(in.VKey, "+") {
		t.Fatalf("%+v", in)
	}
}

// A witness must have recorded a size before it cosigns it: one that cosigned and then, restarted, forgot would
// cosign a fork of what it vouched for. A write that fails returns no cosignature and keeps the size recorded before,
// in memory and on disk, and a witness won't start without the state it can't read.
func TestWitnessCosignsOnlyWhatItRecorded(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes through the read-only folder this test uses to fail a write")
	}
	dir := t.TempDir()
	w, _ := newWitness(t, dir)
	l := newTestLog(t, "log.example", "log.example/s/one/0")
	if err := w.AddLog(l.origin, l.signer.VKey); err != nil {
		t.Fatal(err)
	}
	l.grow(2)
	if _, err := w.Add(context.Background(), l.request(0)); err != nil {
		t.Fatal(err)
	}
	l.grow(3)
	os.Chmod(dir, 0o500)
	out, err := w.Add(context.Background(), l.request(2))
	os.Chmod(dir, 0o700)
	if err == nil || out != nil {
		t.Fatal("the witness cosigned a checkpoint it couldn't record")
	}
	restarted, _ := newWitness(t, dir)
	for _, x := range []*Witness{w, restarted} {
		if got := x.logs[l.origin].Size; got != 2 {
			t.Fatalf("the witness holds size %d, want the 2 it recorded", got)
		}
	}
	torn := []byte(`{"log.example/s/one/0": {"size": 2, "ro`)
	if err := os.WriteFile(filepath.Join(dir, "logs.json"), torn, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := New(dir, "witness.example/w1", proto.NewKey()); err == nil {
		t.Fatal("a witness started without the state it can't read")
	}
}
