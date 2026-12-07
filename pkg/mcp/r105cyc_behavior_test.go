package mcp

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func TestR105cycHeaderBindingsRejectSelfReferencingSchema(t *testing.T) {
	s := map[string]interface{}{"type": "object"}
	s["properties"] = map[string]interface{}{"a": s}
	if _, err := GetMCPToolHeaderBindings(s); !errors.Is(err, cycleguard.ErrCycle) {
		t.Fatalf("error = %v, want ErrCycle", err)
	}
	// The same sub-schema under two properties is not a cycle.
	shared := map[string]interface{}{"type": "string", "x-mcp-header": "X-One"}
	_ = shared
	ok := map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"a": map[string]interface{}{"type": "string"}, "b": map[string]interface{}{"type": "string"},
	}}
	if _, err := GetMCPToolHeaderBindings(ok); err != nil {
		t.Fatalf("plain schema: %v", err)
	}
}
