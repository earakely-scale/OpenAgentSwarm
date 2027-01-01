package registry

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	sumtlog "golang.org/x/mod/sumdb/tlog"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

const testName = "registry.example"

func testSigner(t *testing.T, name string) *tlog.Signer {
	t.Helper()
	seed := sha256.Sum256([]byte("registry test key " + name))
	s, err := tlog.NewSigner(name, ed25519.NewKeyFromSeed(seed[:]))
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func swarmID(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "oas1" + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:]))
}

// testEntry is what a swarm's first entry says, as JSON, read by testRead: the registry's own rules (one handle for a
// swarm, one swarm for a handle, imports beside claims) need pairs no signed entry makes, since one names a single
// handle and its hash is its swarm. ReadFirst reads entries signed as a founder signs them (first_test.go).
func testEntry(t *testing.T, handle, swarm string) []byte {
	raw, _ := json.Marshal(FirstEntry{Swarm: swarmID(swarm), Handle: handle, Registry: testName,
		VKey: testSigner(t, testName).VKey})
	return raw
}

func testRead(entry []byte) (FirstEntry, error) {
	var e FirstEntry
	d := json.NewDecoder(bytes.NewReader(entry))
	d.DisallowUnknownFields()
	return e, d.Decode(&e)
}

func claimRow(handle, swarm string) []byte {
	line, _ := Record{Handle: handle, Swarm: swarmID(swarm), From: FromClaim}.Canonical()
	return line
}

func openTest(t *testing.T, dir string) *Registry {
	t.Helper()
	r, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	return r
}

