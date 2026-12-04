package index

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// tok is one token of a file's code: a name, dotted names whole (Erdos30.card_le_h), a number, a string or a symbol.
// Comments are no tokens.
type tok struct {
	at, end, line int
	kind          byte // tokName, tokNumber, tokString, tokSymbol, tokNewline
	dot           bool // a Lean name written after a dot alone, as .inl, which its expected type names
	attr          bool // inside a Lean attribute, @[simp]
}

const (
	tokName    = 'a'
	tokNumber  = '1'
	tokString  = '"'
	tokSymbol  = 's'
	tokNewline = '\n' // the end of a Python logical line
)

// leanIdentStart and leanIdentRest are the characters a Lean name starts with and goes on with, as Lean's own
// isIdFirst and isIdRest read them: ASCII letters, Greek but λ, Π and Σ, the letter-like symbols, and in a name
// digits, primes, ! and ? and subscripts.
func leanIdentStart(r rune) bool {
	return r == '_' || (r < utf8.RuneSelf && unicode.IsLetter(r)) || leanLetterLike(r)
}

func leanIdentRest(r rune) bool {
	return leanIdentStart(r) || (r >= '0' && r <= '9') || r == '\'' || r == '!' || r == '?' ||
		(r >= 0x2080 && r <= 0x209C) || (r >= 0x1D62 && r <= 0x1D6A)
}

func leanLetterLike(r rune) bool {
	return (r >= 0x3b1 && r <= 0x3c9 && r != 0x3bb) || (r >= 0x391 && r <= 0x3a9 && r != 0x3a0 && r != 0x3a3) ||
		(r >= 0x3ca && r <= 0x3fb) || (r >= 0x1f00 && r <= 0x1ffe) || (r >= 0x2100 && r <= 0x214f) ||
		(r >= 0x1d49c && r <= 0x1d59f)
}

func pyIdentStart(r rune) bool { return r == '_' || unicode.IsLetter(r) }

func pyIdentRest(r rune) bool { return pyIdentStart(r) || unicode.IsDigit(r) }

// leanSymbols are the symbols of more than one character the code views read as one.
var leanSymbols = []string{":=", "=>", "<;>", "<|>", "::", "@[", "←", "→", "↦"}

// pySymbols likewise for Python, longest first.
var pySymbols = []string{"**=", "//=", ">>=", "<<=", "==", "!=", "<=", ">=", ":=", "->", "**", "//", "+=", "-=", "*=",
	"/=", "%=", "&=", "|=", "^=", "@=", ">>", "<<"}

// tokens reads a file's code into tokens, for the languages the code views read.
func codeTokens(lang, text string) []tok {
	switch lang {
	case "lean":
		return leanTokens(text)
	case "python":
		return pyTokens(text)
	}
	return nil
}

