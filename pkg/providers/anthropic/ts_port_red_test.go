//go:build tsportred

package anthropic

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

// Failing port kept under the tsportred tag (finding, see the report): an
// explicit enableZoom false is sent by TS as enable_zoom false; Go sends no
// enable_zoom key (the same API default, but a different request body).

// TS: packages/anthropic/src/anthropic-prepare-tools.test.ts :: prepareTools > provider-defined tools > computer_20251124 > should correctly prepare computer_20251124 tool with enableZoom false
func TestTSPortRedComputer20251124EnableZoomFalse(t *testing.T) {
	r := prepareTools(prepareToolsOptions{
		tools: []types.Tool{{
			Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.computer_20251124", Name: "computer",
			ProviderArgs: map[string]interface{}{"displayWidthPx": 1024, "displayHeightPx": 768, "displayNumber": 1, "enableZoom": false},
		}},
		validator:                prompt.NewAnthropicCacheControlValidator(),
		supportsStructuredOutput: true, supportsStrictTools: true,
	})
	if r.err != nil {
		t.Fatal(r.err)
	}
	if !reflect.DeepEqual(r.betas, []string{"computer-use-2025-11-24"}) || len(r.warnings) != 0 || r.toolChoice != nil {
		t.Errorf("betas %v warnings %v toolChoice %v", r.betas, r.warnings, r.toolChoice)
	}
	// TS cache_control: undefined is an absent key here.
	want := map[string]interface{}{"display_height_px": 768, "display_number": 1, "display_width_px": 1024, "enable_zoom": false, "name": "computer", "type": "computer_20251124"}
	if len(r.tools) != 1 || !jsonEqual(t, r.tools[0], want) {
		t.Errorf("tools = %v, want [%v]", r.tools, want)
	}
}
