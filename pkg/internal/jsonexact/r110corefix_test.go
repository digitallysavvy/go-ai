package jsonexact

import (
	"reflect"
	"testing"
	"time"
)

type r110corefixP *r110corefixP

func TestR110corefixDecodeSelfPointerTargetIsAnError(t *testing.T) {
	var p r110corefixP
	p = &p
	var holder struct {
		M map[string]r110corefixP
	}
	done := make(chan error, 2)
	go func() { done <- Decode([]byte(`{"a":1}`), p) }()
	go func() { done <- Decode([]byte(`{"M":{"a":null}}`), &holder) }()
	for i := 0; i < 2; i++ {
		select {
		case err := <-done:
			if err == nil {
				t.Error("a self-referencing pointer target decoded without an error")
			}
		case <-time.After(5 * time.Second):
			t.Fatal("Decode did not return within 5 s (hang)")
		}
	}
}

func TestR110corefixDecodeOrdinaryTarget(t *testing.T) {
	var got struct {
		A *int `json:"a"`
		B any  `json:"b"`
	}
	if err := Decode([]byte(`{"a":1,"b":1e999}`), &got); err != nil || got.A == nil || *got.A != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestR110corefixDerefEnds(t *testing.T) {
	done := make(chan reflect.Kind, 2)
	go func() { done <- deref(reflect.TypeFor[r110corefixP]()).Kind() }()
	go func() { done <- deref(reflect.TypeFor[***int]()).Kind() }()
	kinds := map[reflect.Kind]bool{}
	for i := 0; i < 2; i++ {
		select {
		case k := <-done:
			kinds[k] = true
		case <-time.After(5 * time.Second):
			t.Fatal("deref did not return within 5 s (hang)")
		}
	}
	if !kinds[reflect.Pointer] || !kinds[reflect.Int] {
		t.Errorf("kinds %v, want pointer (self chain) and int", kinds)
	}
}