// leanTokens reads Lean code: -- comments run to the line's end and /- -/ ones nest; strings and character literals
// are tokens of their own; «quoted» parts go into a name.
func leanTokens(text string) []tok {
	var out []tok
	line, attr := 1, 0
	// Where the next » and the next line break are, from where each was last looked for, so that a file of «
	// without them is read once: -1 for none left.
	closeAt, breakAt := -2, -2
	ahead := func(at *int, from int, s string) int {
		if *at != -1 && *at < from {
			if e := strings.Index(text[from:], s); e >= 0 {
				*at = from + e
			} else {
				*at = -1
			}
		}
		return *at
	}
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '\n':
			line++
			i++
		case c == ' ' || c == '\t' || c == '\r':
			i++
		case strings.HasPrefix(text[i:], "--"):
			for i < len(text) && text[i] != '\n' {
				i++
			}
		case strings.HasPrefix(text[i:], "/-"):
			depth := 0
			for i < len(text) {
				switch {
				case strings.HasPrefix(text[i:], "/-"):
					depth++
					i += 2
				case strings.HasPrefix(text[i:], "-/"):
					depth--
					i += 2
				default:
					if text[i] == '\n' {
						line++
					}
					i++
				}
				if depth == 0 {
					break
				}
			}
		case c == '"':
			at, l := i, line
			for i++; i < len(text) && text[i] != '"'; i++ {
				if text[i] == '\\' {
					i++
				} else if text[i] == '\n' {
					line++
				}
			}
			i = min(i+1, len(text))
			out = append(out, tok{at: at, end: i, line: l, kind: tokString})
		case c == '\'' && charLiteral(text, i) > 0:
			n := charLiteral(text, i)
			out = append(out, tok{at: i, end: i + n, line: line, kind: tokString})
			i += n
		default:
			r, w := utf8.DecodeRuneInString(text[i:])
			// A name after a dot that no name comes before, .inl or (f x).card, is read from a type the code views
			// don't know; a.. b is a range.
			dot := false
			if c == '.' && i+1 < len(text) && runeBefore(text, i) != '.' {
				if next, _ := utf8.DecodeRuneInString(text[i+1:]); leanIdentStart(next) {
					dot, i, r, w = true, i+1, next, utf8.RuneLen(next)
				}
			}
			if leanIdentStart(r) || r == '«' {
				at := i
				for {
					if text[i] == "«"[0] && strings.HasPrefix(text[i:], "«") {
						// A quoted part runs to its », on its line.
						if e, nl := ahead(&closeAt, i, "»"), ahead(&breakAt, i, "\n"); e < 0 || (nl >= 0 && nl < e) {
							i += len("«")
						} else {
							i = e + len("»")
						}
					} else {
						for i < len(text) {
							r2, w2 := utf8.DecodeRuneInString(text[i:])
							if !leanIdentRest(r2) {
								break
							}
							i += w2
						}
					}
					if i+1 < len(text) && text[i] == '.' {
						next, _ := utf8.DecodeRuneInString(text[i+1:])
						if leanIdentStart(next) || next == '«' {
							i++
							continue
						}
					}
					break
				}
				out = append(out, tok{at: at, end: i, line: line, kind: tokName, dot: dot, attr: attr > 0})
				continue
			}
			if r >= '0' && r <= '9' {
				at := i
				for i < len(text) && (isASCIIAlnum(text[i]) || (text[i] == '.' && i+1 < len(text) && text[i+1] >= '0' && text[i+1] <= '9')) {
					i++
				}
				out = append(out, tok{at: at, end: i, line: line, kind: tokNumber})
				continue
			}
			n := w
			for _, s := range leanSymbols {
				if strings.HasPrefix(text[i:], s) {
					n = len(s)
					break
				}
			}
			sym := text[i : i+n]
			switch {
			case sym == "@[":
				attr++
			case attr > 0 && sym == "[":
				attr++
			case attr > 0 && sym == "]":
				attr--
			}
			out = append(out, tok{at: i, end: i + n, line: line, kind: tokSymbol, attr: attr > 0 || sym == "]"})
			i += n
		}
	}
	return out
}

func isASCIIAlnum(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_'
}

// charLiteral is the length of the Lean character literal at text[i], as 'a' or '\n', or 0 where a quote there isn't
// one: a prime ends a name, h'.
func charLiteral(text string, i int) int {
	if r := runeBefore(text, i); r >= 0 && leanIdentRest(r) {
		return 0
	}
	j := i + 1
	if j < len(text) && text[j] == '\\' {
		j += 2
	} else if j < len(text) {
		_, w := utf8.DecodeRuneInString(text[j:])
		j += w
	}
	if j < len(text) && text[j] == '\'' && text[i+1] != '\n' {
		return j + 1 - i
	}
	return 0
}

