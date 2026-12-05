package workflow

import (
	"strings"
	"testing"
)

// cr-r111-wfv CR-1: with no schema, an input that cannot be encoded (func,
// chan, NaN, failing marshaler) is the "must be JSON-encodable" issue, as
// under every other schema; an ordinary input passes unchanged.
func TestR111integNilSchemaUnencodable(t *testing.T) {
	for name, in := range map[string]interface{}{
		"func": map[string]interface{}{"f": func() {}},
		"chan": map[string]interface{}{"c": make(chan int)},
	} {
		_, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t"}, in)
		if err == nil || !strings.Contains(err.Error(), "must be JSON-encodable") {
			t.Errorf("%s: err = %v, want a must-be-JSON-encodable issue", name, err)
		}
	}
	if out, err := ValidateSerializableToolInput(SerializableToolDef{Name: "t"}, map[string]interface{}{"a": 1}); err != nil || out.(map[string]interface{})["a"] != 1 {
		t.Fatalf("ordinary input: %v, %v", out, err)
	}
}
