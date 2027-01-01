package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/earakely-scale/OpenAgentSwarm/internal/bridge"
	"github.com/earakely-scale/OpenAgentSwarm/internal/signer"
)

var update = flag.Bool("update", false, "rewrite the site's CLI reference, web/lib/docs/cli.json, from the commands as they are")

// docsCopy is the reference the site's /docs pages render, which must be what this test reads from the CLI.
var docsCopy = filepath.Join("..", "..", "web", "lib", "docs", "cli.json")

// The reference as the site reads it. The commands and subcommands come from main's dispatch and each runner's; the
// flags, their types, defaults and usage from the flag sets the commands make; the words around them from cmdDocs.
type (
	docRef struct {
		Generator string       `json:"generator"`
		Groups    []docGroup   `json:"groups"`
		Commands  []docCommand `json:"commands"`
		Env       []docEnv     `json:"env"`
		Usage     string       `json:"usage"`
	}
	docGroup struct {
		ID      string `json:"id"`
		Title   string `json:"title"`
		Summary string `json:"summary"`
		// Commands are the ones this group is home to, each in exactly one group; Also are others it uses.
		Commands []string  `json:"commands"`
		Also     []string  `json:"also,omitempty"`
		Links    []docLink `json:"links,omitempty"`
	}
	docCommand struct {
		Name        string    `json:"name"`
		Slug        string    `json:"slug"`
		Synopsis    string    `json:"synopsis"`
		Summary     string    `json:"summary"`
		About       []string  `json:"about,omitempty"`
		Service     bool      `json:"service,omitempty"`
		Parent      string    `json:"parent,omitempty"`
		Subcommands []string  `json:"subcommands,omitempty"`
		Args        []docArg  `json:"args,omitempty"`
		Flags       []docFlag `json:"flags,omitempty"`
		// Sections, where a command has many flags, sort them by what they set; each flag is in one.
		Sections []docSection `json:"sections,omitempty"`
		Env      []string     `json:"env,omitempty"`
		Examples []docExample `json:"examples,omitempty"`
		See      []string     `json:"see,omitempty"`
		Links    []docLink    `json:"links,omitempty"`
		Groups   []string     `json:"groups"` // its home first, then the groups that also use it
		Source   docSource    `json:"source"`
	}
	docArg struct {
		Name     string   `json:"name"`
		About    string   `json:"about"`
		Optional bool     `json:"optional,omitempty"`
		Repeat   bool     `json:"repeat,omitempty"`
		Choices  []string `json:"choices,omitempty"`
	}
	docFlag struct {
		Name string `json:"name"`
		// Type is how -h names the value: string, int, uint or duration, or bool for a switch. A flag given more
		// than once is a string that repeats.
		Type     string `json:"type"`
		Repeat   bool   `json:"repeat,omitempty"`
		Default  string `json:"default,omitempty"` // as -h prints it, left out where -h leaves it out: at the type's zero
		Usage    string `json:"usage"`
		Required bool   `json:"required,omitempty"`
		Note     string `json:"note,omitempty"`
	}
	docSection struct {
		Title string   `json:"title"`
		Flags []string `json:"flags"`
	}
	docExample struct {
		Cmd   string `json:"cmd"`
		About string `json:"about,omitempty"`
	}
	docLink struct {
		Href  string `json:"href"`
		Label string `json:"label"`
	}
	docSource struct {
		File string `json:"file"`
		Func string `json:"func"`
	}
	docEnv struct {
		Name     string   `json:"name"`
		About    string   `json:"about"`
		Commands []string `json:"commands"`
	}
)

// cliSource is cmd/oas's own code, parsed with its objects resolved, so that a flag's variable is told apart from
// another variable of the same name.
type cliSource struct {
	funcs map[string]*ast.FuncDecl
	file  map[string]string // function → the file that declares it
	// binds are, by type, the flags its bind method defines on a command's flag set, as memberFlags' and limitFlags'.
	binds map[string][]string
}

