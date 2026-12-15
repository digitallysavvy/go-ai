package harness

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports validate-tool-call.test.ts. TS validateToolCall is the pair
// toolCallPartToCall + ai.ParseToolCall in Go (see classifyAndValidateToolCall).

func tsVTCBashTool() types.Tool {
	return types.Tool{Name: "bash", Description: "Run a shell command", Parameters: map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"command": map[string]interface{}{"type": "string"}},
		"required":   []interface{}{"command"},
	}}
}

func tsValidateToolCall(t *testing.T, harnessID string, event *ToolCallPart, tools []types.Tool) types.ToolCall {
	t.Helper()
	parsed, err := ai.ParseToolCall(context.Background(), ai.ParseToolCallOptions{
		ToolCall: toolCallPartToCall(event, harnessID),
		Tools:    tools,
	})
	if err != nil {
		t.Fatalf("ParseToolCall error: %v", err)
	}
	return parsed
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > parses a valid tool-call input against the merged tool schema
func TestTSValidateToolCallParsesValidInput(t *testing.T) {
	got := tsValidateToolCall(t, "claude-code", &ToolCallPart{
		ToolCallID: "c1", ToolName: "bash", Input: `{"command":"ls"}`, NativeName: "Bash", ProviderExecuted: true,
	}, []types.Tool{tsVTCBashTool()})
	if got.ID != "c1" || got.ToolName != "bash" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"command": "ls"}) || !got.ProviderExecuted {
		t.Fatalf("call = %+v", got)
	}
	want := map[string]interface{}{"claude-code": map[string]interface{}{"nativeToolName": "Bash"}}
	if !reflect.DeepEqual(got.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", got.ProviderMetadata, want)
	}
	if got.Invalid {
		t.Fatal("call must not be invalid")
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > marks the part invalid when the input fails the schema
func TestTSValidateToolCallMarksSchemaFailureInvalid(t *testing.T) {
	got := tsValidateToolCall(t, "claude-code", &ToolCallPart{
		ToolCallID: "c2", ToolName: "bash", Input: `{"foo":"bar"}`, NativeName: "Bash", ProviderExecuted: true,
	}, []types.Tool{tsVTCBashTool()})
	if got.ID != "c2" || got.ToolName != "bash" || !got.Invalid {
		t.Fatalf("call = %+v", got)
	}
	want := map[string]interface{}{"claude-code": map[string]interface{}{"nativeToolName": "Bash"}}
	if !reflect.DeepEqual(got.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", got.ProviderMetadata, want)
	}
	// raw parsed JSON preserved on the invalid path
	if !reflect.DeepEqual(got.Arguments, map[string]interface{}{"foo": "bar"}) {
		t.Fatalf("Arguments = %#v, want {foo: bar}", got.Arguments)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > marks the part invalid and dynamic when the tool is not declared
func TestTSValidateToolCallUndeclaredToolInvalidDynamic(t *testing.T) {
	got := tsValidateToolCall(t, "fake", &ToolCallPart{ToolCallID: "c3", ToolName: "unknown", Input: `{"x":1}`}, []types.Tool{tsVTCBashTool()})
	if got.ID != "c3" || got.ToolName != "unknown" || !got.Invalid || !got.Dynamic || got.Error == nil {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > accepts an undeclared provider-executed dynamic tool
func TestTSValidateToolCallAcceptsUndeclaredProviderExecutedDynamic(t *testing.T) {
	got := tsValidateToolCall(t, "fake", &ToolCallPart{
		ToolCallID: "c4", ToolName: "runtimeTool", Input: `{"value":"test"}`, ProviderExecuted: true, Dynamic: true,
	}, []types.Tool{tsVTCBashTool()})
	if got.ID != "c4" || got.ToolName != "runtimeTool" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"value": "test"}) || !got.ProviderExecuted || !got.Dynamic || got.Invalid {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > parses a provider-executed dynamic tool without a static tool set
func TestTSValidateToolCallProviderExecutedDynamicWithoutTools(t *testing.T) {
	got := tsValidateToolCall(t, "fake", &ToolCallPart{
		ToolCallID: "c4-replacement", ToolName: "bash", Input: `{"query":"test"}`, ProviderExecuted: true, Dynamic: true,
	}, nil)
	if got.ID != "c4-replacement" || got.ToolName != "bash" || !reflect.DeepEqual(got.Arguments, map[string]interface{}{"query": "test"}) || !got.ProviderExecuted || !got.Dynamic || got.Invalid {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > marks malformed provider-executed dynamic input invalid without a static tool set
func TestTSValidateToolCallMalformedDynamicWithoutTools(t *testing.T) {
	got := tsValidateToolCall(t, "fake", &ToolCallPart{
		ToolCallID: "c4-malformed", ToolName: "bash", Input: `{`, ProviderExecuted: true, Dynamic: true,
	}, nil)
	if got.ID != "c4-malformed" || got.ToolName != "bash" || !got.Invalid || !got.Dynamic {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > omits providerExecuted when the bridge did not set it
func TestTSValidateToolCallOmitsProviderExecutedWhenUnset(t *testing.T) {
	// Go has no undefined: ProviderExecutedOmitted (set by DecodeStreamPart for a
	// frame without the key) is the "not set" state.
	got := tsValidateToolCall(t, "fake", &ToolCallPart{
		ToolCallID: "c5", ToolName: "bash", Input: `{"command":"ls"}`, ProviderExecutedOmitted: true,
	}, []types.Tool{tsVTCBashTool()})
	if got.ProviderExecuted || got.ProviderExecutedSet {
		t.Fatalf("providerExecuted = %v (set %v), want unset", got.ProviderExecuted, got.ProviderExecutedSet)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > treats an empty input string as an empty object before validating
func TestTSValidateToolCallEmptyInputIsEmptyObject(t *testing.T) {
	empty := types.Tool{Name: "empty", Description: "No args", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}
	got := tsValidateToolCall(t, "fake", &ToolCallPart{ToolCallID: "c6", ToolName: "empty", Input: "", ProviderExecuted: true}, []types.Tool{empty})
	if got.ID != "c6" || got.ToolName != "empty" || got.Invalid || len(got.Arguments) != 0 || got.Arguments == nil {
		t.Fatalf("call = %+v", got)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > merges the native tool name into the harness namespace without mutating existing metadata
func TestTSValidateToolCallMergesNativeNameWithoutMutation(t *testing.T) {
	providerMetadata := ProviderMetadata{"runtime": {"existing": "value"}, "other": {"existing": "other value"}}
	got := tsValidateToolCall(t, "runtime", &ToolCallPart{
		ToolCallID: "c1", ToolName: "bash", Input: `{"command":"echo hello"}`, NativeName: "Bash", ProviderExecuted: true, ProviderMetadata: providerMetadata,
	}, []types.Tool{tsVTCBashTool()})
	want := map[string]interface{}{
		"runtime": map[string]interface{}{"existing": "value", "nativeToolName": "Bash"},
		"other":   map[string]interface{}{"existing": "other value"},
	}
	if !reflect.DeepEqual(got.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", got.ProviderMetadata, want)
	}
	orig := ProviderMetadata{"runtime": {"existing": "value"}, "other": {"existing": "other value"}}
	if !reflect.DeepEqual(providerMetadata, orig) {
		t.Fatalf("input metadata mutated: %#v", providerMetadata)
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > preserves existing metadata when nativeName is %s
func TestTSValidateToolCallPreservesMetadataWhenNativeNameSameOrAbsent(t *testing.T) {
	for _, nativeName := range []string{"", "bash"} {
		providerMetadata := ProviderMetadata{"runtime": {"existing": "value"}}
		got := tsValidateToolCall(t, "runtime", &ToolCallPart{
			ToolCallID: "c1", ToolName: "bash", Input: `{"command":"echo hello"}`, NativeName: nativeName, ProviderMetadata: providerMetadata,
		}, []types.Tool{tsVTCBashTool()})
		want := map[string]interface{}{"runtime": map[string]interface{}{"existing": "value"}}
		if !reflect.DeepEqual(got.ProviderMetadata, want) {
			t.Errorf("nativeName %q: providerMetadata = %#v, want %#v", nativeName, got.ProviderMetadata, want)
		}
	}
}

// TS: packages/harness/src/agent/internal/validate-tool-call.test.ts :: validateToolCall > does not add metadata when nativeName is %s
func TestTSValidateToolCallAddsNoMetadataWhenNativeNameSameOrAbsent(t *testing.T) {
	for _, nativeName := range []string{"", "bash"} {
		got := tsValidateToolCall(t, "runtime", &ToolCallPart{
			ToolCallID: "c1", ToolName: "bash", Input: `{"command":"echo hello"}`, NativeName: nativeName,
		}, []types.Tool{tsVTCBashTool()})
		if got.ProviderMetadata != nil {
			t.Errorf("nativeName %q: providerMetadata = %#v, want nil", nativeName, got.ProviderMetadata)
		}
	}
}