// pyTokens reads Python code: # comments, strings with their prefixes and triple quotes, and the end of each logical
// line, which brackets and a backslash carry on.
func pyTokens(text string) []tok {
	var out []tok
	line, depth := 1, 0
	for i := 0; i < len(text); {
		c := text[i]
		switch {
		case c == '\n':
			if depth == 0 && (len(out) == 0 || out[len(out)-1].kind != tokNewline) {
				out = append(out, tok{at: i, end: i, line: line, kind: tokNewline})
			}
			line++
			i++
		case c == '\\' && i+1 < len(text) && text[i+1] == '\n':
			line++
			i += 2
		case c == ' ' || c == '\t' || c == '\r' || c == '\f':
			i++
		case c == '#':
			for i < len(text) && text[i] != '\n' {
				i++
			}
		default:
			if n := pyStringAt(text, i); n > 0 {
				out = append(out, tok{at: i, end: i + n, line: line, kind: tokString})
				line += strings.Count(text[i:i+n], "\n")
				i += n
				continue
			}
			r, w := utf8.DecodeRuneInString(text[i:])
			if pyIdentStart(r) {
				at := i
				for {
					for i < len(text) {
						r2, w2 := utf8.DecodeRuneInString(text[i:])
						if !pyIdentRest(r2) {
							break
						}
						i += w2
					}
					if i+1 < len(text) && text[i] == '.' {
						if next, _ := utf8.DecodeRuneInString(text[i+1:]); pyIdentStart(next) {
							i++
							continue
						}
					}
					break
				}
				out = append(out, tok{at: at, end: i, line: line, kind: tokName})
				continue
			}
			if r >= '0' && r <= '9' {
				at := i
				for i < len(text) && (isASCIIAlnum(text[i]) || text[i] == '.') {
					i++
				}
				out = append(out, tok{at: at, end: i, line: line, kind: tokNumber})
				continue
			}
			n := w
			for _, s := range pySymbols {
				if strings.HasPrefix(text[i:], s) {
					n = len(s)
					break
				}
			}
			switch text[i : i+n] {
			case "(", "[", "{":
				depth++
			case ")", "]", "}":
				depth = max(depth-1, 0)
			}
			out = append(out, tok{at: i, end: i + n, line: line, kind: tokSymbol})
			i += n
		}
	}
	return out
}

// pyStringAt is the length of the Python string literal at text[i], with its prefix (r, b, f, u and their pairs), or
// 0 where none starts.
func pyStringAt(text string, i int) int {
	j := i
	for j < len(text) && j-i < 2 && strings.ContainsRune("rRbBuUfF", rune(text[j])) {
		j++
	}
	if j >= len(text) || (text[j] != '"' && text[j] != '\'') {
		return 0
	}
	if j > i && i > 0 {
		if r := runeBefore(text, i); r >= 0 && pyIdentRest(r) {
			return 0
		}
	}
	q := text[j : j+1]
	if strings.HasPrefix(text[j:], q+q+q) {
		for k := j + 3; ; {
			e := strings.Index(text[k:], q+q+q)
			if e < 0 {
				return len(text) - i
			}
			if !escaped(text, k+e) {
				return k + e + 3 - i
			}
			k += e + 1
		}
	}
	k := j + 1
	for k < len(text) && text[k] != q[0] && text[k] != '\n' {
		if text[k] == '\\' {
			k++
		}
		k++
	}
	return min(k+1, len(text)) - i
}

// escaped reports whether text[i] follows an odd run of backslashes.
func escaped(text string, i int) bool {
	n := 0
	for i-1-n >= 0 && text[i-1-n] == '\\' {
		n++
	}
	return n%2 == 1
}

// leanCommandLine is a Lean line whose words name scopes, not things declared: namespace, section, end, variable,
// universe and the like.
var leanCommandLine = regexp.MustCompile(`^(?:namespace|section|end|variables?|universe|mutual|set_option|noncomputable\s+section)\b`)

// leanReserved are the words Lean reads as its own, which name nothing a file declares; leanKeywords adds the
// tactics, which a binder never names.
var leanReserved = setOf("theorem", "lemma", "def", "abbrev", "instance", "structure", "class", "inductive", "axiom",
	"opaque", "example", "irreducible_def", "alias", "private", "protected", "noncomputable", "partial", "unsafe",
	"nonrec", "scoped", "local", "public", "meta", "namespace", "section", "end", "open", "variable", "variables",
	"universe", "import", "where", "with", "fun", "match", "if", "then", "else", "do", "let", "have", "show", "from",
	"by", "at", "in", "calc", "deriving", "extends", "mutual", "termination_by", "decreasing_by", "notation", "infix",
	"infixl", "infixr", "prefix", "postfix", "macro", "syntax", "macro_rules", "elab", "attribute", "set_option",
	"Type", "Sort", "Prop", "forall", "exists", "this", "using", "suffices", "hiding", "renaming", "sorry")

