package provider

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
		"provider.SerializableConfig": func(v any) (any, error) { return SerializableConfig(map[string]any{"x": v}), nil },
	})
	if err != nil {
		t.Fatal(err)
	}
}
