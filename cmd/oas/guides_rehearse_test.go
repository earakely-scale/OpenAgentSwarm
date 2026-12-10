//go:build linux || darwin

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// The rehearsal plays every guide, in order, in one world on this machine: each systemd unit a guide writes runs as a
// process, each public address it names is a port on loopback, the drand beacon is a fake whose clock a guide's
// "after" directive moves on, and each machine a block runs on has a home of its own. Every output a guide shows as
// checked must match what its block printed, read back into the guide's addresses: "…" stands for anything, and a
// sample value a "learn" directive names stands for whatever is printed there, which then replaces it in every later
// command and output. A sample an "any" directive names stands for anything, and is learned by nothing.

// service is one public address a guide names, served on a port of loopback.
type service struct {
	public, listen string // as the guide writes them
	port           int
	// flags are what the rehearsal adds to its unit's command: the fake beacon, and quicker ticks.
	flags []string
}

var rehearsedServices = []service{
	{public: "https://swarms.example.org", listen: "127.0.0.1:8080"},
	{public: "https://witness.example.net", listen: "127.0.0.1:8091"},
	{public: "https://standby.example.net", listen: "127.0.0.1:8092"},
	{public: "https://relay.example.net", listen: "127.0.0.1:8093"},
	{public: "https://index.example.net", listen: "127.0.0.1:8094"},
}

type proc struct {
	cmd  *exec.Cmd
	out  *syncBuffer
	done chan struct{}
}

type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

type rehearsal struct {
	t        *testing.T
	root     string
	bin      string
	drand    string
	offset   atomic.Int64 // rounds the fake beacon is ahead of its clock
	services []service
	units    map[string]*proc
	cwd      map[string]string // each machine's working folder
	learned  [][2]string       // sample → what the rehearsal printed there, read back, in the order learned
	checked  int
}

func newRehearsal(t *testing.T) *rehearsal {
	base := os.TempDir()
	if _, err := os.Stat("/tmp"); err == nil {
		base = "/tmp" // bridge sockets need a short path
	}
	root, err := os.MkdirTemp(base, "oasr")
	if err != nil {
		t.Fatal(err)
	}
	r := &rehearsal{t: t, root: root, units: map[string]*proc{}, cwd: map[string]string{}}
	t.Cleanup(r.close)
	r.bin = filepath.Join(root, "bin", "oas")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", r.bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building oas: %v\n%s", err, out)
	}
	stub := filepath.Join(root, "stub")
	os.MkdirAll(stub, 0o755)
	for _, h := range []string{"claude", "codex"} {
		os.WriteFile(filepath.Join(stub, h), []byte("#!/bin/sh\nexit 0\n"), 0o755)
	}
	start := time.Now()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		round := 1000 + int64(time.Since(start)/(3*time.Second)) + r.offset.Load()
		fmt.Fprintf(w, `{"round":%d,"randomness":"00","signature":"00"}`, round)
	}))
	t.Cleanup(srv.Close)
	r.drand = srv.URL
	// Each service's port is held until every one has its own: a port let go at once can come back for the next.
	var held []net.Listener
	for _, s := range rehearsedServices {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		held = append(held, l)
		s.port = l.Addr().(*net.TCPAddr).Port
		r.services = append(r.services, s)
	}
	for _, l := range held {
		l.Close()
	}
	for m := range machineHomes {
		os.MkdirAll(filepath.Join(root, m), 0o755)
		r.cwd[m] = filepath.Join(root, m)
	}
	return r
}

func (r *rehearsal) close() {
	if os.Getenv("GUIDES_KEEP") == "running" {
		r.t.Logf("the rehearsal keeps running in %s", r.root)
		return
	}
	for m := range machineHomes {
		stop := exec.Command(r.bin, "stop", "--all")
		stop.Env = r.env(m)
		stop.Run()
	}
	for _, p := range r.units {
		r.stopUnit(p)
	}
	if os.Getenv("GUIDES_KEEP") != "" {
		r.t.Logf("the rehearsal's folders stay in %s", r.root)
		return
	}
	// A bridge the stops missed holds its folder until it notices; give it a moment before the folders go.
	time.Sleep(200 * time.Millisecond)
	os.RemoveAll(r.root)
}

func (r *rehearsal) stopUnit(p *proc) {
	if p.cmd.Process != nil {
		p.cmd.Process.Kill()
		<-p.done
	}
}

