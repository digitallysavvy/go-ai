package gemini

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117 CR (crprov item 1): a named tool choice must name a tool of the
// list; the request is not built otherwise.
func TestR117crprovGeminiToolChoiceNamedToolMustExist(t *testing.T) {
	m := NewLanguageModel(Config{ProviderName: "google.generative-ai", MetadataKey: "google"}, "gemini-2.5-flash")
	tools := []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
	for _, c := range []struct {
		name    string
		wantErr bool
	}{{"t1", false}, {"zzz", true}, {"", true}, {"T1", true}} {
		_, _, _, err := m.buildRequest(context.Background(), &provider.GenerateOptions{
			Prompt: types.Prompt{Text: "hi"}, Tools: tools,
			ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: c.name},
		}, false)
		if (err != nil) != c.wantErr {
			t.Errorf("tool %q: err=%v, wantErr=%v", c.name, err, c.wantErr)
		}
	}
}
