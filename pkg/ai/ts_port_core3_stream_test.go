package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of smaller stream-text.test.ts blocks (raw chunks forwarding, ...).

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should call onChunk with raw chunks when include.rawChunks is enabled
func TestTSPortCore3_RawChunksOnChunkSnapshot(t *testing.T) {
	tr := true
	raw := func(v map[string]interface{}) provider.StreamChunk {
		return provider.StreamChunk{Type: provider.ChunkTypeRaw, Raw: v}
	}
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: []types.Warning{}},
		raw(map[string]interface{}{"type": "stream-start", "data": "start"}),
		raw(map[string]interface{}{"type": "response-metadata", "id": "test-id", "modelId": "test-model"}),
		raw(map[string]interface{}{"type": "text-delta", "content": "Hello"}),
		raw(map[string]interface{}{"type": "text-delta", "content": ", world!"}),
		raw(map[string]interface{}{"type": "finish", "reason": "stop"}),
		{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "test-id", ModelID: "test-model", Timestamp: r87cstreambMeta("").ResponseMetadata.Timestamp}}}
	chunks = append(chunks, r87cstreambText("1", "Hello, world!")...)
	chunks = append(chunks, r87cstreambFinish(types.FinishReasonStop, "stop"))
	var mu sync.Mutex
	var got []provider.StreamChunk
	r71streamRun(t, StreamTextOptions{
		Model: r71streamModel(nil, chunks), Prompt: "test prompt", Include: &IncludeOptions{RawChunks: &tr}, Internal: r87cstreambIDs(),
		OnChunk: func(c provider.StreamChunk) { mu.Lock(); got = append(got, c); mu.Unlock() },
	})
	mu.Lock()
	defer mu.Unlock()
	var projected []map[string]interface{}
	for _, c := range got {
		if c.Type == provider.ChunkTypeRaw {
			projected = append(projected, map[string]interface{}{"type": "raw", "rawValue": c.Raw})
		} else if m := r87cstreambPart(c); m != nil {
			projected = append(projected, m)
		}
	}
	r87cstreambAssert(t, "onChunk chunks", projected, `[{"type":"start"},{"request":{},"type":"start-step","warnings":[]},
		{"rawValue":{"data":"start","type":"stream-start"},"type":"raw"},
		{"rawValue":{"id":"test-id","modelId":"test-model","type":"response-metadata"},"type":"raw"},
		{"rawValue":{"content":"Hello","type":"text-delta"},"type":"raw"},
		{"rawValue":{"content":", world!","type":"text-delta"},"type":"raw"},
		{"rawValue":{"reason":"stop","type":"finish"},"type":"raw"},
		{"id":"1","type":"text-start"},{"id":"1","text":"Hello, world!","type":"text-delta"},{"id":"1","type":"text-end"},
		{"finishReason":"stop","rawFinishReason":"stop","response":{"id":"test-id","modelId":"test-model","timestamp":"1970-01-01T00:00:00.000Z"},"type":"finish-step","usage":`+r87cstreambUsageJSON+`},
		{"finishReason":"stop","rawFinishReason":"stop","stoppedBy":"model","totalUsage":`+r87cstreambUsageJSON+`,"type":"finish"}]`)
}

