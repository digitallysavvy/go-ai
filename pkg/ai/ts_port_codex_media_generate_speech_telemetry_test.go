package ai

import (
	"encoding/base64"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Second port of the TS case packages/ai/src/generate-speech/generate-speech.test.ts :: generateSpeech > should emit telemetry start and end events without raw audio
// (its directive is on TestGenerateSpeechTelemetryStartAndEndEventsWithoutRawAudio, core-14).
func TestTSPortCodexMediaSpeechTelemetry(t *testing.T) {
	const rawAudio = "AQIDBA=="
	data, err := base64.StdEncoding.DecodeString(rawAudio)
	if err != nil {
		t.Fatal(err)
	}
	raw := codexSpeechResponse(data, codexSpeechDate, map[string]string{"content-type": "audio/mp3"})
	raw.Response.ModelID = "test-model"
	raw.Response.Body = map[string]interface{}{"audioContent": rawAudio}
	raw.Usage = map[string]interface{}{"characters": len(codexSpeechSampleText)}
	raw.ProviderMetadata = map[string]interface{}{"mock": map[string]interface{}{"traceId": "trace-1"}}
	rec := &r94streamTranscribeAllEvents{}
	_, err = GenerateSpeech(t.Context(), GenerateSpeechOptions{
		Model: codexSpeechModel(raw), Text: codexSpeechSampleText, Voice: "alloy",
		Telemetry: &TelemetrySettings{FunctionID: "speak-text", RecordOutputs: new(bool), Integrations: []telemetry.TelemetryIntegration{rec}},
	})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if err != nil || len(rec.starts) != 1 || len(rec.ends) != 1 {
		t.Fatalf("start events = %d, end events = %d, error = %v", len(rec.starts), len(rec.ends), err)
	}
	start, end := rec.starts[0], rec.ends[0]
	wantOperation := "ai.generateSpeech"
	if start.CallID == "" || start.CallID != end.CallID || start.OperationType != wantOperation ||
		start.Text != codexSpeechSampleText || start.Voice != "alloy" || start.Settings.FunctionID != "speak-text" || start.Settings.ShouldRecordOutputs() {
		t.Fatalf("start = %#v, want input text, voice, operation, call ID and disabled outputs", start)
	}
	if end.OperationType != wantOperation || end.Text != codexSpeechSampleText ||
		end.AudioByteLength == nil || *end.AudioByteLength != 4 || end.AudioMediaType != "audio/mp3" ||
		end.AudioFormat != "mp3" || !reflect.DeepEqual(end.ProviderUsage, raw.Usage) || end.ProviderMetadata != nil ||
		end.Settings.FunctionID != "speak-text" || end.Settings.ShouldRecordOutputs() || len(end.Files) != 0 {
		t.Fatalf("end = %#v, want input text and audio metadata, no output bytes or provider metadata", end)
	}
	// TelemetryAudioResponse has no Body field, so a consumer cannot read the raw response body.
}
