package google

import (
	"context"
	"errors"
	"io"
	"math"
	"strings"
	"testing"
	"time"
)

func r110provfix2BadSetups() map[string]map[string]interface{} {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	return map[string]map[string]interface{}{
		"cycle": {"model": "models/m", "inputAudioTranscription": cyc},
		"chan":  {"model": "models/m", "inputAudioTranscription": make(chan int)},
		"func":  {"model": "models/m", "inputAudioTranscription": func() {}},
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

func r110provfix2WS(url string) string { return "ws" + strings.TrimPrefix(url, "http") }

// An unencodable setup value is an error and no frame reaches the server; an
// ordinary setup (NaN encodes as null, as in JSON.stringify) is byte-identical.
func TestR110provfix2TranscriptionSetupEncodeError(t *testing.T) {
	for name, setup := range r110provfix2BadSetups() {
		t.Run(name, func(t *testing.T) {
			server := newLiveTranscriptionTestServer(t)
			defer server.close()
			stream := newGoogleLiveTranscriptionStream(context.Background(), googleLiveTranscriptionStreamConfig{
				url: r110provfix2WS(server.ts.URL), setup: setup, inputAudioRate: 16000, audio: newChanAudioStream([]byte{1}),
			})
			defer stream.Close() //nolint:errcheck
			err := r110provfix2Drain(t, func() error { _, err := stream.Next(); return err })
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("Next error = %v, want an encode error", err)
			}
			time.Sleep(50 * time.Millisecond)
			if got := server.rawFrames(); len(got) != 0 {
				t.Fatalf("server received %v, want no frames", got)
			}
		})
	}
}

func TestR110provfix2TranscriptionSetupOrdinaryBytes(t *testing.T) {
	server := newLiveTranscriptionTestServer(t)
	defer server.close()
	setup := map[string]interface{}{
		"inputAudioTranscription": map[string]interface{}{"mode": "m", "languageCodes": []string{"en"}, "wordTimestamp": math.NaN()},
		"model":                   "models/m",
	}
	stream := newGoogleLiveTranscriptionStream(context.Background(), googleLiveTranscriptionStreamConfig{
		url: r110provfix2WS(server.ts.URL), setup: setup, inputAudioRate: 16000, audio: newBlockingAudioStream(),
	})
	defer stream.Close() //nolint:errcheck
	server.waitFor(t, func(m map[string]interface{}) bool { _, ok := m["setup"]; return ok }, 2*time.Second)
	want := `{"setup":{"model":"models/m","inputAudioTranscription":{"languageCodes":["en"],"wordTimestamp":null,"mode":"m"}}}`
	if got := server.rawFrames()[0]; got != want {
		t.Fatalf("setup frame\n got %s\nwant %s", got, want)
	}
}

func TestR110provfix2SpeechTranslationSetupEncodeError(t *testing.T) {
	for name, setup := range r110provfix2BadSetups() {
		t.Run(name, func(t *testing.T) {
			server := newLiveTranscriptionTestServer(t)
			defer server.close()
			stream := newGoogleLiveSpeechTranslationStream(context.Background(), googleLiveSpeechTranslationStreamConfig{
				url: r110provfix2WS(server.ts.URL), setup: setup, inputAudioRate: 16000, audio: newChanAudioStream([]byte{1}),
			})
			defer stream.Close() //nolint:errcheck
			err := r110provfix2Drain(t, func() error { _, err := stream.Next(); return err })
			if err == nil || errors.Is(err, io.EOF) {
				t.Fatalf("Next error = %v, want an encode error", err)
			}
			time.Sleep(50 * time.Millisecond)
			if got := server.rawFrames(); len(got) != 0 {
				t.Fatalf("server received %v, want no frames", got)
			}
		})
	}
}

func TestR110provfix2SpeechTranslationSetupOrdinaryBytes(t *testing.T) {
	server := newLiveTranscriptionTestServer(t)
	defer server.close()
	setup := map[string]interface{}{
		"generationConfig": map[string]interface{}{"translationConfig": map[string]interface{}{"echoTargetLanguage": true, "targetLanguageCode": "fr"}, "responseModalities": []string{"AUDIO"}},
		"model":            "models/m",
	}
	stream := newGoogleLiveSpeechTranslationStream(context.Background(), googleLiveSpeechTranslationStreamConfig{
		url: r110provfix2WS(server.ts.URL), setup: setup, inputAudioRate: 16000, audio: newBlockingAudioStream(),
	})
	defer stream.Close() //nolint:errcheck
	server.waitFor(t, func(m map[string]interface{}) bool { _, ok := m["setup"]; return ok }, 2*time.Second)
	want := `{"setup":{"model":"models/m","generationConfig":{"responseModalities":["AUDIO"],"translationConfig":{"targetLanguageCode":"fr","echoTargetLanguage":true}}}}`
	if got := server.rawFrames()[0]; got != want {
		t.Fatalf("setup frame\n got %s\nwant %s", got, want)
	}
}
