package bedrock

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
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/eventstream"
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the pull-style
// stream (pkg/internal/streamcontract RunExits) over AWS event-stream frames.

func r116sl3qBedrockFrame(payload string) string {
	return string(buildBedrockEventFrame(map[string]string{":message-type": "event", ":event-type": "contentBlockDelta"}, []byte(payload)))
}

func TestR116SL3QBedrockConverseStreamExits(t *testing.T) {
	full := r116sl3qBedrockFrame(`{"contentBlockIndex":0,"delta":{"text":"hi"}}`)
	streamcontract.RunExits(t, "bedrockConverseStream", streamcontract.ExitsConfig{
		Frame:     full,
		Cut:       full[:len(full)/2],
		Malformed: r116sl3qBedrockFrame(`{not json`),
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := &bedrockConverseStream{
			decoder: eventstream.NewDecoder(src), body: src,
			contentBlocks: map[int]*bedrockStreamContentBlock{}, finishReason: types.FinishReasonInterrupted,
		}
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}}
	})
}

// Config.CredentialProvider is called on the request path (SigV4 signing), on
// the caller's goroutine.
var r116sl3qBRCBTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Sprint("recovered in the caller: ", r)
			}
		}()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"output":{"message":{"role":"assistant","content":[{"text":"x"}]}},"stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2}}`))
		}))
		defer srv.Close()
		cfg := Config{Region: "us-east-1", BaseURL: srv.URL}
		plug(&cfg)
		m, err := New(cfg).LanguageModel("anthropic.claude-3-haiku-20240307-v1:0")
		if err != nil {
			return "error: " + err.Error()
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}})
		return fmt.Sprint("returned, err=", err)
	}},
}

func TestR116SL3QCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3qBRCBTable) }
func TestR116SL3QCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3qBRCBTable, "TestR116SL3QCallbackCellChild")
}
func TestR116SL3QCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3qBRCBTable, map[string]string{})
}
