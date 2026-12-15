package bedrock

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of the doStream / request URL / header cases of
// packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts.
//
// TS vi.mocks createAmazonBedrockEventStreamResponseHandler and feeds JSON
// lines; Go has no such seam, so each stream here is a real binary event-stream
// body (buildBedrockEventFrame) decoded by the product decoder. TS reads
// server.calls[0].requestBodyJson; the Go request body is read by the fake
// transport (tsStreamFake.reqBody).

func tsReqBody(t *testing.T, f *tsStreamFake) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(f.reqBody, &body); err != nil {
		t.Fatalf("request body %q: %v", f.reqBody, err)
	}
	return body
}

func tsMap(t *testing.T, v interface{}, path ...string) map[string]interface{} {
	t.Helper()
	cur, _ := v.(map[string]interface{})
	for _, k := range path {
		if cur == nil {
			return nil
		}
		cur, _ = cur[k].(map[string]interface{})
	}
	return cur
}

func tsMessageStopBody() []byte {
	return tsEventFrame("messageStop", `{"stopReason":"end_turn"}`)
}

func tsLevel(l types.ReasoningLevel) *types.ReasoningLevel { return &l }

func TestTSPortChatStreamReasoning(t *testing.T) {
	const novaID = "us.amazon.nova-2-lite-v1:0"
	maxTokens := func(n int) *int { return &n }

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should ignore portable max without warnings in streams with explicit %s reasoning effort
	t.Run("ignore portable max with explicit effort", func(t *testing.T) {
		for _, key := range []string{"amazonBedrock", "bedrock"} {
			t.Run(key, func(t *testing.T) {
				f := &tsStreamFake{body: tsMessageStopBody()}
				m := tsStreamModelWith(t, novaID, f, nil)
				chunks, err := tsDrain(t, m, &provider.GenerateOptions{
					Prompt: types.Prompt{Text: "Hello"}, Reasoning: tsLevel(types.ReasoningMax), MaxTokens: maxTokens(1024),
					ProviderOptions: map[string]interface{}{key: map[string]interface{}{
						"reasoningConfig": map[string]interface{}{"type": "enabled", "maxReasoningEffort": "low"}}},
				})
				if err != nil {
					t.Fatal(err)
				}
				body := tsReqBody(t, f)
				want := map[string]interface{}{"type": "enabled", "maxReasoningEffort": "low"}
				if got := tsMap(t, body, "additionalModelRequestFields", "reasoningConfig"); !reflect.DeepEqual(got, want) {
					t.Fatalf("reasoningConfig = %v", got)
				}
				if got := tsMap(t, body, "inferenceConfig")["maxTokens"]; got != float64(1024) {
					t.Fatalf("maxTokens = %v", got)
				}
				if chunks[0].Type != provider.ChunkTypeStreamStart || len(chunks[0].Warnings) != 0 {
					t.Fatalf("first chunk = %+v", chunks[0])
				}
			})
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should derive portable %s effort with type-only Nova 2 reasoningConfig in streams
	t.Run("derive portable effort with type-only config", func(t *testing.T) {
		for _, level := range []types.ReasoningLevel{types.ReasoningHigh, types.ReasoningMax} {
			t.Run(string(level), func(t *testing.T) {
				f := &tsStreamFake{body: tsMessageStopBody()}
				m := tsStreamModelWith(t, novaID, f, nil)
				chunks, err := tsDrain(t, m, &provider.GenerateOptions{
					Prompt: types.Prompt{Text: "Hello"}, Reasoning: tsLevel(level),
					ProviderOptions: map[string]interface{}{"amazonBedrock": map[string]interface{}{
						"reasoningConfig": map[string]interface{}{"type": "enabled"}}},
				})
				if err != nil {
					t.Fatal(err)
				}
				want := map[string]interface{}{"type": "enabled", "maxReasoningEffort": "high"}
				if got := tsMap(t, tsReqBody(t, f), "additionalModelRequestFields", "reasoningConfig"); !reflect.DeepEqual(got, want) {
					t.Fatalf("reasoningConfig = %v", got)
				}
				w := chunks[0].Warnings
				if level == types.ReasoningMax {
					wantDetails := `reasoning "max" is not directly supported by this model. mapped to effort "high".`
					if len(w) != 1 || w[0].Type != "compatibility" || w[0].Feature != "reasoning" || w[0].Details != wantDetails {
						t.Fatalf("warnings = %+v", w)
					}
				} else if len(w) != 0 {
					t.Fatalf("warnings = %+v", w)
				}
			})
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should preserve a budget-only configuration with portable %s reasoning in %s streams
	t.Run("preserve budget-only configuration", func(t *testing.T) {
		for _, level := range []types.ReasoningLevel{types.ReasoningHigh, types.ReasoningMax} {
			for _, key := range []string{"amazonBedrock", "bedrock"} {
				t.Run(string(level)+"/"+key, func(t *testing.T) {
					f := &tsStreamFake{body: tsMessageStopBody()}
					m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
					chunks, err := tsDrain(t, m, &provider.GenerateOptions{
						Prompt: types.Prompt{Text: "Hello"}, Reasoning: tsLevel(level), MaxTokens: maxTokens(1024),
						ProviderOptions: map[string]interface{}{key: map[string]interface{}{
							"reasoningConfig": map[string]interface{}{"budgetTokens": 5000}}},
					})
					if err != nil {
						t.Fatal(err)
					}
					body := tsReqBody(t, f)
					want := map[string]interface{}{"type": "enabled", "budget_tokens": float64(5000)}
					if got := tsMap(t, body, "additionalModelRequestFields", "thinking"); !reflect.DeepEqual(got, want) {
						t.Fatalf("thinking = %v", got)
					}
					if got := tsMap(t, body, "inferenceConfig")["maxTokens"]; got != float64(6024) {
						t.Fatalf("maxTokens = %v", got)
					}
					if len(chunks[0].Warnings) != 0 {
						t.Fatalf("warnings = %+v", chunks[0].Warnings)
					}
				})
			}
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should omit disabled thinking on Claude 3 in streams for %s configuration
	t.Run("omit disabled thinking on Claude 3", func(t *testing.T) {
		for _, source := range []string{"portable", "explicit"} {
			t.Run(source, func(t *testing.T) {
				opts := &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}}
				if source == "portable" {
					opts.Reasoning = tsLevel(types.ReasoningNone)
				} else {
					opts.ProviderOptions = map[string]interface{}{"amazonBedrock": map[string]interface{}{
						"reasoningConfig": map[string]interface{}{"type": "disabled"}}}
				}
				f := &tsStreamFake{body: tsMessageStopBody()}
				m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
				chunks, err := tsDrain(t, m, opts)
				if err != nil {
					t.Fatal(err)
				}
				if _, ok := tsReqBody(t, f)["additionalModelRequestFields"]; ok {
					t.Fatalf("additionalModelRequestFields present: %s", f.reqBody)
				}
				if len(chunks[0].Warnings) != 0 {
					t.Fatalf("warnings = %+v", chunks[0].Warnings)
				}
			})
		}
	})
}

func TestTSPortChatStreamResponses(t *testing.T) {
	textBody := bytes.Join([][]byte{
		tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"Hello"}}`),
		tsEventFrame("messageStop", `{"stopReason":"stop_sequence"}`),
	}, nil)
	metaHeaders := func(t *testing.T, m *LanguageModel) map[string]string {
		t.Helper()
		chunks, err := tsDrain(t, m, tsStreamOpts())
		if err != nil {
			t.Fatal(err)
		}
		rm := tsChunksOfType(chunks, provider.ChunkTypeResponseMetadata)
		if len(rm) != 1 {
			t.Fatalf("response-metadata chunks = %d", len(rm))
		}
		// Go header names are in canonical form (Content-Type); TS fetch Headers are
		// lower case. Names are compared lower-cased.
		lower := map[string]string{}
		for k, v := range rm[0].ResponseMetadata.Headers {
			lower[strings.ToLower(k)] = v
		}
		return lower
	}

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > text > should expose the raw response headers
	t.Run("raw response headers", func(t *testing.T) {
		h := http.Header{}
		for k, v := range map[string]string{"cache-control": "no-cache", "connection": "keep-alive", "content-type": "text/event-stream", "test-header": "test-value"} {
			h.Set(k, v)
		}
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{header: h, body: textBody}, nil)
		want := map[string]string{"cache-control": "no-cache", "connection": "keep-alive", "content-type": "text/event-stream", "test-header": "test-value"}
		if got := metaHeaders(t, m); !reflect.DeepEqual(got, want) {
			t.Fatalf("headers = %v", got)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should include response headers in rawResponse
	t.Run("response headers in rawResponse", func(t *testing.T) {
		h := http.Header{}
		for k, v := range map[string]string{"cache-control": "no-cache", "connection": "keep-alive", "content-type": "text/event-stream", "x-amzn-requestid": "test-request-id", "x-amzn-trace-id": "test-trace-id"} {
			h.Set(k, v)
		}
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{header: h, body: textBody}, nil)
		want := map[string]string{"cache-control": "no-cache", "connection": "keep-alive", "content-type": "text/event-stream", "x-amzn-requestid": "test-request-id", "x-amzn-trace-id": "test-trace-id"}
		if got := metaHeaders(t, m); !reflect.DeepEqual(got, want) {
			t.Fatalf("headers = %v", got)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should handle failed chunk parsing
	t.Run("failed chunk parsing", func(t *testing.T) {
		// TS mocks the response handler to yield {success:false, error:{message:'Chunk Parsing Failed'}}.
		// Go cannot inject a handler result; the nearest input is an event whose payload is not
		// JSON, which fails parsing in the product decoder path. The TS error message text
		// 'Chunk Parsing Failed' is therefore not asserted (Go's error is a JSON parse error).
		body := tsEventFrame("contentBlockDelta", "invalid json")
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
		chunks, err := tsDrain(t, m, tsStreamOpts())
		if err != nil {
			t.Fatal(err)
		}
		var seq []string
		for _, c := range chunks {
			seq = append(seq, string(c.Type))
		}
		if strings.Join(seq, ",") != "stream-start,response-metadata,error,finish" {
			t.Fatalf("chunks = %v", seq)
		}
		if len(chunks[0].Warnings) != 0 {
			t.Fatalf("warnings = %+v", chunks[0].Warnings)
		}
		rm := chunks[1].ResponseMetadata
		if rm.ID != "" || rm.ModelID != tsClaudeHaiku || !rm.Timestamp.IsZero() {
			t.Fatalf("response metadata = %+v", rm)
		}
		fin := chunks[3]
		u := fin.Usage
		if fin.FinishReason != types.FinishReasonError || fin.RawFinishReason != "" ||
			(u != nil && (u.InputTokens != nil || u.OutputTokens != nil || u.TotalTokens != nil || u.Raw != nil ||
				(u.InputDetails != nil && (u.InputDetails.NoCacheTokens != nil || u.InputDetails.CacheReadTokens != nil || u.InputDetails.CacheWriteTokens != nil)) ||
				(u.OutputDetails != nil && (u.OutputDetails.TextTokens != nil || u.OutputDetails.ReasoningTokens != nil)))) {
			t.Fatalf("finish = %+v usage = %+v", fin, u)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > handles a truncated stream (with error: %s)
	t.Run("truncated stream", func(t *testing.T) {
		// events.slice(0, firstText + 1) of the amazon-bedrock-text fixture: messageStart and the first text delta.
		prefix := bytes.Join([][]byte{
			tsEventFrame("messageStart", `{"role":"assistant"}`),
			tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"Let"}}`),
		}, nil)
		for _, withError := range []bool{false, true} {
			name := "without error"
			body := prefix
			if withError {
				name = "with error"
				body = append(append([]byte{}, prefix...), buildBedrockEventFrame(map[string]string{
					":message-type": "exception", ":exception-type": "modelStreamErrorException", ":content-type": "application/json",
				}, []byte(`{"message":"Stream failed"}`))...)
			}
			t.Run(name, func(t *testing.T) {
				m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
				chunks, err := tsDrain(t, m, tsStreamOpts())
				if err != nil {
					t.Fatal(err)
				}
				if len(tsChunksOfType(chunks, provider.ChunkTypeText)) == 0 {
					t.Fatal("no text delta")
				}
				wantErrors, wantFinish := 0, types.FinishReasonInterrupted
				if withError {
					wantErrors, wantFinish = 1, types.FinishReasonError
				}
				if n := len(tsChunksOfType(chunks, provider.ChunkTypeError)); n != wantErrors {
					t.Fatalf("error chunks = %d, want %d", n, wantErrors)
				}
				fin := tsChunksOfType(chunks, provider.ChunkTypeFinish)
				if len(fin) != 1 || fin[0].FinishReason != wantFinish || fin[0].RawFinishReason != "" {
					t.Fatalf("finish = %+v", fin)
				}
			})
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: doStream > should stream parallel tool calls
	t.Run("parallel tool calls", func(t *testing.T) {
		body := bytes.Join([][]byte{
			tsEventFrame("contentBlockStart", `{"contentBlockIndex":0,"start":{"toolUse":{"toolUseId":"tool-use-id-1","name":"test-tool-1"}}}`),
			tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"toolUse":{"input":"{\"value1\":"}}}`),
			tsEventFrame("contentBlockStart", `{"contentBlockIndex":1,"start":{"toolUse":{"toolUseId":"tool-use-id-2","name":"test-tool-2"}}}`),
			tsEventFrame("contentBlockDelta", `{"contentBlockIndex":1,"delta":{"toolUse":{"input":"{\"value2\":"}}}`),
			tsEventFrame("contentBlockDelta", `{"contentBlockIndex":1,"delta":{"toolUse":{"input":"\"Sparkle Day\"}"}}}`),
			tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"toolUse":{"input":"\"Sparkle Day\"}"}}}`),
			tsEventFrame("contentBlockStop", `{"contentBlockIndex":0}`),
			tsEventFrame("contentBlockStop", `{"contentBlockIndex":1}`),
			tsEventFrame("messageStop", `{"stopReason":"tool_use"}`),
		}, nil)
		schema := func(prop string) map[string]interface{} {
			return map[string]interface{}{"type": "object", "properties": map[string]interface{}{prop: map[string]interface{}{"type": "string"}},
				"required": []interface{}{"value"}, "additionalProperties": false, "$schema": "http://json-schema.org/draft-07/schema#"}
		}
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
		opts := &provider.GenerateOptions{
			Prompt: types.Prompt{Text: "Hello"},
			Tools: []types.Tool{
				{Type: types.ToolTypeFunction, Name: "test-tool-1", Parameters: schema("value1")},
				{Type: types.ToolTypeFunction, Name: "test-tool-2", Parameters: schema("value2")},
			},
			// TS passes toolChoice {type:'tool', toolName:'test-tool'}, a name that is not in the
			// tools list; Go refuses that before any request (documented difference, pinned by
			// TestPinUnknownNamedToolChoiceIsRejected). The nearest valid input names a listed
			// tool; the TS assertions concern only the stream output.
			ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "test-tool-1"},
		}
		chunks, err := tsDrain(t, m, opts)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range chunks {
			switch c.Type {
			case provider.ChunkTypeToolInputStart:
				got = append(got, "start:"+c.ToolCall.ID+":"+c.ToolCall.ToolName)
			case provider.ChunkTypeToolInputDelta:
				got = append(got, "delta:"+c.ID+":"+c.Text)
			case provider.ChunkTypeToolInputEnd:
				got = append(got, "end:"+c.ToolCall.ID)
			case provider.ChunkTypeToolCall:
				args, _ := json.Marshal(c.ToolCall.Arguments)
				got = append(got, "call:"+c.ToolCall.ID+":"+c.ToolCall.ToolName+":"+string(args))
			case provider.ChunkTypeError:
				t.Fatalf("error chunk: %+v", c)
			}
		}
		want := []string{
			"start:tool-use-id-1:test-tool-1",
			`delta:tool-use-id-1:{"value1":`,
			"start:tool-use-id-2:test-tool-2",
			`delta:tool-use-id-2:{"value2":`,
			`delta:tool-use-id-2:"Sparkle Day"}`,
			`delta:tool-use-id-1:"Sparkle Day"}`,
			"end:tool-use-id-1",
			`call:tool-use-id-1:test-tool-1:{"value1":"Sparkle Day"}`,
			"end:tool-use-id-2",
			`call:tool-use-id-2:test-tool-2:{"value2":"Sparkle Day"}`,
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("tool stream\n got %q\nwant %q", got, want)
		}
		if len(chunks[0].Warnings) != 0 {
			t.Fatalf("warnings = %+v", chunks[0].Warnings)
		}
		fin := chunks[len(chunks)-1]
		if fin.Type != provider.ChunkTypeFinish || fin.FinishReason != types.FinishReasonToolCalls || fin.RawFinishReason != "tool_use" {
			t.Fatalf("finish = %+v", fin)
		}
	})
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: request URL > ARN model IDs containing a slash > should stream text through the encoded Converse route
func TestTSPortStreamARNRoute(t *testing.T) {
	arn := "arn:aws:bedrock:eu-west-1:474668406012:inference-profile/eu.amazon.nova-lite-v1:0"
	encoded := url.QueryEscape(arn) // encodeURIComponent for this input: ':' -> %3A, '/' -> %2F
	encoded = strings.ReplaceAll(encoded, "+", "%20")
	frames := bytes.Join([][]byte{
		tsEventFrame("messageStart", `{"role":"assistant"}`),
		tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"Hello!"}}`),
		tsEventFrame("contentBlockStop", `{"contentBlockIndex":0}`),
		tsEventFrame("messageStop", `{"stopReason":"end_turn"}`),
		tsEventFrame("metadata", `{"usage":{"inputTokens":1,"outputTokens":1,"totalTokens":2}}`),
	}, nil)
	var routed bool
	f := &tsStreamFake{respond: func(req *http.Request) (http.Header, []byte) {
		raw := req.URL.EscapedPath()
		if req.URL.Opaque != "" {
			raw = req.URL.Opaque
		}
		if strings.Contains(raw, encoded) && strings.HasSuffix(raw, "/converse-stream") {
			routed = true
			return http.Header{"Content-Type": {"application/vnd.amazon.eventstream"}}, frames
		}
		return http.Header{"Content-Type": {"application/json"}}, []byte(`{"Output":{"__type":"com.amazon.coral.service#UnknownOperationException"},"Version":"1.0"}`)
	}}
	m := tsStreamModelWith(t, arn, f, nil)
	chunks, err := tsDrain(t, m, tsStreamOpts())
	if err != nil {
		t.Fatal(err)
	}
	if !routed {
		t.Fatalf("request path %q did not carry the encoded ARN", f.req.URL.String())
	}
	var seq []string
	for _, c := range chunks {
		seq = append(seq, string(c.Type))
	}
	if strings.Join(seq, ",") != "stream-start,response-metadata,text-start,text,text-end,finish" {
		t.Fatalf("chunks = %v", seq)
	}
	if len(chunks[0].Warnings) != 0 || chunks[1].ResponseMetadata.ModelID != arn || chunks[1].ResponseMetadata.ID != "" {
		t.Fatalf("start = %+v meta = %+v", chunks[0], chunks[1].ResponseMetadata)
	}
	if chunks[2].ID != "0" || chunks[3].ID != "0" || chunks[3].Text != "Hello!" || chunks[4].ID != "0" {
		t.Fatalf("text chunks = %+v %+v %+v", chunks[2], chunks[3], chunks[4])
	}
	fin := chunks[5]
	u := fin.Usage
	i64 := func(p *int64) int64 {
		if p == nil {
			return -1
		}
		return *p
	}
	if fin.FinishReason != types.FinishReasonStop || fin.RawFinishReason != "end_turn" {
		t.Fatalf("finish = %+v", fin)
	}
	if i64(u.InputTokens) != 1 || i64(u.OutputTokens) != 1 || i64(u.InputDetails.NoCacheTokens) != 1 ||
		i64(u.InputDetails.CacheReadTokens) != 0 || i64(u.InputDetails.CacheWriteTokens) != 0 ||
		i64(u.OutputDetails.TextTokens) != 1 || u.OutputDetails.ReasoningTokens != nil {
		t.Fatalf("usage = %+v in=%+v out=%+v", u, u.InputDetails, u.OutputDetails)
	}
	wantRaw := map[string]interface{}{"inputTokens": float64(1), "outputTokens": float64(1), "totalTokens": float64(2)}
	if raw, _ := json.Marshal(u.Raw); string(raw) != `{"inputTokens":1,"outputTokens":1,"totalTokens":2}` {
		t.Fatalf("raw usage = %s, want %v", raw, wantRaw)
	}
}

// Pins a documented difference from TS (not a port): TS stream test "should stream
// parallel tool calls" passes toolChoice tool 'test-tool' that is not among its tools;
// Go rejects a named tool choice that is not in the non-empty tool list before any
// request (known differences: tool-choice-missing-tool).
func TestPinUnknownNamedToolChoiceIsRejected(t *testing.T) {
	f := &tsStreamFake{body: tsMessageStopBody()}
	m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
	_, err := m.DoStream(context.Background(), &provider.GenerateOptions{
		Prompt:     types.Prompt{Text: "Hello"},
		Tools:      []types.Tool{{Type: types.ToolTypeFunction, Name: "test-tool-1", Parameters: map[string]interface{}{"type": "object"}}},
		ToolChoice: types.ToolChoice{Type: types.ToolChoiceTool, ToolName: "test-tool"},
	})
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || f.req != nil {
		t.Fatalf("err = %v, request sent = %v", err, f.req != nil)
	}
}