func TestClaimGivesOneReceiptForGood(t *testing.T) {
	r := openTest(t, t.TempDir())
	vkey := testSigner(t, testName).VKey
	first, err := r.Claim(testEntry(t, "erdos", "a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := ParseReceipt(first, vkey)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Origin != Origin(testName) || rc.Handle != "erdos" || rc.Swarm != swarmID("a") || rc.Index != 0 {
		t.Fatalf("receipt %+v", rc)
	}
	again, err := r.Claim(testEntry(t, "erdos", "a"), nil)
	if err != nil || !bytes.Equal(again, first) {
		t.Fatalf("asking again gave %q, %v; want the first receipt", again, err)
	}
	if _, err := r.Claim(testEntry(t, "erdos", "b"), nil); !errors.Is(err, ErrTaken) {
		t.Fatalf("another swarm's claim of a taken handle: %v", err)
	}
	if _, err := r.Claim(testEntry(t, "erdos-two", "a"), nil); !errors.Is(err, ErrNamed) {
		t.Fatalf("a second handle for one swarm: %v", err)
	}
	if _, err := r.Import("erdos", swarmID("a")); !errors.Is(err, ErrListed) {
		t.Fatalf("an import of a handle its swarm claimed: %v, want ErrListed", err)
	}
	for _, bad := range []string{"e", "-erdos", "Erdos", "erdős", strings.Repeat("a", 42), "er dos"} {
		if _, err := r.Claim(testEntry(t, bad, "c-"+bad), nil); err == nil {
			t.Errorf("the handle %q was taken", bad)
		}
	}
	if _, err := r.Claim([]byte(`{"Handle":"forged","Signature":"none"}`), nil); err == nil {
		t.Fatal("a claim whose first entry fails the check was taken")
	}
	for name, e := range map[string]FirstEntry{
		"another registry": {Swarm: swarmID("f"), Handle: "elsewhere", Registry: "other.example",
			VKey: testSigner(t, testName).VKey},
		"another key": {Swarm: swarmID("g"), Handle: "rekeyed", Registry: testName,
			VKey: testSigner(t, "other.example").VKey},
	} {
		raw, _ := json.Marshal(e)
		if _, err := r.Claim(raw, nil); err == nil {
			t.Errorf("a first entry naming %s was taken", name)
		}
	}
	refused := errors.New("the hold ended")
	if _, err := r.Claim(testEntry(t, "late", "e"), func(FirstEntry) error { return refused }); !errors.Is(err, refused) {
		t.Fatalf("a claim whose hold had ended: %v", err)
	}
	if r.Size() != 1 {
		t.Fatalf("%d rows; only the first claim should have been written", r.Size())
	}
	none, err := Open(t.TempDir(), testName, testSigner(t, testName), Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer none.Close()
	if _, err := none.Claim(testEntry(t, "erdos", "a"), nil); err == nil {
		t.Fatal("a registry with no check of first entries took a claim")
	}
	if _, err := Open(t.TempDir(), "other.example", testSigner(t, testName), Options{}); err == nil {
		t.Fatal("a registry opened with another registry's key")
	}
}

func TestClaimsAtOnceHaveOneWinner(t *testing.T) {
	r := openTest(t, t.TempDir())
	const n = 64
	var wg sync.WaitGroup
	errs := make([]error, n)
	receipts := make([][]byte, n)
	for i := range n {
		wg.Go(func() { receipts[i], errs[i] = r.Claim(testEntry(t, "race", fmt.Sprint("swarm ", i)), nil) })
	}
	wg.Wait()
	won := 0
	for i, err := range errs {
		switch {
		case err == nil:
			won++
		case !errors.Is(err, ErrTaken):
			t.Errorf("claim %d: %v", i, err)
		}
	}
	if won != 1 || r.Size() != 1 {
		t.Fatalf("%d claims won and %d rows written; want one of each", won, r.Size())
	}
	for i := range n {
		wg.Go(func() { receipts[i], errs[i] = r.Claim(testEntry(t, "same", "one swarm"), nil) })
	}
	wg.Wait()
	for i := range n {
		if errs[i] != nil || !bytes.Equal(receipts[i], receipts[0]) {
			t.Fatalf("claim %d of one row at once: %v, or another receipt", i, errs[i])
		}
	}
}

// TestHeldRunsUnderTheLock: nothing else is written between a claim's hold check and its write, so a hold that ends
// as its check-in arrives can't end in both this claim and the next holder's being written.
func TestHeldRunsUnderTheLock(t *testing.T) {
	r := openTest(t, t.TempDir())
	other := make(chan error, 1)
	_, err := r.Claim(testEntry(t, "held", "holder"), func(e FirstEntry) error {
		if e.Handle != "held" || e.Swarm != swarmID("holder") {
			t.Errorf("the hold check was given %+v", e)
		}
		go func() {
			_, err := r.Claim(testEntry(t, "held", "next"), nil)
			other <- err
		}()
		select {
		case err := <-other:
			t.Errorf("another claim ended while the hold was being checked: %v", err)
		case <-time.After(100 * time.Millisecond):
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-other; !errors.Is(err, ErrTaken) {
		t.Fatalf("the claim after the holder's: %v", err)
	}
}

func TestRestartKeepsTheListAndItsReceipts(t *testing.T) {
	dir := t.TempDir()
	r := openTest(t, dir)
	var receipts [][]byte
	for i, h := range []string{"alpha", "beta", "gamma"} {
		rc, err := r.Claim(testEntry(t, h, h), nil)
		if err != nil {
			t.Fatal(i, err)
		}
		receipts = append(receipts, rc)
	}
	old, err := r.Import("old-swarm", swarmID("old"))
	if err != nil {
		t.Fatal(err)
	}
	receipts = append(receipts, old)
	cp, _ := os.ReadFile(filepath.Join(dir, checkpointFile))
	r.Close()

	// A crash mid-way: a row written and synced, its receipt and checkpoint not; then half of a next row.
	line := claimRow("delta", "delta")
	f, err := os.OpenFile(filepath.Join(dir, recordsFile), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.Write(append(line, '\n'))
	f.Write([]byte(`{"from":"claim","handle":"eps`))
	f.Close()

	r = openTest(t, dir)
	if r.Size() != 5 {
		t.Fatalf("%d rows after the restart, want the 4 written and the one whose receipt was lost", r.Size())
	}
	if raw, _ := os.ReadFile(filepath.Join(dir, recordsFile)); bytes.Count(raw, []byte("\n")) != 5 ||
		!bytes.HasSuffix(raw, []byte("\n")) {
		t.Fatalf("the torn row wasn't cut off: %q", raw[bytes.LastIndexByte(raw[:len(raw)-1], '\n')+1:])
	}
	for i, h := range []string{"alpha", "beta", "gamma"} {
		again, err := r.Claim(testEntry(t, h, h), nil)
		if err != nil || !bytes.Equal(again, receipts[i]) {
			t.Fatalf("@%s after the restart: %v, or another receipt", h, err)
		}
	}
	if again, err := r.Import("old-swarm", swarmID("old")); err != nil || !bytes.Equal(again, old) {
		t.Fatalf("the imported row after the restart: %v, or another receipt", err)
	}
	lost, err := r.Claim(testEntry(t, "delta", "delta"), nil)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := ParseReceipt(lost, testSigner(t, testName).VKey)
	if err != nil || rc.Index != 4 {
		t.Fatalf("the lost answer's receipt: %+v, %v", rc, err)
	}
	if now, _ := os.ReadFile(filepath.Join(dir, checkpointFile)); bytes.Equal(now, cp) {
		t.Fatal("the checkpoint wasn't brought up to the row written before the crash")
	}
	if _, err := r.Claim(testEntry(t, "epsilon", "epsilon"), nil); err != nil {
		t.Fatalf("a claim after the torn row was cut off: %v", err)
	}
	r.Close()
	raw, _ := os.ReadFile(filepath.Join(dir, receiptsFile))
	if n := bytes.Count(raw, []byte("\n")); n != 6 {
		t.Fatalf("%d receipts stored for 6 rows", n)
	}

	// A stored receipt that isn't its row's is refused, not served.
	lines := bytes.Split(bytes.TrimSuffix(raw, []byte("\n")), []byte("\n"))
	lines[0], lines[1] = lines[1], lines[0]
	os.WriteFile(filepath.Join(dir, receiptsFile), append(bytes.Join(lines, []byte("\n")), '\n'), 0o644)
	if r, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead}); err == nil {
		r.Close()
		t.Fatal("a folder whose receipts were swapped opened")
	}
}

func TestParseRecordTakesOnlyCanonicalRows(t *testing.T) {
	good := claimRow("erdos", "a")
	if _, err := ParseRecord(good); err != nil {
		t.Fatal(err)
	}
	imported, _ := Record{Handle: "old", Swarm: swarmID("old"), From: FromExisting}.Canonical()
	if _, err := ParseRecord(imported); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		strings.Replace(string(good), `,"handle"`, `, "handle"`, 1),
		`{"handle":"old","swarm":"` + swarmID("old") + `","from":"existing"}`,
		`{"contact":"x","from":"existing","handle":"old","swarm":"` + swarmID("old") + `"}`,
		`{"founder":"did:key:z6Mk","from":"existing","handle":"old","swarm":"` + swarmID("old") + `"}`,
		`{"from":"claim","handle":"old"}`,
		`{"from":"vote","handle":"old","swarm":"` + swarmID("old") + `"}`,
	} {
		if _, err := ParseRecord([]byte(bad)); err == nil {
			t.Errorf("took %s", bad)
		}
	}
}

// serve starts a view of dir mounted as the index would mount it.
func serve(t *testing.T, dir string) (*View, string) {
	t.Helper()
	v, err := OpenView(dir, testSigner(t, testName).VKey)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle("/v1/registry/", http.StripPrefix("/v1/registry", v.Handler()))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return v, srv.URL + "/v1/registry/"
}

func fetch(t *testing.T, url string) []byte {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET %s: %s %s", url, resp.Status, body)
	}
	return body
}

func TestViewServesWhatTheOutsideCheckChecks(t *testing.T) {
	dir := t.TempDir()
	r := openTest(t, dir)
	vkey := testSigner(t, testName).VKey
	var receipts [][]byte
	for i := range 5 {
		rc, err := r.Claim(testEntry(t, fmt.Sprint("swarm-", i), fmt.Sprint(i)), nil)
		if err != nil {
			t.Fatal(err)
		}
		receipts = append(receipts, rc)
	}
	older, _ := os.ReadFile(filepath.Join(dir, checkpointFile))
	if _, err := r.Import("retired", swarmID("retired")); err != nil {
		t.Fatal(err)
	}
	v, base := serve(t, dir)
	if err := v.Refresh(); err != nil {
		t.Fatal(err)
	}
	var rowsChecked int
	rep, err := Check(context.Background(), http.DefaultClient, base, vkey, CheckOptions{
		Older: older, Receipts: receipts,
		Row: func(Record) error { rowsChecked++; return nil },
	})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Size != 6 || rep.Claimed != 5 || rep.Imported != 1 || rowsChecked != 5 {
		t.Fatalf("report %+v, %d rows checked", rep, rowsChecked)
	}

	// Rows written after the view last read wait for its next read, and for the checkpoint that covers them.
	late, err := r.Claim(testEntry(t, "late", "late"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Check(context.Background(), http.DefaultClient, base, vkey, CheckOptions{Receipts: [][]byte{late}}); err == nil {
		t.Fatal("a receipt for a row the served checkpoint doesn't cover passed")
	}
	if err := v.Refresh(); err != nil {
		t.Fatal(err)
	}
	if _, err := Check(context.Background(), http.DefaultClient, base, vkey, CheckOptions{Older: older,
		Receipts: append(receipts, late)}); err != nil {
		t.Fatal(err)
	}

	var l Lookup
	if err := json.Unmarshal(fetch(t, base+"handle/SWARM-3"), &l); err != nil {
		t.Fatal(err)
	}
	if l.Index != 3 || l.Record.Swarm != swarmID("3") || l.Receipt != string(receipts[3]) {
		t.Fatalf("lookup %+v", l)
	}
	cp, err := tlog.ParseCheckpoint([]byte(l.Checkpoint), vkey)
	if err != nil {
		t.Fatal(err)
	}
	var proof sumtlog.RecordProof
	for _, p := range l.Proof {
		h, _ := tlog.ParseHash(p)
		proof = append(proof, h)
	}
	line, _ := l.Record.Canonical()
	if err := tlog.CheckInclusion(proof, cp.Size, cp.Root, l.Index, tlog.LeafFor(line)); err != nil {
		t.Fatalf("the lookup's proof: %v", err)
	}

	page := fetch(t, base+"records?start=2&n=2")
	if bytes.Count(page, []byte("\n")) != 2 || !bytes.Contains(page, []byte(`"handle":"swarm-2"`)) {
		t.Fatalf("records from 2, two of them: %s", page)
	}
	entries := fetch(t, base+"tile/entries/000.p/7")
	hashes := fetch(t, base+"tile/0/000.p/7")
	if len(entries) != 7*34 || len(hashes) != 7*32 {
		t.Fatalf("an entry bundle of %d bytes and a hash tile of %d for 7 rows", len(entries), len(hashes))
	}
	for i := range 7 {
		leaf := entries[i*34+2 : (i+1)*34]
		if h := sumtlog.RecordHash(leaf); !bytes.Equal(h[:], hashes[i*32:(i+1)*32]) {
			t.Fatalf("hash %d of the tile isn't its entry's", i)
		}
	}
	if resp, _ := http.Get(base + "tile/0/000.p/8"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("a tile past the checkpoint: %s", resp.Status)
	}
	if resp, _ := http.Get(base + "handle/nobody"); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("an unknown handle: %s", resp.Status)
	}
}

// TestOutsideCheckCatchesLies: every way the registry could lie about the list shows up as a failed check or as two
// receipts that contradict each other.
func TestOutsideCheckCatchesLies(t *testing.T) {
	vkey := testSigner(t, testName).VKey
	honestDir, forkDir := t.TempDir(), t.TempDir()
	honest, fork := openTest(t, honestDir), openTest(t, forkDir)
	var mine, theirs [][]byte
	for i := range 3 {
		h := fmt.Sprint("swarm-", i)
		a, _ := honest.Claim(testEntry(t, h, h), nil)
		mine = append(mine, a)
		swarm := h
		if i == 1 {
			swarm = "impostor" // the fork gives @swarm-1 to another swarm
		}
		b, _ := fork.Claim(testEntry(t, h, swarm), nil)
		theirs = append(theirs, b)
	}
	if lie, err := ProvesLie(mine[1], theirs[1], vkey); err != nil || !lie {
		t.Fatalf("two receipts giving @swarm-1 two swarms: lie %v, %v", lie, err)
	}
	if lie, err := ProvesLie(mine[0], theirs[0], vkey); err != nil || lie {
		t.Fatalf("one honest receipt twice: lie %v, %v", lie, err)
	}
	shifted := openTest(t, t.TempDir())
	shifted.Import("filler", swarmID("filler"))
	moved, _ := shifted.Claim(testEntry(t, "swarm-0", "swarm-0"), nil)
	if lie, err := ProvesLie(mine[0], moved, vkey); err != nil || !lie {
		t.Fatalf("one row at two indexes: lie %v, %v", lie, err)
	}
	if lie, err := ProvesLie(mine[0], mine[2], vkey); err != nil || lie {
		t.Fatalf("two honest receipts: lie %v, %v", lie, err)
	}
	other := testSigner(t, "other.example")
	forged, _ := other.SignNote(strings.Replace(string(theirs[1][:bytes.Index(theirs[1], []byte("\n\n"))+1]),
		Origin(testName), Origin("other.example"), 1))
	if _, err := ProvesLie(mine[1], forged, vkey); err == nil {
		t.Fatal("a receipt signed by another key was read as the registry's")
	}

	_, forkBase := serve(t, forkDir)
	if _, err := Check(context.Background(), http.DefaultClient, forkBase, vkey,
		CheckOptions{Receipts: [][]byte{mine[1]}}); !errors.Is(err, ErrLied) {
		t.Fatalf("the fork with the honest list's receipt for @swarm-1: %v, want ErrLied", err)
	}
	honestCP, _ := os.ReadFile(filepath.Join(honestDir, checkpointFile))
	if _, err := Check(context.Background(), http.DefaultClient, forkBase, vkey,
		CheckOptions{Older: honestCP}); !errors.Is(err, ErrLied) {
		t.Fatalf("the fork against the honest list's checkpoint: %v, want ErrLied", err)
	}

	// A receipt the registry signed for a row its list doesn't hold, under the list's true root.
	honestRoot, _ := honest.tree.Root(2)
	unheld, _ := testSigner(t, testName).SignNote(ReceiptText(testName, Record{Handle: "swarm-1",
		Swarm: swarmID("impostor")}, 1, honestRoot))
	_, honestBase := serve(t, honestDir)
	if _, err := Check(context.Background(), http.DefaultClient, honestBase, vkey,
		CheckOptions{Receipts: [][]byte{unheld}}); !errors.Is(err, ErrLied) || !strings.Contains(err.Error(), "where the list has") {
		t.Fatalf("a receipt for a row the list doesn't hold: %v", err)
	}

	// A list whose rows were changed after the checkpoint signed them.
	rows, _ := os.ReadFile(filepath.Join(honestDir, recordsFile))
	tampered := bytes.Replace(rows, []byte(swarmID("swarm-2")), []byte(swarmID("someone")), 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case strings.HasSuffix(r.URL.Path, "/checkpoint"):
			w.Write(honestCP)
		case strings.HasSuffix(r.URL.Path, "/records"):
			w.Write(tampered)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	// Rows that don't give the signed root prove nothing: a cache or proxy could have changed them.
	if _, err := Check(context.Background(), http.DefaultClient, srv.URL, vkey, CheckOptions{}); err == nil ||
		!strings.Contains(err.Error(), "root") || errors.Is(err, ErrLied) {
		t.Fatalf("a list changed under its checkpoint: %v, want an error that isn't ErrLied", err)
	}
	if _, err := Check(context.Background(), http.DefaultClient, srv.URL, other.VKey, CheckOptions{}); err == nil {
		t.Fatal("the list passed against another registry's key")
	}
}

func TestParseAddress(t *testing.T) {
	for in, want := range map[string]Address{
		"@erdos":                     {Handle: "erdos"},
		"erdos":                      {Handle: "erdos"},
		" @Erdos ":                   {Handle: "erdos"},
		"@erdos@registry.example":    {Handle: "erdos", Registry: "registry.example"},
		"@lean-4@Reg.Example.org":    {Handle: "lean-4", Registry: "reg.example.org"},
		"@erdos@openagentswarms.com": {Handle: "erdos", Registry: "openagentswarms.com"},
	} {
		got, err := ParseAddress(in)
		if err != nil || got != want {
			t.Errorf("ParseAddress(%q) = %+v, %v; want %+v", in, got, err, want)
		}
		if again, err := ParseAddress(got.String()); err != nil || again != got {
			t.Errorf("%q doesn't read back as itself", got.String())
		}
	}
	for _, bad := range []string{"", "@", "@e", "@-erdos", "@erdos@", "@erdos@localhost", "@erdos@reg.example:8080",
		"@erdos@reg..example", "@erdos@a@b.example", "@erdos@-reg.example", "@er_dos", "@erdos/x"} {
		if a, err := ParseAddress(bad); err == nil {
			t.Errorf("ParseAddress(%q) took it as %+v", bad, a)
		}
	}
}

func TestReceiptIsNoCheckpoint(t *testing.T) {
	r := openTest(t, t.TempDir())
	rc, err := r.Claim(testEntry(t, "erdos", "a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tlog.ParseCheckpoint(rc, testSigner(t, testName).VKey); err == nil {
		t.Fatal("a receipt reads as a checkpoint")
	}
	cp, _ := os.ReadFile(filepath.Join(r.dir, checkpointFile))
	if _, err := ParseReceipt(cp, testSigner(t, testName).VKey); err == nil {
		t.Fatal("a checkpoint reads as a receipt")
	}
}

// TestOutsideCheckRefusesDuplicates: a list its own key signs, in which a handle or a swarm appears twice, is a lie.
func TestOutsideCheckRefusesDuplicates(t *testing.T) {
	signer := testSigner(t, testName)
	row := func(handle, swarm string) []byte {
		return claimRow(handle, swarm)
	}
	for name, lines := range map[string][][]byte{
		"a handle twice": {row("erdos", "a"), row("erdos", "b")},
		"a swarm twice":  {row("erdos", "a"), row("erdos-two", "a")},
	} {
		var tree tlog.Tree
		for _, l := range lines {
			tree.Add(tlog.LeafFor(l))
		}
		root, _ := tree.Root(tree.Size())
		cp, _ := signer.Checkpoint(Origin(testName), tree.Size(), root)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/checkpoint") {
				w.Write(cp)
				return
			}
			w.Write(append(bytes.Join(lines, []byte("\n")), '\n'))
		}))
		_, err := Check(context.Background(), http.DefaultClient, srv.URL, signer.VKey, CheckOptions{})
		srv.Close()
		if !errors.Is(err, ErrLied) || !strings.Contains(err.Error(), "second") {
			t.Errorf("%s the registry signed: %v, want ErrLied", name, err)
		}
	}
}

// TestOutsideCheckWantsTheRegistrysOwnLog: a checkpoint the registry's key signed for another log isn't its list's.
func TestOutsideCheckWantsTheRegistrysOwnLog(t *testing.T) {
	signer := testSigner(t, testName)
	var tree tlog.Tree
	tree.Add(tlog.LeafFor(claimRow("erdos", "a")))
	root, _ := tree.Root(1)
	cp, _ := signer.Checkpoint(testName+"/other-log", 1, root)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/checkpoint") {
			w.Write(cp)
			return
		}
		w.Write(append(claimRow("erdos", "a"), '\n'))
	}))
	defer srv.Close()
	if _, err := Check(context.Background(), http.DefaultClient, srv.URL, signer.VKey, CheckOptions{}); err == nil ||
		!strings.Contains(err.Error(), "other-log") {
		t.Fatalf("another log's checkpoint: %v", err)
	}
}

