package openai

import (
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS createJsonLinesResponseHandler reads response.body itself (no
// wrapResponseBodyStream): a read error in the middle of a result file is
// returned as is, not as the "Failed to process successful response"
// APICallError of the SSE handler.
func TestOpenAIBatch_ResultFileReadErrorIsRaw(t *testing.T) {
	mux := http.NewServeMux()
	srv := httptest.NewServer(mux)
	defer srv.Close()
	mux.HandleFunc("/batches/batch_123", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"batch_123","status":"completed","output_file_id":"file-output"}`))
	})
	mux.HandleFunc("/files/file-output/content", func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(responsesResultBodyJSON("france", "Paris") + "\n"))
		w.(http.Flusher).Flush()
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
	})

	stream, err := New(Config{APIKey: "k", BaseURL: srv.URL}).ExperimentalBatch().DoGetBatchResults(t.Context(), provider.BatchV4OperationOptions{BatchID: "batch_123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults: %v", err)
	}
	defer func() { _ = stream.Close() }()
	var last error
	items := 0
	for {
		item, err := stream.Next()
		if err != nil {
			last = err
			break
		}
		if item.ID == "france" {
			items++
		}
	}
	if items != 1 {
		t.Fatalf("items = %d, want the one row before the break", items)
	}
	var pe *providererrors.ProviderError
	if last == io.EOF || !errors.Is(last, io.ErrUnexpectedEOF) || (errors.As(last, &pe) && pe.Message == providererrors.FailedToProcessSuccessfulResponseMessage) {
		t.Fatalf("err = %v (%T), want the raw read error", last, last)
	}
}
