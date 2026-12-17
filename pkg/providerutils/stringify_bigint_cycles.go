package providerutils

import (
	"encoding"
	"fmt"
	"math/big"
	"reflect"
	"unsafe"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// StringifyWithBigIntAndCycles is TS stringifyWithBigIntAndCycles: JSON with
// a big integer (*big.Int, big.Int) written as its decimal string and a map,
// slice or pointer that is its own ancestor written as "[Circular]". A value
// that is reused elsewhere (a sibling, not an ancestor) is written again, as
// JSON.stringify does. Only the OpenAI chat and OpenAI-compatible chat
// converters use it (as in TS); every other converter rejects such a value
// (CheckToolPartsEncodable).
//
// The walk descends maps with string keys, slices, arrays, pointers and
// interfaces. A struct, and any value with its own MarshalJSON or
// MarshalText, is encoded as it is, so a cycle through a struct still fails.
// The walk is bounded by cycleguard.MaxDepth; deeper nesting is an error.
func StringifyWithBigIntAndCycles(v interface{}) (string, error) {
	w := bigIntCycleWalker{}
	out, err := w.walk(reflect.ValueOf(v), 0)
	if err != nil {
		return "", err
	}
	b, err := jsonstr.Marshal(out)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

var (
	bigIntType        = reflect.TypeOf(big.Int{})
	textMarshalerType = reflect.TypeOf((*encoding.TextMarshaler)(nil)).Elem()
)

type ancestorKey struct {
	p unsafe.Pointer
	n int
}

type bigIntCycleWalker struct {
	ancestors []ancestorKey
}

func (w *bigIntCycleWalker) isAncestor(k ancestorKey) bool {
	for _, a := range w.ancestors {
		if a == k {
			return true
		}
	}
	return false
}

func (w *bigIntCycleWalker) walk(rv reflect.Value, depth int) (interface{}, error) {
	if !rv.IsValid() {
		return nil, nil
	}
	if depth > cycleguard.MaxDepth {
		return nil, fmt.Errorf("value nested deeper than %d levels", cycleguard.MaxDepth)
	}
	t := rv.Type()
	switch {
	case t == bigIntType:
		n := new(big.Int)
		if rv.CanAddr() {
			n = rv.Addr().Interface().(*big.Int)
		} else {
			v := rv.Interface().(big.Int) //nolint:govet // copied only to read its digits
			n.Set(&v)
		}
		return n.String(), nil
	case t.Kind() == reflect.Pointer && t.Elem() == bigIntType:
		if rv.IsNil() {
			return nil, nil
		}
		return rv.Interface().(*big.Int).String(), nil
	case t.Kind() != reflect.Interface && (t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType)):
		return rv.Interface(), nil
	}
	switch rv.Kind() {
	case reflect.Interface:
		if rv.IsNil() {
			return nil, nil
		}
		return w.walk(rv.Elem(), depth)
	case reflect.Pointer:
		if rv.IsNil() {
			return nil, nil
		}
		if rv.Elem().Kind() == reflect.Struct {
			return rv.Interface(), nil
		}
		return w.descend(ancestorKey{p: rv.UnsafePointer()}, func() (interface{}, error) { return w.walk(rv.Elem(), depth+1) })
	case reflect.Map:
		if rv.IsNil() {
			return nil, nil
		}
		if t.Key().Kind() != reflect.String {
			return rv.Interface(), nil
		}
		return w.descend(ancestorKey{p: rv.UnsafePointer()}, func() (interface{}, error) {
			out := make(map[string]interface{}, rv.Len())
			it := rv.MapRange()
			for it.Next() {
				v, err := w.walk(it.Value(), depth+1)
				if err != nil {
					return nil, err
				}
				out[it.Key().String()] = v
			}
			return out, nil
		})
	case reflect.Slice:
		if rv.IsNil() || t.Elem().Kind() == reflect.Uint8 {
			return rv.Interface(), nil
		}
		return w.descend(ancestorKey{p: rv.UnsafePointer(), n: rv.Len()}, func() (interface{}, error) { return w.items(rv, depth) })
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return rv.Interface(), nil
		}
		return w.items(rv, depth)
	}
	return rv.Interface(), nil
}

func (w *bigIntCycleWalker) items(rv reflect.Value, depth int) (interface{}, error) {
	out := make([]interface{}, rv.Len())
	for i := range out {
		v, err := w.walk(rv.Index(i), depth+1)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// descend walks a container unless it is one of its own ancestors.
func (w *bigIntCycleWalker) descend(k ancestorKey, f func() (interface{}, error)) (interface{}, error) {
	if k.p != nil && w.isAncestor(k) {
		return "[Circular]", nil
	}
	w.ancestors = append(w.ancestors, k)
	out, err := f()
	w.ancestors = w.ancestors[:len(w.ancestors)-1]
	return out, err
}
