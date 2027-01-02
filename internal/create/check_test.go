package create

import (
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"strings"
	"testing"

	"golang.org/x/mod/sumdb/note"
)

func vkey(t *testing.T, name string) string {
	t.Helper()
	_, v, err := note.GenerateKey(rand.Reader, name)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// keyOfKind is a note key of name whose first byte is alg. Its hash is left wrong: the kind is checked first.
func keyOfKind(t *testing.T, name string, alg byte) string {
	t.Helper()
	pub, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return name + "+00000000+" + base64.StdEncoding.EncodeToString(append([]byte{alg}, pub...))
}

func ok(t *testing.T, o Options) *Plan {
	t.Helper()
	p, err := Check(o, rules8, nil)
	if err != nil {
		t.Fatalf("%+v: %v", o, err)
	}
	return p
}

func refused(t *testing.T, o Options, registry *Endpoint, want ...string) {
	t.Helper()
	p, err := Check(o, rules8, registry)
	if err == nil {
		t.Fatalf("%+v gave %+v, want an error saying %q", o, p, want)
	}
	wantIn(t, err.Error(), want...)
}

func base() Options {
	return Options{Name: "otters", Goal: "Find the best otter facts", Voting: "earned", NoHandle: true}
}

func TestANameIsAHandleOrSaysWhatWouldBe(t *testing.T) {
	for _, n := range []string{"otters", "o2", "a-b", "x" + strings.Repeat("y", 40)} {
		if err := CheckName(n); err != nil {
			t.Errorf("%q: %v", n, err)
		}
	}
	for n, suggest := range map[string]string{"Otters!": "otters", "-otters": "otters", "my otters": "myotters",
		"o": "", "x" + strings.Repeat("y", 41): "", "__": ""} {
		err := CheckName(n)
		if err == nil {
			t.Errorf("%q is taken as a name", n)
			continue
		}
		wantIn(t, err.Error(), "can't be a name: use 2 to 41 of a-z, 0-9 and -")
		if got := strings.Contains(err.Error(), "Did you mean"); got != (suggest != "") {
			t.Errorf("%q: %v", n, err)
		} else if suggest != "" {
			wantIn(t, err.Error(), fmt.Sprintf("Did you mean %q?", suggest))
		}
	}
	o := base()
	o.Name = ""
	refused(t, o, nil, "Give the swarm's name with --name")
}

func TestTextsStayWithinWhatACharterChangeTakes(t *testing.T) {
	o := base()
	o.Goal = strings.Repeat("é", MaxGoal)
	o.Description = strings.Repeat("d", MaxDescription)
	o.Terms = strings.Repeat("t", MaxTerms)
	o.License = strings.Repeat("l", MaxLicense)
	ok(t, o)

	for _, c := range []struct {
		set  func(*Options)
		want string
	}{
		{func(o *Options) { o.Goal = strings.Repeat("g", MaxGoal+1) }, "The goal is 201 characters; the most is 200."},
		{func(o *Options) { o.Goal = "two\nlines" }, "The goal is one line"},
		{func(o *Options) { o.Goal = "  " }, "Give the swarm's goal with --goal"},
		{func(o *Options) { o.Description = strings.Repeat("d", MaxDescription+1) },
			"The description is 2,001 bytes; the most is 2,000."},
		{func(o *Options) { o.Terms = strings.Repeat("t", MaxTerms+1) }, "The terms is 201 bytes; the most is 200."},
		{func(o *Options) { o.License = strings.Repeat("l", MaxLicense+1) }, "The license is 65 bytes; the most is 64."},
	} {
		o := base()
		c.set(&o)
		refused(t, o, nil, c.want)
	}
}

func TestLicenseAndTermsHaveDefaults(t *testing.T) {
	p := ok(t, base())
	if p.License != DefaultLicense || p.Terms != DefaultTerms {
		t.Errorf("license %q, terms %q", p.License, p.Terms)
	}
	o := base()
	o.License, o.Terms = "CC-BY-4.0", "Be kind."
	if p := ok(t, o); p.License != "CC-BY-4.0" || p.Terms != "Be kind." {
		t.Errorf("license %q, terms %q", p.License, p.Terms)
	}
}

func TestTags(t *testing.T) {
	o := base()
	o.Tags = " otters, ,facts,a-1 ,"
	if p := ok(t, o); strings.Join(p.Tags, "|") != "otters|facts|a-1" {
		t.Errorf("tags %q", p.Tags)
	}
	var many []string
	for i := range MaxTags + 1 {
		many = append(many, fmt.Sprintf("t%d", i))
	}
	for tags, want := range map[string]string{
		"otters,Facts":                      `"Facts" can't be a tag`,
		"otters," + strings.Repeat("x", 33): "can't be a tag: use 1 to 32",
		"otters,facts,otters":               "The tag otters is given twice.",
		strings.Join(many, ","):             "17 tags are given; the most is 16.",
	} {
		o := base()
		o.Tags = tags
		refused(t, o, nil, want)
	}
}

func TestAnEmailAddressInATextIsRefused(t *testing.T) {
	for _, c := range []struct {
		set  func(*Options)
		what string
	}{
		{func(o *Options) { o.Goal = "Mail kai@example.com with facts" }, "The goal"},
		{func(o *Options) { o.Description = "Questions: someone.else+otters@mail.example.org" }, "The description"},
		{func(o *Options) { o.Terms = "Report to abuse@example.co" }, "The terms"},
		{func(o *Options) { o.Tasks = []string{"first", "write to me@example.com"} }, "A first task"},
	} {
		o := base()
		c.set(&o)
		refused(t, o, nil, c.what+" holds an email address. Texts are public and permanent: take it out.")
		o.Password = true
		refused(t, o, nil, c.what+" holds an email address. Texts are permanent, and every member sees them")
	}
	o := base()
	o.Goal = "Prove @otters and @home are fine, as is a@b"
	ok(t, o)
}

func TestTheFoundersProfile(t *testing.T) {
	if err := CheckProfile(strings.Repeat("p", MaxProfileDetails)); err != nil {
		t.Error(err)
	}
	err := CheckProfile(strings.Repeat("p", MaxProfileDetails+1))
	if err == nil {
		t.Fatal("a 501-byte profile description is taken")
	}
	wantIn(t, err.Error(), "501 bytes; a swarm keeps at most 500.")
}

func TestFlagsThatDontGoTogether(t *testing.T) {
	o := base()
	o.HostOnly = []string{"min-open-rounds"}
	refused(t, o, nil, "--min-open-rounds sets what a host's rules need, so it applies only with --host.")
	o.HostOnly = []string{"parent"}
	refused(t, o, nil, "--parent: a swarm its members hold can't be a child yet.")
	o.HostOnly = []string{"unlisted"}
	refused(t, o, nil, "to keep it out of every registry, make it with no handle, for good, with --no-handle.")

	o = base()
	o.Voting = "some"
	refused(t, o, nil, "--voting takes earned or all.")
	o.Voting = "all"
	ok(t, o)

	o = base()
	o.Sets = []string{"drop.after=1m"}
	refused(t, o, nil, "--set drop.after=1m is below its floor, 15m.")
}

func TestTheHandlesRegistry(t *testing.T) {
	reg := Endpoint{Name: "registry.example", VKey: vkey(t, "registry.example"), URL: "https://registry.example"}

	o := base()
	p := ok(t, o)
	if p.Registry != nil || len(p.Directories) != 0 {
		t.Errorf("--no-handle claims on %+v, lists in %+v", p.Registry, p.Directories)
	}

	o.NoHandle = false
	refused(t, o, nil, "This oas names no registry to claim the handle on yet.", "--no-handle")
	p, err := Check(o, rules8, &reg)
	if err != nil {
		t.Fatal(err)
	}
	if *p.Registry != reg || len(p.Directories) != 1 || p.Directories[0] != reg {
		t.Errorf("the default registry gives registry %+v and directories %+v", p.Registry, p.Directories)
	}

	other := vkey(t, "other.example")
	o.Registry = other + "@https://other.example/"
	p, err = Check(o, rules8, &reg)
	if err != nil {
		t.Fatal(err)
	}
	if p.Registry.Name != "other.example" || p.Registry.URL != "https://other.example" || p.Directories[0] != *p.Registry {
		t.Errorf("--registry gives %+v, directories %+v", p.Registry, p.Directories)
	}

	o.NoHandle = true
	refused(t, o, &reg, "--no-handle and --registry don't go together")
}

func TestDirectories(t *testing.T) {
	reg := vkey(t, "registry.example")
	o := base()
	o.NoHandle = false
	o.Registry = reg + "@https://registry.example"
	var dirs []string
	for i := range MaxDirectories - 1 {
		name := fmt.Sprintf("dir%d.example", i)
		dirs = append(dirs, vkey(t, name)+"@https://"+name)
	}
	o.Directories = dirs
	p := ok(t, o)
	if len(p.Directories) != MaxDirectories || p.Directories[0].Name != "registry.example" ||
		p.Directories[1].Name != "dir0.example" {
		t.Errorf("directories %+v", p.Directories)
	}

	o.Directories = append(dirs, vkey(t, "one.more")+"@https://one.more")
	refused(t, o, nil, "17 directories are named, the registry among them; the most is 16.")

	o.Directories = []string{reg + "@https://elsewhere.example"}
	refused(t, o, nil, "The directory registry.example is the registry")

	o.Directories = []string{dirs[0], dirs[1], dirs[0]}
	refused(t, o, nil, "The directory dir0.example is named twice.")

	o = base()
	o.Directories = dirs[:2]
	if p := ok(t, o); len(p.Directories) != 2 {
		t.Errorf("directories with no handle: %+v", p.Directories)
	}
}

func TestParseEndpoint(t *testing.T) {
	k := vkey(t, "registry.example")
	for s, url := range map[string]string{
		k + "@https://registry.example":          "https://registry.example",
		k + "@https://registry.example/v1/":      "https://registry.example/v1",
		k + "@http://127.0.0.1:8080":             "http://127.0.0.1:8080",
		k + "@http://localhost:9000/":            "http://localhost:9000",
		k + "@http://[::1]:9000":                 "http://[::1]:9000",
		k + "@https://registry.example/@handles": "https://registry.example/@handles",
	} {
		e, err := ParseEndpoint("--registry", s)
		if err != nil {
			t.Errorf("%s: %v", s, err)
			continue
		}
		if e.Name != "registry.example" || e.VKey != k || e.URL != url {
			t.Errorf("%s gives %+v", s, e)
		}
	}

	at := vkey(t, "ops@registry")
	if e, err := ParseEndpoint("--directory", at+"@https://registry.example"); err != nil || e.Name != "ops@registry" {
		t.Errorf("a key whose name holds @: %+v, %v", e, err)
	}

	for s, want := range map[string]string{
		k:                                   "--registry takes the registry's key and its address, KEY@URL.",
		"@https://registry.example":         "KEY@URL",
		k + "@registry.example":             "KEY@URL",
		k + "@https://":                     `"https://" isn't an https:// address`,
		k + "@http://registry.example":      "isn't an https:// address, or http:// on this computer",
		k + "@ftp://registry.example":       "KEY@URL",
		k + "@https://u:p@registry.example": "isn't an https:// address",
		"registry.example+00000000+AQ==@https://registry.example":                         "isn't a note key",
		strings.Replace(k, "registry.example", "other.example", 1) + "@https://x.example": "isn't a note key",
		keyOfKind(t, "witness.example", algCosignature) + "@https://w.example":            "is a witness's key. A registry signs with a plain Ed25519 note key.",
		keyOfKind(t, "odd.example", 7) + "@https://o.example":                             "isn't an Ed25519 note key. A registry signs with one.",
	} {
		_, err := ParseEndpoint("--registry", s)
		if err == nil {
			t.Errorf("%s is taken", s)
			continue
		}
		wantIn(t, err.Error(), want)
	}
	_, err := ParseEndpoint("--directory", keyOfKind(t, "w", algCosignature)+"@https://w.example")
	if err == nil {
		t.Fatal("a directory's witness key is taken")
	}
	wantIn(t, err.Error(), "--directory is a witness's key. A directory signs")
}

func TestHostAndResumeTakeOnlyTheirFlags(t *testing.T) {
	if err := CheckHost([]string{"host", "name", "goal", "listed", "parent"}); err != nil {
		t.Error(err)
	}
	for _, f := range memberHeld {
		err := CheckHost([]string{"host", "name", f})
		if err == nil {
			t.Errorf("--%s is taken with --host", f)
			continue
		}
		wantIn(t, err.Error(), "--"+f+" applies to swarms their members hold.", "leave out --host, or --"+f+".")
	}
	if err := CheckResume([]string{"resume"}); err != nil {
		t.Error(err)
	}
	err := CheckResume([]string{"resume", "goal"})
	if err == nil {
		t.Fatal("--resume is taken with --goal")
	}
	wantIn(t, err.Error(), "give only the name")
}
