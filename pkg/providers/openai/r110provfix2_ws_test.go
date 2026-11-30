package openai

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// r110provfix2SessionCases are session-setup maps a caller can put in the
// session frame: a value that cannot be encoded must fail the stream with an
// error and send nothing; an ordinary one (NaN encodes as null, as in
// JSON.stringify) goes out byte-identical to the unchecked encoder.
func r110provfix2BadSessions() map[string]map[string]interface{} {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	return map[string]map[string]interface{}{
		"cycle": {"type": "session.update", "session": map[string]interface{}{"x": cyc}},
		"chan":  {"type": "session.update", "session": map[string]interface{}{"x": make(chan int)}},
		"func":  {"type": "session.update", "session": map[string]interface{}{"x": func() {}}},
	}
}

func r110provfix2Drain(t *testing.T, next func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() {
		for {
			if err := next(); err != nil {
				done <- err
				return
			}
		}
	}()
	select {
	case err := <-done:
		return err
	case <-time.After(5 * time.Second):
		t.Fatal("stream did not end")
		return nil
	}
}

func TestR110provfix2TranscriptionSessionEncodeError(t *testing.T) {
	for name, session := range r110provfix2BadSessions() {
		t.Run(name, func(t *testing.T) {
			server := newRealtimeTranscriptionTestServer(t)
			defer server.close()
			stream := NewOpenAIRealtimeTranscriptionStream(context.Background(), OpenAIRealtimeTranscriptionStreamConfig{
				URL:           "ws" + strings.TrimPrefix(server.ts.URL, "http"),
				SessionUpdate: session,
				Audio:         newChanTestAudioStream([]byte{1}),
			})
			defer stream.Close() //nolint:errcheck
			err := r110provfix2Drain(t, func() error { _, err := stream.Next(); return err })
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("Next error = %v, want an encode error", err)
			}
			time.Sleep(50 * time.Millisecond)
			if got := server.receivedTypes(); len(got) != 0 {
				t.Fatalf("server received frames %v, want none", got)
			}
		})
	}
}

func TestR110provfix2TranscriptionSessionOrdinaryBytes(t *testing.T) {
	server := newRealtimeTranscriptionTestServer(t)
	defer server.close()
	session := BuildOpenAIRealtimeTranscriptionSession("gpt-realtime-whisper", provider.AudioFormat{Type: "audio/pcm"}, TranscriptionStreamOpenAIOptionsValue{})
	session["nan"] = math.NaN()
	want := providerutils.StringifyOrdered(session, openAIRealtimeTranscriptionSessionOrder)
	stream := NewOpenAIRealtimeTranscriptionStream(context.Background(), OpenAIRealtimeTranscriptionStreamConfig{
		URL:           "ws" + strings.TrimPrefix(server.ts.URL, "http"),
		SessionUpdate: session,
		Audio:         newChanTestAudioStream(),
	})
	defer stream.Close() //nolint:errcheck
	server.waitForReceived(t, "session.update", 2*time.Second)
	server.mu.Lock()
	got := server.rawReceived[0]
	server.mu.Unlock()
	if got != want {
		t.Fatalf("session frame\n got %s\nwant %s", got, want)
	}
}

func TestR110provfix2SpeechTranslationSessionEncodeError(t *testing.T) {
	for name, session := range r110provfix2BadSessions() {
		t.Run(name, func(t *testing.T) {
			server := newRealtimeTranscriptionTestServer(t)
			defer server.close()
			stream := newOpenAIRealtimeSpeechTranslationStream(context.Background(), openAIRealtimeSpeechTranslationStreamConfig{
				url:           "ws" + strings.TrimPrefix(server.ts.URL, "http"),
				sessionUpdate: session,
				audio:         newChanTestAudioStream([]byte{1}),
			})
			defer stream.Close() //nolint:errcheck
			err := r110provfix2Drain(t, func() error { _, err := stream.Next(); return err })
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("Next error = %v, want an encode error", err)
			}
			time.Sleep(50 * time.Millisecond)
			if got := server.receivedTypes(); len(got) != 0 {
				t.Fatalf("server received frames %v, want none", got)
			}
		})
	}
}

func TestR110provfix2SpeechTranslationSessionOrdinaryBytes(t *testing.T) {
	server := newRealtimeTranscriptionTestServer(t)
	defer server.close()
	session := map[string]interface{}{"type": "session.update", "session": map[string]interface{}{"b": 1, "a": math.NaN()}}
	want := providerutils.StringifyOrdered(session, openAIRealtimeSpeechTranslationSessionOrder)
	stream := newOpenAIRealtimeSpeechTranslationStream(context.Background(), openAIRealtimeSpeechTranslationStreamConfig{
		url:           "ws" + strings.TrimPrefix(server.ts.URL, "http"),
		sessionUpdate: session,
		audio:         newChanTestAudioStream(),
	})
	defer stream.Close() //nolint:errcheck
	server.waitForReceived(t, "session.update", 2*time.Second)
	server.mu.Lock()
	got := server.rawReceived[0]
	server.mu.Unlock()
	if got != want {
		t.Fatalf("session frame\n got %s\nwant %s", got, want)
	}
}
