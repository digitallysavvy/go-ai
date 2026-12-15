package registrylint

// Round 122 (platform): a marshaler of the SDK that re-enters the checked door
// on caller data it holds must not let a cycle through that data end in an
// encode that never returns.
//
// For every exported type of r122ReentrantTypes this test builds, in a child
// process (a stack overflow is fatal and must not end the test binary), a value
// of the type with a cycle through each caller-data slot (an interface, a map
// or slice of interfaces, found by reflection, unexported fields included),
// and a non-cyclic chain of 100,000 such values, and encodes it through the
// door under a watchdog. The cycle must come back as the cycle error the door
// returns for a plain cyclic map; the chain must come back as the depth error.

import (
	"errors"
	"fmt"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"
	"time"
	"unsafe"

	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

const (
	r122Watchdog = 20 * time.Second
	r122Chain    = 100_000
	r122MaxStack = 256 << 20
)

type r122Slot struct {
	path string
	v    reflect.Value
}

// r122Settable returns v as a settable value even for an unexported field.
func r122Settable(v reflect.Value) reflect.Value {
	if v.CanSet() {
		return v
	}
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

func r122Collect(v reflect.Value, depth int, seen map[reflect.Type]int, path string, out *[]r122Slot) {
	if depth > 6 {
		return
	}
	v = r122Settable(v)
	t := v.Type()
	switch t.Kind() {
	case reflect.Interface:
		*out = append(*out, r122Slot{path, v})
	case reflect.Map:
		if t.Elem().Kind() == reflect.Interface {
			*out = append(*out, r122Slot{path, v})
		}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Interface {
			*out = append(*out, r122Slot{path, v})
			return
		}
		if et := t.Elem(); et.Kind() == reflect.Struct || et.Kind() == reflect.Pointer {
			if seen[t]++; seen[t] > 2 {
				return
			}
			s := reflect.MakeSlice(t, 1, 1)
			v.Set(s)
			r122Collect(v.Index(0), depth+1, seen, path+"[0]", out)
		}
	case reflect.Pointer:
		if t.Elem().Kind() != reflect.Struct {
			return
		}
		if seen[t]++; seen[t] > 2 {
			return
		}
		v.Set(reflect.New(t.Elem()))
		r122Collect(v.Elem(), depth+1, seen, path+"*", out)
	case reflect.Struct:
		if seen[t]++; seen[t] > 3 {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			r122Collect(v.Field(i), depth+1, seen, path+"."+t.Field(i).Name, out)
		}
	case reflect.Array:
		if t.Len() > 0 && (t.Elem().Kind() == reflect.Struct || t.Elem().Kind() == reflect.Interface) {
			r122Collect(v.Index(0), depth+1, seen, path+"[0]", out)
		}
	}
}

// r122Elem returns target as a value for an interface type et, or false.
func r122Elem(et reflect.Type, target reflect.Value) (reflect.Value, bool) {
	if et.NumMethod() == 0 {
		return target, true
	}
	if target.Type().AssignableTo(et) {
		return target, true
	}
	return reflect.Value{}, false
}

// r122Fill puts a path back to target (a pointer to the root) into the slot.
func r122Fill(slot, target reflect.Value) bool {
	t := slot.Type()
	switch t.Kind() {
	case reflect.Interface:
		if t.NumMethod() == 0 {
			slot.Set(reflect.ValueOf(map[string]any{"circular": target.Interface()}))
			return true
		}
		if target.Type().AssignableTo(t) {
			slot.Set(target)
			return true
		}
	case reflect.Map:
		e, ok := r122Elem(t.Elem(), target)
		if !ok {
			return false
		}
		m := reflect.MakeMap(t)
		k := reflect.New(t.Key()).Elem()
		if k.Kind() == reflect.String {
			k.SetString("circular")
		}
		m.SetMapIndex(k, e)
		slot.Set(m)
		return true
	case reflect.Slice:
		e, ok := r122Elem(t.Elem(), target)
		if !ok {
			return false
		}
		s := reflect.MakeSlice(t, 1, 1)
		s.Index(0).Set(e)
		slot.Set(s)
		return true
	}
	return false
}

func r122Slots(t reflect.Type) (int, []string) {
	root := reflect.New(t)
	var slots []r122Slot
	r122Collect(root.Elem(), 0, map[reflect.Type]int{}, "", &slots)
	paths := make([]string, len(slots))
	for i, s := range slots {
		paths[i] = s.path
	}
	return len(slots), paths
}

// r122Build returns a fresh root (a pointer) with slot k filled with a path back to
// target; the second result is false when the slot cannot hold one.
func r122Build(t reflect.Type, k int, target func(root reflect.Value) reflect.Value) (reflect.Value, bool) {
	root := reflect.New(t)
	var slots []r122Slot
	r122Collect(root.Elem(), 0, map[reflect.Type]int{}, "", &slots)
	return root, r122Fill(slots[k].v, target(root))
}

// r122Encode runs the door under the watchdog.
func r122Encode(t *testing.T, what string, v any) error {
	t.Helper()
	type res struct {
		name string
		err  error
	}
	done := make(chan res, 2)
	go func() {
		_, err := jsonstr.Marshal(v)
		done <- res{"Marshal", err}
	}()
	go func() {
		_, err := jsonstr.StdMarshal(v)
		done <- res{"StdMarshal", err}
	}()
	var first error
	for i := 0; i < 2; i++ {
		select {
		case r := <-done:
			if r.err == nil {
				t.Fatalf("%s: jsonstr.%s returned no error", what, r.name)
			}
			if first == nil {
				first = r.err
			}
			if !strings.Contains(r.err.Error(), "cycle") && !errors.Is(r.err, cycleguard.ErrTooDeep) {
				t.Fatalf("%s: jsonstr.%s: unexpected error %v", what, r.name, r.err)
			}
		case <-time.After(r122Watchdog):
			t.Fatalf("%s: the encode did not return within %v (unbounded recursion)", what, r122Watchdog)
		}
	}
	return first
}

func r122Cell(typ reflect.Type) faultcell.Cell {
	name := strings.TrimPrefix(typ.PkgPath(), "github.com/digitallysavvy/go-ai/") + "." + typ.Name()
	return faultcell.Cell{Name: name, Run: func(t *testing.T) {
		debug.SetMaxStack(r122MaxStack)
		n, paths := r122Slots(typ)
		if n == 0 {
			t.Fatalf("%s has no caller-data slot: its row in r122_marshaler_reentry.tsv must not say walk", name)
		}
		filled := 0
		for k := 0; k < n; k++ {
			what := fmt.Sprintf("%s slot %s", name, paths[k])
			root, ok := r122Build(typ, k, func(r reflect.Value) reflect.Value { return r })
			if !ok {
				continue
			}
			filled++
			// the cycle goes through the slot back to the root
			err := r122Encode(t, what+" (cycle)", root.Interface())
			var uv *json.UnsupportedValueError
			if !errors.As(err, &uv) && !errors.Is(err, cycleguard.ErrCycle) {
				t.Fatalf("%s (cycle): got %v, want the cycle error of the door", what, err)
			}
			if filled > 1 {
				continue // the chain is built for the first slot that holds a value of the type
			}
			// a chain of r122Chain non-cyclic values, each holding the previous one in the slot
			cur := reflect.New(typ)
			for i := 0; i < r122Chain; i++ {
				prev := cur
				next, ok := r122Build(typ, k, func(reflect.Value) reflect.Value { return prev })
				if !ok {
					t.Fatalf("%s: slot stopped accepting a value", what)
				}
				cur = next
			}
			err = r122Encode(t, what+" (deep)", cur.Interface())
			if !errors.Is(err, cycleguard.ErrTooDeep) {
				t.Fatalf("%s (deep): got %v, want the depth error", what, err)
			}
		}
		if filled == 0 {
			t.Fatalf("%s: no slot could hold a value of the type itself (%v); add a cycle target for it", name, paths)
		}
	}}
}

func TestR122ReentrantMarshalersTerminate(t *testing.T) {
	var cells []faultcell.Cell
	for _, typ := range r122ReentrantTypes {
		cells = append(cells, r122Cell(typ))
	}
	if len(cells) < 50 {
		t.Fatalf("only %d marshaler types listed", len(cells))
	}
	faultcell.RunAll(t, cells)
}
