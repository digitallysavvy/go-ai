package ai

import (
	"math/big"
	"regexp"
	"testing"
	"time"
)

// TS: packages/provider-utils/src/is-json-serializable.test.ts :: isJSONSerializable > returns true for primitive JSON-compatible values
func TestCodexPutilsJSONCompatiblePrimitives(t *testing.T) {
	for _, input := range []any{"test", 42, true, false} {
		if !isJSONCompatible(input) {
			t.Errorf("isJSONCompatible(%#v) = false, want true", input)
		}
	}
}

// TS: packages/provider-utils/src/is-json-serializable.test.ts :: isJSONSerializable > returns false for arrays containing non-serializable values
func TestCodexPutilsJSONIncompatibleArray(t *testing.T) {
	if isJSONCompatible([]any{"test", func() {}}) {
		t.Fatal("a function inside an array is JSON-compatible")
	}
}

// TS: packages/provider-utils/src/is-json-serializable.test.ts :: isJSONSerializable > returns false for plain objects containing non-serializable values
func TestCodexPutilsJSONIncompatibleObject(t *testing.T) {
	input := map[string]any{"nested": map[string]any{"callback": func() {}}}
	if isJSONCompatible(input) {
		t.Fatal("a function inside a nested object is JSON-compatible")
	}
}

func TestCodexPutilsJSONCompatibleNull(t *testing.T) {
	if !isJSONCompatible(nil) {
		t.Fatal("nil is incompatible with JSON null")
	}
}

func TestCodexPutilsJSONIncompatibleGoFunctionAndBigInt(t *testing.T) {
	for _, input := range []any{func() {}, big.NewInt(1)} {
		if isJSONCompatible(input) {
			t.Errorf("isJSONCompatible(%T) = true, want false", input)
		}
	}
}

func TestCodexPutilsJSONCompatibleArrayWithNull(t *testing.T) {
	input := []any{"test", 42, true, nil, map[string]any{"nested": []any{"value"}}}
	if !isJSONCompatible(input) {
		t.Fatal("JSON array with null and nested values is incompatible")
	}
}

func TestCodexPutilsJSONCompatibleObjectWithNull(t *testing.T) {
	input := map[string]any{
		"string":    "test",
		"number":    42,
		"boolean":   true,
		"nullValue": nil,
		"nested":    map[string]any{"array": []any{"value"}},
	}
	if !isJSONCompatible(input) {
		t.Fatal("JSON object with null and nested values is incompatible")
	}
}

func TestCodexPutilsJSONIncompatibleGoTimeRegexpAndStruct(t *testing.T) {
	type testClass struct{}
	for _, input := range []any{time.Now(), regexp.MustCompile("test"), testClass{}} {
		if isJSONCompatible(input) {
			t.Errorf("isJSONCompatible(%T) = true, want false", input)
		}
	}
}

func TestCodexPutilsDecisionRecordObjectAndTime(t *testing.T) {
	if _, ok := isDecisionRecord(map[string]any{}); !ok {
		t.Fatal("an empty map was rejected")
	}
	if _, ok := isDecisionRecord(time.Now()); ok {
		t.Fatal("Go time.Time unexpectedly classified as a decision record")
	}
}

func TestCodexPutilsDecisionRecordRejectsNonObjects(t *testing.T) {
	for _, input := range []any{[]any{}, nil, "value", 42, true} {
		if _, ok := isDecisionRecord(input); ok {
			t.Errorf("isDecisionRecord(%#v) accepted a non-record", input)
		}
	}
}
