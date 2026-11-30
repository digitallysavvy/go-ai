package acp

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestR110corefixNilToolsMarshalAsEmptyArrays(t *testing.T) {
	for name, v := range map[string]any{"ColdSessionState": ColdSessionState{}, "TurnStartConfig": TurnStartConfig{}} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range []string{`"tools":[]`, `"builtinTools":[]`} {
			if !strings.Contains(string(b), want) {
				t.Errorf("%s: %s lacks %s", name, b, want)
			}
		}
	}
	// the pointer form and a populated value keep their members
	b, _ := json.Marshal(&ColdSessionState{Version: 2, BuiltinTools: []BuiltinToolMapping{{ToolName: "t"}}})
	if !strings.Contains(string(b), `"version":2`) || !strings.Contains(string(b), `"toolName":"t"`) {
		t.Errorf("populated value changed: %s", b)
	}
}
