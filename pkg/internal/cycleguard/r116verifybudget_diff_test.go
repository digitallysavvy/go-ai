package cycleguard_test

import (
	"os"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

// cycleguard.Check over generated values (plain and shared) against the export 8c5fdb72b:
// the error text must be identical (an embedded pointer is now a container of
// the walk, which must not change a verdict for any acyclic value).
func TestR116verifybudgetGolden(t *testing.T) {
	path := os.Getenv("R116VB_GOLDEN")
	if path == "" {
		t.Skip("R116VB_GOLDEN not set")
	}
	calls := map[string]func(any) (any, error){
		"cycleguard.Check":           func(v any) (any, error) { return nil, cycleguard.Check(v) },
		"cycleguard.CheckContainers": func(v any) (any, error) { return nil, cycleguard.CheckContainers(v) },
		"cycleguard.CheckValidate":   func(v any) (any, error) { return nil, cycleguard.CheckValidate(v) },
	}
	for _, share := range []bool{false, true} {
		suffix := map[bool]string{false: "plain", true: "shared"}[share]
		if err := vboracle.WriteGoldenMode(path+"."+suffix, 4000, share, calls); err != nil {
			t.Fatal(err)
		}
	}
}
