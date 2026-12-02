package telemetry

import (
	"reflect"
	"strings"
	"testing"
)

type r115integSelfPtr *r115integSelfPtr

// TestR115integListBodiesBehindPointers: a list of bodies behind two
// pointers (or a pointer to an interface) is redacted like the list itself,
// and a self-referential pointer body ends (replaced, never followed).
func TestR115integListBodiesBehindPointers(t *testing.T) {
	js := r115redactrevJSON()
	list := []interface{}{js}
	pl := &list
	var anyList interface{} = list
	var self r115integSelfPtr
	self = &self
	bodies := map[string]interface{}{
		"**[]any":    &pl,
		"*any(list)": &anyList,
		"*[]string":  &[]string{js},
	}
	for name, body := range bodies {
		out, _ := redactBody(body)
		if text := r115redactrevFlatten(reflect.ValueOf(out), 0); strings.Contains(text, r115redactMarker) {
			t.Errorf("%s: credential left in body: %.200s", name, text)
		}
	}
	out, changed := redactBody(self)
	if changed && out != redactedToolValue {
		t.Fatalf("self pointer: %v %v", out, changed)
	}
	if _, changed := redactTypedList(&self); !changed {
		t.Fatal("redactTypedList must replace a pointer chain it cannot end")
	}
}
