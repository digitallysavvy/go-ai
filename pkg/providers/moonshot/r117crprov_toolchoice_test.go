package moonshot

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117 CR (crprov item 1): an unknown or empty tool name in a named tool
// choice is an error with zero requests.
func TestR117crprovMoonshotToolChoiceNamedToolMustExist(t *testing.T) {
	var reqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"x"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("kimi-k2-0905-preview")
	if err != nil {
		t.Fatal(err)
	}
	tools := []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
	for _, name := range []string{"zzz", "", "T1"} {
		before := reqs.Load()
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools,
			ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: name}})
		if err == nil || reqs.Load() != before {
			t.Errorf("name %q: err=%v requests=%d, want an error and zero requests", name, err, reqs.Load()-before)
		}
	}
}
