package telemetry

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/sdk/trace"
	oteltrace "go.opentelemetry.io/otel/trace"
)

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry speech and transcription operations > honors speech input and output privacy controls
func TestTSPortCodexTelemetryLegacySpeechPrivacy(t *testing.T) {
	rec, tp := r82carryRecorder(t)
	integration := NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("test")})
	settings := &Settings{IsEnabled: Bool(true), RecordInputs: Bool(false), RecordOutputs: Bool(false)}
	const callID = "speech-call"
	retries, size := 2, int64(1234)
	ctx := integration.OnStart(t.Context(), TelemetryStartEvent{
		CallID: callID, OperationType: "ai.generateSpeech", ModelProvider: "openai.speech", ModelID: "gpt-4o-mini-tts",
		Text: "private text", Voice: "alloy", OutputFormat: "mp3", MaxRetries: &retries, Settings: settings,
	})
	for _, kv := range oteltrace.SpanFromContext(ctx).(trace.ReadWriteSpan).Attributes() {
		if kv.Key == "ai.request.text" {
			t.Error("start attributes include private request text")
		}
	}
	integration.OnEnd(ctx, TelemetryFinishEvent{
		CallID: callID, OperationType: "ai.generateSpeech", ModelProvider: "openai.speech", ModelID: "gpt-4o-mini-tts",
		Text: "private text", AudioByteLength: &size, AudioMediaType: "audio/mpeg", AudioFormat: "mp3",
		ProviderUsage: map[string]interface{}{"characters": 12}, Settings: settings,
		Response: &TelemetryAudioResponse{Timestamp: time.Unix(0, 0).UTC(), ModelID: "gpt-4o-mini-tts"},
	})
	span := r82carryEnded(rec, "ai.generateSpeech")
	if span == nil {
		t.Fatal("speech span did not end")
	}
	attrs := attribute.NewSet(span.Attributes()...)
	for _, key := range []attribute.Key{"ai.response.audio.size", "ai.response.audio.mediaType", "ai.response.audio.format"} {
		if _, ok := attrs.Value(key); ok {
			t.Errorf("%s should be absent", key)
		}
	}
	characters, _ := attrs.Value("ai.usage.characters")
	usage, _ := attrs.Value("ai.response.usage")
	if characters.AsInt64() != 12 || usage.AsString() != `{"characters":12}` {
		t.Errorf("characters = %v, usage = %v", characters, usage)
	}
}

// TS: packages/otel/src/legacy-open-telemetry.test.ts :: LegacyOpenTelemetry speech and transcription operations > records streaming transcription errors on the operation span
func TestTSPortCodexTelemetryLegacyTranscriptionError(t *testing.T) {
	rec, tp := r82carryRecorder(t)
	integration := NewLegacyOpenTelemetry(LegacyOpenTelemetryOptions{Tracer: tp.Tracer("test")})
	settings := &Settings{IsEnabled: Bool(true)}
	const callID = "stream-call"
	rate := 24000
	ctx := integration.OnStart(t.Context(), TelemetryStartEvent{
		CallID: callID, OperationType: "ai.streamTranscribe", ModelProvider: "openai.transcription", ModelID: "gpt-realtime-whisper",
		AudioMediaType: "audio/pcm", InputAudioFormat: &TelemetryAudioFormat{Type: "audio/pcm", Rate: &rate},
		ProviderOptions: map[string]interface{}{}, Settings: settings,
	})
	integration.OnError(ctx, TelemetryErrorEvent{CallID: callID, Error: errors.New("stream failed"), Settings: settings})
	span := r82carryEnded(rec, "ai.streamTranscribe")
	if span == nil {
		t.Fatal("stream transcription span did not end")
	}
	if !r82carryHasException(span, "stream failed") || span.Status() != (trace.Status{Code: codes.Error, Description: "stream failed"}) {
		t.Errorf("transcription error span has status %v and events %v", span.Status(), span.Events())
	}
}

// TS: packages/otel/src/open-telemetry.test.ts :: OpenTelemetry > onStepError > records error on step and chat spans and keeps the root span open for onEnd
func TestTSPortCodexTelemetryStepErrorKeepsRootOpen(t *testing.T) {
	rec, tp := r82carryRecorder(t)
	integration := NewOpenTelemetry(OpenTelemetryOptions{Tracer: tp.Tracer("test")})
	settings := &Settings{IsEnabled: Bool(true)}
	const callID = "step-error"
	ctx := integration.OnStart(t.Context(), TelemetryStartEvent{CallID: callID, OperationType: "ai.generateText", ModelProvider: "openai", ModelID: "gpt-4", Settings: settings})
	ctx = integration.OnStepStart(ctx, TelemetryStepStartEvent{CallID: callID, OperationType: "ai.generateText", ModelProvider: "openai", ModelID: "gpt-4", Settings: settings})
	ctx = integration.OnLanguageModelCallStart(ctx, LanguageModelCallStartEvent{CallID: callID, ModelProvider: "openai", ModelID: "gpt-4", Settings: settings})
	integration.OnStepError(ctx, TelemetryErrorEvent{CallID: callID, Settings: settings, Error: errors.New("step failed")})

	names := make([]string, 0, 3)
	for _, span := range rec.Started() {
		names = append(names, span.Name())
	}
	if want := []string{"invoke_agent gpt-4", "step 1", "chat gpt-4"}; !reflect.DeepEqual(names, want) {
		t.Errorf("started spans = %v, want %v", names, want)
	}
	for _, name := range []string{"step 1", "chat gpt-4"} {
		span := r82carryEnded(rec, name)
		if span == nil || span.Status() != (trace.Status{Code: codes.Error, Description: "step failed"}) {
			t.Errorf("%s should end with error status and the step error message", name)
		}
	}
	root := rec.Started()[0]
	if root.Status().Code != codes.Unset || r82carryEnded(rec, root.Name()) != nil {
		t.Fatal("step error should keep the root open with unset status")
	}
	integration.OnEnd(ctx, TelemetryFinishEvent{CallID: callID, OperationType: "ai.generateText", Settings: settings})
	ended := r82carryEnded(rec, root.Name())
	if ended == nil || ended.Status().Code != codes.Unset {
		t.Fatal("onEnd should end the root with unset status")
	}
}
