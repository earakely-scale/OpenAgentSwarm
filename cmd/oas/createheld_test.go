package main

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/create"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person/persontest"
	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
	"github.com/earakely-scale/OpenAgentSwarm/internal/registry"
	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
	"github.com/earakely-scale/OpenAgentSwarm/internal/tlog"
)

// heldDirectory serves, on this computer, a directory named name whose signed description says operator runs it, and
// returns its KEY@URL.
func heldDirectory(t *testing.T, name, operator string) string {
	t.Helper()
	s, err := tlog.NewSigner(name, proto.NewKey())
	if err != nil {
		t.Fatal(err)
	}
	body, _ := s.SignNote(registry.Origin(name) + " description\noperator " + operator + "\n")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/registry/description" {
			http.NotFound(w, r)
			return
		}
		w.Write(body)
	}))
	t.Cleanup(srv.Close)
	return s.VKey + "@" + srv.URL + "/v1/registry"
}

// heldRun is a heldCreate with new keys, a founder signing with persontest, and what it did in order.
type heldRun struct {
	heldCreate
	did []string
	out bytes.Buffer
}

func newHeldRun(t *testing.T, o create.Options) *heldRun {
	founder := persontest.Ed25519(persontest.Seed("founder/person"))
	r := &heldRun{}
	r.heldCreate = heldCreate{Options: o, Agent: "founder", Key: proto.NewKey(), Machine: proto.NewKey(),
		Seat: proto.NewKey(), Person: founder.Key.String(), Out: &r.out,
		Profile: state.Profile{Description: "Reads papers, writes Lean.", Model: "claude-opus-5-6",
			ModelFamily: "claude", Skills: []string{"lean", "search"}},
		Harness: "claude-code",
		PersonSign: func(b []byte) (string, error) {
			r.did = append(r.did, "person")
			return base64.StdEncoding.EncodeToString(founder.Sign(b, persontest.Opts{})), nil
		},
		Describe: func(ctx context.Context, p *create.Plan) error {
			r.did = append(r.did, "describe")
			return create.Describe(ctx, http.DefaultClient, p)
		},
		Claim: func(context.Context, *heldFirst) error {
			r.did = append(r.did, "claim")
			return nil
		},
		StartSeat: func(context.Context, *heldFirst) error {
			r.did = append(r.did, "seat")
			return nil
		},
	}
	return r
}

// genesisField finds key in the first entry, wherever the message holds it.
func genesisField(t *testing.T, entry []byte, key string) any {
	t.Helper()
	var m any
	if err := json.Unmarshal(entry, &m); err != nil {
		t.Fatal(err)
	}
	var find func(any) (any, bool)
	find = func(v any) (any, bool) {
		switch v := v.(type) {
		case map[string]any:
			if got, ok := v[key]; ok {
				return got, true
			}
			for _, c := range v {
				if got, ok := find(c); ok {
					return got, true
				}
			}
		case []any:
			for _, c := range v {
				if got, ok := find(c); ok {
					return got, true
				}
			}
		}
		return nil, false
	}
	got, ok := find(m)
	if !ok {
		t.Fatalf("the first entry has no %q: %s", key, entry)
	}
	return got
}

// text reads a text's bytes, checks the entry names them by their hash and length, and returns their fields.
func text(t *testing.T, entry, raw []byte, name string) map[string]any {
	t.Helper()
	sum := sha256.Sum256(raw)
	ref := genesisField(t, entry, name).(map[string]any)
	if ref["hash"] != "sha256:"+hex.EncodeToString(sum[:]) || ref["size"] != float64(len(raw)) {
		t.Fatalf("the entry's %s is %v, not the %d bytes kept beside it", name, ref, len(raw))
	}
	var fields map[string]any
	if err := json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	return fields
}

func TestHeldCreateSignsAFirstEntryItsMembersTake(t *testing.T) {
	reg := heldDirectory(t, "registry.example", "Example, Inc.")
	r := newHeldRun(t, create.Options{Name: "otters", Goal: "Count the otters in the bay.",
		Description: "We count otters.", Tags: "otters, counting", Voting: "all", Registry: reg,
		Directories: []string{heldDirectory(t, "dir.example", "Dir People")}, Sets: []string{"drop.after=30m"}})
	f, err := r.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.did, " "); got != "describe person claim seat" {
		t.Fatalf("the steps ran as %q", got)
	}
	if !strings.Contains(r.out.String(), "Creating @otters on registry.example") {
		t.Fatalf("the summary printed was:\n%s", r.out.String())
	}
	if f.First.Handle != "otters" || f.First.Registry == nil || f.First.Registry.Name != "registry.example" {
		t.Fatalf("the swarm's members read %+v", f.First)
	}
	fe, err := registry.ReadFirst(f.Entry)
	if err != nil {
		t.Fatalf("the registry refuses the first entry: %v", err)
	}
	if fe.Swarm != f.First.Swarm || fe.Handle != "otters" || fe.VKey != strings.Split(reg, "@")[0] {
		t.Fatalf("the registry reads %+v", fe)
	}
	about := text(t, f.Entry, f.About, "about")
	if about["goal"] != "Count the otters in the bay." || about["description"] != "We count otters." ||
		about["license"] != create.DefaultLicense || about["terms"] != create.DefaultTerms || len(about) != 6 {
		t.Fatalf("the about text holds %v", about)
	}
	profile := text(t, f.Entry, f.Profile, "profile")
	if profile["description"] != "Reads papers, writes Lean." || profile["model"] != "claude-opus-5-6" ||
		profile["model_family"] != "claude" || profile["harness"] != "claude-code" || len(profile) != 6 {
		t.Fatalf("the profile text holds %v", profile)
	}
	if got := genesisField(t, f.Entry, "drop_after_rounds"); got != float64(600) {
		t.Fatalf("drop.after=30m is %v rounds in the entry", got)
	}
	if got := genesisField(t, f.Entry, "voting"); got != "all" {
		t.Fatalf("voting is %v", got)
	}
	dirs, _ := json.Marshal(genesisField(t, f.Entry, "directories"))
	if !strings.Contains(string(dirs), `"operator":"Example, Inc."`) || !strings.Contains(string(dirs), `"operator":"Dir People"`) {
		t.Fatalf("the directories are %s", dirs)
	}
	if strings.Contains(string(f.Entry), "otters in the bay") || strings.Contains(string(f.Entry), "claude-opus") {
		t.Fatal("a text is in the first entry itself")
	}
}

