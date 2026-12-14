package gladia

import (
	"context"
	"net/http"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/providers/internal/callerclient"
)

// The result poll of the transcription job is a same-origin request to the
// provider's own host: the caller's HTTPClient carries it.
func TestCallerClientCarriesTheResultPoll(t *testing.T) {
	kit := callerclient.New(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"status":"done","result":{"metadata":{"audio_duration":1},"transcription":{"full_transcript":"t","languages":[],"utterances":[]}}}`))
	}))
	m := &TranscriptionModel{provider: New(Config{APIKey: "secret", BaseURL: kit.Server.URL, HTTPClient: kit.Client}), modelID: "default"}
	if _, _, err := m.pollResult(context.Background(), kit.Server.URL+"/result", nil, defaultPollInterval, defaultPollTimeout); err != nil {
		t.Fatal(err)
	}
	kit.Check(1)
}
