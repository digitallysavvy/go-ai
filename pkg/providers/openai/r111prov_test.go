package openai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r111provBoom struct{ A string }

func (r111provBoom) MarshalJSON() ([]byte, error) { panic("boom") }

// A provider option value outside the keys the model reads, whose MarshalJSON
// panics, never reaches the wire and must not crash the call (v0.5.2 sent the
// request).
func TestR111provPanickingMarshalerInUnreadOptionDoesNotCrash(t *testing.T) {
	var reqs int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&reqs, 1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","choices":[{"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{}}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k" + "ey", BaseURL: srv.URL})
	for _, kind := range []string{"chat", "responses"} {
		var m provider.LanguageModel
		if kind == "chat" {
			m = NewLanguageModel(p, "gpt-4o")
		} else {
			rm, err := p.ResponsesModel("gpt-4o")
			if err != nil {
				t.Fatal(err)
			}
			m = rm
		}
		for name, po := range map[string]map[string]interface{}{
			"other-key":      {"zzz": r111provBoom{}},
			"unknown-member": {"openai": map[string]interface{}{"zzz": r111provBoom{}}},
		} {
			t.Run(kind+"/"+name, func(t *testing.T) {
				defer func() {
					if e := recover(); e != nil {
						t.Fatalf("DoGenerate panicked: %v", e)
					}
				}()
				_, _ = m.DoGenerate(context.Background(), &provider.GenerateOptions{
					Prompt:          types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}},
					ProviderOptions: po,
				})
			})
		}
	}
}
