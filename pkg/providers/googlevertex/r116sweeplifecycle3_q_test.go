package googlevertex

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116 sweep-lifecycle3 (Q): the func-typed fields of Config and
// MaaSConfig are called on the request path (token, headers, id generator),
// on the caller's goroutine: a panic must reach the caller, never end the
// process. (The WebSocket transcription stream is covered by
// TestR116SweepLifecycle2aVertexTranscription, round 2a.)

func r116sl3qVertexCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

func r116sl3qVertexServer() *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/chat/completions" || len(r.URL.Path) > 17 && r.URL.Path[len(r.URL.Path)-17:] == "/chat/completions" {
			_, _ = fmt.Fprint(w, `{"id":"1","object":"chat.completion","created":1,"model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`)
			return
		}
		_, _ = fmt.Fprint(w, `{"candidates":[{"content":{"role":"model","parts":[{"functionCall":{"name":"lookup","args":{}}}]},"finishReason":"STOP"}]}`)
	}))
}

var r116sl3qVertexCBTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116sl3qVertexCatch(func() string {
			srv := r116sl3qVertexServer()
			defer srv.Close()
			cfg := Config{Project: "p", Location: "us-central1", BaseURL: srv.URL, AccessToken: "t"}
			plug(&cfg)
			p, err := New(cfg)
			if err != nil {
				return "error: " + err.Error()
			}
			m, err := p.LanguageModel("gemini-2.5-flash")
			if err != nil {
				return "error: " + err.Error()
			}
			_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"MaaSConfig": {Zero: MaaSConfig{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116sl3qVertexCatch(func() string {
			srv := r116sl3qVertexServer()
			defer srv.Close()
			cfg := MaaSConfig{BaseURL: srv.URL, AuthToken: func(context.Context) (string, error) { return "t", nil }, Headers: StaticHeaders(map[string]string{"X": "1"})}
			plug(&cfg)
			m, err := NewMaaS(cfg).LanguageModel("xai/grok-4.1-fast-reasoning")
			if err != nil {
				return "error: " + err.Error()
			}
			_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
			return fmt.Sprint("returned, err=", err)
		})
	}},
}

func TestR116SL3QCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3qVertexCBTable) }
func TestR116SL3QCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3qVertexCBTable, "TestR116SL3QCallbackCellChild")
}
func TestR116SL3QCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3qVertexCBTable, map[string]string{})
}
