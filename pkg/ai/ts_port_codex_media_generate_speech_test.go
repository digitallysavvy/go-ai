package ai

import (
	"context"
	"encoding/base64"
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const codexSpeechSampleText = "This is a sample text to convert to speech."

func codexSpeechResponse(audio []byte, timestamp time.Time, headers map[string]string) *types.SpeechResult {
	return &types.SpeechResult{
		Audio: audio, Warnings: []types.Warning{}, ProviderMetadata: map[string]interface{}{},
		Response: &types.ResponseMetadata{Timestamp: timestamp, ModelID: "test-model-id", Headers: headers},
	}
}

func codexSpeechModel(response *types.SpeechResult) *testutil.MockSpeechModel {
	return &testutil.MockSpeechModel{
		ProviderName: "mock-provider", ModelName: "mock-model-id",
		DoGenerateFunc: func(context.Context, *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
			return response, nil
		},
	}
}

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should send args to doGenerate
func TestTSPortCodexMediaSpeechArgs(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var got *provider.SpeechGenerateOptions
	var gotDone <-chan struct{}
	model := codexSpeechModel(nil)
	model.DoGenerateFunc = func(callCtx context.Context, opts *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
		got, gotDone = opts, callCtx.Done()
		return codexSpeechResponse([]byte{1, 2, 3, 4}, time.Now(), map[string]string{}), nil
	}
	_, err := GenerateSpeech(ctx, GenerateSpeechOptions{
		Model: model, Text: codexSpeechSampleText, Voice: "test-voice",
		Headers: map[string]string{"custom-request-header": "request-header-value"},
	})
	want := &provider.SpeechGenerateOptions{
		Text: codexSpeechSampleText, Voice: "test-voice", ProviderOptions: map[string]interface{}{},
		Headers: map[string]string{"custom-request-header": "request-header-value", "user-agent": "ai/" + sdkversion.Version},
	}
	if err != nil || !reflect.DeepEqual(got, want) || gotDone != ctx.Done() {
		t.Fatalf("call options = %#v, want %#v, same cancellation = %v, error = %v", got, want, gotDone == ctx.Done(), err)
	}
}

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should return warnings
func TestTSPortCodexMediaSpeechWarnings(t *testing.T) {
	want := []types.Warning{{Type: "other", Message: "Setting is not supported"}}
	raw := codexSpeechResponse([]byte{1, 2, 3, 4}, time.Now(), map[string]string{})
	raw.Warnings = want
	raw.ProviderMetadata = map[string]interface{}{"test-provider": map[string]interface{}{"test-key": "test-value"}}
	result, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(result.Warnings, want) {
		t.Fatalf("warnings = %#v, want %#v", result.Warnings, want)
	}
}

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should call logWarnings with the correct warnings
func TestTSPortCodexMediaSpeechLogWarnings(t *testing.T) {
	t.Setenv("AI_SDK_LOG_WARNINGS", "")
	calls := core23LogWarnings(t)
	warnings := []types.Warning{
		{Type: "other", Message: "Setting is not supported"},
		{Type: "unsupported", Feature: "voice", Details: "Voice parameter not supported"},
	}
	raw := codexSpeechResponse([]byte{1, 2, 3, 4}, time.Now(), map[string]string{})
	raw.Warnings = warnings
	if _, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText}); err != nil {
		t.Fatal(err)
	}
	want := []LogWarningsOptions{{Warnings: warnings, Provider: "mock-provider", Model: "mock-model-id"}}
	if got := calls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("warning log calls = %#v, want %#v", got, want)
	}
}

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should return the audio data
func TestTSPortCodexMediaSpeechAudio(t *testing.T) {
	raw := codexSpeechResponse([]byte{1, 2, 3, 4}, time.Now(), map[string]string{})
	result, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText})
	want := &GenerateSpeechResult{
		Audio:    GeneratedAudioFile{Data: []byte{1, 2, 3, 4}, MediaType: "audio/mp3", Format: "mp3"},
		Warnings: []types.Warning{}, ProviderMetadata: map[string]interface{}{},
		Responses: []SpeechModelResponseMetadata{{Timestamp: raw.Response.Timestamp, ModelID: "test-model-id", Headers: map[string]string{}}},
	}
	if err != nil || !reflect.DeepEqual(result, want) {
		t.Fatalf("result = %#v, want %#v, error = %v", result, want, err)
	}
}

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should return ADTS AAC audio with AAC metadata
func TestTSPortCodexMediaSpeechAAC(t *testing.T) {
	aac := []byte{0xff, 0xf1, 0x50, 0x40}
	raw := codexSpeechResponse(aac, time.Now(), map[string]string{})
	result, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText, OutputFormat: "aac"})
	if err != nil {
		t.Fatal(err)
	}
	want := GeneratedAudioFile{Data: []byte{0xff, 0xf1, 0x50, 0x40}, MediaType: "audio/aac", Format: "aac"}
	if !reflect.DeepEqual(result.Audio, want) {
		t.Fatalf("audio = %#v, want %#v", result.Audio, want)
	}
}

