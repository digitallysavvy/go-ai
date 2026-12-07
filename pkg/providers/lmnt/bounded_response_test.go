package lmnt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestSpeechModelRejectsOversizedResponseBody(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Declare a Content-Length above the 2 GiB response limit so
		// ReadResponseWithSizeLimit fails before buffering.
		w.Header().Set("Content-Type", "audio/mpeg")
		w.Header().Set("Content-Length", "3221225472")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p := New(Config{APIKey: "lmnt-test-key", BaseURL: srv.URL})
	m, err := p.SpeechModel("aurora")
	if err != nil {
		t.Fatalf("SpeechModel: %v", err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hello"})
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size") {
		t.Fatalf("err = %v, want response size limit error", err)
	}
}
