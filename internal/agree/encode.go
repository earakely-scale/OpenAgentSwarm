package agree

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"unicode/utf8"

	"github.com/earakely-scale/OpenAgentSwarm/internal/proto"
)

// Encode is v in the one form that is hashed, signed, saved and sent. It is read back before anything of it goes out. If that
// gives something else, this seat stops here, before it signs for what it couldn't read after a restart.
func Encode[T any](v T) []byte {
	data, err := proto.Canonical(v)
	if err == nil {
		err = readsBack(v, data)
	}
	if err != nil {
		panic(fmt.Errorf("agree: %T can't be read back as it was written, so this seat signs nothing for it: %w", v, err))
	}
	return data
}

// readsBack checks that data says what v does. The canonical form rounds whole numbers above 2^53, and text that isn't valid
// UTF-8 is replaced, so equal bytes alone don't show that.
func readsBack[T any](v T, data []byte) error {
	back, err := Decode[T](data)
	if err != nil {
		return err
	}
	was, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if is, err := json.Marshal(back); err != nil || !bytes.Equal(was, is) {
		return errors.New("a number in it is rounded")
	}
	if !text(reflect.ValueOf(v)) {
		return errors.New("a text in it isn't valid UTF-8")
	}
	return nil
}

// text says whether every string in v that is written is valid UTF-8. Unexported fields aren't written, and may hold a key's bytes.
func text(v reflect.Value) bool {
	switch v.Kind() {
	case reflect.String:
		return utf8.ValidString(v.String())
	case reflect.Pointer:
		return v.IsNil() || text(v.Elem())
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() && !text(v.Field(i)) {
				return false
			}
		}
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return true
		}
		for i := range v.Len() {
			if !text(v.Index(i)) {
				return false
			}
		}
	case reflect.Map:
		for at := v.MapRange(); at.Next(); {
			if !text(at.Key()) || !text(at.Value()) {
				return false
			}
		}
	}
	return true
}

var errForm = errors.New("it isn't in its canonical form")

// Decode reads what Encode wrote, and refuses any other form of it: a field that it doesn't know, one that is there twice, or an
// empty one that is left out as a rule. So nothing is taken in two forms, of which one has another hash.
func Decode[T any](data []byte) (v T, err error) {
	if err := json.Unmarshal(data, &v); err != nil {
		return v, err
	}
	if again, err := proto.Canonical(v); err != nil || !bytes.Equal(again, data) {
		return v, errForm
	}
	return v, nil
}
