package deepgram

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

type r111tailPanics struct{}

func (r111tailPanics) MarshalJSON() ([]byte, error) { panic("r111tail boom") }

type r111tailFails struct{}

func (r111tailFails) MarshalJSON() ([]byte, error) { return nil, errors.New("r111tail refuses") }

// TestR111tailUnencodableOptionIsAnErrorNotACrashOrDrop: a member of
// providerOptions.deepgram whose MarshalJSON panics or errors is an error
// naming providerOptions.deepgram, with zero requests, on every REST and
// streaming entry point (before: panic in the option readers, or the whole
// option object silently treated as absent). Control: an ordinary option
// reaches the server.
func TestR111tailUnencodableOptionIsAnErrorNotACrashOrDrop(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "refused", http.StatusForbidden)
	}))
	defer srv.Close()
	p := New(Config{APIKey: "FAKE" + "dgTailKey", BaseURL: srv.URL})
	speech, err := p.SpeechModel("aura-2-thalia-en")
	if err != nil {
		t.Fatal(err)
	}
	flux, err := p.SpeechModel("flux")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := p.TranscriptionModel("nova-3")
	if err != nil {
		t.Fatal(err)
	}
	stream, err := p.TranscriptionModel("flux-general-en")
	if err != nil {
		t.Fatal(err)
	}
	rate := 16000
	call := map[string]func(po map[string]interface{}) error{
		"speech": func(po map[string]interface{}) error {
			_, err := speech.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "hi", ProviderOptions: po})
			return err
		},
		"transcribe": func(po map[string]interface{}) error {
			_, err := batch.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav", ProviderOptions: po})
			return err
		},
		"transcribe stream": func(po map[string]interface{}) error {
			_, err := stream.(provider.TranscriptionStreamer).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
				InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, ProviderOptions: po})
			return err
		},
		"speech stream": func(po map[string]interface{}) error {
			_, err := flux.(provider.SpeechStreamer).DoStreamSpeech(context.Background(), &provider.SpeechStreamOptions{Text: r110s3NewText(), ProviderOptions: po})
			return err
		},
	}
	values := map[string]interface{}{"panics": r111tailPanics{}, "errors": r111tailFails{}}
	for entry, do := range call {
		for vname, v := range values {
			for _, shape := range []string{"member", "nested"} {
				member := v
				if shape == "nested" {
					member = []interface{}{map[string]interface{}{"k": v}}
				}
				hits.Store(0)
				var err error
				func() {
					defer func() {
						if r := recover(); r != nil {
							t.Errorf("%s / %s / %s: panic %v", entry, vname, shape, r)
						}
					}()
					err = do(map[string]interface{}{"deepgram": map[string]interface{}{"tag": member}})
				}()
				if err == nil || !strings.Contains(err.Error(), "providerOptions.deepgram") {
					t.Errorf("%s / %s / %s: err = %v", entry, vname, shape, err)
				}
				if n := hits.Load(); n != 0 {
					t.Errorf("%s / %s / %s: %d requests", entry, vname, shape, n)
				}
			}
		}
	}
	hits.Store(0)
	if err := call["speech"](map[string]interface{}{"deepgram": map[string]interface{}{"tag": "x"}}); err == nil || hits.Load() == 0 {
		t.Fatalf("ordinary option: err = %v, requests %d", err, hits.Load())
	}
}
