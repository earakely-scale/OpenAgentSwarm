// Package filltest fills values of any type for tests, so that a test about how a type is written covers the fields that
// someone adds to it later.
package filltest

import (
	"encoding/json"
	"fmt"
	"reflect"
)

// Fill sets every exported field in v, a pointer, as next says, which gives a number below n. Lists and maps come out as
// none, as empty and with something in them. Numbers stay below 2^53, as the canonical form of JSON has no larger ones.
func Fill(v any, next func(n int) int) { fill(reflect.ValueOf(v).Elem(), next, 0) }

func fill(v reflect.Value, next func(n int) int, depth int) {
	if v.Kind() != reflect.Struct && !v.CanSet() {
		return
	}
	switch v.Kind() {
	case reflect.Struct:
		for i := range v.NumField() {
			if f := v.Type().Field(i); f.IsExported() || f.Anonymous {
				fill(v.Field(i), next, depth)
			}
		}
	case reflect.Pointer:
		if v.SetZero(); depth < 12 && next(2) == 1 {
			v.Set(reflect.New(v.Type().Elem()))
			fill(v.Elem(), next, depth+1)
			if e := v.Elem(); e.Kind() == reflect.Slice && e.IsNil() {
				v.SetZero() // reading null gives no pointer to a list that is none
			}
		}
	case reflect.Slice:
		n := next(4) - 1
		if v.SetZero(); n < 0 || depth >= 12 {
			return
		}
		v.Set(reflect.MakeSlice(v.Type(), n, n))
		for i := range n {
			fill(v.Index(i), next, depth+1)
		}
	case reflect.Array:
		one := next(4) // mostly the same everywhere, so that two hashes can be equal
		for i := range v.Len() {
			fill(v.Index(i), func(int) int { return one }, depth+1)
		}
	case reflect.Map:
		n := next(4) - 1
		if v.SetZero(); n < 0 || depth >= 12 {
			return
		}
		v.Set(reflect.MakeMap(v.Type()))
		for range n {
			key, to := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
			fill(key, next, depth+1)
			fill(to, next, depth+1)
			v.SetMapIndex(key, to)
		}
	case reflect.Bool:
		v.SetBool(next(2) == 1)
	case reflect.String:
		v.SetString([]string{"", "a", "b-1", "é<&>\u2028\"\\", "0"}[next(5)])
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if x := []int64{0, 1, -1, 7, 1 << 40}[next(5)]; !v.OverflowInt(x) {
			v.SetInt(x)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		if x := []uint64{0, 1, 2, 200, 1<<53 - 1}[next(5)]; !v.OverflowUint(x) {
			v.SetUint(x)
		}
	case reflect.Float32, reflect.Float64:
		v.SetFloat([]float64{0, 0.5, -2}[next(3)])
	default:
		panic(fmt.Sprintf("filltest: %s isn't supported", v.Type()))
	}
}

// Reread is v once written and read again.
func Reread[T any](v T) (out T, err error) {
	data, err := json.Marshal(v)
	if err == nil {
		err = json.Unmarshal(data, &out)
	}
	return out, err
}

// From takes the numbers from a fuzzer's input, and then only zeros.
func From(data []byte) func(n int) int {
	return func(n int) int {
		if len(data) == 0 {
			return 0
		}
		b := int(data[0])
		data = data[1:]
		return b % n
	}
}
