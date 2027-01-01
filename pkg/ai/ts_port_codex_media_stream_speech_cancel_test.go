package ai

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type codexSpeechOpenStream struct {
	sliceSpeechStream
	*blockingSpeechStream
}

func (s *codexSpeechOpenStream) Next() (*provider.SpeechStreamPart, error) {
	if s.i < len(s.parts) {
		return s.sliceSpeechStream.Next()
	}
	return s.blockingSpeechStream.Next()
}

func (s *codexSpeechOpenStream) Err() error   { return s.blockingSpeechStream.Err() }
func (s *codexSpeechOpenStream) Close() error { return s.blockingSpeechStream.Close() }

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should reject result promises and error the output on a user abort while doStream is pending
func TestTSPortCodexMediaStreamSpeechUserAbort(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, timeout := context.WithTimeout(t.Context(), 5*time.Second)
		defer timeout()
		ctx, abort := context.WithCancelCause(ctx)
		defer abort(nil)
		entered, release := make(chan struct{}), make(chan struct{})
		defer close(release)
		model := &mockStreamingSpeechModel{doStream: func(context.Context, *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
			close(entered)
			<-release
			return nil, errors.New("unblocked by test cleanup")
		}}
		result, err := ExperimentalStreamSpeech(ctx, StreamSpeechOptions{Model: model, Text: "Hi"})
		if err != nil {
			t.Fatal(err)
		}
		full, err := result.FullStream()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = full.Close() }()
		usageErr, readErr := make(chan error, 1), make(chan error, 1)
		go func() {
			_, err := result.Usage()
			usageErr <- err
		}()
		go func() {
			_, err := full.Next()
			readErr <- err
		}()
		select {
		case <-entered:
		case <-ctx.Done():
			t.Fatal("provider setup did not start")
		}
		synctest.Wait()
		want := errors.New("user abort")
		abort(want)
		for test, got := range map[string]<-chan error{"usage": usageErr, "read": readErr} {
			select {
			case err := <-got:
				if !errors.Is(err, want) {
					t.Fatalf("%s error = %v, want user abort", test, err)
				}
			case <-time.After(time.Second):
				t.Fatalf("%s did not settle while provider setup was blocked", test)
			}
		}
	})
}

func TestTSPortCodexMediaStreamSpeechEarlyClose(t *testing.T) {
	for _, tc := range []struct {
		name              string
		audio, checkClose bool
	}{
		// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should not throw when breaking out of fullStream early
		{"BreakFull", false, false},
		// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should abort the model call when fullStream is cancelled
		{"CancelFull", false, true},
		// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should cancel the model stream without unhandled rejections when audioStream is cancelled early
		{"BreakAudio", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bs := newBlockingSpeechStream()
			t.Cleanup(func() { _ = bs.Close() })
			providerStream := &codexSpeechOpenStream{
				sliceSpeechStream: sliceSpeechStream{parts: []provider.SpeechStreamPart{
					{Type: "stream-start", Warnings: []types.Warning{}}, audioPart("\x01"),
				}},
				blockingSpeechStream: bs,
			}
			var providerCtx context.Context
			model := &mockStreamingSpeechModel{doStream: func(ctx context.Context, _ *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
				providerCtx = ctx
				return &provider.SpeechStreamResult{Stream: providerStream}, nil
			}}
			r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi", Model: model})
			if tc.audio {
				s, err := r.AudioStream()
				if err != nil {
					t.Fatal(err)
				}
				part, err := s.Next()
				if err != nil || len(part) != 1 || part[0] != 1 {
					t.Fatalf("audio = %v, want [1], error = %v", part, err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			} else {
				s, err := r.FullStream()
				if err != nil {
					t.Fatal(err)
				}
				part, err := s.Next()
				if err != nil || part.Type != "audio" {
					t.Fatalf("part = %#v, want audio, error = %v", part, err)
				}
				if err := s.Close(); err != nil {
					t.Fatal(err)
				}
			}
			if tc.checkClose {
				select {
				case <-bs.closed:
					if providerCtx.Err() == nil {
						t.Fatal("provider context was not cancelled")
					}
				case <-time.After(5 * time.Second):
					t.Fatal("provider stream was not closed")
				}
			}
		})
	}
}
