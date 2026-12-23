package bridge

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/state"
)

// CheckFile is where a swarm repository declares the check its reviewers' bridges run on each code submission. The
// bridge reads it from the accepted commit a submission builds on, never from the submission, and it is always
// protected itself.
const CheckFile = ".oas/check.toml"

// DefaultCheckTimeout is how long a check may run when its declaration names no timeout, DefaultPrepareTimeout how
// long its prepare step may, and MaxCheckTimeout the longest either may name.
const (
	DefaultCheckTimeout   = time.Hour
	DefaultPrepareTimeout = 6 * time.Hour
	MaxCheckTimeout       = 24 * time.Hour
)

// maxCheckFile bounds the declaration a bridge reads.
const maxCheckFile = 64 << 10

// CheckDecl is a repository's .oas/check.toml: the command reviewers' bridges run from the repository's root, how long
// it may run, the paths it protects (the check and what it reads), and patterns that mark added lines a reviewer
// should read closely. Prepare is a command run on the accepted commit alone, with the network, to make what the
// check needs but can't fetch (dependencies, a build of the base); Keep names what it makes, which each check's tree
// starts with. Env names the bridge's environment variables the check and prepare get beyond the few every check
// gets, and Read the folders and files under the person's home they may read beyond the toolchains' (checkEnv,
// checkSandbox): none of them a credential.
type CheckDecl struct {
	Command        []string
	Timeout        time.Duration
	Protected      []string
	Flags          []string
	Prepare        []string
	PrepareTimeout time.Duration
	Keep           []string
	Env            []string
	Read           []string
	flags          []*regexp.Regexp
}

// ParseCheckDecl reads a .oas/check.toml. It takes the TOML a declaration needs and nothing more: top-level keys
// command, timeout, protected, flag, prepare, prepare_timeout, keep, env and read, whose values are strings or arrays
// of strings, with comments. Anything else (a table, another key, a number) is refused, so a typo can't quietly drop a protection.
func ParseCheckDecl(data []byte) (CheckDecl, error) {
	if len(data) > maxCheckFile {
		return CheckDecl{}, fmt.Errorf("%s is over %d KB", CheckFile, maxCheckFile>>10)
	}
	if !utf8.Valid(data) {
		return CheckDecl{}, fmt.Errorf("%s isn't UTF-8", CheckFile)
	}
	vals, err := parseTOMLSubset(string(data))
	if err != nil {
		return CheckDecl{}, fmt.Errorf("%s: %w", CheckFile, err)
	}
	d := CheckDecl{Timeout: DefaultCheckTimeout, PrepareTimeout: DefaultPrepareTimeout}
	strs := func(key string) ([]string, error) {
		v, ok := vals[key]
		if !ok {
			return nil, nil
		}
		list, ok := v.([]string)
		if !ok {
			return nil, fmt.Errorf("%s: %s must be an array of strings", CheckFile, key)
		}
		return list, nil
	}
	if d.Command, err = strs("command"); err != nil {
		return CheckDecl{}, err
	}
	if len(d.Command) == 0 || d.Command[0] == "" {
		return CheckDecl{}, fmt.Errorf("%s: command must name the program to run, as an array such as "+
			`["sh", "scripts/check.sh"]`, CheckFile)
	}
	duration := func(key string, into *time.Duration) error {
		v, ok := vals[key]
		if !ok {
			return nil
		}
		s, ok := v.(string)
		if !ok {
			return fmt.Errorf(`%s: %s must be a string such as "30m" or "2h"`, CheckFile, key)
		}
		var err error
		if *into, err = time.ParseDuration(s); err != nil || *into <= 0 || *into > MaxCheckTimeout {
			return fmt.Errorf(`%s: %s %q must be a duration such as "30m" or "2h", at most %s`, CheckFile, key, s,
				MaxCheckTimeout)
		}
		return nil
	}
	if err := duration("timeout", &d.Timeout); err != nil {
		return CheckDecl{}, err
	}
	globs := func(key string) ([]string, error) {
		list, err := strs(key)
		for _, p := range list {
			if err := state.CheckPathPattern(p); err != nil {
				return nil, fmt.Errorf("%s: %s %q: %w", CheckFile, key, p, err)
			}
		}
		return list, err
	}
	if d.Protected, err = globs("protected"); err != nil {
		return CheckDecl{}, err
	}
	if d.Prepare, err = strs("prepare"); err != nil {
		return CheckDecl{}, err
	}
	if err := duration("prepare_timeout", &d.PrepareTimeout); err != nil {
		return CheckDecl{}, err
	}
	if d.Keep, err = globs("keep"); err != nil {
		return CheckDecl{}, err
	}
	// What prepare makes reaches a check only through keep, and keep holds only what prepare makes.
	_, timed := vals["prepare_timeout"]
	switch {
	case vals["prepare"] != nil && (len(d.Prepare) == 0 || d.Prepare[0] == ""):
		return CheckDecl{}, fmt.Errorf("%s: prepare must name the program to run, as an array such as "+
			`["lake", "build"]`, CheckFile)
	case len(d.Prepare) > 0 && len(d.Keep) == 0:
		return CheckDecl{}, fmt.Errorf("%s: prepare needs keep: the paths of what it makes that each check starts "+
			`with, such as [".lake"]`, CheckFile)
	case len(d.Prepare) == 0 && (len(d.Keep) > 0 || timed):
		return CheckDecl{}, fmt.Errorf("%s: keep and prepare_timeout go with prepare, the command that makes what "+
			"keep names", CheckFile)
	}
	if d.Env, err = strs("env"); err != nil {
		return CheckDecl{}, err
	}
	for _, name := range d.Env {
		if err := checkEnvName(name); err != nil {
			return CheckDecl{}, fmt.Errorf("%s: env %q: %w", CheckFile, name, err)
		}
	}
	if d.Read, err = strs("read"); err != nil {
		return CheckDecl{}, err
	}
	for _, p := range d.Read {
		if err := checkHomeRead(p); err != nil {
			return CheckDecl{}, fmt.Errorf("%s: read %q: %w", CheckFile, p, err)
		}
	}
	if d.Flags, err = strs("flag"); err != nil {
		return CheckDecl{}, err
	}
	for _, f := range d.Flags {
		re, err := regexp.Compile(f)
		if err != nil {
			return CheckDecl{}, fmt.Errorf("%s: flag %q isn't a regular expression: %v", CheckFile, f, err)
		}
		d.flags = append(d.flags, re)
	}
	return d, nil
}

