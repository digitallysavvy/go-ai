package lmnt

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Round 116, class "dropped": a providerOptions.lmnt option of the wrong type
// was ignored and the request went out without it. Every documented option
// of every wrong type is now an error with zero requests.
func TestR116sweepdroppedWrongTypedSpeechOptionFailsWithZeroRequests(t *testing.T) {
	wrong := map[string][]interface{}{
		"conversational": {"yes", 1.0, []interface{}{true}},
		"length":         {"5", true, map[string]interface{}{}},
		"seed":           {"1", true, 1.5},
		"speed":          {"fast", true, []interface{}{}},
		"temperature":    {"0.2", true, map[string]interface{}{}},
		"topP":           {"0.2", false, []interface{}{}},
		"sampleRate":     {"24000", true, 24000.5},
	}
	for key, values := range wrong {
		for _, v := range values {
			var reqs int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				atomic.AddInt32(&reqs, 1)
				_, _ = w.Write([]byte("RIFF"))
			}))
			p := New(Config{APIKey: "k", BaseURL: srv.URL})
			m, err := p.SpeechModel("aurora")
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", Voice: "v",
				ProviderOptions: map[string]interface{}{"lmnt": map[string]interface{}{key: v}}})
			srv.Close()
			if testing.Verbose() {
				t.Logf("%s=%#v: err=%v", key, v, err)
			}
			if err == nil || atomic.LoadInt32(&reqs) != 0 {
				t.Errorf("%s=%#v: err=%v requests=%d, want an error and zero requests", key, v, err, reqs)
			}
		}
	}
}