func parseCLI(t *testing.T) cliSource {
	t.Helper()
	src := cliSource{funcs: map[string]*ast.FuncDecl{}, file: map[string]string{}, binds: map[string][]string{}}
	fset := token.NewFileSet()
	names, _ := filepath.Glob("*.go")
	for _, name := range names {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, d := range f.Decls {
			fn, ok := d.(*ast.FuncDecl)
			switch {
			case ok && fn.Recv == nil:
				src.funcs[fn.Name.Name] = fn
				src.file[fn.Name.Name] = "cmd/oas/" + name
			case ok && fn.Name.Name == "bind" && len(fn.Recv.List) == 1:
				recv := strings.TrimPrefix(types.ExprString(fn.Recv.List[0].Type), "*")
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if call, ok := n.(*ast.CallExpr); ok && len(call.Args) > 1 {
						if sel, ok := call.Fun.(*ast.SelectorExpr); ok && types.ExprString(sel.X) == "fs" {
							if flagName, ok := lit(call.Args[1]); ok {
								src.binds[recv] = append(src.binds[recv], flagName)
							}
						}
					}
					return true
				})
			}
		}
	}
	return src
}

func lit(e ast.Expr) (string, bool) {
	b, ok := e.(*ast.BasicLit)
	if !ok || b.Kind != token.STRING {
		return "", false
	}
	s, err := strconv.Unquote(b.Value)
	return s, err == nil
}

// dispatchTags are the expressions a runner tells its subcommands or its first argument's choices apart by.
var dispatchTags = map[string]bool{"sub": true, "args[0]": true, "arg(0)": true}

// labelsIn are the literals a condition compares tag with, when it is nothing but such comparisons joined by || or &&.
func labelsIn(cond ast.Expr, tag string) ([]string, bool) {
	switch c := cond.(type) {
	case *ast.ParenExpr:
		return labelsIn(c.X, tag)
	case *ast.BinaryExpr:
		switch c.Op {
		case token.LOR, token.LAND:
			a, okA := labelsIn(c.X, tag)
			b, okB := labelsIn(c.Y, tag)
			return append(a, b...), okA && okB
		case token.EQL, token.NEQ:
			s, ok := lit(c.Y)
			return []string{s}, ok && types.ExprString(c.X) == tag
		}
	}
	return nil, false
}

func caseLabels(cc *ast.CaseClause) []string {
	var out []string
	for _, e := range cc.List {
		if s, ok := lit(e); ok {
			out = append(out, s)
		}
	}
	return out
}

// mainDispatch maps each command word main's switch takes to the function it runs, "" for one main answers itself;
// its default case, for the member commands, is under "".
func (src cliSource) mainDispatch() map[string]string {
	out := map[string]string{}
	ast.Inspect(src.funcs["main"].Body, func(n ast.Node) bool {
		sw, ok := n.(*ast.SwitchStmt)
		if !ok || types.ExprString(sw.Tag) != "cmd" {
			return true
		}
		for _, s := range sw.Body.List {
			cc := s.(*ast.CaseClause)
			runner := ""
			ast.Inspect(&ast.BlockStmt{List: cc.Body}, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok && runner == "" {
					if id, ok := call.Fun.(*ast.Ident); ok && strings.HasPrefix(id.Name, "run") {
						runner = id.Name
					}
				}
				return true
			})
			for _, w := range caseLabels(cc) {
				if !strings.HasPrefix(w, "-") {
					out[w] = runner
				}
			}
			if cc.List == nil {
				out[""] = runner
			}
		}
		return false
	})
	return out
}

// within walks fn's body, giving each node with the case clauses it sits in, outermost first, as their switch's tag
// and each label.
func within(fn *ast.FuncDecl, visit func(n ast.Node, path [][2]string)) {
	var stack []ast.Node
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		if n == nil {
			stack = stack[:len(stack)-1]
			return true
		}
		var path [][2]string
		for i := 2; i < len(stack); i++ {
			cc, isCase := stack[i].(*ast.CaseClause)
			sw, isSwitch := stack[i-2].(*ast.SwitchStmt)
			if isCase && isSwitch {
				for _, l := range caseLabels(cc) {
					path = append(path, [2]string{types.ExprString(sw.Tag), l})
				}
			}
		}
		visit(n, path)
		stack = append(stack, n)
		return true
	})
}

// dispatchWords are the subcommands and first-argument choices fn tells apart, by the member command they sit under
// ("" outside runMember): runMember's repo subcommands sit under "repo".
func (src cliSource) dispatchWords(fn string) map[string][]string {
	out := map[string][]string{}
	within(src.funcs[fn], func(n ast.Node, path [][2]string) {
		under := ""
		for _, p := range path {
			if p[0] == "cmd" {
				under = p[1]
			}
		}
		add := func(w string) {
			if w != "" && !slices.Contains(out[under], w) {
				out[under] = append(out[under], w)
			}
		}
		switch x := n.(type) {
		case *ast.SwitchStmt:
			if dispatchTags[types.ExprString(x.Tag)] {
				for _, s := range x.Body.List {
					for _, l := range caseLabels(s.(*ast.CaseClause)) {
						add(l)
					}
				}
			}
		case *ast.BinaryExpr:
			if s, ok := lit(x.Y); ok && (x.Op == token.EQL || x.Op == token.NEQ) && dispatchTags[types.ExprString(x.X)] {
				add(s)
			}
		}
	})
	for k := range out {
		sort.Strings(out[k])
	}
	return out
}

