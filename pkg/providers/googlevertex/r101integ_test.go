package googlevertex

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// The Chirp transcription response body is read with the shared 2 GiB limit
// (TS createJsonResponseHandler): a declared Content-Length over it fails
// before the body is read.
func TestR101integTranscriptionBodyIsBounded(t *testing.T) {
	p, err := New(Config{Project: "test-project", Location: "us-central1", AccessToken: "token",
		HTTPClient: &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Request: r, ContentLength: 3 << 30,
				Header: http.Header{"Content-Type": {"application/json"}, "Content-Length": {"3221225472"}},
				Body:   io.NopCloser(strings.NewReader(`{"results":[]}`))}, nil
		})}})
	if err != nil {
		t.Fatal(err)
	}
	model, err := p.TranscriptionModel("chirp_2")
	if err != nil {
		t.Fatal(err)
	}
	_, err = model.DoTranscribe(context.Background(), &provider.TranscriptionOptions{AudioBase64: "AQID", MimeType: "audio/wav"})
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want the response size limit", err)
	}
}
