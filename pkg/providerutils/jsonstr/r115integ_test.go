package jsonstr

import (
	"encoding/json"
	"testing"
)

type r115integPM struct {
	A int
	F any
}

func (*r115integPM) MarshalJSON() ([]byte, error) { return []byte(`"pm"`), nil }

type r115integHolder struct {
	P r115integPM
}

// TestR115integPointerMarshalerOfNonAddressableValueWithFunc: a type whose
// only marshaler has a pointer receiver is owned by it only where the value
// is addressable (behind a pointer, a slice element); elsewhere (the root
// passed by value, a map value, an interface's value, a field or element of
// such a value) encoding/json walks its fields, so a func member is omitted
// as anywhere else (JSON.stringify) instead of failing the whole value. The
// func-free twin of every row is checked against encoding/json too.
func TestR115integPointerMarshalerOfNonAddressableValueWithFunc(t *testing.T) {
	fn := func() {}
	mk := func(f any) r115integPM { return r115integPM{A: 1, F: f} }
	rows := []struct {
		name     string
		build    func(f any) any
		want     string // with the func member
		wantTwin string // func member nil, = encoding/json
	}{
		{"root by value", func(f any) any { return mk(f) }, `{"A":1}`, `{"A":1,"F":null}`},
		{"map value", func(f any) any { return map[string]r115integPM{"k": mk(f)} }, `{"k":{"A":1}}`, `{"k":{"A":1,"F":null}}`},
		{"in []any", func(f any) any { return []any{mk(f)} }, `[{"A":1}]`, `[{"A":1,"F":null}]`},
		{"field of a by-value struct", func(f any) any { return r115integHolder{P: mk(f)} }, `{"P":{"A":1}}`, `{"P":{"A":1,"F":null}}`},
		{"array by value", func(f any) any { return [1]r115integPM{mk(f)} }, `[{"A":1}]`, `[{"A":1,"F":null}]`},
		{"pointer (marshaler owns it)", func(f any) any { v := mk(f); return &v }, `"pm"`, `"pm"`},
		{"slice element (marshaler owns it)", func(f any) any { return []r115integPM{mk(f)} }, `["pm"]`, `["pm"]`},
		{"field behind a pointer (marshaler owns it)", func(f any) any { return &r115integHolder{P: mk(f)} }, `{"P":"pm"}`, `{"P":"pm"}`},
	}
	for _, row := range rows {
		std, err := json.Marshal(row.build(nil))
		if err != nil || string(std) != row.wantTwin {
			t.Fatalf("%s: encoding/json twin = %s (%v), want %s", row.name, std, err, row.wantTwin)
		}
		twin, err := StdMarshalOmittingUnsupported(row.build(nil))
		if err != nil || string(twin) != row.wantTwin {
			t.Errorf("%s: twin ours=%s (%v), want %s", row.name, twin, err, row.wantTwin)
		}
		got, err := StdMarshalOmittingUnsupported(row.build(fn))
		if err != nil || string(got) != row.want {
			t.Errorf("%s: ours=%s (%v), want %s", row.name, got, err, row.want)
		}
	}
}
