package providerutils

import (
	"encoding/json"
	"errors"
	"math/big"
	"strings"
	"testing"
)

// TS: packages/provider-utils/src/stringify-with-bigint-and-cycles.test.ts :: stringifyWithBigIntAndCycles > preserves repeated references while replacing ancestor cycles
func TestCodexPutilsStringifyRepeatedReferences(t *testing.T) {
	shared := map[string]any{"value": 42}
	input := map[string]any{"first": shared, "second": shared}
	input["self"] = input
	const want = `{"first":{"value":42},"second":{"value":42},"self":"[Circular]"}`
	got, err := StringifyWithBigIntAndCycles(input)
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

// TS: packages/provider-utils/src/stringify-with-bigint-and-cycles.test.ts :: stringifyWithBigIntAndCycles > preserves repeated array items and nested cycles
func TestCodexPutilsStringifyRepeatedArrayItems(t *testing.T) {
	shared := map[string]any{"count": big.NewInt(9007199254740993)}
	shared["self"] = shared
	const want = `[{"count":"9007199254740993","self":"[Circular]"},{"count":"9007199254740993","self":"[Circular]"}]`
	got, err := StringifyWithBigIntAndCycles([]any{shared, shared})
	if err != nil || got != want {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
}

// TS: packages/provider-utils/src/stringify-with-bigint-and-cycles.test.ts :: stringifyWithBigIntAndCycles > preserves normal JSON behavior for %j
func TestCodexPutilsStringifyNormalJSON(t *testing.T) {
	for _, value := range []any{nil, true, 42, "hello", []int{1, 2}, struct {
		Value  int  `json:"value"`
		Absent *int `json:"absent,omitempty"`
	}{Value: 1}} {
		want, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		got, err := StringifyWithBigIntAndCycles(value)
		if err != nil || got != string(want) {
			t.Errorf("value %v: got %q, %v; want %q", value, got, err, want)
		}
	}
}

// TS: packages/provider-utils/src/stringify-with-bigint-and-cycles.test.ts :: reports throwing toJSON methods instead of hiding serialization errors
func TestCodexPutilsStringifyMarshalerError(t *testing.T) {
	_, err := StringifyWithBigIntAndCycles(codexPutilsFailingMarshaler{})
	if err == nil || !strings.Contains(err.Error(), "serialization failed") {
		t.Fatalf("got %v; want the serialization failed error", err)
	}
}

type codexPutilsFailingMarshaler struct{}

func (codexPutilsFailingMarshaler) MarshalJSON() ([]byte, error) {
	return nil, errors.New("serialization failed")
}
