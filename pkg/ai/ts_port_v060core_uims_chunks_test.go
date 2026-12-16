package ai

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// The TS parseJsonEventStream + uiMessageChunkSchema pair is ReadUIMessageStream
// in Go: an SSE body in, validated chunks out. Each case sends the TS chunk as
// one data event.
func tsPortV060CoreReadOneChunk(t *testing.T, chunk string) ([]UIMessageChunk, error) {
	t.Helper()
	return ReadUIMessageStream(strings.NewReader("data: " + chunk + "\n\n"))
}

func tsPortV060CoreWantChunk(t *testing.T, raw string) UIMessageChunk {
	t.Helper()
	var want UIMessageChunk
	if err := json.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	return want
}

// TS: packages/ai/src/ui-message-stream/ui-message-chunks.test.ts :: uiMessageChunkSchema > accepts interrupted finish chunks over SSE
func TestTSPortV060CoreChunkSchemaAcceptsInterruptedFinish(t *testing.T) {
	raw := `{"type":"finish","finishReason":"interrupted"}`
	got, err := tsPortV060CoreReadOneChunk(t, raw)
	if err != nil {
		t.Fatal(err)
	}
	if want := []UIMessageChunk{tsPortV060CoreWantChunk(t, raw)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/ui-message-stream/ui-message-chunks.test.ts :: uiMessageChunkSchema > accepts reset-step chunks
func TestTSPortV060CoreChunkSchemaAcceptsResetStep(t *testing.T) {
	got, err := tsPortV060CoreReadOneChunk(t, `{"type":"reset-step"}`)
	if err != nil {
		t.Fatal(err)
	}
	if want := []UIMessageChunk{{"type": "reset-step"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/ui-message-stream/ui-message-chunks.test.ts :: uiMessageChunkSchema > accepts known chunks with fields added by newer servers
func TestTSPortV060CoreChunkSchemaKeepsFieldsFromNewerServers(t *testing.T) {
	raw := `{"type":"tool-output-available","toolCallId":"call-123","output":{"ok":true},"optionalFieldFromNewerServer":{"addedIn":"future-ai-sdk-version"}}`
	got, err := tsPortV060CoreReadOneChunk(t, raw)
	if err != nil {
		t.Fatal(err)
	}
	if want := []UIMessageChunk{tsPortV060CoreWantChunk(t, raw)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("chunks = %v, want %v", got, want)
	}
}

// TS: packages/ai/src/ui-message-stream/ui-message-chunks.test.ts :: uiMessageChunkSchema > rejects chunk types unknown to the client
func TestTSPortV060CoreChunkSchemaRejectsUnknownChunkType(t *testing.T) {
	got, err := tsPortV060CoreReadOneChunk(t, `{"type":"future-control-chunk"}`)
	var verr *providererrors.ValidationError
	if !errors.As(err, &verr) || got != nil {
		t.Fatalf("chunks %v, err %v; want a ValidationError and no chunks", got, err)
	}
	// A chunk without a string type is not a known type either.
	for _, raw := range []string{`{}`, `{"type":5}`, `{"id":"x"}`} {
		if got, err := tsPortV060CoreReadOneChunk(t, raw); !errors.As(err, &verr) || got != nil {
			t.Fatalf("%s: chunks %v, err %v; want a ValidationError", raw, got, err)
		}
	}
	// The known types stay accepted, data-* included.
	for _, raw := range []string{`{"type":"data-weather","data":{"a":1}}`, `{"type":"start-step"}`, `{"type":"finish-step"}`} {
		if _, err := tsPortV060CoreReadOneChunk(t, raw); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
	}
}
