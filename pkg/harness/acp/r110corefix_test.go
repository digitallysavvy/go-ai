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

type r110corefixMarshaler struct{ V any }

func (m r110corefixMarshaler) MarshalJSON() ([]byte, error) { return json.Marshal(m.V) }

// rejectCyclicSettings must end a start with an error for a value the digests
// cannot encode (a panic in stableStringify before).
func TestR110corefixRejectCyclicSettingsRejectsWhatCannotBeEncoded(t *testing.T) {
	cyc := map[string]any{}
	cyc["self"] = cyc
	for name, v := range map[string]any{
		"cycle behind a marshaler": r110corefixMarshaler{V: cyc},
		"func":                     func() {},
		"chan":                     make(chan int),
		"invalid json.Number":      json.Number("not-a-number"),
		"invalid json.RawMessage":  json.RawMessage("{"),
	} {
		s := Settings{MCPServers: map[string]any{"x": v}}
		err := rejectCyclicSettings(s)
		if err == nil {
			t.Errorf("%s: accepted", name)
			continue
		}
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: panicked after the check: %v", name, r)
				}
			}()
			_ = err
		}()
	}
	if err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"x": map[string]any{"url": "u", "n": 1.5}}, SessionMeta: map[string]any{"a": []any{1, "b"}}}); err != nil {
		t.Errorf("ordinary settings rejected: %v", err)
	}
}
