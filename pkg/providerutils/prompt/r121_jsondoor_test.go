package prompt

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/faultcell"
)

func TestR121PromptJSONDoor(t *testing.T) {
	faultcell.RunAll(t, []faultcell.Cell{
		{Name: "json-stringify", Run: func(t *testing.T) {
			loop := new(any)
			*loop = loop
			text, err := JSONStringify(map[string]any{"input": loop})
			var cycle *json.UnsupportedValueError
			if text != "" || !errors.As(err, &cycle) || !strings.HasPrefix(cycle.Str, "encountered a cycle via ") {
				t.Fatalf("JSONStringify() = %q, %v, want a JSON cycle error", text, err)
			}
		}},
	})
}