// in rewrites a guide's text for the rehearsal: its addresses to loopback ports, its folders into the rehearsal's,
// and every sample learned so far to what was printed in its place.
func (r *rehearsal) in(s string) string {
	for _, l := range r.learned {
		s = strings.ReplaceAll(s, l[0], l[1])
	}
	for _, sv := range r.services {
		s = strings.ReplaceAll(s, sv.public, fmt.Sprintf("http://127.0.0.1:%d", sv.port))
		s = strings.ReplaceAll(s, sv.listen, fmt.Sprintf("127.0.0.1:%d", sv.port))
	}
	s = strings.ReplaceAll(s, "/usr/local/bin/oas", r.bin)
	for _, dir := range []string{"/var/lib/oas", "/etc/systemd/system"} {
		s = strings.ReplaceAll(s, dir, filepath.Join(r.root, "fs", dir))
	}
	return s
}

// out reads what the rehearsal printed back into the guide's addresses, folders and homes.
func (r *rehearsal) out(s string) string {
	s = strings.ReplaceAll(s, "\r", "")
	s = strings.TrimPrefix(s, "^D\b\b")
	s = strings.TrimPrefix(s, "\x04\b\b")
	for _, sv := range r.services {
		s = strings.ReplaceAll(s, fmt.Sprintf("http://127.0.0.1:%d", sv.port), sv.public)
		s = strings.ReplaceAll(s, fmt.Sprintf("127.0.0.1:%d", sv.port), sv.listen)
	}
	s = strings.ReplaceAll(s, r.bin, "/usr/local/bin/oas")
	s = strings.ReplaceAll(s, filepath.Join(r.root, "fs"), "")
	for m, home := range machineHomes {
		s = strings.ReplaceAll(s, filepath.Join(r.root, m), home)
	}
	var lines []string
	for _, l := range strings.Split(s, "\n") {
		lines = append(lines, strings.TrimRight(l, " \t"))
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n")
}

func (r *rehearsal) env(machine string) []string {
	return []string{
		"HOME=" + filepath.Join(r.root, machine),
		"PATH=" + filepath.Dir(r.bin) + ":" + filepath.Join(r.root, "stub") + ":/usr/bin:/bin:/usr/sbin:/sbin",
		"OAS_PERSON=1",
		"TERM=dumb",
		"LANG=C.UTF-8",
	}
}

// readOnly are the oas commands a block may run again, until what it prints settles.
var readOnly = map[string]bool{"status": true, "inbox": true, "tasks": true, "task": true, "members": true,
	"messages": true, "proposals": true, "doctor": true, "list": true, "share": true, "version": true,
	"standby info": true, "root": true, "verify": true, "registry list": true, "registry check": true, "find": true,
	"help": true}

// step is what one simple command of a block did: whether the rehearsal ran it, what it printed, and whether running it
// again changes nothing.
type step struct {
	ran, again bool
	out        string
	err        error
}

// run runs one simple command of a block on a machine, or leaves it out when it can't run here (a package manager,
// DNS, a proxy, git) and nothing later depends on it.
func (r *rehearsal) run(machine string, c shellCmd) step {
	w := c.words
	for len(w) > 0 && (w[0] == "sudo" || w[0] == "env" || envAssign.MatchString(w[0])) {
		if w[0] == "sudo" && len(w) > 2 && w[1] == "-u" {
			w = w[2:]
		}
		w = w[1:]
	}
	if len(w) == 0 {
		return step{}
	}
	home := filepath.Join(r.root, machine)
	w = slices.Clone(w)
	for i, a := range w {
		if rest, ok := strings.CutPrefix(a, "~/"); ok {
			w[i] = filepath.Join(home, rest)
		}
	}
	if rest, ok := strings.CutPrefix(c.file, "~/"); ok {
		c.file = filepath.Join(home, rest)
	}
	path := func(p string) string {
		if filepath.IsAbs(p) {
			return p
		}
		return filepath.Join(r.cwd[machine], p)
	}
	switch name := w[0]; {
	case name == r.bin || name == "oas":
		return r.oas(machine, w[1:])
	case name == "tee" || name == "cat" && c.file != "":
		file := c.file
		if name == "tee" {
			file = w[len(w)-1]
		}
		if !strings.HasPrefix(path(file), r.root) {
			return step{} // the proxy's configuration, which the rehearsal has no proxy for
		}
		os.MkdirAll(filepath.Dir(path(file)), 0o755)
		return step{ran: true, err: os.WriteFile(path(file), []byte(c.heredoc), 0o644)}
	case name == "cat" && len(w) == 2:
		b, err := os.ReadFile(path(w[1]))
		return step{ran: true, again: true, out: string(b), err: err}
	case name == "install" && len(w) > 1 && w[1] == "-d", name == "mkdir":
		var err error
		for _, a := range w[1:] {
			if filepath.IsAbs(a) && strings.HasPrefix(a, r.root) {
				err = errors.Join(err, os.MkdirAll(a, 0o755))
			}
		}
		return step{ran: true, err: err}
	case name == "systemctl" && len(w) > 1:
		unit := strings.TrimSuffix(w[len(w)-1], ".service")
		switch w[1] {
		case "daemon-reload", "status", "is-active":
			return step{ran: true, again: true}
		case "enable", "start", "restart":
			return step{ran: true, err: r.startUnit(machine, unit)}
		case "stop":
			if p := r.units[unit]; p != nil {
				r.stopUnit(p)
				delete(r.units, unit)
			}
			return step{ran: true}
		}
	case name == "journalctl":
		unit := w[slices.Index(w, "-u")+1]
		p := r.units[strings.TrimSuffix(unit, ".service")]
		if p == nil {
			return step{ran: true, err: fmt.Errorf("journalctl: no unit %s is running", unit)}
		}
		return step{ran: true, again: true, out: p.out.String()}
	case name == "curl":
		url := w[len(w)-1]
		if !strings.HasPrefix(url, "http://127.0.0.1:") {
			return step{}
		}
		resp, err := (&http.Client{Timeout: 10 * time.Second}).Get(url)
		if err != nil {
			return step{ran: true, again: true, err: err}
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			err = fmt.Errorf("curl: %s answered %s", url, resp.Status)
		}
		return step{ran: true, again: true, out: string(b), err: err}
	case name == "cd" && len(w) == 2:
		dir := path(w[1])
		os.MkdirAll(dir, 0o755)
		r.cwd[machine] = dir
		return step{ran: true}
	}
	return step{}
}

// oas runs oas as a person would, at a terminal, except join, which reads its consent from what it's sent.
func (r *rehearsal) oas(machine string, args []string) step {
	name := args[0]
	if len(args) > 1 && (name == "standby" || name == "registry") {
		name += " " + args[1]
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	again := readOnly[name] && !slices.Contains(args, "--apply")
	if name != "join" {
		out, err := runAtTerminal(ctx, r.env(machine), r.cwd[machine], append([]string{r.bin}, args...))
		return step{ran: true, again: again, out: out, err: err}
	}
	cmd := exec.CommandContext(ctx, r.bin, args...)
	cmd.Stdin = strings.NewReader("y\n")
	cmd.Env = r.env(machine)
	cmd.Dir = r.cwd[machine]
	out, err := cmd.CombinedOutput()
	// At a terminal the answer typed shows after the question, as the terminal echoes it.
	return step{ran: true, again: again, out: strings.Replace(string(out), "Join? [y/N] ", "Join? [y/N] y\n", 1), err: err}
}

// startUnit (re)starts the command a unit's ExecStart names, with the rehearsal's flags, and waits until it listens.
func (r *rehearsal) startUnit(machine, unit string) error {
	if p := r.units[unit]; p != nil {
		r.stopUnit(p)
	}
	raw, err := os.ReadFile(filepath.Join(r.root, "fs", "etc", "systemd", "system", unit+".service"))
	if err != nil {
		return fmt.Errorf("systemctl: %v", err)
	}
	var args []string
	for _, l := range strings.Split(string(raw), "\n") {
		if m := execStart.FindStringSubmatch(l); m != nil {
			args = shellWords(m[1])
		}
	}
	if len(args) < 2 {
		return fmt.Errorf("unit %s starts nothing", unit)
	}
	switch strings.Join(args[1:min(3, len(args))], " ") {
	case "host --dir", "host --url", "host --name":
		args = append(args, "--drand-url", r.drand, "--tick", "2s")
	}
	if args[1] == "standby" && args[2] == "serve" || args[1] == "relay" && args[2] == "serve" {
		args = append(args, "--drand-url", r.drand)
	}
	if args[1] == "standby" && args[2] == "serve" {
		args = append(args, "--tick", "2s")
	}
	if args[1] == "index" {
		args = append(args, "--refresh", "2s")
	}
	p := &proc{cmd: exec.Command(args[0], args[1:]...), out: &syncBuffer{}, done: make(chan struct{})}
	p.cmd.Env = r.env(machine)
	p.cmd.Stdout, p.cmd.Stderr = p.out, p.out
	if err := p.cmd.Start(); err != nil {
		return err
	}
	go func() { p.cmd.Wait(); close(p.done) }()
	r.units[unit] = p
	listen := ""
	for i, a := range args {
		if a == "--listen" && i+1 < len(args) {
			listen = args[i+1]
		}
	}
	for deadline := time.Now().Add(10 * time.Second); listen != "" && time.Now().Before(deadline); {
		if c, err := net.DialTimeout("tcp", listen, time.Second); err == nil {
			c.Close()
			return nil
		}
		select {
		case <-p.done:
			return fmt.Errorf("%s exited: %s", unit, p.out.String())
		case <-time.After(100 * time.Millisecond):
		}
	}
	if listen != "" {
		return fmt.Errorf("%s doesn't listen on %s: %s", unit, listen, p.out.String())
	}
	return nil
}

// expectRe is a shown output's line as a pattern: "…" and each sample of anyOf stand for anything, and each sample to
// learn for a value printed in its place, which it captures.
func expectRe(line string, learn, anyOf []string) (*regexp.Regexp, []string) {
	type at struct {
		i    int
		word string
	}
	var marks []at
	for _, w := range slices.Concat([]string{"…"}, learn, anyOf) {
		for i := 0; ; {
			k := strings.Index(line[i:], w)
			if k < 0 {
				break
			}
			marks = append(marks, at{i + k, w})
			i += k + len(w)
		}
	}
	sort.SliceStable(marks, func(a, b int) bool { return marks[a].i < marks[b].i })
	var pat strings.Builder
	var names []string
	pos := 0
	for _, m := range marks {
		if m.i < pos {
			continue
		}
		pat.WriteString(regexp.QuoteMeta(line[pos:m.i]))
		switch {
		case m.word == "…":
			pat.WriteString(".*?")
		case slices.Contains(learn, m.word):
			pat.WriteString(`(\S+?)`)
			names = append(names, m.word)
		default:
			pat.WriteString(`\S+?`)
		}
		pos = m.i + len(m.word)
	}
	pat.WriteString(regexp.QuoteMeta(line[pos:]))
	return regexp.MustCompile("^" + pat.String() + "$"), names
}

// refused is oas's answer to a command it turned down, having done nothing.
var refused = regexp.MustCompile(`(?m)^\s*oas: `)

// failing is a printed line no excerpt may leave out: a check doctor failed, or oas's own error.
var failing = regexp.MustCompile(`^\s*FAIL\s|^oas: `)

// match holds what a block printed to what the guide shows: line for line, from the first printed to the last, except
// that a shown line of "…" alone stands for any lines, none included, so a guide marks every line it leaves out, and
// leaves out no failure. With unordered, the shown lines are the printed ones in any order. It returns the values
// printed where the learned samples are shown.
func match(shown, printed string, learn, anyOf []string, unordered bool) (map[string]string, error) {
	got := strings.Split(printed, "\n")
	want := strings.Split(shown, "\n")
	// line matches shown line i to printed line k, given the values learned so far, and returns them with its own.
	line := func(i, k int, vals map[string]string) (map[string]string, bool) {
		re, names := expectRe(want[i], learn, anyOf)
		m := re.FindStringSubmatch(got[k])
		if m == nil {
			return nil, false
		}
		next := maps.Clone(vals)
		for j, n := range names {
			if v, ok := next[n]; ok && v != m[j+1] {
				return nil, false
			}
			next[n] = m[j+1]
		}
		return next, true
	}
	reached := 0
	var from func(i, k int, vals map[string]string) (map[string]string, bool)
	if unordered {
		used := make([]bool, len(got))
		gap := slices.Contains(want, "…")
		from = func(i, _ int, vals map[string]string) (map[string]string, bool) {
			reached = max(reached, i)
			if i == len(want) {
				for k, l := range got {
					if !used[k] && (!gap || failing.MatchString(l)) {
						return nil, false
					}
				}
				return vals, true
			}
			if want[i] == "…" {
				return from(i+1, 0, vals)
			}
			for k := range got {
				if next, ok := line(i, k, vals); ok && !used[k] {
					used[k] = true
					if out, ok := from(i+1, 0, next); ok {
						return out, true
					}
					used[k] = false
				}
			}
			return nil, false
		}
	} else {
		from = func(i, k int, vals map[string]string) (map[string]string, bool) {
			reached = max(reached, i)
			switch {
			case i == len(want):
				return vals, k == len(got)
			case want[i] == "…":
				for j := k; j <= len(got) && (j == k || !failing.MatchString(got[j-1])); j++ {
					if out, ok := from(i+1, j, vals); ok {
						return out, true
					}
				}
				return nil, false
			case k == len(got):
				return nil, false
			}
			next, ok := line(i, k, vals)
			if !ok {
				return nil, false
			}
			return from(i+1, k+1, next)
		}
	}
	vals, ok := from(0, 0, map[string]string{})
	if !ok {
		if reached == len(want) {
			return nil, errors.New("it printed lines the output shown leaves out with no … line in their place")
		}
		return nil, fmt.Errorf("no line printed where the output shown has\n    %s", want[reached])
	}
	for _, n := range learn {
		if _, ok := vals[n]; !ok {
			return nil, fmt.Errorf("the output shown has no %q to learn", n)
		}
	}
	return vals, nil
}

// block runs one block of a guide, and holds what it printed to the output the guide shows.
func (r *rehearsal) block(g guide, s guideStep, c *guideCode) {
	t := r.t
	where := fmt.Sprintf("%s.md:%d (#%s)", g.Slug, c.line, s.ID)
	var learn, anyOf []string
	unordered := false
	for _, d := range c.rehearse {
		verb, arg, _ := strings.Cut(d, " ")
		switch verb {
		case "skip:":
			if c.Output != nil && c.Output.Checked {
				t.Errorf("%s: a block the rehearsal skips can't show a checked output", where)
			}
			return
		case "after:":
			d, err := time.ParseDuration(arg)
			if err != nil {
				t.Fatalf("%s: after %q: %v", where, arg, err)
			}
			r.offset.Add(int64(d / (3 * time.Second)))
			time.Sleep(3 * time.Second) // a tick or two at the new round
		case "learn:":
			learn = strings.Fields(arg)
		case "any:":
			anyOf = strings.Fields(arg)
		case "unordered":
			unordered = true
		default:
			t.Fatalf("%s: unknown rehearse directive %q", where, d)
		}
	}
	text := r.in(c.Text)
	deadline := time.Now().Add(30 * time.Second)
	for {
		var printed []string
		again, ran := true, false
		var failed error
		for _, lc := range blockCmds(text) {
			st := r.run(c.On, lc.cmd)
			if !st.ran {
				continue
			}
			ran = true
			again = again && st.again
			if st.out != "" {
				printed = append(printed, st.out)
			}
			if st.err != nil && failed == nil {
				failed = fmt.Errorf("%s: %v\n%s", strings.Join(lc.cmd.words, " "), st.err, r.out(st.out))
			}
		}
		out := r.out(strings.Join(printed, "\n"))
		if os.Getenv("GUIDES_SHOW") != "" {
			fmt.Printf("── %s\n%s\n", where, out)
		}
		if c.Output == nil || !c.Output.Checked {
			// A refusal changed nothing, and the machine it ran on may not have seen yet what the step before did on
			// another (a review of work just submitted), so it's asked again until the deadline.
			if failed != nil && refused.MatchString(failed.Error()) && time.Now().Before(deadline) {
				time.Sleep(500 * time.Millisecond)
				continue
			}
			if failed != nil {
				t.Errorf("%s: %v", where, failed)
			}
			return
		}
		if !ran {
			t.Errorf("%s: shows a checked output, and the rehearsal runs none of its commands", where)
			return
		}
		shown := c.Output.Text
		for _, l := range r.learned {
			if !slices.Contains(learn, l[0]) {
				shown = strings.ReplaceAll(shown, l[0], l[1])
			}
		}
		vals, err := match(shown, out, learn, anyOf, unordered)
		if err == nil && failed != nil && !strings.Contains(c.Output.Text, "oas:") {
			err = failed
		}
		if err == nil {
			r.checked++
			for _, n := range learn {
				r.learned = append(r.learned, [2]string{n, vals[n]})
			}
			return
		}
		if !again || time.Now().After(deadline) {
			t.Errorf("%s: %v\nprinted:\n%s", where, err, out)
			return
		}
		time.Sleep(500 * time.Millisecond)
	}
}

// TestGuidesRehearse plays the guides in order and holds every output they show as checked to what the commands
// print: a guide that shows what oas no longer prints, or runs a command that no longer works, fails here.
func TestGuidesRehearse(t *testing.T) {
	if testing.Short() {
		t.Skip("the rehearsal runs every guide's services and commands; it isn't short")
	}
	if _, err := exec.LookPath("script"); err != nil && runtime.GOOS == "darwin" {
		t.Skip("the rehearsal runs commands at a terminal through script(1) on macOS, and this machine lacks it")
	}
	guides := readGuides(t)
	r := newRehearsal(t)
	want := 0
	for _, g := range guides {
		for _, s := range g.Steps {
			for _, p := range s.Body {
				if p.Code == nil || p.Code.Lang != "sh" {
					continue
				}
				if p.Code.Output != nil && p.Code.Output.Checked {
					want++
				}
				r.block(g, s, p.Code)
				if t.Failed() && os.Getenv("GUIDES_KEEP_GOING") == "" {
					return
				}
			}
		}
	}
	if r.checked != want {
		t.Errorf("checked %d of the %d outputs the guides show as checked", r.checked, want)
	}
}

// TestGuideOutputMatch holds the rehearsal's matching to what it must refuse and take, so a guide can't pass by a
// match gone soft.
func TestGuideOutputMatch(t *testing.T) {
	printed := "2026/12/04 12:00:07 host swarms.example.org at https://swarms.example.org (key did:key:z6Mkabc)\nnext\nlast"
	for _, c := range []struct {
		shown            string
		learn, anyOf     []string
		unordered, match bool
		want             string
	}{
		{shown: "… host swarms.example.org at https://swarms.example.org (key did:key:z6MkSAMPLE)\n…", learn: []string{"did:key:z6MkSAMPLE"}, match: true, want: "did:key:z6Mkabc"},
		{shown: "… host swarms.example.org at https://swarms.example.org (key …)\nnext\nlast", match: true},
		{shown: "… host swarms.example.org at https://swarms.example.org (key …)", match: false}, // two lines cut, unmarked
		{shown: "… host …\nlast", match: false}, // a line cut, unmarked
		{shown: "… host …\n…\nlast", match: true},
		{shown: "…\nlast", match: true},
		{shown: "…\nnext\n…", match: true},
		{shown: "… hosts swarms.example.org …\n…", match: false},
		{shown: "next\n… host …\nlast", match: false},
		{shown: "next\n… host …\nlast", unordered: true, match: true},
		{shown: "next\n… host …", unordered: true, match: false},
		{shown: "next\n… host …\n…", unordered: true, match: true},
		{shown: "2026/01/01 00:00:00 host …\n…", anyOf: []string{"2026/01/01", "00:00:00"}, match: true},
		{shown: "2026/01/01 00:00:00 host …\n…", match: false},
		{shown: "next\nnext\n…", unordered: true, match: false},
	} {
		vals, err := match(c.shown, printed, c.learn, c.anyOf, c.unordered)
		if (err == nil) != c.match {
			t.Errorf("%q: %v, want a match: %v", c.shown, err, c.match)
		}
		if c.want != "" && vals[c.learn[0]] != c.want {
			t.Errorf("%q learned %q, want %q", c.shown, vals[c.learn[0]], c.want)
		}
	}
	doctor := "otter-facts/founder\n  ok   bridge    running, 12 entries\n  FAIL host      unreachable\n  ok   harness   claude on PATH"
	for _, c := range []struct {
		shown            string
		unordered, match bool
	}{
		{shown: "otter-facts/founder\n…\n  ok   harness   claude on PATH", match: false},
		{shown: "otter-facts/founder\n…\n  FAIL host      unreachable\n…", match: true},
		{shown: "…\n  ok   bridge    running, 12 entries\n…", unordered: true, match: false},
	} {
		if _, err := match(c.shown, doctor, nil, nil, c.unordered); (err == nil) != c.match {
			t.Errorf("%q: %v, want a match: %v", c.shown, err, c.match)
		}
	}
}
