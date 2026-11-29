package providerutils

import (
	"context"
	"strings"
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

// TS `referenceDate == null`: an empty string is a value and reaches the
// model; unset leaves the key out.
func TestR100carrybExtractionEmptyReferenceDate(t *testing.T) {
	for _, set := range []bool{false, true} {
		s := portcarryNew(t, nil, nil)
		opts := portcarryOptions()
		opts.ReferenceDate, opts.ReferenceDateSet = "", set
		if _, err := s.model.DoExtract(context.Background(), opts); err != nil {
			t.Fatal(err)
		}
		first := s.calls[0].Prompt.Messages[0].Content[0].(types.TextContent).Text
		if got := strings.Contains(first, `"referenceDate":""`); got != set {
			t.Fatalf("set=%v: header %s", set, first)
		}
	}
}
