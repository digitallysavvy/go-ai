package gemini

import "testing"

// A self-referencing option value fails enum validation with an error: fmt
// prints a map that contains itself until the stack overflows.
func TestR108provEnumValueCyclicOptionReturnsError(t *testing.T) {
	m := map[string]interface{}{}
	m["self"] = m
	if err := enumValue("thinkingLevel", m, "low", "high"); err == nil {
		t.Fatal("want an error for a map value")
	}
	s := make([]interface{}, 1)
	s[0] = s
	if err := enumValue("thinkingLevel", s, "low", "high"); err == nil {
		t.Fatal("want an error for a slice value")
	}
}
