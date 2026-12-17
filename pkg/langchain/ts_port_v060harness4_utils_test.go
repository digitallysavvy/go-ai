package langchain

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// Ports of the utils.test.ts predicate, text, image-output and citation cases.
// TS calls the helper directly; Go keeps the helpers private and these tests
// call them (isAIMessageChunk, isToolMessage, messageText) or go through the
// function that uses them: imageOutputChunks for isImageGenerationOutput and
// extractImageOutputs, extractCitations for isCitationContentBlock. Messages
// are plain maps; the TS class instance cases are in the report.

// TS: packages/langchain/src/utils.test.ts :: isAIMessageChunk > should return true for plain objects with type: ai
func TestTSPortH4IsAIMessageChunkTypeAI(t *testing.T) {
	if !isAIMessageChunk(h3Map("type", "ai", "content", "Hello", "id", "msg-1")) {
		t.Fatal("a plain object with type ai is an AI message chunk")
	}
}

// TS: packages/langchain/src/utils.test.ts :: isAIMessageChunk > should return true for plain objects with type: AIMessageChunk (Python langchain-core RemoteGraph)
func TestTSPortH4IsAIMessageChunkPythonType(t *testing.T) {
	if !isAIMessageChunk(h3Map("type", "AIMessageChunk", "content", "Hello", "id", "msg-1")) {
		t.Fatal("a plain object with type AIMessageChunk is an AI message chunk")
	}
}

// TS: packages/langchain/src/utils.test.ts :: isAIMessageChunk > should return false for plain objects with other types
func TestTSPortH4IsAIMessageChunkOtherTypes(t *testing.T) {
	for _, typ := range []string{"tool", "human"} {
		if isAIMessageChunk(h3Map("type", typ, "content", "Hello")) {
			t.Fatalf("type %s is not an AI message chunk", typ)
		}
	}
}

// TS: packages/langchain/src/utils.test.ts :: isAIMessageChunk > should return false for null/undefined
func TestTSPortH4IsAIMessageChunkNil(t *testing.T) {
	if isAIMessageChunk(nil) {
		t.Fatal("nil is not an AI message chunk")
	}
}

// TS: packages/langchain/src/utils.test.ts :: isToolMessageType > should return true for plain objects with type: tool
func TestTSPortH4IsToolMessageTypeTool(t *testing.T) {
	if !isToolMessage(h3Map("type", "tool", "content", "Result", "tool_call_id", "call-1")) {
		t.Fatal("a plain object with type tool is a tool message")
	}
}

// TS: packages/langchain/src/utils.test.ts :: isToolMessageType > should return false for other types
func TestTSPortH4IsToolMessageTypeOtherTypes(t *testing.T) {
	for _, typ := range []string{"ai", "human"} {
		if isToolMessage(h3Map("type", typ, "content", "Hello")) {
			t.Fatalf("type %s is not a tool message", typ)
		}
	}
}

// TS: packages/langchain/src/utils.test.ts :: isToolMessageType > should return false for null/undefined
func TestTSPortH4IsToolMessageTypeNil(t *testing.T) {
	if isToolMessage(nil) {
		t.Fatal("nil is not a tool message")
	}
}

func h4Text0(t *testing.T, msg map[string]interface{}, want string) {
	t.Helper()
	if got := messageText(msg); got != want {
		t.Fatalf("messageText(%v) = %q, want %q", msg, got, want)
	}
}

// TS: packages/langchain/src/utils.test.ts :: getMessageText > should extract text from plain objects with content
func TestTSPortH4GetMessageTextPlainContent(t *testing.T) {
	h4Text0(t, h3Map("content", "Plain text"), "Plain text")
}

// TS: packages/langchain/src/utils.test.ts :: getMessageText > should extract text from content array with text blocks
func TestTSPortH4GetMessageTextTextBlocks(t *testing.T) {
	h4Text0(t, h3Map("content", []interface{}{h3Map("type", "text", "text", "Array")}), "Array")
}

// TS: packages/langchain/src/utils.test.ts :: getMessageText > should return empty string for non-text content blocks
func TestTSPortH4GetMessageTextNonTextBlocks(t *testing.T) {
	h4Text0(t, h3Map("content", []interface{}{h3Map("type", "image", "url", "http://example.com")}), "")
}

// TS: packages/langchain/src/utils.test.ts :: getMessageText > should return empty string for null
func TestTSPortH4GetMessageTextNil(t *testing.T) {
	h4Text0(t, nil, "")
}

// TS: packages/langchain/src/utils.test.ts :: getMessageText > should return empty string for objects without content
func TestTSPortH4GetMessageTextWithoutContent(t *testing.T) {
	h4Text0(t, h3Map("type", "ai"), "")
}