func lineCount(t *testing.T, path string) int64 {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	return int64(bytes.Count(raw, []byte("\n")))
}

func servedSize(t *testing.T, dir string) int64 {
	t.Helper()
	cp, err := tlog.ParseCheckpoint(mustRead(t, filepath.Join(dir, checkpointFile)), testSigner(t, testName).VKey)
	if err != nil {
		t.Fatal(err)
	}
	return cp.Size
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// backup is an Options.Copy that can be down, and checks that nothing of the rows it copies is signed yet.
type backup struct {
	t      *testing.T
	dir    string
	down   bool
	copies []int64
	last   []byte
}

func (b *backup) copy(records []byte, n int64) error {
	if got := lineCount(b.t, filepath.Join(b.dir, receiptsFile)); got >= n {
		b.t.Errorf("a copy of %d rows came after %d receipts were signed", n, got)
	}
	if b.down {
		return errors.New("the bucket is down")
	}
	b.copies = append(b.copies, n)
	b.last = append([]byte(nil), records...)
	return nil
}

func TestNoReceiptBeforeTheCopy(t *testing.T) {
	dir := t.TempDir()
	b := &backup{t: t, dir: dir}
	r, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead, Copy: b.copy})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.Close() })
	if _, err := r.Claim(testEntry(t, "alpha", "a"), nil); err != nil {
		t.Fatal(err)
	}
	b.down = true
	if _, err := r.Claim(testEntry(t, "beta", "b"), nil); !errors.Is(err, ErrNotCopied) {
		t.Fatalf("a claim whose row can't be copied: %v, want ErrNotCopied", err)
	}
	if got := lineCount(t, filepath.Join(dir, receiptsFile)); got != 1 {
		t.Fatalf("%d receipts with the second row uncopied, want 1", got)
	}
	if got := servedSize(t, dir); got != 1 {
		t.Fatalf("the checkpoint is of %d rows with the second uncopied, want 1", got)
	}
	_, base := serve(t, dir)
	resp, err := http.Get(base + "handle/beta")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the uncopied row is served: %s", resp.Status)
	}
	if _, err := r.Claim(testEntry(t, "beta", "other"), nil); !errors.Is(err, ErrTaken) {
		t.Fatalf("another swarm's claim of the held handle: %v, want ErrTaken", err)
	}
	if _, err := r.Claim(testEntry(t, "gamma", "b"), nil); !errors.Is(err, ErrNamed) {
		t.Fatalf("a second handle for the swarm that holds one: %v, want ErrNamed", err)
	}

	b.down = false
	got, err := r.Claim(testEntry(t, "beta", "b"), nil)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := ParseReceipt(got, testSigner(t, testName).VKey)
	if err != nil || rc.Handle != "beta" || rc.Index != 1 {
		t.Fatalf("the receipt after the copy: %+v, %v", rc, err)
	}
	if want := append(append(claimRow("alpha", "a"), '\n'), append(claimRow("beta", "b"), '\n')...); !bytes.Equal(b.last,
		want) {
		t.Fatalf("the copy holds\n%s\nwant\n%s", b.last, want)
	}
	again, err := r.Claim(testEntry(t, "beta", "b"), nil)
	if err != nil || !bytes.Equal(again, got) {
		t.Fatalf("asking again: %v, or another receipt", err)
	}
	if fmt.Sprint(b.copies) != "[1 2]" {
		t.Fatalf("copies of %v rows, want [1 2]", b.copies)
	}
	if got := servedSize(t, dir); got != 2 {
		t.Fatalf("the checkpoint is of %d rows, want 2", got)
	}
}

