package openai

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

func r116ocbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

var r116ocbTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116ocbCatch(func() string {
			var n atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if n.Add(1) == 2 { // the second call fails: the error mapping runs
					http.Error(w, `{"error":{"message":"boom","type":"server_error"}}`, 500)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"c","object":"chat.completion","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
			}))
			defer srv.Close()
			cfg := Config{APIKey: "k", BaseURL: srv.URL}
			plug(&cfg)
			if cfg.APIKeyFunc != nil {
				cfg.APIKey = ""
			}
			p := New(cfg)
			m, err := p.ChatModel("gpt-4o")
			if err != nil {
				return "error: " + err.Error()
			}
			lvl := types.ReasoningLevel("high")
			_, e1 := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Reasoning: &lvl})
			_, e2 := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			return fmt.Sprint("returned, errs: ", e1, " / ", e2)
		})
	}},
	"FindAdditionalToolOptions": {Zero: responses.FindAdditionalToolOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116ocbCatch(func() string {
			o := responses.FindAdditionalToolOptions{
				Tools: []types.Tool{{Name: "t", Description: "d", Parameters: map[string]interface{}{"type": "object"}}},
				Ref:   responses.AdditionalToolRef{Type: "function", Name: "t"},
			}
			plug(&o)
			_, err := responses.FindAdditionalToolDefinition(o)
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"ConvertOptions": {Zero: responses.ConvertOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116ocbCatch(func() string {
			o := responses.ConvertOptions{}
			plug(&o)
			_, _, err := responses.ConvertPromptToInputWithOptions(types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "x"}}}}}, "system", o)
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"ToolSearchArgs": {Zero: openaitool.ToolSearchArgs{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116ocbCatch(func() string {
			a := openaitool.ToolSearchArgs{Execution: "client"}
			plug(&a)
			t := openaitool.ToolSearch(a)
			if t.Execute == nil {
				return "no Execute on the tool"
			}
			_, err := t.Execute(context.Background(), map[string]interface{}{}, types.ToolExecutionOptions{})
			return fmt.Sprint("returned, err=", err)
		})
	}},
}

func TestR116Sweep2bOpenaiCallbackCellChild(t *testing.T) { cbcell.Child(t, r116ocbTable) }
func TestR116Sweep2bOpenaiCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116ocbTable, "TestR116Sweep2bOpenaiCallbackCellChild")
}
func TestR116Sweep2bOpenaiCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116ocbTable, map[string]string{})
}
