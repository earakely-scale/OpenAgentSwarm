package index

import (
	"cmp"
	"path"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// decl is one declaration of a file: what it is, its name as written and with its namespaces, the lines it spans
// (from 1, its doc comment included) and its header's, and where its name is written in the file, for a match on it.
type decl struct {
	kind, name, full string
	line, end, head  int
	nameAt           int
	mods             uint8
}

// languages names a file's language by its extension, as the search filters by it.
var languages = map[string]string{
	"lean": "lean", "py": "python", "md": "markdown", "markdown": "markdown", "json": "json", "toml": "toml",
	"yaml": "yaml", "yml": "yaml", "sh": "shell", "bash": "shell", "go": "go", "rs": "rust", "ts": "typescript",
	"tsx": "typescript", "js": "javascript", "mjs": "javascript", "cjs": "javascript", "jsx": "javascript", "c": "c",
	"h": "c", "cc": "cpp", "cpp": "cpp", "hpp": "cpp", "tex": "tex", "html": "html", "css": "css", "csv": "csv",
	"txt": "text", "log": "log", "rb": "ruby", "java": "java", "hs": "haskell", "ml": "ocaml", "jl": "julia",
}

// langNames are the languages the search takes as a filter.
var langNames = func() map[string]bool {
	m := map[string]bool{"other": true}
	for _, l := range languages {
		m[l] = true
	}
	return m
}()

// langOf is a file's language, "other" when its extension names none the search knows.
func langOf(p string) string {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(p)), ".")
	if l, ok := languages[ext]; ok {
		return l
	}
	return "other"
}

var (
	leanDecl = regexp.MustCompile(`^(?:@\[[^\]]*\]\s*)*(?:(?:private|protected|noncomputable|partial|unsafe|nonrec|scoped|local|public|meta)\s+)*` +
		`(theorem|lemma|def|abbrev|instance|structure|class|inductive|axiom|opaque|example|irreducible_def|alias)(?:\s+inductive)?\b`)
	// leanCont are the lines at the first column that go on a declaration rather than start a command.
	leanCont  = regexp.MustCompile(`^(?:\||(?:termination_by|decreasing_by|where|deriving|with)\b)`)
	pyDecl    = regexp.MustCompile(`^(\s*)(?:async\s+)?(def|class)\s+([A-Za-z_][A-Za-z0-9_]*)`)
	mdHeading = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*#*\s*$`)
)

// maxDecls is how many declarations of one file the search reads: past it, the file is searched as text alone.
const maxDecls = 5000

// maxScopes is how many scope commands of one file the code views read.
const maxScopes = 2000

// maxNesting and maxSpaceName bound the namespaces a file's names are read in: a Lean namespace command that would
// nest them more than maxNesting parts deep, or give itself a full name longer than maxSpaceName bytes, is read as no
// namespace, its names left in the one around it, and a Python declaration's full name is cut there.
const (
	maxNesting   = 32
	maxSpaceName = 512
)

// What a scope is: a Lean namespace, open, variable or import, or a Python import.
const (
	scopeNamespace = 'n'
	scopeOpen      = 'o'
	scopeVariable  = 'v'
	scopeImport    = 'i'
)

// A declaration's modifiers that change who may name it.
const (
	modPrivate = 1 << iota
	modProtected
)

// scope is a command that changes what the names below it mean, from its line through end: a Lean namespace (its
// full name, its name as written at at), an open (a namespace as written in the namespace ns, and the names it takes
// or leaves), a variable (the names it binds) or an import (the module, written at at); or a Python import (the module
// with its leading dots, the name it takes, "" for the module itself, and the name it binds, its names).
type scope struct {
	kind      byte
	line, end int
	at        int
	name, ns  string
	names     []string
	mode      byte // an open's: 0 every name, 'o' its names alone, 'h' all but its names, 'r' its names as old, new pairs
	in        bool // an open ... in, for the command after it alone
}

// held is about how many bytes a scope takes.
func (s *scope) held() int64 {
	n := int64(72 + len(s.name) + len(s.ns))
	for _, x := range s.names {
		n += 16 + int64(len(x))
	}
	return n
}

