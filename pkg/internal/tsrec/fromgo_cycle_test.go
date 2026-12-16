package tsrec

import (
	"reflect"
	"testing"
)

type fromGoLoop struct {
	Name string
	Next *fromGoLoop
	Any  interface{}
}

// FromGo turns a Go value that holds itself into Opaque instead of recursing
// until the stack overflows (its map/slice walk is on a cycleguard.Path, the
// JSON round trip goes through the checked door). Ordinary values convert as
// before (the differential half).
func TestFromGoCyclicValueIsOpaque(t *testing.T) {
	m := map[string]interface{}{"a": 1.0}
	m["self"] = m
	s := []interface{}{"x", nil}
	s[1] = s
	deep := map[string]interface{}{"inner": map[string]interface{}{"loop": nil}}
	deep["inner"].(map[string]interface{})["loop"] = deep
	ptr := &fromGoLoop{Name: "p"}
	ptr.Next = ptr
	iface := &fromGoLoop{Name: "i"}
	iface.Any = iface

	for name, v := range map[string]interface{}{"map": m, "slice": s, "nested map": deep} {
		got := FromGo(v)
		if !containsOpaque(got, "cyclic") {
			t.Errorf("%s: FromGo = %#v, want the loop as Opaque cyclic", name, got)
		}
	}
	for name, v := range map[string]interface{}{"pointer loop": ptr, "interface loop": iface} {
		if o, ok := FromGo(v).(*Opaque); !ok || o.Kind != "unmarshalable" {
			t.Errorf("%s: FromGo = %#v, want Opaque unmarshalable", name, FromGo(v))
		}
	}

	shared := map[string]interface{}{"k": "v"}
	ordinary := map[string]interface{}{
		"n": 3, "i64": int64(4), "s": "t", "b": true, "nil": nil,
		"list":   []interface{}{1, "two", shared, shared},
		"struct": struct{ A int }{A: 5},
		"bytes":  []byte("hi"),
	}
	want := map[string]interface{}{
		"n": 3.0, "i64": 4.0, "s": "t", "b": true, "nil": nil,
		"list":   []interface{}{1.0, "two", map[string]interface{}{"k": "v"}, map[string]interface{}{"k": "v"}},
		"struct": map[string]interface{}{"A": 5.0},
		"bytes":  []byte("hi"),
	}
	if got := FromGo(ordinary); !reflect.DeepEqual(got, want) {
		t.Fatalf("FromGo(ordinary) = %#v, want %#v", got, want)
	}
}

func containsOpaque(v interface{}, kind string) bool {
	switch x := v.(type) {
	case *Opaque:
		return x.Kind == kind
	case []interface{}:
		for _, e := range x {
			if containsOpaque(e, kind) {
				return true
			}
		}
	case map[string]interface{}:
		for _, e := range x {
			if containsOpaque(e, kind) {
				return true
			}
		}
	}
	return false
}
