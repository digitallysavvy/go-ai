package deepseek

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117: an unknown tool choice type used to send the tools with no choice.
func TestR117providersResponsesUnknownToolChoiceType(t *testing.T) {
	p := New(Config{APIKey: "k", BaseURL: "http://127.0.0.1:1"})
	lm, err := p.ResponsesModel("m")
	if err != nil {
		t.Skipf("no responses model: %v", err)
	}
	_, err = lm.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt:     types.Prompt{Text: "hi"},
		Tools:      []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}}},
		ToolChoice: types.ToolChoice{Type: "bogus"},
	})
	if err == nil || !strings.Contains(err.Error(), "tool choice type") {
		t.Fatalf("err = %v, want the tool choice type error before any request", err)
	}
}
