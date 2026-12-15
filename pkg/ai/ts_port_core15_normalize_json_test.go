package ai

import (
	"context"
	"math"
	"strings"
	"testing"
)

// Ports of packages/ai/src/util/normalize-json-value.test.ts (ai@7.0.187).
// TS uses normalizeJsonValue in validateUIMessages to check message metadata
// (and data) is a JSON value, reporting the path to the first invalid value.
// Go has no separate function: the same check runs in ValidateUIMessages /
// SafeValidateUIMessages (uiNonFinitePath and the structure validation in
// validate_ui_messages.go). Each case puts the TS value in the metadata of one
// message; the TS path is read from the error text after "[0].metadata", so
// path [] is "[0].metadata:" and ['list', 1] is "[0].metadata.list[1]:".

func tsPC15ValidateMetadata(md interface{}) SafeValidateUIMessagesResult {
	msgs := []map[string]interface{}{{
		"id": "1", "role": "user", "metadata": md,
		"parts": []interface{}{map[string]interface{}{"type": "text", "text": "x"}},
	}}
	return SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: msgs})
}

func tsPC15NestInArrays(value interface{}, depth int) interface{} {
	for i := 0; i < depth; i++ {
		value = []interface{}{value}
	}
	return value
}

const tsPC15InvalidJSON = ": Invalid JSON value."

func TestTSPortCore15_NormalizeJSONValue(t *testing.T) {
	// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > valid JSON values > should accept %s
	t.Run("should accept %s", func(t *testing.T) {
		for name, value := range map[string]interface{}{
			"null": nil, "a string": "text", "a finite number": 1.5, "a boolean": false,
			"an empty array": []interface{}{}, "an empty object": map[string]interface{}{},
		} {
			if r := tsPC15ValidateMetadata(value); !r.Success {
				t.Errorf("%s rejected: %v", name, r.Error)
			}
		}
	})
	// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > valid JSON values > should accept a value that is referenced more than once
	t.Run("should accept a value that is referenced more than once", func(t *testing.T) {
		shared := map[string]interface{}{"key": "value"}
		value := []interface{}{shared, map[string]interface{}{"nested": shared}}
		if r := tsPC15ValidateMetadata(value); !r.Success {
			t.Errorf("rejected: %v", r.Error)
		}
	})
	// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > valid JSON values > should accept deeply nested arrays
	t.Run("should accept deeply nested arrays", func(t *testing.T) {
		if r := tsPC15ValidateMetadata(tsPC15NestInArrays([]interface{}{}, 500)); !r.Success {
			t.Errorf("rejected: %v", r.Error)
		}
	})
	// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > valid JSON values > should accept objects with a constructor property
	t.Run("should accept objects with a constructor property", func(t *testing.T) {
		value := map[string]interface{}{"constructor": map[string]interface{}{"prototype": nil}}
		if r := tsPC15ValidateMetadata(value); !r.Success {
			t.Errorf("rejected: %v", r.Error)
		}
	})
	// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > invalid JSON values > should reject %s
	t.Run("should reject %s", func(t *testing.T) {
		// Only the inputs Go can hold are tried: NaN and Infinity (a
		// non-finite float64). Not made: undefined, bigint, symbol, a Date, a
		// Map, a class instance, a symbol-keyed object (no Go value of these
		// kinds is a non-JSON value: a time.Time, map or struct marshals to
		// JSON, a func fails marshalling with an unrelated error).
		for name, value := range map[string]float64{"NaN": math.NaN(), "Infinity": math.Inf(1)} {
			r := tsPC15ValidateMetadata(value)
			if r.Success || r.Error == nil || !strings.Contains(r.Error.Error(), "[0].metadata"+tsPC15InvalidJSON) {
				t.Errorf("%s: %v, want rejected at path []", name, r.Error)
			}
			r = tsPC15ValidateMetadata(map[string]interface{}{"list": []interface{}{nil, value}})
			if r.Success || r.Error == nil || !strings.Contains(r.Error.Error(), "[0].metadata.list[1]"+tsPC15InvalidJSON) {
				t.Errorf("%s in list: %v, want rejected at path [list, 1]", name, r.Error)
			}
		}
	})
	// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > invalid JSON values > should return the path to the first invalid value
	t.Run("should return the path to the first invalid value", func(t *testing.T) {
		value := map[string]interface{}{
			"valid":  []interface{}{1, 2},
			"first":  map[string]interface{}{"list": []interface{}{0, tsPC15NestInArrays(math.NaN(), 3)}},
			"second": math.NaN(),
		}
		r := tsPC15ValidateMetadata(value)
		if r.Success || r.Error == nil || !strings.Contains(r.Error.Error(), "[0].metadata.first.list[1][0][0][0]"+tsPC15InvalidJSON) {
			t.Errorf("error = %v, want path first.list[1][0][0][0]", r.Error)
		}
	})
}

// Cycle path (core-16, L4): TS reports the path to the value that contains itself.
// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > invalid JSON values > should reject an object that contains itself
func TestTSPortCore16_NormalizeJSONObjectCycle(t *testing.T) {
	value := map[string]interface{}{"key": "value"}
	value["list"] = []interface{}{map[string]interface{}{"self": value}}
	r := tsPC15ValidateMetadata(value)
	if r.Success || r.Error == nil || !strings.Contains(r.Error.Error(), "[0].metadata.list[0].self"+tsPC15InvalidJSON) {
		t.Errorf("error = %v, want rejected at path [list, 0, self]", r.Error)
	}
}

// TS: packages/ai/src/util/normalize-json-value.test.ts :: normalizeJsonValue > invalid JSON values > should reject an array that contains itself
func TestTSPortCore16_NormalizeJSONArrayCycle(t *testing.T) {
	value := []interface{}{1}
	value = append(value, value) // a slice cannot hold itself by value; the nested slice shares the backing array
	value[1] = value
	r := tsPC15ValidateMetadata(value)
	if r.Success || r.Error == nil || !strings.Contains(r.Error.Error(), "[0].metadata[1]"+tsPC15InvalidJSON) {
		t.Errorf("error = %v, want rejected at path [1]", r.Error)
	}
}
