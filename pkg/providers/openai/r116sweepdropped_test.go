package openai

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116, class "dropped": BuildSessionConfigForIntent returned (nil, nil)
// for a session configuration Live rejects, because it went through
// BuildSessionConfig, which has no error result.
func TestR116sweepdroppedLiveBuildSessionConfigForIntentReportsARejectedConfig(t *testing.T) {
	live := NewRealtimeModelLive(New(Config{APIKey: "k"}), "gpt-live-1")
	cfg := provider.RealtimeSessionConfig{TurnDetection: &provider.RealtimeTurnDetection{}}
	got, err := live.BuildSessionConfigForIntent(cfg, provider.RealtimeSessionIntentConversation)
	if err == nil {
		t.Fatalf("BuildSessionConfigForIntent(turnDetection) = %#v, nil; want the unsupported-setting error", got)
	}
}

type r116sweepdroppedFails struct{}

func (r116sweepdroppedFails) MarshalJSON() ([]byte, error) { return nil, errors.New("refuses") }

// Round 116, class "dropped": providerOptions.openai.size of any type but
// string was ignored by the image model and the request went out without it.
func TestR116sweepdroppedImageSizeOfAnotherTypeFailsWithZeroRequests(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	for name, v := range map[string]interface{}{"struct that cannot be encoded": r116sweepdroppedFails{}, "cycle": cyc, "number": 1024.0, "bool": true} {
		var reqs int32
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			atomic.AddInt32(&reqs, 1)
			w.WriteHeader(500)
		}))
		m, err := New(Config{APIKey: "k", BaseURL: srv.URL}).ImageModel("gpt-image-1")
		if err != nil {
			t.Fatal(err)
		}
		_, err = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "a cat",
			ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{"size": v}}})
		srv.Close()
		if err == nil || atomic.LoadInt32(&reqs) != 0 {
			t.Errorf("size=%s: err=%v requests=%d, want an error and zero requests", name, err, reqs)
		}
	}
}