// envName is what a variable's name may be: a letter or underscore, then letters, digits and underscores.
var envName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// secretWords are what, in a variable's name, says it holds a secret or reaches one (an agent's socket, a
// database's address with its password), secretSuffixes what ends such a name (a password, an address, which may
// hold a user and password, a proxy's, the same), and secretPrefixes the names of the credentials' families, the
// bridge's own settings, and what reaches an SSH or GnuPG agent, a cluster or Docker.
var (
	secretWords = []string{"TOKEN", "KEY", "SECRET", "PASSWORD", "PASSWD", "PASSPHRASE", "PGPASS", "CREDENTIAL",
		"AUTH", "COOKIE", "ASKPASS", "NETRC", "_DSN", "_PASS", "_PWD", "WEBHOOK", "DATABASE_URL", "REDIS_URL",
		"MONGODB_URI", "MONGO_URL", "AMQP_URL"}
	secretSuffixes = []string{"_URL", "_URI", "_URLS", "_URIS", "PROXY"}
	secretPrefixes = []string{"AWS_", "AZURE_", "GOOGLE_", "GCLOUD_", "CLOUDSDK_", "GH_", "GITHUB_", "VAULT_", "OAS_",
		"SSH_", "GPG_", "KUBE", "DOCKER_"}
)

