package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// tsPortCore2UIModel is TS createTestModel(): response metadata, "Hello",
// ", ", "world!" in text block 1 and a stop finish.
func tsPortCore2HelloUI() []provider.StreamChunk {
	return append([]provider.StreamChunk{{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id"}}}, r71streamHelloWorld...)
}

func tsPortCore2UIFinish() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: r72streamTestUsage}
}

func tsPortCore2MD(sig string) json.RawMessage {
	return json.RawMessage(`{"testProvider":{"signature":"` + sig + `"}}`)
}

// TestTSPortCore2_ToUIMessageStream ports the inline-snapshot cases of
// streamText > result.toUIMessageStream: the model stream, the options and the
// full expected chunk list come from the TS case.
func TestTSPortCore2_ToUIMessageStream(t *testing.T) {
	f := false
	tr := true
	helloFinish := `{"type":"start"},{"type":"start-step"},{"id":"1","type":"text-start"},{"delta":"Hello","id":"1","type":"text-delta"},{"delta":", ","id":"1","type":"text-delta"},{"delta":"world!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}`
	oneText := func(delta string) []provider.StreamChunk {
		return []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart}, {Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: delta}, {Type: provider.ChunkTypeTextEnd, ID: "1"}, tsPortCore2UIFinish()}
	}
	var metaN int
	cases := []struct {
		name   string
		chunks []provider.StreamChunk
		opts   UIMessageStreamResultOptions
		filter string // keep only chunks of this type when set
		want   string
		tools  []types.Tool
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send tool call, tool call stream start, tool call deltas, and tool result stream parts
		{name: "tool input stream and result", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeToolInputStart, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1"}},
			{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{ "value":`},
			{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: ` "value" }`},
			{Type: provider.ChunkTypeToolInputEnd, ID: "call-1", ToolCall: &types.ToolCall{ID: "call-1"}},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", RawArguments: `{ "value": "value" }`}},
			tsPortCore2UIFinish(),
		}, tools: []types.Tool{{Name: "tool1", Parameters: r71streamValueSchema, Execute: func(_ context.Context, a map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			return a["value"].(string) + "-result", nil
		}}}, want: `[{"type":"start"},{"type":"start-step"},{"toolCallId":"call-1","toolName":"tool1","type":"tool-input-start"},
			{"inputTextDelta":"{ \"value\":","toolCallId":"call-1","type":"tool-input-delta"},{"inputTextDelta":" \"value\" }","toolCallId":"call-1","type":"tool-input-delta"},
			{"input":{"value":"value"},"toolCallId":"call-1","toolName":"tool1","type":"tool-input-available"},
			{"output":"value-result","toolCallId":"call-1","type":"tool-output-available"},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should include tool metadata in ui message stream chunks
		{name: "tool metadata", filter: "tool-input-available", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "test-tool", RawArguments: `{ "value": "value" }`}},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls, RawFinishReason: "tool-calls", Usage: r72streamTestUsage},
		}, tools: []types.Tool{{Name: "test-tool", Type: types.ToolTypeDynamic, Metadata: map[string]interface{}{"clientName": "MyMCPClient"}, Parameters: r71streamValueSchema,
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "result", nil
			}}},
			want: `[{"dynamic":true,"input":{"value":"value"},"toolCallId":"call-1","toolMetadata":{"clientName":"MyMCPClient"},"toolName":"test-tool","type":"tool-input-available"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should create a ui message stream
		{name: "create", chunks: tsPortCore2HelloUI(), want: `[` + helloFinish + `]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should create a ui message stream with provider metadata
		{name: "provider metadata", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeStreamStart},
			{Type: provider.ChunkTypeReasoningStart, ID: "r1", ProviderMetadata: tsPortCore2MD("r1")},
			{Type: provider.ChunkTypeReasoning, ID: "r1", Text: "Hello", ProviderMetadata: tsPortCore2MD("r2")},
			{Type: provider.ChunkTypeReasoning, ID: "r1", Text: ", ", ProviderMetadata: tsPortCore2MD("r3")},
			{Type: provider.ChunkTypeReasoningEnd, ID: "r1", ProviderMetadata: tsPortCore2MD("r4")},
			{Type: provider.ChunkTypeTextStart, ID: "1", ProviderMetadata: tsPortCore2MD("1")},
			{Type: provider.ChunkTypeText, ID: "1", Text: "Hello", ProviderMetadata: tsPortCore2MD("2")},
			{Type: provider.ChunkTypeText, ID: "1", Text: ", ", ProviderMetadata: tsPortCore2MD("3")},
			{Type: provider.ChunkTypeText, ID: "1", Text: "world!", ProviderMetadata: tsPortCore2MD("4")},
			{Type: provider.ChunkTypeTextEnd, ID: "1", ProviderMetadata: tsPortCore2MD("5")},
			tsPortCore2UIFinish(),
		}, want: `[{"type":"start"},{"type":"start-step"},
			{"id":"r1","providerMetadata":{"testProvider":{"signature":"r1"}},"type":"reasoning-start"},
			{"delta":"Hello","id":"r1","providerMetadata":{"testProvider":{"signature":"r2"}},"type":"reasoning-delta"},
			{"delta":", ","id":"r1","providerMetadata":{"testProvider":{"signature":"r3"}},"type":"reasoning-delta"},
			{"id":"r1","providerMetadata":{"testProvider":{"signature":"r4"}},"type":"reasoning-end"},
			{"id":"1","providerMetadata":{"testProvider":{"signature":"1"}},"type":"text-start"},
			{"delta":"Hello","id":"1","providerMetadata":{"testProvider":{"signature":"2"}},"type":"text-delta"},
			{"delta":", ","id":"1","providerMetadata":{"testProvider":{"signature":"3"}},"type":"text-delta"},
			{"delta":"world!","id":"1","providerMetadata":{"testProvider":{"signature":"4"}},"type":"text-delta"},
			{"id":"1","providerMetadata":{"testProvider":{"signature":"5"}},"type":"text-end"},
			{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send message metadata as defined in the metadata function
		{name: "message metadata", chunks: tsPortCore2HelloUI(), opts: UIMessageStreamResultOptions{MessageMetadata: func(map[string]interface{}) map[string]interface{} {
			if metaN < 8 { // TS mockValues repeats its last value once exhausted
				metaN++
			}
			return map[string]interface{}{fmt.Sprintf("key%d", metaN): fmt.Sprintf("value%d", metaN)}
		}}, want: `[{"messageMetadata":{"key1":"value1"},"type":"start"},{"type":"start-step"},
			{"messageMetadata":{"key2":"value2"},"type":"message-metadata"},{"id":"1","type":"text-start"},
			{"messageMetadata":{"key3":"value3"},"type":"message-metadata"},{"delta":"Hello","id":"1","type":"text-delta"},
			{"messageMetadata":{"key4":"value4"},"type":"message-metadata"},{"delta":", ","id":"1","type":"text-delta"},
			{"messageMetadata":{"key5":"value5"},"type":"message-metadata"},{"delta":"world!","id":"1","type":"text-delta"},
			{"messageMetadata":{"key6":"value6"},"type":"message-metadata"},{"id":"1","type":"text-end"},
			{"messageMetadata":{"key7":"value7"},"type":"message-metadata"},
			{"messageMetadata":{"key8":"value8"},"type":"message-metadata"},{"type":"finish-step"},
			{"finishReason":"stop","messageMetadata":{"key8":"value8"},"type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should mask error messages by default
		{name: "mask errors", chunks: []provider.StreamChunk{{Type: provider.ChunkTypeError, Err: errors.New("error"), Text: "error"}},
			want: `[{"type":"start"},{"type":"start-step"},{"errorText":"An error occurred.","type":"error"},{"type":"finish-step"},{"finishReason":"error","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should support custom error messages
		{name: "custom errors", chunks: []provider.StreamChunk{{Type: provider.ChunkTypeError, Err: errors.New("error"), Text: "error"}},
			opts: UIMessageStreamResultOptions{OnError: func(err error) string { return "custom error message: " + err.Error() }},
			want: `[{"type":"start"},{"type":"start-step"},{"errorText":"custom error message: error","type":"error"},{"type":"finish-step"},{"finishReason":"error","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should omit message finish event when sendFinish is false
		{name: "sendFinish false", chunks: oneText("Hello, World!"), opts: UIMessageStreamResultOptions{SendFinish: &f},
			want: `[{"type":"start"},{"type":"start-step"},{"id":"1","type":"text-start"},{"delta":"Hello, World!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},{"type":"finish-step"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should omit message start event when sendStart is false
		{name: "sendStart false", chunks: oneText("Hello, World!"), opts: UIMessageStreamResultOptions{SendStart: &f},
			want: `[{"type":"start-step"},{"id":"1","type":"text-start"},{"delta":"Hello, World!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should omit reasoning content when sendReasoning is false
		{name: "sendReasoning false", chunks: r74streamReasoningSteps(), opts: UIMessageStreamResultOptions{SendReasoning: &f},
			want: `[{"type":"start"},{"type":"start-step"},{"id":"1","type":"text-start"},{"delta":"Hi","id":"1","type":"text-delta"},{"delta":" there!","id":"1","type":"text-delta"},
				{"id":"1","providerMetadata":{"testProvider":{"signature":"0987654321"}},"type":"text-end"},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send reasoning content when sendReasoning is true
		{name: "sendReasoning true", chunks: r74streamReasoningSteps(), opts: UIMessageStreamResultOptions{SendReasoning: &tr},
			want: `[{"type":"start"},{"type":"start-step"},
				{"id":"1","type":"reasoning-start"},{"delta":"I will open the conversation","id":"1","type":"reasoning-delta"},{"delta":" with witty banter.","id":"1","type":"reasoning-delta"},
				{"delta":"","id":"1","providerMetadata":{"testProvider":{"signature":"1234567890"}},"type":"reasoning-delta"},{"id":"1","type":"reasoning-end"},
				{"id":"2","providerMetadata":{"testProvider":{"redactedData":"redacted-reasoning-data"}},"type":"reasoning-start"},{"id":"2","type":"reasoning-end"},
				{"id":"3","type":"reasoning-start"},{"delta":" Once the user has relaxed,","id":"3","type":"reasoning-delta"},{"delta":" I will pry for valuable information.","id":"3","type":"reasoning-delta"},
				{"id":"3","providerMetadata":{"testProvider":{"signature":"1234567890"}},"type":"reasoning-end"},
				{"id":"4","providerMetadata":{"testProvider":{"signature":"1234567890"}},"type":"reasoning-start"},{"delta":" I need to think about","id":"4","type":"reasoning-delta"},{"delta":" this problem carefully.","id":"4","type":"reasoning-delta"},
				{"id":"5","providerMetadata":{"testProvider":{"signature":"1234567890"}},"type":"reasoning-start"},{"delta":" The best solution","id":"5","type":"reasoning-delta"},{"delta":" requires careful","id":"5","type":"reasoning-delta"},{"delta":" consideration of all factors.","id":"5","type":"reasoning-delta"},
				{"id":"4","providerMetadata":{"testProvider":{"signature":"0987654321"}},"type":"reasoning-end"},{"id":"5","providerMetadata":{"testProvider":{"signature":"0987654321"}},"type":"reasoning-end"},
				{"id":"1","type":"text-start"},{"delta":"Hi","id":"1","type":"text-delta"},{"delta":" there!","id":"1","type":"text-delta"},
				{"id":"1","providerMetadata":{"testProvider":{"signature":"0987654321"}},"type":"text-end"},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send source content when sendSources is true
		{name: "sources", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "url", ID: "123", URL: "https://example.com", Title: "Example", ProviderMetadata: json.RawMessage(`{"provider":{"custom":"value"}}`)}},
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "url", ID: "456", URL: "https://example.com/2", Title: "Example 2", ProviderMetadata: json.RawMessage(`{"provider":{"custom":"value2"}}`)}},
			tsPortCore2UIFinish(),
		}, opts: UIMessageStreamResultOptions{SendSources: &tr},
			want: `[{"type":"start"},{"type":"start-step"},
				{"providerMetadata":{"provider":{"custom":"value"}},"sourceId":"123","title":"Example","type":"source-url","url":"https://example.com"},
				{"id":"1","type":"text-start"},{"delta":"Hello!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},
				{"providerMetadata":{"provider":{"custom":"value2"}},"sourceId":"456","title":"Example 2","type":"source-url","url":"https://example.com/2"},
				{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send document source content when sendSources is true
		{name: "document sources", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "document", ID: "doc-123", MediaType: "application/pdf", Title: "Document Example", Filename: "example.pdf", ProviderMetadata: json.RawMessage(`{"provider":{"custom":"doc-value"}}`)}},
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello from document!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "document", ID: "doc-456", MediaType: "text/plain", Title: "Text Document", ProviderMetadata: json.RawMessage(`{"provider":{"custom":"doc-value2"}}`)}},
			tsPortCore2UIFinish(),
		}, opts: UIMessageStreamResultOptions{SendSources: &tr},
			want: `[{"type":"start"},{"type":"start-step"},
				{"filename":"example.pdf","mediaType":"application/pdf","providerMetadata":{"provider":{"custom":"doc-value"}},"sourceId":"doc-123","title":"Document Example","type":"source-document"},
				{"id":"1","type":"text-start"},{"delta":"Hello from document!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},
				{"mediaType":"text/plain","providerMetadata":{"provider":{"custom":"doc-value2"}},"sourceId":"doc-456","title":"Text Document","type":"source-document"},
				{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send custom parts in toUIMessageStream
		{name: "custom parts", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeCustom, CustomContent: &types.CustomContent{Kind: "openai.compaction", ProviderMetadata: json.RawMessage(`{"openai":{"itemId":"cmp_123"}}`)}},
			tsPortCore2UIFinish(),
		}, want: `[{"type":"start"},{"type":"start-step"},{"id":"1","type":"text-start"},{"delta":"Hello!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},
			{"kind":"openai.compaction","providerMetadata":{"openai":{"itemId":"cmp_123"}},"type":"custom"},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send file content
		{name: "files", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "Hello World"}}},
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: "image/jpeg", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "QkFVRw=="}}},
			tsPortCore2UIFinish(),
		}, want: `[{"type":"start"},{"type":"start-step"},{"mediaType":"text/plain","type":"file","url":"data:text/plain;base64,Hello World"},
			{"id":"1","type":"text-start"},{"delta":"Hello!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},
			{"mediaType":"image/jpeg","type":"file","url":"data:image/jpeg;base64,QkFVRw=="},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should send file content with providerMetadata
		{name: "files with providerMetadata", filter: "file", chunks: []provider.StreamChunk{
			{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "Hello World"}, ProviderMetadata: tsPortCore2MD("sig-1")}},
			{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
			{Type: provider.ChunkTypeFile, GeneratedFileContent: &types.GeneratedFileContent{MediaType: "image/jpeg", FileData: types.FileData{Type: types.FileDataTypeData, DataString: "QkFVRw=="}}},
			tsPortCore2UIFinish(),
		}, want: `[{"mediaType":"text/plain","providerMetadata":{"testProvider":{"signature":"sig-1"}},"type":"file","url":"data:text/plain;base64,Hello World"},
			{"mediaType":"image/jpeg","type":"file","url":"data:image/jpeg;base64,QkFVRw=="}]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should not generate a new message id when onFinish is provided and generateMessageId is not provided
		{name: "onFinish without generateMessageId", chunks: tsPortCore2HelloUI(), opts: UIMessageStreamResultOptions{OnFinish: func(map[string]interface{}) {}}, want: `[` + helloFinish + `]`},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should generate a new message id when generateMessageId is provided
		{name: "generateMessageId", chunks: tsPortCore2HelloUI(), opts: UIMessageStreamResultOptions{GenerateMessageID: r73streamCounterIDs("message")},
			want: `[{"messageId":"message-0","type":"start"}` + helloFinish[len(`{"type":"start"}`):] + `]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, tc.chunks), Prompt: "prompt", Internal: r87cstreamDefaultInternal(), Tools: tc.tools, OnError: func(_ context.Context, _ error) {}})
			if err != nil {
				t.Fatal(err)
			}
			got := tsUIParts(t, r, tc.opts)
			if tc.filter != "" {
				var kept []map[string]interface{}
				for _, c := range got {
					if c["type"] == tc.filter {
						kept = append(kept, c)
					}
				}
				got = kept
			}
			var want []map[string]interface{}
			if err := json.Unmarshal([]byte(tc.want), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				g, _ := json.Marshal(got)
				w, _ := json.Marshal(want)
				t.Fatalf("ui chunks\n got %s\nwant %s", g, w)
			}
		})
	}
}

// tsPortCore2TextPart returns the first text part of a UI response message.
func tsPortCore2TextPart(t *testing.T, e map[string]interface{}) map[string]interface{} {
	t.Helper()
	msg, _ := e["responseMessage"].(UIMessageChunk)
	if msg == nil {
		t.Fatalf("no responseMessage in %v", e)
	}
	if msg["role"] != "assistant" {
		t.Fatalf("role = %v", msg["role"])
	}
	parts, _ := msg["parts"].([]interface{})
	for _, p := range parts {
		if m, ok := p.(UIMessageChunk); ok && m["type"] == "text" {
			return m
		}
	}
	t.Fatalf("no text part in %v", parts)
	return nil
}

// TestTSPortCore2_UIStreamConsumerStops ports the TS cases where the consumer
// stops reading the UI stream (reader.cancel(), leaving a for-await loop).
// Go analog: cancelling the context the UI stream was started with. TS
// "stream was cancelled, not aborted": isAborted false.
func TestTSPortCore2_UIStreamConsumerStops(t *testing.T) {
	partial := func(id string, deltas ...string) []provider.StreamChunk {
		out := []provider.StreamChunk{
			{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: id, ModelID: "test-model"}},
			{Type: provider.ChunkTypeTextStart, ID: "1"},
		}
		for _, d := range deltas {
			out = append(out, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: d})
		}
		return out
	}
	for _, tc := range []struct {
		name      string
		stopAfter int
		chunks    []provider.StreamChunk
		wantText  string
		id        string
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should call onFinish when reader.cancel() is called
		{"reader cancel", 4, partial("msg-2", "Streaming", " content", " that", " will", " be", " cancelled"), "Streaming", ""},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should call onFinish when async iteration stops mid-stream
		{"async iteration stops", 5, append(partial("msg-4", "First", " chunk", " of", " text", " that", " will", " be", " interrupted"),
			provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "1"}), "First chunk", "msg-async-iter"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, tc.chunks), Prompt: "Generate content", OnError: func(context.Context, error) {}})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var mu sync.Mutex
			var finishes []map[string]interface{}
			opts := UIMessageStreamResultOptions{OnFinish: func(e map[string]interface{}) { mu.Lock(); finishes = append(finishes, e); mu.Unlock() }}
			if tc.id != "" {
				opts.GenerateMessageID = func() string { return tc.id }
			}
			ch, errs := r.ToUIMessageStream(ctx, opts)
			n := 0
			for range ch {
				n++
				if n == tc.stopAfter {
					cancel()
					break
				}
			}
			for range ch {
			}
			for range errs {
			}
			mu.Lock()
			defer mu.Unlock()
			if len(finishes) != 1 {
				t.Fatalf("onFinish calls = %d, want 1", len(finishes))
			}
			e := finishes[0]
			text := tsPortCore2TextPart(t, e)
			if got, _ := text["text"].(string); !strings.Contains(got, tc.wantText) {
				t.Fatalf("text part text = %q, want it to contain %q", got, tc.wantText)
			}
			if text["state"] != "streaming" {
				t.Fatalf("text part state = %v, want streaming", text["state"])
			}
			if e["isAborted"] != false {
				t.Fatalf("isAborted = %v, want false", e["isAborted"])
			}
			if tc.id != "" {
				if msg, _ := e["responseMessage"].(UIMessageChunk); msg["id"] != tc.id {
					t.Fatalf("responseMessage.id = %v, want %s", msg["id"], tc.id)
				}
			}
		})
	}
}

