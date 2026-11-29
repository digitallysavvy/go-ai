package openai

import (
	"context"
	"io"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// TS openai-transcription-model.test.ts doStream (2c7a5a018c) "should stream
// %s using OpenAI realtime transcription" for whisper-1, gpt-4o-transcribe
// and gpt-4o-mini-transcribe.
func TestR100provbStreamsRealtimeTranscriptionForRESTModels(t *testing.T) {
	for _, modelID := range []string{"whisper-1", "gpt-4o-transcribe", "gpt-4o-mini-transcribe"} {
		t.Run(modelID, func(t *testing.T) {
			server := newRealtimeTranscriptionTestServer(t)
			defer server.close()
			p := New(Config{APIKey: "test-key", BaseURL: server.ts.URL})
			model := NewTranscriptionModel(p, modelID)
			rate := 24000
			result, err := model.DoStream(context.Background(), &provider.TranscriptionStreamOptions{
				Audio:            newChanTestAudioStream([]byte{1, 2, 3}),
				InputAudioFormat: provider.AudioFormat{Type: "audio/pcm", Rate: &rate},
			})
			if err != nil {
				t.Fatalf("DoStream: %v", err)
			}
			defer result.Stream.Close() //nolint:errcheck

			got := server.waitForReceived(t, "session.update", time.Second)
			want := map[string]interface{}{
				"type": "session.update",
				"session": map[string]interface{}{
					"type": "transcription",
					"audio": map[string]interface{}{"input": map[string]interface{}{
						"format":         map[string]interface{}{"type": "audio/pcm", "rate": float64(24000)},
						"transcription":  map[string]interface{}{"model": modelID},
						"turn_detection": nil,
					}},
				},
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("session.update = %#v\nwant %#v", got, want)
			}
			server.toSend <- map[string]interface{}{"type": "conversation.item.input_audio_transcription.completed", "item_id": "item-1", "transcript": "Hello"}
			for {
				part, err := result.Stream.Next()
				if err == io.EOF {
					t.Fatal("stream ended without transcript-final")
				}
				if err != nil {
					t.Fatal(err)
				}
				if part.Type == provider.TranscriptionStreamPartTypeFinal {
					if part.ID != "item-1" || part.Text != "Hello" {
						t.Fatalf("final = %+v", part)
					}
					return
				}
			}
		})
	}
}
