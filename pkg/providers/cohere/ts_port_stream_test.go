package cohere

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type tsCohereRoundTrip func(*http.Request) (*http.Response, error)

func (f tsCohereRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// TS: packages/cohere/src/cohere-chat-language-model.test.ts :: doStream > tool call > rejects prototype keys in streamed tool call arguments
func TestTSPortCohereRejectsPrototypeKeysInStreamedToolCallArguments(t *testing.T) {
	// The wire replay skips this case ("Go JSON has no prototype keys to
	// reject"); that is stale: the Go stream parses tool arguments with
	// securejson, which rejects a forbidden prototype key.
	lines := []string{
		`{"type":"tool-call-start","index":0,"delta":{"message":{"tool_calls":{"id":"test-tool-call","type":"function","function":{"name":"test-tool","arguments":""}}}}}`,
		`{"type":"tool-call-delta","index":0,"delta":{"message":{"tool_calls":{"function":{"arguments":"{\"__proto__\":{\"polluted\":true}}"}}}}}`,
		`{"type":"tool-call-end","index":0}`,
	}
	var body strings.Builder
	for _, l := range lines {
		body.WriteString("event: " + strings.Split(strings.TrimPrefix(l, `{"type":"`), `"`)[0] + "\ndata: " + l + "\n\n")
	}
	client := &http.Client{Transport: tsCohereRoundTrip(func(r *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(body.String())), Request: r}, nil
	})}
	model := NewLanguageModel(New(Config{APIKey: "test-api-key", HTTPClient: client}), "command-r-plus")
	stream, err := model.DoStream(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}},
		Tools: []types.Tool{{Name: "test-tool", Parameters: map[string]interface{}{
			"type": "object", "properties": map[string]interface{}{}, "additionalProperties": true,
		}}},
	})
	if err != nil {
		t.Fatalf("DoStream() error = %v", err)
	}
	defer stream.Close() //nolint:errcheck
	var streamErr error
	for {
		chunk, err := stream.Next()
		if err != nil {
			streamErr = err
			break
		}
		if chunk.Type == provider.ChunkTypeToolCall {
			t.Fatalf("a tool call was emitted: %+v", chunk.ToolCall)
		}
	}
	if streamErr == io.EOF || streamErr == nil || !strings.Contains(streamErr.Error(), "Object contains forbidden prototype property") {
		t.Fatalf("stream error = %v, want one containing %q", streamErr, "Object contains forbidden prototype property")
	}
}
