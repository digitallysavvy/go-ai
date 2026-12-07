package provider

import (
	"reflect"
	"testing"
	"time"
)

type r110corefixP *r110corefixP

type r110corefixHolder struct {
	Items map[string]r110corefixP `json:"items"`
	Name  string                  `json:"name"`
}

// r110corefixReturns fails when f does not return in time (the hang the
// type-level loops had on `type P *P`).
func r110corefixReturns(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("did not return within 5 s (hang)")
	}
}

func TestR110corefixConfigElemTypeEnds(t *testing.T) {
	r110corefixReturns(t, func() {
		if got := configElemType(reflect.TypeFor[r110corefixP]()); got.Kind() != reflect.Pointer {
			t.Errorf("a self-pointer chain ended at %v, want the pointer type", got)
		}
		if got := configElemType(reflect.TypeFor[***string]()); got.Kind() != reflect.String {
			t.Errorf("ordinary chain ended at %v, want string", got)
		}
	})
}

func TestR110corefixSerializableConfigSelfPointerMapField(t *testing.T) {
	var p r110corefixP
	p = &p
	r110corefixReturns(t, func() {
		for _, v := range []r110corefixHolder{{Name: "n", Items: map[string]r110corefixP{"a": nil}}, {Name: "n", Items: map[string]r110corefixP{"a": p}}} {
			got := SerializableConfig(v)
			if got["name"] != "n" {
				t.Errorf("name lost: %v", got)
			}
		}
	})
}

func TestR110corefixHeaderKindOfMapOrdinaryTypes(t *testing.T) {
	for _, c := range []struct {
		t    reflect.Type
		want headerKind
	}{
		{reflect.TypeFor[map[string]string](), stringMap},
		{reflect.TypeFor[map[string]*string](), stringMap},
		{reflect.TypeFor[map[string][]string](), stringMap},
		{reflect.TypeFor[map[string]int](), notHeaders},
	} {
		if got := headerKindOfMap(c.t, "x"); got != c.want {
			t.Errorf("%v: got %v, want %v", c.t, got, c.want)
		}
	}
}
