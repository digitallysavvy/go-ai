package ai

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

var tsPortV060CoreSigMD = json.RawMessage(`{"testProvider":{"signature":"sig-1"}}`)

const tsPortV060CoreSigJSON = `{"testProvider":{"signature":"sig-1"}}`

// tsPortV060CoreWantChunk checks one ToUIMessageChunk result against the TS
// expected object (JSON text; "" means the TS result is undefined).
func tsPortV060CoreWantUIChunk(t *testing.T, label string, part provider.StreamChunk, opts UIMessageStreamResultOptions, want string) {
	t.Helper()
	got, ok := ToUIMessageChunk(part, opts)
	if want == "" {
		if ok || got != nil {
			t.Fatalf("%s: got %v, want no chunk", label, got)
		}
		return
	}
	if !ok {
		t.Fatalf("%s: no chunk", label)
	}
	var w interface{}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatalf("%s: bad want: %v", label, err)
	}
	var g interface{}
	b, _ := json.Marshal(got)
	_ = json.Unmarshal(b, &g)
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("%s:\n got  %s\n want %s", label, b, want)
	}
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > maps text parts and preserves provider metadata
func TestTSPortV060CoreToUIChunkTextParts(t *testing.T) {
	o := UIMessageStreamResultOptions{}
	tsPortV060CoreWantUIChunk(t, "text-start", provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: "text-1", ProviderMetadata: tsPortV060CoreSigMD}, o,
		`{"type":"text-start","id":"text-1","providerMetadata":`+tsPortV060CoreSigJSON+`}`)
	tsPortV060CoreWantUIChunk(t, "text-delta", provider.StreamChunk{Type: provider.ChunkTypeText, ID: "text-1", Text: "hello", ProviderMetadata: tsPortV060CoreSigMD}, o,
		`{"type":"text-delta","id":"text-1","delta":"hello","providerMetadata":`+tsPortV060CoreSigJSON+`}`)
	tsPortV060CoreWantUIChunk(t, "text-end", provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "text-1", ProviderMetadata: tsPortV060CoreSigMD}, o,
		`{"type":"text-end","id":"text-1","providerMetadata":`+tsPortV060CoreSigJSON+`}`)
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > maps reasoning parts by default and suppresses them when disabled
func TestTSPortV060CoreToUIChunkReasoningParts(t *testing.T) {
	off := false
	parts := []struct {
		part provider.StreamChunk
		want string
	}{
		{provider.StreamChunk{Type: provider.ChunkTypeReasoningStart, ID: "reasoning-1", ProviderMetadata: tsPortV060CoreSigMD},
			`{"type":"reasoning-start","id":"reasoning-1","providerMetadata":` + tsPortV060CoreSigJSON + `}`},
		{provider.StreamChunk{Type: provider.ChunkTypeReasoning, ID: "reasoning-1", Reasoning: "thinking", ProviderMetadata: tsPortV060CoreSigMD},
			`{"type":"reasoning-delta","id":"reasoning-1","delta":"thinking","providerMetadata":` + tsPortV060CoreSigJSON + `}`},
		{provider.StreamChunk{Type: provider.ChunkTypeReasoningEnd, ID: "reasoning-1", ProviderMetadata: tsPortV060CoreSigMD},
			`{"type":"reasoning-end","id":"reasoning-1","providerMetadata":` + tsPortV060CoreSigJSON + `}`},
	}
	for i, p := range parts {
		tsPortV060CoreWantUIChunk(t, "default "+string(p.part.Type), p.part, UIMessageStreamResultOptions{}, p.want)
		tsPortV060CoreWantUIChunk(t, "sendReasoning false "+string(p.part.Type), p.part, UIMessageStreamResultOptions{SendReasoning: &off}, "")
		_ = i
	}
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > maps files and suppresses reasoning files when reasoning is disabled
func TestTSPortV060CoreToUIChunkFilesAndReasoningFiles(t *testing.T) {
	off := false
	file := &types.GeneratedFileContent{MediaType: "text/plain", FileData: types.FileData{Type: "data", Data: []byte("Hello")}}
	tsPortV060CoreWantUIChunk(t, "file", provider.StreamChunk{Type: provider.ChunkTypeFile, GeneratedFileContent: file, ProviderMetadata: tsPortV060CoreSigMD},
		UIMessageStreamResultOptions{},
		`{"type":"file","mediaType":"text/plain","url":"data:text/plain;base64,SGVsbG8=","providerMetadata":`+tsPortV060CoreSigJSON+`}`)
	reasoningFile := provider.StreamChunk{Type: provider.ChunkTypeReasoningFile, ReasoningFileContent: &types.ReasoningFileContent{MediaType: "text/plain", Data: []byte("Hello")}, ProviderMetadata: tsPortV060CoreSigMD}
	tsPortV060CoreWantUIChunk(t, "reasoning-file", reasoningFile, UIMessageStreamResultOptions{},
		`{"type":"reasoning-file","mediaType":"text/plain","url":"data:text/plain;base64,SGVsbG8=","providerMetadata":`+tsPortV060CoreSigJSON+`}`)
	tsPortV060CoreWantUIChunk(t, "reasoning-file sendReasoning false", reasoningFile, UIMessageStreamResultOptions{SendReasoning: &off}, "")
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > skips sources by default and sends them when enabled
func TestTSPortV060CoreToUIChunkSources(t *testing.T) {
	on := true
	url := provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "url", ID: "source-1", URL: "https://example.com", Title: "Example", ProviderMetadata: tsPortV060CoreSigMD}}
	doc := provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: &types.SourceContent{SourceType: "document", ID: "source-2", MediaType: "application/pdf", Title: "Document", Filename: "document.pdf", ProviderMetadata: tsPortV060CoreSigMD}}
	tsPortV060CoreWantUIChunk(t, "url default", url, UIMessageStreamResultOptions{}, "")
	tsPortV060CoreWantUIChunk(t, "document default", doc, UIMessageStreamResultOptions{}, "")
	tsPortV060CoreWantUIChunk(t, "url sendSources", url, UIMessageStreamResultOptions{SendSources: &on},
		`{"type":"source-url","sourceId":"source-1","url":"https://example.com","title":"Example","providerMetadata":`+tsPortV060CoreSigJSON+`}`)
	tsPortV060CoreWantUIChunk(t, "document sendSources", doc, UIMessageStreamResultOptions{SendSources: &on},
		`{"type":"source-document","sourceId":"source-2","mediaType":"application/pdf","title":"Document","filename":"document.pdf","providerMetadata":`+tsPortV060CoreSigJSON+`}`)
}

