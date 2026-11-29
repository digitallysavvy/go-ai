package schema

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func TestR105cycValidateRejectsSelfReferencingData(t *testing.T) {
	sch := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"self": map[string]interface{}{"$ref": "#"}}}
	err := NewJSONSchema(sch).Validate(r105cycMap2())
	if !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("Validate error = %v, want ErrCycle", err)
	}
	// Data shared twice without a cycle still validates.
	shared := map[string]interface{}{}
	if err := NewJSONSchema(map[string]interface{}{"type": "object"}).Validate(map[string]interface{}{"a": shared, "b": shared}); err != nil {
		t.Fatalf("shared data: %v", err)
	}
}

func TestR105cycApplyDefaultsLeavesSelfReferencingDataAlone(t *testing.T) {
	data := r105cycMap()
	out := ApplyDefaults(data, NewSimpleJSONSchema(map[string]interface{}{"type": "object"}))
	if _, ok := out.(map[string]interface{})["self"]; !ok {
		t.Fatal("value changed")
	}
}
