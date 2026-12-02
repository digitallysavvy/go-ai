package gateway

import "testing"

type r115revrestBoom struct{}

func (r115revrestBoom) MarshalJSON() ([]byte, error) { panic("r115 marshal boom") }

func TestR115revrestMarshalJSONFieldPanicIsAnError(t *testing.T) {
	if _, err := MarshalJSONField(r115revrestBoom{}); err == nil {
		t.Fatal("a panicking marshaler gave no error")
	}
	if s, err := MarshalJSONField(map[string]int{"a": 1}); err != nil || s != `{"a":1}` {
		t.Fatalf("%q %v", s, err)
	}
}
