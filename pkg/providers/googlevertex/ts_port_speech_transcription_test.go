package googlevertex

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func tssAssertHeadersAndUserAgent(t *testing.T, tr *tsvbTransport) {
	t.Helper()
	tr.url(t)
	h := tr.reqs[0].Header
	if h.Get("Custom-Provider-Header") != "provider-header-value" || h.Get("Custom-Request-Header") != "request-header-value" {
		t.Fatalf("headers = %v", h)
	}
	if !strings.Contains(h.Get("User-Agent"), "ai-sdk-google-vertex/") {
		t.Fatalf("User-Agent = %q, want it to contain ai-sdk-google-vertex/ (TS pins version 0.0.0-test via a version mock; the Go version is not mockable)", h.Get("User-Agent"))
	}
}

// TS: packages/google-vertex/src/google-vertex-cloud-tts-speech-model.test.ts :: doGenerate > should pass headers and user agent
func TestTSPortCloudTTSPassesHeadersAndUserAgent(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "us-central1", Headers: map[string]string{"Custom-Provider-Header": "provider-header-value"}})
	m, err := p.Speech("chirp-3-hd")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hello!", Headers: map[string]string{"Custom-Request-Header": "request-header-value"}})
	tssAssertHeadersAndUserAgent(t, tr)
}

// TS: packages/google-vertex/src/google-vertex-transcription-model.test.ts :: doGenerate > should pass headers and user agent
func TestTSPortTranscriptionPassesHeadersAndUserAgent(t *testing.T) {
	p, tr := tsvbProvider(t, Config{Project: "test-project", Location: "us-central1", Headers: map[string]string{"Custom-Provider-Header": "provider-header-value"}})
	m, err := p.TranscriptionModel("chirp_2")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{
		Audio: []byte{1, 2, 3, 4, 5, 6, 7, 8}, MimeType: "audio/wav", Headers: map[string]string{"Custom-Request-Header": "request-header-value"},
	})
	tssAssertHeadersAndUserAgent(t, tr)
}

// TS: packages/google-vertex/src/google-vertex-transcription-model.test.ts :: region validation > rejects an injected per-request region under %s before fetching
func TestTSPortTranscriptionRejectsInjectedRegion(t *testing.T) {
	for _, namespace := range []string{"googleVertex", "vertex", "google"} {
		t.Run(namespace, func(t *testing.T) {
			p, tr := tsvbProvider(t, Config{Project: "test", Location: "us-central1"})
			m, err := p.TranscriptionModel("chirp_3")
			if err != nil {
				t.Fatal(err)
			}
			_, err = m.DoTranscribe(context.Background(), &provider.TranscriptionOptions{
				Audio: []byte{1, 2, 3, 4, 5, 6, 7, 8}, MimeType: "audio/wav",
				ProviderOptions: map[string]interface{}{namespace: map[string]interface{}{"region": "user@internal:8080/#"}},
			})
			var arg *providererrors.InvalidArgumentError
			if !errors.As(err, &arg) || arg.Field != "region" {
				t.Fatalf("err = %v (%T), want InvalidArgumentError for region", err, err)
			}
			if len(tr.reqs) != 0 {
				t.Fatalf("requests = %d, want none", len(tr.reqs))
			}
		})
	}
}
