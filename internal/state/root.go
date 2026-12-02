package state

import (
	"crypto/sha256"
	"encoding/hex"
	"hash"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Root hashes the state's JCS form without building it in one piece: the members, tasks, proposals and
// repositories are each encoded with proto.Canonical once and kept until Apply changes them (see change.go), and
// the rest is encoded on every call. The bytes are exactly proto.Canonical(s)'s; the property test checks that after
// every entry of every generated log. Under rules 4 the root is a sparse Merkle map's instead (statemap.go), which
// follows the same marks.

type objKind int

const (
	byMember objKind = iota
	byTask
	byProposal
	byRepo
	byRecord
	nKinds
)

// rootCache holds, for each of the state's maps of objects, every entry's encoding ("key":value) and the keys in
// JCS order, and the sorted keys of the state's key map.
type rootCache struct {
	objs [nKinds]objCache
	keys []string  // the Keys map's keys in JCS order; nil to sort again
	smap *stateMap // the state map, once a Root ran under rules 4
}

type objCache struct {
	enc    map[string][]byte
	dirty  map[string]bool
	sorted []string // nil to sort again
}

func (c *rootCache) changed(k objKind, id string) {
	if c == nil {
		return
	}
	if c.smap != nil {
		c.smap.dirty[k][id] = true
	} else {
		c.objs[k].dirty[id] = true
	}
}

func (c *rootCache) added(k objKind, id string) {
	if c != nil {
		c.changed(k, id)
		c.objs[k].sorted = nil
	}
}

func (c *rootCache) keysChanged() {
	if c != nil {
		c.keys = nil
		if c.smap != nil {
			c.smap.keysDirty = true
		}
	}
}

// Root is the state root: the SHA-256 of the state's canonical JSON, or under rules 4 the root of the state map
// (statemap.go). It updates the state's cache of encodings, so it needs the same exclusive hold on the state as Apply
// (every caller already holds its swarm's or bridge's mutex).
func (s *State) Root() string {
	if s.cache == nil {
		s.cache = &rootCache{}
		for k := range s.cache.objs {
			s.cache.objs[k] = objCache{enc: map[string][]byte{}, dirty: map[string]bool{}}
		}
	}
	if s.mapped() {
		return s.mapRoot()
	}
	s.cache.smap = nil
	h := sha256.New()
	if !s.writeCanonical(h) {
		s.cache = nil
		c, err := proto.Canonical(s)
		if err != nil {
			panic(err)
		}
		h.Reset()
		h.Write(c)
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil))
}

// topField is one of State's JSON fields, in the order JCS writes them.
type topField struct {
	name      string
	index     int
	omitempty bool
	key       []byte // "name":
}

var topFields = func() []topField {
	var out []topField
	t := reflect.TypeOf(State{})
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		tag := f.Tag.Get("json")
		if !f.IsExported() || tag == "-" {
			continue
		}
		name, opts, _ := strings.Cut(tag, ",")
		if name == "" {
			name = f.Name
		}
		tf := topField{name: name, index: i, omitempty: strings.Contains(","+opts+",", ",omitempty,")}
		tf.key = append(appendString(nil, name), ':')
		out = append(out, tf)
	}
	sort.Slice(out, func(i, j int) bool { return jcsLess(out[i].name, out[j].name) })
	return out
}()

// writeCanonical writes the state's JCS form to h. It returns false, having written something else, if the state
// holds a map key it can't order the way JCS does without decoding it (none Apply makes: ids, keys and names are
// ASCII), so Root falls back to encoding the whole state.
func (s *State) writeCanonical(h hash.Hash) bool {
	v := reflect.ValueOf(s).Elem()
	var buf []byte
	h.Write([]byte{'{'})
	first := true
	for _, f := range topFields {
		fv := v.Field(f.index)
		if f.omitempty && emptyValue(fv) {
			continue
		}
		if !first {
			h.Write([]byte{','})
		}
		first = false
		h.Write(f.key)
		ok := true
		switch f.name {
		case "members":
			ok = writeObjects(h, &s.cache.objs[byMember], s.Members)
		case "tasks":
			ok = writeObjects(h, &s.cache.objs[byTask], s.Tasks)
		case "proposals":
			ok = writeObjects(h, &s.cache.objs[byProposal], s.Proposals)
		case "repos":
			ok = writeObjects(h, &s.cache.objs[byRepo], s.Repos)
		case "records":
			ok = writeObjects(h, &s.cache.objs[byRecord], s.Records)
		case "keys":
			ok = s.writeKeys(h)
		case "accepted_log":
			buf = appendAcceptLog(buf[:0], s.AcceptedLog)
			h.Write(buf)
		default:
			c, err := proto.Canonical(fv.Interface())
			if err != nil {
				panic(err)
			}
			h.Write(c)
		}
		if !ok {
			return false
		}
	}
	h.Write([]byte{'}'})
	return true
}

