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
	"io"
	"reflect"
	"runtime/debug"
	"strings"
	"testing"
	"time"
	"unsafe"

	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

const (
	r122Watchdog = 20 * time.Second
	r122Chain    = 100_000
	r122MaxStack = 256 << 20
)

type r122Slot struct {
	path  string
	v     reflect.Value
	after []func() // run after the slot is filled (a map entry holds a copy: put it back)
}

// r122Settable returns v as a settable value even for an unexported field.
func r122Settable(v reflect.Value) reflect.Value {
	if v.CanSet() {
		return v
	}
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

func r122Collect(v reflect.Value, depth int, seen map[reflect.Type]int, path string, after []func(), out *[]r122Slot) {
	if depth > 12 {
		return
	}
	v = r122Settable(v)
	t := v.Type()
	switch t.Kind() {
	case reflect.Interface:
		*out = append(*out, r122Slot{path, v, after})
	case reflect.Map:
		switch t.Elem().Kind() {
		case reflect.Interface:
			*out = append(*out, r122Slot{path, v, after})
		case reflect.Struct, reflect.Pointer, reflect.Slice, reflect.Map:
			if seen[t]++; seen[t] > 2 {
				return
			}
			m := reflect.MakeMap(t)
			k := reflect.New(t.Key()).Elem()
			if k.Kind() == reflect.String {
				k.SetString("k")
			}
			ev := reflect.New(t.Elem()).Elem()
			if ev.Kind() == reflect.Pointer && ev.Type().Elem().Kind() == reflect.Struct {
				ev.Set(reflect.New(ev.Type().Elem()))
			}
			put := func() { m.SetMapIndex(k, ev); v.Set(m) }
			r122Collect(ev, depth+1, seen, path+"[k]", append(append([]func(){}, after...), put), out)
		}
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Interface {
			*out = append(*out, r122Slot{path, v, after})
			return
		}
		if et := t.Elem(); et.Kind() == reflect.Struct || et.Kind() == reflect.Pointer {
			if seen[t]++; seen[t] > 2 {
				return
			}
			s := reflect.MakeSlice(t, 1, 1)
			v.Set(s)
			r122Collect(v.Index(0), depth+1, seen, path+"[0]", after, out)
		}
	case reflect.Pointer:
		if t.Elem().Kind() != reflect.Struct {
			return
		}
		if seen[t]++; seen[t] > 2 {
			return
		}
		v.Set(reflect.New(t.Elem()))
		r122Collect(v.Elem(), depth+1, seen, path+"*", after, out)
	case reflect.Struct:
		if seen[t]++; seen[t] > 3 {
			return
		}
		for i := 0; i < t.NumField(); i++ {
			r122Collect(v.Field(i), depth+1, seen, path+"."+t.Field(i).Name, after, out)
		}
	case reflect.Array:
		if t.Len() > 0 && (t.Elem().Kind() == reflect.Struct || t.Elem().Kind() == reflect.Interface) {
			r122Collect(v.Index(0), depth+1, seen, path+"[0]", after, out)
		}
	}
}

// r122Elem returns target as a value for an interface type et, or false.
func r122Elem(et reflect.Type, target reflect.Value, bridges bool) (reflect.Value, bool) {
	if et.NumMethod() == 0 {
		return target, true
	}
	if target.Type().AssignableTo(et) {
		return target, true
	}
	if !bridges {
		return reflect.Value{}, false
	}
	return r122Bridge(et, target)
}

// r122Reader is a caller's own io.Reader that holds a value: a way back to the
// root through an interface the SDK types do not implement.
type r122Reader struct{ Back any }

func (r *r122Reader) Read([]byte) (int, error) { return 0, nil }

var r122ReaderType = reflect.TypeFor[io.Reader]()

// r122Bridge returns a value for the interface type it that leads back to
// target: a caller's reader holding it, or a listed marshaler type that
// implements it and holds target in a slot of its own (two marshalers in
// the cycle).
func r122Bridge(it reflect.Type, target reflect.Value) (reflect.Value, bool) {
	if it == r122ReaderType {
		return reflect.ValueOf(&r122Reader{Back: target.Interface()}), true
	}
	for _, c := range r122ReentrantTypes {
		if !reflect.PointerTo(c).AssignableTo(it) || c == target.Type().Elem() {
			continue
		}
		b := reflect.New(c)
		var slots []r122Slot
		r122Collect(b.Elem(), 0, map[reflect.Type]int{}, "", nil, &slots)
		for _, s := range slots {
			if s.v.Kind() == reflect.Interface && s.v.NumMethod() != 0 {
				continue // no further bridges: one level is enough
			}
			if r122FillPlain(s.v, target) {
				for i := len(s.after) - 1; i >= 0; i-- {
					s.after[i]()
				}
				return b, true
			}
		}
	}
	return reflect.Value{}, false
}

// r122Fill puts a path back to target (a pointer to the root) into the slot.
func r122Fill(slot, target reflect.Value) bool { return r122fill(slot, target, true) }

// r122FillPlain is r122Fill without bridges.
func r122FillPlain(slot, target reflect.Value) bool { return r122fill(slot, target, false) }

func r122fill(slot, target reflect.Value, bridges bool) bool {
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
		if bridges {
			if b, ok := r122Bridge(t, target); ok {
				slot.Set(b)
				return true
			}
		}
	case reflect.Map:
		e, ok := r122Elem(t.Elem(), target, bridges)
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
		e, ok := r122Elem(t.Elem(), target, bridges)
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
	r122Collect(root.Elem(), 0, map[reflect.Type]int{}, "", nil, &slots)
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
	r122Collect(root.Elem(), 0, map[reflect.Type]int{}, "", nil, &slots)
	ok := r122Fill(slots[k].v, target(root))
	if ok {
		for i := len(slots[k].after) - 1; i >= 0; i-- {
			slots[k].after[i]()
		}
	}
	return root, ok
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

// r122Proven is the instance of the report: a tool-result output that holds a
// custom content block whose provider options point back to the output.
func r122Proven() faultcell.Cell {
	return faultcell.Cell{Name: "proven/ToolResultOutput+CustomContentBlock", Run: func(t *testing.T) {
		debug.SetMaxStack(r122MaxStack)
		circular := map[string]any{}
		output := types.ToolResultOutput{Type: types.ToolResultOutputContent}
		output.Content = []types.ToolResultContentBlock{types.CustomContentBlock{ProviderOptions: map[string]any{"test": circular}}}
		circular["circular"] = &output
		err := r122Encode(t, "the proven instance", &output)
		var uv *json.UnsupportedValueError
		if !errors.As(err, &uv) {
			t.Fatalf("got %v, want the cycle error of the door", err)
		}
	}}
}

func TestR122ReentrantMarshalersTerminate(t *testing.T) {
	cells := []faultcell.Cell{r122Proven()}
	for _, typ := range r122ReentrantTypes {
		cells = append(cells, r122Cell(typ))
	}
	if len(cells) < 50 {
		t.Fatalf("only %d marshaler types listed", len(cells))
	}
	faultcell.RunAll(t, cells)
}
