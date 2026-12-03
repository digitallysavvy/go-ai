package alibaba

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 verify (sweep-dropped): a tool call whose arguments text is empty
// or only whitespace is a call with no arguments ({}, as core and TS read it);
// the malformed-arguments change must not turn it into a call with nil
// Arguments for a caller that reads the provider result directly.
func TestR116verifydroppedWhitespaceToolArgumentsAreAnEmptyObject(t *testing.T) {
	for _, raw := range []string{"", " ", "\n", "\t \r\n", "{}", " {} "} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			b, _ := json.Marshal(raw)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"1","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":` + string(b) + `}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		}))
		m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("qwen-plus")
		if err != nil {
			t.Fatal(err)
		}
		res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{{Name: "f", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}})
		srv.Close()
		if err != nil || len(res.ToolCalls) != 1 {
			t.Fatalf("%q: err=%v calls=%v", raw, err, res)
		}
		if res.ToolCalls[0].Arguments == nil || len(res.ToolCalls[0].Arguments) != 0 {
			t.Errorf("%q: Arguments=%#v, want an empty object", raw, res.ToolCalls[0].Arguments)
		}
	}
}