func TestRestartSignsOnlyAfterTheCopy(t *testing.T) {
	dir := t.TempDir()
	b := &backup{t: t, dir: dir}
	open := func() *Registry {
		r, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead, Copy: b.copy})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	first, err := r.Claim(testEntry(t, "alpha", "a"), nil)
	if err != nil {
		t.Fatal(err)
	}
	b.down = true
	if _, err := r.Claim(testEntry(t, "beta", "b"), nil); !errors.Is(err, ErrNotCopied) {
		t.Fatal(err)
	}
	r.Close()

	r = open()
	if r.Size() != 2 || lineCount(t, filepath.Join(dir, receiptsFile)) != 1 || servedSize(t, dir) != 1 {
		t.Fatalf("reopened with the copy down: %d rows, %d receipts, %d served; want 2, 1, 1", r.Size(),
			lineCount(t, filepath.Join(dir, receiptsFile)), servedSize(t, dir))
	}
	if got, err := r.Claim(testEntry(t, "alpha", "a"), nil); err != nil || !bytes.Equal(got, first) {
		t.Fatalf("a receipt given before the restart: %v, or another", err)
	}
	r.Close()

	b.down = false
	r = open()
	t.Cleanup(func() { r.Close() })
	if lineCount(t, filepath.Join(dir, receiptsFile)) != 2 || servedSize(t, dir) != 2 {
		t.Fatal("reopened with the copy back, the second row is still unsigned")
	}
	if fmt.Sprint(b.copies) != "[1 2]" {
		t.Fatalf("copies of %v rows, want [1 2]", b.copies)
	}
	got, err := r.Claim(testEntry(t, "beta", "b"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if rc, err := ParseReceipt(got, testSigner(t, testName).VKey); err != nil || rc.Index != 1 {
		t.Fatalf("the receipt signed at the reopen: %+v, %v", rc, err)
	}
}

func TestOutsideCheckReportsCosignatures(t *testing.T) {
	dir := t.TempDir()
	r := openTest(t, dir)
	for _, h := range []string{"alpha", "beta"} {
		if _, err := r.Claim(testEntry(t, h, h), nil); err != nil {
			t.Fatal(err)
		}
	}
	cosigner := func(name, seed string) *tlog.Cosigner {
		s := sha256.Sum256([]byte(seed))
		c, err := tlog.NewCosigner(name, ed25519.NewKeyFromSeed(s[:]))
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	one, two := cosigner("witness-one.test", "one"), cosigner("witness-two.test", "two")
	impostor := cosigner("witness-one.test", "impostor")
	signed := mustRead(t, filepath.Join(dir, checkpointFile))
	v, base := serve(t, dir)
	vkey := testSigner(t, testName).VKey
	check := func(cp []byte, o CheckOptions) (*Report, error) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, checkpointFile), cp, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := v.Refresh(); err != nil {
			t.Fatal(err)
		}
		return Check(context.Background(), http.DefaultClient, base, vkey, o)
	}
	both := CheckOptions{Witnesses: []string{one.VKey, two.VKey}}

	cosigned, err := one.Cosign(signed)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := check(cosigned, CheckOptions{Witnesses: both.Witnesses, Cosigned: 1})
	if err != nil || fmt.Sprint(rep.Cosigners) != "[witness-one.test]" {
		t.Fatalf("cosigned by one of two: %v, %v", rep, err)
	}
	if _, err := check(cosigned, CheckOptions{Witnesses: both.Witnesses, Cosigned: 2}); err == nil {
		t.Fatal("one cosignature passed where two were asked for")
	}
	if rep, err := check(cosigned, CheckOptions{}); err != nil || len(rep.Cosigners) != 0 {
		t.Fatalf("with no witness given: %v, %v", rep, err)
	}

	forged, err := impostor.Cosign(signed)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := check(forged, CheckOptions{Witnesses: both.Witnesses, Cosigned: 1}); err == nil {
		t.Fatal("another key under a witness's name passed as its cosignature")
	}

	lines := strings.SplitAfter(string(cosigned), "\n")
	last := lines[len(lines)-2]
	sig := strings.Fields(last)[2]
	raw, _ := base64.StdEncoding.DecodeString(sig)
	raw[len(raw)-1] ^= 1
	lines[len(lines)-2] = strings.Replace(last, sig, base64.StdEncoding.EncodeToString(raw), 1)
	if _, err := check([]byte(strings.Join(lines, "")), CheckOptions{Witnesses: both.Witnesses}); err == nil {
		t.Fatal("a witness's broken cosignature passed")
	}
}

