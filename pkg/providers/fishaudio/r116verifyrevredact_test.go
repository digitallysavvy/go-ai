package fishaudio_test

import (
	"context"
	"math"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/fishaudio"
)

func TestR116verifyrevredactFishKeySpellings(t *testing.T) {
	for _, key := range []string{"fishAudio", "fishaudio"} {
		for _, bad := range []interface{}{math.NaN(), math.Inf(1)} {
			var hits atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				hits.Add(1)
				w.WriteHeader(500)
			}))
			p := fishaudio.New(fishaudio.Config{APIKey: "k", BaseURL: srv.URL})
			po := map[string]interface{}{key: map[string]interface{}{"latency": "normal", "x": bad}}
			m, _ := p.SpeechModel("m")
			_, err := m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", ProviderOptions: po})
			if err == nil || hits.Load() != 0 {
				t.Errorf("speech key=%s bad=%v err=%v hits=%d", key, bad, err, hits.Load())
			}
			tm, _ := p.TranscriptionModel("m")
			_, err = tm.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg", ProviderOptions: po})
			if err == nil || hits.Load() != 0 {
				t.Errorf("transcribe key=%s bad=%v err=%v hits=%d", key, bad, err, hits.Load())
			}
			srv.Close()
		}
	}
}
