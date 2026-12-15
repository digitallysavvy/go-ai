package middleware

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// core21Chunk builders (TS stream parts with the same ids and deltas).
func core21TS(id string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeTextStart, ID: id}
}
func core21TD(id, d string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeText, ID: id, Text: d}
}
func core21TE(id string) provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: id}
}
func core21Finish() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop, Usage: &types.Usage{}}
}
func core21RespMeta() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id"}}
}

// core21Drain runs chunks through the middleware on a wrapped model and
// returns every output chunk. A watchdog fails the test if the stream hangs.
func core21Drain(t *testing.T, mw *LanguageModelMiddleware, chunks []provider.StreamChunk) []*provider.StreamChunk {
	t.Helper()
	model := &testutil.MockLanguageModel{
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream(chunks), nil
		},
	}
	wrapped := WrapLanguageModel(model, []*LanguageModelMiddleware{mw}, nil, nil)
	stream, err := wrapped.DoStream(context.Background(), &provider.GenerateOptions{})
	if err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	type res struct {
		out []*provider.StreamChunk
		err error
	}
	done := make(chan res, 1)
	go func() {
		var out []*provider.StreamChunk
		for {
			c, err := stream.Next()
			if err == io.EOF {
				done <- res{out, nil}
				return
			}
			if err != nil {
				done <- res{out, err}
				return
			}
			out = append(out, c)
		}
	}()
	select {
	case r := <-done:
		if r.err != nil {
			t.Fatalf("stream error: %v", r.err)
		}
		_ = stream.Close()
		return r.out
	case <-time.After(20 * time.Second):
		t.Fatal("watchdog: stream did not finish")
		return nil
	}
}

func core21Text(out []*provider.StreamChunk) string {
	var sb strings.Builder
	for _, c := range out {
		if c.Type == provider.ChunkTypeText {
			sb.WriteString(c.Text)
		}
	}
	return sb.String()
}

func core21Count(out []*provider.StreamChunk, ty provider.ChunkType) int {
	n := 0
	for _, c := range out {
		if c.Type == ty {
			n++
		}
	}
	return n
}

