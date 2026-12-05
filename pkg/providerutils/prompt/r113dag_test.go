package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func TestR113dagContainsJSONSchemaReferenceVisitsASharedDAGOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		if l.Name != "map" && l.Name != "slice" {
			continue
		}
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "containsJSONSchemaReferenceWith", l.Name, 12, 120, func(levels int) int {
				path := cycleguard.New()
				done := path.Done()
				if containsJSONSchemaReferenceWith(l.Build(levels), path) {
					t.Fatal("ladder without $ref reported one")
				}
				return done.Calls()
			})
		})
	}
	m := map[string]any{"$ref": "x"}
	var v any = m
	for i := 0; i < 40; i++ {
		v = map[string]any{"a": v, "b": v}
	}
	if !containsJSONSchemaReference(v) {
		t.Fatal("$ref at the bottom of a shared ladder not found")
	}
}
