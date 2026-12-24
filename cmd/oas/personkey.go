package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/person"
)

// oas person: the person key, made and used on the person's own device (docs/protocol.md, "Person keys"). It lives in
// a home of its own, never under OAS_HOME, that only its user can write, in folders only root and its user can
// change, and signs through the ssh-keygen init recorded, which root installed, on its own key file and never through
// ssh-agent, with the statement on stdin and any passphrase or PIN asked at the terminal. Before it signs, it shows the
// change in plain words on the person's terminal, and has them type there a code it shows only there, with anything
// typed before the question discarded; stdin and stdout take no part. Making or using it is refused in an
// agent's session or with no terminal, and a software key is refused beside an agent's key. These stop mistakes, not
// an agent that controls the machine or the person's account: a device that runs no agent, and the person logged in
// to their own account there rather than switched to it from an agent's shell, is what does.

// personHomeEnv names the person home in place of ~/.openagentswarm-person.
const personHomeEnv = "OAS_PERSON_HOME"

// personHome is where the person key lives, as an absolute path whose folders above the home have their links
// resolved, once, so that every use reaches the folder homeOwned checked. The home itself, if a link, homeOwned
// refuses.
func personHome() string {
	h := os.Getenv("OAS_PERSON_HOME")
	if h == "" {
		d, _ := os.UserHomeDir()
		h = filepath.Join(d, ".openagentswarm-person")
	}
	a, err := filepath.Abs(h)
	if err != nil {
		return h
	}
	return filepath.Join(resolvedPath(filepath.Dir(a)), filepath.Base(a))
}

// oasHomes are the folders memberships live in on this machine: OAS_HOME's, and the default one.
func oasHomes() []string {
	d, _ := os.UserHomeDir()
	return slices.Compact([]string{bridge.Home(), filepath.Join(d, ".openagentswarm")})
}

// agentKeysHere are the agent keys of memberships on this machine.
func agentKeysHere() []string {
	var out []string
	for _, h := range oasHomes() {
		keys, _ := filepath.Glob(filepath.Join(h, "swarms", "*", "*", "agent.key"))
		out = append(out, keys...)
	}
	return out
}

// resolvedPath is path made absolute with the links in the longest part of it that exists resolved, so two names of
// one folder compare equal.
func resolvedPath(path string) string {
	a, err := filepath.Abs(path)
	if err != nil {
		return path
	}
	rest := ""
	for p := a; ; {
		if r, err := filepath.EvalSymlinks(p); err == nil {
			return filepath.Join(r, rest)
		}
		parent := filepath.Dir(p)
		if parent == p {
			return a
		}
		rest, p = filepath.Join(filepath.Base(p), rest), parent
	}
}

// namesFold is whether this system's file names usually ignore case, as macOS's and Windows' do.
var namesFold = runtime.GOOS == "darwin" || runtime.GOOS == "windows"

