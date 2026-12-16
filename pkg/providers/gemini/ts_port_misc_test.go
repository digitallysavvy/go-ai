package gemini

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/google/src/google-prepare-tools.test.ts :: should omit %s when toolChoice is none
func TestTSPortGooglePrepareToolsOmitsProviderToolsWhenToolChoiceNone(t *testing.T) {
	for _, id := range []string{"google.google_search", "google.enterprise_web_search", "google.url_context", "google.code_execution",
		"google.file_search", "google.vertex_rag_store", "google.google_maps", "google.unknown"} {
		for _, modelID := range []string{"gemini-2.5-flash", "gemini-3-flash-preview"} {
			for _, isVertex := range []bool{false, true} {
				got := prepareTools([]types.Tool{{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: "disabled", ProviderArgs: map[string]interface{}{}}},
					types.ToolChoice{Type: types.ToolChoiceNone}, modelID, isVertex)
				// TS toEqual({tools: undefined, toolConfig: undefined, toolWarnings: []})
				assert.NoError(t, got.err, "%s %s %v", id, modelID, isVertex)
				assert.Empty(t, got.tools, "%s %s %v", id, modelID, isVertex)
				assert.Nil(t, got.toolConfig, "%s %s %v", id, modelID, isVertex)
				assert.Empty(t, got.warnings, "%s %s %v", id, modelID, isVertex)
			}
		}
	}
}

// TS: packages/google/src/google-error.test.ts :: googleFailedResponseHandler > preserves google.rpc.RetryInfo in APICallError.data
func TestTSPortGoogleFailedResponsePreservesRetryInfo(t *testing.T) {
	// src/__fixtures__/google-429-retry-info.json
	body := `{
  "error": {
    "code": 429,
    "message": "You exceeded your current quota, please check your plan.",
    "status": "RESOURCE_EXHAUSTED",
    "details": [
      {"@type": "type.googleapis.com/google.rpc.QuotaFailure", "violations": [{"quotaId": "GenerateRequestsPerMinutePerProjectPerModel-FreeTier"}]},
      {"@type": "type.googleapis.com/google.rpc.RetryInfo", "retryDelay": "34.4s"}
    ]
  }
}`
	err := GoogleHTTPError("google", 429, http.Header{"Content-Type": {"application/json"}}, []byte(body), nil)
	data, ok := err.Data.(googleErrorData)
	if !ok {
		t.Fatalf("Data = %T", err.Data)
	}
	details := data.Error.Details
	if len(details) != 2 {
		t.Fatalf("details = %v", details)
	}
	assert.Equal(t, "type.googleapis.com/google.rpc.QuotaFailure", details[0].(map[string]interface{})["@type"])
	retry := details[1].(map[string]interface{})
	assert.Equal(t, "type.googleapis.com/google.rpc.RetryInfo", retry["@type"])
	assert.Equal(t, "34.4s", retry["retryDelay"])
}

// The TS expectations use the legacy field names supportsProviderTools /
// supportsFileSearch / supportsMixedTools; Go calls them SupportsGemini2Tools,
// SupportsFileSearch and UsesGemini3Features.
// TS: packages/google/src/google-model-capabilities.test.ts :: getGoogleModelCapabilities > classifies $modelId without falling back to legacy behavior
func TestTSPortGoogleModelCapabilitiesClassifies(t *testing.T) {
	for _, tc := range []struct {
		modelID                          string
		providerTools, fileSearch, mixed bool
	}{
		{"gemini-pro", false, false, false},
		{"gemini-pro-vision", false, false, false},
		{"gemini-1.5-flash", false, false, false},
		{"gemini-robotics-er-1.5-preview", false, false, false},
		{"gemini-2.0-flash", true, false, false},
		{"gemini-2.5-flash", true, true, false},
		{"eu.gemini-2.5-flash", true, true, false},
		{"gemini-3.1-pro-preview", true, true, true},
		{"au.gemini-3.5-flash", true, true, true},
		{"gemini-99-pro-preview", true, true, true},
		{"gemini-ultra-latest", true, true, true},
		{"nano-banana-pro-preview", true, false, false},
	} {
		t.Run(tc.modelID, func(t *testing.T) {
			got := GetModelCapabilities(tc.modelID)
			assert.Equal(t, ModelCapabilities{SupportsGemini2Tools: tc.providerTools, SupportsFileSearch: tc.fileSearch, UsesGemini3Features: tc.mixed}, got)
		})
	}
}