// tagOf is the expression fn tells word apart by: sub, args[0] or arg(0).
func (src cliSource) tagOf(fn, word string) string {
	tag := ""
	within(src.funcs[fn], func(n ast.Node, _ [][2]string) {
		if sw, ok := n.(*ast.SwitchStmt); ok && dispatchTags[types.ExprString(sw.Tag)] {
			for _, s := range sw.Body.List {
				if slices.Contains(caseLabels(s.(*ast.CaseClause)), word) {
					tag = types.ExprString(sw.Tag)
				}
			}
		}
	})
	return tag
}

// flagSites are where fn makes a flag set, each as the case labels it sits under: none for a set all its subcommands
// share, "serve" for one only oas registry serve makes.
func (src cliSource) flagSites(fn string) [][]string {
	var out [][]string
	within(src.funcs[fn], func(n ast.Node, path [][2]string) {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return
		}
		if id, ok := call.Fun.(*ast.Ident); ok && id.Name == "newFlagSet" {
			labels := []string{}
			for _, p := range path {
				labels = append(labels, p[1])
			}
			out = append(out, labels)
		}
	})
	return out
}

// flagVars maps each variable fn binds flags to to the flags' names, and marks the identifiers that declare them,
// which aren't reads. A variable whose type's bind method takes the flag set, as `var m memberFlags; m.bind(fs)`,
// holds every flag binds names for that type.
func flagVars(fn *ast.FuncDecl, binds map[string][]string) (map[*ast.Object][]string, map[*ast.Ident]bool) {
	vars, defs := map[*ast.Object][]string{}, map[*ast.Ident]bool{}
	ast.Inspect(fn.Body, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.AssignStmt:
			if len(x.Lhs) != 1 || len(x.Rhs) != 1 {
				return true
			}
			call, isCall := x.Rhs[0].(*ast.CallExpr)
			if !isCall || len(call.Args) == 0 {
				return true
			}
			sel, isSel := call.Fun.(*ast.SelectorExpr)
			name, isLit := lit(call.Args[0])
			id, isID := x.Lhs[0].(*ast.Ident)
			if isSel && isLit && isID && types.ExprString(sel.X) == "fs" && id.Obj != nil {
				vars[id.Obj], defs[id] = []string{name}, true
			}
		case *ast.CallExpr:
			sel, isSel := x.Fun.(*ast.SelectorExpr)
			if isSel && sel.Sel.Name == "bind" && len(x.Args) == 1 && types.ExprString(x.Args[0]) == "fs" {
				if id, ok := sel.X.(*ast.Ident); ok && id.Obj != nil {
					if spec, ok := id.Obj.Decl.(*ast.ValueSpec); ok && spec.Type != nil {
						vars[id.Obj], defs[id] = binds[types.ExprString(spec.Type)], true
					}
				}
				return true
			}
			if !isSel || types.ExprString(sel.X) != "fs" || len(x.Args) < 2 || !strings.HasSuffix(sel.Sel.Name, "Var") {
				return true
			}
			u, isAddr := x.Args[0].(*ast.UnaryExpr)
			name, isLit := lit(x.Args[1])
			if !isAddr || !isLit {
				return true
			}
			if id, ok := u.X.(*ast.Ident); ok && id.Obj != nil {
				vars[id.Obj], defs[id] = []string{name}, true
			}
		case *ast.ValueSpec:
			for _, id := range x.Names {
				defs[id] = true
			}
		}
		return true
	})
	return vars, defs
}

