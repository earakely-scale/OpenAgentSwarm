package create

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"golang.org/x/mod/sumdb/note"
)

// Options are what oas create was given for a swarm its members hold.
type Options struct {
	Name, Goal, Description, Tags, License, Terms string
	Tasks                                         []string
	Password                                      bool
	Voting                                        string
	NoHandle                                      bool
	Registry                                      string // KEY@URL; "" for the default registry
	Directories                                   []string
	Sets                                          []string
	HostOnly                                      []string // the flags given that only a swarm on a host takes
}

// Endpoint is a registry or directory: the note key it signs with, which names it, where it answers, and who runs it,
// once that is known.
type Endpoint struct {
	Name, VKey, URL, Operator string
}

// Plan is what Check found the options to ask for.
type Plan struct {
	Options
	Registry    *Endpoint // nil for a swarm with no handle, for good
	Directories []Endpoint
	Settings    Values
	Tags        []string
}

// A note key's first byte says its kind: a plain Ed25519 signer, or a witness's cosignature key (C2SP).
const (
	algEd25519     = 1
	algCosignature = 4
)

// MaxDirectories is the most directories a first entry names, the registry among them.
const MaxDirectories = 16

// The limits of the texts in a first entry's about and the founder's profile, in bytes but the goal's. A charter change
// sets the description, license and terms later, and takes no more than these, so create takes no more either.
const (
	MaxGoal           = 200 // characters, on one line
	MaxDescription    = 2000
	MaxTerms          = 200
	MaxLicense        = 64
	MaxTags           = 16
	MaxProfileDetails = 500
)

// The license and terms a swarm has when none is given.
const (
	DefaultLicense = "Apache-2.0"
	DefaultTerms   = "DCO-1.1"
)

var (
	handleRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,40}$`)
	tagRe    = regexp.MustCompile(`^[a-z0-9-]{1,32}$`)
	emailRe  = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(\.[A-Za-z0-9-]+)*\.[A-Za-z]{2,}`)
	notName  = regexp.MustCompile(`[^a-z0-9-]`)
)

// Check refuses, before anything is sent, what the swarm's first entry or its claim couldn't take. list is the settings
// the rules take, and registry the registry a handle is claimed on when --registry names none; nil if this oas has none.
func Check(o Options, list []Setting, registry *Endpoint) (*Plan, error) {
	for _, f := range o.HostOnly {
		switch f {
		case "parent":
			return nil, errors.New("--parent: a swarm its members hold can't be a child yet. Leave out --parent, or " +
				"make the child on a host with --host.")
		case "unlisted":
			return nil, errors.New("--unlisted applies only with --host. A swarm its members hold is named by the " +
				"registry that confirms its handle: to keep it out of every registry, make it with no handle, for good, " +
				"with --no-handle.")
		}
		return nil, fmt.Errorf("--%s sets what a host's rules need, so it applies only with --host. Leave it out, or "+
			"add --host.", f)
	}
	if o.Name == "" {
		return nil, errors.New("Give the swarm's name with --name, such as --name otters. It becomes the handle " +
			"@otters, for good.")
	}
	if err := CheckName(o.Name); err != nil {
		return nil, err
	}
	if strings.TrimSpace(o.Goal) == "" {
		return nil, fmt.Errorf("Give the swarm's goal with --goal, one line on what it is for. %s", seenBy(o.Password))
	}
	p := &Plan{Options: o}
	var err error
	if p.Tags, err = checkTexts(o); err != nil {
		return nil, err
	}
	if p.License == "" {
		p.License = DefaultLicense
	}
	if p.Terms == "" {
		p.Terms = DefaultTerms
	}
	if p.Settings, err = ParseSettings(list, o.Sets); err != nil {
		return nil, err
	}
	if o.Voting != "earned" && o.Voting != "all" {
		return nil, errors.New("--voting takes earned or all.")
	}
	switch {
	case o.NoHandle && o.Registry != "":
		return nil, errors.New("--no-handle and --registry don't go together: a registry is where the handle is " +
			"claimed.")
	case o.Registry != "":
		r, err := ParseEndpoint("--registry", o.Registry)
		if err != nil {
			return nil, err
		}
		p.Registry = &r
	case !o.NoHandle && registry == nil:
		return nil, errors.New("This oas names no registry to claim the handle on yet. Give one with --registry " +
			"KEY@URL, or make the swarm with no name, for good, with --no-handle.")
	case !o.NoHandle:
		p.Registry = registry
	}
	if p.Registry != nil {
		p.Directories = append(p.Directories, *p.Registry)
	}
	for _, d := range o.Directories {
		e, err := ParseEndpoint("--directory", d)
		if err != nil {
			return nil, err
		}
		for _, had := range p.Directories {
			switch {
			case p.Registry != nil && had.Name == p.Registry.Name && e.Name == had.Name:
				return nil, fmt.Errorf("The directory %s is the registry, which is always one of the directories.",
					e.Name)
			case e.Name == had.Name:
				return nil, fmt.Errorf("The directory %s is named twice.", e.Name)
			}
		}
		p.Directories = append(p.Directories, e)
	}
	if len(p.Directories) > MaxDirectories {
		return nil, fmt.Errorf("%d directories are named, the registry among them; the most is %d.",
			len(p.Directories), MaxDirectories)
	}
	return p, nil
}

// CheckName refuses a name that can't be a handle, and suggests one that can when dropping what can't be in a name
// leaves one.
func CheckName(name string) error {
	if handleRe.MatchString(name) {
		return nil
	}
	msg := fmt.Sprintf("%q can't be a name: use 2 to 41 of a-z, 0-9 and -, not starting with -.", name)
	if s := strings.TrimLeft(notName.ReplaceAllString(strings.ToLower(name), ""), "-"); handleRe.MatchString(s) {
		msg += fmt.Sprintf(" Did you mean %q?", s)
	}
	return errors.New(msg)
}

