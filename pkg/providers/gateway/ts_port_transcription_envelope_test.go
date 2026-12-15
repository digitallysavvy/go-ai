package gateway

import (
	"reflect"
	"testing"
	"time"
)

// Ported from packages/provider-utils/src/transcription-stream-envelope.test.ts.
// Go idiom: parseTranscriptionStreamPart is the gateway-private
// parseGatewayTranscriptionStreamPart(text) (*part, ok); a TS `undefined` is
// ok == false. There is no Go serializeTranscriptionStreamPart (a recorded
// parity gap, see the report), so the TS round-trip inputs are given as the
// JSON text serialize would produce (one flat JSON object per part): the
// "serialize" half of a round-trip is not asserted. A TS Date is time.Time.

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: frame type constants > should use the transcription-stream namespace
func TestTSPortTranscriptionEnvelopeFrameTypeConstants(t *testing.T) {
	if transcriptionStreamStartFrameType != "transcription-stream.start" {
		t.Fatalf("start = %q", transcriptionStreamStartFrameType)
	}
	if transcriptionStreamAudioDoneFrameType != "transcription-stream.audio-done" {
		t.Fatalf("audio-done = %q", transcriptionStreamAudioDoneFrameType)
	}
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should round-trip a $type part
func TestTSPortTranscriptionEnvelopeRoundTripPart(t *testing.T) {
	// The TS parts, serialized by hand to the JSON frame the envelope writes.
	cases := []struct {
		typ   string
		frame string
		check func(t *testing.T, got map[string]any)
	}{
		{"stream-start", `{"type":"stream-start","warnings":[]}`, func(t *testing.T, g map[string]any) {
			if n, _ := g["warnings"].(int); n != 0 {
				t.Fatalf("warnings = %v, want none", g["warnings"])
			}
		}},
		{"transcript-delta", `{"type":"transcript-delta","id":"seg-1","delta":"Hel"}`, func(t *testing.T, g map[string]any) {
			if g["id"] != "seg-1" || g["delta"] != "Hel" {
				t.Fatalf("got %v", g)
			}
		}},
		{"transcript-partial", `{"type":"transcript-partial","id":"seg-1","text":"Hel"}`, func(t *testing.T, g map[string]any) {
			if g["id"] != "seg-1" || g["text"] != "Hel" {
				t.Fatalf("got %v", g)
			}
		}},
		{"transcript-final", `{"type":"transcript-final","id":"seg-1","text":"Hello"}`, func(t *testing.T, g map[string]any) {
			if g["id"] != "seg-1" || g["text"] != "Hello" {
				t.Fatalf("got %v", g)
			}
		}},
		{"raw", `{"type":"raw","rawValue":{"some":"chunk"}}`, func(t *testing.T, g map[string]any) {
			if !reflect.DeepEqual(g["rawValue"], map[string]any{"some": "chunk"}) {
				t.Fatalf("got %v", g)
			}
		}},
		{"error", `{"type":"error","error":"model overloaded"}`, func(t *testing.T, g map[string]any) {
			if g["error"] != "model overloaded" {
				t.Fatalf("got %v", g)
			}
		}},
		{"finish", `{"type":"finish","text":"Hello","segments":[{"text":"Hello","startSecond":0,"endSecond":1}],"language":"en","usage":{"inputTokens":3}}`, func(t *testing.T, g map[string]any) {
			if g["text"] != "Hello" || g["language"] != "en" || g["segments"] != "Hello@0-1" || !reflect.DeepEqual(g["usage"], map[string]any{"inputTokens": float64(3)}) {
				t.Fatalf("got %v", g)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.typ, func(t *testing.T) {
			part, ok := parseGatewayTranscriptionStreamPart(tc.frame)
			if !ok || part.Type != tc.typ {
				t.Fatalf("parse(%s) = %+v, %v", tc.frame, part, ok)
			}
			got := map[string]any{"id": part.ID, "delta": part.Delta, "text": part.Text, "rawValue": part.RawValue, "error": part.Err, "language": part.Language, "usage": part.Usage}
			if part.Type == "finish" {
				got["text"] = part.FinishText
				if len(part.Segments) == 1 {
					s := part.Segments[0]
					got["segments"] = s.Text + "@" + trimF(s.StartSecond) + "-" + trimF(s.EndSecond)
				}
			}
			if part.Type == "stream-start" {
				got["warnings"] = len(part.Warnings)
			}
			tc.check(t, got)
		})
	}
}

func trimF(f float64) string {
	if f == float64(int64(f)) {
		return string(rune('0' + int(f)))
	}
	return "?"
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should revive response-metadata timestamps to Date
func TestTSPortTranscriptionEnvelopeRevivesTimestamps(t *testing.T) {
	// serialize writes the Date as its ISO string.
	part, ok := parseGatewayTranscriptionStreamPart(`{"type":"response-metadata","timestamp":"2026-01-01T00:00:00.000Z","modelId":"openai/gpt-realtime-whisper"}`)
	if !ok || part.Type != "response-metadata" || part.ModelID != "openai/gpt-realtime-whisper" {
		t.Fatalf("part = %+v, %v", part, ok)
	}
	if want := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC); !part.Timestamp.Equal(want) {
		t.Fatalf("timestamp = %v, want %v", part.Timestamp, want)
	}
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should keep a missing response-metadata timestamp undefined
// Go idiom: undefined is the zero time.Time.
func TestTSPortTranscriptionEnvelopeKeepsMissingTimestampUndefined(t *testing.T) {
	part, ok := parseGatewayTranscriptionStreamPart(`{"type":"response-metadata","modelId":"model-1"}`)
	if !ok || part.Type != "response-metadata" || part.ModelID != "model-1" || !part.Timestamp.IsZero() {
		t.Fatalf("part = %+v, %v", part, ok)
	}
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should return undefined for malformed JSON
func TestTSPortTranscriptionEnvelopeRejectsMalformedJSON(t *testing.T) {
	if part, ok := parseGatewayTranscriptionStreamPart(`{not json`); ok || part != nil {
		t.Fatalf("got %+v, %v", part, ok)
	}
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should return undefined for prototype-pollution payloads
// Go has no prototype to pollute: the second TS assertion (`({}).polluted` is
// undefined) is not made; the payload is rejected as in TS.
func TestTSPortTranscriptionEnvelopeRejectsPrototypePollution(t *testing.T) {
	text := `{"type":"transcript-delta","id":"seg-1","delta":"Hel","__proto__":{"polluted":true}}`
	if part, ok := parseGatewayTranscriptionStreamPart(text); ok || part != nil {
		t.Fatalf("got %+v, %v", part, ok)
	}
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should return undefined for non-object JSON: %s
func TestTSPortTranscriptionEnvelopeRejectsNonObjectJSON(t *testing.T) {
	for _, text := range []string{`"a string"`, `[1, 2]`, `null`, `42`} {
		t.Run(text, func(t *testing.T) {
			if part, ok := parseGatewayTranscriptionStreamPart(text); ok || part != nil {
				t.Fatalf("got %+v, %v", part, ok)
			}
		})
	}
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should return undefined for unknown part types (forward compat)
func TestTSPortTranscriptionEnvelopeRejectsUnknownPartTypes(t *testing.T) {
	if part, ok := parseGatewayTranscriptionStreamPart(`{"type":"some-future-part"}`); ok || part != nil {
		t.Fatalf("got %+v, %v", part, ok)
	}
}

// TS: packages/provider-utils/src/transcription-stream-envelope.test.ts :: parseTranscriptionStreamPart > should return undefined for %s
// The 30 TS names and inputs, in the TS order; every input is the JSON.stringify
// of the TS object.
func TestTSPortTranscriptionEnvelopeRejectsMalformedShapes(t *testing.T) {
	cases := []struct{ name, frame string }{
		{"stream-start without warnings", `{"type":"stream-start"}`},
		{"stream-start with non-array warnings", `{"type":"stream-start","warnings":"none"}`},
		{"transcript-delta without delta", `{"type":"transcript-delta","id":"s1"}`},
		{"transcript-delta with non-string delta", `{"type":"transcript-delta","delta":42}`},
		{"transcript-partial without text", `{"type":"transcript-partial"}`},
		{"transcript-partial with non-string text", `{"type":"transcript-partial","text":42}`},
		{"transcript-final without text", `{"type":"transcript-final"}`},
		{"finish without text", `{"type":"finish","segments":[]}`},
		{"finish without segments", `{"type":"finish","text":"Hello"}`},
		{"finish with non-array segments", `{"type":"finish","text":"Hello","segments":{}}`},
		{"response-metadata with a non-string timestamp", `{"type":"response-metadata","timestamp":{}}`},
		{"response-metadata with an unparsable timestamp", `{"type":"response-metadata","timestamp":"not-a-date"}`},
		{"stream-start with null warning elements", `{"type":"stream-start","warnings":[null]}`},
		{"stream-start with non-object warning elements", `{"type":"stream-start","warnings":["unsupported"]}`},
		{"finish with null segment elements", `{"type":"finish","text":"Hello","segments":[null]}`},
		{"raw without rawValue", `{"type":"raw"}`},
		{"error without error", `{"type":"error"}`},
		{"stream-start with warning elements missing a type", `{"type":"stream-start","warnings":[{"message":"no type"}]}`},
		{"stream-start with non-string warning types", `{"type":"stream-start","warnings":[{"type":42}]}`},
		{"transcript-delta with a numeric id", `{"type":"transcript-delta","delta":"Hel","id":42}`},
		{"transcript-partial with a non-numeric startSecond", `{"type":"transcript-partial","text":"Hel","startSecond":"zero"}`},
		{"transcript-final with a numeric id", `{"type":"transcript-final","text":"Hello","id":7}`},
		{"transcript-final with a non-numeric endSecond", `{"type":"transcript-final","text":"Hello","endSecond":"one"}`},
		{"finish with incomplete segment elements", `{"type":"finish","text":"Hello","segments":[{}]}`},
		{"finish with mistyped segment timings", `{"type":"finish","text":"Hello","segments":[{"text":"Hello","startSecond":"zero","endSecond":1}]}`},
		{"finish with a non-string language", `{"type":"finish","text":"Hello","segments":[],"language":42}`},
		{"finish with a non-numeric durationInSeconds", `{"type":"finish","text":"Hello","segments":[],"durationInSeconds":"7"}`},
		{"response-metadata with a non-string modelId", `{"type":"response-metadata","modelId":42}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if part, ok := parseGatewayTranscriptionStreamPart(tc.frame); ok || part != nil {
				t.Fatalf("parse(%s) = %+v, %v; want rejected", tc.frame, part, ok)
			}
		})
	}
}
