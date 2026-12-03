package alibaba

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116, sweep-dropped2: a tool call whose arguments text is not a JSON
// object (cut off by the model) keeps the text in RawArguments and has no
// parsed Arguments, like the streaming path and the OpenAI provider. An empty
// map would let a direct caller of DoGenerate run the tool with {} (core parses
// RawArguments first and rejects it).
func TestR116sweepdropped2MalformedToolArgumentsAreNotAnEmptyObject(t *testing.T) {
	for name, raw := range map[string]string{"cut array": `{"a":[1,`, "not json": `oops`, "array": `[1]`} {
		enc, _ := json.Marshal(raw)
		body := strings.Replace(`{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function","function":{"name":"t","arguments":ARGS}}]},"finish_reason":"tool_calls"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, "ARGS", string(enc), 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.Copy(io.Discard, r.Body)
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, body)
		}))
		model, err := New(Config{APIKey: "test-key", BaseURL: srv.URL}).LanguageModel("qwen-plus")
		if err != nil {
			t.Fatal(err)
		}
		res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}})
		srv.Close()
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if len(res.ToolCalls) != 1 {
			t.Fatalf("%s: %d tool calls", name, len(res.ToolCalls))
		}
		c := res.ToolCalls[0]
		if c.RawArguments != raw || c.Arguments != nil {
			t.Errorf("%s: RawArguments=%q Arguments=%#v, want the raw text and nil arguments", name, c.RawArguments, c.Arguments)
		}
	}
}
