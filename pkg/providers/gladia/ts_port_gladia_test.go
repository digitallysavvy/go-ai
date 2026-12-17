package gladia

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS: packages/gladia/src/gladia-transcription-model.test.ts :: polling > stops before the first poll when the signal is already aborted
func TestTSPortGladiaStopsBeforeFirstPollWhenAborted(t *testing.T) {
	g, srv := r88provcNewGladia(t, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	m, _ := New(Config{APIKey: "k", BaseURL: srv.URL + "/v2"}).TranscriptionModel("")
	_, err := m.DoTranscribe(ctx, &provider.TranscriptionOptions{Audio: []byte("a"), MimeType: "audio/mpeg"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if g.polls != 0 {
		t.Fatalf("%d polls were made", g.polls)
	}
}

// TS: packages/gladia/src/gladia-error.test.ts :: gladiaErrorDataSchema > should parse Gladia resource exhausted error
func TestTSPortGladiaErrorParsesResourceExhausted(t *testing.T) {
	body := `{"error":{"message":"{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n","code":429}}`
	want := "{\n  \"error\": {\n    \"code\": 429,\n    \"message\": \"Resource has been exhausted (e.g. check quota).\",\n    \"status\": \"RESOURCE_EXHAUSTED\"\n  }\n}\n"
	message, code := parseGladiaErrorBody(429, []byte(body))
	if message != want || code != "429" {
		t.Fatalf("message = %q code = %q", message, code)
	}
}
