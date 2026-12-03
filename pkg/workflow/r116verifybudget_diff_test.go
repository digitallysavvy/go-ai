package workflow

import (
	"os"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

func TestR116verifybudgetGolden(t *testing.T) {
	path := os.Getenv("R116VB_GOLDEN")
	if path == "" {
		t.Skip("R116VB_GOLDEN not set")
	}
	err := vboracle.WriteGolden(path, 3000, map[string]func(any) (any, error){
		"workflow.ValidateSerializableToolInput": func(v any) (any, error) {
			def := SerializableToolDef{Name: "t", Parameters: map[string]any{"type": "object"}}
			return ValidateSerializableToolInput(def, map[string]any{"x": v})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}