// declarations reads a file's first maxDecls declarations: Lean's theorems, definitions and the like with their
// namespaces, Python's functions and classes, and Markdown's headings. starts holds where each line after the first
// begins.
func declarations(lang, text string, starts []uint32) []decl {
	ds, _ := outline(lang, text, starts)
	return ds
}

// outline reads a file's declarations and, for Lean and Python, the commands that scope its names.
func outline(lang, text string, starts []uint32) ([]decl, []scope) {
	line := func(k int) (string, int) {
		from := 0
		if k > 0 {
			from = int(starts[k-1])
		}
		to := len(text)
		if k < len(starts) {
			to = int(starts[k]) - 1
		}
		return strings.TrimSuffix(text[from:to], "\r"), from
	}
	n := len(starts) + 1
	switch lang {
	case "lean":
		return leanOutline(n, line)
	case "python":
		return pyOutline(n, line)
	case "markdown":
		return mdDecls(n, line), nil
	}
	return nil, nil
}

// leanOutline reads Lean's top-level commands, which start at the line's first column: a declaration runs until the
// next command, a doc comment or attribute line above it belongs to it, and namespace, section, mutual and end keep
// the names it is declared in, as Lean does, a part of a dotted namespace at a time. A line that starts with any
// space, a non-breaking one or a form feed too, goes on what is above it. Opens and variables hold until the end of
// the namespace or section they are written in; an open ... in, for the command after it.
func leanOutline(n int, line func(int) (string, int)) ([]decl, []scope) {
	var out []decl
	var scopes []scope
	// A frame holds the namespace its names are read in, joined once as the command that opens it is read, so a
	// name's full name costs its own length however deep it is written.
	type frame struct {
		space string // the namespace inside it
		parts int    // how many parts space has
		event int    // the namespace this frame's end closes, or -1
		run   int    // how many frames alike one command opened it stands for, one end each
	}
	var frames []frame
	type held struct{ frame, scope int } // an open or variable, and the frame it is written in
	var helds []held
	inner := func() (string, int) {
		if len(frames) == 0 {
			return "", 0
		}
		f := frames[len(frames)-1]
		return f.space, f.parts
	}
	join := func(space, name string) string {
		if space == "" {
			return name
		}
		return space + "." + name
	}
	add := func(s scope) int {
		if len(scopes) >= maxScopes {
			return -1
		}
		s.end = n
		scopes = append(scopes, s)
		i := len(scopes) - 1
		if (s.kind == scopeOpen && !s.in) || s.kind == scopeVariable {
			if len(frames) > 0 {
				helds = append(helds, held{len(frames) - 1, i})
			}
		}
		return i
	}
	pop := func(at int) {
		top := len(frames) - 1
		for len(helds) > 0 && helds[len(helds)-1].frame == top {
			scopes[helds[len(helds)-1].scope].end = at
			helds = helds[:len(helds)-1]
		}
		if frames[top].run > 1 {
			frames[top].run--
			return
		}
		if f := frames[top]; f.event >= 0 {
			scopes[f.event].end = at
		}
		frames = frames[:top]
	}
	depth := 0 // block comments open, which Lean nests
	lead := 0  // the line a doc comment or attribute for the next declaration starts on
	variable, varFrom := -1, 0
	closeLast := func(at int) {
		if k := len(out) - 1; k >= 0 && out[k].end == 0 {
			out[k].end = at
		}
		if variable >= 0 {
			var b strings.Builder
			for j := varFrom; j < at; j++ {
				l, _ := line(j)
				b.WriteString(l)
				b.WriteByte('\n')
			}
			scopes[variable].names = binderNames(b.String())
			variable = -1
		}
	}
	for k := 0; k < n; k++ {
		l, from := line(k)
		if depth > 0 {
			depth = max(depth+strings.Count(l, "/-")-strings.Count(l, "-/"), 0)
			continue
		}
		if r, _ := utf8.DecodeRuneInString(l); l == "" || unicode.IsSpace(r) || strings.HasPrefix(l, "--") || leanCont.MatchString(l) {
			continue
		}
		closeLast(k)
		if strings.HasPrefix(l, "/-") {
			lead = 0
			if strings.HasPrefix(l, "/--") {
				lead = k + 1
			}
			depth = max(strings.Count(l, "/-")-strings.Count(l, "-/"), 0)
			continue
		}
		m := leanDecl.FindStringSubmatchIndex(l)
		if m == nil {
			if strings.HasPrefix(l, "@[") {
				lead = cmp.Or(lead, k+1)
				continue
			}
			lead = 0
			if w, _, _ := strings.Cut(l, " "); len(scopes) >= maxScopes &&
				(w == "open" || w == "import" || w == "variable" || w == "variables") {
				continue // past maxScopes, a command that only adds scopes is passed over unread
			}
			f := strings.Fields(l)
			switch {
			case f[0] == "namespace" && len(f) > 1:
				space, depth := inner()
				written := strings.Count(f[1], ".") + 1
				// Frames count too, as empty parts (namespace ...) add frames and no depth.
				if depth+written > maxNesting || len(frames)+written > maxNesting || len(space)+1+len(f[1]) > maxSpaceName {
					// Too deep or too long a namespace to read: its end still closes it.
					frames = append(frames, frame{space: space, parts: depth, event: -1, run: written})
					break
				}
				full := join(space, f[1])
				i := add(scope{kind: scopeNamespace, line: k + 1, at: from + strings.Index(l, f[1]), name: full, ns: f[1]})
				// The namespace inside each part, a start of one string: an empty part, as in a..b, adds nothing.
				within := full
				if strings.Contains("."+f[1]+".", "..") {
					var kept []string
					for _, part := range strings.Split(f[1], ".") {
						if part != "" {
							kept = append(kept, part)
						}
					}
					within = space
					if len(kept) > 0 {
						within = join(space, strings.Join(kept, "."))
					}
				}
				at := len(space)
				for p, part := range strings.Split(f[1], ".") {
					if part != "" {
						if at > 0 {
							at++
						}
						at += len(part)
						depth++
					}
					fr := frame{space: within[:at], parts: depth, event: -1, run: 1}
					if p == written-1 {
						fr.event = i
					}
					frames = append(frames, fr)
				}
			case f[0] == "section" || f[0] == "mutual" || (f[0] == "noncomputable" && len(f) > 1 && f[1] == "section"):
				parts := 1
				if f[0] == "section" && len(f) > 1 {
					parts = strings.Count(f[1], ".") + 1
				}
				space, depth := inner()
				frames = append(frames, frame{space: space, parts: depth, event: -1, run: parts})
			case f[0] == "end":
				parts := 1
				if len(f) > 1 {
					parts = strings.Count(f[1], ".") + 1
				}
				for range parts {
					if len(frames) > 0 {
						pop(k + 1)
					}
				}
			case f[0] == "open":
				ns, _ := inner()
				for _, o := range readOpen(f[1:], maxScopes-len(scopes)) {
					o.line, o.ns = k+1, ns
					add(o)
				}
			case f[0] == "variable" || f[0] == "variables":
				variable, varFrom = add(scope{kind: scopeVariable, line: k + 1}), k
			case f[0] == "import" && len(f) > 1:
				for _, mod := range f[1:] {
					add(scope{kind: scopeImport, line: k + 1, at: from + strings.Index(l, mod), name: mod})
				}
			}
			continue
		}
		if len(out) == maxDecls {
			break
		}
		d := decl{kind: l[m[2]:m[3]], line: cmp.Or(lead, k+1), head: k + 1, nameAt: -1}
		if mods := l[:m[2]]; strings.Contains(mods, "private") {
			d.mods |= modPrivate
		} else if strings.Contains(mods, "protected") {
			d.mods |= modProtected
		}
		lead = 0
		if name, at := leanName(l[m[1]:]); name != "" {
			d.name, d.nameAt = name, from+m[1]+at
			if full, ok := strings.CutPrefix(name, "_root_."); ok {
				d.full = full
			} else {
				space, _ := inner()
				d.full = join(space, name)
			}
		}
		out = append(out, d)
	}
	closeLast(n)
	for len(frames) > 0 {
		pop(n)
	}
	for i := range scopes {
		if s := &scopes[i]; s.in {
			k := sort.Search(len(out), func(k int) bool { return out[k].head > s.line })
			s.end = s.line
			if k < len(out) {
				s.end = out[k].end
			}
		}
	}
	return out, scopes
}

