package telemetry

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

func requireTelemetryJSONCycle(t *testing.T, err error) {
	t.Helper()
	var cycle *json.UnsupportedValueError
	if !errors.As(err, &cycle) || !strings.HasPrefix(cycle.Str, "encountered a cycle via ") {
		t.Fatalf("error = %v, want a JSON cycle error", err)
	}
}

func TestR121TelemetryJSONDoor(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "semconv-part-marshal", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := (SemConvPart{"type": "tool_call_response", "response": loop}).MarshalJSON()
			requireTelemetryJSONCycle(t, err)
			if out != nil {
				t.Fatalf("MarshalJSON returned %q", out)
			}
		}},
		{Name: "semconv-system-instruction-marshal", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			out, err := (SemConvSystemInstruction{"type": "text", "content": loop}).MarshalJSON()
			requireTelemetryJSONCycle(t, err)
			if out != nil {
				t.Fatalf("MarshalJSON returned %q", out)
			}
		}},
	})
}
