package kindsmatrix

import (
	"encoding/json"
	"fmt"
	"reflect"
	"sort"
	"testing"
)

// Clone describes one copy function of a package (a row of
// registrylint/clones.tsv).
type Clone struct {
	// Row is the clones.tsv key, for example "pkg/harness/fx.cloneHeader".
	Row string
	// Fixtures builds the inputs: every call returns new, equal, acyclic
	// values, one per container kind the function accepts. Use AnyFixtures for
	// a function over any / map[string]any, or reflectfill for a typed one.
	Fixtures func() map[string]any
	// Copy runs the function on a fixture and returns the copy.
	Copy func(src any) any
	// Normalizes says the copy is allowed to differ from the source in content
	// (it drops nil, converts types ...); the aliasing checks still run.
	Normalizes bool
}

// CheckClones is the body of TestCloneNoAliasing.
func CheckClones(t *testing.T, clones []Clone) {
	t.Helper()
	for _, c := range clones {
		t.Run(c.Row, func(t *testing.T) {
			names := sortedKeys(c.Fixtures())
			if len(names) == 0 {
				t.Fatalf("%s: no fixture", c.Row)
			}
			for _, name := range names {
				fix := func() any { return c.Fixtures()[name] }
				checkOne(t, c, name, fix)
			}
		})
	}
}

func sortedKeys(m map[string]any) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func checkOne(t *testing.T, c Clone, name string, fix func() any) {
	t.Helper()
	// 1. the copy is equal and shares no container with the source.
	src, want := fix(), fix()
	cp := c.Copy(src)
	if !c.Normalizes && !reflect.DeepEqual(cp, want) {
		t.Errorf("%s, fixture %q: the copy differs from the source\n  copy: %s\n  want: %s", c.Row, name, show(cp), show(want))
	}
	if path := sharedContainer(src, cp); path != "" {
		t.Errorf("%s, fixture %q: the copy shares %s with the source (same address)", c.Row, name, path)
	}
	// 2. mutating the copy never changes the source.
	mutate(cp)
	if !reflect.DeepEqual(src, want) {
		t.Errorf("%s, fixture %q: mutating the copy changed the original\n  now:  %s\n  want: %s", c.Row, name, show(src), show(want))
	}
	// 3. mutating the source never changes the copy.
	src2 := fix()
	cp2 := c.Copy(src2)
	snapshot := show(cp2)
	mutate(src2)
	if show(cp2) != snapshot {
		t.Errorf("%s, fixture %q: mutating the original changed the copy\n  before: %s\n  after:  %s", c.Row, name, snapshot, show(cp2))
	}
}

func show(v any) string {
	if b, err := json.Marshal(v); err == nil {
		return string(b)
	}
	return fmt.Sprintf("%#v", v)
}

// mutate changes every reachable leaf, map and slice element of v in place and
// adds a key to every string-keyed map.
func mutate(v any) {
	if v == nil {
		return
	}
	p := reflect.New(reflect.TypeOf(v))
	p.Elem().Set(reflect.ValueOf(v))
	mutateValue(p.Elem(), 0)
}