var leanKeywords = setOf("theorem", "lemma", "def", "abbrev", "instance", "structure", "class", "inductive", "axiom",
	"opaque", "example", "irreducible_def", "alias", "private", "protected", "noncomputable", "partial", "unsafe",
	"nonrec", "scoped", "local", "public", "meta", "namespace", "section", "end", "open", "variable", "variables",
	"universe", "import", "where", "with", "fun", "match", "if", "then", "else", "do", "let", "have", "show", "from",
	"by", "at", "in", "calc", "deriving", "extends", "mutual", "termination_by", "decreasing_by", "notation", "infix",
	"infixl", "infixr", "prefix", "postfix", "macro", "syntax", "macro_rules", "elab", "attribute", "set_option",
	"exact", "apply", "intro", "intros", "rintro", "obtain", "rcases", "cases", "induction", "simp", "simpa", "rw",
	"rwa", "refine", "use", "constructor", "omega", "linarith", "nlinarith", "positivity", "norm_num", "ring",
	"ring_nf", "field_simp", "push_cast", "exact_mod_cast", "aesop", "decide", "trivial", "rfl", "sorry", "using",
	"suffices", "haveI", "letI", "set", "generalize", "specialize", "unfold", "change", "conv", "ext", "funext",
	"by_contra", "by_cases", "contrapose", "push_neg", "exfalso", "left", "right", "split", "next", "case", "all_goals",
	"any_goals", "first", "try", "repeat", "classical", "gcongr", "bound", "norm_cast", "choose", "lift", "rename_i",
	"Type", "Sort", "Prop", "forall", "exists", "this", "for", "return", "unless", "mut", "fun_prop", "continuity",
	"measurability", "tauto", "subst", "symm", "trans", "congr", "convert", "filter_upwards", "interval_cases",
	"fin_cases", "nth_rewrite", "nth_rw", "rw_mod_cast", "simp_all", "simp_rw", "dsimp", "infer_instance", "exacts",
	"refine'", "cases'", "induction'", "rintros", "replace", "clear", "revert", "wlog", "native_decide", "zify",
	"qify", "lia", "abel", "group", "noncomm_ring", "module", "polyrith", "hint", "says", "calc_tac", "hiding", "renaming")

// pyKeywords likewise for Python, with its built-in names, which a file's own code doesn't declare.
var pyKeywords = setOf("False", "None", "True", "and", "as", "assert", "async", "await", "break", "class", "continue",
	"def", "del", "elif", "else", "except", "finally", "for", "from", "global", "if", "import", "in", "is", "lambda",
	"nonlocal", "not", "or", "pass", "raise", "return", "try", "while", "with", "yield", "match", "case", "print",
	"len", "range", "int", "float", "str", "list", "dict", "set", "tuple", "bool", "min", "max", "sum", "abs", "open",
	"sorted", "enumerate", "zip", "map", "filter", "isinstance", "super", "object", "type", "any", "all", "round",
	"repr", "iter", "next", "reversed", "divmod", "pow", "hash", "id", "input", "format", "vars", "getattr",
	"setattr", "hasattr", "Exception", "ValueError", "TypeError", "KeyError", "IndexError", "RuntimeError",
	"StopIteration", "NotImplementedError", "AssertionError", "frozenset", "bytes", "chr", "ord", "hex", "bin")

func setOf(words ...string) map[string]bool {
	m := make(map[string]bool, len(words))
	for _, w := range words {
		m[w] = true
	}
	return m
}

// tokText is a token's text.
func tokText(text string, t tok) string { return text[t.at:t.end] }

// local is a name a declaration binds: where it first does, and the head of the type its binder writes, as IsSidon
// in (hS : IsSidon S), which a field of it is read from.
type local struct {
	at  int
	typ string
}

// leanQuantifiers are the binders that take names up to a comma: ∀ x y, ∃ x ∈ s, ∑ i ∈ range n, and the like.
var leanQuantifiers = setOf("∀", "∃", "∃!", "Π", "Σ", "∑", "∏", "⋃", "⋂", "⨆", "⨅", "∫", "∮", "⨁", "∐")