// insideDir reports whether path is dir or inside it, links resolved, and case ignored where file names ignore it.
func insideDir(path, dir string) bool {
	a, b := resolvedPath(path), resolvedPath(dir)
	if namesFold {
		a, b = strings.ToLower(a), strings.ToLower(b)
	}
	rel, err := filepath.Rel(b, a)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// checkPersonPlace refuses a person home whose path holds a control or format character, or that is inside a folder
// memberships live in or holds one.
func checkPersonPlace(home string) error {
	if clean(home) != home {
		return fmt.Errorf("the person home %s holds a control or format character, and ssh-keygen names the key's "+
			"file when it asks the passphrase, on the terminal itself: name another with %s", home, personHomeEnv)
	}
	for _, h := range oasHomes() {
		if insideDir(home, h) {
			return fmt.Errorf("the person home %s is inside %s, where memberships live: name another with %s",
				home, h, personHomeEnv)
		}
		if insideDir(h, home) {
			return fmt.Errorf("the person home %s holds %s, where memberships live: name another with %s",
				home, h, personHomeEnv)
		}
	}
	return nil
}

// checkPersonHome is what every command that reads the person home checks first: where it is, and on Unix that it
// is its user's alone.
func checkPersonHome(home string) error {
	if err := checkPersonPlace(home); err != nil {
		return err
	}
	return homeOwned(home)
}

// personRecord is person.json: the public halves of the home's keys, the ssh-keygen and security-key provider init
// recorded, and the bindings it signed.
type personRecord struct {
	Key        string          `json:"key"`
	Recovery   string          `json:"recovery,omitempty"`
	Retired    []string        `json:"retired,omitempty"` // keys init --rotate replaced, oldest first
	SSHKeygen  string          `json:"ssh_keygen"`
	SKProvider string          `json:"sk_provider,omitempty"`
	Bindings   []personBinding `json:"bindings,omitempty"`
	// Signatures are the votes and proposals this home signed (oas person sign and propose), oldest first.
	Signatures []personSignature `json:"signatures,omitempty"`
}

// personBinding is a binding this home signed: the binding it replaces and the one it makes, the line it printed,
// and whether this home has seen it in the swarm's log. Until it has, it is pending.
type personBinding struct {
	Swarm      string         `json:"swarm"`
	Principal  string         `json:"principal"`
	Previous   person.Binding `json:"previous"`
	Key        string         `json:"key,omitempty"`
	Recovery   string         `json:"recovery,omitempty"`
	AdmittedBy string         `json:"admitted_by,omitempty"`
	Strike     bool           `json:"strike,omitempty"`
	Line       string         `json:"line,omitempty"`
	Logged     bool           `json:"logged,omitempty"`
	Made       time.Time      `json:"made"`
}

func (b personBinding) binding() person.Binding {
	return person.Binding{Key: b.Key, Recovery: b.Recovery}
}

// change is the binding b signs, without its line or what this home knows of it.
func (b personBinding) change() personBinding {
	b.Line, b.Logged, b.Made = "", false, time.Time{}
	return b
}

// record keeps b among the bindings this home signed, in place of a pending one it signs again.
func (r *personRecord) record(b personBinding) {
	if i := slices.IndexFunc(r.Bindings, func(x personBinding) bool {
		return !x.Logged && x.change() == b.change()
	}); i >= 0 {
		r.Bindings[i] = b
		return
	}
	r.Bindings = append(r.Bindings, b)
}

func readPersonRecord(home string) (*personRecord, error) {
	raw, err := os.ReadFile(filepath.Join(home, "person.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("no person key in %s: make one with oas person init", home)
	}
	if err != nil {
		return nil, err
	}
	var r personRecord
	if err := json.Unmarshal(raw, &r); err != nil {
		return nil, fmt.Errorf("%s: %w", filepath.Join(home, "person.json"), err)
	}
	return &r, nil
}

func (r *personRecord) save(home string) error {
	raw, _ := json.MarshalIndent(r, "", "  ")
	tmp := filepath.Join(home, "person.json.tmp")
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, filepath.Join(home, "person.json"))
}

// checkFiles refuses a home whose .pub files hold other keys than person.json names: something changed one.
func (r *personRecord) checkFiles(home string) error {
	names := map[string]string{"key": r.Key, "recovery": r.Recovery}
	for i, k := range r.Retired {
		names[fmt.Sprintf("retired-%d", i+1)] = k
	}
	for name, want := range names {
		pub := filepath.Join(home, name+".pub")
		got, err := readPublicKey(pub)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if got != want {
			return fmt.Errorf("%s holds %s, and person.json names %s for it: something changed the person home, so "+
				"nothing is signed until you know what", pub, fingerprintOf(got), orNone(fingerprintOf(want)))
		}
	}
	return nil
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// since is the binding of principal in swarm this home last saw logged, the empty one if none, and the bindings it
// signed for them after it that it hasn't seen logged.
func (r *personRecord) since(swarm, principal string) (person.Binding, []personBinding) {
	var base person.Binding
	var pending []personBinding
	for _, b := range r.Bindings {
		if b.Swarm != swarm || b.Principal != principal {
			continue
		}
		if b.Logged {
			base, pending = b.binding(), nil
		} else {
			pending = append(pending, b)
		}
	}
	return base, pending
}

// markLogged marks the last binding this home signed for principal in swarm that makes b as seen in the log.
func (r *personRecord) markLogged(swarm, principal string, b person.Binding) {
	for i := len(r.Bindings) - 1; i >= 0; i-- {
		if x := &r.Bindings[i]; x.Swarm == swarm && x.Principal == principal && x.binding() == b && !b.Empty() {
			x.Logged = true
			return
		}
	}
}

// current is the binding of principal in swarm: the log's, through a bridge on this machine if one answers, else the
// last this home signed.
func (r *personRecord) current(swarm, principal string) (person.Binding, error) {
	lv, err := loggedBinding(swarm, principal)
	if err != nil || lv.found {
		return lv.binding, err
	}
	for i := len(r.Bindings) - 1; i >= 0; i-- {
		if b := r.Bindings[i]; b.Swarm == swarm && b.Principal == principal {
			return b.binding(), nil
		}
	}
	return person.Binding{}, nil
}

// knownKeys are the texts of the keys this home has held or bound, and those in files, by fingerprint.
func (r *personRecord) knownKeys(files map[string]string) map[string]string {
	out := map[string]string{}
	add := func(k string) {
		if k != "" {
			out[fingerprintOf(k)] = k
		}
	}
	for _, k := range append([]string{r.Key, r.Recovery}, r.Retired...) {
		add(k)
	}
	for _, b := range r.Bindings {
		for _, k := range []string{b.Key, b.Recovery, b.Previous.Key, b.Previous.Recovery} {
			add(k)
		}
	}
	for k := range files {
		add(k)
	}
	return out
}

// previousFlag reads --previous: none, or the bound key's fingerprint (none for no key) and the recovery key's after
// a comma, each a key this home knows.
func (r *personRecord) previousFlag(v string, files map[string]string) (person.Binding, error) {
	if v == "none" {
		return person.Binding{}, nil
	}
	known := r.knownKeys(files)
	text := func(fp string) (string, error) {
		fp = strings.TrimSpace(fp)
		if fp == "none" {
			return "", nil
		}
		if !strings.HasPrefix(fp, "SHA256:") {
			fp = "SHA256:" + fp
		}
		if k, ok := known[fp]; ok {
			return k, nil
		}
		return "", fmt.Errorf("--previous names %s, and this home knows no key of that fingerprint: give its file "+
			"with --sign-with (its .pub beside it)", fp)
	}
	keyFP, recFP, _ := strings.Cut(v, ",")
	var b person.Binding
	var err error
	if b.Key, err = text(keyFP); err != nil {
		return b, err
	}
	if recFP != "" {
		if b.Recovery, err = text(recFP); err != nil {
			return b, err
		}
	}
	return b, nil
}

// previousChoice is the binding a new binding replaces, where this home learned it, and whether it is a binding this
// home signed and holds as pending that a bridge says is logged: then the person's code also takes the bridge's word.
type previousChoice struct {
	binding person.Binding
	source  string
	pending bool
}

// previous is the binding a new binding next of principal in swarm replaces: the one --previous names; else, when a
// bridge on this machine answers, the one the log holds by its account, if that is the last binding this home saw
// logged and nothing it signed since is pending but next again, or if it is one this home signed and holds as
// pending, which the person then confirms; else, with no bridge, the last this home saw logged when nothing it signed
// since is pending but next again. Otherwise it can't tell which binding the swarm holds, and says how to name it.
func (r *personRecord) previous(swarm, principal, flagValue string, next person.Binding,
	files map[string]string) (previousChoice, error) {
	if flagValue != "" {
		b, err := r.previousFlag(flagValue, files)
		if err == nil {
			r.markLogged(swarm, principal, b)
		}
		return previousChoice{binding: b, source: "as you named it with --previous"}, err
	}
	lv, err := loggedBinding(swarm, principal)
	if err != nil {
		return previousChoice{}, fmt.Errorf("%w: name the binding the swarm holds with --previous", err)
	}
	base, pending := r.since(swarm, principal)
	var other []personBinding
	for _, p := range pending {
		if p.binding() != next && !slices.ContainsFunc(other, func(o personBinding) bool {
			return o.binding() == p.binding()
		}) {
			other = append(other, p)
		}
	}
	if lv.found {
		bridged := previousChoice{binding: lv.binding, source: lv.source()}
		if lv.binding == base && len(other) == 0 {
			return bridged, nil
		}
		if i := slices.IndexFunc(pending, func(p personBinding) bool {
			return p.binding() == lv.binding && !lv.binding.Empty()
		}); i >= 0 {
			bridged.pending = true
			bridged.source += fmt.Sprintf("; this home signed it %s and hasn't seen it logged",
				pending[i].Made.Format("2006-01-02 15:04"))
			return bridged, nil
		}
	} else if len(other) == 0 {
		src := "as this home last saw it logged"
		if base.Empty() {
			src = "as this home has seen no binding of it logged"
		}
		return previousChoice{binding: base, source: src}, nil
	}
	var b strings.Builder
	if lv.found {
		fmt.Fprintf(&b, "%s says the log holds %s for %s; this home last saw %s logged", clean(lv.where()),
			previousValue(lv.binding), principal, previousValue(base))
		if len(other) > 0 {
			b.WriteString(", and signed bindings since that it hasn't seen logged")
		}
		b.WriteString(", so it doesn't take the bridge's word alone. Say which binding the swarm holds with " +
			"--previous:")
		fmt.Fprintf(&b, "\n  --previous %s   if it holds the one the bridge names", previousValue(lv.binding))
	} else {
		fmt.Fprintf(&b, "this home signed bindings for %s in %s that it hasn't seen in the log, so it can't tell "+
			"which the swarm holds. Say which with --previous:", principal, swarm)
	}
	for _, p := range other {
		if lv.found && p.binding() == lv.binding {
			continue
		}
		fmt.Fprintf(&b, "\n  --previous %s   if it holds the one signed %s", previousValue(p.binding()),
			p.Made.Format("2006-01-02 15:04"))
	}
	switch {
	case lv.found && base == lv.binding:
	case base.Empty():
		fmt.Fprintf(&b, "\n  --previous none   if it holds none of those")
	default:
		fmt.Fprintf(&b, "\n  --previous %s   if it holds the one this home last saw logged", previousValue(base))
	}
	fmt.Fprintf(&b, "\noas person status on a machine of an agent of %s shows the binding its log holds.", principal)
	return previousChoice{}, errors.New(b.String())
}

// previousValue is --previous's value for b.
func previousValue(b person.Binding) string {
	switch {
	case b.Empty():
		return "none"
	case b.Recovery == "":
		return fingerprintOf(b.Key)
	}
	return orNone(fingerprintOf(b.Key)) + "," + fingerprintOf(b.Recovery)
}

// loggedView is principal's binding in swarm as a bridge on this machine reads the log: the binding, the entry that
// made it, the membership whose bridge answered, and whether one did.
type loggedView struct {
	binding person.Binding
	entry   string
	dir     string
	found   bool
}

// where names the bridge that answered.
func (v loggedView) where() string { return "the bridge at " + v.dir }

// source says where a summary's binding came from.
func (v loggedView) source() string {
	if v.entry == "" {
		return clean("as the log holds it, through " + v.where() + ": no binding")
	}
	return clean("as the log holds it, through " + v.where() + ", entry " + v.entry)
}

var entryID = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// loggedBinding is principal's binding in swarm as a bridge on this machine reads the log. A bridge is a program like
// any other on the machine: an answer whose keys aren't person keys, or whose entry isn't an entry's id, is refused,
// and what it says is shown as its word, never taken as this home's own record.
func loggedBinding(swarm, principal string) (loggedView, error) {
	dir, lb, ok, err := bridgeBinding(swarm, principal)
	if err != nil || !ok {
		return loggedView{}, err
	}
	v := loggedView{binding: person.Binding{Key: lb.Key, Recovery: lb.Recovery}, entry: lb.Entry, dir: dir, found: true}
	for _, k := range []string{lb.Key, lb.Recovery} {
		if _, err := person.ParseKey(k); k != "" && err != nil {
			return loggedView{}, fmt.Errorf("%s answered a binding of %s whose key isn't a person key (%v)",
				clean(v.where()), principal, err)
		}
	}
	if v.binding.Empty() != (lb.Entry == "") || lb.Entry != "" && !entryID.MatchString(lb.Entry) {
		return loggedView{}, fmt.Errorf("%s answered a binding of %s with no entry's id for it", clean(v.where()),
			principal)
	}
	return v, nil
}

// errNoPeerCredentials is peerUID's answer where the system doesn't say whose process is at a socket's other end:
// there oas person asks no bridge, as though none answered.
var errNoPeerCredentials = errors.New("this system doesn't say whose process is at a socket's other end")

// bridgeBinding asks the bridges of this machine's memberships in swarm, each whose socket is this user's and answers
// from a process of this user's, for principal's binding: the membership whose bridge answered, its answer, and
// whether one did. Tests swap it.
var bridgeBinding = func(swarm, principal string) (string, bridge.LoggedBinding, bool, error) {
	for _, dir := range membershipsIn(swarm) {
		if err := socketMine(bridge.SocketPath(dir)); err != nil {
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			return "", bridge.LoggedBinding{}, false, err
		}
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var got map[string]bridge.LoggedBinding
		err := bridge.NewCheckedPassiveClient(dir, peerMine).Call(ctx,
			"/person-keys?principal="+url.QueryEscape(principal), nil, &got)
		cancel()
		if err == nil {
			return dir, got[principal], true, nil
		}
		if errors.Is(err, errNoPeerCredentials) {
			return "", bridge.LoggedBinding{}, false, nil
		}
		if errors.Is(err, errNotMyBridge) {
			return "", bridge.LoggedBinding{}, false, err
		}
	}
	return "", bridge.LoggedBinding{}, false, nil
}

// membershipsIn are the membership folders on this machine in swarm, or in any swarm for "".
func membershipsIn(swarm string) []string {
	var out []string
	for _, h := range oasHomes() {
		cfgs, _ := filepath.Glob(filepath.Join(h, "swarms", "*", "*", "config.json"))
		for _, c := range cfgs {
			dir := filepath.Dir(c)
			if cfg, err := bridge.ReadConfig(dir); err == nil && (swarm == "" || cfg.SwarmID == swarm) &&
				!slices.Contains(out, dir) {
				out = append(out, dir)
			}
		}
	}
	return out
}

// keygenCall is a run of ssh-keygen: the binary init recorded, the security-key provider it recorded, the person
// home, its arguments, and what it signs, read on stdin; with no stdin it has the person's terminal. said is where
// what it prints goes, stderr when nil; sshKeygen gets a buffer there.
type keygenCall struct {
	path, provider, home string
	args                 []string
	stdin                []byte
	quiet                bool
	said                 io.Writer
}

// runKeygen runs ssh-keygen once the binary and any security-key provider pass checkProgram, as they must before
// every run, by their paths with links resolved: a program another user can swap is theirs to run as the person. The
// provider reaches ssh-keygen only as SSH_SK_PROVIDER with its links resolved, never by -w, which would override it.
// What ssh-keygen prints, which names files, is cleaned before it is shown.
func runKeygen(c keygenCall) ([]byte, error) {
	var err error
	if c.path, err = checkProgram("ssh-keygen", c.path); err != nil {
		return nil, err
	}
	if c.provider != "" {
		if c.provider, err = checkProgram("the security-key provider", c.provider); err != nil {
			return nil, err
		}
	}
	to := c.said
	if to == nil {
		to = os.Stderr
	}
	var said bytes.Buffer
	c.said = &said
	out, err := sshKeygen(c)
	if !c.quiet && said.Len() > 0 {
		io.WriteString(to, clean(said.String()))
	}
	return out, err
}

// checkExecutable is safePath; tests swap it to take their fake ssh-keygen.
var checkExecutable = safePath

// homeMade runs once init has made the person home, before it checks the home again. Tests swap it to change the
// home in that moment.
var homeMade = func(home string) {}

// checkProgram refuses a program oas person runs that root didn't install, and says which it runs; it returns the
// program's path with links resolved.
func checkProgram(what, path string) (string, error) {
	real, err := checkExecutable(path)
	if err != nil {
		return "", fmt.Errorf("%s at %s can't be run as the person: %v. oas person runs only an ssh-keygen and a "+
			"security-key provider root installed, the system's own or one under a folder root owns, whose files and "+
			"folders no one else may write: a copy elsewhere still loads libraries from where it came. On macOS that "+
			"is /usr/bin/ssh-keygen for a key in a file, and a security key needs an OpenSSH whose whole install is "+
			"root's. Record it with oas person init --ssh-keygen or --sk-provider", what, clean(path), clean(err.Error()))
	}
	return real, nil
}

// sshKeygen runs ssh-keygen with keygenEnv's environment and returns what it printed on stdout when it signs; the rest
// it prints goes to c.said, and quiet discards it. It asks the passphrase or PIN at the terminal itself. Call it
// through runKeygen. Tests swap it.
var sshKeygen = func(c keygenCall) ([]byte, error) {
	cmd := exec.Command(c.path, c.args...)
	cmd.Env = keygenEnv(c.home, c.provider)
	var stdout bytes.Buffer
	switch {
	case c.quiet:
		cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	case c.stdin != nil:
		cmd.Stdin, cmd.Stdout, cmd.Stderr = bytes.NewReader(c.stdin), &stdout, c.said
	default:
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, c.said, c.said
	}
	if err := cmd.Run(); err != nil {
		if errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist) {
			return nil, fmt.Errorf("%s, the ssh-keygen this person home recorded, isn't there: put the path of "+
				"OpenSSH's ssh-keygen in person.json's ssh_keygen", c.path)
		}
		return nil, fmt.Errorf("ssh-keygen %s: %w", c.args[0], err)
	}
	return stdout.Bytes(), nil
}

// noAgent is the SSH_AUTH_SOCK ssh-keygen gets, so it asks no ssh-agent: empty, which OpenSSH reads as no agent; on
// Windows, where an empty one leaves OpenSSH to its default agent, a name no file can have.
func noAgent(home string) string {
	if runtime.GOOS == "windows" {
		return filepath.Join(home, "<no ssh-agent>")
	}
	return ""
}

// keygenEnv is all ssh-keygen gets of the environment: what finds the user's home and speaks at the terminal, the
// SSH_AUTH_SOCK of no agent, and the security-key provider init recorded. Nothing names a program to ask the
// passphrase or PIN of (SSH_ASKPASS, DISPLAY), or another provider, so ssh-keygen asks at the terminal and signs only
// with what init chose.
func keygenEnv(home, provider string) []string {
	keep := []string{"HOME", "USER", "LOGNAME", "LANG", "TERM"}
	if runtime.GOOS == "windows" {
		keep = append(keep, "USERPROFILE", "USERNAME", "SYSTEMROOT", "SYSTEMDRIVE", "WINDIR", "TEMP", "TMP",
			"HOMEDRIVE", "HOMEPATH", "PROGRAMDATA")
	}
	var env []string
	for _, e := range os.Environ() {
		name, _, _ := strings.Cut(e, "=")
		if strings.HasPrefix(name, "LC_") || slices.ContainsFunc(keep, func(k string) bool {
			return k == name || (runtime.GOOS == "windows" && strings.EqualFold(k, name))
		}) {
			env = append(env, e)
		}
	}
	env = append(env, "SSH_AUTH_SOCK="+noAgent(home))
	if provider != "" {
		env = append(env, "SSH_SK_PROVIDER="+provider)
	}
	return env
}

// lookSSHKeygen finds ssh-keygen on PATH, as an absolute path, for init to record. Tests swap it.
var lookSSHKeygen = func() (string, error) {
	p, err := exec.LookPath("ssh-keygen")
	if err != nil {
		return "", errors.New("ssh-keygen isn't installed: install OpenSSH (its client tools), then run this again")
	}
	return filepath.Abs(p)
}

func runPerson(args []string) (err error) {
	defer func() {
		if err != nil && !errors.Is(err, errSaid) {
			err = errors.New(clean(err.Error()))
		}
	}()
	if len(args) == 0 {
		return errors.New("usage: oas person init|bind|admit|sign|propose|attach|status")
	}
	sub, args := args[0], args[1:]
	if isHelp(sub) {
		fmt.Print("Usage of oas person (each command's -h lists its flags):\n" + usageOf("person"))
		return nil
	}
	parse := func(fs *flag.FlagSet) []string {
		var pos []string
		for rest := args; len(rest) > 0; {
			if errors.Is(fs.Parse(rest), flag.ErrHelp) {
				return nil
			}
			if rest = fs.Args(); len(rest) > 0 {
				pos, rest = append(pos, rest[0]), rest[1:]
			}
		}
		return pos
	}
	switch sub {
	case "init":
		fs := newFlagSet("person init", flag.ExitOnError)
		sk := fs.Bool("sk", false, "make the key on a FIDO security key, each signature a touch and a PIN")
		recoverySK := fs.Bool("recovery-sk", false, "make the recovery key on a security key too: a second one")
		noRecovery := fs.Bool("no-recovery", false, "make no recovery key: a stolen key can then be replaced only "+
			"by the swarm's people")
		rotate := fs.Bool("rotate", false, "make a new key in place of this home's, keeping the old one to sign "+
			"the change (oas person bind)")
		provider := fs.String("sk-provider", "", "the security-key middleware ssh-keygen uses, as an absolute "+
			"path, where its own build has none (macOS's): one root installed, recorded, and shown at every signature")
		keygen := fs.String("ssh-keygen", "", "the ssh-keygen to record, as an absolute path, in place of the one on "+
			"PATH: one root installed, it and every folder above it root's and writable by no one else")
		parse(fs)
		return personInit(os.Stdout, *sk, *recoverySK, *noRecovery, *rotate, *provider, *keygen)
	case "bind":
		fs := newFlagSet("person bind", flag.ExitOnError)
		swarm := fs.String("swarm", "", "the swarm: its id, or its share link")
		principal := fs.String("principal", "", "your principal in it, as oas status on your agent's machine shows")
		root := fs.Bool("root", false, "the swarm's first binding, the founder's, which no one admits")
		admittedBy := fs.String("admitted-by", "", "the principal whose person admits you, for a first binding")
		strike := fs.Bool("strike", false, "drop the votes the replaced key signed on open proposals")
		remove := fs.Bool("remove", false, "bind no key, keeping the recovery key: for a key that may be stolen")
		previous := fs.String("previous", "", "the binding the swarm holds, which this one replaces: the key's "+
			"fingerprint (none for no key), then a comma and the recovery key's if one is bound; or none")
		var signWith multi
		fs.Var(&signWith, "sign-with", "a private key file to sign with besides this home's, such as the recovery "+
			"key once moved away (repeatable; its .pub beside it)")
		parse(fs)
		return personBind(os.Stdout, *swarm, *principal, *root, *admittedBy, *strike, *remove, *previous, signWith)
	case "admit":
		fs := newFlagSet("person admit", flag.ExitOnError)
		pos := parse(fs)
		if len(pos) != 1 {
			return errors.New("usage: oas person admit <line>, the line oas person bind printed for the new person")
		}
		return personAdmit(os.Stdout, pos[0])
	case "attach":
		fs := newFlagSet("person attach", flag.ExitOnError)
		sw := fs.String("swarm", "", "swarm name")
		ag := fs.String("agent", "", "agent id")
		dirFlag := fs.String("dir", "", "membership folder")
		pos := parse(fs)
		if len(pos) != 1 {
			return errors.New("usage: oas person attach <line>, on a machine of an agent of the line's principal")
		}
		dir := *dirFlag
		if dir == "" {
			var err error
			if dir, err = pickMembership(*sw, *ag); err != nil {
				return err
			}
		}
		if person.IsSigLine(pos[0]) {
			return personAttachSig(os.Stdout, dir, pos[0])
		}
		return personAttach(os.Stdout, dir, pos[0])
	case "sign":
		fs := newFlagSet("person sign", flag.ExitOnError)
		statement := fs.Bool("statement", false, "show the statement you sign, exactly, before you sign it")
		principal := fs.String("principal", "", "your principal in the swarm, where this home signs for more than one")
		pos := parse(fs)
		if len(pos) != 4 || pos[1] != "vote" {
			return errors.New("usage: oas person sign <share link> vote <proposal> yes|no|abstain")
		}
		return personSign(os.Stdout, pos[0], pos[2], pos[3], *principal, *statement)
	case "propose":
		fs := newFlagSet("person propose", flag.ExitOnError)
		statement := fs.Bool("statement", false, "show the statement you sign, exactly, before you sign it")
		principal := fs.String("principal", "", "your principal in the swarm, where this home signs for more than one")
		rationale := fs.String("rationale", "", "why: the voters read it before anything else")
		var cites multi
		fs.Var(&cites, "evidence", "an entry a member.remove or a repo.reset cites, by its log index; repeat for "+
			"each, in the order you cite them")
		pos := parse(fs)
		if len(pos) != 3 {
			return errors.New("usage: oas person propose <share link> <type> <value> --rationale <why> " +
				"[--evidence <log index>]...")
		}
		evidence := make([]int64, 0, len(cites))
		for _, c := range cites {
			i, err := strconv.ParseInt(strings.TrimSpace(c), 10, 64)
			if err != nil {
				return fmt.Errorf("--evidence names an entry by its log index, a whole number from 0, not %q", c)
			}
			evidence = append(evidence, i)
		}
		return personPropose(os.Stdout, pos[0], pos[1], pos[2], *rationale, evidence, *principal, *statement)
	case "status":
		fs := newFlagSet("person status", flag.ExitOnError)
		jsonOut := fs.Bool("json", false, "print JSON even at a terminal")
		parse(fs)
		return personStatus(os.Stdout, *jsonOut || !isTerminal(os.Stdout))
	}
	return fmt.Errorf("unknown person command %q (oas person init|bind|admit|sign|propose|attach|status)", sub)
}

// keyFiles are the names of the files a person home keeps keys in: the key, the recovery key, a key init is making,
// and the keys --rotate retired.
func keyFiles(home string) []string {
	var out []string
	for _, n := range []string{"key", "recovery", "key.new", "recovery.new"} {
		for _, ext := range []string{"", ".pub"} {
			if _, err := os.Lstat(filepath.Join(home, n+ext)); err == nil {
				out = append(out, n+ext)
			}
		}
	}
	retired, _ := filepath.Glob(filepath.Join(home, "retired-*"))
	for _, r := range retired {
		out = append(out, filepath.Base(r))
	}
	return out
}

// freshHome refuses to make keys in a home that holds any, or a person.json: init writes over no key, whatever
// person.json says or fails to.
func freshHome(home string) error {
	if _, err := os.Lstat(filepath.Join(home, "person.json")); err == nil {
		rec, err := readPersonRecord(home)
		if err != nil {
			return fmt.Errorf("%v, and init writes over no key: mend person.json (oas person status reads it when it "+
				"is right), or move %s aside and run oas person init again, keeping the folder you moved: a key a "+
				"swarm binds still signs for you", err, home)
		}
		return fmt.Errorf("%s already holds a person key, %s: oas person status shows it, and --rotate makes a "+
			"new one in its place", home, fingerprintOf(rec.Key))
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if files := keyFiles(home); len(files) > 0 {
		return fmt.Errorf("%s holds %s but no person.json, and init writes over no key: put back person.json if you "+
			"have it, or move %s aside and run oas person init again, keeping the folder you moved: a key a swarm "+
			"binds still signs for you", home, strings.Join(files, ", "), home)
	}
	return nil
}

// personInit makes the home's key, and its recovery key unless told not to.
func personInit(out io.Writer, sk, recoverySK, noRecovery, rotate bool, provider, keygen string) error {
	term, err := personTerminal("making a person key")
	if err != nil {
		return err
	}
	term.Close()
	home := personHome()
	if err := checkPersonPlace(home); err != nil {
		return err
	}
	if keys := agentKeysHere(); len(keys) > 0 && (!sk || (!noRecovery && !rotate && !recoverySK)) {
		return fmt.Errorf("an agent's key is on this machine (%s), and a software person key never sits beside one: "+
			"make the key on a device that runs no agent, or on security keys (--sk --recovery-sk, or --sk "+
			"--no-recovery) from a user account no agent runs as", keys[0])
	}
	if provider != "" {
		if fi, err := os.Stat(provider); !filepath.IsAbs(provider) || err != nil || !fi.Mode().IsRegular() {
			return fmt.Errorf("--sk-provider takes the absolute path of the security-key middleware, a file; %s "+
				"isn't one", provider)
		}
		if _, err := checkProgram("the security-key provider", provider); err != nil {
			return err
		}
	}
	if keygen != "" && !filepath.IsAbs(keygen) {
		return fmt.Errorf("--ssh-keygen takes an absolute path; %s isn't one", keygen)
	}
	if err := homePlace(home); err != nil {
		return err
	}
	if err := fixHomePerms(home); err != nil {
		return err
	}
	if err := homeOwned(home); err != nil {
		return err
	}
	var rec *personRecord
	retired := ""
	if rotate {
		if rec, err = readPersonRecord(home); err != nil {
			return err
		}
		if err := rec.checkFiles(home); err != nil {
			return err
		}
		retired = fmt.Sprintf("retired-%d", len(rec.Retired)+1)
		for _, f := range []string{"key", retired, retired + ".pub"} {
			_, err := os.Lstat(filepath.Join(home, f))
			if exists := err == nil; exists == (f == "key") {
				continue
			}
			return fmt.Errorf("--rotate moves %s to %s, and %s: move what is in the way aside", filepath.Join(home, "key"),
				filepath.Join(home, retired), map[bool]string{true: "there is no key to move",
					false: filepath.Join(home, f) + " is in the way"}[f == "key"])
		}
	} else {
		if err := freshHome(home); err != nil {
			return err
		}
		rec = &personRecord{}
	}
	if keygen != "" {
		rec.SSHKeygen = keygen
	}
	if rec.SSHKeygen == "" {
		if rec.SSHKeygen, err = lookSSHKeygen(); err != nil {
			return err
		}
	}
	if _, err := checkProgram("ssh-keygen", rec.SSHKeygen); err != nil {
		return err
	}
	if provider != "" {
		rec.SKProvider = provider
	}
	fmt.Fprintf(out, "ssh-keygen: %s\n", oneLine(rec.SSHKeygen))
	if rec.SKProvider != "" {
		fmt.Fprintf(out, "Security-key provider: %s\n", oneLine(rec.SKProvider))
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	homeMade(home)
	if err := homeOwned(home); err != nil {
		return err
	}
	key, err := makePersonKey(out, rec, home, "key.new", sk)
	if err != nil {
		return err
	}
	recovery := ""
	if !noRecovery && !rotate {
		fmt.Fprintln(out, "Now the recovery key, which replaces the key if it is lost or stolen.")
		if recovery, err = makePersonKey(out, rec, home, "recovery.new", recoverySK); err != nil {
			removeKeyFile(home, "key.new")
			return err
		}
	}
	moves := [][2]string{{"key.new", "key"}}
	if rotate {
		moves = [][2]string{{"key", retired}, {"key.new", "key"}}
		rec.Retired = append(rec.Retired, rec.Key)
	}
	if recovery != "" {
		moves, rec.Recovery = append(moves, [2]string{"recovery.new", "recovery"}), recovery
	}
	for _, m := range moves {
		for _, ext := range []string{"", ".pub"} {
			if err := os.Rename(filepath.Join(home, m[0]+ext), filepath.Join(home, m[1]+ext)); err != nil {
				return err
			}
		}
	}
	rec.Key = key
	if err := rec.save(home); err != nil {
		return err
	}
	fmt.Fprintf(out, "\nYour person key: %s, in %s.\n", fingerprintOf(rec.Key), oneLine(home))
	if rotate {
		fmt.Fprintln(out, "It replaces "+fingerprintOf(rec.Retired[len(rec.Retired)-1])+" once you bind it: oas "+
			"person bind --swarm <swarm> --principal <principal>, for each swarm.")
	}
	if recovery != "" {
		fmt.Fprintf(out, "Your recovery key: %s. Once your first binding is signed, move %s and its .pub to "+
			"storage you keep apart, such as a USB stick: oas person bind asks for it with --sign-with.\n",
			fingerprintOf(rec.Recovery), oneLine(filepath.Join(home, "recovery")))
	}
	return nil
}

func removeKeyFile(home, name string) {
	os.Remove(filepath.Join(home, name))
	os.Remove(filepath.Join(home, name+".pub"))
}

// makePersonKey has ssh-keygen make a key named name in home, where nothing of that name is, and returns its text. A
// software key must have a passphrase, its file encrypted with 100 rounds of bcrypt; a security key's handle asks for a
// touch and the PIN at every signature.
func makePersonKey(out io.Writer, rec *personRecord, home, name string, sk bool) (string, error) {
	path := filepath.Join(home, name)
	for _, ext := range []string{"", ".pub"} {
		if _, err := os.Lstat(path + ext); err == nil {
			return "", fmt.Errorf("%s is in the way, and init writes over no key: move it aside", path+ext)
		}
	}
	args := []string{"-t", "ed25519", "-a", "100", "-C", "oas person key", "-f", path}
	if sk {
		args = []string{"-t", "ed25519-sk", "-O", "verify-required", "-O", "application=ssh:oas", "-C",
			"oas person key", "-f", path}
		fmt.Fprintln(out, "ssh-keygen makes the key on your security key: touch it, and give it a PIN if it has none.")
	} else {
		fmt.Fprintln(out, "ssh-keygen makes the key: give it a passphrase, which every signature asks for.")
	}
	call := keygenCall{path: rec.SSHKeygen, provider: rec.SKProvider, home: home, args: args, said: out}
	if _, err := runKeygen(call); err != nil {
		return "", err
	}
	call.args, call.quiet = []string{"-y", "-P", "", "-f", path}, true
	if !sk {
		if _, err := runKeygen(call); err == nil {
			removeKeyFile(home, name)
			return "", errors.New("the key has no passphrase, so anyone who copies the file holds it: run oas " +
				"person init again and give it one")
		}
	}
	return readPublicKey(path + ".pub")
}

// readPublicKey reads a .pub file as ssh-keygen writes it, its comment dropped.
func readPublicKey(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	f := strings.Fields(string(raw))
	if len(f) < 2 {
		return "", fmt.Errorf("%s isn't an OpenSSH public key", path)
	}
	k, err := person.ParseKey(f[0] + " " + f[1])
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	return k.String(), nil
}

// fingerprintOf names a key by its fingerprint, "" for none, and never by its text, which may not be a key.
func fingerprintOf(text string) string {
	if text == "" {
		return ""
	}
	k, err := person.ParseKey(text)
	if err != nil {
		return "(not a key)"
	}
	return k.Fingerprint()
}

// personKeyFiles are the private key files this home and signWith hold, by their key's text, as absolute paths.
func personKeyFiles(home string, rec *personRecord, signWith []string) map[string]string {
	files := map[string]string{}
	names := []string{"key", "recovery"}
	for i := range rec.Retired {
		names = append(names, fmt.Sprintf("retired-%d", i+1))
	}
	for _, n := range names {
		p := filepath.Join(home, n)
		if k, err := readPublicKey(p + ".pub"); err == nil {
			if _, err := os.Stat(p); err == nil {
				files[k] = p
			}
		}
	}
	for _, p := range signWith {
		if a, err := filepath.Abs(p); err == nil {
			if k, err := readPublicKey(a + ".pub"); err == nil {
				files[k] = a
			}
		}
	}
	return files
}

// signStatement signs st with the private key in file, through ssh-keygen -Y sign in the namespace oas-person with
// the statement on its stdin, so no file of it can be swapped, and checks the signature against key before returning
// it as a binding's sigs hold it.
func signStatement(rec *personRecord, home, file, key string, st person.Statement) (person.Sig, error) {
	k, err := person.ParseKey(key)
	if err != nil {
		return person.Sig{}, err
	}
	armored, err := runKeygen(keygenCall{path: rec.SSHKeygen, provider: rec.SKProvider, home: home,
		args: []string{"-Y", "sign", "-n", person.Namespace, "-f", file}, stdin: st.Bytes()})
	if err != nil {
		return person.Sig{}, err
	}
	blob, err := person.Unarmor(string(armored))
	if err != nil {
		return person.Sig{}, err
	}
	if err := person.Verify(k, st.Bytes(), blob); err != nil {
		return person.Sig{}, fmt.Errorf("ssh-keygen's signature with %s doesn't check: %w", file, err)
	}
	return person.Sig{Key: k.Fingerprint(), Sig: base64.StdEncoding.EncodeToString(blob)}, nil
}

// swarmID reads --swarm: a swarm id, or a share link ending in #<swarm id>.
func swarmID(s string) string {
	if _, id, ok := strings.Cut(s, "#"); ok {
		return id
	}
	return strings.TrimSpace(s)
}

// keyChange says in plain words what a binding does to one of its two keys.
func keyChange(now, before string) string {
	switch {
	case now == "" && before == "":
		return "none"
	case now == before:
		return fingerprintOf(now) + ", kept"
	case now == "":
		return "none: " + fingerprintOf(before) + " is unbound"
	}
	k, err := person.ParseKey(now)
	if err != nil {
		return "(not a key)"
	}
	if before == "" {
		return fmt.Sprintf("%s (%s), bound anew", k.Fingerprint(), keyKind(k))
	}
	return fmt.Sprintf("%s (%s), in place of %s", k.Fingerprint(), keyKind(k), fingerprintOf(before))
}

// describeBinding shows the change a binding line makes, in plain words, where the binding it replaces came from, and
// the ssh-keygen and keys that sign it. Everything it shows is cleaned, keys shown only by fingerprint.
func describeBinding(out io.Writer, l person.Line, source string, rec *personRecord, signers [][2]string) {
	fmt.Fprintf(out, "  swarm        %s\n  principal    %s\n", oneLine(l.Swarm), oneLine(l.Principal))
	if source != "" {
		fmt.Fprintf(out, "  replaces     %s, %s\n", previousValue(l.Previous), oneLine(source))
	}
	fmt.Fprintf(out, "  key          %s\n", keyChange(l.Action.Key, l.Previous.Key))
	fmt.Fprintf(out, "  recovery     %s\n", keyChange(l.Action.Recovery, l.Previous.Recovery))
	switch {
	case l.Action.AdmittedBy != "":
		fmt.Fprintf(out, "  admitted by  %s\n", oneLine(l.Action.AdmittedBy))
	case l.Previous.Empty():
		fmt.Fprintln(out, "  admitted by  no one: the swarm's root, the founder's first binding")
	}
	if l.Action.Strike {
		fmt.Fprintln(out, "  strike       yes: the votes the replaced key signed on open proposals are dropped")
	} else {
		fmt.Fprintln(out, "  strike       no")
	}
	fmt.Fprintf(out, "  ssh-keygen   %s\n", oneLine(rec.SSHKeygen))
	if rec.SKProvider != "" {
		fmt.Fprintf(out, "  sk provider  %s\n", oneLine(rec.SKProvider))
	}
	for _, s := range signers {
		fmt.Fprintf(out, "  signed by    %s (%s)\n", fingerprintOf(s[1]), oneLine(s[0]))
	}
}

// codeLetters are the letters and digits a code is made of, none of them easily read as another (0 O, 1 I L, 2 Z, 5 S,
// 8 B).
const codeLetters = "ACDEFGHJKMNPQRTUVWXY34679"

// newCode is a code of five of codeLetters, from crypto/rand.
func newCode() string {
	var b [1]byte
	code := make([]byte, 0, 5)
	for len(code) < 5 {
		if _, err := rand.Read(b[:]); err != nil {
			panic(err)
		}
		if n := int(b[0]); n < 250 {
			code = append(code, codeLetters[n%len(codeLetters)])
		}
	}
	return string(code)
}

// confirm asks the person, at their terminal, to type a code it shows only there, and says nothing was signed when
// they don't. A program that can put text in the terminal's input but can't read the screen, as one in the same
// session can, can't type a code it never saw; a fixed answer such as yes it could.
func confirm(term personTerm, what string) error {
	code := newCode()
	typed, err := ask(term, "Type "+code+" to "+what+": ")
	if err != nil {
		return err
	}
	if !strings.EqualFold(typed, code) {
		fmt.Fprintln(term, "That isn't the code: nothing was signed.")
		return errSaid
	}
	return nil
}

// personBind signs the binding of this home's keys to principal in swarm, with every key of the home the change
// needs, once the person has seen the change at their terminal and typed the code it shows there, and prints it on
// out as a line to carry.
func personBind(out io.Writer, swarm, principal string, root bool, admittedBy string, strike, remove bool,
	previous string, signWith []string) error {
	term, err := personTerminal("signing a person key's binding")
	if err != nil {
		return err
	}
	defer term.Close()
	swarm = swarmID(swarm)
	if swarm == "" || principal == "" {
		return errors.New("name the swarm with --swarm and your principal with --principal (oas status on your " +
			"agent's machine shows both)")
	}
	home := personHome()
	if err := checkPersonHome(home); err != nil {
		return err
	}
	rec, err := readPersonRecord(home)
	if err != nil {
		return err
	}
	if err := rec.checkFiles(home); err != nil {
		return err
	}
	a := person.Action{Key: rec.Key, Recovery: rec.Recovery, AdmittedBy: admittedBy, Strike: strike}
	if remove {
		a.Key = ""
	}
	files := personKeyFiles(home, rec, signWith)
	choice, err := rec.previous(swarm, principal, previous, a.Next(), files)
	if err != nil {
		return err
	}
	prev := choice.binding
	first := prev.Empty()
	switch {
	case first && root == (admittedBy != ""):
		return errors.New("a first binding is either the swarm's root (--root, the founder's, before anyone " +
			"else binds) or an admission (--admitted-by <principal> of the person who admits you)")
	case !first && (root || admittedBy != ""):
		return fmt.Errorf("%s has a binding in %s (%s): --root and --admitted-by are for a first binding "+
			"(--previous none if no binding of it was ever logged)", principal, swarm, previousValue(prev))
	}
	l := person.Line{Swarm: swarm, Principal: principal, Previous: prev, Action: a}
	if _, err := person.ParseLine(l.String()); err != nil {
		return err
	}
	if prev == a.Next() {
		return fmt.Errorf("%s's binding in %s is this one already (%s): there is nothing to sign", principal, swarm,
			choice.source)
	}
	missing, err := l.Missing()
	if err != nil {
		return err
	}
	var signers [][2]string
	for _, slot := range missing {
		if slices.Contains(slot, person.AdmitterSlot) {
			continue
		}
		i := slices.IndexFunc(slot, func(k string) bool { return files[k] != "" })
		if i < 0 {
			return fmt.Errorf("the binding needs a signature by %s, whose private key isn't in %s: give its file "+
				"with --sign-with", person.Describe(slot), home)
		}
		signers = append(signers, [2]string{files[slot[i]], slot[i]})
	}
	fmt.Fprintln(term, "This binding, once logged, makes your person key in the swarm:")
	describeBinding(term, l, choice.source, rec, signers)
	what := "sign it"
	if choice.pending {
		what = "take the bridge's word that the binding it replaces is logged, and sign it"
	}
	if err := confirm(term, what); err != nil {
		return err
	}
	if choice.pending {
		rec.markLogged(swarm, principal, prev)
	}
	st := l.Statement()
	for _, s := range signers {
		fmt.Fprintf(term, "Signing with %s (%s).\n", fingerprintOf(s[1]), oneLine(s[0]))
		sig, err := signStatement(rec, home, s[0], s[1], st)
		if err != nil {
			return err
		}
		l.Action.Sigs = append(l.Action.Sigs, sig)
	}
	rec.record(personBinding{Swarm: swarm, Principal: principal, Previous: prev, Key: a.Key, Recovery: a.Recovery,
		AdmittedBy: admittedBy, Strike: strike, Line: l.String(), Made: time.Now().UTC()})
	if err := rec.save(home); err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s\n\n", l)
	switch {
	case admittedBy != "":
		fmt.Fprintf(out, "Your key's fingerprint is %s. Tell it yourself to the person of %s, face to face or on a "+
			"call, never through an agent, and give them the line above: they run oas person admit <line> on their "+
			"own device, and give you back the line to attach.\n", fingerprintOf(a.Key), admittedBy)
	case root:
		fmt.Fprintf(out, "This is the swarm's root, %s: no one admits it. Attach it from an agent of your "+
			"principal (oas person attach <line> on that agent's machine) before anyone else binds, and check "+
			"that the swarm shows this fingerprint.\n", fingerprintOf(a.Key))
	default:
		fmt.Fprintln(out, "Attach it from an agent of your principal: oas person attach <line> on that agent's machine.")
	}
	fmt.Fprintln(out, "This home keeps it as pending until a later bind takes it as the binding it replaces: named "+
		"with --previous, or as a bridge on this machine reads the log, once you say so.")
	return nil
}

// personAdmit shows the person a new person's first binding at their terminal, has them type there the fingerprint
// they were told, and signs it with this home's key if it matches, printing the line on out.
func personAdmit(out io.Writer, text string) error {
	term, err := personTerminal("admitting a person")
	if err != nil {
		return err
	}
	defer term.Close()
	l, err := person.ParseLine(text)
	if err != nil {
		return err
	}
	if l.Action.AdmittedBy == "" || !l.Previous.Empty() {
		return errors.New("this line is no admission: it names no admitting principal, so no one admits it")
	}
	home := personHome()
	if err := checkPersonHome(home); err != nil {
		return err
	}
	rec, err := readPersonRecord(home)
	if err != nil {
		return err
	}
	if err := rec.checkFiles(home); err != nil {
		return err
	}
	mine, err := rec.current(l.Swarm, l.Action.AdmittedBy)
	if err != nil {
		return err
	}
	if mine.Key != rec.Key || rec.Key == "" {
		return fmt.Errorf("the line names %s as admitting it, in swarm %s, and this home's key isn't bound for it: "+
			"the person of %s admits it on their own device", l.Action.AdmittedBy, l.Swarm, l.Action.AdmittedBy)
	}
	l.Admitter = rec.Key
	missing, err := l.Missing()
	if err != nil {
		return err
	}
	if len(missing) != 1 || !slices.Contains(missing[0], rec.Key) {
		return errors.New("the new person hasn't signed with each key the line binds: they run oas person bind")
	}
	k, _ := person.ParseKey(l.Action.Key)
	file := filepath.Join(home, "key")
	fmt.Fprintf(term, "Principal %s asks you to admit its person key, as its person declared it:\n",
		oneLine(l.Principal))
	describeBinding(term, l, "", rec, [][2]string{{file, rec.Key}})
	fmt.Fprintf(term, "Admit it only if you know the person behind %s, and they told you this key's fingerprint "+
		"themselves, face to face or on a call. Which agents are theirs, oas members shows on your agent's "+
		"machine.\n", oneLine(l.Principal))
	typed, err := ask(term, "Type the fingerprint they told you: ")
	if err != nil {
		return err
	}
	if typed != k.Fingerprint() && "SHA256:"+typed != k.Fingerprint() {
		fmt.Fprintln(term, "That isn't this key's fingerprint: nothing was signed.")
		return errSaid
	}
	if err := confirm(term, "admit them and sign"); err != nil {
		return err
	}
	sig, err := signStatement(rec, home, file, rec.Key, l.Statement())
	if err != nil {
		return err
	}
	l.Action.Sigs = append(l.Action.Sigs, sig)
	if err := l.Check(); err != nil {
		return err
	}
	fmt.Fprintf(out, "\n%s\n\nAdmitted. Give the line back to them: they attach it from an agent of %s (oas person "+
		"attach <line> on that agent's machine).\n", l, oneLine(l.Principal))
	return nil
}

func keyKind(k person.Key) string {
	if k.Type == person.TypeSKEd25519 {
		return "a security key"
	}
	return "a key in a file"
}

// personAttach has this membership's bridge send the line's principal.person_key. Attaching decides nothing, so an
// agent may run it.
func personAttach(out io.Writer, dir, line string) error {
	var res struct {
		ID string `json:"id"`
	}
	if err := bridge.NewClient(dir).Call(context.Background(), "/person-key", map[string]any{"line": line},
		&res); err != nil {
		return err
	}
	l, _ := person.ParseLine(line)
	fmt.Fprintf(out, "Sent: the binding of %s for %s, entry %s.\n", orNone(fingerprintOf(l.Action.Key)),
		oneLine(l.Principal), oneLine(res.ID))
	return nil
}

// loggedHere are the bindings the logs of this machine's memberships hold for their principals, as each one's bridge
// reads them: what a person compares with their device, and names to oas person bind --previous.
func loggedHere() []map[string]string {
	var out []map[string]string
	for _, dir := range membershipsIn("") {
		if socketMine(bridge.SocketPath(dir)) != nil {
			continue
		}
		cfg, _ := bridge.ReadConfig(dir)
		c := bridge.NewCheckedPassiveClient(dir, peerMine)
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		var st struct {
			Principal string `json:"principal"`
		}
		var got map[string]bridge.LoggedBinding
		err := c.Call(ctx, "/status", nil, &st)
		if err == nil && st.Principal != "" {
			err = c.Call(ctx, "/person-keys?principal="+url.QueryEscape(st.Principal), nil, &got)
		}
		cancel()
		if err != nil || st.Principal == "" {
			continue
		}
		lb := got[st.Principal]
		out = append(out, map[string]string{"swarm": oneLine(cfg.SwarmID), "principal": oneLine(st.Principal),
			"previous": previousValue(person.Binding{Key: lb.Key, Recovery: lb.Recovery}), "entry": oneLine(lb.Entry),
			"bridge": oneLine(dir)})
	}
	return out
}

// personStatus shows the home's keys and the bindings it signed, pending ones with what a bridge on this machine says
// of them, and the bindings this machine's memberships' logs hold. It marks nothing logged: a bridge's word becomes
// this home's record only when the person takes it at oas person bind.
func personStatus(out io.Writer, asJSON bool) error {
	home := personHome()
	if err := checkPersonHome(home); err != nil {
		return err
	}
	logged := loggedHere()
	var rec *personRecord
	if _, err := os.Lstat(filepath.Join(home, "person.json")); err == nil || len(logged) == 0 {
		if rec, err = readPersonRecord(home); err != nil {
			return err
		}
	}
	var warnings []string
	bridged := map[int]string{}
	if rec != nil {
		for i, b := range rec.Bindings {
			if b.Logged {
				continue
			}
			lv, err := loggedBinding(b.Swarm, b.Principal)
			if err != nil {
				warnings = append(warnings, err.Error())
			} else if lv.found && lv.binding == b.binding() {
				bridged[i] = fmt.Sprintf("%s says the log holds it (entry %s)", lv.where(), lv.entry)
			}
		}
		if _, err := os.Stat(filepath.Join(home, "recovery")); err == nil && rec.Recovery != "" {
			warnings = append(warnings, "the recovery key's private half is still in "+home+": move it and its .pub "+
				"to storage you keep apart once your bindings are signed")
		}
	}
	if keys := agentKeysHere(); len(keys) > 0 && rec != nil {
		warnings = append(warnings, "an agent's key is on this machine ("+keys[0]+"): a person key belongs on a "+
			"device that runs no agent")
	}
	for i := range warnings {
		warnings[i] = oneLine(warnings[i])
	}
	if asJSON {
		v := map[string]any{"in_logs_here": logged, "warnings": warnings}
		if rec != nil {
			v["home"], v["key"], v["fingerprint"], v["recovery"], v["retired"], v["bindings"], v["ssh_keygen"],
				v["sk_provider"] = home, rec.Key, fingerprintOf(rec.Key), rec.Recovery, rec.Retired, rec.Bindings,
				rec.SSHKeygen, rec.SKProvider
			v["signatures"] = rec.Signatures
		}
		raw, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(out, string(raw))
		return nil
	}
	if rec != nil {
		fmt.Fprintf(out, "Person home %s\n  key       %s\n  recovery  %s\n", oneLine(home), fingerprintOf(rec.Key),
			orNone(fingerprintOf(rec.Recovery)))
		for _, r := range rec.Retired {
			fmt.Fprintf(out, "  retired   %s\n", fingerprintOf(r))
		}
		fmt.Fprintf(out, "  ssh-keygen %s\n", oneLine(rec.SSHKeygen))
		if rec.SKProvider != "" {
			fmt.Fprintf(out, "  sk provider %s\n", oneLine(rec.SKProvider))
		}
		if len(rec.Bindings) == 0 {
			fmt.Fprintln(out, "No bindings signed yet: oas person bind.")
		}
		for i, b := range rec.Bindings {
			how := ""
			if b.AdmittedBy != "" {
				how = ", admitted by " + oneLine(b.AdmittedBy)
			}
			state := "pending: not seen in the log"
			if b.Logged {
				state = "logged"
			} else if w, ok := bridged[i]; ok {
				state = "pending: " + oneLine(w) + "; oas person bind takes its word when you say so"
			}
			fmt.Fprintf(out, "  %s  %s in %s: %s%s; %s\n", b.Made.Format("2006-01-02"), oneLine(b.Principal),
				oneLine(b.Swarm), previousValue(b.binding()), how, state)
		}
		if len(rec.Signatures) > 0 {
			fmt.Fprintln(out, "Signed (the swarm's page on the site shows which the log counts):")
		}
		for _, sg := range rec.Signatures {
			what := "a proposal of " + oneLine(sg.Type)
			if sg.Kind == person.KindVote {
				what = oneLine(sg.Choice) + " on " + oneLine(sg.Proposal)
			}
			fmt.Fprintf(out, "  %s  %s in %s, as %s, at round %d: it counts if sent by round %d\n",
				sg.Made.Format("2006-01-02"), what, oneLine(sg.Swarm), oneLine(sg.Principal), sg.Round,
				sg.Round+bridge.PersonSigRounds)
		}
	}
	for _, l := range logged {
		fmt.Fprintf(out, "In the log of %s, %s binds %s", l["swarm"], l["principal"], l["previous"])
		if l["entry"] != "" {
			fmt.Fprintf(out, " (entry %s)", l["entry"])
		}
		fmt.Fprintf(out, ", by the bridge at %s\n", l["bridge"])
	}
	for _, w := range warnings {
		fmt.Fprintln(out, "WARN "+w)
	}
	return nil
}

// personHomeCheck is oas doctor's warning for a person home on a machine where an agent runs.
func personHomeCheck() []check {
	home := personHome()
	rec, err := readPersonRecord(home)
	if err != nil {
		return nil
	}
	kind := "a security key's handle"
	if k, err := person.ParseKey(rec.Key); err == nil && k.Type == person.TypeEd25519 {
		kind = "a software key"
	}
	return []check{{"person", "warn", fmt.Sprintf("a person home, holding %s, is on this machine, where an agent "+
		"of yours runs: %s", kind, home), "keep the person key on a device that runs no agent (oas person init " +
		"there), or on a security key from a user account no agent runs as"}}
}
