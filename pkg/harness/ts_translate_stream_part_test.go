package harness

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ports translate-stream-part.test.ts with the TS inputs and expected values
// (translate_test.go holds the older, looser ports).

func tsJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > forwards streaming tool input events
func TestTSTranslateForwardsStreamingToolInputEvents(t *testing.T) {
	events := []StreamPart{
		&ToolInputStartPart{ID: "c1", ToolName: "write", ProviderExecuted: true},
		&ToolInputDeltaPart{ID: "c1", Delta: `{"path":"notes.md"`},
		&ToolInputEndPart{ID: "c1"},
	}
	var out []provider.StreamChunk
	for _, e := range events {
		out = append(out, TranslatePart(e, TranslateOptions{})...)
	}
	if len(out) != 3 {
		t.Fatalf("chunks = %+v, want 3", out)
	}
	if c := out[0]; c.Type != provider.ChunkTypeToolInputStart || c.ToolCall == nil || c.ToolCall.ID != "c1" || c.ToolCall.ToolName != "write" || !c.ToolCall.ProviderExecuted {
		t.Fatalf("start = %+v", c)
	}
	if c := out[1]; c.Type != provider.ChunkTypeToolInputDelta || c.ID != "c1" || c.Text != `{"path":"notes.md"` {
		t.Fatalf("delta = %+v", c)
	}
	if c := out[2]; c.Type != provider.ChunkTypeToolInputEnd || c.ID != "c1" || c.ToolCall == nil || c.ToolCall.ID != "c1" {
		t.Fatalf("end = %+v", c)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > returns no parts for a tool-call event (validation is handled by run-prompt)
func TestTSTranslateToolCallReturnsNoParts(t *testing.T) {
	out := TranslatePart(&ToolCallPart{ToolCallID: "c1", ToolName: "bash", Input: `{"command":"ls"}`, NativeName: "Bash", ProviderExecuted: true}, TranslateOptions{})
	if len(out) != 0 {
		t.Fatalf("chunks = %+v, want none", out)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > preserves dynamic on a tool-result event
func TestTSTranslatePreservesDynamicOnToolResult(t *testing.T) {
	out := TranslatePart(&ToolResultPart{ToolCallID: "c1", ToolName: "mcp__weather__current", Result: map[string]any{"temperature": 72}, IsError: false, Dynamic: true}, TranslateOptions{})
	if len(out) != 1 || out[0].Type != provider.ChunkTypeToolResult {
		t.Fatalf("chunks = %+v", out)
	}
	tr := out[0].ToolResult
	if tr.ToolCallID != "c1" || tr.ToolName != "mcp__weather__current" || !tr.Dynamic {
		t.Fatalf("tool result = %+v", tr)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > restores tool-result input and execution origin from its tool call
func TestTSTranslateRestoresToolResultInputAndOrigin(t *testing.T) {
	out := TranslatePart(
		&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: map[string]any{"temperature": 72}},
		TranslateOptions{GetToolCall: func(string) (ToolCallInfo, bool) {
			return ToolCallInfo{Input: map[string]any{"city": "San Francisco"}, ProviderExecuted: true}, true
		}},
	)
	if len(out) != 1 || out[0].Type != provider.ChunkTypeToolResult {
		t.Fatalf("chunks = %+v", out)
	}
	tr := out[0].ToolResult
	if tr.ToolCallID != "c1" || !reflect.DeepEqual(tr.Input, map[string]any{"city": "San Francisco"}) ||
		!reflect.DeepEqual(tr.Result, map[string]any{"temperature": 72}) || !tr.ProviderExecuted {
		t.Fatalf("tool result = %+v", tr)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > translates a failed tool-result into a provider-executed tool-error
func TestTSTranslateFailedToolResultIsProviderExecutedToolError(t *testing.T) {
	out := TranslatePart(&ToolResultPart{
		ToolCallID: "c1", ToolName: "bash", Result: "bash: command not found: pnpmm", IsError: true,
		ProviderMetadata: ProviderMetadata{"claude-code": {"subtype": "error_during_execution"}},
	}, TranslateOptions{})
	if len(out) != 1 {
		t.Fatalf("chunks = %+v", out)
	}
	tr := out[0].ToolResult
	if tr == nil || tr.Error == nil || tr.ToolCallID != "c1" || tr.ToolName != "bash" || tr.Input != nil {
		t.Fatalf("tool error = %+v", tr)
	}
	if tr.Result != "bash: command not found: pnpmm" || tr.Error.Error() != "bash: command not found: pnpmm" {
		t.Fatalf("error value = %v / %v", tr.Result, tr.Error)
	}
	if !tr.ProviderExecuted || !tr.ProviderExecutedSet {
		t.Fatalf("providerExecuted = %v (set %v), want true", tr.ProviderExecuted, tr.ProviderExecutedSet)
	}
	want := `{"claude-code":{"subtype":"error_during_execution"}}`
	if got := tsJSON(t, tr.ProviderMetadata); got != want {
		t.Fatalf("providerMetadata = %s, want %s", got, want)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > translates a failed host tool result into a tool-error that is not provider-executed
func TestTSTranslateFailedHostToolResultNotProviderExecuted(t *testing.T) {
	out := TranslatePart(
		&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: map[string]any{"error": "Error: boom"}, IsError: true},
		TranslateOptions{IsProviderExecuted: func(string) bool { return false }},
	)
	if len(out) != 1 {
		t.Fatalf("chunks = %+v", out)
	}
	tr := out[0].ToolResult
	if tr == nil || tr.Error == nil || tr.ToolCallID != "c1" || tr.ToolName != "weather" || tr.Input != nil {
		t.Fatalf("tool error = %+v", tr)
	}
	if !reflect.DeepEqual(tr.Result, map[string]any{"error": "Error: boom"}) {
		t.Fatalf("error value = %#v", tr.Result)
	}
	if tr.ProviderExecuted || !tr.ProviderExecutedSet {
		t.Fatalf("providerExecuted = %v (set %v), want explicit false", tr.ProviderExecuted, tr.ProviderExecutedSet)
	}
	if tr.ProviderMetadata != nil {
		t.Fatalf("providerMetadata = %v, want none", tr.ProviderMetadata)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > preserves dynamic on a failed tool-result
func TestTSTranslatePreservesDynamicOnFailedToolResult(t *testing.T) {
	out := TranslatePart(&ToolResultPart{ToolCallID: "c1", ToolName: "mcp__weather__current", Result: map[string]any{"message": "upstream timeout"}, IsError: true, Dynamic: true}, TranslateOptions{})
	if len(out) != 1 {
		t.Fatalf("chunks = %+v", out)
	}
	tr := out[0].ToolResult
	if tr == nil || tr.Error == nil || tr.ToolCallID != "c1" || tr.ToolName != "mcp__weather__current" ||
		!reflect.DeepEqual(tr.Result, map[string]any{"message": "upstream timeout"}) || !tr.ProviderExecuted || !tr.Dynamic {
		t.Fatalf("tool error = %+v", tr)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > restores tool-error input from its provider-executed tool call
func TestTSTranslateRestoresToolErrorInput(t *testing.T) {
	out := TranslatePart(
		&ToolResultPart{ToolCallID: "c1", ToolName: "weather", Result: "upstream timeout", IsError: true},
		TranslateOptions{GetToolCall: func(string) (ToolCallInfo, bool) {
			return ToolCallInfo{Input: map[string]any{"city": "San Francisco"}, ProviderExecuted: true}, true
		}},
	)
	if len(out) != 1 {
		t.Fatalf("chunks = %+v", out)
	}
	tr := out[0].ToolResult
	if tr == nil || tr.Error == nil || tr.ToolCallID != "c1" || !reflect.DeepEqual(tr.Input, map[string]any{"city": "San Francisco"}) ||
		tr.Result != "upstream timeout" || !tr.ProviderExecuted {
		t.Fatalf("tool error = %+v", tr)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > fans file-change out into a dynamic provider-executed tool-call + tool-result pair
func TestTSTranslateFileChangeFansOut(t *testing.T) {
	out := TranslatePart(&FileChangePart{Event: FileChangeCreate, Path: "notes.md"}, TranslateOptions{})
	if len(out) != 2 {
		t.Fatalf("chunks = %+v, want 2", out)
	}
	call, result := out[0], out[1]
	if call.Type != provider.ChunkTypeToolCall || call.ToolCall.ToolName != "fileChange" ||
		tsJSON(t, call.ToolCall.Arguments) != `{"event":"create","path":"notes.md"}` || !call.ToolCall.Dynamic || !call.ToolCall.ProviderExecuted {
		t.Fatalf("call = %+v", call.ToolCall)
	}
	if result.Type != provider.ChunkTypeToolResult || result.ToolResult.ToolName != "fileChange" ||
		tsJSON(t, result.ToolResult.Result) != `{"event":"create","path":"notes.md"}` || !result.ToolResult.Dynamic || !result.ToolResult.ProviderExecuted {
		t.Fatalf("result = %+v", result.ToolResult)
	}
	// The synthetic pair shares one tool-call id.
	if result.ToolResult.ToolCallID != call.ToolCall.ID || !strings.HasPrefix(call.ToolCall.ID, "harness-file-change-") {
		t.Fatalf("ids = %q / %q", call.ToolCall.ID, result.ToolResult.ToolCallID)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > fans compaction out into a dynamic provider-executed tool-call + tool-result pair with empty input and metadata output
func TestTSTranslateCompactionFansOut(t *testing.T) {
	before, after := 120000.0, 38000.0
	out := TranslatePart(&CompactionPart{Trigger: CompactionTriggerAuto, Summary: "Summarized the earlier conversation.", TokensBefore: &before, TokensAfter: &after}, TranslateOptions{})
	if len(out) != 2 {
		t.Fatalf("chunks = %+v, want 2", out)
	}
	call, result := out[0], out[1]
	if call.Type != provider.ChunkTypeToolCall || call.ToolCall.ToolName != "compaction" || tsJSON(t, call.ToolCall.Arguments) != `{}` || !call.ToolCall.Dynamic || !call.ToolCall.ProviderExecuted {
		t.Fatalf("call = %+v", call.ToolCall)
	}
	tr := result.ToolResult
	if result.Type != provider.ChunkTypeToolResult || tr.ToolName != "compaction" || tsJSON(t, tr.Input) != `{}` || !tr.Dynamic || !tr.ProviderExecuted {
		t.Fatalf("result = %+v", tr)
	}
	want := map[string]any{"trigger": "auto", "summary": "Summarized the earlier conversation.", "tokensBefore": 120000.0, "tokensAfter": 38000.0}
	var got map[string]any
	if err := json.Unmarshal([]byte(tsJSON(t, tr.Result)), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("output = %#v (%v), want %#v", got, err, want)
	}
	if tr.ToolCallID != call.ToolCall.ID || !strings.HasPrefix(call.ToolCall.ID, "harness-compaction-") {
		t.Fatalf("ids = %q / %q", call.ToolCall.ID, tr.ToolCallID)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > omits optional token fields on the compaction output when absent
func TestTSTranslateCompactionOmitsAbsentTokenFields(t *testing.T) {
	out := TranslatePart(&CompactionPart{Trigger: CompactionTriggerManual, Summary: "Compacted."}, TranslateOptions{})
	if len(out) != 2 {
		t.Fatalf("chunks = %+v", out)
	}
	if got, want := tsJSON(t, out[1].ToolResult.Result), `{"summary":"Compacted.","trigger":"manual"}`; got != want {
		t.Fatalf("output = %s, want %s", got, want)
	}
}

// TS: packages/harness/src/agent/internal/translate-stream-part.test.ts :: translateStreamPart > returns empty for events consumed internally (stream-start, finish-step, finish)
func TestTSTranslateInternalEventsReturnEmpty(t *testing.T) {
	for _, p := range []StreamPart{
		&StreamStartPart{},
		&FinishStepPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}},
		&FinishPart{FinishReason: FinishReason{Unified: FinishReasonStop, Raw: "stop"}},
	} {
		if out := TranslatePart(p, TranslateOptions{}); len(out) != 0 {
			t.Errorf("%T: chunks = %+v, want none", p, out)
		}
	}
}