// leanLocals are the names a Lean declaration binds and where each first does: its header's binders, and in its body
// fun, ∀ and ∃ binders, match arms, set-builder braces and the names tactics such as intro, obtain, rcases, have and
// set give. A name bound in one branch is taken as bound for the rest of the declaration, so a link is never drawn
// to a declaration a local name hides. name is where the header's name ends. Each token read is a step of m's.
func leanLocals(m *meter, text string, toks []tok, nameEnd int) map[string]local {
	out := map[string]local{}
	word := func(i int) string {
		if i >= 0 && i < len(toks) && toks[i].kind == tokName && !toks[i].dot {
			return tokText(text, toks[i])
		}
		return ""
	}
	sym := func(i int) string {
		if i >= 0 && i < len(toks) && toks[i].kind == tokSymbol {
			return tokText(text, toks[i])
		}
		return ""
	}
	bind := func(i int, typ string) {
		name := word(i)
		if name == "" || name == "_" || strings.Contains(name, ".") || leanKeywords[name] {
			return
		}
		if _, ok := out[name]; !ok {
			out[name] = local{toks[i].at, typ}
		}
	}
	// typeHead is the name a type starting at token i heads, as Finset in Finset ℕ.
	typeHead := func(i int) string {
		for ; i < len(toks) && m.spend(4); i++ {
			if s := sym(i); s == "(" || s == "@" || s == "↑" {
				continue
			}
			return word(i)
		}
		return ""
	}
	open := func(s string) bool { return s == "(" || s == "{" || s == "[" || s == "⦃" || s == "⟨" || s == "{{" }
	shut := func(s string) bool { return s == ")" || s == "}" || s == "]" || s == "⦄" || s == "⟩" }
	// names binds the names of binders from token i until stop: every name but those in a group's type, after its
	// colon, and those after a binder predicate (∈, ≤) at the top.
	var typed []bool // by depth, whether the group open there is past its colon
	names := func(i int, stop func(j, depth int) bool, quant bool) int {
		depth := 0
		typed = append(typed[:0], false)
		done := false
		for ; i < len(toks); i++ {
			if !m.spend(4) {
				return len(toks)
			}
			s := sym(i)
			if stop(i, depth) {
				return i
			}
			switch {
			case open(s):
				if depth++; depth == len(typed) {
					typed = append(typed, false)
				}
				typed[depth] = false
			case shut(s):
				typed[depth] = false
				depth = max(depth-1, 0)
			case s == ":" && depth > 0:
				typed[depth] = true
			case s == ":" || (quant && depth == 0 && s != "" && s != ","):
				done = true
			case toks[i].kind == tokName && !typed[depth] && !(depth == 0 && done):
				typ := ""
				if j := i + 1; depth > 0 {
					for j < len(toks) && word(j) != "" && m.spend(4) {
						j++
					}
					if sym(j) == ":" {
						typ = typeHead(j + 1)
					}
				}
				bind(i, typ)
			}
		}
		return i
	}
	sameLine := func(i int) func(j, depth int) bool {
		line := toks[i].line
		return func(j, depth int) bool {
			s := sym(j)
			return toks[j].line != line || (depth == 0 && (s == ";" || s == "<;>" || s == "=>" || s == ":" || s == ":=")) ||
				word(j) == "using" || word(j) == "at" || word(j) == "with"
		}
	}
	afterWith := func(i int) {
		for j := i + 1; j < len(toks) && toks[j].line == toks[i].line && m.spend(4); j++ {
			if word(j) == "with" {
				names(j+1, func(k, depth int) bool { return toks[k].line != toks[i].line || sym(k) == ";" || sym(k) == "<;>" }, false)
				return
			}
		}
	}
	// The header's binders: each group at its top level, (x y : α), {n : ℕ}, [inst : C].
	i := 0
	for i < len(toks) && toks[i].end <= nameEnd {
		i++
	}
	for depth := 0; i < len(toks) && m.spend(4); i++ {
		s := sym(i)
		if depth == 0 && (s == ":" || s == ":=" || s == "|" || word(i) == "where") {
			break
		}
		if open(s) {
			if depth == 0 {
				j := i + 1
				for word(j) != "" && m.spend(4) {
					j++
				}
				if j > i+1 && (sym(j) == ":" || shut(sym(j))) {
					typ := ""
					if sym(j) == ":" {
						typ = typeHead(j + 1)
					}
					for k := i + 1; k < j; k++ {
						bind(k, typ)
					}
				}
			}
			depth++
		} else if shut(s) {
			depth = max(depth-1, 0)
		}
	}
	for i := 0; i < len(toks) && m.spend(4); i++ {
		w, s := word(i), sym(i)
		switch {
		case w == "fun" || s == "λ":
			names(i+1, func(j, depth int) bool { return depth == 0 && (sym(j) == "=>" || sym(j) == "↦") }, false)
		case leanQuantifiers[s] || w == "forall" || w == "exists":
			names(i+1, func(j, depth int) bool { return depth == 0 && sym(j) == "," }, true)
		case s == "{" && word(i+1) != "" && (sym(i+2) == "|" || sym(i+2) == ":" || sym(i+2) == "∈"):
			bind(i+1, "")
		case w == "intro" || w == "intros" || w == "rintro" || w == "rintros" || w == "rename_i" || w == "ext" ||
			w == "funext" || w == "choose" || w == "next" || w == "by_contra" || w == "by_contra!" || w == "by_contra'":
			names(i+1, sameLine(i), false)
		case w == "obtain":
			names(i+1, func(j, depth int) bool {
				return toks[j].line != toks[i].line || (depth == 0 && (sym(j) == ":=" || sym(j) == ":"))
			}, false)
		case w == "rcases" || w == "cases'" || w == "induction'" || w == "lift" || w == "cases" || w == "induction":
			afterWith(i)
		case w == "set":
			bind(i+1, "")
			afterWith(i)
		case w == "generalize":
			if sym(i+2) == ":" {
				bind(i+1, "")
			}
			for j := i + 1; j < len(toks) && toks[j].line == toks[i].line && m.spend(4); j++ {
				if sym(j) == "=" {
					bind(j+1, "")
				}
			}
		case w == "have" || w == "haveI" || w == "let" || w == "letI" || w == "suffices" || w == "by_cases" ||
			w == "replace" || w == "if":
			switch {
			case sym(i+1) == ":" || sym(i+1) == ":=":
				if w == "have" || w == "suffices" {
					if _, ok := out["this"]; !ok {
						out["this"] = local{toks[i].at, ""}
					}
				}
			case sym(i+1) == "⟨":
				names(i+1, func(j, depth int) bool { return depth == 0 && j > i+1 }, false)
			case word(i+1) != "" && (w != "if" || sym(i+2) == ":"):
				typ := ""
				if sym(i+2) == ":" {
					typ = typeHead(i + 3)
				}
				bind(i+1, typ)
				// let f (x : ℕ) := ... binds x for its body.
				if open(sym(i + 2)) {
					names(i+2, func(j, depth int) bool { return depth == 0 && (sym(j) == ":" || sym(j) == ":=") }, false)
				}
			}
		case s == "|" && (i == 0 || toks[i-1].line != toks[i].line || word(i-1) == "with" || word(i-1) == "fun"):
			// A match arm: | succ n ih => binds n and ih; a constructor applied to more is no name it binds.
			first := i + 1
			skipFirst := word(first) != "" && (word(first+1) != "" || open(sym(first+1)) || sym(first+1) == "_")
			for j := first; j < len(toks) && m.spend(4); j++ {
				if sym(j) == "=>" || (toks[j].line != toks[i].line && j > first) {
					break
				}
				if j == first && skipFirst {
					continue
				}
				if word(j) != "" && sym(j-1) != "." {
					bind(j, "")
				}
			}
		}
	}
	return out
}

