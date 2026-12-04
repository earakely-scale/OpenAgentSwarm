package index

import (
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// latinBase takes the Latin letters with diacritics, U+00C0 to U+017F, to the ASCII letters they are written from:
// "-" keeps the letter as it is.
var latinBase = func() []string {
	t := strings.Fields(
		"a a a a a a ae c e e e e i i i i d n o o o o o - o u u u u y - ss " +
			"a a a a a a ae c e e e e i i i i d n o o o o o - o u u u u y - y " +
			"a a a a a a c c c c c c c c d d d d e e e e e e e e e e g g g g " +
			"g g g g h h h h i i i i i i i i i i ij ij j j k k k l l l l l l l " +
			"l l l n n n n n n n n n o o o o o o oe oe r r r r r r s s s s s s " +
			"s s t t t t t t u u u u u u u u u u u u w w y y y z z z z z z s")
	if len(t) != 0x180-0xC0 {
		panic("latinBase has the wrong length")
	}
	return t
}()

// foldRune appends r as matching reads it: in lower case, and a Latin letter with diacritics as its base letters.
func foldRune(dst []byte, r rune) []byte {
	if r >= 0xC0 && r < 0x180 {
		if b := latinBase[r-0xC0]; b != "-" {
			return append(dst, b...)
		}
	}
	return utf8.AppendRune(dst, unicode.ToLower(r))
}

// folded is a text as matching reads it, with where its offsets part from the original's: after each character whose
// folded form is longer or shorter than it (ő folds to o), the offset in each. Between two such points the texts run
// byte for byte, so most text, Lean's symbols included, needs none.
type folded struct {
	b     []byte
	marks []shift
}

type shift struct{ at, orig int }

// fold folds s into f's buffers, which it reuses. Invalid UTF-8 folds to U+FFFD.
func (f *folded) fold(s string) {
	f.b, f.marks = slices.Grow(f.b[:0], len(s)), f.marks[:0]
	for i := 0; i < len(s); {
		if j := asciiRun(s, i); j > i {
			at := len(f.b)
			f.b = append(f.b, s[i:j]...)
			for k, c := range f.b[at:] {
				if 'A' <= c && c <= 'Z' {
					f.b[at+k] = c + 'a' - 'A'
				}
			}
			i = j
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		before := len(f.b)
		f.b = foldRune(f.b, r)
		i += n
		if len(f.b)-before != n {
			f.marks = append(f.marks, shift{len(f.b), i})
		}
	}
}

// asciiRun is where the run of ASCII bytes from i ends.
func asciiRun(s string, i int) int {
	for i < len(s) && s[i] < utf8.RuneSelf {
		i++
	}
	return i
}

// at is where offset i of the folded text falls in the original.
func (f *folded) at(i int) int {
	k := sort.Search(len(f.marks), func(k int) bool { return f.marks[k].at > i }) - 1
	if k < 0 {
		return i
	}
	return f.marks[k].orig + i - f.marks[k].at
}

// from is where byte o of the original, at a character, falls in the folded text.
func (f *folded) from(o int) int {
	k := sort.Search(len(f.marks), func(k int) bool { return f.marks[k].orig > o }) - 1
	if k < 0 {
		return o
	}
	return f.marks[k].at + o - f.marks[k].orig
}

// orig maps a range of the folded text back to the original's bytes.
func (f *folded) orig(s string, i, j int) (int, int) {
	return f.at(i), min(f.at(j), len(s))
}

// foldString is s folded, for a query.
func foldString(s string) string {
	var f folded
	f.fold(s)
	return string(f.b)
}

// isIdent reports whether r can be part of a name: letters, digits, underscores and Lean's subscripts and primes.
// It is the same in every language, since the index's tokens and a query's are read alike.
func isIdent(r rune) bool {
	return r == '_' || r == '\'' || unicode.IsLetter(r) || unicode.IsDigit(r) || (r >= 0x2080 && r <= 0x209C) ||
		(r >= 0x1D62 && r <= 0x1D6A)
}

// identIn is isIdent as a language's names use it: only Lean writes primes in names (as h'), so elsewhere a quote
// around a word bounds it.
func identIn(lang string, r rune) bool {
	return isIdent(r) && (r != '\'' || lang == "lean")
}

// tokens calls f with each name-like run of a folded text: what the index's dictionary holds.
func tokens(b []byte, f func(tok []byte)) {
	start := -1
	for i := 0; i < len(b); {
		r, n := rune(b[i]), 1
		if r >= utf8.RuneSelf {
			r, n = utf8.DecodeRune(b[i:])
		}
		if isIdent(r) {
			if start < 0 {
				start = i
			}
		} else if start >= 0 {
			f(b[start:i])
			start = -1
		}
		i += n
	}
	if start >= 0 {
		f(b[start:])
	}
}

// Match classes, best first.
const (
	matchPartial = iota + 1
	matchWord
	matchExact
	matchDefinition
)

var matchNames = [...]string{"", "partial", "word", "exact", "definition"}

func runeBefore(s string, i int) rune {
	if i <= 0 {
		return -1
	}
	r, _ := utf8.DecodeLastRuneInString(s[:i])
	return r
}

func runeAt(s string, i int) rune {
	if i >= len(s) {
		return -1
	}
	r, _ := utf8.DecodeRuneInString(s[i:])
	return r
}

// partBreak reports whether a name breaks into parts between a and b: at an underscore, where lower case meets
// upper (isSidon), or where letters meet digits (Erdos30).
func partBreak(a, b rune) bool {
	switch {
	case a == '_' || b == '_':
		return true
	case unicode.IsLower(a) && unicode.IsUpper(b):
		return true
	case unicode.IsLetter(a) && unicode.IsDigit(b), unicode.IsDigit(a) && unicode.IsLetter(b):
		return true
	}
	return false
}

// classify says how a match at s[i:j] sits among the names around it: the whole name (exact; a dotted name's part
// counts, as Lean reads Erdos30.h), whole parts of one (word: sidon in isSidon_card), or inside a part (partial).
func classify(lang, s string, i, j int) int {
	first, last := runeAt(s, i), runeBefore(s, j)
	prev, next := runeBefore(s, i), runeAt(s, j)
	leftExact := !identIn(lang, first) || prev < 0 || !identIn(lang, prev)
	rightExact := !identIn(lang, last) || next < 0 || !identIn(lang, next)
	if leftExact && rightExact {
		return matchExact
	}
	leftWord := leftExact || partBreak(prev, first)
	rightWord := rightExact || partBreak(last, next)
	if leftWord && rightWord {
		return matchWord
	}
	return matchPartial
}

// utf16Len is how many UTF-16 code units s takes, as JavaScript counts a string.
func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}