func TestTSPortCodexMediaSpeechMediaType(t *testing.T) {
	date := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	pcm := []byte{1, 2, 3, 4}
	// Go's provider interface supplies audio bytes for both representations.
	pcmBase64, err := base64.StdEncoding.DecodeString("AQIDBA==")
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name, outputFormat, mediaType, format string
		audio                                 []byte
		headers                               map[string]string
	}{
		// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > audio metadata > should identify headerless PCM returned as $label from the requested format
		{"PCM/Uint8Array", "pcm", "audio/pcm", "pcm", pcm, nil},
		{"PCM/base64", "pcm", "audio/pcm", "pcm", pcmBase64, nil},
		// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > audio metadata > should identify headerless %s audio
		{"audio/l16", "audio/l16", "audio/l16", "", pcm, map[string]string{"content-type": "application/json"}},
		{"mulaw", "mulaw", "audio/mulaw", "", pcm, map[string]string{"content-type": "application/json"}},
		{"audio/mulaw", "audio/mulaw", "audio/mulaw", "", pcm, map[string]string{"content-type": "application/json"}},
		{"alaw", "alaw", "audio/alaw", "", pcm, map[string]string{"content-type": "application/json"}},
		{"audio/alaw", "audio/alaw", "audio/alaw", "", pcm, map[string]string{"content-type": "application/json"}},
		// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > audio metadata > should identify headerless audio from the response content type
		{"ContentType", "", "audio/pcm", "pcm", pcm, map[string]string{"Content-Type": "audio/pcm; rate=24000"}},
		// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > audio metadata > should prefer the detected format over response and request metadata
		{"DetectedFormat", "pcm", "audio/wav", "wav", []byte{0x52, 0x49, 0x46, 0x46, 0, 0, 0, 0, 0x57, 0x41, 0x56, 0x45}, map[string]string{"content-type": "audio/pcm"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			raw := codexSpeechResponse(tc.audio, date, tc.headers)
			raw.Response.ModelID = "test-model"
			result, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText, OutputFormat: tc.outputFormat})
			if err != nil {
				t.Fatal(err)
			}
			if result.Audio.MediaType != tc.mediaType || (tc.format != "" && result.Audio.Format != tc.format) {
				t.Fatalf("audio = %#v, want media type %q and format %q", result.Audio, tc.mediaType, tc.format)
			}
		})
	}
}

