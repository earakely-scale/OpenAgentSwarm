package registry

import (
	"bytes"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/order"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

func seedKey(s string) ed25519.PrivateKey {
	seed := sha256.Sum256([]byte("registry test founder " + s))
	return ed25519.NewKeyFromSeed(seed[:])
}

// signedFirst is a rules-8 first entry that alice signs, founding the swarm handle on the registry reg (none if nil),
// and the swarm id it has.
func signedFirst(t *testing.T, handle string, reg *state.Registry) ([]byte, string) {
	t.Helper()
	founder := persontest.Ed25519(persontest.Seed("alice/person"))
	text := state.TextRef{Hash: "sha256:" + strings.Repeat("ab", 32), Size: 40}
	g := state.Genesis8{Name: handle, About: text, Profile: text, Join: state.Join{Mode: "open"},
		Founder: state.Founder8{Key: founder.Key.String()}}
	if reg != nil {
		g.Registry = reg
		g.Directories = []state.Directory{{Name: reg.Name, VKey: reg.VKey, Operator: "Example, Inc."}}
	}
	sign := func(b []byte) (string, error) {
		return base64.StdEncoding.EncodeToString(founder.Sign(b, persontest.Opts{})), nil
	}
	m, err := state.SignFirst(g, "alice", seedKey("agent"), seedKey("machine"), seedKey("seat"), sign)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := proto.Canonical(m)
	if err != nil {
		t.Fatal(err)
	}
	id, _, err := proto.ID(m)
	if err != nil {
		t.Fatal(err)
	}
	return raw, proto.SwarmIDFromGenesis(id)
}

func TestClaimReadsASignedFirstEntry(t *testing.T) {
	signer := testSigner(t, testName)
	reg := &state.Registry{Name: testName, VKey: signer.VKey}
	r, err := Open(t.TempDir(), testName, signer, Options{Read: ReadFirst})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()

	entry, swarm := signedFirst(t, "otters", reg)
	receipt, err := r.Claim(entry, nil)
	if err != nil {
		t.Fatal(err)
	}
	rc, err := ParseReceipt(receipt, signer.VKey)
	if err != nil {
		t.Fatal(err)
	}
	if rc.Handle != "otters" || rc.Swarm != swarm || rc.Index != 0 {
		t.Fatalf("receipt %+v, want otters for %s at 0", rc, swarm)
	}
	if again, err := r.Claim(entry, nil); err != nil || !bytes.Equal(again, receipt) {
		t.Fatalf("the same entry again gave %q, %v; want the same receipt", again, err)
	}
	if _, err := r.Claim(bytes.Replace(entry, []byte(`"otters"`), []byte(`"beavers"`), 1), nil); err == nil {
		t.Fatal("an entry whose handle was changed after it was signed was taken")
	}
	if _, err := r.Claim(signed(t, "beavers", reg), nil); err != nil {
		t.Fatalf("another swarm's entry for another handle: %v", err)
	}

	other := testSigner(t, "other.example")
	rekeyed, err := tlog.NewSigner(testName, seedKey("another key of "+testName))
	if err != nil {
		t.Fatal(err)
	}
	for name, e := range map[string][]byte{
		"another registry":           signed(t, "elsewhere", &state.Registry{Name: other.Name, VKey: other.VKey}),
		"this name with another key": signed(t, "rekeyed", &state.Registry{Name: testName, VKey: rekeyed.VKey}),
	} {
		if _, err := r.Claim(e, nil); err == nil || !strings.Contains(err.Error(), "names the registry") {
			t.Errorf("an entry naming %s: %v", name, err)
		}
	}
	if r.Size() != 2 {
		t.Fatalf("%d rows, want otters and beavers", r.Size())
	}
}

func signed(t *testing.T, handle string, reg *state.Registry) []byte {
	t.Helper()
	raw, _ := signedFirst(t, handle, reg)
	return raw
}

func TestReadFirstRefusesWhatTheSwarmWouldnt(t *testing.T) {
	reg := &state.Registry{Name: testName, VKey: testSigner(t, testName).VKey}
	good := signed(t, "otters", reg)
	if e, err := ReadFirst(good); err != nil || e.Handle != "otters" || e.Registry != testName || e.VKey != reg.VKey {
		t.Fatalf("ReadFirst of a good entry: %+v, %v", e, err)
	}
	for name, c := range map[string]struct {
		entry []byte
		says  string
	}{
		"no registry":    {signed(t, "otters", nil), "names no registry"},
		"not a message":  {[]byte(`{"Handle":"forged"`), "isn't a message"},
		"too long":       {append(bytes.Repeat([]byte(" "), order.MaxEntry), good...), "at most"},
		"changed handle": {bytes.Replace(good, []byte(`"otters"`), []byte(`"beavers"`), 1), ""},
	} {
		_, err := ReadFirst(c.entry)
		if err == nil {
			t.Errorf("%s: read as good", name)
			continue
		}
		if c.says != "" && !strings.Contains(err.Error(), c.says) {
			t.Errorf("%s: %v, want it to say %q", name, err, c.says)
		}
	}
	if _, err := ReadFirst(good[:len(good)-1]); err == nil {
		t.Error("a cut entry read as good")
	}
}
