package tui

import (
	"strings"
	"testing"
)

type r114integPanicker struct{}

func (r114integPanicker) MarshalJSON() ([]byte, error) { panic("r114 marshal boom") }

// Round 114 integrator (revcore CR 3): tool input / output values with a
// panicking MarshalJSON are shown without crashing the renderer
// (orderedInputTree, formatValue).
func TestR114integRendererMarshalPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	if _, ok := orderedInputTree(`{"a":1}`, map[string]interface{}{"a": r114integPanicker{}}); ok {
		t.Error("orderedInputTree: want no ordered tree")
	}
	if got := formatValue(map[string]interface{}{"a": r114integPanicker{}}); !strings.Contains(got, "a") {
		t.Errorf("formatValue = %q", got)
	}
	if got := formatValue(map[string]interface{}{"a": 1}); got != "{\n  \"a\": 1\n}" {
		t.Errorf("ordinary value changed: %q", got)
	}
}
