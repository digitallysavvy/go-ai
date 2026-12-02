package acp

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
)

// Round 113 integrator: the ACP setting budget counts repeated values only;
// a large plain setting starts as at 489b7b995.
func TestR113integSettingBudgetKeepsLargePlainSettings(t *testing.T) {
	old := maxACPSettingValues
	maxACPSettingValues = 100
	defer func() { maxACPSettingValues = old }()
	big := make([]any, 1000)
	for i := range big {
		big[i] = map[string]any{"n": i}
	}
	if err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": big}}); err != nil {
		t.Fatalf("plain setting of 2,000 values over a budget of 100: %v", err)
	}
	if err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": adversarial.LadderMap(30)}}); err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("ladder: %v", err)
	}
}