// flagsRead are the flags fn reads on its way through one command. route names the case it takes at each switch: for
// oas repo export, runMember's cmd is "repo" and then its arg(0) is "export". A statement guarded by comparisons of a
// route's tag counts only for the labels it names, and one after the switch counts unless the case taken returned.
func (src cliSource) flagsRead(fn string, route [][2]string) map[string]bool {
	decl := src.funcs[fn]
	vars, defs := flagVars(decl, src.binds)
	read := map[string]bool{}
	reads := func(n ast.Node) {
		ast.Inspect(n, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && !defs[id] && id.Obj != nil {
				for _, name := range vars[id.Obj] {
					read[name] = true
				}
			}
			return true
		})
	}
	var visit func(stmts []ast.Stmt, depth int) (goesOn bool)
	visit = func(stmts []ast.Stmt, depth int) bool {
		for _, st := range stmts {
			switch x := st.(type) {
			case *ast.SwitchStmt:
				if depth < len(route) && types.ExprString(x.Tag) == route[depth][0] {
					for _, s := range x.Body.List {
						cc := s.(*ast.CaseClause)
						if slices.Contains(caseLabels(cc), route[depth][1]) && !visit(cc.Body, depth+1) {
							return false
						}
					}
					continue
				}
			case *ast.IfStmt:
				if depth < len(route) {
					if labels, ok := labelsIn(x.Cond, route[depth][0]); ok {
						if slices.Contains(labels, route[depth][1]) && !visit(x.Body.List, depth) {
							return false
						}
						continue
					}
				}
			case *ast.ReturnStmt:
				reads(x)
				return false
			}
			reads(st)
		}
		return true
	}
	visit(decl.Body.List, 0)
	return read
}

// captured carries a flag set out of the command that made it: its usage panics with it at -h, before the command
// does anything.
type captured struct{ fs *flag.FlagSet }

// captureFlags runs a command with -h, newFlagSet swapped for one whose usage hands the set back.
func captureFlags(t *testing.T, run func() error) *flag.FlagSet {
	t.Helper()
	keep := newFlagSet
	defer func() { newFlagSet = keep }()
	var made, got *flag.FlagSet // a runner that shows its own usage returns from -h, and the set it made is its own
	newFlagSet = func(name string, _ flag.ErrorHandling) *flag.FlagSet {
		fs := flag.NewFlagSet(name, flag.ContinueOnError)
		fs.Usage = func() { panic(captured{fs}) }
		fs.SetOutput(io.Discard)
		made = fs
		return fs
	}
	func() {
		defer func() {
			if r := recover(); r != nil {
				c, ok := r.(captured)
				if !ok {
					panic(r)
				}
				got = c.fs
			}
		}()
		if err := run(); err != nil {
			t.Errorf("reading its flags, it returned: %v", err)
		}
	}()
	if got == nil {
		return made
	}
	return got
}

// flagDoc is a flag as -h describes it: its type, and its default unless that is the type's zero.
func flagDoc(f *flag.Flag) docFlag {
	kind, usage := flag.UnquoteUsage(f)
	d := docFlag{Name: f.Name, Type: kind, Usage: usage}
	if b, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && b.IsBoolFlag() {
		d.Type = "bool"
	}
	if _, ok := f.Value.(*multi); ok {
		d.Type, d.Repeat = "string", true
	}
	if zero := reflect.New(reflect.TypeOf(f.Value).Elem()).Interface().(flag.Value); f.DefValue != zero.String() {
		d.Default = f.DefValue
	}
	return d
}

// runners are the functions main dispatches to; a runner main calls that isn't here fails the test.
var runners = map[string]any{
	"runHost": runHost, "runWitness": runWitness, "runRegistry": runRegistry, "runIndex": runIndex,
	"runStandby": runStandby, "runRelay": runRelay, "runCreate": runCreate, "runJoin": runJoin, "runFind": runFind,
	"runBridge": runBridge, "runMCP": runMCP, "runList": runList, "runHarness": runHarness,
	"runStartStop": runStartStop, "runStatusline": runStatusline, "runHook": runHook, "runDoctor": runDoctor,
	"runVerify": runVerify, "runUse": runUse, "runMember": runMember, "runPerson": runPerson,
	"runSigner": runSigner,
}

// shellWords splits an example as a POSIX shell would, its quotes taken off.
func shellWords(s string) []string {
	var out []string
	var cur strings.Builder
	quote, word := byte(0), false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0:
			cur.WriteByte(c)
		case c == '\'' || c == '"':
			quote, word = c, true
		case c == ' ':
			if word {
				out = append(out, cur.String())
			}
			cur.Reset()
			word = false
		default:
			cur.WriteByte(c)
			word = true
		}
	}
	if word {
		out = append(out, cur.String())
	}
	return out
}

