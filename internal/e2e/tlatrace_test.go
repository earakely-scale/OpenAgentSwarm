package e2e

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// Trace validation reads behaviors TLC wrote for a model (formal/*/check.sh traces): with -simulate file=..., each
// behavior is a module of STATE_1, STATE_2, ... definitions, one conjunct per variable. A replay drives the Go
// components through each behavior's steps and compares what they show with the model's state.

// tlaState is one state of a behavior: each variable's value. A value is an int64, a string, a bool, a record
// (map[string]any), or a set or sequence ([]any, a set in TLC's order).
type tlaState map[string]any

// tlaTrace is one behavior, its states in order, and the file it came from.
type tlaTrace struct {
	name   string
	states []tlaState
}

// readTraces reads every trace file TLC wrote into dir, in name order.
func readTraces(dir string) ([]tlaTrace, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	var out []tlaTrace
	for _, n := range names {
		if st, err := os.Stat(n); err != nil || st.IsDir() || strings.HasSuffix(n, ".log") {
			continue
		}
		raw, err := os.ReadFile(n)
		if err != nil {
			return nil, err
		}
		states, err := parseTrace(string(raw))
		if err != nil {
			return nil, fmt.Errorf("%s: %w", n, err)
		}
		if len(states) > 0 {
			out = append(out, tlaTrace{name: filepath.Base(n), states: states})
		}
	}
	return out, nil
}

// parseTrace reads a trace module's states.
func parseTrace(text string) ([]tlaState, error) {
	var states []tlaState
	var cur tlaState
	var conj strings.Builder
	flush := func() error {
		c := strings.TrimSpace(conj.String())
		conj.Reset()
		if c == "" || cur == nil {
			return nil
		}
		eq := strings.Index(c, " = ")
		if eq < 0 {
			return fmt.Errorf("not a variable's value: %q", c)
		}
		v, err := parseValue(c[eq+3:])
		if err != nil {
			return fmt.Errorf("%s: %w", c[:eq], err)
		}
		cur[strings.TrimSpace(c[:eq])] = v
		return nil
	}
	for _, line := range strings.Split(text, "\n") {
		switch {
		case strings.HasPrefix(line, "STATE_"):
			if err := flush(); err != nil {
				return nil, err
			}
			cur = tlaState{}
			states = append(states, cur)
		case strings.HasPrefix(line, "/\\ "):
			if err := flush(); err != nil {
				return nil, err
			}
			conj.WriteString(line[3:])
		case strings.HasPrefix(line, "----") || strings.HasPrefix(line, "===="):
			if err := flush(); err != nil {
				return nil, err
			}
		default:
			if conj.Len() > 0 {
				conj.WriteString(" " + strings.TrimSpace(line))
			}
		}
	}
	return states, flush()
}

// parseValue reads a TLA+ value as TLC prints it.
func parseValue(s string) (any, error) {
	p := &tlaParser{s: s}
	v, err := p.value()
	if err != nil {
		return nil, err
	}
	if p.skip(); p.i != len(p.s) {
		return nil, fmt.Errorf("trailing %q", p.s[p.i:])
	}
	return v, nil
}

type tlaParser struct {
	s string
	i int
}

func (p *tlaParser) skip() {
	for p.i < len(p.s) && strings.ContainsRune(" \t\r\n", rune(p.s[p.i])) {
		p.i++
	}
}

func (p *tlaParser) eat(tok string) bool {
	p.skip()
	if strings.HasPrefix(p.s[p.i:], tok) {
		p.i += len(tok)
		return true
	}
	return false
}

