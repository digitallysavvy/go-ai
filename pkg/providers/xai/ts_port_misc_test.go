package xai

import (
	"net/http"
	"testing"
)

// Ports of packages/xai/src/supports-reasoning-effort.test.ts and
// packages/xai/src/xai-error.test.ts.

// TS: packages/xai/src/supports-reasoning-effort.test.ts :: supportsReasoningEffort > should return true for %s
func TestTSPortXAISupportsReasoningEffortTrue(t *testing.T) {
	for _, id := range []string{"grok-4.3", "grok-latest", "grok-4.20-multi-agent", "grok-4.20-multi-agent-0309", "grok-3-mini"} {
		t.Run(id, func(t *testing.T) {
			if !supportsReasoningEffort(id) {
				t.Fatalf("supportsReasoningEffort(%q) = false, want true", id)
			}
		})
	}
}

// TS: packages/xai/src/supports-reasoning-effort.test.ts :: supportsReasoningEffort > should return false for %s
func TestTSPortXAISupportsReasoningEffortFalse(t *testing.T) {
	for _, id := range []string{"grok-4.20-reasoning", "grok-4.20-non-reasoning", "grok-4.20-0309-reasoning", "grok-4.20-0309-non-reasoning"} {
		t.Run(id, func(t *testing.T) {
			if supportsReasoningEffort(id) {
				t.Fatalf("supportsReasoningEffort(%q) = true, want false", id)
			}
		})
	}
}

// TS: packages/xai/src/supports-reasoning-effort.test.ts :: supportsNoneReasoningEffort > should return true for %s
func TestTSPortXAISupportsNoneReasoningEffortTrue(t *testing.T) {
	for _, id := range []string{"grok-4.3", "grok-latest", "grok-4-fast", "grok-4.20-multi-agent", "grok-4.20-multi-agent-0309", "grok-3-mini"} {
		t.Run(id, func(t *testing.T) {
			if !supportsNoneReasoningEffort(id) {
				t.Fatalf("supportsNoneReasoningEffort(%q) = false, want true", id)
			}
		})
	}
}

// TS: packages/xai/src/supports-reasoning-effort.test.ts :: supportsNoneReasoningEffort > should return false for %s
func TestTSPortXAISupportsNoneReasoningEffortFalse(t *testing.T) {
	for _, id := range []string{"grok-4.5", "grok-4.6", "grok-4.7", "grok-4.7-fast", "grok-5", "grok-5.1"} {
		t.Run(id, func(t *testing.T) {
			if supportsNoneReasoningEffort(id) {
				t.Fatalf("supportsNoneReasoningEffort(%q) = true, want false", id)
			}
		})
	}
}

func tsXAIErrorMessage(t *testing.T, body string) string {
	t.Helper()
	h := http.Header{"Content-Type": []string{"application/json"}}
	return newXAIProviderError("xai", 400, h, []byte(body)).Message
}

// TS: packages/xai/src/xai-error.test.ts :: xaiFailedResponseHandler > extracts message from the nested API error shape
func TestTSPortXAIErrorNestedShape(t *testing.T) {
	got := tsXAIErrorMessage(t, `{"error":{"message":"Invalid value: temperature must be between 0 and 2","type":"invalid_request_error","code":"invalid_value"}}`)
	if want := "Invalid value: temperature must be between 0 and 2"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-error.test.ts :: xaiFailedResponseHandler > extracts message and code from responses api error shape
func TestTSPortXAIErrorResponsesShape(t *testing.T) {
	got := tsXAIErrorMessage(t, `{"code":"Client specified an invalid argument","error":"Invalid request content: Each message must have at least one content element."}`)
	if want := "Client specified an invalid argument: Invalid request content: Each message must have at least one content element."; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}

// TS: packages/xai/src/xai-error.test.ts :: xaiFailedResponseHandler > extracts message from text to speech error shape
func TestTSPortXAIErrorTTSShape(t *testing.T) {
	got := tsXAIErrorMessage(t, `{"error":"speed must be between 0.7 and 1.5"}`)
	if want := "speed must be between 0.7 and 1.5"; got != want {
		t.Fatalf("message = %q, want %q", got, want)
	}
}
