package lmnt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestSpeechModelUsesDefaultHTTPClient(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("ok-audio"))
	}))
	defer srv.Close()

	p := New(Config{APIKey: "lmnt-test-key", BaseURL: srv.URL})
	m, err := p.SpeechModel("aurora")
	if err != nil {
		t.Fatalf("SpeechModel: %v", err)
	}
	res, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi"})
	if err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if string(res.Audio) != "ok-audio" {
		t.Fatalf("Audio = %q, want ok-audio", string(res.Audio))
	}
}