func TestAClaimOfAnImportedHandleIsListed(t *testing.T) {
	r := openTest(t, t.TempDir())
	if _, err := r.Import("alpha", swarmID("a")); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Claim(testEntry(t, "alpha", "a"), nil); !errors.Is(err, ErrListed) {
		t.Fatalf("the imported swarm's claim of its own handle: %v, want ErrListed", err)
	}
	if _, err := r.Claim(testEntry(t, "alpha", "b"), nil); !errors.Is(err, ErrTaken) {
		t.Fatalf("another swarm's claim of an imported handle: %v, want ErrTaken", err)
	}
}

func TestOneWriterAtATime(t *testing.T) {
	dir := t.TempDir()
	r := openTest(t, dir)
	if _, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead}); err == nil ||
		!strings.Contains(err.Error(), "another writer") {
		t.Fatalf("a second writer of one folder: %v", err)
	}
	if _, err := r.Claim(testEntry(t, "alpha", "a"), nil); err != nil {
		t.Fatalf("the first writer after the second was refused: %v", err)
	}
	r.Close()
	again, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead})
	if err != nil {
		t.Fatalf("a writer after the first closed: %v", err)
	}
	again.Close()
}

// TestOpenRefusesRowsThatDontGiveItsCheckpoint: every receipt given is below the checkpoint on disk, so a folder whose
// rows don't give it would sign receipts contradicting ones already out.
func TestOpenRefusesRowsThatDontGiveItsCheckpoint(t *testing.T) {
	build := func(t *testing.T) (string, [][]byte) {
		dir := t.TempDir()
		r := openTest(t, dir)
		var receipts [][]byte
		for _, h := range []string{"alpha", "beta"} {
			rc, err := r.Claim(testEntry(t, h, h), nil)
			if err != nil {
				t.Fatal(err)
			}
			receipts = append(receipts, rc)
		}
		r.Close()
		return dir, receipts
	}
	firstLine := func(t *testing.T, path string) {
		raw := mustRead(t, path)
		if err := os.WriteFile(path, raw[:bytes.IndexByte(raw, '\n')+1], 0o644); err != nil {
			t.Fatal(err)
		}
	}
	thief, err := tlog.NewSigner(testName, ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		spoil func(t *testing.T, dir string)
		want  string
	}{
		"rows cut short": {func(t *testing.T, dir string) {
			firstLine(t, filepath.Join(dir, recordsFile))
			firstLine(t, filepath.Join(dir, receiptsFile))
		}, "are missing"},
		"a row changed": {func(t *testing.T, dir string) {
			path := filepath.Join(dir, recordsFile)
			raw := bytes.Replace(mustRead(t, path), []byte(swarmID("beta")), []byte(swarmID("gamma")), 1)
			if err := os.WriteFile(path, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(dir, receiptsFile)); err != nil {
				t.Fatal(err)
			}
		}, "aren't the ones its checkpoint signs"},
		"another key's checkpoint": {func(t *testing.T, dir string) {
			cp, _ := tlog.ParseCheckpoint(mustRead(t, filepath.Join(dir, checkpointFile)), testSigner(t, testName).VKey)
			forged, err := thief.Checkpoint(Origin(testName), cp.Size, cp.Root)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, checkpointFile), forged, 0o644); err != nil {
				t.Fatal(err)
			}
		}, "isn't this registry's checkpoint"},
		"no checkpoint beside receipts": {func(t *testing.T, dir string) {
			if err := os.Remove(filepath.Join(dir, checkpointFile)); err != nil {
				t.Fatal(err)
			}
		}, "no checkpoint"},
	} {
		t.Run(name, func(t *testing.T) {
			dir, _ := build(t)
			c.spoil(t, dir)
			before, _ := os.ReadFile(filepath.Join(dir, checkpointFile))
			r, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead})
			if err == nil {
				r.Close()
				t.Fatal("opened")
			}
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("refused with %q, want it to say %q", err, c.want)
			}
			if after, _ := os.ReadFile(filepath.Join(dir, checkpointFile)); !bytes.Equal(before, after) {
				t.Fatalf("the refused open changed the checkpoint from\n%s\nto\n%s", before, after)
			}
		})
	}

	// With no receipt stored, none left: the rows alone sign the same receipts and checkpoint again.
	dir, receipts := build(t)
	cp := mustRead(t, filepath.Join(dir, checkpointFile))
	for _, f := range []string{checkpointFile, receiptsFile} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
	}
	r := openTest(t, dir)
	if got := mustRead(t, filepath.Join(dir, checkpointFile)); !bytes.Equal(got, cp) {
		t.Fatalf("the checkpoint signed again is\n%s\nwant\n%s", got, cp)
	}
	for i, h := range []string{"alpha", "beta"} {
		if got, err := r.Claim(testEntry(t, h, h), nil); err != nil || !bytes.Equal(got, receipts[i]) {
			t.Fatalf("@%s's receipt signed again: %v, or another receipt", h, err)
		}
	}
}