// emptyValue is encoding/json's test for omitempty.
func emptyValue(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.Array, reflect.Map, reflect.Slice, reflect.String:
		return v.Len() == 0
	case reflect.Bool:
		return !v.Bool()
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return v.Int() == 0
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		return v.Uint() == 0
	case reflect.Float32, reflect.Float64:
		return v.Float() == 0
	case reflect.Interface, reflect.Pointer:
		return v.IsNil()
	}
	return false
}

func writeObjects[T any](h hash.Hash, c *objCache, m map[string]*T) bool {
	if m == nil {
		h.Write([]byte("null"))
		return true
	}
	if c.sorted == nil || len(c.sorted) != len(m) {
		c.sorted = c.sorted[:0]
		for k := range m {
			if !ascii(k) {
				return false
			}
			c.sorted = append(c.sorted, k)
		}
		sort.Strings(c.sorted) // ASCII keys: byte order is JCS's UTF-16 order
		for k := range c.enc {
			if m[k] == nil {
				delete(c.enc, k)
			}
		}
	}
	h.Write([]byte{'{'})
	for i, k := range c.sorted {
		if i > 0 {
			h.Write([]byte{','})
		}
		enc := c.enc[k]
		if enc == nil || c.dirty[k] {
			o := m[k]
			var val []byte
			if o == nil {
				val = []byte("null")
			} else {
				var err error
				if val, err = proto.Canonical(o); err != nil {
					panic(err)
				}
			}
			enc = append(append(appendString(enc[:0], k), ':'), val...)
			c.enc[k] = enc
		}
		h.Write(enc)
	}
	h.Write([]byte{'}'})
	clear(c.dirty)
	return true
}

func (s *State) writeKeys(h hash.Hash) bool {
	if s.Keys == nil {
		h.Write([]byte("null"))
		return true
	}
	if s.cache.keys == nil || len(s.cache.keys) != len(s.Keys) {
		s.cache.keys = make([]string, 0, len(s.Keys))
		for k, v := range s.Keys {
			if !ascii(k) {
				return false
			}
			_ = v
			s.cache.keys = append(s.cache.keys, k)
		}
		sort.Strings(s.cache.keys)
	}
	buf := make([]byte, 0, 128)
	h.Write([]byte{'{'})
	for i, k := range s.cache.keys {
		buf = buf[:0]
		if i > 0 {
			buf = append(buf, ',')
		}
		buf = appendString(buf, k)
		buf = append(buf, ':')
		buf = appendString(buf, s.Keys[k])
		h.Write(buf)
	}
	h.Write([]byte{'}'})
	return true
}

// appendAcceptLog appends the JCS form of the accept log: each record's fields in key order.
func appendAcceptLog(b []byte, log []AcceptRecord) []byte {
	if log == nil {
		return append(b, "null"...)
	}
	b = append(b, '[')
	for i, a := range log {
		if i > 0 {
			b = append(b, ',')
		}
		b = append(b, `{"by":`...)
		b = appendString(b, a.By)
		b = append(b, `,"reviewer":`...)
		b = appendString(b, a.Reviewer)
		b = append(b, `,"reviewer_was_voter":`...)
		b = strconv.AppendBool(b, a.Voter)
		b = append(b, `,"round":`...)
		b = appendUint(b, a.Round)
		b = append(b, '}')
	}
	return append(b, ']')
}

// appendUint appends an integer as JCS writes it: exactly up to 2^53, and as the nearest double above.
func appendUint(b []byte, v uint64) []byte {
	if v <= 1<<53 {
		return strconv.AppendUint(b, v, 10)
	}
	c, err := proto.Canonical(v)
	if err != nil {
		panic(err)
	}
	return append(b, c...)
}

// appendString appends s as a JCS string, as proto.Canonical writes one: encoding/json first turns each byte of
// invalid UTF-8 into U+FFFD, and JCS escapes only the quote, the backslash and control characters.
func appendString(b []byte, s string) []byte {
	const hexDigits = "0123456789abcdef"
	b = append(b, '"')
	for i := 0; i < len(s); {
		c := s[i]
		if c < utf8.RuneSelf {
			switch c {
			case '"', '\\':
				b = append(b, '\\', c)
			case '\b':
				b = append(b, '\\', 'b')
			case '\f':
				b = append(b, '\\', 'f')
			case '\n':
				b = append(b, '\\', 'n')
			case '\r':
				b = append(b, '\\', 'r')
			case '\t':
				b = append(b, '\\', 't')
			default:
				if c < 0x20 {
					b = append(b, '\\', 'u', '0', '0', hexDigits[c>>4], hexDigits[c&0xf])
				} else {
					b = append(b, c)
				}
			}
			i++
			continue
		}
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size == 1 {
			b = append(b, "�"...)
		} else {
			b = append(b, s[i:i+size]...)
		}
		i += size
	}
	return append(b, '"')
}

func ascii(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// jcsLess orders object keys as JCS does, by their UTF-16 code units.
func jcsLess(a, b string) bool {
	x, y := utf16.Encode([]rune(a)), utf16.Encode([]rune(b))
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			return x[i] < y[i]
		}
	}
	return len(x) < len(y)
}
