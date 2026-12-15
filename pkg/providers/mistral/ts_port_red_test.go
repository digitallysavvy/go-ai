//go:build tsportred

package mistral

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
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
