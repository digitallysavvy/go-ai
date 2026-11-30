package mcp

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/fuzzkit"
)

// FuzzGetMCPToolHeaderBindings fuzzes mcp.GetMCPToolHeaderBindings (registry row pkg/mcp.GetMCPToolHeaderBindings.visit).
func FuzzGetMCPToolHeaderBindings(f *testing.F) {
	fuzzkit.Target(f, adversarial.Entry{
		Name: "mcp.GetMCPToolHeaderBindings",
		Call: func(v any) (any, error) {
			return GetMCPToolHeaderBindings(map[string]any{"type": "object", "properties": map[string]any{"x": v}})
		},
	}, fuzzkit.Options{})
}
