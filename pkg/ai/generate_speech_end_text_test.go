package ai

import (
	"context"
	"reflect"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should emit telemetry start and end events without raw audio
func TestGenerateSpeechTelemetryStartAndEndEventsWithoutRawAudio(t *testing.T) {
	t.Parallel()
	const sampleText = "This is a sample text to convert to speech."
	capture := &telemetryCapture{}
	_, err := GenerateSpeech(context.Background(), GenerateSpeechOptions{
		Model: &testutil.MockSpeechModel{DoGenerateFunc: func(context.Context, *provider.SpeechGenerateOptions) (*types.SpeechResult, error) {
			return &types.SpeechResult{
				Audio:            []byte{1, 2, 3, 4},
				Warnings:         []types.Warning{},
				Usage:            map[string]interface{}{"characters": len(sampleText)},
				ProviderMetadata: map[string]interface{}{"mock": map[string]interface{}{"traceId": "trace-1"}},
				Response: &types.ResponseMetadata{
					Timestamp: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
					ModelID:   "test-model",
					Headers:   map[string]string{"content-type": "audio/mp3"},
				},
			}, nil
		}},
		Text:  sampleText,
		Voice: "alloy",
		Telemetry: &TelemetrySettings{
			FunctionID:    "speak-text",
			RecordOutputs: telemetry.Bool(false),
			Integrations:  []telemetry.TelemetryIntegration{capture},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	capture.mu.Lock()
	defer capture.mu.Unlock()
	if len(capture.starts) != 1 || len(capture.finishes) != 1 {
		t.Fatalf("starts=%d finishes=%d", len(capture.starts), len(capture.finishes))
	}
	start, end := capture.starts[0], capture.finishes[0]
	if start.CallID == "" || start.OperationType != "ai.generateSpeech" || start.Text != sampleText || start.Voice != "alloy" ||
		start.Settings.FunctionID != "speak-text" || start.Settings.ShouldRecordOutputs() {
		t.Fatalf("start = %+v", start)
	}
	if end.CallID != start.CallID || end.OperationType != "ai.generateSpeech" || end.Text != sampleText {
		t.Fatalf("end call/operation/text = %q %q %q, want %q ai.generateSpeech %q", end.CallID, end.OperationType, end.Text, start.CallID, sampleText)
	}
	if end.AudioByteLength == nil || *end.AudioByteLength != 4 || end.AudioMediaType != "audio/mp3" || end.AudioFormat != "mp3" {
		t.Fatalf("end audio = %v %q %q", end.AudioByteLength, end.AudioMediaType, end.AudioFormat)
	}
	if !reflect.DeepEqual(end.ProviderUsage, map[string]interface{}{"characters": len(sampleText)}) {
		t.Fatalf("end usage = %v", end.ProviderUsage)
	}
	if end.ProviderMetadata != nil || end.Settings.FunctionID != "speak-text" || end.Settings.ShouldRecordOutputs() {
		t.Fatalf("end providerMetadata/settings = %v / %+v", end.ProviderMetadata, end.Settings)
	}
	// No raw audio (the Go end event has no audio data field) and no
	// response body.
	if end.Response == nil || end.Response.ModelID != "test-model" || end.Response.Body != nil {
		t.Fatalf("end response = %#v", end.Response)
	}
}
