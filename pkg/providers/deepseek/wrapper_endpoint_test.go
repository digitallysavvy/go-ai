package deepseek

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// A wrapper (NoAPIKey) never inherits the DeepSeek endpoint: with an empty
// BaseURL every request fails before anything is sent.
func TestConfigNoAPIKeyNeverInheritsTheDeepSeekEndpoint(t *testing.T) {
	p := New(Config{NoAPIKey: true})
	m, err := p.LanguageModel("deepseek-chat")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}}); err == nil || !strings.Contains(err.Error(), "baseURL") {
		t.Errorf("empty BaseURL on a wrapper: err = %v, want the baseURL configuration error", err)
	}
}
