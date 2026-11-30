package elevenlabs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

func r111tailChain(levels int) interface{} {
	var v interface{} = "leaf"
	for i := 0; i < levels; i++ {
		v = map[string]interface{}{"a": v}
	}
	return v
}

// TestR111tailProviderOptionsDepthLimit: provider options nested 9,999 levels
// are read and the request is sent; 10,001 levels is an error saying the
// options are nested too deeply (not a cycle), with zero requests (before:
// the options were left un-normalized and the call went on).
func TestR111tailProviderOptionsDepthLimit(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "refused", http.StatusForbidden)
	}))
	defer srv.Close()
	p := New(Config{APIKey: "FAKE" + "elTailKey", BaseURL: srv.URL})
	speech, err := p.SpeechModel("eleven_multilingual_v2")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := p.TranscriptionModel("scribe_v1")
	if err != nil {
		t.Fatal(err)
	}
	calls := map[string]func(po map[string]interface{}) error{
		"speech": func(po map[string]interface{}) error {
			_, err := speech.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", ProviderOptions: po})
			return err
		},
		"transcribe": func(po map[string]interface{}) error {
			_, err := batch.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav", ProviderOptions: po})
			return err
		},
	}
	for name, call := range calls {
		hits.Store(0)
		if err := call(map[string]interface{}{"elevenlabs": map[string]interface{}{"zzzDeep": r111tailChain(9997)}}); err == nil || hits.Load() == 0 {
			t.Errorf("%s 9,999 levels: err = %v, requests %d", name, err, hits.Load())
		}
		hits.Store(0)
		err := call(map[string]interface{}{"elevenlabs": map[string]interface{}{"zzzDeep": r111tailChain(9999)}})
		if err == nil || !strings.Contains(err.Error(), "nested more than 10000 levels deep") || strings.Contains(err.Error(), "cycle") || hits.Load() != 0 {
			t.Errorf("%s 10,001 levels: err = %v, requests %d", name, err, hits.Load())
		}
	}
}