// synopsis is a command's one-line form: its arguments, the flags it requires, and [flags] when it takes others.
func synopsis(c docCommand, required []string) string {
	parts := []string{"oas", c.Name}
	for _, a := range c.Args {
		w := "<" + a.Name + ">"
		if a.Choices != nil {
			w = strings.Join(a.Choices, "|")
		}
		if a.Repeat {
			w += "…"
		}
		if a.Optional {
			w = "[" + w + "]"
		}
		parts = append(parts, w)
	}
	if len(c.Subcommands) > 0 {
		var subs []string
		for _, s := range c.Subcommands {
			subs = append(subs, strings.TrimPrefix(s, c.Name+" "))
		}
		parts = append(parts, strings.Join(subs, "|"), "…")
	}
	for _, f := range required {
		parts = append(parts, "--"+f+" <"+f+">")
	}
	if len(c.Flags) > len(required) {
		parts = append(parts, "[flags]")
	}
	return strings.Join(parts, " ")
}

// getenvNames are the variables the CLI and the packages it runs read by name (os.Getenv, os.LookupEnv, and the
// bridge's getenv), each with a file that reads it.
func getenvNames(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	fset := token.NewFileSet()
	for _, root := range []string{".", filepath.Join("..", "..", "internal")} {
		err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			f, err := parser.ParseFile(fset, p, nil, 0)
			if err != nil {
				return err
			}
			ast.Inspect(f, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != 1 {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				// The bridge reads its environment as it started through getenv, once it has hidden it.
				id, bare := call.Fun.(*ast.Ident)
				if ok && types.ExprString(sel.X) == "os" && (sel.Sel.Name == "Getenv" || sel.Sel.Name == "LookupEnv") ||
					bare && id.Name == "getenv" {
					if s, ok := lit(call.Args[0]); ok {
						out[s] = p
					}
				}
				return true
			})
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// buildDocs reads the reference from the CLI, failing on anything cmdDocs and the code disagree about.
func buildDocs(t *testing.T) docRef {
	t.Helper()
	t.Setenv("OAS_HOME", t.TempDir())
	src := parseCLI(t)
	top := src.mainDispatch()
	for w := range memberCommands {
		if _, ok := top[w]; ok {
			t.Errorf("main runs %s itself, and it is a member command too", w)
		}
		top[w] = top[""]
	}
	delete(top, "")
	for w, r := range top {
		if _, ok := runners[r]; r != "" && !ok {
			t.Errorf("main runs oas %s with %s, which the docs test doesn't know: add it to runners", w, r)
		}
	}
	runnerOf := func(name string) string { head, _, _ := strings.Cut(name, " "); return top[head] }

	byName := map[string]cmdText{}
	subs := map[string][]string{}
	for _, c := range cmdDocs {
		if _, dup := byName[c.name]; dup {
			t.Errorf("cmdDocs describes oas %s twice", c.name)
		}
		byName[c.name] = c
		head, sub, isSub := strings.Cut(c.name, " ")
		if _, ok := top[head]; !ok {
			t.Errorf("cmdDocs describes oas %s, which main doesn't run", c.name)
		}
		if isSub {
			subs[head] = append(subs[head], sub)
		}
	}
	for w := range top {
		if _, ok := byName[w]; !ok {
			t.Errorf("oas %s has no entry in cmdDocs (docs_text_test.go): give it a summary, an example and a group", w)
		}
	}
	// What each runner tells apart is what the docs call its subcommands, or the choices of its first argument.
	for head, r := range top {
		if r == "" {
			continue
		}
		under := ""
		if r == "runMember" {
			under = head
		}
		words := src.dispatchWords(r)[under]
		documented := slices.Clone(subs[head])
		for _, a := range byName[head].args {
			if a.dispatched {
				documented = append(documented, a.choices...)
			}
		}
		sort.Strings(documented)
		if !slices.Equal(words, documented) {
			t.Errorf("%s tells apart %q for oas %s, and cmdDocs documents %q as its subcommands and choices", r, words,
				head, documented)
		}
	}
	// A choice runMember hands the bridge unread is one the bridge takes: every type a vote policy names but the
	// cases only the rules open.
	proposable := slices.DeleteFunc(slices.Collect(maps.Keys(bridge.TypeLevels)), func(t string) bool {
		return bridge.CaseTypes[t]
	})
	for _, h := range []struct {
		cmd, arg string
		takes    []string
	}{{"propose", "type", proposable},
		{"vote-policy", "mode", slices.Collect(maps.Keys(bridge.VoteModes))}} {
		var documented []string
		for _, a := range byName[h.cmd].args {
			if a.name == h.arg {
				documented = slices.Sorted(slices.Values(a.choices))
			}
		}
		if takes := slices.Sorted(slices.Values(h.takes)); !slices.Equal(takes, documented) {
			t.Errorf("the bridge takes %q as oas %s's %s, and cmdDocs documents %q", takes, h.cmd, h.arg, documented)
		}
	}

	// Each command's flags, from the set it makes; a set several commands share gives each the flags it reads.
	sites := map[string][][]string{}
	for _, r := range top {
		if r != "" && sites[r] == nil {
			sites[r] = src.flagSites(r)
		}
	}
	siteOf := func(c cmdText) (string, int) {
		r, words := runnerOf(c.name), strings.Fields(c.name)
		for i, s := range sites[r] {
			if len(s) == 0 || len(words) > 1 && slices.Contains(s, words[len(words)-1]) {
				return r, i
			}
		}
		return r, -1
	}
	users := map[string]int{}
	for _, c := range cmdDocs {
		if r, i := siteOf(c); i >= 0 && c.subcommands == nil {
			users[fmt.Sprint(r, i)]++
		}
	}
	flagsOf := map[string]*flag.FlagSet{}
	readsOf := map[string]map[string]bool{}
	readByRunner := map[string]map[string]bool{}
	for _, c := range cmdDocs {
		r, i := siteOf(c)
		if i < 0 || c.subcommands != nil {
			continue
		}
		words := strings.Fields(c.name)
		args := slices.Clone(words[1:])
		if len(c.args) > 0 && c.args[0].dispatched {
			args = append(args, c.args[0].choices[0])
		}
		args = append(args, "-h")
		var set *flag.FlagSet
		switch run := runners[r].(type) {
		case func([]string) error:
			set = captureFlags(t, func() error { return run(args) })
		case func(string, []string) error:
			set = captureFlags(t, func() error { return run(words[0], args) })
		default:
			t.Errorf("%s takes no arguments, yet makes a flag set", r)
		}
		if set == nil {
			t.Errorf("oas %s %s made no flag set", c.name, strings.Join(args, " "))
			continue
		}
		flagsOf[c.name] = set
		if users[fmt.Sprint(r, i)] < 2 {
			continue
		}
		var route [][2]string
		if r == "runMember" || r == "runStartStop" {
			route = append(route, [2]string{"cmd", words[0]})
		}
		for _, w := range words[1:] {
			route = append(route, [2]string{src.tagOf(r, w), w})
		}
		readsOf[c.name] = src.flagsRead(r, route)
		if readByRunner[r] == nil {
			readByRunner[r] = map[string]bool{}
		}
		set.VisitAll(func(f *flag.Flag) { readByRunner[r][f.Name] = readByRunner[r][f.Name] || readsOf[c.name][f.Name] })
	}
	for r, ss := range sites {
		for i := range ss {
			if users[fmt.Sprint(r, i)] == 0 {
				t.Errorf("%s makes a flag set (under %q) that no documented command reaches", r, ss[i])
			}
		}
	}
	for r, flags := range readByRunner {
		for f, ok := range flags {
			if !ok {
				t.Errorf("%s defines --%s, and no documented command it runs reads it", r, f)
			}
		}
	}
	// A member command's -h lists the flags it reads besides the global ones, from commandFlags.
	for _, c := range cmdDocs {
		if runnerOf(c.name) != "runMember" || c.subcommands != nil {
			continue
		}
		var reads []string
		for f, ok := range readsOf[c.name] {
			if ok && !slices.Contains(globalFlags, f) {
				reads = append(reads, f)
			}
		}
		slices.Sort(reads)
		listed, ok := commandFlags[c.name]
		if listed = slices.Sorted(slices.Values(listed)); !ok || !slices.Equal(reads, listed) {
			t.Errorf("oas %s reads %q besides the global flags, and commandFlags lists %q for its -h", c.name, reads,
				listed)
		}
	}
	for name := range commandFlags {
		if c, ok := byName[name]; !ok || runnerOf(name) != "runMember" || c.subcommands != nil {
			t.Errorf("commandFlags lists flags for oas %s, which isn't a member command", name)
		}
	}

	ref := docRef{Generator: "go test ./cmd/oas -run TestCLIDocs -update", Usage: usage}

	envUsed := map[string][]string{}
	for _, c := range cmdDocs {
		for _, e := range c.env {
			envUsed[e] = append(envUsed[e], c.name)
			if _, ok := envDocs[e]; !ok {
				t.Errorf("oas %s names $%s, which envDocs doesn't describe", c.name, e)
			}
		}
	}
	read := getenvNames(t)
	for name, file := range read {
		_, listed := envDocs[name]
		if why, unlisted := envUnlisted[name]; !listed && (!unlisted || why == "") {
			t.Errorf("%s reads $%s, which envDocs doesn't describe nor envUnlisted leave out with a reason", file, name)
		}
	}
	for name := range envDocs {
		if _, ok := read[name]; !ok {
			t.Errorf("envDocs describes $%s, which nothing reads", name)
		}
		if len(envUsed[name]) == 0 {
			t.Errorf("envDocs describes $%s, and no command names it", name)
		}
	}
	for name := range envUnlisted {
		if _, ok := read[name]; !ok {
			t.Errorf("envUnlisted names $%s, which nothing reads", name)
		}
	}
	var envNames []string
	for name := range envDocs {
		envNames = append(envNames, name)
	}
	sort.Strings(envNames)
	for _, name := range envNames {
		ref.Env = append(ref.Env, docEnv{Name: name, About: envDocs[name], Commands: envUsed[name]})
	}

	inGroups := map[string][]string{}
	for _, g := range cmdGroups {
		for _, c := range g.Commands {
			if _, ok := byName[c]; !ok {
				t.Errorf("group %s lists oas %s, which cmdDocs doesn't describe", g.ID, c)
			}
			if len(inGroups[c]) > 0 {
				t.Errorf("oas %s is at home in groups %s and %s: list it in one, and in the other's Also", c, inGroups[c][0], g.ID)
			}
			inGroups[c] = append(inGroups[c], g.ID)
		}
		checkLinks(t, "group "+g.ID, g.Links)
		ref.Groups = append(ref.Groups, g)
	}
	for _, g := range cmdGroups {
		for _, c := range g.Also {
			if _, ok := byName[c]; !ok || slices.Contains(g.Commands, c) {
				t.Errorf("group %s also lists oas %s, which is none of the other groups' commands", g.ID, c)
			}
			inGroups[c] = append(inGroups[c], g.ID)
		}
	}

	slugs := map[string]string{}
	for _, c := range cmdDocs {
		r := runnerOf(c.name)
		if r == "" {
			r = "main"
		}
		d := docCommand{Name: c.name, Slug: strings.ReplaceAll(c.name, " ", "-"), Summary: c.summary, About: c.about,
			Service: c.service, Subcommands: c.subcommands, Env: c.env, Examples: c.examples, See: c.see,
			Links: c.links, Groups: inGroups[c.name], Source: docSource{File: src.file[r], Func: r}}
		if other, ok := slugs[d.Slug]; ok {
			t.Errorf("oas %s and oas %s would share the page /docs/%s", c.name, other, d.Slug)
		}
		slugs[d.Slug] = c.name
		if len(d.Groups) == 0 {
			t.Errorf("oas %s is at home in no group of cmdGroups, so the docs' index wouldn't list it", c.name)
		}
		if c.summary == "" {
			t.Errorf("oas %s has no summary", c.name)
		}
		if head, _, ok := strings.Cut(c.name, " "); ok {
			d.Parent = head
			if !slices.Contains(byName[head].subcommands, c.name) {
				t.Errorf("oas %s doesn't list oas %s among its subcommands", head, c.name)
			}
		}
		for _, s := range c.subcommands {
			if _, ok := byName[s]; !ok || !strings.HasPrefix(s, c.name+" ") {
				t.Errorf("oas %s lists %q, which isn't one of its documented subcommands", c.name, s)
			}
		}
		for _, a := range c.args {
			d.Args = append(d.Args, docArg{Name: a.name, About: a.about, Optional: a.optional, Repeat: a.repeat,
				Choices: a.choices})
		}
		takes := map[string]bool{}
		if set := flagsOf[c.name]; set != nil {
			set.VisitAll(func(f *flag.Flag) {
				if reads := readsOf[c.name]; reads != nil && !reads[f.Name] {
					return
				}
				fd := flagDoc(f)
				fd.Required = slices.Contains(c.required, f.Name)
				fd.Note = c.notes[f.Name]
				d.Flags = append(d.Flags, fd)
				takes[f.Name] = true
			})
		}
		for _, f := range c.required {
			if !takes[f] {
				t.Errorf("oas %s requires --%s, which it doesn't take", c.name, f)
			}
		}
		for f := range c.notes {
			if !takes[f] {
				t.Errorf("oas %s has a note on --%s, which it doesn't take", c.name, f)
			}
		}
		if c.sections != nil {
			in := map[string]string{}
			for _, sec := range c.sections {
				for _, f := range sec.Flags {
					if !takes[f] {
						t.Errorf("oas %s puts --%s in %q, and doesn't take it", c.name, f, sec.Title)
					} else if other, ok := in[f]; ok {
						t.Errorf("oas %s puts --%s in %q and in %q", c.name, f, other, sec.Title)
					}
					in[f] = sec.Title
				}
			}
			for f := range takes {
				if _, ok := in[f]; !ok {
					t.Errorf("oas %s sorts its flags into sections, and --%s is in none", c.name, f)
				}
			}
			d.Sections = c.sections
		}
		if len(c.examples) == 0 && c.subcommands == nil {
			t.Errorf("oas %s has no example", c.name)
		}
		for _, ex := range c.examples {
			checkExample(t, c, ex.Cmd, takes)
		}
		for _, s := range c.see {
			if _, ok := byName[s]; !ok || s == c.name {
				t.Errorf("oas %s sees also %q, which isn't another documented command", c.name, s)
			}
		}
		checkLinks(t, "oas "+c.name, c.links)
		d.Synopsis = synopsis(d, c.required)
		ref.Commands = append(ref.Commands, d)
	}
	return ref
}

// envAssign is a variable an example sets for the command, before it.
var envAssign = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*=`)

// checkExample holds an example to its command: it runs the command, gives only flags the command reads, and gives
// every flag the command requires.
func checkExample(t *testing.T, c cmdText, ex string, takes map[string]bool) {
	t.Helper()
	w := shellWords(ex)
	for len(w) > 0 && envAssign.MatchString(w[0]) {
		w = w[1:]
	}
	if len(w) > 1 && w[0] == "sudo" {
		if w = w[1:]; w[0] == signer.Exe {
			w = append([]string{"oas", "signer"}, w[1:]...)
		}
	}
	path := append([]string{"oas"}, strings.Fields(c.name)...)
	if len(w) < len(path) || !slices.Equal(w[:len(path)], path) {
		t.Errorf("an example of oas %s runs something else: %s", c.name, ex)
		return
	}
	given := map[string]bool{}
	for _, a := range w[len(path):] {
		if a == "--" {
			break // what follows is another program's command line, as oas challenge takes
		}
		if len(a) < 2 || a[0] != '-' {
			continue
		}
		name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "=")
		if !takes[name] {
			t.Errorf("an example of oas %s gives --%s, which it doesn't take: %s", c.name, name, ex)
		}
		given[name] = true
	}
	for _, f := range c.required {
		if !given[f] {
			t.Errorf("an example of oas %s leaves out --%s, which it requires: %s", c.name, f, ex)
		}
	}
}

// checkLinks holds links to the site's own pages: each must be a page in web/app.
func checkLinks(t *testing.T, what string, links []docLink) {
	t.Helper()
	for _, l := range links {
		path, _, _ := strings.Cut(l.Href, "#")
		page := filepath.Join("..", "..", "web", "app", filepath.FromSlash(strings.TrimPrefix(path, "/")), "page.tsx")
		if _, err := os.Stat(page); err != nil || !strings.HasPrefix(path, "/") || l.Label == "" {
			t.Errorf("%s links to %s, which isn't one of the site's pages", what, l.Href)
		}
	}
}

func encodeDocs(ref docRef) []byte {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	enc.Encode(ref)
	return b.Bytes()
}

// TestCLIDocs holds the site's CLI reference to the CLI: every command, subcommand and flag as the code defines it, so
// that a change to one that leaves the other behind fails here.
func TestCLIDocs(t *testing.T) {
	doc := encodeDocs(buildDocs(t))
	if t.Failed() {
		return
	}
	if *update {
		if err := os.MkdirAll(filepath.Dir(docsCopy), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(docsCopy, doc, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	have, err := os.ReadFile(docsCopy)
	if err != nil || !bytes.Equal(have, doc) {
		t.Fatalf("%s isn't the reference the CLI makes (%v); run go test ./cmd/oas -run TestCLIDocs -update", docsCopy, err)
	}
}
