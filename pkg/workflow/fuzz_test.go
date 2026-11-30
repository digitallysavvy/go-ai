package workflow

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzValidateSerializableToolInput fuzzes workflow.ValidateSerializableToolInput (registry row pkg/workflow.validateSerializableInputWith).
func FuzzValidateSerializableToolInput(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "workflow.ValidateSerializableToolInput",
		Call: func(v any) (any, error) {
			def := SerializableToolDef{Parameters: map[string]any{"type": "object", "properties": map[string]any{"x": map[string]any{"type": "object"}}}}
			return ValidateSerializableToolInput(def, map[string]any{"x": v})
		},
	}, fuzzkit.Options{
		Skip: map[string]string{
			"marshaler-hides-cycle":  "known defect: TH-A-1, fixed by b98accaac on oct27-r108-kinds; un-skip after that merge, see cr-th-G.md",
			"marshaler-acyclic":      "known defect: TH-A-1, fixed by b98accaac on oct27-r108-kinds; un-skip after that merge, see cr-th-G.md",
			"r108-unhashable-array":  "known defect: TH-A-1, fixed by b98accaac on oct27-r108-kinds; un-skip after that merge, see cr-th-G.md",
			"r108-unhashable-struct": "known defect: TH-A-1, fixed by b98accaac on oct27-r108-kinds; un-skip after that merge, see cr-th-G.md",
		},
	})
}
