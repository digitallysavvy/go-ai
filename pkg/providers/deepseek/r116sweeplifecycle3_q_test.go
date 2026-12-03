package deepseek

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/internal/streamcontract"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/streaming"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the pull-style
// stream (pkg/internal/streamcontract RunExits) built like DoStream builds it.

func TestR116SL3QDeepseekResponsesStreamExits(t *testing.T) {
	streamcontract.RunExits(t, "deepseekResponsesStream", streamcontract.ExitsConfig{
		Frame:     `data: {"type":"response.output_text.delta","item_id":"a","delta":"x"}` + "\n\n",
		Cut:       `data: {"type":"response.output_text.del`,
		Malformed: "data: {not json\n\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := &deepseekResponsesStream{
			reader: src, parser: streaming.NewSSEParser(src), finishReason: types.FinishReasonInterrupted,
			openText: map[string]bool{}, openReasoning: map[string]bool{}, functionCalls: map[string]*deepseekResponsesCallState{},
		}
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}, Prime: func() error { _, err := s.Next(); return err }}
	})
}

// The Config func fields (HeadersFunc, HeadersFuncCtx: NoAPIKey wrappers;
// APIKeyFunc) are called on the request path, on the caller's goroutine.
var r116sl3qDSCBTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Sprint("recovered in the caller: ", r)
			}
		}()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"c","model":"m","choices":[{"index":0,"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
		}))
		defer srv.Close()
		cfg := Config{BaseURL: srv.URL, NoAPIKey: true}
		plug(&cfg)
		if cfg.APIKeyFunc != nil {
			cfg.NoAPIKey = false // APIKeyFunc is the credential of a plain provider
		}
		m, err := New(cfg).LanguageModel("deepseek-chat")
		if err != nil {
			return "error: " + err.Error()
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}})
		return fmt.Sprint("returned, err=", err)
	}},
}

func TestR116SL3QCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3qDSCBTable) }
func TestR116SL3QCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3qDSCBTable, "TestR116SL3QCallbackCellChild")
}
func TestR116SL3QCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3qDSCBTable, map[string]string{})
}
