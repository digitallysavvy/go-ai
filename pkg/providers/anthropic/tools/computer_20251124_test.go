package tools

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestComputer20251124_Basic(t *testing.T) {
	tool := Computer20251124(Computer20251124Args{
		DisplayWidthPx:  1920,
		DisplayHeightPx: 1080,
		EnableZoom:      boolPtrZoom(false),
	})

	assert.Equal(t, "anthropic.computer_20251124", tool.Name)
	assert.NotEmpty(t, tool.Description)
	assert.False(t, tool.ProviderExecuted)
	assert.NotNil(t, tool.Parameters)
	assert.Nil(t, tool.Execute)
}

func TestComputer20251124_WithZoom(t *testing.T) {
	tool := Computer20251124(Computer20251124Args{
		DisplayWidthPx:  1920,
		DisplayHeightPx: 1080,
		EnableZoom:      boolPtrZoom(true),
	})

	assert.Contains(t, tool.Description, "zoom")

	// Verify schema includes zoom action
	params, ok := tool.Parameters.(map[string]interface{})
	require.True(t, ok)

	properties, ok := params["properties"].(map[string]interface{})
	require.True(t, ok)

	action, ok := properties["action"].(map[string]interface{})
	require.True(t, ok)

	actionEnum, ok := action["enum"].([]string)
	require.True(t, ok)

	assert.Contains(t, actionEnum, "zoom")
}

func TestComputer20251124_WithoutZoom(t *testing.T) {
	tool := Computer20251124(Computer20251124Args{
		DisplayWidthPx:  1920,
		DisplayHeightPx: 1080,
		EnableZoom:      boolPtrZoom(false),
	})

	// TS's zod schema always lists zoom (and scroll_amount is a number).
	params, ok := tool.Parameters.(map[string]interface{})
	require.True(t, ok)

	properties, ok := params["properties"].(map[string]interface{})
	require.True(t, ok)

	action, ok := properties["action"].(map[string]interface{})
	require.True(t, ok)

	actionEnum, ok := action["enum"].([]string)
	require.True(t, ok)

	assert.Contains(t, actionEnum, "zoom")
	sa := properties["scroll_amount"].(map[string]interface{})
	assert.Equal(t, "number", sa["type"])
}

func TestComputer20251124_WithDisplayNumber(t *testing.T) {
	displayNum := 1
	tool := Computer20251124(Computer20251124Args{
		DisplayWidthPx:  1920,
		DisplayHeightPx: 1080,
		DisplayNumber:   &displayNum,
		EnableZoom:      boolPtrZoom(false),
	})

	assert.Contains(t, tool.Description, "display 1")
}

func TestComputer20251124_SchemaValidation(t *testing.T) {
	tool := Computer20251124(Computer20251124Args{
		DisplayWidthPx:  1920,
		DisplayHeightPx: 1080,
	})

	params, ok := tool.Parameters.(map[string]interface{})
	require.True(t, ok)

	// Verify required fields
	required, ok := params["required"].([]string)
	require.True(t, ok)
	assert.Contains(t, required, "action")

	// Verify all expected properties exist
	properties, ok := params["properties"].(map[string]interface{})
	require.True(t, ok)

	expectedProps := []string{
		"action",
		"coordinate",
		"duration",
		"scroll_amount",
		"scroll_direction",
		"start_coordinate",
		"text",
	}

	for _, prop := range expectedProps {
		assert.Contains(t, properties, prop)
	}
}

func TestComputer20251124_AllActions(t *testing.T) {
	tool := Computer20251124(Computer20251124Args{
		DisplayWidthPx:  1920,
		DisplayHeightPx: 1080,
		EnableZoom:      boolPtrZoom(true),
	})

	params, ok := tool.Parameters.(map[string]interface{})
	require.True(t, ok)

	properties, ok := params["properties"].(map[string]interface{})
	require.True(t, ok)

	action, ok := properties["action"].(map[string]interface{})
	require.True(t, ok)

	actionEnum, ok := action["enum"].([]string)
	require.True(t, ok)

	expectedActions := []string{
		"key", "hold_key", "type", "cursor_position",
		"mouse_move", "left_mouse_down", "left_mouse_up",
		"left_click", "left_click_drag", "right_click",
		"middle_click", "double_click", "triple_click",
		"scroll", "wait", "screenshot", "zoom",
	}

	assert.ElementsMatch(t, expectedActions, actionEnum)
}

func TestComputer20250124_SchemaMatchesTS(t *testing.T) {
	tool := Computer20250124(Computer20241022Args{DisplayWidthPx: 1, DisplayHeightPx: 1})
	props := tool.Parameters.(map[string]interface{})["properties"].(map[string]interface{})
	enum := props["action"].(map[string]interface{})["enum"].([]string)
	assert.Contains(t, enum, "scroll")
	assert.Contains(t, enum, "hold_key")
	assert.NotContains(t, enum, "zoom")
	assert.Len(t, enum, 16)
	assert.NotContains(t, props, "region")
	assert.Contains(t, props, "duration")
	assert.Contains(t, props, "scroll_direction")
	// 20251124 keeps zoom (the shared builder must not be mutated)
	tool2 := Computer20251124(Computer20251124Args{DisplayWidthPx: 1, DisplayHeightPx: 1})
	enum2 := tool2.Parameters.(map[string]interface{})["properties"].(map[string]interface{})["action"].(map[string]interface{})["enum"].([]string)
	assert.Contains(t, enum2, "zoom")
}

func TestComputerToolset20260801_SchemaAndEmptyConfigs(t *testing.T) {
	tool := ComputerToolset20260801(ComputerToolset20260801Config{Configs: map[ComputerToolset20260801Member]ComputerToolset20260801MemberConfig{}})
	props := tool.Parameters.(map[string]interface{})["properties"].(map[string]interface{})
	enum := props["action"].(map[string]interface{})["enum"].([]string)
	assert.Equal(t, "screenshot", enum[0])
	assert.Len(t, enum, 17)
	assert.Contains(t, props, "repeat")
	assert.Contains(t, props, "region")
	m := tool.ProviderOptions.(*computerToolset20260801Opts).ToAnthropicAPIMap()
	_, ok := m["configs"]
	assert.True(t, ok, "TS emits configs:{} when configs is {}")
	m = ComputerToolset20260801(ComputerToolset20260801Config{}).ProviderOptions.(*computerToolset20260801Opts).ToAnthropicAPIMap()
	_, ok = m["configs"]
	assert.False(t, ok)
}