// checkEnvName says why name isn't a variable a check may be given, or nil: a check is the submitted code, so it gets
// nothing whose name says it holds a secret or reaches one (secretWords, secretSuffixes; an author, as in
// GIT_AUTHOR_NAME, isn't one), nothing of a credential's family or the bridge's own (secretPrefixes), and no model
// endpoint or key.
func checkEnvName(name string) error {
	if !envName.MatchString(name) {
		return errors.New("give a variable's name, such as GOFLAGS")
	}
	upper := strings.ToUpper(name)
	for _, word := range secretWords {
		if strings.Contains(strings.ReplaceAll(upper, "AUTHOR", ""), word) {
			return fmt.Errorf("its name says it holds a secret (%s) or reaches one, and a check, the submitted code, "+
				"gets none", word)
		}
	}
	for _, prefix := range secretPrefixes {
		if strings.HasPrefix(upper, prefix) {
			return fmt.Errorf("a check gets no %s variable: those hold credentials, reach them (an SSH or GnuPG "+
				"agent, a cluster, Docker) or are the bridge's own settings", prefix)
		}
	}
	for _, v := range modelKeyVars {
		if upper == v {
			return errors.New("a check gets no model endpoint or key")
		}
	}
	for _, suffix := range secretSuffixes {
		if strings.HasSuffix(upper, suffix) {
			return fmt.Errorf("a check gets no variable whose name ends %s: an address or a proxy's can hold a user "+
				"and password, and a check has no network to use one", suffix)
		}
	}
	return nil
}

