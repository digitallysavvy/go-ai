package mcp

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// A schema that shares a subschema by many paths is visited once per node.
func TestR113dagHeaderBindingsVisitASharedSchemaOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		if l.Name != "map" {
			continue
		}
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "GetMCPToolHeaderBindings.visit", l.Name, 12, 120, func(levels int) int {
				var done *cycleguard.Done
				headerBindingsProbe = func(walk *cycleguard.Path) { done = walk.Done() }
				defer func() { headerBindingsProbe = nil }()
				b, err := GetMCPToolHeaderBindings(map[string]any{"type": "object", "properties": map[string]any{
					"p": map[string]any{"type": "string", "x-mcp-header": "X-P"},
					"q": l.Build(levels),
				}})
				if err != nil || len(b) != 1 {
					t.Fatalf("bindings %v err %v", b, err)
				}
				return done.Calls()
			})
		})
	}
	// A header below a shared subschema is still reported: twice is not unique.
	shared := map[string]any{"x-mcp-header": "X-A", "type": "string"}
	_, err := GetMCPToolHeaderBindings(map[string]any{"properties": map[string]any{
		"a": map[string]any{"properties": map[string]any{"s": shared}},
		"b": map[string]any{"properties": map[string]any{"s": shared}},
	}})
	if err == nil {
		t.Fatal("a shared subschema holding a header twice was accepted")
	}
}
