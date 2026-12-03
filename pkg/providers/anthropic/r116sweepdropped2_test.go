package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116, sweep-dropped2: contextManagement.edits is required (TS
// z.array(...), not optional). An object without it ({} or only unknown keys)
// used to be sent as a request with no context management at all.
func TestR116sweepdropped2ContextManagementWithoutEditsFailsWithZeroRequests(t *testing.T) {
	for name, cm := range map[string]interface{}{
		"empty":        map[string]interface{}{},
		"unknown key":  map[string]interface{}{"zzz": 1},
		"null edits":   map[string]interface{}{"edits": nil},
		"edits string": map[string]interface{}{"edits": "x"},
	} {
		var reqs int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&reqs, 1)
			_, _ = io.Copy(io.Discard, r.Body)
			w.WriteHeader(500)
		}))
		model, err := New(Config{APIKey: "test-key", BaseURL: srv.URL}).LanguageModel("claude-sonnet-4-5")
		if err != nil {
			t.Fatal(err)
		}
		_, err = model.DoGenerate(context.Background(), &provider.GenerateOptions{
			Prompt:          types.Prompt{Text: "hi"},
			ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{"contextManagement": cm}},
		})
		srv.Close()
		if err == nil || atomic.LoadInt32(&reqs) != 0 {
			t.Errorf("contextManagement %s: err=%v requests=%d, want an error and zero requests", name, err, reqs)
		}
	}
}