// pyLocals are the names a Python function binds, which hide the file's declarations and imports everywhere in it:
// its parameters, the targets of its assignments, for loops, with and except, lambda's parameters and :=, but those
// its global statements name.
func pyLocals(m *meter, text string, toks []tok) map[string]bool {
	out := map[string]bool{}
	global := map[string]bool{}
	word := func(i int) string {
		if i >= 0 && i < len(toks) && toks[i].kind == tokName {
			return tokText(text, toks[i])
		}
		return ""
	}
	sym := func(i int) string {
		if i >= 0 && i < len(toks) && toks[i].kind == tokSymbol {
			return tokText(text, toks[i])
		}
		return ""
	}
	plain := func(i int) bool {
		w := word(i)
		return w != "" && !strings.Contains(w, ".") && !pyKeywords[w] && sym(i+1) != "[" && sym(i+1) != "(" && sym(i+1) != "."
	}
	// The parameters: names in a name's place in the def's parentheses, not those of annotations and defaults.
	i := 0
	for i < len(toks) && sym(i) != "(" {
		i++
	}
	depth, inName := 0, true
	for ; i < len(toks); i++ {
		switch s := sym(i); {
		case s == "(" || s == "[" || s == "{":
			depth++
			if depth == 1 {
				inName = true
			}
		case s == ")" || s == "]" || s == "}":
			depth--
		case depth == 1 && s == ",":
			inName = true
		case depth == 1 && (s == ":" || s == "="):
			inName = false
		case depth == 1 && inName && word(i) != "":
			out[word(i)] = true
			inName = false
		}
		if depth == 0 {
			break
		}
	}
	// Each logical line's bindings.
	for start := i; start < len(toks); {
		end := start
		for end < len(toks) && toks[end].kind != tokNewline {
			end++
		}
		if !m.spend(3 * (end - start + 1)) {
			break
		}
		first := word(start)
		if first != "import" && first != "from" && first != "def" && first != "class" {
			lastEq, colon, d := -1, -1, 0
			for j := start; j < end; j++ {
				switch s := sym(j); {
				case s == "(" || s == "[" || s == "{":
					d++
				case s == ")" || s == "]" || s == "}":
					d--
				case d == 0 && s == ":" && colon < 0 && lastEq < 0:
					colon = j
				case d == 0 && (s == "=" || (len(s) == 2 && s[1] == '=' && s != "==" && s != "!=" && s != "<=" && s != ">=") || len(s) == 3 && s[2] == '='):
					lastEq = j
				}
			}
			if lastEq >= 0 {
				upto := lastEq
				if colon >= 0 && colon < lastEq {
					upto = colon
				}
				for j := start; j < upto; j++ {
					if plain(j) {
						out[word(j)] = true
					}
				}
			} else if colon == start+1 && plain(start) {
				out[word(start)] = true // an annotation alone: x: int
			}
		}
		for j := start; j < end; j++ {
			switch word(j) {
			case "for":
				for k := j + 1; k < end && word(k) != "in" && m.spend(4); k++ {
					if plain(k) {
						out[word(k)] = true
					}
				}
			case "as":
				if first != "import" && first != "from" && plain(j+1) {
					out[word(j+1)] = true
				}
			case "lambda":
				for k, def := j+1, false; k < end && sym(k) != ":" && m.spend(4); k++ {
					switch {
					case sym(k) == ",":
						def = false
					case sym(k) == "=":
						def = true
					case !def && plain(k):
						out[word(k)] = true
					}
				}
			case "global":
				for k := j + 1; k < end && m.spend(4); k++ {
					if w := word(k); w != "" {
						global[w] = true
					}
				}
			}
			if sym(j+1) == ":=" && plain(j) {
				out[word(j)] = true
			}
		}
		start = end + 1
	}
	for g := range global {
		delete(out, g)
	}
	return out
}

