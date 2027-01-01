package ai_test

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providers/google"
)

// Was red (finding M1, tsportred): a provider-built StreamProviderError with
// a 3-digit string code and no status ("429") kept StatusCode nil and
// IsRetryable false. TS normalizeStreamProviderError reads the status from
// the provider stream error's own code (getHttpStatusCode(details.code));
// Go does the same since ruling 4 (NewStreamProviderError).

// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual Google Interactions error event without merging type and code
func TestTSPortCore9b_StreamProviderErrorGoogleInteractions(t *testing.T) {
	m := tsp9bM
	data := m("event_type", "error", "event_id", "event-error", "error", m("code", "429", "message", "Rate limit reached"))
	p := google.New(google.Config{APIKey: "test-api-key", BaseURL: "https://api.test.com/google", HTTPClient: tsp9bSSEClient(tsp9bJSONText(t, data))})
	model, err := p.Interactions("gemini-2.5-flash")
	tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
		message: "Rate limit reached", errType: "error", code: "429", statusCode: 429, isRetryable: true, data: data,
	})
}
