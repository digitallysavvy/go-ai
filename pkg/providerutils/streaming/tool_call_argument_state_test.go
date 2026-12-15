package streaming

import "testing"

// Ports TS startsWithStructuredValue tests
// (provider-utils/src/streaming-tool-call-argument-state.test.ts).
// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: startsWithStructuredValue > returns true for %j
// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: startsWithStructuredValue > returns false for %j
func TestStartsWithStructuredValue(t *testing.T) {
	trueCases := []string{"{}", "  {", "[]", "\n["}
	for _, v := range trueCases {
		if !StartsWithStructuredValue(v) {
			t.Errorf("StartsWithStructuredValue(%q) = false, want true", v)
		}
	}

	falseCases := []string{"", "   ", "1", `"value"`}
	for _, v := range falseCases {
		if StartsWithStructuredValue(v) {
			t.Errorf("StartsWithStructuredValue(%q) = true, want false", v)
		}
	}
}

// Ports TS StreamingToolCallArgumentState tests
// (provider-utils/src/streaming-tool-call-argument-state.test.ts).
// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: StreamingToolCallArgumentState > tracks a structured value across deltas
func TestStreamingToolCallArgumentState_TracksStructuredValueAcrossDeltas(t *testing.T) {
	state := NewStreamingToolCallArgumentState(`  {"value":`)
	if state.HasCompleteStructuredValue() {
		t.Fatal("expected incomplete before closing brace")
	}
	state.Append("1}")
	if !state.HasCompleteStructuredValue() {
		t.Fatal("expected complete after closing brace")
	}
}

// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: StreamingToolCallArgumentState > tracks nested objects and arrays
func TestStreamingToolCallArgumentState_TracksNestedObjectsAndArrays(t *testing.T) {
	state := NewStreamingToolCallArgumentState(`[{"value":{"items":[1,2]}}]`)
	if !state.HasCompleteStructuredValue() {
		t.Fatal("expected complete nested structure")
	}
}

// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: StreamingToolCallArgumentState > ignores structural characters inside strings
func TestStreamingToolCallArgumentState_IgnoresStructuralCharsInsideStrings(t *testing.T) {
	state := NewStreamingToolCallArgumentState(`{"value":"braces: } ] { ["}`)
	if !state.HasCompleteStructuredValue() {
		t.Fatal("expected complete; bracket-like chars inside a string must not affect structure")
	}
}

// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: StreamingToolCallArgumentState > handles escaped quotes across deltas
func TestStreamingToolCallArgumentState_HandlesEscapedQuotesAcrossDeltas(t *testing.T) {
	state := NewStreamingToolCallArgumentState(`{"value":"escaped quote: \"`)
	if state.HasCompleteStructuredValue() {
		t.Fatal("expected incomplete: the escaped quote must not close the string")
	}
	state.Append(` still in string"}`)
	if !state.HasCompleteStructuredValue() {
		t.Fatal("expected complete after the real closing quote and brace")
	}
}

// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: StreamingToolCallArgumentState > can begin after an empty or whitespace-only delta
func TestStreamingToolCallArgumentState_CanBeginAfterWhitespaceOnlyDelta(t *testing.T) {
	state := NewStreamingToolCallArgumentState("  ")
	state.Append("[")
	if state.HasCompleteStructuredValue() {
		t.Fatal("expected incomplete with an open array")
	}
	state.Append("]")
	if !state.HasCompleteStructuredValue() {
		t.Fatal("expected complete once the array closes")
	}
}

// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: StreamingToolCallArgumentState > does not treat scalar arguments as a complete structured value
func TestStreamingToolCallArgumentState_ScalarIsNeverComplete(t *testing.T) {
	state := NewStreamingToolCallArgumentState("12")
	if state.HasCompleteStructuredValue() {
		t.Fatal("a scalar argument must never be treated as a complete structured value")
	}
}

// TS: packages/provider-utils/src/streaming-tool-call-argument-state.test.ts :: StreamingToolCallArgumentState > does not recover mismatched structures as complete
func TestStreamingToolCallArgumentState_MismatchedStructureNeverRecoversAsComplete(t *testing.T) {
	state := NewStreamingToolCallArgumentState(`{"value":]`)
	state.Append("}")
	if state.HasCompleteStructuredValue() {
		t.Fatal("a mismatched closing bracket must never be treated as complete")
	}
}