// TestTSPortCore3_IncludeRawChunksFlag covers the TS cases that assert the
// includeRawChunks flag the model receives. Each row lists the streamText
// calls of the TS test in order and the flag the model sees on each.
func TestTSPortCore3_IncludeRawChunksFlag(t *testing.T) {
	tr, f := true, false
	for _, tc := range []struct {
		name  string
		calls []StreamTextOptions
		want  []bool
	}{
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should pass through the include.rawChunks flag correctly to the model
		{"include.rawChunks true", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &tr}}}, []bool{true}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should pass includeRawChunks flag correctly to the model
		{"true, false, unset", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &tr}}, {Include: &IncludeOptions{RawChunks: &f}}, {}}, []bool{true, false, false}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should use deprecated includeRawChunks as fallback
		{"deprecated includeRawChunks", []StreamTextOptions{{IncludeRawChunks: true}}, []bool{true}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should prefer include.rawChunks over deprecated includeRawChunks
		{"include wins over includeRawChunks", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &f}, IncludeRawChunks: true}}, []bool{false}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should accept deprecated experimental_include as an alias for include
		{"experimental_include alias", []StreamTextOptions{{ExperimentalInclude: &IncludeOptions{RawChunks: &tr}}}, []bool{true}},
		// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should prefer include.rawChunks over deprecated experimental_include.rawChunks
		{"include wins over experimental_include", []StreamTextOptions{{Include: &IncludeOptions{RawChunks: &f}, ExperimentalInclude: &IncludeOptions{RawChunks: &tr}}}, []bool{false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var flags []bool
			for _, opts := range tc.calls {
				opts.Model, opts.Prompt = r82streamRawModel(&flags), "test prompt"
				r71streamRun(t, opts)
			}
			if fmt.Sprint(flags) != fmt.Sprint(tc.want) {
				t.Fatalf("model includeRawChunks = %v, want %v", flags, tc.want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > raw chunks forwarding > should not forward raw chunks when includeRawChunks is disabled
func TestTSPortCore3_RawChunksNotForwardedWhenDisabled(t *testing.T) {
	f := false
	var flags []bool
	_, parts := r73streamParts(t, StreamTextOptions{
		Model:  r82streamRawModel(&flags, map[string]interface{}{"type": "raw-data", "content": "should not appear"}),
		Prompt: "test prompt", Include: &IncludeOptions{RawChunks: &f},
	})
	for _, p := range parts {
		if p.Type == provider.ChunkTypeRaw {
			t.Fatalf("raw part forwarded with include.rawChunks false: %+v", p)
		}
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > multi-step part IDs > should emit unique text part IDs across steps when providers reuse IDs
func TestTSPortCore3_MultiStepTextPartIDsRemapped(t *testing.T) {
	tool := types.Tool{Name: "tool1", Parameters: r71streamValueSchema, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		return "result1", nil
	}}
	model := r71streamModel(nil,
		[]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "0"}, {Type: provider.ChunkTypeText, ID: "0", Text: "Let me check."}, {Type: provider.ChunkTypeTextEnd, ID: "0"},
			{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "call-1", ToolName: "tool1", Arguments: map[string]interface{}{"value": "test"}, RawArguments: `{ "value": "test" }`}},
			r87cstreambFinish(types.FinishReasonToolCalls, "")},
		[]provider.StreamChunk{
			{Type: provider.ChunkTypeTextStart, ID: "0"}, {Type: provider.ChunkTypeText, ID: "0", Text: "It is sunny."}, {Type: provider.ChunkTypeTextEnd, ID: "0"},
			r87cstreambFinish(types.FinishReasonStop, "stop")})
	r, parts := r73streamParts(t, StreamTextOptions{Model: model, Prompt: "test-input", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(2)},
		Internal: &InternalOptions{GenerateID: r73streamCounterIDs("id")}})
	var errs, textParts []map[string]interface{}
	for _, p := range parts {
		m := r87cstreambPart(p)
		switch p.Type {
		case provider.ChunkTypeError:
			errs = append(errs, m)
		case provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd:
			textParts = append(textParts, m)
		}
	}
	if len(errs) != 0 {
		t.Fatalf("error parts = %v", errs)
	}
	r87cstreambAssert(t, "text parts", textParts, `[{"id":"0","type":"text-start"},{"id":"0","text":"Let me check.","type":"text-delta"},{"id":"0","type":"text-end"},
		{"id":"id-2","type":"text-start"},{"id":"id-2","text":"It is sunny.","type":"text-delta"},{"id":"id-2","type":"text-end"}]`)
	steps := r.Steps()
	if len(steps) != 2 || steps[0].Text != "Let me check." || steps[1].Text != "It is sunny." {
		t.Fatalf("step texts = %+v", steps)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.stream > should send reasoning-files
func TestTSPortCore3_StreamReasoningFiles(t *testing.T) {
	step := []provider.StreamChunk{
		{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.UnixMilli(0)}},
		{Type: provider.ChunkTypeReasoningFile, ReasoningFileContent: &types.ReasoningFileContent{MediaType: "image/png", Data: []byte("reasoning-file-data-1")}},
		{Type: provider.ChunkTypeReasoningStart, ID: "1"}, {Type: provider.ChunkTypeReasoning, ID: "1", Text: "Some reasoning text."}, {Type: provider.ChunkTypeReasoningEnd, ID: "1"},
		{Type: provider.ChunkTypeReasoningFile, ReasoningFileContent: &types.ReasoningFileContent{MediaType: "image/jpeg", Data: []byte("reasoning-file-data-2")}, ProviderMetadata: json.RawMessage(`{"testProvider":{"signature":"rf-sig-1"}}`)},
		{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
		r87cstreambFinish(types.FinishReasonStop, "stop"),
	}
	_, parts := r73streamParts(t, StreamTextOptions{Model: r71streamModel(nil, step), Prompt: "test-input", Internal: r87cstreambIDs()})
	var got []string
	for _, p := range parts {
		switch p.Type {
		case provider.ChunkTypeReasoningFile:
			var pm interface{}
			if len(p.ProviderMetadata) > 0 {
				pm = p.ProviderMetadata
			}
			got = append(got, fmt.Sprintf("reasoning-file:%s:%s:%s", p.ReasoningFileContent.MediaType, p.ReasoningFileContent.Data, tsp3JSONOf(t, pm)))
		case provider.ChunkTypeReasoningStart, provider.ChunkTypeReasoning, provider.ChunkTypeReasoningEnd, provider.ChunkTypeTextStart, provider.ChunkTypeText, provider.ChunkTypeTextEnd:
			got = append(got, fmt.Sprintf("%s:%s:%s", p.Type, p.ID, p.Text))
		}
	}
	want := []string{
		"reasoning-file:image/png:reasoning-file-data-1:null",
		"reasoning-start:1:", "reasoning:1:Some reasoning text.", "reasoning-end:1:",
		`reasoning-file:image/jpeg:reasoning-file-data-2:{"testProvider":{"signature":"rf-sig-1"}}`,
		"text-start:1:", "text:1:Hello!", "text-end:1:",
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("parts\n got %q\nwant %q", got, want)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > multiple stream consumption > should support text stream, ai stream, full stream on single result object
//
// The three views of one result are read one after the other, as in TS:
// text stream, full stream, then the UI message stream.
func TestTSPortCore3_MultipleStreamConsumption(t *testing.T) {
	step := []provider.StreamChunk{
		{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.UnixMilli(0)}},
		{Type: provider.ChunkTypeTextStart, ID: "1"}, {Type: provider.ChunkTypeText, ID: "1", Text: "Hello"}, {Type: provider.ChunkTypeText, ID: "1", Text: ", "},
		{Type: provider.ChunkTypeText, ID: "1", Text: "world!"}, {Type: provider.ChunkTypeTextEnd, ID: "1"},
		r87cstreambFinish(types.FinishReasonStop, "stop"),
	}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: r71streamModel(nil, step), Prompt: "test-input", Internal: r87cstreambIDs()})
	if err != nil {
		t.Fatal(err)
	}
	textCh, textErr := ToTextStream(context.Background(), r.FullStream())
	texts := []string{}
	for s := range textCh {
		texts = append(texts, s)
	}
	if err := <-textErr; err != nil {
		t.Fatal(err)
	}
	r87cstreambAssert(t, "textStream", texts, `["Hello",", ","world!"]`)

	var parts []provider.StreamChunk
	s := r.NewStream()
	for {
		c, err := s.Next()
		if err != nil {
			break
		}
		parts = append(parts, *c)
	}
	r87cstreambAssert(t, "stream", r87cstreambParts(parts), `[{"type":"start"},{"request":{},"type":"start-step","warnings":[]},
		{"id":"1","type":"text-start"},{"id":"1","text":"Hello","type":"text-delta"},{"id":"1","text":", ","type":"text-delta"},{"id":"1","text":"world!","type":"text-delta"},{"id":"1","type":"text-end"},
		{"finishReason":"stop","rawFinishReason":"stop","response":{"id":"id-0","modelId":"mock-model-id","timestamp":"1970-01-01T00:00:00.000Z"},"type":"finish-step","usage":`+r87cstreambUsageJSON+`},
		{"finishReason":"stop","rawFinishReason":"stop","stoppedBy":"model","totalUsage":`+r87cstreambUsageJSON+`,"type":"finish"}]`)

	chunks, errCh := r.ToUIMessageStream(context.Background())
	var ui []map[string]interface{}
	for c := range chunks {
		ui = append(ui, c)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	r87cstreambAssert(t, "uiMessageStream", ui, `[{"type":"start"},{"type":"start-step"},{"id":"1","type":"text-start"},{"delta":"Hello","id":"1","type":"text-delta"},
		{"delta":", ","id":"1","type":"text-delta"},{"delta":"world!","id":"1","type":"text-delta"},{"id":"1","type":"text-end"},{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`)
}

func tsp3JSONOf(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tools with preliminary results > single tool with preliminary results > should include preliminary tool results in full stream
func TestTSPortCore3_PreliminaryResultsFullStream(t *testing.T) {
	_, parts := r87cstreambPreliminaryRunParts(t)
	projected := r87cstreambParts(parts)
	for _, m := range projected {
		if m["type"] == "tool-result" && m["preliminary"] == true {
			delete(m, "dynamic") // TS: preliminary results carry no dynamic key
		}
	}
	const in = `{"city":"San Francisco"}`
	r87cstreambAssert(t, "full stream", projected, `[{"type":"start"},{"request":{},"type":"start-step","warnings":[]},
		{"input":`+in+`,"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-call"},
		{"input":`+in+`,"output":{"status":"loading","text":"Getting weather for San Francisco"},"preliminary":true,"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-result"},
		{"input":`+in+`,"output":{"status":"success","temperature":72,"text":"The weather in San Francisco is 72°F"},"preliminary":true,"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-result"},
		{"dynamic":false,"input":`+in+`,"output":{"status":"success","temperature":72,"text":"The weather in San Francisco is 72°F"},"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-result"},
		{"finishReason":"stop","rawFinishReason":"stop","response":{"id":"id-0","modelId":"mock-model-id","timestamp":"<now>"},"type":"finish-step","usage":`+r87cstreambUsageJSON+`},
		{"finishReason":"stop","rawFinishReason":"stop","stoppedBy":"stop-condition","totalUsage":`+r87cstreambUsageJSON+`,"type":"finish"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > tools with preliminary results > single tool with preliminary results > should include preliminary tool results in ui message stream
func TestTSPortCore3_PreliminaryResultsUIMessageStream(t *testing.T) {
	r := r87cstreambPreliminaryRun(t)
	chunks, errCh := r.ToUIMessageStream(context.Background())
	var ui []map[string]interface{}
	for c := range chunks {
		ui = append(ui, c)
	}
	if err := <-errCh; err != nil {
		t.Fatal(err)
	}
	const in = `{"city":"San Francisco"}`
	r87cstreambAssert(t, "ui stream", ui, `[{"type":"start"},{"type":"start-step"},
		{"input":`+in+`,"toolCallId":"call-1","toolName":"cityAttractions","type":"tool-input-available"},
		{"output":{"status":"loading","text":"Getting weather for San Francisco"},"preliminary":true,"toolCallId":"call-1","type":"tool-output-available"},
		{"output":{"status":"success","temperature":72,"text":"The weather in San Francisco is 72°F"},"preliminary":true,"toolCallId":"call-1","type":"tool-output-available"},
		{"output":{"status":"success","temperature":72,"text":"The weather in San Francisco is 72°F"},"toolCallId":"call-1","type":"tool-output-available"},
		{"type":"finish-step"},{"finishReason":"stop","type":"finish"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.toUIMessageStream > forwards UI step callbacks through %s (deprecated alias: %s)
//
// The TS it.each runs 3 delivery methods (stream, response, pipe) with the
// canonical onStepEnd and with the deprecated onStepFinish alias; the
// subtests are those six rows. Go idiom: the UI callbacks receive a map with
// "responseMessage"; the generation onStepEnd is the typed OnStepFinishEvent,
// which has no responseMessage field at all.
func TestTSPortCore3_UIStepCallbacksThroughEveryMethod(t *testing.T) {
	for _, deprecated := range []bool{false, true} {
		for _, method := range []string{"stream", "response", "pipe"} {
			t.Run(fmt.Sprintf("%s/deprecated=%v", method, deprecated), func(t *testing.T) {
				var mu sync.Mutex
				var genStepEnds int
				var uiStepEnds, ends []map[string]interface{}
				r, err := StreamText(context.Background(), StreamTextOptions{
					Model: r71streamModel(nil, r87cstreambHelloStep), Prompt: "test-input", Internal: r87cstreambIDs(),
					OnStepFinishEvent: func(context.Context, OnStepFinishEvent) { mu.Lock(); genStepEnds++; mu.Unlock() },
				})
				if err != nil {
					t.Fatal(err)
				}
				record := func(dst *[]map[string]interface{}) func(map[string]interface{}) {
					return func(e map[string]interface{}) { mu.Lock(); *dst = append(*dst, e); mu.Unlock() }
				}
				opts := UIMessageStreamResultOptions{
					GenerateMessageID: func() string { return "assistant-1" },
					MessageMetadata: func(part map[string]interface{}) map[string]interface{} {
						switch part["type"] {
						case "finish-step":
							// Go idiom: the metadata callback gets the stream chunk under "part".
							chunk, _ := part["part"].(provider.StreamChunk)
							usage := chunk.Usage
							if usage == nil || usage.TotalTokens == nil {
								t.Errorf("finish-step part has no usage: %#v", part)
								return nil
							}
							return map[string]interface{}{"totalTokens": float64(*usage.TotalTokens)}
						case "finish":
							return map[string]interface{}{"final": true}
						}
						return nil
					},
					OnEnd: record(&ends),
				}
				if deprecated {
					opts.OnStepFinish = record(&uiStepEnds)
				} else {
					opts.OnStepEnd = record(&uiStepEnds)
				}
				switch method {
				case "stream":
					chunks, errCh := r.ToUIMessageStream(context.Background(), opts)
					for range chunks {
					}
					if err := <-errCh; err != nil {
						t.Fatal(err)
					}
				case "response":
					resp, err := r.ToUIMessageStreamResponse(context.Background(), nil, opts)
					if err != nil {
						t.Fatal(err)
					}
					r78streamReadBody(t, resp.Body)
				default:
					if err := r.PipeUIMessageStreamToResponse(context.Background(), httptest.NewRecorder(), opts); err != nil {
						t.Fatal(err)
					}
				}
				mu.Lock()
				defer mu.Unlock()
				if genStepEnds != 1 || len(uiStepEnds) != 1 || len(ends) != 1 {
					t.Fatalf("calls: generation onStepEnd %d, UI step end %d, UI end %d; want 1 each", genStepEnds, len(uiStepEnds), len(ends))
				}
				if _, has := uiStepEnds[0]["responseMessage"]; !has {
					t.Fatalf("UI step end event has no responseMessage: %v", uiStepEnds[0])
				}
				msg := r87cstreambNorm(t, uiStepEnds[0]["responseMessage"]).(map[string]interface{})
				if msg["id"] != "assistant-1" || !reflect.DeepEqual(msg["metadata"], map[string]interface{}{"totalTokens": float64(13)}) {
					t.Fatalf("step response message = %v", msg)
				}
				parts, _ := msg["parts"].([]interface{})
				if len(parts) != 2 {
					t.Fatalf("parts = %v", parts)
				}
				if p := parts[0].(map[string]interface{}); p["type"] != "step-start" {
					t.Fatalf("parts[0] = %v", p)
				}
				if p := parts[1].(map[string]interface{}); p["type"] != "text" || p["text"] != "Hello, world!" || p["state"] != "done" {
					t.Fatalf("parts[1] = %v", p)
				}
				endMsg := r87cstreambNorm(t, ends[0]["responseMessage"]).(map[string]interface{})
				if !reflect.DeepEqual(endMsg["metadata"], map[string]interface{}{"totalTokens": float64(13), "final": true}) {
					t.Fatalf("end metadata = %v", endMsg["metadata"])
				}
			})
		}
	}
}

func tsp3FinishOnlyStep() []provider.StreamChunk {
	return []provider.StreamChunk{r87cstreambFinish(types.FinishReasonStop, "stop")}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.responseMessages > should support onFinish as a deprecated alias
func TestTSPortCore3_OnFinishDeprecatedAlias(t *testing.T) {
	var calls []string
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, tsp3FinishOnlyStep()), Prompt: "test-input",
		OnFinish: func(*StreamTextResult) { calls = append(calls, "onFinish") }})
	if !reflect.DeepEqual(calls, []string{"onFinish"}) {
		t.Fatalf("calls = %v, want [onFinish]", calls)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > result.responseMessages > should prefer onEnd over onFinish
func TestTSPortCore3_OnEndPreferredOverOnFinish(t *testing.T) {
	var calls []string
	r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, tsp3FinishOnlyStep()), Prompt: "test-input",
		OnEnd:    func(*StreamTextResult) { calls = append(calls, "onEnd") },
		OnFinish: func(*StreamTextResult) { calls = append(calls, "onFinish") }})
	if !reflect.DeepEqual(calls, []string{"onEnd"}) {
		t.Fatalf("calls = %v, want [onEnd]", calls)
	}
}