// leanName is the name a declaration's header gives after its keyword, and where in the header it starts; an
// instance or example may have none.
func leanName(rest string) (string, int) {
	trimmed := strings.TrimLeft(rest, " \t")
	at := len(rest) - len(trimmed)
	end := len(trimmed)
	for i := 0; i < len(trimmed); {
		r, w := utf8.DecodeRuneInString(trimmed[i:])
		if r == '«' {
			// A quoted part may hold anything but its closing guillemet: «a b».c is one name.
			if e := strings.Index(trimmed[i:], "»"); e >= 0 {
				i += e + len("»")
				continue
			}
		}
		if r == ' ' || r == '\t' || r == ':' || r == '(' || r == '{' || r == '[' || r == '⦃' || r == '⟨' {
			end = i
			break
		}
		i += w
	}
	name := trimmed[:end]
	if name == "" || name == ":=" || name == "where" || name == "|" {
		return "", 0
	}
	return clip(name, 200), at
}

// readOpen reads what an open command's words open, at most room namespaces: each namespace it names, with the names
// its parentheses take, or those hiding leaves out or renaming renames. open scoped opens no names, and a trailing in
// holds for the command after it alone.
func readOpen(words []string, room int) []scope {
	if len(words) > 0 && words[len(words)-1] == "in" {
		out := readOpen(words[:len(words)-1], room)
		for i := range out {
			out[i].in = true
		}
		return out
	}
	if len(words) == 0 || words[0] == "scoped" || words[0] == "private" {
		return nil
	}
	rest := strings.Join(words, " ")
	if i := strings.IndexByte(rest, '('); i >= 0 {
		names := strings.Fields(strings.NewReplacer("(", " ", ")", " ").Replace(rest[i:]))
		return []scope{{kind: scopeOpen, name: strings.TrimSpace(rest[:i]), mode: 'o', names: names}}
	}
	for _, kw := range []string{"hiding", "renaming"} {
		for i, w := range words {
			if w != kw || i == 0 {
				continue
			}
			o := scope{kind: scopeOpen, name: words[i-1], mode: kw[0]}
			for _, x := range words[i+1:] {
				if x = strings.Trim(x, ","); x != "" && x != "→" && x != "->" {
					o.names = append(o.names, x)
				}
			}
			var out []scope
			for _, w := range words[:min(i-1, room)] {
				out = append(out, scope{kind: scopeOpen, name: w})
			}
			if len(out) < room {
				out = append(out, o)
			}
			return out
		}
	}
	var out []scope
	for _, w := range words {
		if strings.HasPrefix(w, "--") || len(out) == room {
			break
		}
		out = append(out, scope{kind: scopeOpen, name: w})
	}
	return out
}

