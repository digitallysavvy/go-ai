//go:build tsportred

package ai

import (
	"reflect"
	"testing"
)

// TS: packages/ai/src/transcribe/transcribe.test.ts :: transcribe > error handling > should emit a correlated start and error when inline audio conversion fails
func TestTSPortCodexMedia2TranscribeREDInlineAudioErrorType(t *testing.T) {
	rec := &r94streamTranscribeAllEvents{}
	_, err := Transcribe(t.Context(), TranscribeOptions{Model: codexBatchTranscriptModel(nil), AudioBase64: "not-valid-base64!", Telemetry: codexTranscriptTelemetry(rec)})
	if err == nil || len(rec.starts) != 1 || len(rec.errs) != 1 || len(rec.ends) != 0 {
		t.Fatalf("error = %v, starts=%d errors=%d ends=%d", err, len(rec.starts), len(rec.errs), len(rec.ends))
	}
	start, e := rec.starts[0], rec.errs[0]
	if start.OperationType != "ai.transcribe" || start.CallID == "" || start.CallID != e.CallID || start.AudioByteLength != nil || start.AudioMediaType != "" || e.Error != err {
		t.Fatalf("start = %#v, error event = %#v", start, e)
	}
	typ := reflect.TypeOf(err)
	if typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	if typ.Name() != "InvalidDataContentError" {
		t.Fatalf("error type = %s, want InvalidDataContentError", typ.Name())
	}
}
