package providerutils

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS extraction-language-model.ts passes every non-json state part to the
// language model as given: a text part keeps its providerOptions.
func TestR100carrybExtractionKeepsTextStateProviderOptions(t *testing.T) {
	s := portcarryNew(t, nil, nil)
	opts := portcarryOptions()
	opts.State = []provider.DecisionStatePart{{Type: "text", Text: "hello", ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"cache": true}}}}
	if _, err := s.model.DoExtract(context.Background(), opts); err != nil {
		t.Fatal(err)
	}
	msg := s.calls[0].Prompt.Messages[0]
	var got *types.TextContent
	for _, p := range msg.Content {
		if tc, ok := p.(types.TextContent); ok && tc.Text == "hello" {
			got = &tc
		}
	}
	if got == nil || got.ProviderOptions["openai"] == nil {
		t.Fatalf("state text part = %+v, want providerOptions kept", got)
	}
}
