package registry

import (
	"crypto/ed25519"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

func TestARegistrySaysWhoRunsIt(t *testing.T) {
	dir := t.TempDir()
	r, err := Open(dir, testName, testSigner(t, testName), Options{Read: testRead, Operator: "Example Co. (Labs)"})
	if err != nil {
		t.Fatal(err)
	}
	r.Close()
	v, url := serve(t, dir)
	if err := v.Refresh(); err != nil {
		t.Fatal(err)
	}
	body := fetch(t, url+"description")
	if !strings.HasPrefix(string(body), Origin(testName)+" description\noperator Example Co. (Labs)\n\n") {
		t.Errorf("the description is %q", body)
	}
	op, err := ParseDescription(body, testSigner(t, testName).VKey)
	if err != nil || op != "Example Co. (Labs)" {
		t.Errorf("read back as %q, %v", op, err)
	}
	if _, err := ParseDescription(body, testSigner(t, "other.example").VKey); err == nil {
		t.Error("a description checks against another registry's key")
	}
}

func TestADescriptionNamesItsOwnDirectory(t *testing.T) {
	other := testSigner(t, "other.example")
	d, err := describe(other, "Someone")
	if err != nil {
		t.Fatal(err)
	}
	// One key may name two directories; a description is still only of the one it names.
	k := ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize))
	a, _ := tlog.NewSigner("a.example", k)
	b, _ := tlog.NewSigner("b.example", k)
	da, _ := describe(a, "Someone")
	if _, err := ParseDescription(da, b.VKey); err == nil {
		t.Error("a.example's description is taken as b.example's")
	}
	if _, err := ParseDescription(d, other.VKey); err != nil {
		t.Error(err)
	}
	for text, want := range map[string]string{
		Origin("other.example") + " description\n":                                           "two lines",
		Origin("other.example") + " description\noperator Someone\nmore\n":                   "two lines",
		Origin("other.example") + " description\noperator someone@example.com\n":             "64 plain characters",
		Origin("other.example") + " description\noperator " + strings.Repeat("x", 65) + "\n": "64 plain characters",
		Origin("other.example") + " description\nrun by Someone\n":                           "64 plain characters",
		Origin("other.example") + " receipt\noperator Someone\n":                             "not of the directory",
	} {
		signed, _ := other.SignNote(text)
		_, err := ParseDescription(signed, other.VKey)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: %v, want %q", text, err, want)
		}
	}
	if _, err := describe(other, "someone@example.com"); err == nil {
		t.Error("an operator with an @ is described")
	}
	if _, err := ParseDescription([]byte(strings.Repeat("x", MaxDescription+1)), other.VKey); err == nil ||
		!strings.Contains(err.Error(), "over") {
		t.Errorf("a long description: %v", err)
	}
}

func TestAViewServesOnlyADescriptionThatChecks(t *testing.T) {
	dir := t.TempDir()
	openTest(t, dir).Close()
	v, url := serve(t, dir)
	if err := v.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got := status(t, url+"description"); got != http.StatusNotFound {
		t.Errorf("a registry with no operator answers %d", got)
	}
	thief, _ := tlog.NewSigner(testName, ed25519.NewKeyFromSeed(make([]byte, ed25519.SeedSize)))
	forged, _ := describe(thief, "Someone")
	if err := os.WriteFile(filepath.Join(dir, descriptionFile), forged, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := v.Refresh(); err != nil {
		t.Fatal(err)
	}
	if got := status(t, url+"description"); got != http.StatusNotFound {
		t.Errorf("a description another key signed is served: %d", got)
	}
	good, _ := describe(testSigner(t, testName), "Someone")
	os.WriteFile(filepath.Join(dir, descriptionFile), good, 0o644)
	v.Refresh()
	if got := status(t, url+"description"); got != http.StatusOK {
		t.Errorf("a good description answers %d", got)
	}
	os.Remove(filepath.Join(dir, descriptionFile))
	v.Refresh()
	if got := status(t, url+"description"); got != http.StatusNotFound {
		t.Errorf("a description removed is still served: %d", got)
	}
}
