package gateway

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS createJsonLinesResponseHandler reads response.body itself (no
// wrapResponseBodyStream): a read error in the middle of the results is
// returned as is, not as the "Failed to process successful response"
// APICallError of the SSE handler.
func TestGatewayBatch_DoGetBatchResults_ReadErrorIsRaw(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"type":"text","id":"req-1","status":"succeeded","result":{"text":"hi","finishReason":"stop","usage":{"totalTokens":3}}}` + "\n"))
		w.(http.Flusher).Flush()
		if conn, _, err := w.(http.Hijacker).Hijack(); err == nil {
			_ = conn.Close()
		}
	}))
	defer server.Close()
	p, err := New(Config{APIKey: "test-key", BaseURL: server.URL})
	if err != nil {
		t.Fatalf("New error = %v", err)
	}
	stream, err := p.ExperimentalBatch().DoGetBatchResults(context.Background(), provider.BatchV4OperationOptions{BatchID: "job_123"})
	if err != nil {
		t.Fatalf("DoGetBatchResults() error = %v", err)
	}
	defer func() { _ = stream.Close() }()
	if item, err := stream.Next(); err != nil || item.ID != "req-1" {
		t.Fatalf("first Next() = %+v, %v", item, err)
	}
	_, err = stream.Next()
	var pe *providererrors.ProviderError
	if err == nil || err == io.EOF || !errors.Is(err, io.ErrUnexpectedEOF) || (errors.As(err, &pe) && pe.Message == providererrors.FailedToProcessSuccessfulResponseMessage) {
		t.Fatalf("err = %v (%T), want the raw read error", err, err)
	}
}
