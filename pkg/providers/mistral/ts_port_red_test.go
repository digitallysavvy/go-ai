//go:build tsportred

package mistral

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports that fail against the current product. They live under the
// tsportred tag so the package stays green; each is a finding in the report.

// TS: packages/mistral/src/mistral-transcription-stream.test.ts :: realtime transcription > passes provider and request headers, custom URLs, and future model IDs through
//
// Finding (medium): for the configured baseURL "<host>/custom/" TS requests
// <host>/custom/audio/transcriptions/realtime; Go requests
// <host>/custom/v1/audio/transcriptions/realtime (the provider always adds /v1
// to the configured root). TS inputs unchanged. The TS undefined-valued
// header ('X-Undefined': undefined) has no Go form; it is left out.
func TestTSPortRedMistralStreamPassesHeadersAndCustomURL(t *testing.T) {
	srv := newTSMSServer(t, false)
	p := New(Config{
		APIKey: "test-key", BaseURL: srv.ts.URL + "/custom/",
		Headers: map[string]string{"X-Provider": "provider", "X-Override": "old"},
	})
	result, err := p.TranscriptionModel("future/model")
	if err != nil {
		t.Fatal(err)
	}
	m := result.(*TranscriptionModel)
	audio := newTSMSAudio(true)
	// A reader is started because Go connects once the first part is taken.
	tsMSStartOn(t, srv, m, &provider.TranscriptionStreamOptions{
		Audio: audio, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm"},
		Headers: map[string]string{"X-Request": "request", "X-Override": "new"},
	})
	hs := srv.waitHandshakes(t, 1)[0]
	if got, want := hs.URL.Path, "/custom/audio/transcriptions/realtime"; got != want {
		t.Errorf("handshake path = %q, want %q (TS ws.url ws://host/custom/audio/transcriptions/realtime?model=future%%2Fmodel)", got, want)
	}
	if got, want := hs.URL.RawQuery, "model=future%2Fmodel"; got != want {
		t.Errorf("handshake query = %q, want %q", got, want)
	}
	for k, want := range map[string]string{"Authorization": "Bearer test-key", "X-Provider": "provider", "X-Request": "request", "X-Override": "new"} {
		if got := hs.Header.Values(k); len(got) != 1 || got[0] != want {
			t.Errorf("header %s = %v, want [%s]", k, got, want)
		}
	}
	if !strings.Contains(hs.Header.Get("User-Agent"), "ai-sdk-mistral/") {
		t.Errorf("user-agent = %q", hs.Header.Get("User-Agent"))
	}
	srv.send(map[string]interface{}{"type": "session.created"})
	session, _ := srv.waitFrames(t, 1)[0]["session"].(map[string]interface{})
	af, _ := session["audio_format"].(map[string]interface{})
	if af["sample_rate"] != float64(16000) {
		t.Errorf("sample_rate = %v, want 16000", af["sample_rate"])
	}
}

// tsMSURLRecorder answers every request with status 200 and body and records
// the URLs requested.
func tsMSURLRecorder(body string, urls *[]string) *http.Client {
	return &http.Client{Transport: tsRoundTripFunc(func(r *http.Request) (*http.Response, error) {
		*urls = append(*urls, r.URL.String())
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
	})}
}

// TS: packages/mistral/src/mistral-speech-model.test.ts :: doGenerate > should use a custom base URL
//
// Finding (medium): baseURL "https://custom.mistral.example/v2/" is requested
// by TS as https://custom.mistral.example/v2/audio/speech; Go requests
// https://custom.mistral.example/v2/v1/audio/speech (the provider adds /v1
// unless the configured value ends in /v1). TS input unchanged.
func TestTSPortRedMistralSpeechCustomBaseURL(t *testing.T) {
	var urls []string
	p := New(Config{APIKey: "test-api-key", BaseURL: "https://custom.mistral.example/v2/", HTTPClient: tsMSURLRecorder(`{"audio_data":"SUQzBAAAAAAA"}`, &urls)})
	_, _ = NewSpeechModel(p, "voxtral-mini-tts-latest").DoGenerate(context.Background(), &provider.SpeechGenerateOptions{Text: "Hello from the AI SDK!"})
	if len(urls) != 1 || urls[0] != "https://custom.mistral.example/v2/audio/speech" {
		t.Errorf("requested URLs = %v, want [https://custom.mistral.example/v2/audio/speech]", urls)
	}
}

// TS: packages/mistral/src/mistral-transcription-model.test.ts :: doGenerate > should use a custom base URL and fetch implementation
//
// Finding (medium): same difference as the speech case, for
// .../v2/audio/transcriptions.
func TestTSPortRedMistralTranscriptionCustomBaseURL(t *testing.T) {
	var urls []string
	p := New(Config{APIKey: "test-api-key", BaseURL: "https://custom.mistral.example/v2/", HTTPClient: tsMSURLRecorder(`{"model":"voxtral-mini-latest","text":"Hello","language":null,"segments":[],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`, &urls)})
	_, _ = NewTranscriptionModel(p, "voxtral-mini-latest").DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte{1, 2, 3}, MimeType: "audio/wav"})
	if len(urls) != 1 || urls[0] != "https://custom.mistral.example/v2/audio/transcriptions" {
		t.Errorf("requested URLs = %v, want [https://custom.mistral.example/v2/audio/transcriptions]", urls)
	}
}

// Table of the URL each endpoint requests for one configured value (no TS
// case of its own; it shows the speech and transcription findings are
// provider-wide). TS requests <baseURL>/<path> for every endpoint.
func TestTSPortRedMistralCustomBaseURLEveryEndpoint(t *testing.T) {
	const base = "https://custom.mistral.example/v2/"
	var urls []string
	client := tsMSURLRecorder(`{}`, &urls)
	p := New(Config{APIKey: "test-api-key", BaseURL: base, HTTPClient: client})
	ctx := context.Background()
	prompt := types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hi"}}}}}
	lm, _ := p.LanguageModel("mistral-small-latest")
	_, _ = lm.DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt})
	_, _ = p.ConversationModel("mistral-small-latest").DoGenerate(ctx, &provider.GenerateOptions{Prompt: prompt})
	em, _ := p.EmbeddingModel("mistral-embed")
	_, _ = em.DoEmbed(ctx, "hi", nil)
	_, _ = NewSpeechModel(p, "voxtral-mini-tts-latest").DoGenerate(ctx, &provider.SpeechGenerateOptions{Text: "hi"})
	_, _ = NewTranscriptionModel(p, "voxtral-mini-latest").DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte{1}, MimeType: "audio/wav"})
	_, _ = p.ExperimentalRealtime().CreateSession(ctx, RealtimeCreateSessionOptions{Model: "m"})
	ws, _ := mistralRealtimeTranscriptionURL(p.baseURL, "m")
	urls = append(urls, ws)
	want := []string{
		"https://custom.mistral.example/v2/chat/completions",
		"https://custom.mistral.example/v2/conversations",
		"https://custom.mistral.example/v2/embeddings",
		"https://custom.mistral.example/v2/audio/speech",
		"https://custom.mistral.example/v2/audio/transcriptions",
		"https://custom.mistral.example/v2/audio/sessions",
		"wss://custom.mistral.example/v2/audio/transcriptions/realtime?model=m",
	}
	for i := range want {
		if i >= len(urls) || urls[i] != want[i] {
			got := "(missing)"
			if i < len(urls) {
				got = urls[i]
			}
			t.Errorf("endpoint %d: requested %s, TS requests %s", i, got, want[i])
		}
	}
}
