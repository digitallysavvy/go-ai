package bedrock

import "testing"

// A self-referencing option value fails enum validation with an error: fmt
// prints a map that contains itself until the stack overflows.
func TestR108provEnumChecksCyclicOptionReturnError(t *testing.T) {
	m := map[string]interface{}{}
	m["self"] = m
	opts := map[string]interface{}{"k": m}
	if err := checkEnum(opts, "k", "a", "b"); err == nil {
		t.Fatal("checkEnum: want an error")
	}
	if err := checkNumberLiteral(opts, "k", 1, 2); err == nil {
		t.Fatal("checkNumberLiteral: want an error")
	}
}
