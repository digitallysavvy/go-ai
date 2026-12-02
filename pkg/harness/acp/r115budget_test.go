package acp

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// r115budget invariant for the ACP settings check: an error (the start fails
// before anything is sent) for a setting whose JSON form repeats shared
// containers past the budget; a plain setting of any size and modest sharing
// are accepted.
func TestR115budgetACPSettings(t *testing.T) {
	plain := Settings{MCPServers: map[string]any{"s": adversarial.PlainTree(100_000)}}
	if err := rejectCyclicSettings(plain); err != nil {
		t.Fatalf("plain setting of 1.1M values: %v", err)
	}
	for _, c := range []int{100, 1000} {
		s := Settings{MCPServers: map[string]any{"s": adversarial.Places(adversarial.SharedObject(c), 1000)}}
		if err := rejectCyclicSettings(s); err != nil {
			t.Fatalf("%d-map object from 1,000 places: %v", c, err)
		}
	}
	for _, l := range adversarial.Ladders {
		for _, k := range []int{24, 40, 60} {
			err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": l.Build(k)}})
			if err == nil || !strings.Contains(err.Error(), "repeats shared containers (more than 4194304 values inside them)") {
				t.Fatalf("%s %d levels: %v", l.Name, k, err)
			}
		}
	}
}
