package fal_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providers/fal"
)

// Typed nil pointers, nil maps and nil slices as the fal option namespace send
// the same requests as an absent namespace.
func TestR102clsbFalTypedNilOptionsSendTheAbsentRequest(t *testing.T) {
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		bodies = append(bodies, r.Method+" "+r.URL.Path+" "+string(b))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("{}"))
	}))
	defer srv.Close()
	p := fal.New(fal.Config{APIKey: "k", BaseURL: srv.URL})
	run := func(po map[string]interface{}) []string {
		mu.Lock()
		bodies = nil
		mu.Unlock()
		if m, err := p.ImageModel("fal-ai/flux/dev"); err == nil {
			_, _ = m.DoGenerate(context.Background(), &provider.ImageGenerateOptions{Prompt: "cat", ProviderOptions: po})
		}
		if m, err := p.SpeechModel("fal-ai/minimax/speech-02-hd"); err == nil {
			_, _ = m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", ProviderOptions: po})
		}
		if m, err := p.TranscriptionModel("fal-ai/whisper"); err == nil {
			_, _ = m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("abc"), MimeType: "audio/mpeg", ProviderOptions: po})
		}
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), bodies...)
	}
	want := run(nil)
	if len(want) == 0 {
		t.Fatal("no requests recorded")
	}
	for i, v := range []interface{}{map[string]interface{}(nil), map[string]string(nil), (*map[string]interface{})(nil), (*struct{ X int })(nil)} {
		if got := run(map[string]interface{}{"fal": v}); !reflect.DeepEqual(got, want) {
			t.Errorf("%d (%T): requests %v, want %v", i, v, got, want)
		}
	}
}
