package index

import (
	"cmp"
	"path"
	"regexp"
	"slices"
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

// declarations reads a file's first maxDecls declarations: Lean's theorems, definitions and the like with their
// namespaces, Python's functions and classes, and Markdown's headings. starts holds where each line after the first
// begins.
func declarations(lang, text string, starts []uint32) []decl {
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
		return leanDecls(n, line)
	case "python":
		return pyDecls(n, line)
	case "markdown":
		return mdDecls(n, line)
	}
	return nil
}

// leanDecls reads Lean's top-level commands, which start at the line's first column: a declaration runs until the
// next command, a doc comment or attribute line above it belongs to it, and namespace and end keep the names it is
// declared in. A line that starts with any space, a non-breaking one or a form feed too, goes on what is above it.
func leanDecls(n int, line func(int) (string, int)) []decl {
	var out []decl
	var spaces []string // the namespaces open, "" for a section
	depth := 0          // block comments open, which Lean nests
	lead := 0           // the line a doc comment or attribute for the next declaration starts on
	closeLast := func(at int) {
		if k := len(out) - 1; k >= 0 && out[k].end == 0 {
			out[k].end = at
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
			switch f := strings.Fields(l); {
			case f[0] == "namespace" && len(f) > 1:
				spaces = append(spaces, f[1])
			case f[0] == "section" || (f[0] == "noncomputable" && len(f) > 1 && f[1] == "section"):
				spaces = append(spaces, "")
			case f[0] == "end" && len(spaces) > 0:
				spaces = spaces[:len(spaces)-1]
			}
			continue
		}
		if len(out) == maxDecls {
			return out
		}
		d := decl{kind: l[m[2]:m[3]], line: cmp.Or(lead, k+1), head: k + 1, nameAt: -1}
		lead = 0
		if name, at := leanName(l[m[1]:]); name != "" {
			d.name, d.nameAt = name, from+m[1]+at
			if full, ok := strings.CutPrefix(name, "_root_."); ok {
				d.full = full
			} else {
				d.full = strings.Join(append(slices.DeleteFunc(slices.Clone(spaces), func(s string) bool { return s == "" }), name), ".")
			}
		}
		out = append(out, d)
	}
	closeLast(n)
	return out
}

// leanName is the name a declaration's header gives after its keyword, and where in the header it starts; an
// instance or example may have none.
func leanName(rest string) (string, int) {
	trimmed := strings.TrimLeft(rest, " \t")
	at := len(rest) - len(trimmed)
	end := strings.IndexFunc(trimmed, func(r rune) bool {
		return r == ' ' || r == '\t' || r == ':' || r == '(' || r == '{' || r == '[' || r == '⦃' || r == '⟨'
	})
	if end < 0 {
		end = len(trimmed)
	}
	name := trimmed[:end]
	if name == "" || name == ":=" || name == "where" || name == "|" {
		return "", 0
	}
	return clip(name, 200), at
}

// pyDecls reads Python's functions and classes, each running until a line indented no deeper than it.
func pyDecls(n int, line func(int) (string, int)) []decl {
	var out []decl
	type open struct {
		indent int
		at     int
	}
	var stack []open
	for k := 0; k < n; k++ {
		l, from := line(k)
		body := strings.TrimLeft(l, " \t")
		if body == "" || strings.HasPrefix(body, "#") {
			continue
		}
		indent := len(l) - len(body)
		for len(stack) > 0 && indent <= stack[len(stack)-1].indent {
			out[stack[len(stack)-1].at].end = k
			stack = stack[:len(stack)-1]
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
		var parts []string
		for _, o := range stack {
			parts = append(parts, out[o.at].name)
		}
		stack = append(stack, open{indent, len(out)})
		out = append(out, decl{kind: l[m[4]:m[5]], name: name, full: strings.Join(append(parts, name), "."), line: k + 1,
			head: k + 1, nameAt: from + m[6]})
	}
	for _, o := range stack {
		out[o.at].end = n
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
