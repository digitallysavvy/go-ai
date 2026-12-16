package anthropic

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic/tools"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/anthropic/src/tool/computer-toolset_20260801.test.ts. TS
// validates the tool's inputSchema with safeValidateTypes; Go validates the
// tool's Parameters JSON schema with the SDK validator (schema.NewSimpleJSONSchema).
// computerToolsetMembers is TS computerToolset_20260801Members in TS order.

var tsComputerToolsetMembers = []tools.ComputerToolset20260801Member{
	tools.ComputerToolsetScreenshot, tools.ComputerToolsetZoom, tools.ComputerToolsetLeftClick, tools.ComputerToolsetRightClick,
	tools.ComputerToolsetMiddleClick, tools.ComputerToolsetDoubleClick, tools.ComputerToolsetTripleClick, tools.ComputerToolsetLeftClickDrag,
	tools.ComputerToolsetMouseMove, tools.ComputerToolsetLeftMouseDown, tools.ComputerToolsetLeftMouseUp, tools.ComputerToolsetCursorPosition,
	tools.ComputerToolsetScroll, tools.ComputerToolsetType, tools.ComputerToolsetKey, tools.ComputerToolsetHoldKey, tools.ComputerToolsetWait,
}

// tsToolsetAccepts reports whether the tool's input schema accepts the value.
func tsToolsetAccepts(t *testing.T, tool types.Tool, value map[string]interface{}) bool {
	t.Helper()
	params, ok := tool.Parameters.(map[string]interface{})
	if !ok {
		t.Fatalf("tool parameters are %T", tool.Parameters)
	}
	return schema.NewSimpleJSONSchema(params).Validator().Validate(value) == nil
}

// TS: packages/anthropic/src/tool/computer-toolset_20260801.test.ts :: computerToolset_20260801 > should allow %s by default
func TestTSPortComputerToolsetAllowsEveryMemberByDefault(t *testing.T) {
	tool := tools.ComputerToolset20260801(tools.ComputerToolset20260801Config{})
	for _, action := range tsComputerToolsetMembers {
		t.Run(string(action), func(t *testing.T) {
			if !tsToolsetAccepts(t, tool, map[string]interface{}{"action": string(action)}) {
				t.Errorf("action %s rejected by default", action)
			}
		})
	}
}

// TS: packages/anthropic/src/tool/computer-toolset_20260801.test.ts :: computerToolset_20260801 > should reject disabled members in its local input schema
func TestTSPortComputerToolsetRejectsDisabledMember(t *testing.T) {
	off := false
	tool := tools.ComputerToolset20260801(tools.ComputerToolset20260801Config{Configs: map[tools.ComputerToolset20260801Member]tools.ComputerToolset20260801MemberConfig{
		tools.ComputerToolsetWait: {Enabled: &off},
	}})
	if tsToolsetAccepts(t, tool, map[string]interface{}{"action": "wait", "duration": 0}) {
		t.Error("a disabled member (wait) was accepted")
	}
	// Non-vacuity: the schema is not rejecting everything.
	if !tsToolsetAccepts(t, tool, map[string]interface{}{"action": "screenshot"}) {
		t.Error("an enabled member (screenshot) was rejected")
	}
}

// TS: packages/anthropic/src/tool/computer-toolset_20260801.test.ts :: computerToolset_20260801 > should preserve enabled and deferred members
func TestTSPortComputerToolsetPreservesEnabledAndDeferredMembers(t *testing.T) {
	on, deferred := true, true
	tool := tools.ComputerToolset20260801(tools.ComputerToolset20260801Config{Configs: map[tools.ComputerToolset20260801Member]tools.ComputerToolset20260801MemberConfig{
		tools.ComputerToolsetScreenshot: {Enabled: &on},
		tools.ComputerToolsetWait:       {DeferLoading: &deferred},
	}})
	for _, action := range []string{"screenshot", "wait", "cursor_position"} {
		if !tsToolsetAccepts(t, tool, map[string]interface{}{"action": action}) {
			t.Errorf("action %s rejected", action)
		}
	}
}

// TS: packages/anthropic/src/tool/computer-toolset_20260801.test.ts :: computerToolset_20260801 > should reject every member when all are disabled
func TestTSPortComputerToolsetRejectsEveryMemberWhenAllDisabled(t *testing.T) {
	off := false
	configs := map[tools.ComputerToolset20260801Member]tools.ComputerToolset20260801MemberConfig{}
	for _, m := range tsComputerToolsetMembers {
		configs[m] = tools.ComputerToolset20260801MemberConfig{Enabled: &off}
	}
	tool := tools.ComputerToolset20260801(tools.ComputerToolset20260801Config{Configs: configs})
	for _, action := range tsComputerToolsetMembers {
		if tsToolsetAccepts(t, tool, map[string]interface{}{"action": string(action)}) {
			t.Errorf("action %s accepted although every member is disabled", action)
		}
	}
}