// checkHomeRead says why pattern isn't a path a check may read under the person's home, or nil: a path from the home
// folder, as state.CheckPathPattern takes them but with ** only as its last segment (the folder and all it holds),
// that neither is nor holds nor lies in a credential folder (credentialPaths), and reaches into ~/Library, which holds
// the person's data and their apps' logins, only to name a cache there: Library/Caches/<name>, its name spelled out.
func checkHomeRead(pattern string) error {
	if err := state.CheckPathPattern(pattern); err != nil {
		return errors.New("give a path from your home folder, such as .m2/repository or .gradle/caches/**")
	}
	pat := strings.Split(strings.ToLower(pattern), "/")
	if slices.Contains(pat[:len(pat)-1], "**") {
		return errors.New("** may only end a path, as in .gradle/caches/**: the folder and everything in it")
	}
	for _, c := range credentialPaths {
		if reaches(pat, strings.Split(strings.ToLower(c), "/")) {
			return fmt.Errorf("it reaches ~/%s, which holds credentials no check reads", c)
		}
	}
	for _, f := range personalFolders {
		if reaches(pat, strings.Split(strings.ToLower(f), "/")) {
			return fmt.Errorf("it reaches ~/%s, which holds your own files", f)
		}
	}
	if reaches(pat, []string{"library"}) && !(len(pat) >= 3 && pat[0] == "library" && pat[1] == "caches" &&
		!strings.ContainsAny(pat[2], `*?[\`)) {
		return errors.New("it reaches ~/Library, which holds your data and your apps' logins: a check may read a " +
			"cache there by its name, such as Library/Caches/pip")
	}
	if len(pat) >= 3 && pat[0] == "library" && pat[1] == "caches" && personalCache(pat[2]) {
		return fmt.Errorf("~/Library/Caches/%s is a browser's or Apple's own cache, which holds what you do there",
			pat[2])
	}
	return nil
}

// personalFolders are the folders under home that hold the person's own files, which a check.toml can't open either.
var personalFolders = []string{"Documents", "Desktop", "Downloads", "Pictures", "Movies", "Music", "Public"}

// personalCache reports whether name, lower-cased, is a cache in ~/Library/Caches that holds what the person does:
// Apple's own apps' and the browsers'.
func personalCache(name string) bool {
	return strings.HasPrefix(name, "com.apple.") || slices.Contains([]string{"google", "firefox", "mozilla",
		"bravesoftware", "microsoft edge", "com.google.chrome", "org.mozilla.firefox", "com.brave.browser",
		"com.microsoft.edgemac", "com.operasoftware.opera", "company.thebrowser.browser"}, name)
}

// reaches reports whether pattern can match target, a folder that holds it, or something inside it.
func reaches(pat, target []string) bool {
	for n := 1; n <= len(target); n++ {
		if globMatch(pat, target[:n]) {
			return true
		}
	}
	return startsWith(pat, target)
}

// startsWith reports whether pattern can match a path whose first segments are segs.
func startsWith(pat, segs []string) bool {
	switch {
	case len(segs) == 0:
		return true
	case len(pat) == 0:
		return false
	case pat[0] == "**":
		return true
	}
	ok, _ := path.Match(pat[0], segs[0])
	return ok && startsWith(pat[1:], segs[1:])
}

// Protects reports whether the declaration protects file, a path from the repository's root: a pattern protects the
// paths it matches and everything in a folder it matches. The declaration itself is always protected, and so is what
// keep names, which each check starts with as prepare made it: a submission can't plant a build of its own there.
// Case is ignored, since a checkout on a case-insensitive file system writes Scripts/check.sh and scripts/check.sh to
// one file.
func (d CheckDecl) Protects(file string) bool {
	return strings.ToLower(file) == CheckFile || matchesAny(d.Protected, file) || matchesAny(d.Keep, file)
}

// FloorProtects reports whether floor, a repository's paths in rules 7's checker floor (policy.governance.protected),
// protects file: its patterns read as a declaration's protected paths do.
func FloorProtects(floor []string, file string) bool { return matchesAny(floor, file) }

// matchesAny reports whether one of patterns matches file or a folder holding it, ignoring case.
func matchesAny(patterns []string, file string) bool {
	segs := strings.Split(strings.ToLower(file), "/")
	for _, p := range patterns {
		pat := strings.Split(strings.ToLower(p), "/")
		for n := 1; n <= len(segs); n++ {
			if globMatch(pat, segs[:n]) {
				return true
			}
		}
	}
	return false
}

// globMatch matches a path's segments against a pattern's: ** stands for any number of segments, any other segment
// matches one as path.Match does.
func globMatch(pat, segs []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for i := 0; i <= len(segs); i++ {
				if globMatch(pat[1:], segs[i:]) {
					return true
				}
			}
			return false
		}
		if len(segs) == 0 {
			return false
		}
		if ok, _ := path.Match(pat[0], segs[0]); !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(segs) == 0
}

// keeps reports whether keep names rel, a path from the repository's root, and could name something beneath it: what
// a check's tree is seeded with, and where to look for it.
func (d CheckDecl) keeps(rel string) (named, beneath bool) {
	segs := strings.Split(rel, "/")
	for _, p := range d.Keep {
		pat := strings.Split(p, "/")
		named = named || globMatch(pat, segs)
		beneath = beneath || globPrefix(pat, segs)
	}
	return named, beneath
}

// globPrefix reports whether a path beneath segs could match pat.
func globPrefix(pat, segs []string) bool {
	for len(segs) > 0 {
		if len(pat) == 0 {
			return false
		}
		if pat[0] == "**" {
			return true
		}
		if ok, _ := path.Match(pat[0], segs[0]); !ok {
			return false
		}
		pat, segs = pat[1:], segs[1:]
	}
	return len(pat) > 0
}

// Flag is the first flag pattern line matches, or "".
func (d CheckDecl) Flag(line string) string {
	for i, re := range d.flags {
		if re.MatchString(line) {
			return d.Flags[i]
		}
	}
	return ""
}

// parseTOMLSubset parses top-level key = value lines, where a value is a basic or literal string or an array of them
// (which may span lines, with a trailing comma), and # comments. It refuses anything else.
func parseTOMLSubset(src string) (map[string]any, error) {
	p := &tomlParser{src: src, line: 1}
	out := map[string]any{}
	for {
		p.skipSpace(true)
		if p.eof() {
			return out, nil
		}
		at := p.line
		if p.peek() == '[' {
			return nil, fmt.Errorf("line %d: tables aren't part of %s; give top-level keys only", at, CheckFile)
		}
		key := p.bareKey()
		if key == "" {
			return nil, fmt.Errorf("line %d: expected a key", at)
		}
		switch key {
		case "command", "timeout", "protected", "flag", "prepare", "prepare_timeout", "keep", "env", "read":
		default:
			return nil, fmt.Errorf("line %d: unknown key %q (keys are command, timeout, protected, flag, prepare, "+
				"prepare_timeout, keep, env and read)", at, key)
		}
		if _, dup := out[key]; dup {
			return nil, fmt.Errorf("line %d: %s is given twice", at, key)
		}
		p.skipSpace(false)
		if !p.take('=') {
			return nil, fmt.Errorf("line %d: expected = after %s", at, key)
		}
		p.skipSpace(false)
		v, err := p.value()
		if err != nil {
			return nil, fmt.Errorf("line %d: %s: %w", at, key, err)
		}
		out[key] = v
		p.skipSpace(false)
		if !p.eof() && !p.take('\n') {
			return nil, fmt.Errorf("line %d: unexpected text after %s's value", p.line, key)
		}
	}
}

type tomlParser struct {
	src  string
	pos  int
	line int
}

func (p *tomlParser) eof() bool { return p.pos >= len(p.src) }

func (p *tomlParser) peek() byte { return p.src[p.pos] }

func (p *tomlParser) take(c byte) bool {
	if !p.eof() && p.src[p.pos] == c {
		p.pos++
		if c == '\n' {
			p.line++
		}
		return true
	}
	return false
}

// skipSpace skips blanks and a comment, and with newlines also line ends and the comments on following lines.
func (p *tomlParser) skipSpace(newlines bool) {
	for !p.eof() {
		switch c := p.peek(); {
		case c == ' ' || c == '\t' || c == '\r':
			p.pos++
		case c == '#':
			for !p.eof() && p.peek() != '\n' {
				p.pos++
			}
		case c == '\n' && newlines:
			p.take('\n')
		default:
			return
		}
	}
}

func (p *tomlParser) bareKey() string {
	start := p.pos
	for !p.eof() {
		c := p.peek()
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '-') {
			break
		}
		p.pos++
	}
	return p.src[start:p.pos]
}

func (p *tomlParser) value() (any, error) {
	if p.eof() {
		return nil, errors.New("expected a value")
	}
	if p.peek() != '[' {
		return p.str()
	}
	p.pos++
	var list []string
	for {
		p.skipSpace(true)
		if p.take(']') {
			return list, nil
		}
		s, err := p.str()
		if err != nil {
			return nil, err
		}
		list = append(list, s)
		p.skipSpace(true)
		if p.take(']') {
			return list, nil
		}
		if !p.take(',') {
			return nil, errors.New("expected , or ] in an array")
		}
	}
}

// str reads a basic ("…", with escapes) or literal ('…') string on one line.
func (p *tomlParser) str() (string, error) {
	if p.eof() {
		return "", errors.New("expected a string")
	}
	q := p.peek()
	if q != '"' && q != '\'' {
		return "", errors.New(`expected a string, in "double" or 'single' quotes`)
	}
	if strings.HasPrefix(p.src[p.pos:], strings.Repeat(string(q), 3)) {
		return "", errors.New("multi-line strings aren't part of " + CheckFile)
	}
	p.pos++
	start := p.pos
	for !p.eof() {
		c := p.peek()
		switch {
		case c == '\n':
			return "", errors.New("a string ends at the end of its line")
		case c == '\\' && q == '"':
			p.pos += 2
			continue
		case c == q:
			raw := p.src[start:p.pos]
			p.pos++
			if q == '\'' {
				return raw, nil
			}
			return unescapeTOML(raw)
		}
		p.pos++
	}
	return "", errors.New("a string isn't closed")
}

// unescapeTOML reads a basic string's escapes: \b \t \n \f \r \" \\ \uXXXX \UXXXXXXXX.
func unescapeTOML(raw string) (string, error) {
	var b strings.Builder
	for i := 0; i < len(raw); i++ {
		c := raw[i]
		if c != '\\' {
			b.WriteByte(c)
			continue
		}
		if i+1 >= len(raw) {
			return "", errors.New("a string ends in a lone backslash")
		}
		i++
		switch e := raw[i]; e {
		case 'b':
			b.WriteByte('\b')
		case 't':
			b.WriteByte('\t')
		case 'n':
			b.WriteByte('\n')
		case 'f':
			b.WriteByte('\f')
		case 'r':
			b.WriteByte('\r')
		case '"', '\\':
			b.WriteByte(e)
		case 'u', 'U':
			n := 4
			if e == 'U' {
				n = 8
			}
			if i+n >= len(raw) {
				return "", fmt.Errorf("\\%c needs %d hex digits", e, n)
			}
			r, err := strconv.ParseUint(raw[i+1:i+1+n], 16, 32)
			if err != nil || !utf8.ValidRune(rune(r)) {
				return "", fmt.Errorf("\\%c%s isn't a character", e, raw[i+1:i+1+n])
			}
			b.WriteRune(rune(r))
			i += n
		default:
			return "", fmt.Errorf("\\%c isn't an escape; write \\\\ for a backslash, or use 'single quotes'", e)
		}
	}
	return b.String(), nil
}
