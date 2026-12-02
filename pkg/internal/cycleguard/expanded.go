package cycleguard

import (
	"encoding"
	"encoding/json"
	"math"
	"reflect"
)

// ExpandedSize returns the number of values encoding/json would write for v
// (a map, slice, pointer or struct counts 1 plus its members; a value with a
// MarshalJSON or MarshalText method counts 1), saturated at limit+1, in time
// linear in the number of DISTINCT containers: a shared map, slice or pointer
// is counted once and its count reused. A value that shares one container by
// 2^k paths (a Go caller can build one; a "ladder") has 2^k values in its JSON
// form, and a serializer, clone or merge of it takes that much time and
// memory: a caller that has an error to return compares the size with a
// budget first and fails closed. A cycle or a value nested past MaxDepth
// counts 1 (the serializer reports it, at its first repeat).
func ExpandedSize(v interface{}, limit int) int {
	c := expandedCounter{limit: limit, on: New()}
	return c.count(reflect.ValueOf(v))
}

type expandedKey struct {
	ptr uintptr
	len int
	typ reflect.Type
}

type expandedCounter struct {
	steps int // calls of count (a memo hit is one call)
	limit int
	memo  map[expandedKey]int
	on    *Path
	// repeats sums the counts of memo hits: the values the JSON form
	// repeats because a container is reached by more than one path.
	// repeatLimit > 0 ends the walk once repeats passes it.
	repeats     int
	repeatLimit int
}

// SharedRepeats returns how many of the values encoding/json would write for
// v are repeats of a container reached by more than one path (the expanded
// size minus the values counted once), saturated at limit+1, in time linear
// in the distinct containers. A tree, however large, has 0: a budget on this
// number fails closed only for a value whose JSON form is much larger than
// the value itself (a "ladder"), never for a large plain value.
func SharedRepeats(v interface{}, limit int) int {
	if limit < 0 {
		limit = 0
	}
	c := expandedCounter{limit: math.MaxInt / 2, on: New(), repeatLimit: limit + 1}
	c.count(reflect.ValueOf(v))
	if c.repeats > limit {
		return limit + 1
	}
	return c.repeats
}

// full reports whether the walk can stop: the count n passed the limit, or
// the repeats passed the repeat limit.
func (c *expandedCounter) full(n int) bool {
	return n > c.limit || (c.repeatLimit > 0 && c.repeats >= c.repeatLimit)
}

var (
	expandedJSONMarshaler = reflect.TypeOf((*json.Marshaler)(nil)).Elem()
	expandedTextMarshaler = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

func (c *expandedCounter) add(a, b int) int {
	if a > c.limit-b {
		return c.limit + 1
	}
	return a + b
}

func (c *expandedCounter) count(rv reflect.Value) int {
	c.steps++
	if !rv.IsValid() {
		return 1
	}
	t := rv.Type()
	if t.Implements(expandedJSONMarshaler) || t.Implements(expandedTextMarshaler) ||
		(rv.CanAddr() && reflect.PointerTo(t).Implements(expandedJSONMarshaler)) {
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
		key := expandedKey{ptr: rv.Pointer(), typ: t}
		if rv.Kind() != reflect.Pointer {
			key.len = rv.Len()
		}
		if n, ok := c.memo[key]; ok {
			if c.repeatLimit > 0 {
				c.repeats = c.add(c.repeats, n)
			}
			return n
		}
		ref, err := c.on.EnterValue(rv)
		if err != nil {
			return 1
		}
		defer c.on.Leave(ref)
		n := 1
		switch rv.Kind() {
		case reflect.Pointer:
			n = c.count(rv.Elem())
		case reflect.Map:
			for it := rv.MapRange(); it.Next() && !c.full(n); {
				n = c.add(n, c.count(it.Value()))
			}
		case reflect.Slice:
			for i := 0; i < rv.Len() && !c.full(n); i++ {
				n = c.add(n, c.count(rv.Index(i)))
			}
		}
		if c.memo == nil {
			c.memo = map[expandedKey]int{}
		}
		c.memo[key] = n
		return n
	case reflect.Array:
		n := 1
		for i := 0; i < rv.Len() && !c.full(n); i++ {
			n = c.add(n, c.count(rv.Index(i)))
		}
		return n
	case reflect.Struct:
		n := 1
		for i := 0; i < rv.NumField() && !c.full(n); i++ {
			f := t.Field(i)
			if f.Tag.Get("json") == "-" {
				continue
			}
			if !f.IsExported() {
				// encoding/json also writes the promoted exported fields of an
				// embedded unexported struct (or pointer to one).
				ft := f.Type
				if ft.Kind() == reflect.Pointer {
					ft = ft.Elem()
				}
				if !f.Anonymous || ft.Kind() != reflect.Struct {
					continue
				}
			}
			n = c.add(n, c.count(rv.Field(i)))
		}
		return n
	}
	return 1
}