func TestTSPortCodexMediaSpeechEmpty(t *testing.T) {
	date := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		name    string
		headers map[string]string
	}{
		// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > error handling > should throw NoSpeechGeneratedError when no audio is returned
		{"NoAudio", map[string]string{}},
		// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > error handling > should include response headers in error when no audio generated
		{"ResponseHeaders", map[string]string{"custom-response-header": "response-header-value", "user-agent": "ai/0.0.0-test"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := codexSpeechResponse([]byte{}, date, tc.headers)
			result, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText})
			var noSpeech *NoSpeechGeneratedError
			want := []SpeechModelResponseMetadata{{Timestamp: date, ModelID: "test-model-id", Headers: tc.headers}}
			if result != nil || !errors.As(err, &noSpeech) || err.Error() != "No speech audio generated." || !reflect.DeepEqual(noSpeech.Responses, want) {
				t.Fatalf("result = %#v, error = %#v, want typed no-speech error with responses %#v", result, err, want)
			}
		})
	}
}

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should return response metadata
func TestTSPortCodexMediaSpeechResponseMetadata(t *testing.T) {
	date := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)
	raw := codexSpeechResponse([]byte{1, 2, 3, 4}, date, map[string]string{"x-test": "value"})
	raw.Response.ModelID = "test-model"
	result, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText})
	if err != nil {
		t.Fatal(err)
	}
	want := []SpeechModelResponseMetadata{{Timestamp: date, ModelID: "test-model", Headers: map[string]string{"x-test": "value"}}}
	if !reflect.DeepEqual(result.Responses, want) {
		t.Fatalf("responses = %#v, want %#v", result.Responses, want)
	}
}

// TS: packages/ai/src/generate-speech/generated-audio-file.test.ts :: DefaultGeneratedAudioFile > should throw an SDK error when the audio subtype is empty
func TestTSPortCodexMediaAudioEmptySubtype(t *testing.T) {
	raw := codexSpeechResponse([]byte{0}, time.Now(), map[string]string{"content-type": "audio/"})
	_, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{Model: codexSpeechModel(raw), Text: codexSpeechSampleText})
	var invalid *providererrors.InvalidResponseDataError
	if !providererrors.IsInvalidResponseDataError(err) || !errors.As(err, &invalid) || invalid.Data != "audio/" ||
		err.Error() != "Could not determine audio format from media type: audio/" {
		t.Fatalf("error = %T %#v, want InvalidResponseDataError for audio/", err, err)
	}
}

// TS: packages/ai/src/generate-speech/generated-audio-file.test.ts :: DefaultGeneratedAudioFile > should derive $format from "$mediaType"
func TestTSPortCodexMediaAudioDerivedFormat(t *testing.T) {
	for _, tc := range []struct{ mediaType, format string }{
		{"audio/mpeg", "mp3"}, {"audio/mp3", "mp3"}, {"audio/wav", "wav"}, {"audio/ogg", "ogg"},
		{"", "mp3"}, {"audio", "mp3"}, {"audio/mp3/extra", "mp3"},
	} {
		t.Run(tc.mediaType, func(t *testing.T) {
			data := []byte{0}
			format, err := generatedAudioFormat(tc.mediaType)
			if err != nil {
				t.Fatal(err)
			}
			audio := GeneratedAudioFile{Data: data, MediaType: tc.mediaType, Format: format}
			got := audio.Uint8Array()
			if audio.Format != tc.format || audio.MediaType != tc.mediaType || len(got) != len(data) || &got[0] != &data[0] {
				t.Fatalf("audio = %#v, want media type %q, format %q, same backing bytes", audio, tc.mediaType, tc.format)
			}
		})
	}
}

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should emit a telemetry error event when speech generation fails
func TestTSPortCodexMediaSpeechTelemetryError(t *testing.T) {
	failed := errors.New("speech failed")
	model := codexSpeechModel(nil)
	model.DoGenerateFunc = func(context.Context, *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
		return nil, failed
	}
	rec := &r94streamTranscribeAllEvents{}
	_, err := GenerateSpeech(t.Context(), GenerateSpeechOptions{
		Model: model, Text: codexSpeechSampleText, MaxRetries: new(int),
		Telemetry: &TelemetrySettings{Integrations: []telemetry.TelemetryIntegration{rec}},
	})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if err != failed || len(rec.starts) != 1 || len(rec.errs) != 1 || len(rec.ends) != 0 {
		t.Fatalf("error = %v, start events = %d, error events = %d, end events = %d", err, len(rec.starts), len(rec.errs), len(rec.ends))
	}
	start, failure := rec.starts[0], rec.errs[0]
	if start.CallID == "" || failure.CallID != start.CallID ||
		failure.Error != failed || failure.AIVersion != sdkversion.Version {
		t.Fatalf("telemetry error = %#v, want version and original error with matching call ID", failure)
	}
}
