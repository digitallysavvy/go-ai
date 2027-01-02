//go:build tsportred

package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS: packages/ai/src/decide/decide.test.ts :: preserves ordered state parts and normalizes file shorthands
func TestCodexDecideOrderedFileShorthands(t *testing.T) {
	png := []byte{0x89, 0x50, 0x4e, 0x47}
	state := []provider.DecisionStatePart{
		provider.DecisionTextPart(""),
		provider.DecisionJSONPart([]any{1.0, nil, map[string]any{"label": "package"}}),
		provider.DecisionFilePart(types.FileContent{
			MediaType: "image", Filename: "package.png",
			FileData: types.FileData{Type: types.FileDataTypeData, Data: png},
		}),
		codexDecideFilePart("image", "data:image/png;base64,iVBORw=="),
		provider.DecisionTextPart("Inspect both images."),
	}
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: state, Questions: decisionQuestionsFixture()})
	if err != nil || len(model.calls) < 1 {
		t.Fatalf("decide: %v, calls = %d", err, len(model.calls))
	}
	parts, ok := model.calls[0].State.([]provider.DecisionStatePart)
	if !ok || len(parts) != 5 {
		t.Fatalf("expected five ordered parts, got %#v", model.calls[0].State)
	}
	codexDecideEqual(t, "first two parts", parts[:2], []provider.DecisionStatePart{
		provider.DecisionTextPart(""),
		provider.DecisionJSONPart([]any{1.0, nil, map[string]any{"label": "package"}}),
	})
	codexDecideEqual(t, "last part", parts[4], provider.DecisionTextPart("Inspect both images."))
	for _, part := range parts[2:4] {
		if part.Type != "file" || part.File == nil {
			t.Fatalf("expected a file part, got %#v", part)
		}
		codexDecideEqual(t, "media type", part.File.MediaType, "image/png")
		codexDecideEqual(t, "provider options", part.File.ProviderOptions, map[string]any(nil))
	}
	codexDecideEqual(t, "byte file filename", parts[2].File.Filename, "package.png")
	codexDecideEqual(t, "byte file payload", parts[2].File.FileData, types.FileData{
		Type: types.FileDataTypeData, MediaType: "image/png", Data: []byte{0x89, 0x50, 0x4e, 0x47},
	})
	codexDecideEqual(t, "data URL filename", parts[3].File.Filename, "")
	codexDecideEqual(t, "data URL payload", parts[3].File.FileData, types.FileData{
		Type: types.FileDataTypeData, MediaType: "image/png", DataString: "iVBORw==",
	})
}
