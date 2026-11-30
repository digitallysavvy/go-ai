package cycleguard

import (
	"reflect"
	"testing"
)

type r110coreSelfPtr *r110coreSelfPtr

type r110coreNode struct {
	Next  *r110coreNode
	Kids  []r110coreNode
	ByKey map[string]*r110coreNode
}

type r110coreHolds struct {
	hidden r110coreSelfPtr
	Shown  []map[string]r110coreSelfPtr
}

type r110coreHoldsUnexportedOnly struct {
	hidden r110coreSelfPtr
}

func TestR110coreHasSelfPointerType(t *testing.T) {
	for name, tc := range map[string]struct {
		typ  reflect.Type
		want bool
	}{
		"nil":                      {nil, false},
		"int":                      {reflect.TypeOf(0), false},
		"pointer to pointer":       {reflect.TypeOf(new(*int)), false},
		"recursive struct":         {reflect.TypeOf(r110coreNode{}), false},
		"pointer to recursive":     {reflect.TypeOf(&r110coreNode{}), false},
		"P":                        {reflect.TypeOf(r110coreSelfPtr(nil)), true},
		"slice of map of P":        {reflect.TypeOf(r110coreHolds{}), true},
		"unexported P is not read": {reflect.TypeOf(r110coreHoldsUnexportedOnly{}), false},
		"pointer to struct with P": {reflect.TypeOf(&r110coreHolds{}), true},
		"interface holds no types": {reflect.TypeOf(new(any)).Elem(), false},
	} {
		if got := HasSelfPointerType(tc.typ); got != tc.want {
			t.Errorf("%s: HasSelfPointerType = %v, want %v", name, got, tc.want)
		}
		if got := HasSelfPointerType(tc.typ); got != tc.want { // cached
			t.Errorf("%s (cached): HasSelfPointerType = %v, want %v", name, got, tc.want)
		}
	}
}