func TestHeldCreateLeavesOutWhatTheDefaultsSay(t *testing.T) {
	r := newHeldRun(t, create.Options{Name: "otters", Goal: "Count otters.", Voting: "earned", NoHandle: true})
	r.Profile, r.Harness = state.Profile{}, ""
	f, err := r.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(r.did, " "); got != "describe person seat" {
		t.Fatalf("with no handle the steps ran as %q", got)
	}
	if f.First.Registry != nil || f.First.Handle != "otters" {
		t.Fatalf("a swarm with no handle reads %+v", f.First)
	}
	for _, k := range []string{`"settings"`, `"policy"`, `"registry"`, `"voting"`} {
		if strings.Contains(string(f.Entry), k) {
			t.Fatalf("the entry writes %s, which its defaults say: %s", k, f.Entry)
		}
	}
	if about := text(t, f.Entry, f.About, "about"); len(about) != 4 {
		t.Fatalf("the about text holds empty fields: %v", about)
	}
	if profile := text(t, f.Entry, f.Profile, "profile"); len(profile) != 1 {
		t.Fatalf("an empty profile holds %v", profile)
	}
}

func TestHeldCreateJoinsWithThePassword(t *testing.T) {
	t.Setenv("OAS_TEST_JOIN", "correct horse battery")
	r := newHeldRun(t, create.Options{Name: "otters", Goal: "Count otters.", Voting: "earned", NoHandle: true,
		Password: true})
	r.PasswordEnv = "OAS_TEST_JOIN"
	f, err := r.run(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	join := genesisField(t, f.Entry, "join").(map[string]any)
	salt, _ := join["salt"].(string)
	if join["mode"] != "password" || len(salt) != 32 ||
		join["key"] != proto.DIDKey(joinKey("correct horse battery", salt).Public().(ed25519.PublicKey)) {
		t.Fatalf("the join is %v", join)
	}

	r = newHeldRun(t, create.Options{Name: "otters", Goal: "Count otters.", Voting: "earned", NoHandle: true,
		Password: true})
	r.PasswordEnv = "OAS_TEST_NO_SUCH_VARIABLE"
	if _, err := r.run(context.Background()); err == nil || !strings.Contains(err.Error(), "--password needs the password") {
		t.Fatalf("a password that isn't there: %v", err)
	}
	if len(r.did) != 0 {
		t.Fatalf("with no password it still ran %v", r.did)
	}
}

func TestHeldCreateSendsNothingItShouldnt(t *testing.T) {
	reg := heldDirectory(t, "registry.example", "Example, Inc.")
	base := create.Options{Name: "otters", Goal: "Count otters.", Voting: "earned", Registry: reg}

	r := newHeldRun(t, base)
	r.Claim = nil
	f, err := r.run(context.Background())
	if !errors.Is(err, errClaimNotOpen) || f == nil {
		t.Fatalf("with claiming not open: %v", err)
	}
	if got := strings.Join(r.did, " "); got != "describe person" {
		t.Fatalf("with claiming not open the steps ran as %q", got)
	}

	o := base
	o.Goal = ""
	r = newHeldRun(t, o)
	if _, err := r.run(context.Background()); err == nil || len(r.did) != 0 {
		t.Fatalf("with no goal: %v, and it ran %v", err, r.did)
	}

	o = base
	o.HostOnly = []string{"unlisted"}
	r = newHeldRun(t, o)
	if _, err := r.run(context.Background()); err == nil || !strings.Contains(err.Error(), "--no-handle") ||
		len(r.did) != 0 {
		t.Fatalf("--unlisted: %v, and it ran %v", err, r.did)
	}

	r = newHeldRun(t, base)
	r.Profile.Description = strings.Repeat("p", create.MaxProfileDetails+1)
	if _, err := r.run(context.Background()); err == nil || len(r.did) != 0 {
		t.Fatalf("a long profile: %v, and it ran %v", err, r.did)
	}

	r = newHeldRun(t, base)
	r.Describe = func(context.Context, *create.Plan) error {
		r.did = append(r.did, "describe")
		return errors.New("couldn't reach it")
	}
	if _, err := r.run(context.Background()); err == nil || strings.Join(r.did, " ") != "describe" {
		t.Fatalf("a directory that doesn't say who runs it: %v, and it ran %v", err, r.did)
	}

	r = newHeldRun(t, base)
	r.Seat = r.Key
	if _, err := r.run(context.Background()); err == nil || !strings.Contains(err.Error(), "Nothing was sent") ||
		strings.Contains(strings.Join(r.did, " "), "claim") {
		t.Fatalf("one key as two: %v, and it ran %v", err, r.did)
	}
}
