package workflow

import (
	"encoding"
	"encoding/json"
	"errors"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// A Go value below a generic map or slice (a typed struct, pointer or map)
// reaches the view through json.Marshal, whose output is one copy of a shared
// value per path: a pointer ladder of k levels is 2^k values of JSON. The
// view of such a value cannot be built in less than its size, so the count of
// the values encoding/json would write is taken first (linear in the distinct
// values: one memo entry per shared pointer, map or slice) and a call that
// would build more than ajvMaxMarshaledValues values fails closed.
const ajvMaxMarshaledValues = 1 << 23

// errAjvViewTooLarge reports an input whose JSON form repeats shared values
// beyond ajvMaxMarshaledValues in total.
var errAjvViewTooLarge = errors.New("workflow: input view too large")

type ajvCountKey struct {
	ptr uintptr
	len int
	typ reflect.Type
}

type ajvCounter struct {
	steps int // calls of count (a memo hit is one call)
	memo  map[ajvCountKey]int
	on    *cycleguard.Path
}

var (
	ajvJSONMarshalerType = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	ajvTextMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

// ajvMarshaledValues is the number of JSON values encoding/json writes for v
// (saturated at ajvMaxMarshaledValues+1; a value with a MarshalJSON or
// MarshalText method counts as one, its output is the method's business).
func (st *ajvViewState) marshaledValues(v interface{}) int {
	switch v.(type) {
	case nil, bool, string, float64, float32, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return 1
	}
	if st.counter == nil {
		st.counter = &ajvCounter{on: cycleguard.New()}
	}
	return st.counter.count(reflect.ValueOf(v))
}

func ajvSat(a, b int) int {
	if a+b > ajvMaxMarshaledValues {
		return ajvMaxMarshaledValues + 1
	}
	return a + b
}

func (c *ajvCounter) count(rv reflect.Value) int {
	c.steps++
	if !rv.IsValid() {
		return 1
	}
	t := rv.Type()
	if t.Implements(ajvJSONMarshalerType) || t.Implements(ajvTextMarshalerType) ||
		(rv.CanAddr() && reflect.PointerTo(t).Implements(ajvJSONMarshalerType)) {
		return 1
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return 1
		}
		return c.count(rv.Elem())
	case reflect.Pointer, reflect.Map, reflect.Slice:
		if rv.IsNil() || (rv.Kind() != reflect.Pointer && rv.Len() == 0) {
			return 1
		}
		if rv.Kind() == reflect.Slice && t.Elem().Kind() == reflect.Uint8 {
			return 1
		}
		key := ajvCountKey{ptr: rv.Pointer(), typ: t}
		if rv.Kind() != reflect.Pointer {
			key.len = rv.Len()
		}
		if n, ok := c.memo[key]; ok {
			return n
		}
		ref, err := c.on.EnterValue(rv)
		if err != nil {
			return 1 // a cycle or past the depth limit: the encoder reports it, at its first repeat
		}
		defer c.on.Leave(ref)
		n := 1
		switch rv.Kind() {
		case reflect.Pointer:
			n = c.count(rv.Elem())
		case reflect.Map:
			it := rv.MapRange()
			for it.Next() && n <= ajvMaxMarshaledValues {
				n = ajvSat(n, c.count(it.Value()))
			}
		case reflect.Slice:
			for i := 0; i < rv.Len() && n <= ajvMaxMarshaledValues; i++ {
				n = ajvSat(n, c.count(rv.Index(i)))
			}
		}
		if c.memo == nil {
			c.memo = map[ajvCountKey]int{}
		}
		c.memo[key] = n
		return n
	case reflect.Array:
		n := 1
		for i := 0; i < rv.Len() && n <= ajvMaxMarshaledValues; i++ {
			n = ajvSat(n, c.count(rv.Index(i)))
		}
		return n
	case reflect.Struct:
		n := 1
		for i := 0; i < rv.NumField() && n <= ajvMaxMarshaledValues; i++ {
			f := t.Field(i)
			if !f.IsExported() || f.Tag.Get("json") == "-" {
				continue
			}
			n = ajvSat(n, c.count(rv.Field(i)))
		}
		return n
	}
	return 1
}