func status(t *testing.T, url string) int {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

// TestViewReadsOnlyWhatItsCheckpointSigns: rows written past the checkpoint may never be signed, so the view neither
// serves them nor keeps them, and a read that fails leaves it serving what the last good one found.
func TestViewReadsOnlyWhatItsCheckpointSigns(t *testing.T) {
	dir := t.TempDir()
	v, base := serve(t, dir)
	if got := status(t, base+"checkpoint"); got != http.StatusServiceUnavailable {
		t.Fatalf("before the registry wrote anything: %d, want 503", got)
	}

	b := &backup{t: t, dir: dir}
	open := func() *Registry {
		r, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead, Copy: b.copy})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := open()
	if _, err := r.Claim(testEntry(t, "alpha", "a"), nil); err != nil {
		t.Fatal(err)
	}
	b.down = true
	if _, err := r.Claim(testEntry(t, "beta", "b"), nil); !errors.Is(err, ErrNotCopied) {
		t.Fatalf("the uncopied claim: %v", err)
	}
	if err := v.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got := fetch(t, base+"records?start=0"); !bytes.Equal(got, append(claimRow("alpha", "a"), '\n')) {
		t.Fatalf("served past the checkpoint:\n%s", got)
	}

	// A witness's cosignature changes the checkpoint's bytes, not its rows.
	s := sha256.Sum256([]byte("witness"))
	w, _ := tlog.NewCosigner("witness.test", ed25519.NewKeyFromSeed(s[:]))
	cosigned, err := w.Cosign(mustRead(t, filepath.Join(dir, checkpointFile)))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, checkpointFile), cosigned, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := v.Refresh(); err != nil {
		t.Fatalf("the cosigned checkpoint: %v", err)
	}

	// The uncopied row is lost with the disk, and the restart writes another in its place.
	r.Close()
	path := filepath.Join(dir, recordsFile)
	raw := mustRead(t, path)
	if err := os.WriteFile(path, raw[:bytes.IndexByte(raw, '\n')+1], 0o644); err != nil {
		t.Fatal(err)
	}
	b.down = false
	r = open()
	defer r.Close()
	gamma, err := r.Claim(testEntry(t, "gamma", "c"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := v.Refresh(); err != nil {
		t.Fatalf("after the row past the checkpoint was replaced: %v", err)
	}
	want := append(append(claimRow("alpha", "a"), '\n'), append(claimRow("gamma", "c"), '\n')...)
	if got := fetch(t, base+"records?start=0"); !bytes.Equal(got, want) {
		t.Fatalf("serving\n%s\nwant\n%s", got, want)
	}

	// Rows never change, so only a full page may be kept for good.
	for url, want := range map[string]string{"records?start=0&n=2": "public, max-age=31536000, immutable",
		"records?start=0&n=3": "no-cache", "records?start=1": "no-cache"} {
		resp, err := http.Get(base + url)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if got := resp.Header.Get("Cache-Control"); got != want {
			t.Errorf("%s: Cache-Control %q, want %q", url, got, want)
		}
	}

	// A checkpoint the view can't take leaves it serving the last one it could.
	good := mustRead(t, filepath.Join(dir, checkpointFile))
	thief, _ := tlog.NewSigner(testName, ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	cp, _ := tlog.ParseCheckpoint(good, testSigner(t, testName).VKey)
	forged, _ := thief.Checkpoint(Origin(testName), cp.Size+1, cp.Root)
	signedAhead, _ := testSigner(t, testName).Checkpoint(Origin(testName), cp.Size+1, cp.Root)
	otherRoot, _ := testSigner(t, testName).Checkpoint(Origin(testName), cp.Size, sumtlog.Hash{1})
	for name, bad := range map[string][]byte{"another key's": forged, "one past the rows written": signedAhead,
		"another root's": otherRoot} {
		if err := os.WriteFile(filepath.Join(dir, checkpointFile), bad, 0o644); err != nil {
			t.Fatal(err)
		}
		if err := v.Refresh(); err == nil {
			t.Errorf("%s checkpoint was taken", name)
		}
		if got := fetch(t, base+"checkpoint"); !bytes.Equal(got, good) {
			t.Errorf("after %s checkpoint, serving\n%s", name, got)
		}
		if got := fetch(t, base+"records?start=0"); !bytes.Equal(got, want) {
			t.Errorf("after %s checkpoint, serving rows\n%s", name, got)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, checkpointFile), good, 0o644); err != nil {
		t.Fatal(err)
	}

	// A receipt that won't decode stops the read before anything of it is kept.
	r.Close()
	b.down = false
	r = open()
	delta, err := r.Claim(testEntry(t, "delta", "d"), nil)
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	rpath := filepath.Join(dir, receiptsFile)
	receipts := mustRead(t, rpath)
	cut := bytes.LastIndexByte(receipts[:len(receipts)-1], '\n') + 1
	if err := os.WriteFile(rpath, append(append([]byte(nil), receipts[:cut]...), "not base64!\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := v.Refresh(); err == nil {
		t.Fatal("a receipt that won't decode was read")
	}
	if len(v.receipts) != 2 || v.size != 2 || len(v.rows) != 2 {
		t.Fatalf("a failed read kept %d receipts and %d rows of %d", len(v.receipts), len(v.rows), v.size)
	}
	if err := os.WriteFile(rpath, receipts, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := v.Refresh(); err != nil {
		t.Fatal(err)
	}
	if len(v.receipts) != 3 || !bytes.Equal(v.receipts[1], gamma) || !bytes.Equal(v.receipts[2], delta) {
		t.Fatalf("after the receipt was mended: %d receipts", len(v.receipts))
	}
}

// TestOutsideCheckReadsAShortPageAgain: a cache may hold a page from before the list grew, which proves nothing.
func TestOutsideCheckReadsAShortPageAgain(t *testing.T) {
	dir := t.TempDir()
	r := openTest(t, dir)
	for _, h := range []string{"alpha", "beta"} {
		if _, err := r.Claim(testEntry(t, h, h), nil); err != nil {
			t.Fatal(err)
		}
	}
	cp := mustRead(t, filepath.Join(dir, checkpointFile))
	rows := mustRead(t, filepath.Join(dir, recordsFile))
	stale := rows[:bytes.IndexByte(rows, '\n')+1]
	for _, fresh := range []bool{true, false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case strings.HasSuffix(r.URL.Path, "/checkpoint"):
				w.Write(cp)
			case r.URL.Query().Get("start") != "0":
				w.Write(rows[len(stale):])
			case fresh && r.Header.Get("Cache-Control") == "no-cache":
				w.Write(rows)
			default:
				w.Write(stale[:0])
			}
		}))
		_, err := Check(context.Background(), http.DefaultClient, srv.URL, testSigner(t, testName).VKey, CheckOptions{})
		srv.Close()
		switch {
		case fresh && err != nil:
			t.Fatalf("a cache that answers a fresh read: %v", err)
		case !fresh && (err == nil || errors.Is(err, ErrLied)):
			t.Fatalf("a list that stays short: %v, want an error that isn't ErrLied", err)
		}
	}
	older, _ := testSigner(t, testName).Checkpoint(Origin(testName), 3, sumtlog.Hash{})
	_, base := serve(t, dir)
	if _, err := Check(context.Background(), http.DefaultClient, base, testSigner(t, testName).VKey,
		CheckOptions{Older: older}); err == nil || errors.Is(err, ErrLied) {
		t.Fatalf("an older checkpoint past the one served: %v, want an error that isn't ErrLied", err)
	}
}

