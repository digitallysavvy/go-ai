package acp

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// Round 115 review: legitimate sharing is accepted, every adversarial shape is
// rejected, at every position (untyped, typed, text).
func TestR115budgetrevACPMatrix(t *testing.T) {
	for _, c := range adversarial.RevCases() {
		err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": c.Build()}})
		if c.Accept && err != nil {
			t.Errorf("%s: rejected: %v", c.Name, err)
		}
		if !c.Accept && (err == nil || !strings.Contains(err.Error(), "too large")) {
			t.Errorf("%s: err = %v", c.Name, err)
		}
	}
}