// binderNames are the names a Lean variable command's binders give: those before the colon in each (x y : α), {x},
// [inst : C] or ⦃x⦄ it writes at its top level.
func binderNames(text string) []string {
	var out []string
	depth := 0
	for i := 0; i < len(text); {
		r, w := utf8.DecodeRuneInString(text[i:])
		switch r {
		case '(', '{', '[', '⦃':
			depth++
			if depth == 1 {
				j := i + w
				var names []string
				for {
					for j < len(text) && (text[j] == ' ' || text[j] == '\n' || text[j] == '{') {
						j++
					}
					e := j
					for e < len(text) {
						r2, w2 := utf8.DecodeRuneInString(text[e:])
						if !leanIdentRest(r2) && r2 != '.' {
							break
						}
						e += w2
					}
					if e == j {
						break
					}
					names = append(names, text[j:e])
					j = e
				}
				for j < len(text) && text[j] == ' ' {
					j++
				}
				if j < len(text) && (text[j] == ':' && !strings.HasPrefix(text[j:], ":=") || text[j] == ')' || text[j] == '}' || strings.HasPrefix(text[j:], "⦄")) {
					for _, nm := range names {
						if nm != "_" && leanIdentStart(firstRune(nm)) {
							out = append(out, nm)
						}
					}
				}
			}
		case ')', '}', ']', '⦄':
			depth = max(depth-1, 0)
		}
		i += w
	}
	return out
}

