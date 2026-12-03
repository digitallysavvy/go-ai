package adversarial

import (
	"fmt"
	"reflect"
	"strings"
)

// Plant positions (round 116): every place of an entry point's input where a
// caller can put a container. Slots finds them by reflection over the input
// type (interface{} slots reached through maps, slices, arrays, pointers and
// the exported fields of structs of this module); Plant puts a value at one.
// An entry point that encodes or copies a slot's value but does not budget it
// is found by planting a ladder there (P3).

type slotStep struct {
	kind  byte // 'f' field, 'p' pointer, 'm' map value (key "x"), 's' slice element 0, 'a' array element 0
	field int
}

// Slot is one plant position.
type Slot struct {
	Name string
	path []slotStep
}

const slotModule = "github.com/digitallysavvy/go-ai/"

// Slots lists the positions of an input type: the empty-interface slots.
func Slots(t reflect.Type) []Slot {
	var out []Slot
	var rec func(t reflect.Type, name string, path []slotStep, onPath map[reflect.Type]bool)
	rec = func(t reflect.Type, name string, path []slotStep, onPath map[reflect.Type]bool) {
		cp := func(s slotStep) []slotStep { return append(append([]slotStep{}, path...), s) }
		switch t.Kind() {
		case reflect.Interface:
			if t.NumMethod() == 0 {
				out = append(out, Slot{Name: name, path: append([]slotStep{}, path...)})
			}
		case reflect.Pointer:
			rec(t.Elem(), name, cp(slotStep{kind: 'p'}), onPath)
		case reflect.Map:
			if t.Key().Kind() == reflect.String {
				rec(t.Elem(), name+"[x]", cp(slotStep{kind: 'm'}), onPath)
			}
		case reflect.Slice:
			rec(t.Elem(), name+"[0]", cp(slotStep{kind: 's'}), onPath)
		case reflect.Array:
			if t.Len() > 0 {
				rec(t.Elem(), name+"[0]", cp(slotStep{kind: 'a'}), onPath)
			}
		case reflect.Struct:
			if !strings.HasPrefix(t.PkgPath(), slotModule) || onPath[t] {
				return
			}
			onPath[t] = true
			for i := 0; i < t.NumField(); i++ {
				f := t.Field(i)
				if !f.IsExported() {
					continue
				}
				n := f.Name
				if name != "" {
					n = name + "." + f.Name
				}
				rec(f.Type, n, cp(slotStep{kind: 'f', field: i}), onPath)
			}
			delete(onPath, t)
		}
	}
	rec(t, "", nil, map[reflect.Type]bool{})
	return out
}

// Plant sets the slot of root (a settable struct, map, pointer... value) to v,
// allocating the pointers, maps and slices on the way.
func (s Slot) Plant(root reflect.Value, v any) {
	plantAt(root, s.path, v)
}

func plantAt(cur reflect.Value, path []slotStep, v any) {
	if len(path) == 0 {
		if v == nil {
			cur.Set(reflect.Zero(cur.Type()))
		} else {
			cur.Set(reflect.ValueOf(v))
		}
		return
	}
	st := path[0]
	switch st.kind {
	case 'f':
		plantAt(cur.Field(st.field), path[1:], v)
	case 'p':
		if cur.IsNil() {
			cur.Set(reflect.New(cur.Type().Elem()))
		}
		plantAt(cur.Elem(), path[1:], v)
	case 'm':
		if cur.IsNil() {
			cur.Set(reflect.MakeMap(cur.Type()))
		}
		tmp := reflect.New(cur.Type().Elem()).Elem()
		plantAt(tmp, path[1:], v)
		cur.SetMapIndex(reflect.ValueOf("x").Convert(cur.Type().Key()), tmp)
	case 's':
		cur.Set(reflect.MakeSlice(cur.Type(), 1, 1))
		plantAt(cur.Index(0), path[1:], v)
	case 'a':
		plantAt(cur.Index(0), path[1:], v)
	default:
		panic(fmt.Sprintf("slot step %q", st.kind))
	}
}
