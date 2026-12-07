package xai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 117 CR (crprov item 1): a named tool choice must name a tool of the
// list; an empty or unknown name is an error with zero requests.
func TestR117crprovVertexXaiToolChoiceNamedToolMustExist(t *testing.T) {
	var reqs atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		reqs.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"x"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	p, _ := New(Config{Project: "p", BaseURL: srv.URL, AccessToken: "t"})
	m, err := p.LanguageModel("grok")
	if err != nil {
		t.Fatal(err)
	}
	tools := []types.Tool{{Name: "t1", Description: "d", Parameters: map[string]interface{}{"type": "object"}}}
	for _, c := range []struct {
		name string
		want bool // error expected
	}{{"t1", false}, {"zzz", true}, {"", true}, {"T1", true}} {
		for _, stream := range []bool{false, true} {
			before := reqs.Load()
			opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, Tools: tools, ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: c.name}}
			var err error
			if stream {
				var st provider.TextStream
				if st, err = m.DoStream(context.Background(), opts); err == nil {
					_ = st.Close()
				}
			} else {
				_, err = m.DoGenerate(context.Background(), opts)
			}
			if c.want && (err == nil || reqs.Load() != before) {
				t.Errorf("name %q stream=%v: want error with zero requests, err=%v requests=%d", c.name, stream, err, reqs.Load()-before)
			}
			if !c.want && reqs.Load() == before {
				t.Errorf("name %q stream=%v: no request was sent (err=%v)", c.name, stream, err)
			}
		}
	}
}
