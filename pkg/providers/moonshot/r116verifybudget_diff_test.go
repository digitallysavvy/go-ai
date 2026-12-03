package moonshot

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
		"moonshot.NormalizeJSONSchemaForMFJS": func(v any) (any, error) {
			return NormalizeJSONSchemaForMFJS(map[string]any{"type": "object", "x-extra": v})
		},
	})
	if err != nil {
		t.Fatal(err)
	}
}
