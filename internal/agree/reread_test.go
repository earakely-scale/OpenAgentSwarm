package agree

import (
	"encoding/json"
	"reflect"
	"testing"
)

// An empty list and none are the same once written and read, so they have to be the same to every hash and signature. Or else
// a seat refuses after a restart what it saved itself.
func TestTheSameOnceReadBack(t *testing.T) {
	same(t, "body", Body{})
	same(t, "proof", Proof{})
	same(t, "onward", Onward{})
	same(t, "note", Note{})
	same(t, "seats", []Seat{{}})
	for _, s := range []Signed{{}, {New: &Entry{}}} {
		lists(reflect.ValueOf(&s).Elem(), func(path string) {
			if string(reread(t, s).Statement(EpochName{})) != string(s.Statement(EpochName{})) {
				t.Errorf("a signature with no %s signs something else once read back", path)
			}
		})
	}
}

func same[T any](t *testing.T, kind string, v T) {
	lists(reflect.ValueOf(&v).Elem(), func(path string) {
		if hashOf(kind, reread(t, v)) != hashOf(kind, v) {
			data, _ := json.Marshal(v)
			t.Errorf("%s with an empty %s has another hash once read back: %s", kind, path, data)
		}
	})
}

// lists makes each list in v empty in turn, all but the one being none, and then all of them at once.
func lists(v reflect.Value, check func(path string)) {
	var all []reflect.Value
	var walk func(v reflect.Value, path string)
	walk = func(v reflect.Value, path string) {
		switch {
		case v.Kind() == reflect.Slice && v.Len() > 0:
			walk(v.Index(0), path)
		case v.Kind() == reflect.Slice && v.CanSet():
			all = append(all, v)
			v.Set(reflect.MakeSlice(v.Type(), 0, 0))
			check(path)
			v.SetZero()
		case v.Kind() == reflect.Struct:
			for i := range v.NumField() {
				walk(v.Field(i), path+"."+v.Type().Field(i).Name)
			}
		}
	}
	walk(v, "")
	for _, l := range all {
		l.Set(reflect.MakeSlice(l.Type(), 0, 0))
	}
	check("list at all")
}