func firstRune(s string) rune {
	r, _ := utf8.DecodeRuneInString(s)
	return r
}

// pyOutline reads Python's functions and classes, each running until a line indented no deeper than it, and its
// imports, each holding through the end of the function it is in or the file. Lines inside a triple-quoted string
// are text: they open, close and import nothing.
func pyOutline(n int, line func(int) (string, int)) ([]decl, []scope) {
	var out []decl
	var scopes []scope
	type open struct {
		indent int
		at     int
	}
	var stack []open
	var quote string // the triple quote a string a line ends inside closes with
	type pending struct{ i, indent int }
	var imports []pending
	continued := -1 // the last line an import's brackets or backslashes carried it to
	for k := 0; k < n; k++ {
		l, from := line(k)
		inside := quote != ""
		quote = pyTripleAfter(l, quote)
		if inside {
			continue
		}
		body := strings.TrimLeft(l, " \t")
		if body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		indent := len(l) - len(body)
		for len(stack) > 0 && indent <= stack[len(stack)-1].indent {
			out[stack[len(stack)-1].at].end = k
			stack = stack[:len(stack)-1]
		}
		if strings.HasPrefix(body, "import ") || strings.HasPrefix(body, "from ") {
			if k <= continued {
				continue // a line of the import above, which Python reads as part of it
			}
			// Its brackets and backslashes carry it on, up to a comment or a ; that ends what readPyImport reads. Past
			// maxScopes, its lines are passed over unread.
			full := len(scopes) >= maxScopes
			var text []byte
			if !full {
				text = []byte(body)
			}
			open, last := strings.Count(body, "(")-strings.Count(body, ")"), body
			for j := k + 1; j < n && !strings.ContainsAny(last, "#;") && (open > 0 || strings.HasSuffix(last, "\\")); j++ {
				next, _ := line(j)
				if !full {
					if text[len(text)-1] == '\\' {
						text = text[:len(text)-1]
					}
					text = append(append(text, ' '), next...)
				}
				open += strings.Count(next, "(") - strings.Count(next, ")")
				last, continued = next, j
			}
			if full {
				continue
			}
			for _, s := range readPyImport(string(text), maxScopes-len(scopes)) {
				s.line, s.end, s.at = k+1, n, from+indent
				scopes = append(scopes, s)
				imports = append(imports, pending{len(scopes) - 1, indent})
			}
			continue
		}
		m := pyDecl.FindStringSubmatchIndex(l)
		if m == nil {
			continue
		}
		if len(out) == maxDecls {
			n = k
			break
		}
		name := l[m[6]:m[7]]
		full := name
		if len(stack) > 0 {
			// Its parent's full name, which holds those around it, and its own; past maxSpaceName bytes, cut.
			parent := out[stack[len(stack)-1].at].full
			full = clip(parent[:min(len(parent), maxSpaceName)]+"."+name[:min(len(name), maxSpaceName)], maxSpaceName)
		}
		stack = append(stack, open{indent, len(out)})
		out = append(out, decl{kind: l[m[4]:m[5]], name: name, full: full, line: k + 1, head: k + 1, nameAt: from + m[6]})
	}
	for _, o := range stack {
		out[o.at].end = n
	}
	for _, p := range imports {
		s := &scopes[p.i]
		if p.indent == 0 {
			continue
		}
		for i := len(out) - 1; i >= 0; i-- {
			if d := out[i]; d.kind == "def" && d.line < s.line && s.line <= d.end {
				s.end = d.end
				break
			}
		}
	}
	return out, scopes
}