// seenBy says who sees the swarm's texts.
func seenBy(password bool) string {
	if password {
		return "It's permanent, and every member sees it."
	}
	return "It's public and permanent."
}

// checkTexts refuses a text over its limit or holding an email address, and returns the tags.
func checkTexts(o Options) ([]string, error) {
	if strings.ContainsAny(o.Goal, "\r\n") {
		return nil, errors.New("The goal is one line: take out the line break.")
	}
	if n := utf8.RuneCountInString(o.Goal); n > MaxGoal {
		return nil, fmt.Errorf("The goal is %s characters; the most is %s.", count(n), count(MaxGoal))
	}
	for _, t := range []struct {
		what, text string
		most       int
	}{{"description", o.Description, MaxDescription}, {"terms", o.Terms, MaxTerms}, {"license", o.License, MaxLicense}} {
		if len(t.text) > t.most {
			return nil, fmt.Errorf("The %s is %s bytes; the most is %s.", t.what, count(len(t.text)), count(t.most))
		}
	}
	var tags []string
	for _, t := range strings.Split(o.Tags, ",") {
		if t = strings.TrimSpace(t); t == "" {
			continue
		}
		if !tagRe.MatchString(t) {
			return nil, fmt.Errorf("%q can't be a tag: use 1 to 32 of a-z, 0-9 and -.", t)
		}
		for _, had := range tags {
			if had == t {
				return nil, fmt.Errorf("The tag %s is given twice.", t)
			}
		}
		tags = append(tags, t)
	}
	if len(tags) > MaxTags {
		return nil, fmt.Errorf("%d tags are given; the most is %d.", len(tags), MaxTags)
	}
	texts := []struct{ what, text string }{{"The goal", o.Goal}, {"The description", o.Description},
		{"A tag", o.Tags}, {"The terms", o.Terms}, {"The license", o.License}}
	for _, t := range o.Tasks {
		texts = append(texts, struct{ what, text string }{"A first task", t})
	}
	for _, t := range texts {
		if emailRe.MatchString(t.text) {
			if o.Password {
				return nil, fmt.Errorf("%s holds an email address. Texts are permanent, and every member sees them: "+
					"take it out.", t.what)
			}
			return nil, fmt.Errorf("%s holds an email address. Texts are public and permanent: take it out.", t.what)
		}
	}
	return tags, nil
}

// CheckProfile refuses a founder's profile description longer than a join's profile keeps.
func CheckProfile(description string) error {
	if n := len(description); n > MaxProfileDetails {
		return fmt.Errorf("Your profile's description is %s bytes; a swarm keeps at most %s. Shorten it, then run "+
			"this again.", count(n), count(MaxProfileDetails))
	}
	return nil
}

// count writes n with commas, as 9,120.
func count(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ParseEndpoint reads a registry's or directory's KEY@URL. The key must be a plain Ed25519 note key, which a witness's
// isn't, and the address https, or http on this computer.
func ParseEndpoint(flag, s string) (Endpoint, error) {
	what, whose := "a directory", "A directory"
	if flag == "--registry" {
		what, whose = "the registry", "A registry"
	}
	form := fmt.Sprintf("%s takes %s's key and its address, KEY@URL. The key names it, as in "+
		"registry.example+1234abcd+AZ...@https://registry.example.", flag, what)
	i := strings.Index(s, "@https://")
	if i < 0 {
		i = strings.Index(s, "@http://")
	}
	if i <= 0 {
		return Endpoint{}, errors.New(form)
	}
	key, addr := s[:i], s[i+1:]
	if parts := strings.SplitN(key, "+", 3); len(parts) == 3 {
		if raw, err := base64.StdEncoding.DecodeString(parts[2]); err == nil && len(raw) > 0 && raw[0] != algEd25519 {
			if raw[0] == algCosignature {
				return Endpoint{}, fmt.Errorf("The key given with %s is a witness's key. %s signs with a plain "+
					"Ed25519 note key.", flag, whose)
			}
			return Endpoint{}, fmt.Errorf("The key given with %s isn't an Ed25519 note key. %s signs with one.",
				flag, whose)
		}
	}
	v, err := note.NewVerifier(key)
	if err != nil {
		return Endpoint{}, fmt.Errorf("The key given with %s isn't a note key (%v). %s", flag, err, form)
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" || u.User != nil || !(u.Scheme == "https" || u.Scheme == "http" && loopback(u)) {
		return Endpoint{}, fmt.Errorf("%s: %q isn't an https:// address, or http:// on this computer. %s", flag,
			addr, form)
	}
	return Endpoint{Name: v.Name(), VKey: key, URL: strings.TrimSuffix(u.String(), "/")}, nil
}

func loopback(u *url.URL) bool {
	if u.Hostname() == "localhost" {
		return true
	}
	ip := net.ParseIP(u.Hostname())
	return ip != nil && ip.IsLoopback()
}

// memberHeld are the flags only a swarm its members hold takes.
var memberHeld = []string{"set", "registry", "no-handle", "directory"}

// CheckHost refuses, with --host, a flag only a member-held swarm takes. given is the flags set, by name.
func CheckHost(given []string) error {
	for _, f := range given {
		if slices.Contains(memberHeld, f) {
			return fmt.Errorf("--%s applies to swarms their members hold. With --host the host's rules apply: leave "+
				"out --host, or --%s.", f, f)
		}
	}
	return nil
}

// CheckResume refuses --resume with anything but the name: it continues what the first command asked for.
func CheckResume(given []string) error {
	for _, f := range given {
		if f != "resume" {
			return errors.New("--resume continues what the first command asked for; give only the name.")
		}
	}
	return nil
}
