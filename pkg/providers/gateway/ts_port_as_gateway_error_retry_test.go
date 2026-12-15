package gateway_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
)

type midBodyFailBody struct{ sent bool }

func (b *midBodyFailBody) Read(p []byte) (int, error) {
	if !b.sent {
		b.sent = true
		return copy(p, `{"content":[`), nil
	}
	return 0, io.ErrUnexpectedEOF
}
func (b *midBodyFailBody) Close() error { return nil }

type midBodyTransport struct{ calls atomic.Int32 }

func (r *midBodyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	r.calls.Add(1)
	return &http.Response{StatusCode: 200, Request: req, Header: http.Header{"Content-Type": {"application/json"}},
		Body: &midBodyFailBody{}}, nil
}

// A transport failure after the response headers (status 200) is retryable in TS
// (asGatewayError keeps isRetryable=true), and the AI SDK retry loop
// (maxRetries default 2) therefore makes 1 + 2 = 3 attempts and ends in a
// RetryError(maxRetriesExceeded) whose last error is the gateway error.
func TestTSPortAsGatewayErrorRetriesAfterHeaders(t *testing.T) {
	rt := &midBodyTransport{}
	p, err := gateway.New(gateway.Config{APIKey: "k", HTTPClient: &http.Client{Transport: rt}})
	if err != nil {
		t.Fatal(err)
	}
	model, err := p.LanguageModel("openai/gpt-4o")
	if err != nil {
		t.Fatal(err)
	}
	_, err = ai.GenerateText(context.Background(), ai.GenerateTextOptions{Model: model, Prompt: "hi"})
	var re *providererrors.RetryError
	if !errors.As(err, &re) || re.Reason != providererrors.RetryReasonMaxRetriesExceeded {
		t.Fatalf("err = %T %v, want RetryError maxRetriesExceeded", err, err)
	}
	if got := rt.calls.Load(); got != 3 {
		t.Fatalf("attempts = %d, want 3 (TS maxRetries 2 + first call)", got)
	}
	if !strings.Contains(re.LastError.Error(), "Gateway request failed") {
		t.Fatalf("last error = %v", re.LastError)
	}
}
