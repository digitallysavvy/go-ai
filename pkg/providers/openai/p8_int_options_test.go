package openai

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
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
