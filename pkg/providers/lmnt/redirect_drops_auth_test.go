package lmnt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func TestSpeechModelCrossOriginRedirectDropsAuthorization(t *testing.T) {
	var mu sync.Mutex
	var gotAuth string
	var hit bool
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		gotAuth, hit = r.Header.Get("Authorization"), true
		mu.Unlock()
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write([]byte("audio-bytes"))
	}))
	defer other.Close()

	origin := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, other.URL+"/v1/ai/speech/bytes", http.StatusTemporaryRedirect)
	}))
	defer origin.Close()

	p := New(Config{APIKey: "lmnt-test-key", BaseURL: origin.URL})
	m, err := p.SpeechModel("aurora")
	if err != nil {
		t.Fatalf("SpeechModel: %v", err)
	}
	res, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{
		Text:    "hello",
		Headers: map[string]string{"Authorization": "Bearer caller-secret"},
	})
	if err != nil {
		t.Fatalf("DoGenerate: %v", err)
	}
	if string(res.Audio) != "audio-bytes" {
		t.Fatalf("Audio = %q", string(res.Audio))
	}
	mu.Lock()
	defer mu.Unlock()
	if !hit {
		t.Fatal("redirect target was not reached")
	}
	if gotAuth != "" {
		t.Fatalf("cross-origin redirect received Authorization %q", gotAuth)
	}
}
