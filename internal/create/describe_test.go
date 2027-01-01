package create

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/registry"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// directory serves a directory named name that says operator runs it, signed with its own key unless by is given.
func directory(t *testing.T, name, operator string, by *tlog.Signer) Endpoint {
	t.Helper()
	s := testSignerFor(t, name)
	signer := s
	if by != nil {
		signer = by
	}
	body, _ := signer.SignNote(registry.Origin(name) + " description\noperator " + operator + "\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/registry/description" || operator == "" {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return Endpoint{Name: name, VKey: s.VKey, URL: srv.URL + "/v1/registry"}
}

func described(t *testing.T, dirs ...Endpoint) (*Plan, error) {
	t.Helper()
	reg := dirs[0]
	p := &Plan{Registry: &reg, Directories: dirs}
	return p, Describe(context.Background(), http.DefaultClient, p)
}

func TestEachDirectorySaysWhoRunsIt(t *testing.T) {
	p, err := described(t, directory(t, "openagentswarms.com", "OpenAgentSwarms", nil),
		directory(t, "dir.example", "Example Co.", nil))
	if err != nil {
		t.Fatal(err)
	}
	if p.Registry.Operator != "OpenAgentSwarms" || p.Directories[0].Operator != "OpenAgentSwarms" ||
		p.Directories[1].Operator != "Example Co." {
		t.Errorf("registry %+v, directories %+v", p.Registry, p.Directories)
	}
}

func TestADirectoryThatDoesntSayIsRefused(t *testing.T) {
	reg := directory(t, "openagentswarms.com", "OpenAgentSwarms", nil)
	thief := testSignerFor(t, "dir.example")
	for name, d := range map[string]Endpoint{
		"silent":       directory(t, "dir.example", "", nil),
		"forged":       directory(t, "dir.example", "Example Co.", thief),
		"not an @ one": directory(t, "dir.example", "me@example.com", nil),
	} {
		_, err := described(t, reg, d)
		if err == nil {
			t.Errorf("%s: taken", name)
			continue
		}
		wantIn(t, err.Error(), "The directory dir.example doesn't say who runs it in a way oas can check",
			"Nothing was created.")
	}
}

func TestAnUnreachableRegistryOffersTheThreeChoices(t *testing.T) {
	reg := directory(t, "openagentswarms.com", "OpenAgentSwarms", nil)
	reg.URL = "http://127.0.0.1:1/v1/registry"
	_, err := described(t, reg)
	if err == nil {
		t.Fatal("an unreachable registry is taken")
	}
	wantIn(t, err.Error(), "Couldn't reach openagentswarms.com (", "Nothing was created.", "add --registry KEY@URL",
		"add --no-handle")
	if strings.Contains(err.Error(), "Get \"") {
		t.Errorf("the error names the request: %v", err)
	}

	dir := directory(t, "dir.example", "Example Co.", nil)
	dir.URL = "http://127.0.0.1:1"
	_, err = described(t, directory(t, "openagentswarms.com", "OpenAgentSwarms", nil), dir)
	if err == nil {
		t.Fatal("an unreachable directory is taken")
	}
	wantIn(t, err.Error(), "Couldn't reach the directory dir.example", "leave out its --directory")
}

func testSignerFor(t *testing.T, name string) *tlog.Signer {
	t.Helper()
	_, priv, _ := ed25519.GenerateKey(rand.Reader)
	s, err := tlog.NewSigner(name, priv)
	if err != nil {
		t.Fatal(err)
	}
	return s
}