// leanSignature is a declaration's statement as its header writes it, from its keyword to the := or where that ends
// it, its lines kept and their common indent taken off.
func leanSignature(text string, toks []tok, from, to int) string {
	end := to
	depth := 0
	for _, t := range toks {
		if t.at < from {
			continue
		}
		if t.at >= to {
			break
		}
		s := ""
		if t.kind == tokSymbol {
			s = tokText(text, t)
		}
		switch {
		case s == "(" || s == "{" || s == "[" || s == "⦃" || s == "⟨":
			depth++
		case s == ")" || s == "}" || s == "]" || s == "⦄" || s == "⟩":
			depth = max(depth-1, 0)
		}
		if depth == 0 && (s == ":=" || (s == "|" && t.at > from && lineStartsAt(text, t.at)) || (t.kind == tokName && tokText(text, t) == "where")) {
			end = t.at
			break
		}
	}
	return clipLines(text[from:end], 12, 800)
}

// lineStartsAt reports whether only spaces come before text[i] on its line.
func lineStartsAt(text string, i int) bool {
	for j := i - 1; j >= 0; j-- {
		switch text[j] {
		case '\n':
			return true
		case ' ', '\t':
		default:
			return false
		}
	}
	return true
}

// pySignature is a function's or class's header, from def or class to the colon that ends it.
func pySignature(text string, toks []tok, from, to int) string {
	depth := 0
	for _, t := range toks {
		if t.at < from || t.kind != tokSymbol {
			continue
		}
		if t.at >= to {
			break
		}
		switch tokText(text, t) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ":":
			if depth == 0 {
				return clipLines(text[from:t.end], 12, 800)
			}
		}
	}
	return clipLines(text[from:to], 2, 800)
}

