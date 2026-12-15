package ai

import (
	"context"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r2Source(id, url, title, md string) provider.StreamChunk {
	s := &types.SourceContent{SourceType: "url", ID: id, URL: url, Title: title}
	if md != "" {
		s.ProviderMetadata = r87cstreamRawMD(md)
	}
	return provider.StreamChunk{Type: provider.ChunkTypeSource, SourceContent: s}
}

func r2ToolStepModel(step0, step1 []provider.StreamChunk) provider.LanguageModel {
	return r71streamModel(nil, step0, step1)
}

func r2Call() provider.StreamChunk {
	return provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", RawArguments: `{}`}}
}

func r2Text(parts ...string) []provider.StreamChunk {
	return r87cstreambText("1", parts...)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.finishReason > should resolve with finish reason
func TestStreamText_ResultFinishReason(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambJoin(r2Text("Hello"), []provider.StreamChunk{r87cstreambFinish(types.FinishReasonStop, "stop")})), Prompt: "test-input"})
	if got := r.FinishReason(); got != types.FinishReasonStop {
		t.Errorf("finish reason = %q, want stop", got)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.text > should resolve with full text
func TestStreamText_ResultText(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreamDefaultStream(nil)), Prompt: "prompt", Internal: r87cstreamDefaultInternal()})
	if got := r.Text(); got != "Hello, world!" {
		t.Errorf("text = %q, want %q", got, "Hello, world!")
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.reasoningText > should contain reasoning text from model response
func TestStreamText_ResultReasoningText(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r74streamReasoningSteps()), Prompt: "prompt", Internal: r87cstreamDefaultInternal()})
	const want = "I will open the conversation with witty banter. Once the user has relaxed, I will pry for valuable information. I need to think about this problem carefully. The best solution requires careful consideration of all factors."
	if got := r.ReasoningText(); got != want {
		t.Errorf("reasoning text = %q, want %q", got, want)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.reasoning > should contain reasoning from model response
func TestStreamText_ResultReasoning(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r74streamReasoningSteps()), Prompt: "prompt", Internal: r87cstreamDefaultInternal()})
	var got []interface{}
	for _, p := range r.Reasoning() {
		got = append(got, r87cstreamTSContent(t, p))
	}
	r87cstreamAssert(t, "reasoning", got, `[
		{"providerMetadata":{"testProvider":{"signature":"1234567890"}},"text":"I will open the conversation with witty banter.","type":"reasoning"},
		{"providerMetadata":{"testProvider":{"redactedData":"redacted-reasoning-data"}},"text":"","type":"reasoning"},
		{"providerMetadata":{"testProvider":{"signature":"1234567890"}},"text":" Once the user has relaxed, I will pry for valuable information.","type":"reasoning"},
		{"providerMetadata":{"testProvider":{"signature":"0987654321"}},"text":" I need to think about this problem carefully.","type":"reasoning"},
		{"providerMetadata":{"testProvider":{"signature":"0987654321"}},"text":" The best solution requires careful consideration of all factors.","type":"reasoning"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.sources > should contain sources
func TestStreamText_ResultSources(t *testing.T) {
	chunks := r87cstreambJoin(
		[]provider.StreamChunk{r2Source("123", "https://example.com", "Example", `{"provider":{"custom":"value"}}`)},
		r2Text("Hello!"),
		[]provider.StreamChunk{r2Source("456", "https://example.com/2", "Example 2", `{"provider":{"custom":"value2"}}`), r87cstreambFinish(types.FinishReasonStop, "stop")},
	)
	r := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, chunks), Prompt: "prompt", Internal: r87cstreamDefaultInternal()})
	r87cstreamAssert(t, "sources", r.Sources(), `[
		{"id":"123","providerMetadata":{"provider":{"custom":"value"}},"sourceType":"url","title":"Example","type":"source","url":"https://example.com"},
		{"id":"456","providerMetadata":{"provider":{"custom":"value2"}},"sourceType":"url","title":"Example 2","type":"source","url":"https://example.com/2"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.sources > should contain sources from all steps
func TestStreamText_ResultSourcesFromAllSteps(t *testing.T) {
	model := r2ToolStepModel(
		[]provider.StreamChunk{r2Source("source-0", "https://example.com/0", "Source 0", ""), r2Call(), r87cstreambFinish(types.FinishReasonToolCalls, "")},
		[]provider.StreamChunk{r2Source("source-1", "https://example.com/1", "Source 1", ""), r87cstreambFinish(types.FinishReasonStop, "stop")},
	)
	r := r71streamRun(t, StreamTextOptions{Model: model, Prompt: "prompt", Tools: []types.Tool{r73streamEmptyTool}, StopWhen: []StopCondition{StepCountIs(3)}, Internal: r87cstreamDefaultInternal()})
	r87cstreamAssert(t, "sources", r.Sources(), `[
		{"type":"source","sourceType":"url","id":"source-0","url":"https://example.com/0","title":"Source 0"},
		{"type":"source","sourceType":"url","id":"source-1","url":"https://example.com/1","title":"Source 1"}]`)
	r87cstreamAssert(t, "final step sources", r.FinalStep().Sources, `[
		{"type":"source","sourceType":"url","id":"source-1","url":"https://example.com/1","title":"Source 1"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.files > should contain files
func TestStreamText_ResultFiles(t *testing.T) {
	r := r71streamRun(t, StreamTextOptions{Model: r87cstreamModelWithFiles(), Prompt: "prompt", Internal: r87cstreamDefaultInternal()})
	var got []interface{}
	for _, f := range r.Files() {
		got = append(got, map[string]interface{}{"base64Data": r87cstreamFileJSON(f.MediaType, f.FileData, f.Data)["base64Data"], "mediaType": f.MediaType})
	}
	r87cstreamAssert(t, "files", got, `[{"base64Data":"Hello World","mediaType":"text/plain"},{"base64Data":"QkFVRw==","mediaType":"image/jpeg"}]`)
}

func r2FilesAllStepsRun(t *testing.T, onEnd func(context.Context, OnFinishEvent)) *StreamTextResult {
	t.Helper()
	model := r2ToolStepModel(
		[]provider.StreamChunk{r87cstreamDataFile("text/plain", "c3RlcC0w", nil), r2Call(), r87cstreambFinish(types.FinishReasonToolCalls, "")},
		[]provider.StreamChunk{r87cstreamDataFile("text/plain", "c3RlcC0x", nil), r87cstreambFinish(types.FinishReasonStop, "stop")},
	)
	return r71streamRun(t, StreamTextOptions{Model: model, Prompt: "prompt", Tools: []types.Tool{r73streamEmptyTool}, StopWhen: []StopCondition{StepCountIs(3)}, Internal: r87cstreamDefaultInternal(), OnEndEvent: onEnd})
}

func r2FileList(files []types.GeneratedFileContent) []interface{} {
	out := []interface{}{}
	for _, f := range files {
		out = append(out, map[string]interface{}{"base64": r87cstreamFileJSON(f.MediaType, f.FileData, f.Data)["base64Data"], "mediaType": f.MediaType})
	}
	return out
}

const (
	r2BothFiles  = `[{"base64":"c3RlcC0w","mediaType":"text/plain"},{"base64":"c3RlcC0x","mediaType":"text/plain"}]`
	r2FinalFiles = `[{"base64":"c3RlcC0x","mediaType":"text/plain"}]`
)

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.files > should contain files from all steps
func TestStreamText_ResultFilesFromAllSteps(t *testing.T) {
	r := r2FilesAllStepsRun(t, nil)
	r87cstreamAssert(t, "files", r2FileList(r.Files()), r2BothFiles)
	r87cstreamAssert(t, "final step files", r2FileList(r.FinalStep().Files), r2FinalFiles)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.files > should send files from all steps to onFinish
func TestStreamText_ResultFilesFromAllStepsToOnFinish(t *testing.T) {
	var end OnFinishEvent
	r2FilesAllStepsRun(t, func(_ context.Context, e OnFinishEvent) { end = e })
	r87cstreamAssert(t, "onFinish files", r2FileList(end.Files), r2BothFiles)
	if len(end.Steps) == 0 {
		t.Fatal("onFinish has no steps")
	}
	r87cstreamAssert(t, "onFinish final step files", r2FileList(end.Steps[len(end.Steps)-1].Files), r2FinalFiles)
}
