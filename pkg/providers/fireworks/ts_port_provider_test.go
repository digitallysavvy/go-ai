package fireworks

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tpErrorEnvelope sends one chat request that the server answers with status
// and body, and returns the resulting ProviderError.
func tpErrorEnvelope(t *testing.T, status int, body string) *providererrors.ProviderError {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("error = %T %v", err, err)
	}
	return pe
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > errorStructure > should parse the object error envelope Fireworks returns
func TestTSPortErrorStructureObjectEnvelope(t *testing.T) {
	const msg = "Extra inputs are not permitted, field: 'promptCacheKey', value: 'x'"
	pe := tpErrorEnvelope(t, 400, `{"error":{"object":"error","type":"invalid_request_error","code":"invalid_request_error","message":"Extra inputs are not permitted, field: 'promptCacheKey', value: 'x'"}}`)
	if pe.Message != msg {
		t.Fatalf("Message = %q", pe.Message)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > errorStructure > should parse an error envelope with a null param and numeric code
func TestTSPortErrorStructureNullParamNumericCode(t *testing.T) {
	pe := tpErrorEnvelope(t, 401, `{"error":{"message":"The API key you provided is invalid.","param":null,"code":401,"type":"error"}}`)
	if pe.Message != "The API key you provided is invalid." {
		t.Fatalf("Message = %q", pe.Message)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > errorStructure > should ignore unknown keys alongside the error object
func TestTSPortErrorStructureIgnoresUnknownKeys(t *testing.T) {
	pe := tpErrorEnvelope(t, 404, `{"error":{"message":"Model not found","code":"NOT_FOUND"},"request_id":"chatcmpl-abc123"}`)
	if pe.Message != "Model not found" {
		t.Fatalf("Message = %q", pe.Message)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > errorStructure > should still accept a bare string error
func TestTSPortErrorStructureBareString(t *testing.T) {
	pe := tpErrorEnvelope(t, 500, `{"error":"something went wrong"}`)
	if pe.Message != "something went wrong" {
		t.Fatalf("Message = %q", pe.Message)
	}
}

// TS: packages/fireworks/src/fireworks-provider.test.ts :: FireworksProvider > chatModel > errorStructure > should reject an error object without a message
func TestTSPortErrorStructureRejectsMissingMessage(t *testing.T) {
	// Go analogue of errorSchema.parse throwing: the body is not an API error,
	// so the message is the HTTP status text and Data is nil.
	pe := tpErrorEnvelope(t, 404, `{"error":{"code":"NOT_FOUND"}}`)
	if pe.Message != "Not Found" || pe.Data != nil {
		t.Fatalf("Message = %q Data = %#v", pe.Message, pe.Data)
	}
}
