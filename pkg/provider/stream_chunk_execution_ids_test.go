package provider

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

// v053TextDeltaJSON is a text delta as v0.5.3 encoded it (no execution ids).
const v053TextDeltaJSON = `{"Type":"text","ID":"0","Text":"Hello","Reasoning":"","Raw":null,"ToolCall":null,"ToolResult":null,"ToolApprovalRequest":null,"ToolApprovalResponse":null,"Usage":null,"FinishReason":"","RawFinishReason":"","StoppedBy":"","ContextManagement":null,"AbortReason":"","Warnings":null,"CustomContent":null,"ReasoningFileContent":null,"SourceContent":null,"GeneratedFileContent":null,"ProviderMetadata":{"p":{"k":1}},"Citations":null,"ResponseMetadata":null,"Err":null,"Request":null,"Response":null,"Performance":null,"SteeringMessage":null,"StepNumber":null}`

// A part without execution ids encodes byte-identically to v0.5.3, and a
// part v0.5.3 wrote decodes with empty ids and re-encodes unchanged.
func TestStreamChunkWithoutExecutionIDsEncodesAsBefore(t *testing.T) {
	chunk := StreamChunk{Type: ChunkTypeText, ID: "0", Text: "Hello", ProviderMetadata: json.RawMessage(`{"p":{"k":1}}`)}
	b, err := json.Marshal(chunk)
	if err != nil {
		t.Fatal(err)
	}
	if string(b) != v053TextDeltaJSON {
		t.Fatalf("encoding changed:\n got %s\nwant %s", b, v053TextDeltaJSON)
	}

	var decoded StreamChunk
	if err := json.Unmarshal([]byte(v053TextDeltaJSON), &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.AttemptID != "" || decoded.CommitAttemptID != "" || decoded.WriteID != "" {
		t.Fatalf("ids = %q %q %q, want empty", decoded.AttemptID, decoded.CommitAttemptID, decoded.WriteID)
	}
	if !reflect.DeepEqual(decoded, chunk) {
		t.Fatalf("decoded = %+v, want %+v", decoded, chunk)
	}
	again, err := json.Marshal(decoded)
	if err != nil {
		t.Fatal(err)
	}
	if string(again) != v053TextDeltaJSON {
		t.Fatalf("re-encoding changed:\n got %s\nwant %s", again, v053TextDeltaJSON)
	}
}

// The execution ids travel under the TS keys (attemptId, commitAttemptId,
// writeId) and round-trip.
func TestStreamChunkExecutionIDsRoundTrip(t *testing.T) {
	chunk := StreamChunk{Type: "commit-step", AttemptID: "att12345", CommitAttemptID: "att0", WriteID: "pfx-3"}
	b, err := json.Marshal(chunk)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"attemptId":"att12345"`, `"commitAttemptId":"att0"`, `"writeId":"pfx-3"`} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("encoding %s lacks %s", b, want)
		}
	}
	var decoded StreamChunk
	if err := json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	if decoded.Type != chunk.Type || decoded.AttemptID != chunk.AttemptID || decoded.CommitAttemptID != chunk.CommitAttemptID || decoded.WriteID != chunk.WriteID {
		t.Fatalf("decoded = %q %q %q %q, want %q %q %q %q", decoded.Type, decoded.AttemptID, decoded.CommitAttemptID, decoded.WriteID, chunk.Type, chunk.AttemptID, chunk.CommitAttemptID, chunk.WriteID)
	}
	// A TS-written part (camelCase keys) decodes too.
	var ts StreamChunk
	if err := json.Unmarshal([]byte(`{"type":"text-delta","id":"0","attemptId":"a","writeId":"w-0","commitAttemptId":"b"}`), &ts); err != nil {
		t.Fatal(err)
	}
	if ts.AttemptID != "a" || ts.WriteID != "w-0" || ts.CommitAttemptID != "b" {
		t.Fatalf("ids = %q %q %q", ts.AttemptID, ts.WriteID, ts.CommitAttemptID)
	}
}
