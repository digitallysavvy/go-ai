package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// One predicate decides "this is a provider tool" for the request and for the
// name mapping: only Type "provider" is sent as the provider tool and maps its
// response name back to the caller's name; a tool with no Type, "function" or
// "dynamic" (an MCP tool, whose name a remote server chooses) is a function
// tool under its own name in both directions.
func TestOnlyTypeProviderToolIsMappedBack(t *testing.T) {
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		body = string(b)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"m","type":"message","role":"assistant","model":"claude-sonnet-4-5","content":[{"type":"tool_use","id":"t1","name":"bash","input":{"command":"ls"}}],"stop_reason":"tool_use","usage":{"input_tokens":1,"output_tokens":1}}`))
	}))
	defer srv.Close()
	for _, tc := range []struct {
		name         string
		typ          string
		wantProvider bool
	}{{"typeless", "", false}, {"provider", types.ToolTypeProviderDefined, true}, {"function", types.ToolTypeFunction, false}, {"dynamic", types.ToolTypeDynamic, false}} {
		t.Run(tc.name, func(t *testing.T) {
			model, _ := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel(ClaudeSonnet4_5)
			res, err := model.DoGenerate(context.Background(), &provider.GenerateOptions{
				Prompt: types.Prompt{Text: "hi"}, MaxTokens: intPtr(100),
				Tools: []types.Tool{{Type: tc.typ, Name: "anthropic.bash_20250124"}},
			})
			if err != nil {
				t.Fatal(err)
			}
			sentAsProvider := strings.Contains(body, `"type":"bash_20250124"`)
			if sentAsProvider != tc.wantProvider {
				t.Fatalf("sent as provider tool = %v, want %v: %.300s", sentAsProvider, tc.wantProvider, body)
			}
			name := ""
			if len(res.ToolCalls) > 0 {
				name = res.ToolCalls[0].ToolName
			}
			wantName := "bash"
			if tc.wantProvider {
				wantName = "anthropic.bash_20250124"
			}
			if name != wantName {
				t.Fatalf("response tool name = %q, want %q", name, wantName)
			}
		})
	}
}