// clipLines is text trimmed, its lines' common indent past the first taken off, at most n lines and about max bytes.
func clipLines(text string, n, max int) string {
	lines := strings.Split(strings.TrimRight(text, " \t\r\n"), "\n")
	if len(lines) > n {
		lines = append(lines[:n], "…")
	}
	indent := -1
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		k := len(l) - len(strings.TrimLeft(l, " \t"))
		if indent < 0 || k < indent {
			indent = k
		}
	}
	for i := 1; i < len(lines); i++ {
		if indent > 0 && len(lines[i]) >= indent {
			lines[i] = "  " + lines[i][indent:]
		}
		lines[i] = strings.TrimRight(lines[i], " \t\r")
	}
	out := strings.TrimSpace(strings.Join(lines, "\n"))
	return clip(out, max)
}

// leanDoc is the doc comment /-- … -/ a declaration's first lines hold, its text alone.
func leanDoc(text string, from, to int) string {
	at := strings.Index(text[from:to], "/--")
	if at < 0 {
		return ""
	}
	body := text[from+at+3 : to]
	if e := strings.Index(body, "-/"); e >= 0 {
		body = body[:e]
	}
	return docText(body)
}

// pyDoc is a function's or class's docstring: the string its body starts with.
func pyDoc(text string, toks []tok, from, to int) string {
	depth := 0
	for k, t := range toks {
		if t.at < from || t.at >= to || t.kind != tokSymbol {
			continue
		}
		switch tokText(text, t) {
		case "(", "[", "{":
			depth++
		case ")", "]", "}":
			depth--
		case ":":
			if depth != 0 {
				continue
			}
			j := k + 1
			for j < len(toks) && toks[j].kind == tokNewline {
				j++
			}
			if j >= len(toks) || toks[j].kind != tokString || toks[j].at >= to {
				return ""
			}
			s := tokText(text, toks[j])
			s = strings.TrimLeft(s, "rRbBuUfF")
			for _, q := range []string{`"""`, "'''", `"`, "'"} {
				if strings.HasPrefix(s, q) && strings.HasSuffix(s, q) && len(s) >= 2*len(q) {
					return docText(s[len(q) : len(s)-len(q)])
				}
			}
			return ""
		}
	}
	return ""
}

// docText is a doc comment's text with its lines' common indent taken off, at most about 2,000 bytes.
func docText(body string) string {
	lines := strings.Split(strings.Trim(body, "\n"), "\n")
	indent := -1
	for _, l := range lines[1:] {
		if strings.TrimSpace(l) == "" {
			continue
		}
		k := len(l) - len(strings.TrimLeft(l, " \t"))
		if indent < 0 || k < indent {
			indent = k
		}
	}
	for i := range lines {
		l := strings.TrimRight(lines[i], " \t\r")
		if i == 0 {
			l = strings.TrimLeft(l, " \t")
		} else if indent > 0 && len(l) >= indent {
			l = l[indent:]
		}
		lines[i] = l
	}
	return clip(strings.TrimSpace(strings.Join(lines, "\n")), 2000)
}
