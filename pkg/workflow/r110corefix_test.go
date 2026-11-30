package workflow

import (
	"encoding/json"
	"strings"
	"testing"
)

type r110corefixPanicMarshaler struct{}

func (r110corefixPanicMarshaler) MarshalJSON() ([]byte, error) { panic("boom") }

func TestR110corefixResolvedValidatorMarshalerPanicIsAnError(t *testing.T) {
	tools := ResolveSerializableTools(map[string]SerializableToolDef{"t": {Name: "t", Type: "function", Parameters: map[string]interface{}{"type": "object"}}})
	if len(tools) != 1 || tools[0].ValidateInput == nil {
		t.Fatalf("no validator: %+v", tools)
	}
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("ValidateInput panicked: %v", p)
		}
	}()
	_, err := tools[0].ValidateInput(map[string]interface{}{"x": []interface{}{1, map[string]interface{}{"y": r110corefixPanicMarshaler{}}}})
	if err == nil || !strings.Contains(err.Error(), `"t"`) || !strings.Contains(err.Error(), "input.x[1].y") {
		t.Fatalf("want an error naming the tool and the path, got %v", err)
	}
	// ordinary input still passes and is returned unchanged
	in := map[string]interface{}{"a": []string{"b"}}
	if got, err := tools[0].ValidateInput(in); err != nil || got == nil {
		t.Fatalf("ordinary input: %v, %v", got, err)
	}
	// helpers used by messages survive a panicking marshaler
	if jsonString(r110corefixPanicMarshaler{}) == "" || jsonEqual(r110corefixPanicMarshaler{}, r110corefixPanicMarshaler{}) {
		t.Error("jsonString / jsonEqual of a panicking marshaler")
	}
}

func TestR110corefixMarshalSchemaCyclicErrorTextAndOrdinaryOutput(t *testing.T) {
	m := map[string]interface{}{}
	m["self"] = m
	s := []interface{}{nil}
	s[0] = s
	type node struct{ Next *node }
	n := &node{}
	n.Next = n
	for name, v := range map[string]interface{}{"map": m, "slice": map[string]interface{}{"a": s}, "pointer": n} {
		_, want := json.Marshal(v)
		_, got := MarshalSchema(v)
		if got == nil || want == nil || got.Error() != want.Error() {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	ord := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}, "required": []string{"a"}}
	got, err := MarshalSchema(ord)
	if err != nil {
		t.Fatal(err)
	}
	a, _ := json.Marshal(got)
	b, _ := json.Marshal(ord)
	if string(a) != string(b) {
		t.Errorf("ordinary schema changed: %s vs %s", a, b)
	}
}
