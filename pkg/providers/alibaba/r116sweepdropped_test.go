package alibaba

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 116, class "dropped": with the legacy providerOptions.alibaba.cacheControl
// option the messages went through the converter that has no error result, so
// a file part the model cannot take was silently dropped (and the call sent)
// where the same prompt without the option fails the call.
func TestR116sweepdroppedLegacyCacheControlDoesNotDropAFilePart(t *testing.T) {
	file := types.FileContent{Data: []byte("%PDF-1.4"), MediaType: "application/pdf", Filename: "a.pdf"}
	prompt := types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}, file}}}}
	run := func(po map[string]interface{}) (int32, error) {
		var reqs int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&reqs, 1)
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`))
		}))
		defer srv.Close()
		p := New(Config{APIKey: "k", BaseURL: srv.URL})
		m, err := p.LanguageModel("qwen-plus")
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: prompt, ProviderOptions: po})
		return atomic.LoadInt32(&reqs), err
	}
	reqsPlain, errPlain := run(nil)
	reqsLegacy, errLegacy := run(map[string]interface{}{"alibaba": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}}})
	t.Logf("plain: err=%v reqs=%d; legacy cacheControl: err=%v reqs=%d", errPlain, reqsPlain, errLegacy, reqsLegacy)
	if (errPlain == nil) != (errLegacy == nil) || reqsPlain != reqsLegacy {
		t.Errorf("the legacy cacheControl option changed the outcome: plain err=%v reqs=%d, legacy err=%v reqs=%d", errPlain, reqsPlain, errLegacy, reqsLegacy)
	}
}

// A deprecated alias of a typed option takes the same type check as the
// option: a wrong-typed value was ignored and the request sent without it.
func TestR116sweepdroppedLegacyAliasOfAWrongTypeFailsWithZeroRequests(t *testing.T) {
	for _, tc := range []struct {
		key string
		val interface{}
	}{
		{"enable_thinking", "yes"}, {"enable-thinking", 1.0}, {"thinking_budget", "100"}, {"thinking-budget", true},
		{"preserve_thinking", "no"}, {"preserve-thinking", 0.0}, {"parallel_tool_calls", "y"}, {"parallel-tool-calls", []interface{}{}},
	} {
		var reqs int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&reqs, 1)
			w.WriteHeader(500)
		}))
		m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).LanguageModel("qwen-plus")
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"},
			ProviderOptions: map[string]interface{}{"alibaba": map[string]interface{}{tc.key: tc.val}}})
		srv.Close()
		if err == nil || atomic.LoadInt32(&reqs) != 0 {
			t.Errorf("%s=%#v: err=%v requests=%d, want an error and zero requests", tc.key, tc.val, err, reqs)
		}
	}
}