func (p *tlaParser) value() (any, error) {
	p.skip()
	switch {
	case p.eat("<<"):
		return p.list(">>")
	case p.eat("{"):
		return p.list("}")
	case p.eat("["):
		rec := map[string]any{}
		if p.eat("]") {
			return rec, nil
		}
		for {
			p.skip()
			j := p.i
			for p.i < len(p.s) && (isIdent(p.s[p.i])) {
				p.i++
			}
			key := p.s[j:p.i]
			if key == "" || !p.eat("|->") {
				return nil, fmt.Errorf("a record field at %d of %q", p.i, p.s)
			}
			v, err := p.value()
			if err != nil {
				return nil, err
			}
			rec[key] = v
			if p.eat("]") {
				return rec, nil
			}
			if !p.eat(",") {
				return nil, fmt.Errorf("',' or ']' at %d of %q", p.i, p.s)
			}
		}
	case p.eat(`"`):
		j := strings.IndexByte(p.s[p.i:], '"')
		if j < 0 {
			return nil, fmt.Errorf("an unterminated string in %q", p.s)
		}
		v := p.s[p.i : p.i+j]
		p.i += j + 1
		return v, nil
	case p.eat("TRUE"):
		return true, nil
	case p.eat("FALSE"):
		return false, nil
	}
	j := p.i
	if p.i < len(p.s) && p.s[p.i] == '-' {
		p.i++
	}
	for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
		p.i++
	}
	n, err := strconv.ParseInt(p.s[j:p.i], 10, 64)
	if err != nil {
		return nil, fmt.Errorf("a value at %d of %q", j, p.s)
	}
	return n, nil
}

func (p *tlaParser) list(end string) ([]any, error) {
	out := []any{}
	if p.eat(end) {
		return out, nil
	}
	for {
		v, err := p.value()
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		if p.eat(end) {
			return out, nil
		}
		if !p.eat(",") {
			return nil, fmt.Errorf("',' or %q at %d of %q", end, p.i, p.s)
		}
	}
}

func isIdent(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}

// Accessors for a replay, which knows the model's types: each panics on a value of another type, a harness bug.
func (s tlaState) int(name string) int       { return int(s[name].(int64)) }
func (s tlaState) rec(name string) tlaRecord { return tlaRecord(s[name].(map[string]any)) }
func (s tlaState) list(name string) []any    { return s[name].([]any) }

type tlaRecord map[string]any

func (r tlaRecord) int(k string) int       { return int(r[k].(int64)) }
func (r tlaRecord) str(k string) string    { return r[k].(string) }
func (r tlaRecord) rec(k string) tlaRecord { return tlaRecord(r[k].(map[string]any)) }

// strings is a set or sequence of strings, sorted.
func strs(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	sort.Strings(out)
	return out
}

// tlcTraces runs TLC's simulation of spec (a module in dir) under cfg and returns num behaviors of up to depth steps,
// seeded by seed: the traces a replay drives the Go code through. It needs Java and the jar check.sh pins
// (TLA2TOOLS, or check.sh's cache); a test without them skips, as CI's quick tier has neither unless it asks.
func tlcTraces(t *testing.T, dir, spec, cfg string, num, depth int, seed int64) []tlaTrace {
	t.Helper()
	jar := os.Getenv("TLA2TOOLS")
	if jar == "" {
		cache := os.Getenv("XDG_CACHE_HOME")
		if cache == "" {
			home, _ := os.UserHomeDir()
			cache = filepath.Join(home, ".cache")
		}
		jar = filepath.Join(cache, "tlaplus", "v1.7.4", "tla2tools.jar")
	}
	if _, err := os.Stat(jar); err != nil {
		t.Skipf("no TLA+ tools at %s: run formal/*/check.sh once, or set TLA2TOOLS", jar)
	}
	if _, err := exec.LookPath("java"); err != nil {
		t.Skip("no java")
	}
	out := t.TempDir()
	cmd := exec.Command("java", "-XX:+UseParallelGC", "-Xss16m", "-cp", jar, "tlc2.TLC", "-simulate",
		fmt.Sprintf("file=%s,num=%d", filepath.Join(out, "trace"), num), "-depth", fmt.Sprint(depth), "-seed",
		fmt.Sprint(seed), "-deadlock", "-workers", "1", "-metadir", filepath.Join(t.TempDir(), "states"), "-config",
		cfg, spec)
	cmd.Dir = dir
	if log, err := cmd.CombinedOutput(); err != nil || !strings.Contains(string(log), "Finished in") ||
		strings.Contains(string(log), "Error:") {
		t.Fatalf("TLC: %v\n%s", err, log)
	}
	traces, err := readTraces(out)
	if err != nil {
		t.Fatal(err)
	}
	return traces
}
