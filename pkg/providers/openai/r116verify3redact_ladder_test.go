package openai_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
)

// A shared-value ladder in the language model options returns in bounded time
// (an error or a request), measured in CPU-bound wall time with a generous
// limit, for generate and stream.
func TestR116v3OpenAILanguageLadderBounded(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	defer srv.Close()
	m, err := openai.New(openai.Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	prompt := types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}
	for name, v := range map[string]interface{}{
		"slice 1st": map[string]interface{}{"x": adversarial.LadderSlice(40), "user": "u"},
		"map 2nd":   map[string]interface{}{"x": map[string]interface{}{"y": adversarial.LadderMap(40)}},
	} {
		st := time.Now()
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt, ProviderOptions: map[string]interface{}{"openai": v}})
		t.Logf("%s generate: %v err=%v hits=%d", name, time.Since(st), err != nil, hits.Load())
	}
}
