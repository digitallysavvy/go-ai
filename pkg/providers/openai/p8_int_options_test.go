package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// p8FakeKey builds a mock API key.
// Generated test fixture, not a credential. Built from parts so that no source literal matches a token pattern.
func p8FakeKey(prefix, body string) string { return prefix + body }

// p8NumberKinds are the Go spellings of one numeric provider option: each
// must reach the wire like the float64 a JSON decode gives.
func p8NumberKinds(n int) map[string]interface{} {
	return map[string]interface{}{
		"int":         n,
		"int64":       int64(n),
		"float64":     float64(n),
		"json.Number": json.Number(jsonItoa(n)),
	}
}

func jsonItoa(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

// Go integer literals are numeric provider options: files expiresAfter and
// batch inputFileExpiresAfter reach expires_after[seconds].
func TestP8IntegerProviderOptionsReachTheWire(t *testing.T) {
	for kind, v := range p8NumberKinds(7200) {
		t.Run("files expiresAfter/"+kind, func(t *testing.T) {
			var form map[string]string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				form = decodeMultipartFields(t, r)
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"id":"file-abc123"}`))
			}))
			defer srv.Close()
			p := New(Config{APIKey: p8FakeKey("test-", "FAKEkey"), BaseURL: srv.URL})
			_, err := p.Files().UploadFile(t.Context(), types.UploadFileOptions{
				Data:            types.FileData{Type: types.FileDataTypeData, Data: []byte{1}},
				MediaType:       "application/octet-stream",
				ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"expiresAfter": v}},
			})
			if err != nil {
				t.Fatalf("UploadFile: %v", err)
			}
			if form["expires_after[seconds]"] != "7200" {
				t.Fatalf("form = %+v", form)
			}
		})
		t.Run("batch inputFileExpiresAfter/"+kind, func(t *testing.T) {
			var form map[string]string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/files" {
					form = decodeMultipartFields(t, r)
					_, _ = w.Write([]byte(`{"id":"file-input"}`))
					return
				}
				_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed"}`))
			}))
			defer srv.Close()
			p := New(Config{APIKey: p8FakeKey("test-", "FAKEkey"), BaseURL: srv.URL})
			_, err := p.ExperimentalBatch().DoStartBatch(t.Context(), provider.BatchV4StartOptions{
				Requests:        []provider.BatchV4Request{openaiTextBatchRequest("a", "gpt-5.6", "Hi")},
				ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"inputFileExpiresAfter": v}},
			})
			if err != nil {
				t.Fatalf("DoStartBatch: %v", err)
			}
			if form["expires_after[seconds]"] != "7200" {
				t.Fatalf("form = %+v", form)
			}
		})
	}
}

// A 2xx body cut short on the non-streaming path is TS's retryable
// "Failed to process successful response" APICallError, so the retry layer
// sends the call again (TS retryWithExponentialBackoff retries every
// APICallError with isRetryable, whatever the call's side effects: this is a
// Responses POST, stored by default).
func TestP8NonStreamingBodyCutShortIsRetried(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("retry-after-ms", "1")
		if requests.Add(1) == 1 {
			w.Header().Set("Content-Length", "1000")
			_, _ = io.WriteString(w, `{"id":"resp_1",`)
			return // the server closes the connection: the body is cut short
		}
		_, _ = io.WriteString(w, `{"id":"resp_1","object":"response","created_at":1,"status":"completed","model":"gpt-5","output":[{"type":"message","id":"m","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok","annotations":[]}]}],"usage":{"input_tokens":1,"output_tokens":1,"total_tokens":2}}`)
	}))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // watchdog
	defer cancel()
	model := NewResponsesLanguageModel(New(Config{APIKey: p8FakeKey("test-", "FAKEkey"), BaseURL: srv.URL}), "gpt-5")
	res, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: model, Prompt: "hi"})
	if err != nil {
		t.Fatalf("GenerateText: %v", err)
	}
	if res.Text != "ok" || requests.Load() != 2 {
		t.Fatalf("text = %q after %d requests, want ok after 2", res.Text, requests.Load())
	}
}

// The provider's error handler returns that APICallError as is (TS postToApi
// rethrows an APICallError): status 200, the response headers, retryable.
func TestP8NonStreamingBodyCutShortIsTheAPICallError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Content-Length", "1000")
		_, _ = io.WriteString(w, `{"id":"resp_1",`)
	}))
	defer srv.Close()
	model := NewResponsesLanguageModel(New(Config{APIKey: p8FakeKey("test-", "FAKEkey"), BaseURL: srv.URL}), "gpt-5")
	_, err := model.DoGenerate(t.Context(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	pe, ok := err.(*providererrors.ProviderError)
	if !ok || pe.Message != providererrors.FailedToProcessSuccessfulResponseMessage || pe.StatusCode != 200 || !pe.IsRetryable() {
		t.Fatalf("err = %T %v", err, err)
	}
	if pe.ResponseHeaders["content-type"] != "application/json" || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("headers = %v, cause = %v", pe.ResponseHeaders, pe.Cause)
	}
}
