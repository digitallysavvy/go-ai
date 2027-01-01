package xai

import (
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS openai-compatible convertToOpenAICompatibleChatMessages encodes tool-call arguments and json tool outputs with
// stringifyWithBigIntAndCycles: a BigInt is its decimal string and a repeated
// ancestor is "[Circular]", where other converters reject the prompt.
func TestVertexXaiToolValuesWithBigIntAndCyclesAreSent(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"id":"r","object":"chat.completion","created":0,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
	}))
	defer srv.Close()
	prov, err := New(Config{BaseURL: srv.URL, AccessToken: "token-FAKE"})
	if err != nil {
		t.Fatal(err)
	}
	model, err := prov.LanguageModel("m")
	if err != nil {
		t.Fatal(err)
	}
	n, _ := new(big.Int).SetString("12345678901234567890", 10)
	cyclic := map[string]interface{}{"id": n}
	cyclic["self"] = cyclic
	_, err = model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{
		{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "go"}}},
		{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "call-1", ToolName: "process", Arguments: cyclic}}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "call-1", ToolName: "process", Output: &types.ToolResultOutput{Type: types.ToolResultOutputJSON, Value: cyclic}}}},
	}}})
	if err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	for _, want := range []string{`\"id\":\"12345678901234567890\"`, `\"self\":\"[Circular]\"`} {
		if strings.Count(body, want) != 2 {
			t.Fatalf("request body = %s\nwant %s in the arguments and in the tool output", body, want)
		}
	}
}