var tsPortV060CoreToolMetadata = map[string]interface{}{"clientName": "test-client"}

const tsPortV060CoreToolMetadataJSON = `{"clientName":"test-client"}`

var tsPortV060CoreSigMap = map[string]interface{}{"testProvider": map[string]interface{}{"signature": "sig-1"}}

func tsPortV060CoreTools() []types.Tool {
	return []types.Tool{{Name: "staticTool"}, {Name: "dynamicTool", Type: types.ToolTypeDynamic}}
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > maps tool input streaming parts
func TestTSPortV060CoreToUIChunkToolInputStreaming(t *testing.T) {
	o := UIMessageStreamResultOptions{Tools: tsPortV060CoreTools()}
	tsPortV060CoreWantUIChunk(t, "dynamic tool", provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{
		ID: "call-1", ToolName: "dynamicTool", InputEncoding: "text", ProviderExecuted: true, ProviderMetadata: tsPortV060CoreSigMap, ToolMetadata: tsPortV060CoreToolMetadata, Title: "Dynamic Tool"}}, o,
		`{"type":"tool-input-start","toolCallId":"call-1","toolName":"dynamicTool","inputEncoding":"text","providerExecuted":true,"providerMetadata":`+tsPortV060CoreSigJSON+`,"toolMetadata":`+tsPortV060CoreToolMetadataJSON+`,"dynamic":true,"title":"Dynamic Tool"}`)
	tsPortV060CoreWantUIChunk(t, "provider tool", provider.StreamChunk{Type: provider.ChunkTypeToolInputStart, ToolCall: &types.ToolCall{
		ID: "call-2", ToolName: "providerTool", Dynamic: true}}, o,
		`{"type":"tool-input-start","toolCallId":"call-2","toolName":"providerTool","dynamic":true}`)
	tsPortV060CoreWantUIChunk(t, "delta", provider.StreamChunk{Type: provider.ChunkTypeToolInputDelta, ID: "call-1", Text: `{"value"`}, UIMessageStreamResultOptions{},
		`{"type":"tool-input-delta","toolCallId":"call-1","inputTextDelta":"{\"value\""}`)
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > maps valid and invalid tool call parts
func TestTSPortV060CoreToUIChunkValidAndInvalidToolCalls(t *testing.T) {
	tsPortV060CoreWantUIChunk(t, "static tool call", provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{
		ID: "call-1", ToolName: "staticTool", Arguments: map[string]interface{}{"value": "input"}, ProviderExecuted: true, ProviderMetadata: tsPortV060CoreSigMap, ToolMetadata: tsPortV060CoreToolMetadata, Title: "Static Tool"}},
		UIMessageStreamResultOptions{Tools: tsPortV060CoreTools()},
		`{"type":"tool-input-available","toolCallId":"call-1","toolName":"staticTool","input":{"value":"input"},"providerExecuted":true,"providerMetadata":`+tsPortV060CoreSigJSON+`,"toolMetadata":`+tsPortV060CoreToolMetadataJSON+`,"title":"Static Tool"}`)
	tsPortV060CoreWantUIChunk(t, "runtime dynamic tool call", provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{
		ID: "call-2", ToolName: "runtimeTool", Arguments: map[string]interface{}{"value": "input"}, Dynamic: true}},
		UIMessageStreamResultOptions{},
		`{"type":"tool-input-available","toolCallId":"call-2","toolName":"runtimeTool","input":{"value":"input"},"dynamic":true}`)
	tsPortV060CoreWantUIChunk(t, "invalid tool call", provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{
		ID: "call-3", ToolName: "runtimeTool", RawArguments: "{broken", Dynamic: true, Invalid: true, Error: errors.New("invalid input"),
		ProviderExecuted: true, ProviderMetadata: tsPortV060CoreSigMap, ToolMetadata: tsPortV060CoreToolMetadata, Title: "Invalid Tool"}},
		UIMessageStreamResultOptions{OnError: func(err error) string { return "handled: " + err.Error() }},
		`{"type":"tool-input-error","toolCallId":"call-3","toolName":"runtimeTool","input":"{broken","providerExecuted":true,"providerMetadata":`+tsPortV060CoreSigJSON+`,"toolMetadata":`+tsPortV060CoreToolMetadataJSON+`,"dynamic":true,"errorText":"handled: invalid input","title":"Invalid Tool"}`)
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > maps error parts through onError
func TestTSPortV060CoreToUIChunkErrorPartThroughOnError(t *testing.T) {
	boom := errors.New("boom")
	var seen []error
	tsPortV060CoreWantUIChunk(t, "error", provider.StreamChunk{Type: provider.ChunkTypeError, Err: boom},
		UIMessageStreamResultOptions{OnError: func(err error) string { seen = append(seen, err); return "handled error" }},
		`{"type":"error","errorText":"handled error"}`)
	if len(seen) != 1 || seen[0] != boom {
		t.Fatalf("onError calls = %v, want one call with the error", seen)
	}
}

// TS: packages/ai/src/ui-message-stream/to-ui-message-chunk.test.ts :: toUIMessageChunk > masks error parts by default
func TestTSPortV060CoreToUIChunkErrorPartMaskedByDefault(t *testing.T) {
	tsPortV060CoreWantUIChunk(t, "error", provider.StreamChunk{Type: provider.ChunkTypeError, Err: errors.New("boom")},
		UIMessageStreamResultOptions{}, `{"type":"error","errorText":"An error occurred."}`)
}
