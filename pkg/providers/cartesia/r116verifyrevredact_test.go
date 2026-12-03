package cartesia_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/cartesia"
)

// With a voice set (so the call can reach the request), a NaN option member
// next to valid options fails the call with zero requests: the valid options
// are not dropped.
func TestR116verifyrevredactSpeechNaNBesideValidOptions(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(500)
	}))
	defer srv.Close()
	m, err := cartesia.New(cartesia.Config{APIKey: "k", BaseURL: srv.URL}).SpeechModel("sonic-2")
	if err != nil {
		t.Fatal(err)
	}
	po := map[string]interface{}{"cartesia": map[string]interface{}{"x": math.NaN(), "speed": 1.2, "sampleRate": 16000}}
	if _, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", Voice: "v", ProviderOptions: po}); err == nil {
		t.Error("no error")
	}
	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}