func h4ToolOutputs(outputs ...interface{}) map[string]interface{} {
	return h3Map("additional_kwargs", h3Map("tool_outputs", outputs))
}

var h4ImageOutput = h3Map("id", "img-1", "type", "image_generation_call", "status", "completed", "result", "base64data")

// TS: packages/langchain/src/utils.test.ts :: isImageGenerationOutput > should return true for valid image generation outputs
func TestTSPortH4IsImageGenerationOutputValid(t *testing.T) {
	got := imageOutputChunks(newEventState(), h4ToolOutputs(h4ImageOutput))
	want := []ai.UIMessageChunk{{"type": "file", "mediaType": "image/png", "url": "data:image/png;base64,base64data"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v, want %#v", got, want)
	}
}

// TS: packages/langchain/src/utils.test.ts :: isImageGenerationOutput > should return false for other types
func TestTSPortH4IsImageGenerationOutputOtherTypes(t *testing.T) {
	if got := imageOutputChunks(newEventState(), h4ToolOutputs(h3Map("type", "tool_call"), h3Map("type", "text"))); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: isImageGenerationOutput > should return false for null/undefined
func TestTSPortH4IsImageGenerationOutputNil(t *testing.T) {
	if got := imageOutputChunks(newEventState(), h4ToolOutputs(nil)); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: isImageGenerationOutput > should return false for non-objects
func TestTSPortH4IsImageGenerationOutputNonObjects(t *testing.T) {
	if got := imageOutputChunks(newEventState(), h4ToolOutputs("string", float64(123))); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractImageOutputs > should extract image generation outputs from additional_kwargs
func TestTSPortH4ExtractImageOutputs(t *testing.T) {
	state := newEventState()
	got := imageOutputChunks(state, h4ToolOutputs(h4ImageOutput, h3Map("id", "tool-1", "type", "tool_call", "status", "completed")))
	if len(got) != 1 || !state.emittedImages["img-1"] || state.emittedImages["tool-1"] {
		t.Fatalf("got %#v, emitted %v; want one image, img-1 only", got, state.emittedImages)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractImageOutputs > should return empty array for undefined additional_kwargs
func TestTSPortH4ExtractImageOutputsUndefinedKwargs(t *testing.T) {
	if got := imageOutputChunks(newEventState(), h3Map()); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractImageOutputs > should return empty array when tool_outputs is not an array
func TestTSPortH4ExtractImageOutputsNotArray(t *testing.T) {
	for _, source := range []map[string]interface{}{
		h3Map("additional_kwargs", h3Map("tool_outputs", "not-array")),
		h3Map("additional_kwargs", h3Map()),
	} {
		if got := imageOutputChunks(newEventState(), source); len(got) != 0 {
			t.Fatalf("source %v: got %#v, want none", source, got)
		}
	}
}

func h4Annotated(annotations ...interface{}) map[string]interface{} {
	return h3Map("content", []interface{}{h3Map("type", "text", "text", "x", "annotations", annotations)}, "id", "msg-1")
}

// TS: packages/langchain/src/utils.test.ts :: isCitationContentBlock > should return true for a citation block
func TestTSPortH4IsCitationContentBlockCitation(t *testing.T) {
	if got := extractCitations(h4Annotated(h3Map("type", "citation", "url", "x"))); !reflect.DeepEqual(got, []langChainCitation{{URL: "x"}}) {
		t.Fatalf("got %#v, want one citation with url x", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: isCitationContentBlock > should return false for non-citation blocks
func TestTSPortH4IsCitationContentBlockNonCitation(t *testing.T) {
	if got := extractCitations(h4Annotated(h3Map("type", "text", "text", "hi"), nil, "citation")); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractCitationsFromContentBlocks > should extract citation annotations from text content blocks
func TestTSPortH4ExtractCitationsFromTextBlocks(t *testing.T) {
	got := extractCitations(h4Annotated(h3Map("type", "citation", "url", "https://example.com/sky", "title", "Why the sky is blue",
		"citedText", "Rayleigh scattering", "startIndex", float64(0), "endIndex", float64(16))))
	want := []langChainCitation{{URL: "https://example.com/sky", Title: "Why the sky is blue", CitedText: "Rayleigh scattering", Start: float64(0), End: float64(16)}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractCitationsFromContentBlocks > should return an empty array when annotations are empty
func TestTSPortH4ExtractCitationsEmptyAnnotations(t *testing.T) {
	if got := extractCitations(h4Annotated()); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractCitationsFromContentBlocks > should return an empty array for plain string content
func TestTSPortH4ExtractCitationsPlainString(t *testing.T) {
	if got := extractCitations(h3Map("content", "just text", "id", "msg-1")); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractCitationsFromContentBlocks > should ignore non-citation annotations
func TestTSPortH4ExtractCitationsIgnoresOtherAnnotations(t *testing.T) {
	if got := extractCitations(h4Annotated(h3Map("type", "something-else", "value", float64(1)))); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: extractCitationsFromContentBlocks > should extract from serialized LangChain messages (kwargs)
func TestTSPortH4ExtractCitationsSerializedKwargs(t *testing.T) {
	serialized := h3Map("lc", float64(1), "type", "constructor", "id", []interface{}{"langchain_core", "messages", "AIMessageChunk"},
		"kwargs", h4Annotated(h3Map("type", "citation", "url", "https://example.com")))
	if got := extractCitations(serialized); !reflect.DeepEqual(got, []langChainCitation{{URL: "https://example.com"}}) {
		t.Fatalf("got %#v", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: emitSourceChunks > should emit a source-url chunk for citations with a url
func TestTSPortH4EmitSourceChunksURL(t *testing.T) {
	got := emitSourceChunks(newEventState(), "msg-1", []langChainCitation{{URL: "https://example.com/doc", Title: "Doc Title", CitedText: "excerpt", Start: 5, End: 12, Source: "web"}})
	want := []ai.UIMessageChunk{{
		"type": "source-url", "sourceId": "https://example.com/doc", "url": "https://example.com/doc", "title": "Doc Title",
		"providerMetadata": map[string]interface{}{"langchain": map[string]interface{}{"citedText": "excerpt", "startIndex": 5, "endIndex": 12, "source": "web"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// TS: packages/langchain/src/utils.test.ts :: emitSourceChunks > should emit a source-document chunk for url-less citations with a title
func TestTSPortH4EmitSourceChunksDocument(t *testing.T) {
	got := emitSourceChunks(newEventState(), "msg-1", []langChainCitation{{Title: "Local Doc", CitedText: "quoted text"}})
	want := []ai.UIMessageChunk{{
		"type": "source-document", "sourceId": "msg-1:Local Doc:quoted text::", "mediaType": "text/plain", "title": "Local Doc",
		"providerMetadata": map[string]interface{}{"langchain": map[string]interface{}{"citedText": "quoted text"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// TS: packages/langchain/src/utils.test.ts :: emitSourceChunks > should skip url-less citations that have no title or source
func TestTSPortH4EmitSourceChunksSkipsOrphan(t *testing.T) {
	if got := emitSourceChunks(newEventState(), "msg-1", []langChainCitation{{CitedText: "orphan excerpt"}}); len(got) != 0 {
		t.Fatalf("got %#v, want none", got)
	}
}

// TS: packages/langchain/src/utils.test.ts :: emitSourceChunks > should not collide url-less source ids across differing citation orders
func TestTSPortH4EmitSourceChunksNoCollisionAcrossOrders(t *testing.T) {
	state := newEventState()
	var titles []interface{}
	for _, batch := range [][]langChainCitation{{{Title: "A"}, {Title: "B"}}, {{Title: "B"}}} {
		for _, c := range emitSourceChunks(state, "msg-1", batch) {
			if c["type"] == "source-document" {
				titles = append(titles, c["title"])
			}
		}
	}
	if !reflect.DeepEqual(titles, []interface{}{"A", "B"}) {
		t.Fatalf("titles = %#v, want A then B", titles)
	}
}

// TS: packages/langchain/src/utils.test.ts :: emitSourceChunks > should omit providerMetadata when there are no extra fields
func TestTSPortH4EmitSourceChunksOmitsEmptyProviderMetadata(t *testing.T) {
	got := emitSourceChunks(newEventState(), "msg-1", []langChainCitation{{URL: "https://example.com"}})
	want := []ai.UIMessageChunk{{"type": "source-url", "sourceId": "https://example.com", "url": "https://example.com"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %#v\nwant %#v", got, want)
	}
}

// TS: packages/langchain/src/utils.test.ts :: emitSourceChunks > should dedupe by sourceId across calls
func TestTSPortH4EmitSourceChunksDedupesAcrossCalls(t *testing.T) {
	state := newEventState()
	citation := langChainCitation{URL: "https://example.com"}
	n := len(emitSourceChunks(state, "msg-1", []langChainCitation{citation})) + len(emitSourceChunks(state, "msg-1", []langChainCitation{citation}))
	if n != 1 {
		t.Fatalf("emitted %d source-url chunks, want 1", n)
	}
}