// pyTripleAfter is the triple quote a Python line ends inside, given the one it starts inside: "" when it ends
// outside any. Quotes inside a comment or a one-line string don't count.
func pyTripleAfter(l, quote string) string {
	for i := 0; i < len(l); {
		if quote != "" {
			j := strings.Index(l[i:], quote)
			if j < 0 {
				return quote
			}
			i += j + 3
			quote = ""
			continue
		}
		switch c := l[i]; {
		case c == '#':
			return ""
		case strings.HasPrefix(l[i:], `"""`) || strings.HasPrefix(l[i:], "'''"):
			quote = l[i : i+3]
			i += 3
		case c == '"' || c == '\'':
			j := i + 1
			for j < len(l) && l[j] != c {
				if l[j] == '\\' {
					j++
				}
				j++
			}
			i = j + 1
		default:
			i++
		}
	}
	return quote
}

var pyBrackets = strings.NewReplacer("(", " ", ")", " ")

// readPyImport reads one import statement, at most room of the names it imports: import a.b as c, d or
// from .a import b as c, (d, e).
func readPyImport(text string, room int) []scope {
	text = strings.TrimSpace(strings.SplitN(text, "#", 2)[0])
	text = strings.TrimSuffix(strings.TrimSpace(strings.Split(text, ";")[0]), "\\")
	list := func(s string) [][2]string {
		var out [][2]string
		for part := range strings.SplitSeq(pyBrackets.Replace(s), ",") {
			if len(out) == room {
				break
			}
			f := strings.Fields(part)
			switch {
			case len(f) == 1:
				out = append(out, [2]string{f[0], ""})
			case len(f) == 3 && f[1] == "as":
				out = append(out, [2]string{f[0], f[2]})
			}
		}
		return out
	}
	var out []scope
	if rest, ok := strings.CutPrefix(text, "import "); ok {
		for _, x := range list(rest) {
			bound := x[1]
			if bound == "" {
				bound, _, _ = strings.Cut(x[0], ".")
			}
			out = append(out, scope{kind: scopeImport, name: x[0], names: []string{"", bound}})
		}
		return out
	}
	rest, ok := strings.CutPrefix(text, "from ")
	if !ok {
		return nil
	}
	mod, names, ok := strings.Cut(rest, " import ")
	if !ok {
		return nil
	}
	for _, x := range list(names) {
		bound := cmp.Or(x[1], x[0])
		out = append(out, scope{kind: scopeImport, name: strings.TrimSpace(mod), names: []string{x[0], bound}})
	}
	return out
}

// mdDecls reads Markdown's headings, each section running until the next heading as high or higher; fenced code is
// skipped.
func mdDecls(n int, line func(int) (string, int)) []decl {
	var out []decl
	type open struct{ level, at int }
	var stack []open // the sections still open, each higher than the one after
	fenced := false
	for k := 0; k < n; k++ {
		l, from := line(k)
		if strings.HasPrefix(strings.TrimLeft(l, " "), "```") || strings.HasPrefix(strings.TrimLeft(l, " "), "~~~") {
			fenced = !fenced
			continue
		}
		m := mdHeading.FindStringSubmatchIndex(l)
		if fenced || m == nil {
			continue
		}
		if len(out) == maxDecls {
			n = k
			break
		}
		level := m[3] - m[2]
		for len(stack) > 0 && stack[len(stack)-1].level >= level {
			out[stack[len(stack)-1].at].end = k
			stack = stack[:len(stack)-1]
		}
		title := clip(l[m[4]:m[5]], 200)
		stack = append(stack, open{level, len(out)})
		out = append(out, decl{kind: "heading", name: title, full: title, line: k + 1, head: k + 1, nameAt: from + m[4]})
	}
	for i := range out {
		if out[i].end == 0 {
			out[i].end = n
		}
	}
	return out
}

// enclosing is the innermost declaration a line is in, or nil.
func enclosing(ds []decl, line int) *decl {
	var best *decl
	for i := range ds {
		d := &ds[i]
		if d.line <= line && line <= d.end && (best == nil || d.line >= best.line) {
			best = d
		}
	}
	return best
}