func core21JSONTextRun(t *testing.T, mw *LanguageModelMiddleware, chunks []provider.StreamChunk, want string) {
	t.Helper()
	if got := core21Text(core21Drain(t, mw, chunks)); got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func core21Fenced(id string, deltas ...string) []provider.StreamChunk {
	c := []provider.StreamChunk{core21RespMeta(), core21TS(id)}
	for _, d := range deltas {
		c = append(c, core21TD(id, d))
	}
	return append(c, core21TE(id), core21Finish())
}

func core21GenResult(parts ...types.ContentPart) *types.GenerateResult {
	return &types.GenerateResult{Content: parts, FinishReason: types.FinishReasonStop}
}

func core21Gen(t *testing.T, mw *LanguageModelMiddleware, r *types.GenerateResult) *types.GenerateResult {
	t.Helper()
	return runGenerateMiddleware(t, mw, r)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapGenerate > should apply $name to structured output text without losing other text
func TestTSPortCore21ExtractJSONStructuredOutputText(t *testing.T) {
	// Both TS table rows (markdown fences, custom transform). Go has no Output.json parse at this
	// layer: the TS assertion result.output = {value:'final'} is checked as StructuredOutputText.
	cases := []struct {
		name string
		text string
		opts *ExtractJSONOptions
	}{
		{"markdown fences", "```json\n{\"value\":\"final\"}\n```", nil},
		{"a custom transform", `PREFIX{"value":"final"}SUFFIX`, &ExtractJSONOptions{Transform: func(s string) string {
			return strings.Replace(strings.Replace(s, "PREFIX", "", 1), "SUFFIX", "", 1)
		}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			text := c.text
			res := core21GenResult(types.TextContent{Text: `{"value":"draft"}`}, types.TextContent{Text: text})
			res.StructuredOutputText = &text
			out := core21Gen(t, ExtractJSONMiddleware(c.opts), res)
			if out.StructuredOutputText == nil || *out.StructuredOutputText != `{"value":"final"}` {
				t.Fatalf("StructuredOutputText = %v", out.StructuredOutputText)
			}
			if out.Text != `{"value":"draft"}{"value":"final"}` {
				t.Fatalf("text = %q", out.Text)
			}
			want := []types.ContentPart{types.TextContent{Text: `{"value":"draft"}`}, types.TextContent{Text: `{"value":"final"}`}}
			if !reflect.DeepEqual(out.Content, want) {
				t.Fatalf("content = %#v", out.Content)
			}
		})
	}
}

func core21GenText(t *testing.T, mw *LanguageModelMiddleware, in, want string) {
	t.Helper()
	out := core21Gen(t, mw, core21GenResult(types.TextContent{Text: in}))
	if out.Text != want {
		t.Fatalf("text = %q, want %q", out.Text, want)
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapGenerate > should strip markdown json fence from text content
func TestTSPortCore21ExtractJSONGenerateStripJSONFence(t *testing.T) {
	core21GenText(t, ExtractJSONMiddleware(nil), "```json\n{\"value\": \"test\"}\n```", `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapGenerate > should strip markdown fence without json tag
func TestTSPortCore21ExtractJSONGenerateStripPlainFence(t *testing.T) {
	core21GenText(t, ExtractJSONMiddleware(nil), "```\n{\"value\": \"test\"}\n```", `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapGenerate > should leave text without fences unchanged
func TestTSPortCore21ExtractJSONGenerateNoFence(t *testing.T) {
	core21GenText(t, ExtractJSONMiddleware(nil), `{"value": "test"}`, `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapGenerate > should use custom transform function when provided
func TestTSPortCore21ExtractJSONGenerateCustomTransform(t *testing.T) {
	mw := ExtractJSONMiddleware(&ExtractJSONOptions{Transform: func(s string) string {
		return strings.Replace(strings.Replace(s, "PREFIX", "", 1), "SUFFIX", "", 1)
	}})
	core21GenText(t, mw, `PREFIX{"value": "test"}SUFFIX`, `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapGenerate > should preserve non-text content parts
func TestTSPortCore21ExtractJSONGeneratePreserveNonText(t *testing.T) {
	// Middleware layer only: TS runs generateText, whose content has 3 parts (the unknown tool adds an
	// error part). The length-3 assertion is not made; the middleware result must keep the tool call at
	// index 1 with its id, and the text stripped.
	call := types.ToolCallContent{ToolCallID: "call-1", ToolName: "testTool", Input: `{"foo": "bar"}`}
	out := core21Gen(t, ExtractJSONMiddleware(nil), core21GenResult(types.TextContent{Text: "```json\n{\"value\": \"test\"}\n```"}, call))
	if out.Text != `{"value": "test"}` {
		t.Fatalf("text = %q", out.Text)
	}
	if len(out.Content) != 2 {
		t.Fatalf("content len = %d, want 2 (text + the preserved tool call)", len(out.Content))
	}
	got, ok := out.Content[1].(types.ToolCallContent)
	if !ok || got.ToolCallID != "call-1" || got.ToolName != "testTool" || got.Input != `{"foo": "bar"}` {
		t.Fatalf("content[1] = %#v", out.Content[1])
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should strip markdown json fence from streamed text
func TestTSPortCore21ExtractJSONStreamStripJSONFence(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", "```json\n", `{"value": "test"}`, "\n```"), `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should strip markdown fence without json tag from streamed text
func TestTSPortCore21ExtractJSONStreamStripPlainFence(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", "```\n", `{"value": "test"}`, "\n```"), `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should leave text without fences unchanged in stream
func TestTSPortCore21ExtractJSONStreamNoFence(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", `{"value": "test"}`), `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should preserve leading space in final streamed suffix without fences
func TestTSPortCore21ExtractJSONStreamPreserveLeadingSpace(t *testing.T) {
	chunks := []provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart},
		core21TS("t"), core21TD("t", "there"), core21TD("t", " altogether?"), core21TE("t"),
	}
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), chunks, "there altogether?")
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle fence split across multiple deltas
func TestTSPortCore21ExtractJSONStreamFenceSplit(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil),
		core21Fenced("1", "`", "``", "json\n", `{"value": "test"}`, "\n`", "``"), `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle content that starts with backtick but is not a fence
func TestTSPortCore21ExtractJSONStreamBacktickNotFence(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", "`code`"), "`code`")
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should pass through non-text chunks unchanged
func TestTSPortCore21ExtractJSONStreamNonTextPassThrough(t *testing.T) {
	chunks := []provider.StreamChunk{
		core21RespMeta(), core21TS("1"), core21TD("1", "```json\n"), core21TD("1", `{"value": "test"}`), core21TD("1", "\n```"), core21TE("1"),
		{Type: provider.ChunkTypeToolInputStart, ID: "tool-1", ToolCall: &types.ToolCall{ID: "tool-1", ToolName: "testTool"}},
		{Type: provider.ChunkTypeToolInputDelta, ID: "tool-1", Text: `{"arg": "value"}`},
		{Type: provider.ChunkTypeToolInputEnd, ID: "tool-1"},
		core21Finish(),
	}
	out := core21Drain(t, ExtractJSONMiddleware(nil), chunks)
	var start *provider.StreamChunk
	for _, c := range out {
		if c.Type == provider.ChunkTypeToolInputStart {
			start = c
		}
	}
	if start == nil || start.ID != "tool-1" || start.ToolCall == nil || start.ToolCall.ToolName != "testTool" {
		t.Fatalf("tool-input-start not passed through: %#v", start)
	}
	if core21Count(out, provider.ChunkTypeToolInputDelta) != 1 || core21Count(out, provider.ChunkTypeToolInputEnd) != 1 {
		t.Fatalf("tool input delta/end not passed through: %d/%d", core21Count(out, provider.ChunkTypeToolInputDelta), core21Count(out, provider.ChunkTypeToolInputEnd))
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle multiple text blocks with different IDs
func TestTSPortCore21ExtractJSONStreamMultipleBlocks(t *testing.T) {
	chunks := []provider.StreamChunk{
		core21RespMeta(),
		core21TS("1"), core21TD("1", "```json\n"), core21TD("1", `{"first": true}`), core21TD("1", "\n```"), core21TE("1"),
		core21TS("2"), core21TD("2", "```json\n"), core21TD("2", `{"second": true}`), core21TD("2", "\n```"), core21TE("2"),
		core21Finish(),
	}
	all := core21Text(core21Drain(t, ExtractJSONMiddleware(nil), chunks))
	if !strings.Contains(all, `{"first": true}`) || !strings.Contains(all, `{"second": true}`) || strings.Contains(all, "```") {
		t.Fatalf("text = %q", all)
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle text-delta without prior text-start
func TestTSPortCore21ExtractJSONStreamDeltaWithoutStart(t *testing.T) {
	chunks := []provider.StreamChunk{core21RespMeta(), core21TD("unknown", "some text"), core21Finish()}
	if n := core21Count(core21Drain(t, ExtractJSONMiddleware(nil), chunks), provider.ChunkTypeText); n < 1 {
		t.Fatalf("text deltas = %d, want >= 1", n)
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should emit text-start when stream ends while still in prefix phase
func TestTSPortCore21ExtractJSONStreamEndsInPrefixPhase(t *testing.T) {
	out := core21Drain(t, ExtractJSONMiddleware(nil), core21Fenced("1", "``"))
	if s, e := core21Count(out, provider.ChunkTypeTextStart), core21Count(out, provider.ChunkTypeTextEnd); s != 1 || e != 1 {
		t.Fatalf("text-start %d text-end %d, want 1 and 1", s, e)
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should apply custom transform to streamed content
func TestTSPortCore21ExtractJSONStreamCustomTransform(t *testing.T) {
	mw := ExtractJSONMiddleware(&ExtractJSONOptions{Transform: func(s string) string {
		return strings.Replace(strings.Replace(s, "PREFIX", "", 1), "SUFFIX", "", 1)
	}})
	core21JSONTextRun(t, mw, core21Fenced("1", "PREFIX", `{"value": "test"}`, "SUFFIX"), `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle large content exceeding suffix buffer
func TestTSPortCore21ExtractJSONStreamLargeContent(t *testing.T) {
	nums := make([]string, 10)
	for i := range nums {
		nums[i] = string(rune('0' + i))
	}
	// JSON.stringify of {data:'x'x100, nested:{values:[0..9]}}
	large := `{"data":"` + strings.Repeat("x", 100) + `","nested":{"values":[` + strings.Join(nums, ",") + `]}}`
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", "```json\n", large, "\n```"), large)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle content arriving character by character
func TestTSPortCore21ExtractJSONStreamCharByChar(t *testing.T) {
	var deltas []string
	for _, r := range "```json\n{\"value\": \"test\"}\n```" {
		deltas = append(deltas, string(r))
	}
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", deltas...), `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle fence with extra whitespace
func TestTSPortCore21ExtractJSONStreamFenceExtraWhitespace(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", "```json  \n", `{"value": "test"}`, "\n```  "), `{"value": "test"}`)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should strip a closing fence followed by long trailing whitespace
func TestTSPortCore21ExtractJSONStreamLongTrailingWhitespace(t *testing.T) {
	const j = `{"value": "test"}`
	fenced := "```json\n" + j + "\n```"
	for _, trailing := range []string{strings.Repeat(" ", 20), strings.Repeat("\n", 20)} {
		text := fenced + trailing
		var chars []string
		for _, r := range text {
			chars = append(chars, string(r))
		}
		layouts := [][]string{{text}, chars, {"```json\n" + j + "\n", "```", trailing}}
		for li, layout := range layouts {
			chunks := []provider.StreamChunk{core21RespMeta(), core21TS("1")}
			for _, d := range layout {
				chunks = append(chunks, core21TD("1", d))
			}
			chunks = append(chunks, core21TE("1"), core21Finish())
			if got := core21Text(core21Drain(t, ExtractJSONMiddleware(nil), chunks)); got != j {
				t.Fatalf("layout %d trailing %q: text = %q, want %q", li, trailing, got, j)
			}
		}
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should efficiently stream whitespace-heavy content followed by non-whitespace
func TestTSPortCore21ExtractJSONStreamWhitespaceHeavy(t *testing.T) {
	text := strings.Repeat(" ", 10000) + "x"
	chunks := []provider.StreamChunk{core21TS("1"), core21TD("1", text), core21TE("1"), core21Finish()}
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), chunks, text)
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should verify stream output matches expected structure
func TestTSPortCore21ExtractJSONStreamOutputStructure(t *testing.T) {
	// TS also finds a 'start' part, which streamText itself emits; the middleware output has no such part.
	out := core21Drain(t, ExtractJSONMiddleware(nil), core21Fenced("1", "```json\n", `{"value": "test"}`, "\n```"))
	for _, ty := range []provider.ChunkType{provider.ChunkTypeTextStart, provider.ChunkTypeTextEnd, provider.ChunkTypeFinish} {
		if core21Count(out, ty) == 0 {
			t.Fatalf("missing %s chunk", ty)
		}
	}
	if got := core21Text(out); got != `{"value": "test"}` {
		t.Fatalf("text = %q", got)
	}
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle empty content between fences
func TestTSPortCore21ExtractJSONStreamEmptyBetweenFences(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", "```json\n```"), "")
}

// TS: packages/ai/src/middleware/extract-json-middleware.test.ts :: extractJsonMiddleware > wrapStream > should handle content starting without backtick quickly switching to streaming
func TestTSPortCore21ExtractJSONStreamNoBacktickStreams(t *testing.T) {
	core21JSONTextRun(t, ExtractJSONMiddleware(nil), core21Fenced("1", "{", `"value": "test"`, "}"), `{"value": "test"}`)
}
