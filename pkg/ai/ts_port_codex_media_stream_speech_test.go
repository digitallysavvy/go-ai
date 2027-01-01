package ai

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os"
	"reflect"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var codexSpeechDate = time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)

func codexStreamSpeechResponse(parts ...provider.SpeechStreamPart) *provider.SpeechStreamResult {
	res := speechParts(parts...)
	res.Response = &provider.SpeechStreamResponseMetadata{Timestamp: codexSpeechDate, ModelID: "test-model-id", Headers: map[string]string{"x-test": "value"}}
	return res
}

func codexStreamSpeechBasic() []provider.SpeechStreamPart {
	characters := 11.0
	return []provider.SpeechStreamPart{
		{Type: "stream-start", Warnings: []types.Warning{}},
		{Type: "audio", Audio: []byte{1, 2}, AudioFormat: mpeg},
		{Type: "audio", Audio: []byte{3, 4}, AudioFormat: mpeg}, // provider decoding of "AwQ="
		{Type: "finish", Usage: &provider.SpeechStreamUsage{InputCharacters: &characters}},
	}
}

func codexRunSpeechStream(t *testing.T, opts StreamSpeechOptions, parts ...provider.SpeechStreamPart) *StreamSpeechResult {
	t.Helper()
	if opts.Model == nil {
		opts.Model = &mockStreamingSpeechModel{doStream: func(context.Context, *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
			return codexStreamSpeechResponse(parts...), nil
		}}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	t.Cleanup(cancel)
	result, err := ExperimentalStreamSpeech(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func codexReadSpeechAudio(t *testing.T, r *StreamSpeechResult) ([][]byte, error) {
	t.Helper()
	stream, err := r.AudioStream()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	var chunks [][]byte
	for {
		chunk, err := stream.Next()
		if err == io.EOF {
			return chunks, nil
		}
		if err != nil {
			return chunks, err
		}
		chunks = append(chunks, chunk)
	}
}

func codexReadSpeechFull(t *testing.T, r *StreamSpeechResult) []SpeechStreamPart {
	t.Helper()
	stream, err := r.FullStream()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = stream.Close() }()
	var parts []SpeechStreamPart
	for {
		part, err := stream.Next()
		if err == io.EOF {
			return parts
		}
		if err != nil {
			t.Fatal(err)
		}
		parts = append(parts, *part)
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should send args to doStream
func TestTSPortCodexMediaStreamSpeechArgs(t *testing.T) {
	var got *provider.SpeechStreamOptions
	model := &mockStreamingSpeechModel{doStream: func(_ context.Context, options *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
		got = options
		return codexStreamSpeechResponse(codexStreamSpeechBasic()...), nil
	}}
	speed := 1.1
	pm := map[string]interface{}{"mock": map[string]interface{}{"foo": "bar"}}
	r := codexRunSpeechStream(t, StreamSpeechOptions{Model: model, Text: "Hello world", Voice: "voice-id",
		OutputFormat: &provider.AudioFormat{Type: "audio/mpeg"}, Instructions: "calm", Speed: &speed, Language: "en",
		ProviderOptions: pm, Headers: map[string]string{"custom-header": "value"}, IncludeRawChunks: true})
	if _, err := r.Usage(); err != nil {
		t.Fatal(err)
	}
	want := &provider.SpeechStreamOptions{
		Text: got.Text, AbortSignal: got.AbortSignal, Voice: "voice-id",
		OutputFormat: &provider.AudioFormat{Type: "audio/mpeg"}, Instructions: "calm", Speed: &speed, Language: "en",
		ProviderOptions: pm, Headers: map[string]string{"custom-header": "value", "user-agent": "ai/" + sdkversion.Version},
		IncludeRawChunks: true,
	}
	if got.AbortSignal == nil || got.AbortSignal.Done() == nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("stream options = %#v, want %#v", got, want)
	}
}

func TestTSPortCodexMediaStreamSpeechTextParts(t *testing.T) {
	hello := []SpeechTextPart{{Text: "Hello "}, {Text: "world"}}
	dialogue := []SpeechTextPart{{Text: "Hi. "}, {Text: "Hello. ", Voice: "bob"}}
	for _, tc := range []struct {
		name, text  string
		parts       []SpeechTextPart
		stringsOnly bool
	}{
		// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should pass %s as a text part stream
		{"String", "Hello world", []SpeechTextPart{{Text: "Hello world"}}, false},
		{"AsyncIterable", "", hello, true},
		{"ReadableStream", "", hello, true},
		{"Array", "", dialogue, false},
		{"SyncIterable", "", hello, true},
		{"MixedAsyncIterable", "", dialogue, false},
		{"MixedReadableStream", "", []SpeechTextPart{
			{Text: "Hi. "}, {Text: "Hello. ", Voice: "bob", ProviderOptions: map[string]interface{}{"mock": map[string]interface{}{"newTurn": true}}},
		}, false},
		// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should accept a readonly array of text parts directly
		{"ReadonlyArray", "", []SpeechTextPart{{Text: "Did you hear? ", Voice: "alice"}, {Text: "No, what?", Voice: "bob"}}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var got []provider.SpeechStreamTextPart
			model := &mockStreamingSpeechModel{doStream: func(ctx context.Context, options *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
				for {
					part, err := options.Text.Next(ctx)
					if err == io.EOF {
						return codexStreamSpeechResponse(codexStreamSpeechBasic()...), nil
					}
					if err != nil {
						return nil, err
					}
					got = append(got, *part)
				}
			}}
			opts := StreamSpeechOptions{Model: model, Text: tc.text}
			switch {
			case tc.stringsOnly:
				ch := make(chan string, len(tc.parts))
				for _, part := range tc.parts {
					ch <- part.Text
				}
				close(ch)
				opts.TextStream = NewChannelStringSpeechTextStream(ch, nil)
			case tc.text == "":
				ch := make(chan SpeechTextPart, len(tc.parts))
				for _, part := range tc.parts {
					ch <- part
				}
				close(ch)
				opts.TextStream = NewChannelSpeechTextStream(ch, nil)
			}
			if _, err := codexRunSpeechStream(t, opts).Usage(); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.parts) {
				t.Fatalf("text parts = %#v, want %#v", got, tc.parts)
			}
		})
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should stream audio bytes through audioStream
func TestTSPortCodexMediaStreamSpeechAudio(t *testing.T) {
	r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hello world"}, codexStreamSpeechBasic()...)
	audio, err := codexReadSpeechAudio(t, r)
	if err != nil || !reflect.DeepEqual(audio, [][]byte{{1, 2}, {3, 4}}) {
		t.Fatalf("audio = %v, error = %v", audio, err)
	}
	want := 11.0
	if usage, err := r.Usage(); err != nil || !reflect.DeepEqual(usage, SpeechStreamUsage{InputCharacters: &want}) {
		t.Fatalf("usage = %#v, want 11 input characters, error = %v", usage, err)
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should expose audio, raw and error parts through fullStream
func TestTSPortCodexMediaStreamSpeechFull(t *testing.T) {
	rate := 24000
	format := provider.AudioFormat{Type: "audio/pcm", Rate: &rate}
	pm := map[string]interface{}{"mock": map[string]interface{}{"alignment": "x"}}
	raw := map[string]interface{}{"audio": "AQI="}
	r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hello", IncludeRawChunks: true, OnError: func(error) {}},
		provider.SpeechStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		provider.SpeechStreamPart{Type: "raw", RawValue: raw},
		provider.SpeechStreamPart{Type: "audio", ID: "a1", Audio: []byte{1, 2}, AudioFormat: format, ProviderMetadata: pm},
		provider.SpeechStreamPart{Type: "error", Err: "recoverable"},
		provider.SpeechStreamPart{Type: "finish", Usage: &SpeechStreamUsage{}})
	want := []SpeechStreamPart{
		{Type: "raw", RawValue: raw},
		{Type: "audio", ID: "a1", Audio: []byte{1, 2}, AudioFormat: format, ProviderMetadata: pm},
		{Type: "error", Err: "recoverable"},
	}
	if got := codexReadSpeechFull(t, r); !reflect.DeepEqual(got, want) {
		t.Fatalf("parts = %#v, want %#v", got, want)
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should drop empty audio chunks
func TestTSPortCodexMediaStreamSpeechDropsEmpty(t *testing.T) {
	r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"},
		provider.SpeechStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		audioPart(""), audioPart("\x09"), finishPart())
	audio, err := codexReadSpeechAudio(t, r)
	if err != nil || !reflect.DeepEqual(audio, [][]byte{{9}}) {
		t.Fatalf("audio = %v, want [[9]], error = %v", audio, err)
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should keep empty audio parts that carry provider metadata in fullStream only
func TestTSPortCodexMediaStreamSpeechMetadataMarker(t *testing.T) {
	pm := map[string]interface{}{"mock": map[string]interface{}{"isFinalAudioForTurn": true}}
	parts := []provider.SpeechStreamPart{
		{Type: "stream-start", Warnings: []types.Warning{}},
		audioPart("\x09"),
		{Type: "audio", Audio: []byte{}, AudioFormat: mpeg, ProviderMetadata: pm},
		finishPart(),
	}
	opts := StreamSpeechOptions{Text: "Hi"}
	want := []SpeechStreamPart{
		{Type: "audio", Audio: []byte{9}, AudioFormat: mpeg},
		{Type: "audio", Audio: []byte{}, AudioFormat: mpeg, ProviderMetadata: pm},
	}
	if got := codexReadSpeechFull(t, codexRunSpeechStream(t, opts, parts...)); !reflect.DeepEqual(got, want) {
		t.Fatalf("full stream = %#v, want %#v", got, want)
	}
	if got, err := codexReadSpeechAudio(t, codexRunSpeechStream(t, opts, parts...)); err != nil || !reflect.DeepEqual(got, [][]byte{{9}}) {
		t.Fatalf("audio = %#v, want [[9]], error = %v", got, err)
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should not count metadata-only audio parts as audio
func TestTSPortCodexMediaStreamSpeechMarkerOnly(t *testing.T) {
	r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"},
		provider.SpeechStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		provider.SpeechStreamPart{Type: "audio", AudioFormat: mpeg, ProviderMetadata: map[string]interface{}{"mock": map[string]interface{}{"marker": true}}},
		finishPart())
	if _, err := r.Usage(); !IsNoSpeechGeneratedError(err) {
		t.Fatalf("error = %T %v, want NoSpeechGeneratedError", err, err)
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should resolve result promises
func TestTSPortCodexMediaStreamSpeechResults(t *testing.T) {
	t.Setenv("AI_SDK_LOG_WARNINGS", "")
	logged := core23LogWarnings(t)
	warnings := []types.Warning{{Type: "other", Message: "warning"}}
	pm := map[string]interface{}{"mock": map[string]interface{}{"requestId": "r1"}}
	chars := 2.0
	date := codexSpeechDate.AddDate(0, 0, 1)
	r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"},
		provider.SpeechStreamPart{Type: "stream-start", Warnings: warnings},
		provider.SpeechStreamPart{Type: "response-metadata", ModelID: "resolved-model", Timestamp: date},
		audioPart("\x01"),
		provider.SpeechStreamPart{Type: "finish", Usage: &SpeechStreamUsage{InputCharacters: &chars}, ProviderMetadata: pm})
	if got, err := r.Warnings(); err != nil || !reflect.DeepEqual(got, warnings) {
		t.Fatalf("warnings = %#v, want %#v, error = %v", got, warnings, err)
	}
	if got, err := r.Usage(); err != nil || !reflect.DeepEqual(got, SpeechStreamUsage{InputCharacters: &chars}) {
		t.Fatalf("usage = %#v, want 2 input characters, error = %v", got, err)
	}
	if got, err := r.ProviderMetadata(); err != nil || !reflect.DeepEqual(got, pm) {
		t.Fatalf("provider metadata = %#v, want %#v, error = %v", got, pm, err)
	}
	wantResponses := []SpeechModelResponseMetadata{{Timestamp: date, ModelID: "resolved-model", Headers: map[string]string{"x-test": "value"}}}
	if got, err := r.Responses(); err != nil || !reflect.DeepEqual(got, wantResponses) {
		t.Fatalf("responses = %#v, want %#v, error = %v", got, wantResponses, err)
	}
	wantLogs := []LogWarningsOptions{{Warnings: warnings, Provider: "mock-provider", Model: "mock-model-id"}}
	if got := logged(); !reflect.DeepEqual(got, wantLogs) {
		t.Fatalf("logged warnings = %#v, want %#v", got, wantLogs)
	}
}

func TestTSPortCodexMediaStreamSpeechEmpty(t *testing.T) {
	start := provider.SpeechStreamPart{Type: "stream-start", Warnings: []types.Warning{}}
	// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should reject when the stream finishes without audio
	t.Run("Finish", func(t *testing.T) {
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"}, start, finishPart())
		if _, err := r.Usage(); !IsNoSpeechGeneratedError(err) {
			t.Fatalf("error = %T %v, want NoSpeechGeneratedError", err, err)
		}
	})
	// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should reject with no-speech when the stream ends without audio or a finish part
	t.Run("EOF", func(t *testing.T) {
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"}, start)
		if _, err := codexReadSpeechAudio(t, r); !IsNoSpeechGeneratedError(err) {
			t.Fatalf("error = %T %v, want NoSpeechGeneratedError", err, err)
		}
	})
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should skip error parts in audioStream and report them through onError
func TestTSPortCodexMediaStreamSpeechOnError(t *testing.T) {
	notified := make(chan error, 1)
	chars := 2.0
	r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi", OnError: func(err error) { notified <- err }},
		provider.SpeechStreamPart{Type: "stream-start", Warnings: []types.Warning{}},
		audioPart("\x01"), provider.SpeechStreamPart{Type: "error", Err: "recoverable"},
		audioPart("\x02"), provider.SpeechStreamPart{Type: "finish", Usage: &SpeechStreamUsage{InputCharacters: &chars}})
	if got, err := codexReadSpeechAudio(t, r); err != nil || !reflect.DeepEqual(got, [][]byte{{1}, {2}}) {
		t.Fatalf("audio = %#v, want [[1] [2]], error = %v", got, err)
	}
	if got, err := r.Usage(); err != nil || !reflect.DeepEqual(got, SpeechStreamUsage{InputCharacters: &chars}) {
		t.Fatalf("usage = %#v, want 2 input characters, error = %v", got, err)
	}
	select {
	case err := <-notified:
		if err.Error() != "recoverable" {
			t.Fatalf("onError = %v, want recoverable", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("onError was not called")
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should log error parts with console.error by default
func TestTSPortCodexMediaStreamSpeechDefaultLogging(t *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = writer
	t.Cleanup(func() {
		os.Stderr = old
		_ = reader.Close()
		_ = writer.Close()
	})
	if err := reader.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		t.Fatal(err)
	}
	synctest.Test(t, func(t *testing.T) {
		basic := codexStreamSpeechBasic()
		parts := append([]provider.SpeechStreamPart{basic[0], {Type: "error", Err: "recoverable"}}, basic[1:]...)
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"}, parts...)
		if _, err := r.Usage(); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
	})
	if got, err := bufio.NewReader(reader).ReadString('\n'); err != nil || got != "recoverable\n" {
		t.Fatalf("stderr = %q, want %q, error = %v", got, "recoverable\n", err)
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should keep streaming when onError %s
func TestTSPortCodexMediaStreamSpeechUncaughtCallback(t *testing.T) {
	basic := codexStreamSpeechBasic()
	parts := append([]provider.SpeechStreamPart{basic[0], {Type: "error", Err: "recoverable"}}, basic[1:]...)
	arrived := make(chan struct{})
	r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi", OnError: func(error) {
		defer close(arrived)
		panic(errors.New("handler failed"))
	}}, parts...)
	if got, err := codexReadSpeechAudio(t, r); err != nil || len(got) != 2 {
		t.Fatalf("audio = %#v, want two chunks, error = %v", got, err)
	}
	want := 11.0
	if got, err := r.Usage(); err != nil || !reflect.DeepEqual(got, SpeechStreamUsage{InputCharacters: &want}) {
		t.Fatalf("usage = %#v, want 11 input characters, error = %v", got, err)
	}
	select {
	case <-arrived:
	case <-time.After(5 * time.Second):
		t.Fatal("onError was not called")
	}
}

func TestTSPortCodexMediaStreamSpeechIncomplete(t *testing.T) {
	start := provider.SpeechStreamPart{Type: "stream-start", Warnings: []types.Warning{}}
	// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should surface the provider error when the stream ends after audio without finishing
	t.Run("ProviderError", func(t *testing.T) {
		upstream := errors.New("upstream failed")
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi", OnError: func(error) {}}, start,
			audioPart("\x01"), provider.SpeechStreamPart{Type: "error", Err: upstream})
		if _, err := codexReadSpeechAudio(t, r); err != upstream {
			t.Fatalf("error = %v, want original %v", err, upstream)
		}
	})
	// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should fail with a stream error, not no-speech, when audio was streamed but no finish arrived
	t.Run("UnexpectedEOF", func(t *testing.T) {
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"}, start, audioPart("\x01"))
		_, err := r.Usage()
		var streamError *providererrors.StreamProviderError
		if !errors.As(err, &streamError) || streamError.Message != "The speech stream ended before it finished." || IsNoSpeechGeneratedError(err) {
			t.Fatalf("error = %T %v, want StreamProviderError with missing-finish message", err, err)
		}
	})
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should keep a preceding error part as the cause of a no-audio failure
func TestTSPortCodexMediaStreamSpeechNoAudioCause(t *testing.T) {
	upstream := errors.New("voice not found")
	for _, finish := range []bool{false, true} {
		parts := []provider.SpeechStreamPart{
			{Type: "stream-start", Warnings: []types.Warning{}}, {Type: "error", Err: upstream},
		}
		if finish {
			parts = append(parts, finishPart())
		}
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi", OnError: func(error) {}}, parts...)
		_, err := r.Usage()
		var noAudio *NoSpeechGeneratedError
		if !errors.As(err, &noAudio) || noAudio.Cause != upstream {
			t.Fatalf("finish = %v, error = %T %#v, want NoSpeechGeneratedError with original cause", finish, err, err)
		}
	}
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should preserve the response body from doStream and response-metadata parts
func TestTSPortCodexMediaStreamSpeechResponseBody(t *testing.T) {
	for _, tc := range []struct{ name, bodyKey string }{{"DoStream", "setup"}, {"Part", "final"}} {
		t.Run(tc.name, func(t *testing.T) {
			body := map[string]interface{}{tc.bodyKey: true}
			model := &mockStreamingSpeechModel{doStream: func(context.Context, *provider.SpeechStreamOptions) (*provider.SpeechStreamResult, error) {
				parts := codexStreamSpeechBasic()
				switch tc.name {
				case "DoStream":
					res := codexStreamSpeechResponse(parts...)
					res.Response = &provider.SpeechStreamResponseMetadata{ModelID: "test-model-id", Body: body}
					return res, nil
				default:
					return codexStreamSpeechResponse(append([]provider.SpeechStreamPart{
						parts[0], {Type: "response-metadata", Body: body},
					}, parts[1:]...)...), nil
				}
			}}
			r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi", Model: model})
			if got, err := r.Responses(); err != nil || len(got) != 1 || !reflect.DeepEqual(got[0].Body, body) {
				t.Fatalf("responses = %#v, want body %#v, error = %v", got, body, err)
			}
		})
	}
}

func TestTSPortCodexMediaStreamSpeechOwnership(t *testing.T) {
	// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should allow only one stream owner
	t.Run("FullThenAudio", func(t *testing.T) {
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"}, codexStreamSpeechBasic()...)
		full, err := r.FullStream()
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = full.Close() }()
		if _, err := r.AudioStream(); err == nil || err.Error() != "Only one of audioStream or fullStream can be accessed, and only once." {
			t.Fatalf("error = %v, want stream ownership error", err)
		}
	})
	// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should not allow stream access after a result promise
	t.Run("UsageThenFull", func(t *testing.T) {
		r := codexRunSpeechStream(t, StreamSpeechOptions{Text: "Hi"}, codexStreamSpeechBasic()...)
		if _, err := r.Usage(); err != nil {
			t.Fatal(err)
		}
		if _, err := r.FullStream(); err == nil || err.Error() != "fullStream cannot be accessed after a result promise." {
			t.Fatalf("error = %v, want stream ownership error", err)
		}
	})
}

// TS: packages/ai/src/generate-speech/stream-speech.test.ts :: experimental_streamSpeech > should throw when the model does not support streaming
func TestTSPortCodexMediaStreamSpeechUnsupported(t *testing.T) {
	_, err := ExperimentalStreamSpeech(t.Context(), StreamSpeechOptions{Model: speechModelNoStream{}, Text: "Hi"})
	var unsupported *providererrors.UnsupportedFunctionalityError
	if !errors.As(err, &unsupported) {
		t.Fatalf("error = %T %v, want UnsupportedFunctionalityError", err, err)
	}
}