// TestTSPortCore2_UIStreamStopDoesNotFinishCall ports the two TS cases where
// the consumer stops reading the UI stream and streamText's own onFinish must
// not run. Go analog of reader.cancel() / breaking out of the for-await loop:
// cancelling the context the UI stream was started with.
func TestTSPortCore2_UIStreamStopDoesNotFinishCall(t *testing.T) {
	for _, tc := range []struct {
		name   string
		readN  int
		cancel string
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should NOT call onFinish when for-await loop breaks early
		{"for-await break after 3", 3, "break"},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > should NOT call onFinish when reader.cancel() is called
		{"reader cancel after 4", 4, "cancel"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var finishes atomic.Int32
			// The model has produced everything except its finish chunk and holds
			// it back until the call is cancelled (its context ends): StreamText
			// produces on its own goroutine without backpressure from the UI
			// reader, so with a model that could finish at once the reader's
			// cancel would race with the end of the call (TS is pull based and
			// has no such race). The finish chunk is never delivered, so the end
			// of the call, where onFinish runs, can only come after the cancel.
			model := &testutil.MockLanguageModel{ProviderName: "mock-provider", ModelName: "mock-model-id", DoStreamFunc: func(callCtx context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
				return &heldFinishStream{ctx: callCtx, chunks: []provider.StreamChunk{
					{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id"}},
					{Type: provider.ChunkTypeTextStart, ID: "1"},
					{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
					{Type: provider.ChunkTypeText, ID: "1", Text: " World"},
					{Type: provider.ChunkTypeText, ID: "1", Text: "!"},
				}}, nil
			}}
			r, err := StreamText(context.Background(), StreamTextOptions{
				Model:    model,
				Prompt:   "test-input",
				OnFinish: func(*StreamTextResult) { finishes.Add(1) },
				OnError:  func(context.Context, error) {},
			})
			if err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ch, errs := r.ToUIMessageStream(ctx)
			n := 0
			for range ch {
				n++
				if n == tc.readN {
					cancel()
					break
				}
			}
			for range ch {
			}
			for range errs {
			}
			if got := finishes.Load(); got != 0 {
				t.Fatalf("onFinish calls = %d, want 0", got)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toTextStreamResponse > should create a Response with a text stream
func TestTSPortCore2_ToTextStreamResponse(t *testing.T) {
	r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, []provider.StreamChunk{
		{Type: provider.ChunkTypeTextStart, ID: "1"},
		{Type: provider.ChunkTypeText, ID: "1", Text: "Hello"},
		{Type: provider.ChunkTypeText, ID: "1", Text: ", "},
		{Type: provider.ChunkTypeText, ID: "1", Text: "world!"},
		{Type: provider.ChunkTypeTextEnd, ID: "1"},
		r87cstreamFinish(types.FinishReasonStop, "stop"),
	}), Prompt: "test-input"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := r.ToTextStreamResponse(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 {
		t.Fatalf("status = %d", resp.StatusCode)
	}
	if len(resp.Header) != 1 || resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("headers = %v, want only content-type text/plain; charset=utf-8", resp.Header)
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	// Go has no chunk boundaries on an http.Response body: the concatenated
	// text is what the TS chunk array ['Hello', ', ', 'world!'] joins to.
	if string(body) != "Hello, world!" {
		t.Fatalf("body = %q, want %q", body, "Hello, world!")
	}
}

// heldFinishStream serves its chunks and then waits for the call to be
// cancelled (its context) instead of finishing. A cancel that never reaches the
// call ends the wait after a bound with an error, so that the test fails
// instead of hanging.
type heldFinishStream struct {
	ctx    context.Context
	chunks []provider.StreamChunk
	next   int
	err    error
}

func (s *heldFinishStream) Next() (*provider.StreamChunk, error) {
	if s.next < len(s.chunks) {
		c := s.chunks[s.next]
		s.next++
		return &c, nil
	}
	select {
	case <-s.ctx.Done():
		s.err = s.ctx.Err()
	case <-time.After(10 * time.Second):
		s.err = errors.New("the reader's cancel never reached the model call")
	}
	return nil, s.err
}
func (s *heldFinishStream) Err() error   { return s.err }
func (s *heldFinishStream) Close() error { return nil }
