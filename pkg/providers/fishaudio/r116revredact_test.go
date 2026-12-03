package fishaudio_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/fishaudio"
)

// Provider options JSON cannot hold (NaN) are an error with zero requests,
// never silently dropped.
func TestR116revredactUnencodableOptionsFailWithoutRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()
	p := fishaudio.New(fishaudio.Config{APIKey: "k", BaseURL: srv.URL})
	ctx := context.Background()
	po := map[string]interface{}{"fishaudio": map[string]interface{}{"x": math.NaN()}}
	_ = types.Prompt{}
	if m, err := p.SpeechModel("m"); err == nil {
		if _, err := m.DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "hi", ProviderOptions: po}); err == nil {
			t.Error("speech: no error")
		}
	}
	if m, err := p.TranscriptionModel("m"); err == nil {
		if _, err := m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg", ProviderOptions: po}); err == nil {
			t.Error("transcribe: no error")
		}
	}

	if n := hits.Load(); n != 0 {
		t.Errorf("%d requests sent", n)
	}
}
