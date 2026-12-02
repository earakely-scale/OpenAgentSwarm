package index

import (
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

// folded is a text as matching reads it, with where each of its bytes came from in the original when the two differ
// in length; at is nil for ASCII text, which folds byte for byte.
type folded struct {
	b  []byte
	at []int32
}

// fold folds s into f's buffers, which it reuses. Invalid UTF-8 folds to U+FFFD, mapped to the byte it replaced.
func (f *folded) fold(s string) {
	f.b, f.at = f.b[:0], f.at[:0]
	ascii := true
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		for i := 0; i < len(s); i++ {
			c := s[i]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			f.b = append(f.b, c)
		}
		f.at = nil
		return
	}
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		before := len(f.b)
		f.b = foldRune(f.b, r)
		for k := before; k < len(f.b); k++ {
			f.at = append(f.at, int32(i))
		}
		i += n
	}
	if f.at == nil {
		f.at = []int32{}
	}
}

// orig maps a range of the folded text back to the original's bytes.
func (f *folded) orig(s string, i, j int) (int, int) {
	if f.at == nil {
		return i, j
	}
	start := int(f.at[i])
	if j >= len(f.at) {
		return start, len(s)
	}
	last := int(f.at[j-1])
	_, n := utf8.DecodeRuneInString(s[last:])
	return start, max(int(f.at[j]), last+n)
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
