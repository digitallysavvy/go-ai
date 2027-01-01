package anthropic

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Go idiom: the APICallError is a *ProviderError (message, status code,
// response headers and body, retryability); the request URL is the model's
// request. requestBodyValues has no ProviderError field: not asserted.
// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doStream > should throw an api error when the first stream chunk is an overloaded error
func TestTSPortStreamFirstChunkOverloadedError(t *testing.T) {
	var gotURL string
	model, closeFn := fixtureModel(t, func(w http.ResponseWriter, r *http.Request) {
		gotURL = r.URL.Path
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Connection", "keep-alive")
		_, _ = fmt.Fprint(w, "event: error\ndata: {\"type\":\"error\",\"error\":{\"details\":null,\"type\":\"overloaded_error\",\"message\":\"Overloaded\"}}\n\n")
	})
	defer closeFn()
	_, err := model.DoStream(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("DoStream err = %v (%T), want *ProviderError at call time", err, err)
	}
	if gotURL != "/messages" {
		t.Fatalf("request path = %q", gotURL)
	}
	if pe.Message != "Overloaded" || pe.StatusCode != 529 || !pe.IsRetryable() || pe.ResponseBody != `{"type":"overloaded_error","message":"Overloaded"}` {
		t.Fatalf("error = %+v", pe)
	}
	for k, v := range map[string]string{"Cache-Control": "no-cache", "Connection": "keep-alive", "Content-Type": "text/event-stream"} {
		found := false
		for hk, hv := range pe.ResponseHeaders {
			if http.CanonicalHeaderKey(hk) == k && hv == v {
				found = true
			}
		}
		if !found {
			t.Errorf("response header %s = %q missing in %v", k, v, pe.ResponseHeaders)
		}
	}
}
