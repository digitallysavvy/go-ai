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
//
// The work and the output are bounded too (cycleguard.Budget): a value that
// holds a container through many paths is written once per path, as
// JSON.stringify does, until the work done inside containers met again passes
// cycleguard.WorkLimit; then the value is rejected with
// jsonstr.ErrSharedValueTooLarge, after bounded work, instead of writing 2^k
// copies of a ladder of k levels. The values encoding/json writes (structs,
// marshalers, typed maps) are counted by the budget's pre-pass. A plain tree
// of any size is never rejected.
func StringifyWithBigIntAndCycles(v interface{}) (string, error) {
	w := bigIntCycleWalker{budget: cycleguard.NewBudget(bigIntCycleMaxWork)}
	out, err := w.walk(reflect.ValueOf(v), 0)
	if err == nil && w.budget.Exceeded() {
		// the check at the entry of a value comes before its text is counted:
		// the last text counted can be the one that passes the budget
		err = jsonstr.ErrSharedValueTooLarge
	}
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

// ancestorKey names a container on the walk's path: its address, its length
// (a slice) and its type. The type is part of the key: a pointer to an array
// and a pointer to its first element share an address (as a slice of arrays
// and a slice of the first array's items do) and are different values.
type ancestorKey struct {
	p unsafe.Pointer
	n int
	t reflect.Type
}

// bigIntCycleMaxWork is the work the walk may spend inside containers it
// meets again (see cycleguard.Budget). The test hook
// cycleguard.SetWorkLimitForTest replaces it.
const bigIntCycleMaxWork = cycleguard.WorkLimit

type bigIntCycleWalker struct {
	ancestors []ancestorKey
	budget    *cycleguard.Budget
	// circular counts the "[Circular]" texts written: a container whose walk
	// wrote one depends on its ancestors and is not remembered by the budget.
	circular int
}

// reuse answers a re-visit of a container from the budget's memo (the result
// of its earlier clean walk, charged as the work of that walk).
func (w *bigIntCycleWalker) reuse(tok cycleguard.BudgetToken, depth int) (interface{}, bool, error) {
	out, ok := w.budget.Reuse(tok, cycleguard.MemoStringify, depth)
	if !ok {
		return nil, false, nil
	}
	if w.budget.Exceeded() {
		return nil, true, jsonstr.ErrSharedValueTooLarge
	}
	return out, true, nil
}

// remembered walks a container with f and lets the budget remember the result
// of a clean walk (no error, no "[Circular]" written inside).
func (w *bigIntCycleWalker) remembered(tok cycleguard.BudgetToken, depth int, f func() (interface{}, error)) (interface{}, error) {
	if out, ok, err := w.reuse(tok, depth); ok {
		return out, err
	}
	circular := w.circular
	out, err := f()
	if err == nil && w.circular == circular {
		w.budget.Remember(tok, cycleguard.MemoStringify, depth, out)
	}
	return out, err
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
	if rv.Kind() == reflect.Interface {
		if rv.IsNil() {
			w.budget.Work(1)
			return nil, nil
		}
		// an interface is entered for the struct or array box it holds; the
		// map, slice or pointer inside is entered (and counted) by its own call
		tok := w.budget.EnterBox(rv)
		defer w.budget.Leave(tok)
		return w.remembered(tok, depth, func() (interface{}, error) { return w.walk(rv.Elem(), depth) })
	}
	// one unit per value, and the container it is
	w.budget.Work(1)
	tok := w.budget.EnterValue(rv)
	defer w.budget.Leave(tok)
	if w.budget.Exceeded() {
		return nil, jsonstr.ErrSharedValueTooLarge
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
		s := n.String()
		w.budget.WorkBytes(len(s))
		return s, nil
	case t.Kind() == reflect.Pointer && t.Elem() == bigIntType:
		if rv.IsNil() {
			return nil, nil
		}
		s := rv.Interface().(*big.Int).String()
		w.budget.WorkBytes(len(s))
		return s, nil
	case t.Implements(jsonMarshalerType) || t.Implements(textMarshalerType):
		return w.asIs(rv)
	case rv.CanAddr() && (reflect.PointerTo(t).Implements(jsonMarshalerType) || reflect.PointerTo(t).Implements(textMarshalerType)):
		// an addressable element (of a slice or an array the walk reached by
		// a pointer) whose method has a pointer receiver: encoding/json calls
		// the method, so the value goes to it by its address
		return w.asIs(rv.Addr())
	}
	switch rv.Kind() {
	case reflect.Pointer:
		if rv.IsNil() {
			return nil, nil
		}
		if rv.Elem().Kind() == reflect.Struct {
			return w.asIs(rv)
		}
		return w.descend(ancestorKey{p: rv.UnsafePointer(), t: t}, tok, depth, func() (interface{}, error) { return w.walk(rv.Elem(), depth+1) })
	case reflect.Map:
		if rv.IsNil() {
			return nil, nil
		}
		if t.Key().Kind() != reflect.String {
			return w.asIs(rv)
		}
		return w.descend(ancestorKey{p: rv.UnsafePointer(), t: t}, tok, depth, func() (interface{}, error) {
			out := make(map[string]interface{}, rv.Len())
			it := rv.MapRange()
			for it.Next() {
				w.budget.WorkBytes(len(it.Key().String()))
				v, err := w.walk(it.Value(), depth+1)
				if err != nil {
					return nil, err
				}
				out[it.Key().String()] = v
			}
			return out, nil
		})
	case reflect.Slice:
		if rv.IsNil() {
			return rv.Interface(), nil
		}
		if t.Elem().Kind() == reflect.Uint8 {
			return w.asIs(rv)
		}
		return w.descend(ancestorKey{p: rv.UnsafePointer(), n: rv.Len(), t: t}, tok, depth, func() (interface{}, error) { return w.items(rv, depth) })
	case reflect.Array:
		if t.Elem().Kind() == reflect.Uint8 {
			return w.asIs(rv)
		}
		return w.items(rv, depth)
	case reflect.String:
		w.budget.WorkBytes(rv.Len())
		return rv.Interface(), nil
	case reflect.Struct:
		return w.asIs(rv)
	}
	return rv.Interface(), nil
}

// asIs returns a value encoding/json writes itself (a struct, a marshaler, a
// typed map, bytes) after the budget's pre-pass has counted what encoding/json
// will write for it: the walk has entered it already.
func (w *bigIntCycleWalker) asIs(rv reflect.Value) (interface{}, error) {
	x := rv.Interface()
	if w.budget.CountJSONEntered(x) {
		return nil, jsonstr.ErrSharedValueTooLarge
	}
	return x, nil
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

// descend walks a container unless it is one of its own ancestors; a
// container walked cleanly before is answered from the budget's memo.
func (w *bigIntCycleWalker) descend(k ancestorKey, tok cycleguard.BudgetToken, depth int, f func() (interface{}, error)) (interface{}, error) {
	if k.p != nil && w.isAncestor(k) {
		w.circular++
		return "[Circular]", nil
	}
	return w.remembered(tok, depth, func() (interface{}, error) {
		w.ancestors = append(w.ancestors, k)
		out, err := f()
		w.ancestors = w.ancestors[:len(w.ancestors)-1]
		return out, err
	})
}