func mutateValue(v reflect.Value, depth int) {
	if depth > 64 {
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if v.IsNil() {
			return
		}
		e := v.Elem()
		n := reflect.New(e.Type()).Elem()
		n.Set(e)
		mutateValue(n, depth+1)
		if v.CanSet() {
			v.Set(n)
		}
	case reflect.Ptr:
		if !v.IsNil() {
			mutateValue(v.Elem(), depth+1)
		}
	case reflect.Map:
		if v.IsNil() {
			return
		}
		for _, k := range v.MapKeys() {
			n := reflect.New(v.Type().Elem()).Elem()
			n.Set(v.MapIndex(k))
			mutateValue(n, depth+1)
			v.SetMapIndex(k, n)
		}
		if v.Type().Key().Kind() == reflect.String {
			v.SetMapIndex(reflect.ValueOf("zz-mutated").Convert(v.Type().Key()), reflect.Zero(v.Type().Elem()))
		}
	case reflect.Slice, reflect.Array:
		for i := 0; i < v.Len(); i++ {
			mutateValue(v.Index(i), depth+1)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Field(i).CanSet() {
				mutateValue(v.Field(i), depth+1)
			}
		}
	case reflect.String:
		if v.CanSet() {
			v.SetString(v.String() + "!")
		}
	case reflect.Bool:
		if v.CanSet() {
			v.SetBool(!v.Bool())
		}
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if v.CanSet() {
			v.SetInt(v.Int() + 1)
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if v.CanSet() {
			v.SetUint(v.Uint() + 1)
		}
	case reflect.Float32, reflect.Float64:
		if v.CanSet() {
			v.SetFloat(v.Float() + 1)
		}
	}
}

type addr struct {
	kind reflect.Kind
	p    uintptr
	t    reflect.Type
}

// sharedContainer returns a description of the first map, non-empty slice or
// pointer reachable from both a and b ("" when they share none).
func sharedContainer(a, b any) string {
	set := map[addr]string{}
	collect(reflect.ValueOf(a), "src", set, true, 0)
	other := map[addr]string{}
	collect(reflect.ValueOf(b), "copy", other, true, 0)
	var keys []string
	hits := map[string]string{}
	for k, where := range other {
		if w, ok := set[k]; ok {
			hits[where] = fmt.Sprintf("%s %s (source %s)", k.kind, where, w)
			keys = append(keys, where)
		}
	}
	sort.Strings(keys)
	if len(keys) == 0 {
		return ""
	}
	return hits[keys[0]]
}

func collect(v reflect.Value, path string, into map[addr]string, _ bool, depth int) {
	if !v.IsValid() || depth > 64 {
		return
	}
	switch v.Kind() {
	case reflect.Interface:
		if !v.IsNil() {
			collect(v.Elem(), path, into, true, depth+1)
		}
	case reflect.Ptr:
		if v.IsNil() {
			return
		}
		into[addr{reflect.Ptr, v.Pointer(), v.Type()}] = path
		collect(v.Elem(), path+"*", into, true, depth+1)
	case reflect.Map:
		if v.IsNil() {
			return
		}
		into[addr{reflect.Map, v.Pointer(), v.Type()}] = path
		it := v.MapRange()
		for it.Next() {
			collect(it.Value(), fmt.Sprintf("%s[%v]", path, it.Key()), into, true, depth+1)
		}
	case reflect.Slice:
		if v.Len() == 0 {
			return
		}
		into[addr{reflect.Slice, v.Pointer(), v.Type()}] = path
		for i := 0; i < v.Len(); i++ {
			collect(v.Index(i), fmt.Sprintf("%s[%d]", path, i), into, true, depth+1)
		}
	case reflect.Array:
		for i := 0; i < v.Len(); i++ {
			collect(v.Index(i), fmt.Sprintf("%s[%d]", path, i), into, true, depth+1)
		}
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			collect(v.Field(i), path+"."+v.Type().Field(i).Name, into, true, depth+1)
		}
	}
}

// AnyFixtures returns fixtures of every container kind a copier of any /
// map[string]any values may meet: nested maps and slices, []string,
// map[string]string, map[string][]string, []byte, pointers, arrays and
// typed slices inside an interface.
func AnyFixtures() map[string]any {
	type node struct {
		Name string
		Tags []string
		Meta map[string]any
		Next *node
	}
	return map[string]any{
		"map-nested": map[string]any{"a": map[string]any{"b": map[string]any{"c": "d"}}, "n": 1.5},
		"map-with-slices": map[string]any{
			"list":    []any{"x", map[string]any{"k": []any{1.0, 2.0}}},
			"strings": []string{"a", "b"},
			"ints":    []int{1, 2},
		},
		"map-string-string":  map[string]string{"a": "b", "c": "d"},
		"map-string-strings": map[string][]string{"h": {"v1", "v2"}},
		"slice-of-maps":      []any{map[string]any{"a": []any{"b"}}, map[string]any{"c": "d"}},
		"bytes":              []byte("hello"),
		"bytes-in-map":       map[string]any{"b": []byte("hello")},
		"pointer-struct":     &node{Name: "n", Tags: []string{"t"}, Meta: map[string]any{"m": []any{"x"}}, Next: &node{Name: "m", Tags: []string{"u"}}},
		"array-with-slice":   [2][]string{{"a"}, {"b"}},
		"json-raw":           json.RawMessage(`{"a":[1,2]}`),
		"map-ptr-value":      map[string]any{"p": &node{Name: "p", Meta: map[string]any{"z": "z"}}},
		"empty-containers":   map[string]any{"m": map[string]any{}, "s": []any{}, "n": nil},
	}
}
