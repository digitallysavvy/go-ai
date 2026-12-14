package gemini

// Port of TS ad56690a55 (#25798) google-language-model.test.ts thinkingLevel
// cases and google-prepare-tools.test.ts mixed-tool cases.

import (
	"encoding/json"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestUpstream25798ThinkingLevelMapping(t *testing.T) {
	cases := []struct {
		model     string
		reasoning types.ReasoningLevel
		want      string
	}{
		{"gemini-4-argon", "minimal", "low"},
		{"gemini-4-carbon", "none", "low"},
		{"gemini-nano-banana-2.1", "low", "minimal"},
		{"gemini-3.1-flash-image-preview", "medium", "minimal"},
	}
	for _, tc := range cases {
		t.Run(tc.model+"/"+string(tc.reasoning), func(t *testing.T) {
			var w []types.Warning
			r := tc.reasoning
			cfg := resolveThinkingConfig(&r, tc.model, &w)
			b, _ := json.Marshal(cfg)
			got, _ := cfg["thinkingLevel"].(string)
			if got != tc.want {
				t.Errorf("thinkingConfig=%s; want thinkingLevel %q", b, tc.want)
			}
		})
	}
}

func TestUpstream25798MixedToolsOnImageModels(t *testing.T) {
	for _, model := range []string{"gemini-2.5-flash", "gemini-3-pro-image-preview", "gemini-3.1-flash-image-preview"} {
		t.Run(model, func(t *testing.T) {
			tools := []types.Tool{{Name: "testFunction", Description: "A test function", Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}}, {Type: "provider", ProviderID: "google.google_search", Name: "google_search"}}
			p := prepareTools(tools, types.ToolChoice{}, model, false)
			b, _ := json.Marshal(p.tools)
			if string(b) != `[{"googleSearch":{}}]` || len(p.warnings) == 0 {
				t.Errorf("tools=%s warnings=%d; want [{\"googleSearch\":{}}] with a warning", b, len(p.warnings))
			}
		})
	}
}

// Audited rows whose frequency and presence penalties require Vertex AI.
var auditedVertexPenalties = []string{
	"gemini-4-argon", "gemini-4-carbon", "gemini-4-hydrogen", "gemini-4-neon",
	"gemini-3.8-flash", "gemini-3.7-flash", "gemini-3.6-flash", "gemini-3.5-flash", "gemini-3.5-flash-lite",
	"gemini-3.1-pro-preview", "gemini-3.1-flash-lite-preview", "gemini-3-flash-preview",
	"gemini-3-pro-image-preview", "gemini-3.1-flash-image-preview", "gemini-nano-banana-2.1",
}

func TestUpstream25798PenaltiesGeminiAPI(t *testing.T) {
	for _, model := range auditedVertexPenalties {
		if !LanguageModelCapabilitiesFor(model).PenaltiesVertexOnly {
			t.Errorf("%s: PenaltiesVertexOnly=false (penalties sent on the Gemini API); TS now vertexOnly", model)
		}
	}
}

func TestUpstream25798ToolCapabilityRows(t *testing.T) {
	for _, id := range []string{"gemini-3-pro-image-preview", "gemini-3.1-flash-image-preview"} {
		if caps := LanguageModelCapabilitiesFor(id); caps.Mixed || caps.WithResponseSchema {
			t.Errorf("%s still advertises mixed tools or function tools with a response schema", id)
		}
	}
	if !LanguageModelCapabilitiesFor("gemini-nano-banana-2.1").FunctionTools {
		t.Error("nano-banana-2.1 does not advertise function tool support")
	}
}
