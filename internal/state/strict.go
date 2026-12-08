package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"strings"
	"sync"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Rules 1 to 3 read an action, and the JSON text in a change's value, as Go's encoding/json reads it into a struct:
// a key names a field up to case (the Kelvin sign and the long s included), the last of several such keys wins, and a
// value may have text after its first JSON value. Rules 4 reads both by their fields' exact names (docs/rules-4.md).

var (
	unmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	stringType      = reflect.TypeFor[string]()
	jsonFieldsOf    sync.Map
)

// read decodes the entry's action into v: as encoding/json does under rules 1 to 3, and by exact names (readAction)
// under rules 4.
func (s *State) read(act proto.Action, v any) error {
	if s.RulesIn() < 4 {
		return act.Decode(v)
	}
	return readAction(act, v)
}

// readAction decodes a rules-4 action into v. A key that names one of v's fields, or `oas`, only up to case, or that
// an object repeats, refuses it, as does a value of the wrong type; a key that names no field is ignored. The errors
// name the kind and the top-level field rather than carry encoding/json's text, which changes between Go releases.
func readAction(act proto.Action, v any) error {
	if err := readExact(act.Raw, v, true, false); err != nil {
		return fmt.Errorf("%s: %w", act.Kind, err)
	}
	return nil
}

// readValue decodes a rules-4 change's value, a JSON text, into v: one JSON value with only white space around it,
// read by exact names as readAction reads an action, where a key that names no field also refuses it.
func readValue(text string, v any) error {
	if !json.Valid([]byte(text)) {
		return errors.New("the value isn't one JSON value with only white space around it")
	}
	return readExact([]byte(text), v, false, true)
}

func readExact(raw []byte, v any, action, known bool) error {
	t := reflect.TypeOf(v).Elem()
	w := &exactWalk{dec: json.NewDecoder(bytes.NewReader(raw)), action: action, known: known}
	w.dec.UseNumber()
	if err := w.value(t, 0); err != nil {
		return err
	}
	if json.Unmarshal(raw, v) == nil {
		return nil
	}
	var vals map[string]json.RawMessage
	if json.Unmarshal(raw, &vals) == nil {
		fields := jsonFields(t)
		for _, k := range w.order {
			if ft, ok := fields[k]; ok && json.Unmarshal(vals[k], reflect.New(ft).Interface()) != nil {
				return fmt.Errorf("%q holds a value of the wrong type or out of its range", k)
			}
		}
	}
	return errors.New("not a JSON object of its fields")
}

// jsonFields is the fields encoding/json decodes an object into a struct of type t by: each name and its type, a
// shallower field winning over an embedded struct's.
func jsonFields(t reflect.Type) map[string]reflect.Type {
	if f, ok := jsonFieldsOf.Load(t); ok {
		return f.(map[string]reflect.Type)
	}
	out, depth := map[string]reflect.Type{}, map[string]int{}
	var walk func(t reflect.Type, d int)
	walk = func(t reflect.Type, d int) {
		for i := range t.NumField() {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, _, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if ft.Kind() == reflect.Struct {
					walk(ft, d+1)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			if old, ok := depth[name]; ok && old <= d {
				continue
			}
			out[name], depth[name] = f.Type, d
		}
	}
	walk(t, 0)
	jsonFieldsOf.Store(t, out)
	return out
}

// exactWalk reads JSON tokens alongside the type they decode into, so it checks keys without decoding values.
type exactWalk struct {
	dec    *json.Decoder
	action bool     // the top-level object is an action, which also has `oas`
	known  bool     // a key that names no field refuses the text
	top    string   // the top-level field being read
	order  []string // the top-level fields, in the order the text gives them
}

func (w *exactWalk) fail(depth int, format string, args ...any) error {
	err := fmt.Errorf(format, args...)
	if depth > 0 {
		return fmt.Errorf("in %q, %w", w.top, err)
	}
	return err
}

func (w *exactWalk) value(t reflect.Type, depth int) error {
	for t != nil && t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	if t != nil && (t.Kind() == reflect.Interface || reflect.PointerTo(t).Implements(unmarshalerType)) {
		t = nil
	}
	tok, err := w.dec.Token()
	if err != nil {
		return err
	}
	switch tok {
	case json.Delim('['):
		var elem reflect.Type
		if t != nil && (t.Kind() == reflect.Slice || t.Kind() == reflect.Array) {
			elem = t.Elem()
		}
		for w.dec.More() {
			if err := w.value(elem, depth+1); err != nil {
				return err
			}
		}
	case json.Delim('{'):
		var fields map[string]reflect.Type
		var elem reflect.Type
		switch {
		case t == nil:
		case t.Kind() == reflect.Struct:
			fields = jsonFields(t)
			if depth == 0 && w.action {
				fields = maps.Clone(fields)
				fields["oas"] = stringType
			}
		case t.Kind() == reflect.Map:
			elem = t.Elem()
		}
		checked := fields != nil || elem != nil
		seen := map[string]bool{}
		for w.dec.More() {
			tok, err := w.dec.Token()
			if err != nil {
				return err
			}
			key := tok.(string)
			if depth == 0 {
				w.top = key
			}
			if checked && seen[key] {
				return w.fail(depth, "the key %q is given twice", key)
			}
			seen[key] = true
			next := elem
			if fields != nil {
				ft, ok := fields[key]
				if !ok {
					for name := range fields {
						if strings.EqualFold(key, name) {
							return w.fail(depth, "the key %q names the field %q only up to case", key, name)
						}
					}
					if w.known {
						return w.fail(depth, "no field %q", key)
					}
				} else if depth == 0 {
					w.order = append(w.order, key)
				}
				next = ft
			}
			if err := w.value(next, depth+1); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = w.dec.Token()
	return err
}
