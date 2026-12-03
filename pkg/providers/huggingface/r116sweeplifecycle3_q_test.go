package huggingface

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
)

// Round 116 sweep-lifecycle3 (Q): the exit-event table of the pull-style
// stream (pkg/internal/streamcontract RunExits), built by newHFStream.

func TestR116SL3QHFStreamExits(t *testing.T) {
	streamcontract.RunExits(t, "hfStream", streamcontract.ExitsConfig{
		Frame:     `data: {"type":"response.output_text.delta","item_id":"a","delta":"x","output_index":0,"content_index":0}` + "\n\n",
		Cut:       `data: {"type":"response.output_text.del`,
		Malformed: "data: {not json\n\n",
	}, func(t *testing.T, src io.ReadCloser) streamcontract.ExitsSubject {
		s := newHFStream(src, nil, "huggingface.responses")
		var _ provider.TextStream = s
		return streamcontract.ExitsSubject{Subject: streamcontract.Subject{
			Next: func() error { _, err := s.Next(); return err }, Close: s.Close, Err: s.Err,
		}}
	})
}

var r116sl3qHFCBTable = cbcell.Table{
	"Config": {Zero: Config{}, Run: func(_ *testing.T, plug func(interface{})) (out string) {
		defer func() {
			if r := recover(); r != nil {
				out = fmt.Sprint("recovered in the caller: ", r)
			}
		}()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{
			"id":"resp","model":"m","created_at":1,
			"object":"response","status":"completed","error":null,"instructions":null,"max_output_tokens":null,"metadata":null,"tool_choice":"auto","tools":[],"temperature":1,"top_p":1,
			"usage":{"input_tokens":20,"output_tokens":50,"total_tokens":70},
			"output":[{"id":"msg","type":"message","role":"assistant","content":[
				{"type":"output_text","text":"Here.","annotations":[{"type":"url_citation","url":"https://example.com/a","title":"A"}]}
			]}]
		}`))
		}))
		defer srv.Close()
		cfg := Config{APIKey: "k", BaseURL: srv.URL}
		plug(&cfg)
		if cfg.APIKeyFunc != nil {
			cfg.APIKey = "" // both set is an argument error before the function is called
		}
		m := NewLanguageModel(New(cfg), "m")
		_, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}})
		return fmt.Sprint("returned, err=", err)
	}},
}

func TestR116SL3QCallbackCellChild(t *testing.T) { cbcell.Child(t, r116sl3qHFCBTable) }
func TestR116SL3QCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116sl3qHFCBTable, "TestR116SL3QCallbackCellChild")
}
func TestR116SL3QCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116sl3qHFCBTable, map[string]string{})
}
