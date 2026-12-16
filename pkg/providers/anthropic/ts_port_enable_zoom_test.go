package anthropic

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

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

// enableZoom is three-state through both public entry points (a raw
// ProviderArgs map, and the typed constructor): unset sends no key, an
// explicit false sends enable_zoom false, true sends true.
func TestComputer20251124EnableZoomThreeStateOnTheWire(t *testing.T) {
	run := func(t *testing.T, tool types.Tool, wantKey bool, want bool) {
		t.Helper()
		r := prepareTools(prepareToolsOptions{
			tools:                    []types.Tool{tool},
			validator:                prompt.NewAnthropicCacheControlValidator(),
			supportsStructuredOutput: true, supportsStrictTools: true,
		})
		if r.err != nil {
			t.Fatal(r.err)
		}
		if len(r.tools) != 1 {
			t.Fatalf("tools = %v", r.tools)
		}
		m := r.tools[0]
		got, present := m["enable_zoom"]
		if present != wantKey || (present && got != want) {
			t.Errorf("enable_zoom = %v (present %v), want %v (present %v)", got, present, want, wantKey)
		}
	}
	raw := func(args map[string]interface{}) types.Tool {
		args["displayWidthPx"], args["displayHeightPx"] = 1024, 768
		return types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: "anthropic.computer_20251124", Name: "computer", ProviderArgs: args}
	}
	typed := func(z *bool) types.Tool {
		return tools.Computer20251124(tools.Computer20251124Args{DisplayWidthPx: 1024, DisplayHeightPx: 768, EnableZoom: z})
	}
	t.Run("raw args unset", func(t *testing.T) { run(t, raw(map[string]interface{}{}), false, false) })
	t.Run("raw args false", func(t *testing.T) { run(t, raw(map[string]interface{}{"enableZoom": false}), true, false) })
	t.Run("raw args true", func(t *testing.T) { run(t, raw(map[string]interface{}{"enableZoom": true}), true, true) })
	t.Run("typed unset", func(t *testing.T) { run(t, typed(nil), false, false) })
	t.Run("typed false", func(t *testing.T) { run(t, typed(boolPtr(false)), true, false) })
	t.Run("typed true", func(t *testing.T) { run(t, typed(boolPtr(true)), true, true) })
}
