package cycleguard

import (
	"reflect"
	"testing"
)

type r111coreNode struct {
	Next *r111coreNode
	Kids []r111coreNode
	M    map[string]*r111coreNode
}

type r111coreGen[T any] struct {
	V    T
	Next *r111coreGen[T]
}

type r111coreInner struct{ X r111coreP }
type r111coreOuter struct {
	r111coreInner
	Name string
}

type (
	r111coreP  *r111coreP
	r111coreA  *r111coreB
	r111coreB  *r111coreA
	r111coreEm struct{ *r111coreNode }
)

func TestR111coreHasSelfPointerType(t *testing.T) {
	var anyPtr *any
	for name, tc := range map[string]struct {
		t    reflect.Type
		want bool
	}{
		"node":         {reflect.TypeFor[r111coreNode](), false},
		"*node":        {reflect.TypeFor[*r111coreNode](), false},
		"generic":      {reflect.TypeFor[r111coreGen[map[string]*r111coreNode]](), false},
		"embedded":     {reflect.TypeFor[r111coreEm](), false},
		"*any":         {reflect.TypeOf(anyPtr), false},
		"interface":    {reflect.TypeFor[any](), false},
		"error":        {reflect.TypeFor[error](), false},
		"P":            {reflect.TypeFor[r111coreP](), true},
		"A":            {reflect.TypeFor[r111coreA](), true},
		"[]P":          {reflect.TypeFor[[]r111coreP](), true},
		"map[string]P": {reflect.TypeFor[map[string]r111coreP](), true},
		"struct{P}":    {reflect.TypeFor[struct{ V r111coreP }](), true},
		// encoding/json promotes the exported fields of an embedded
		// unexported struct, and so reads the pointer chain there.
		"unexported embedded": {reflect.TypeFor[r111coreOuter](), true},
	} {
		if got := HasSelfPointerType(tc.t); got != tc.want {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func BenchmarkR111coreHasSelfPointerType(b *testing.B) {
	t := reflect.TypeFor[r111coreNode]()
	for i := 0; i < b.N; i++ {
		HasSelfPointerType(t)
	}
}