func TestParseReceiptWantsTheKeysOwnRegistry(t *testing.T) {
	signer := testSigner(t, testName)
	var tree tlog.Tree
	tree.Add(tlog.LeafFor(claimRow("erdos", "a")))
	root, _ := tree.Root(1)
	signed, err := signer.SignNote(ReceiptText("other.example", Record{Handle: "erdos", Swarm: swarmID("a"),
		From: FromClaim}, 0, root))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseReceipt(signed, signer.VKey); err == nil {
		t.Fatal("a receipt for another registry's list, signed by this one's key, was taken")
	}
}

// TestOutsideCheckTellsAMismatchFromAnEntryNotHad: a first entry that doesn't match its row is proof, since it hashes to
// the swarm id; one the checker couldn't get proves nothing.
func TestOutsideCheckTellsAMismatchFromAnEntryNotHad(t *testing.T) {
	dir := t.TempDir()
	r := openTest(t, dir)
	if _, err := r.Claim(testEntry(t, "alpha", "a"), nil); err != nil {
		t.Fatal(err)
	}
	_, base := serve(t, dir)
	check := func(row func(Record) error) error {
		_, err := Check(context.Background(), http.DefaultClient, base, testSigner(t, testName).VKey,
			CheckOptions{Row: row})
		return err
	}
	if err := check(func(Record) error { return fmt.Errorf("the swarm's host: %w", ErrUnchecked) }); err == nil ||
		errors.Is(err, ErrLied) {
		t.Fatalf("an entry the checker couldn't get: %v, want an error that isn't ErrLied", err)
	}
	if err := check(func(Record) error { return errors.New("the entry names @beta") }); !errors.Is(err, ErrLied) {
		t.Fatalf("an entry naming another handle: %v, want ErrLied", err)
	}
}
