package assemblyai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TestR110integCyclicTranscriptionOptionFailsBeforeAnyRequest: a cyclic member
// under providerOptions.assemblyai is the provfix3 cycle error with zero
// requests on batch transcription (v0.5.2 skipped the member and sent the
// request) and on the round-110 streaming transcription (zero handshakes).
// An ordinary option value still reaches the server.
func TestR110integCyclicTranscriptionOptionFailsBeforeAnyRequest(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		http.Error(w, "refused", http.StatusForbidden)
	}))
	defer srv.Close()
	p := New(Config{APIKey: "FAKE" + "asmCycleKey", BaseURL: srv.URL + "/v2", StreamingBaseURL: srv.URL})
	cyc := func() map[string]interface{} {
		m := map[string]interface{}{"x": 1}
		m["self"] = m
		return m
	}
	forms := map[string]interface{}{
		"cyclic map":    cyc(),
		"nested member": map[string]interface{}{"speakerLabels": true, "customSpelling": []interface{}{cyc()}},
	}
	batch, err := p.TranscriptionModel(ModelAssemblyAISTT37)
	if err != nil {
		t.Fatal(err)
	}
	stream, err := p.TranscriptionModel(ModelAssemblyAISTT37Realtime)
	if err != nil {
		t.Fatal(err)
	}
	rate := 16000
	for name, v := range forms {
		hits.Store(0)
		po := map[string]interface{}{"assemblyai": v}
		_, err := batch.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav", ProviderOptions: po})
		if err == nil || !strings.Contains(err.Error(), "must not contain a reference cycle") {
			t.Errorf("batch %s: err = %v", name, err)
		}
		_, err = stream.(provider.TranscriptionStreamer).DoStream(context.Background(), &provider.TranscriptionStreamOptions{
			Audio: nil, InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate}, ProviderOptions: po})
		if err == nil || !strings.Contains(err.Error(), "must not contain a reference cycle") {
			t.Errorf("stream %s: err = %v", name, err)
		}
		if n := hits.Load(); n != 0 {
			t.Errorf("%s: %d requests reached the server", name, n)
		}
	}
	// Ordinary value: the request is sent (and fails on the 403).
	hits.Store(0)
	_, err = batch.DoTranscribe(context.Background(), &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/wav",
		ProviderOptions: map[string]interface{}{"assemblyai": map[string]interface{}{"speakerLabels": true}}})
	if err == nil || strings.Contains(err.Error(), "reference cycle") || hits.Load() == 0 {
		t.Fatalf("ordinary option: err = %v, requests %d", err, hits.Load())
	}
}
