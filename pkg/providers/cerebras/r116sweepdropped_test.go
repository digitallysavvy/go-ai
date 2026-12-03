package cerebras

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r116sweepdroppedFails struct{}

func (r116sweepdroppedFails) MarshalJSON() ([]byte, error) { return nil, errors.New("refuses") }

type r116sweepdroppedPanics struct{}

func (r116sweepdroppedPanics) MarshalJSON() ([]byte, error) { panic("boom") }

// Round 116, class "dropped": providerOptions.cerebras values that cannot be
// encoded used to make the transport send the body WITHOUT the cerebras
// extras (logitBias, prediction, ...): a silent drop. They are an error with
// zero requests; a func / chan member is omitted and the rest still applies.
func TestR116sweepdroppedUnencodableExtrasFailWithZeroRequests(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	for _, key := range []string{"logitBias", "prediction", "serviceTier", "reasoningFormat", "promptCacheKey", "parallelToolCalls", "topLogprobs", "user"} {
		for name, v := range map[string]interface{}{"fails": r116sweepdroppedFails{}, "panics": r116sweepdroppedPanics{}, "cycle": cyc} {
			for _, stream := range []bool{false, true} {
				var reqs int32
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					atomic.AddInt32(&reqs, 1)
					_, _ = io.Copy(io.Discard, r.Body)
					w.WriteHeader(500)
				}))
				model, err := New(Config{APIKey: "test-key", BaseURL: srv.URL}).LanguageModel("llama3.1-8b")
				if err != nil {
					t.Fatal(err)
				}
				opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}, ProviderOptions: map[string]interface{}{"cerebras": map[string]interface{}{key: v}}}
				if stream {
					_, err = model.DoStream(context.Background(), opts)
				} else {
					_, err = model.DoGenerate(context.Background(), opts)
				}
				srv.Close()
				if err == nil || atomic.LoadInt32(&reqs) != 0 {
					t.Errorf("%s %s stream=%v: err=%v requests=%d, want an error and zero requests", key, name, stream, err, reqs)
				}
			}
		}
	}
}

func TestR116sweepdroppedFuncMemberOfExtraIsOmitted(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	model, err := New(Config{APIKey: "test-key", BaseURL: srv.URL}).LanguageModel("llama3.1-8b")
	if err != nil {
		t.Fatal(err)
	}
	_, err = model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"},
		ProviderOptions: map[string]interface{}{"cerebras": map[string]interface{}{
			"logitBias":   map[string]interface{}{"5": 1.5, "6": func() {}},
			"serviceTier": "auto",
			"prediction":  func() {},
		}}})
	if err != nil {
		t.Fatal(err)
	}
	got := string(body)
	for _, want := range []string{`"logit_bias":{"5":1.5}`, `"service_tier":"auto"`} {
		if !contains(got, want) {
			t.Errorf("body %s lacks %s", got, want)
		}
	}
	if contains(got, "prediction") || contains(got, `"6"`) {
		t.Errorf("a func member was sent: %s", got)
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}

// TS forwards these options as given: a value of another type is sent.
func TestR116sweepdroppedOptionOfAnotherTypeIsForwardedLikeTS(t *testing.T) {
	var body []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ = io.ReadAll(r.Body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"x"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()
	model, err := New(Config{APIKey: "test-key", BaseURL: srv.URL}).LanguageModel("llama3.1-8b")
	if err != nil {
		t.Fatal(err)
	}
	_, err = model.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"},
		ProviderOptions: map[string]interface{}{"cerebras": map[string]interface{}{"serviceTier": 3, "promptCacheKey": map[string]interface{}{"a": "b"}}}})
	if err != nil {
		t.Fatal(err)
	}
	got := string(body)
	for _, want := range []string{`"service_tier":3`, `"prompt_cache_key":{"a":"b"}`} {
		if !contains(got, want) {
			t.Errorf("body %s lacks %s", got, want)
		}
	}
}
