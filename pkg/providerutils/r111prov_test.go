package providerutils

import (
	"encoding/json"
	"math"
	"math/big"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type r111provBoom struct{ A string }

func (r111provBoom) MarshalJSON() ([]byte, error) { panic(map[string]interface{}{"secret": "x"}) }

// A typed option value whose MarshalJSON panics must not crash the option
// walkers: they marshal typed values only to read them (v0.5.2 never marshaled
// a member the call does not send).
func TestR111provPanickingMarshalerDoesNotCrashOptionWalkers(t *testing.T) {
	forms := map[string]interface{}{
		"member":    map[string]interface{}{"zzz": r111provBoom{}, "k": "v"},
		"memberptr": map[string]interface{}{"zzz": &r111provBoom{}},
		"nested":    map[string]interface{}{"a": map[string]interface{}{"b": []interface{}{r111provBoom{}}}},
		"top":       r111provBoom{},
		"topptr":    &r111provBoom{},
	}
	for name, v := range forms {
		po := map[string]interface{}{"p": v}
		t.Run(name, func(t *testing.T) {
			_ = CheckOptionCycle("p", v)
			_ = NormalizeOptionsJSON(map[string]interface{}{"p": v})
			_, _ = ParseProviderOptions("p", po, nil)
			err := ValidateMapProviderOptions("p", po, nil)
			if name == "top" || name == "topptr" {
				return // not a map: nothing to validate
			}
			if err == nil || !strings.Contains(err.Error(), "providerOptions.p") || !strings.Contains(err.Error(), "marshaler method panicked") || !strings.Contains(err.Error(), "secret") {
				t.Fatalf("want an error naming the option path, the panic and its value: %v", err)
			}
		})
	}
}

type r111provJM struct{}

func (r111provJM) MarshalJSON() ([]byte, error) { return []byte(`{"type":"string"}`), nil }

type r111provLinked struct {
	Type string          `json:"type"`
	Next *r111provLinked `json:"next,omitempty"`
}

// A response schema or ordered body that encoding/json can encode is never
// rejected; one whose marshaler panics is an error, not a crash.
func TestR111provResponseSchemaAndOrderedBodyEncodability(t *testing.T) {
	ordered, err := schema.NewOrderedSchema([]byte(`{"type":"object","properties":{"b":{"type":"string"},"a":{"minimum":12345678901234567890}}}`))
	if err != nil {
		t.Fatal(err)
	}
	ok := map[string]interface{}{
		"map": map[string]interface{}{"type": "object"}, "raw": json.RawMessage(`{"type":"object"}`),
		"custom": r111provJM{}, "customptr": &r111provJM{}, "ordered": ordered,
		"bignumber": map[string]interface{}{"minimum": json.Number("123456789012345678901234567890")},
		"bigint":    map[string]interface{}{"m": new(big.Int).Lsh(big.NewInt(1), 200)},
		"nan":       map[string]interface{}{"m": math.NaN()},
		"struct":    r111provLinked{Type: "x", Next: &r111provLinked{Type: "y"}},
		"typednil":  map[string]interface{}{"n": (*r111provJM)(nil), "m": map[string]interface{}(nil)},
	}
	for name, v := range ok {
		for _, typ := range []string{"json", "json_schema", "json_object"} {
			opts := &provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: typ, Schema: v}}
			if err := CheckResponseFormatSchema(opts); err != nil {
				t.Errorf("%s/%s: rejected: %v", name, typ, err)
			}
		}
		if _, err := StringifyOrderedErr(map[string]interface{}{"schema": v}, nil); err != nil {
			t.Errorf("%s: StringifyOrderedErr rejected: %v", name, err)
		}
	}
	bad := map[string]interface{}{
		"panic": r111provBoom{}, "panicptr": &r111provBoom{}, "panicmember": map[string]interface{}{"k": r111provBoom{}},
	}
	for name, v := range bad {
		opts := &provider.GenerateOptions{ResponseFormat: &provider.ResponseFormat{Type: "json", Schema: v}}
		if err := CheckResponseFormatSchema(opts); err == nil {
			t.Errorf("%s: Check accepted a panicking marshaler", name)
		}
		if _, err := StringifyOrderedErr(map[string]interface{}{"schema": v}, nil); err == nil {
			t.Errorf("%s: StringifyOrderedErr accepted a panicking marshaler", name)
		}
	}
}

type r111provLong struct{}

func (r111provLong) MarshalJSON() ([]byte, error) { panic(strings.Repeat("x", 100000)) }

type r111provCyclicPanic struct{}

func (r111provCyclicPanic) MarshalJSON() ([]byte, error) {
	m := map[string]interface{}{}
	m["self"] = m
	panic(m)
}

// The error of a panicking marshaler says the method panicked and quotes the
// panic value, bounded, and a self-referencing panic value does not recurse.
func TestR111provMarshalPanicTextIsBounded(t *testing.T) {
	for name, v := range map[string]interface{}{"long": r111provLong{}, "cyclic": r111provCyclicPanic{}} {
		_, err := StringifyOrderedErr(map[string]interface{}{"k": v}, nil)
		if err == nil || !strings.Contains(err.Error(), "marshaler method panicked") {
			t.Fatalf("%s: %v", name, err)
		}
		if len(err.Error()) > 600 {
			t.Errorf("%s: error text not bounded: %d bytes", name, len(err.Error()))
		}
		if name == "cyclic" && !strings.Contains(err.Error(), "circular") {
			t.Errorf("cyclic panic value not printed through cycleguard: %v", err)
		}
		if name == "long" && !strings.Contains(err.Error(), "xxx") {
			t.Errorf("panic value missing: %v", err)
		}
	}
}
