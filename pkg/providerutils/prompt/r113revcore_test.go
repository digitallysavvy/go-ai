package prompt

import "testing"

type r113revcoreChange struct {
	Type     string `json:"type"`
	ToolName string `json:"toolName"`
	Hook     func() `json:"hook"`
}

// A func member of a provider option (a typed toolChanges entry) is omitted
// and the other members apply, like every other option reader.
func TestR113revcoreAnthropicToolChangesOmitFuncMember(t *testing.T) {
	for name, raw := range map[string]interface{}{
		"typed slice": []r113revcoreChange{{Type: "tool_removal", ToolName: "a", Hook: func() {}}},
		"typed entry": []interface{}{r113revcoreChange{Type: "tool_removal", ToolName: "a", Hook: func() {}}},
	} {
		changes, err := validateAnthropicSystemMessageOptions(map[string]interface{}{"toolChanges": raw})
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(changes) != 1 || changes[0].toolName != "a" {
			t.Errorf("%s: got %+v", name, changes)
		}
	}
}
