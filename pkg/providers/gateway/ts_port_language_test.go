package gateway

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ported by hand from packages/gateway/src/gateway-language-model.test.ts, the
// cases whose TS mock bodies are not V4 results (raw `content` object,
// prompt_tokens usage, textDelta stream parts), so the recorded replay can
// only compare their requests. The TS bodies are sent as they are where Go
// accepts them; where Go's V4 decoder does not, the nearest V4 body is used
// and the evidence cell of the TSV says which assertion is not made. TS
// createTestModel (provider 'test-provider', base https://api.test.com) is a
// gateway Provider with that base URL over a fake transport.

func tsgwLM(t *testing.T, rt *tsgwTransport) provider.LanguageModel {
	t.Helper()
	p := tsgwNew(t, Config{BaseURL: "https://api.test.com", APIKey: "test-token"}, rt)
	m, err := p.LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

var tsgwTestPrompt = types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}}}}}

func tsgwStreamAll(t *testing.T, s provider.TextStream) []*provider.StreamChunk {
	t.Helper()
	var out []*provider.StreamChunk
	for {
		c, err := s.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("stream error: %v (chunks so far %d)", err, len(out))
		}
		out = append(out, c)
	}
}

const tsgwV4Body = `{"content":[{"type":"text","text":"Hello, World!"}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{"total":10},"outputTokens":{"total":20}},"warnings":[]}`

func TestTSPortLanguageModelBasics(t *testing.T) {
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > constructor > should set basic properties
	t.Run("basic properties", func(t *testing.T) {
		m := tsgwLM(t, &tsgwTransport{})
		// Go difference: the provider name is always "gateway" (TS config.provider is a free string).
		if m.ModelID() != "test-model" || m.Provider() != "gateway" || m.SpecificationVersion() != "v4" {
			t.Fatalf("%s %s %s", m.ModelID(), m.Provider(), m.SpecificationVersion())
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should pass headers correctly
	t.Run("pass headers correctly", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwV4Body}
		_, err := tsgwLM(t, rt).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsgwTestPrompt, Headers: map[string]string{"Custom-Header": "test-value"}})
		if err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Authorization") != "Bearer test-token" || h.Get("Custom-Header") != "test-value" || h.Get("Ai-Language-Model-Specification-Version") != "4" ||
			h.Get("Ai-Language-Model-Id") != "test-model" || h.Get("Ai-Language-Model-Streaming") != "false" {
			t.Fatalf("headers = %v", h)
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should extract text response
	t.Run("extract text response", func(t *testing.T) {
		// TS mock content is the object {type:'text',text}; Go decodes V4 content parts, so the body is
		// content:[{type:text,...}] and the assertion is on the decoded text (raw pass-through shape not made).
		rt := &tsgwTransport{body: tsgwV4Body}
		res, err := tsgwLM(t, rt).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsgwTestPrompt})
		if err != nil || res.Text != "Hello, World!" {
			t.Fatalf("text = %q, err = %v", res.Text, err)
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should extract usage information
	t.Run("extract usage information", func(t *testing.T) {
		// TS passes {prompt_tokens:10, completion_tokens:20} through unchanged; Go decodes V4 usage
		// (inputTokens.total / outputTokens.total) into Usage.InputTokens / OutputTokens (10 / 20).
		rt := &tsgwTransport{body: tsgwV4Body}
		res, err := tsgwLM(t, rt).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsgwTestPrompt})
		if err != nil || res.Usage.InputTokens == nil || *res.Usage.InputTokens != 10 || res.Usage.OutputTokens == nil || *res.Usage.OutputTokens != 20 {
			t.Fatalf("usage = %+v, err = %v", res.Usage, err)
		}
	})
	type ctxKey struct{}
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should pass abortSignal to fetch when provided
	t.Run("pass abortSignal to fetch when provided", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwV4Body}
		ctx, cancel := context.WithCancel(context.WithValue(context.Background(), ctxKey{}, "sig"))
		defer cancel()
		if _, err := tsgwLM(t, rt).DoGenerate(ctx, &provider.GenerateOptions{Prompt: tsgwTestPrompt}); err != nil {
			t.Fatal(err)
		}
		rc := rt.last(t).Context()
		// the caller's context (TS: signal identity) is the one the request carries
		if rc.Value(ctxKey{}) != "sig" || rc.Done() == nil {
			t.Fatalf("request context does not derive from the caller's: value=%v done=%v", rc.Value(ctxKey{}), rc.Done())
		}
		cancel()
		select {
		case <-rc.Done():
		case <-time.After(time.Second):
			t.Fatal("cancelling the caller's context does not cancel the request context")
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should not pass abortSignal to fetch when not provided
	t.Run("no abortSignal when not provided", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwV4Body}
		if _, err := tsgwLM(t, rt).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsgwTestPrompt}); err != nil {
			t.Fatal(err)
		}
		if rc := rt.last(t).Context(); rc.Err() != nil {
			t.Fatalf("request context is done: %v", rc.Err())
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should include o11y headers in the request
	t.Run("o11y headers in the request", func(t *testing.T) {
		t.Setenv("VERCEL_DEPLOYMENT_ID", "test-deployment")
		t.Setenv("VERCEL_ENV", "production")
		t.Setenv("VERCEL_REGION", "iad1")
		rt := &tsgwTransport{body: tsgwV4Body}
		if _, err := tsgwLM(t, rt).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsgwTestPrompt}); err != nil {
			t.Fatal(err)
		}
		h := rt.last(t).Header
		if h.Get("Ai-O11y-Deployment-Id") != "test-deployment" || h.Get("Ai-O11y-Environment") != "production" || h.Get("Ai-O11y-Region") != "iad1" {
			t.Fatalf("headers = %v", h)
		}
	})
}

func TestTSPortLanguageModelProviderOptions(t *testing.T) {
	bodyOf := func(t *testing.T, rt *tsgwTransport) map[string]interface{} {
		t.Helper()
		b, err := io.ReadAll(rt.last(t).Body)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]interface{}
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should work without provider options
	t.Run("without provider options", func(t *testing.T) {
		rt := &tsgwTransport{body: tsgwV4Body}
		res, err := tsgwLM(t, rt).DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: tsgwTestPrompt})
		if err != nil || res.Text != "Hello, World!" {
			t.Fatalf("text = %q, err = %v", res.Text, err)
		}
		if _, ok := bodyOf(t, rt)["providerOptions"]; ok {
			t.Fatal("providerOptions present in the request body")
		}
	})
	stream := func(t *testing.T, po map[string]interface{}) map[string]interface{} {
		rt := &tsgwTransport{body: "data: {\"type\":\"text-delta\",\"id\":\"t\",\"delta\":\"Hello\"}\n\ndata: {\"type\":\"text-delta\",\"id\":\"t\",\"delta\":\" world\"}\n\ndata: {\"type\":\"finish\",\"finishReason\":\"stop\"}\n\n"}
		s, err := tsgwLM(t, rt).DoStream(context.Background(), &provider.GenerateOptions{Prompt: tsgwTestPrompt, ProviderOptions: po})
		if err != nil {
			t.Fatal(err)
		}
		tsgwStreamAll(t, s)
		return bodyOf(t, rt)
	}
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass provider routing order for doStream
	t.Run("routing order for doStream", func(t *testing.T) {
		got := stream(t, map[string]interface{}{"gateway": map[string]interface{}{"order": []interface{}{"groq", "openai"}}})
		b, _ := json.Marshal(got["providerOptions"])
		if string(b) != `{"gateway":{"order":["groq","openai"]}}` {
			t.Fatalf("providerOptions = %s", b)
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass providerTimeouts for doStream
	t.Run("providerTimeouts for doStream", func(t *testing.T) {
		got := stream(t, map[string]interface{}{"gateway": map[string]interface{}{"providerTimeouts": map[string]interface{}{"byok": map[string]interface{}{"anthropic": 3000}}}})
		b, _ := json.Marshal(got["providerOptions"])
		if string(b) != `{"gateway":{"providerTimeouts":{"byok":{"anthropic":3000}}}}` {
			t.Fatalf("providerOptions = %s", b)
		}
	})
}

// tsgwSSE joins SSE data lines (TS stream-chunks mock) into one body.
func tsgwSSE(lines ...string) string {
	var b strings.Builder
	for _, l := range lines {
		b.WriteString("data: " + l + "\n\n")
	}
	return b.String()
}

func tsgwStream(t *testing.T, body string, opts *provider.GenerateOptions) ([]*provider.StreamChunk, *tsgwTransport) {
	t.Helper()
	rt := &tsgwTransport{body: body}
	if opts.Prompt.Messages == nil {
		opts.Prompt = tsgwTestPrompt
	}
	s, err := tsgwLM(t, rt).DoStream(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return tsgwStreamAll(t, s), rt
}

func TestTSPortLanguageModelStream(t *testing.T) {
	deltas := tsgwSSE(`{"type":"text-delta","textDelta":"Hello"}`, `{"type":"text-delta","textDelta":", "}`, `{"type":"text-delta","textDelta":"World!"}`,
		`{"type":"finish","finishReason":"stop","usage":{"inputTokens":{"total":10},"outputTokens":{"total":20}}}`)
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doStream > should stream text deltas
	t.Run("stream text deltas", func(t *testing.T) {
		chunks, _ := tsgwStream(t, deltas, &provider.GenerateOptions{})
		var texts []string
		for _, c := range chunks {
			if c.Type == provider.ChunkTypeText {
				texts = append(texts, c.Text)
			}
		}
		last := chunks[len(chunks)-1]
		if strings.Join(texts, "|") != "Hello|, |World!" || last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonStop {
			t.Fatalf("texts = %v, chunks = %d, last = %+v", texts, len(chunks), last)
		}
		// TS finish usage is the raw {prompt_tokens, completion_tokens} passed through; Go decodes V4 usage
		// (inputTokens.total / outputTokens.total), so the V4 body is used and 10 / 20 asserted on Usage.
		if last.Usage == nil || last.Usage.InputTokens == nil || *last.Usage.InputTokens != 10 || last.Usage.OutputTokens == nil || *last.Usage.OutputTokens != 20 {
			t.Fatalf("usage = %+v", last.Usage)
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doStream > should preserve explicit mid-stream provider error metadata
	t.Run("preserve explicit mid-stream provider error metadata", func(t *testing.T) {
		chunks, _ := tsgwStream(t, tsgwSSE(`{"type":"text-delta","textDelta":"Partial output"}`,
			`{"type":"error","error":{"message":"Upstream provider overloaded","type":"provider_overloaded","statusCode":503,"isRetryable":true}}`), &provider.GenerateOptions{})
		if len(chunks) != 2 || chunks[0].Type != provider.ChunkTypeText || chunks[0].Text != "Partial output" || chunks[1].Type != provider.ChunkTypeError {
			t.Fatalf("chunks = %+v", chunks)
		}
		var se *providererrors.StreamProviderError
		if !errors.As(chunks[1].Err, &se) || se.Message != "Upstream provider overloaded" || se.Type != "provider_overloaded" || se.StatusCode == nil || *se.StatusCode != 503 || !se.IsRetryable {
			t.Fatalf("error = %#v", chunks[1].Err)
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doStream > should include o11y headers in the streaming request
	t.Run("o11y headers in the streaming request", func(t *testing.T) {
		t.Setenv("VERCEL_DEPLOYMENT_ID", "test-deployment")
		t.Setenv("VERCEL_ENV", "production")
		t.Setenv("VERCEL_REGION", "iad1")
		_, rt := tsgwStream(t, deltas, &provider.GenerateOptions{})
		h := rt.last(t).Header
		if h.Get("Ai-O11y-Deployment-Id") != "test-deployment" || h.Get("Ai-O11y-Environment") != "production" || h.Get("Ai-O11y-Region") != "iad1" {
			t.Fatalf("headers = %v", h)
		}
	})
}

func TestTSPortLanguageModelRawChunks(t *testing.T) {
	rawChunk := `{"type":"raw","rawValue":{"id":"test-chunk","object":"chat.completion.chunk","choices":[{"delta":{"content":"Hello"}}]}}`
	raw2 := `{"type":"raw","rawValue":{"id":"test-chunk-2","object":"chat.completion.chunk","choices":[{"delta":{"content":" world"}}]}}`
	types2 := func(cs []*provider.StreamChunk) string {
		var ts []string
		for _, c := range cs {
			ts = append(ts, string(c.Type))
		}
		return strings.Join(ts, ",")
	}
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > raw chunks filtering > should filter raw chunks based on includeRawChunks option
	t.Run("filter raw chunks", func(t *testing.T) {
		chunks, _ := tsgwStream(t, tsgwSSE(`{"type":"stream-start","warnings":[]}`, rawChunk, `{"type":"text-delta","textDelta":"Hello"}`, raw2,
			`{"type":"text-delta","textDelta":" world"}`, `{"type":"finish","finishReason":"stop","usage":{"inputTokens":{"total":10},"outputTokens":{"total":5}}}`),
			&provider.GenerateOptions{IncludeRawChunks: false})
		if got := types2(chunks); got != "stream-start,text,text,finish" || chunks[1].Text != "Hello" || chunks[2].Text != " world" || len(chunks[0].Warnings) != 0 {
			t.Fatalf("chunks = %s", got)
		}
		if u := chunks[3].Usage; u == nil || *u.InputTokens != 10 || *u.OutputTokens != 5 || chunks[3].FinishReason != types.FinishReasonStop {
			t.Fatalf("finish = %+v", chunks[3])
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > raw chunks filtering > should include raw chunks when includeRawChunks is true
	t.Run("include raw chunks", func(t *testing.T) {
		chunks, _ := tsgwStream(t, tsgwSSE(`{"type":"stream-start","warnings":[]}`, rawChunk, `{"type":"text-delta","textDelta":"Hello"}`,
			`{"type":"finish","finishReason":"stop","usage":{"inputTokens":{"total":10},"outputTokens":{"total":5}}}`), &provider.GenerateOptions{IncludeRawChunks: true})
		if got := types2(chunks); got != "stream-start,raw,text,finish" {
			t.Fatalf("chunks = %s", got)
		}
		b, _ := json.Marshal(chunks[1].Raw)
		if string(b) != `{"choices":[{"delta":{"content":"Hello"}}],"id":"test-chunk","object":"chat.completion.chunk"}` {
			t.Fatalf("raw = %s", b)
		}
	})
}

func TestTSPortLanguageModelTimestamps(t *testing.T) {
	const ts = "2023-12-07T10:30:00.000Z"
	meta := func(t *testing.T) []*provider.StreamChunk {
		chunks, _ := tsgwStream(t, tsgwSSE(`{"type":"stream-start","warnings":[]}`, `{"type":"response-metadata","id":"test-id","modelId":"test-model","timestamp":"`+ts+`"}`,
			`{"type":"text-delta","textDelta":"Hello"}`, `{"type":"finish","finishReason":"stop","usage":{"inputTokens":{"total":10},"outputTokens":{"total":5}}}`), &provider.GenerateOptions{})
		return chunks
	}
	check := func(t *testing.T, chunks []*provider.StreamChunk) {
		t.Helper()
		if len(chunks) != 4 || chunks[0].Type != provider.ChunkTypeStreamStart {
			t.Fatalf("chunks = %d", len(chunks))
		}
		rm := chunks[1].ResponseMetadata
		if chunks[1].Type != provider.ChunkTypeResponseMetadata || rm == nil || rm.ID != "test-id" || rm.ModelID != "test-model" || !rm.Timestamp.Equal(time.Date(2023, 12, 7, 10, 30, 0, 0, time.UTC)) {
			t.Fatalf("response-metadata = %+v", chunks[1])
		}
	}
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > timestamp conversion > should convert timestamp strings to Date objects in response-metadata chunks
	t.Run("convert timestamp strings", func(t *testing.T) { check(t, meta(t)) })
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > timestamp conversion > should not modify timestamp if it is already a Date object
	t.Run("timestamp already a Date", func(t *testing.T) {
		// A JS Date cannot cross the wire; the TS test serializes it to the same ISO string, so the input is the same
		// as the previous case and the assertion is that the timestamp is a time value.
		check(t, meta(t))
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > timestamp conversion > should only convert timestamps for response-metadata chunks, not other chunk types
	t.Run("only response-metadata chunks", func(t *testing.T) {
		chunks, _ := tsgwStream(t, tsgwSSE(`{"type":"stream-start","warnings":[]}`, `{"type":"text-delta","textDelta":"Hello","timestamp":"`+ts+`"}`,
			`{"type":"finish","finishReason":"stop","usage":{"inputTokens":{"total":10},"outputTokens":{"total":5}},"timestamp":"`+ts+`"}`), &provider.GenerateOptions{})
		// TS keeps the extra "timestamp" string property on both chunks; Go chunks have no such field, so that
		// assertion is not made. Asserted: the chunk sequence and that no response metadata is produced.
		if len(chunks) != 3 || chunks[1].Type != provider.ChunkTypeText || chunks[1].Text != "Hello" || chunks[2].Type != provider.ChunkTypeFinish || chunks[1].ResponseMetadata != nil || chunks[2].ResponseMetadata != nil {
			t.Fatalf("chunks = %+v", chunks)
		}
	})
}

func TestTSPortLanguageModelErrorHandling(t *testing.T) {
	call := func(t *testing.T, method string, rt *tsgwTransport) error {
		t.Helper()
		return tsgwCallErr(t, method, rt, context.Background())
	}
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doStream > Error handling > should not double-wrap existing Gateway errors
	t.Run("not double-wrap existing Gateway errors", func(t *testing.T) {
		existing := gatewayerrors.NewGatewayAuthenticationError("Already a Gateway error", 401, nil, "")
		err := call(t, "generate", &tsgwTransport{err: existing})
		var ae *gatewayerrors.GatewayAuthenticationError
		if !errors.As(err, &ae) || ae != existing || ae.Error() != "Already a Gateway error" {
			t.Fatalf("error = %T %v", err, err)
		}
	})
	network := func(t *testing.T, method string) {
		netErr := errors.New("Network connection failed")
		err := call(t, method, &tsgwTransport{err: netErr})
		var re *gatewayerrors.GatewayResponseError
		if !errors.As(err, &re) || re.Error() != "Invalid error response format: Gateway request failed: Network connection failed" || !errors.Is(re, netErr) {
			t.Fatalf("error = %T %v", err, err)
		}
	}
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doStream > Error handling > should handle network errors gracefully
	t.Run("network errors gracefully", func(t *testing.T) { network(t, "generate") })
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doStream > Error handling > should handle network errors gracefully in streaming
	t.Run("network errors gracefully in streaming", func(t *testing.T) { network(t, "stream") })
}

// tsgwCallErr makes one doGenerate or doStream call that must fail and returns the error.
func tsgwCallErr(t *testing.T, method string, rt *tsgwTransport, ctx context.Context) error {
	t.Helper()
	m := tsgwLM(t, rt)
	opts := &provider.GenerateOptions{Prompt: tsgwTestPrompt}
	var err error
	if method == "generate" {
		_, err = m.DoGenerate(ctx, opts)
	} else {
		_, err = m.DoStream(ctx, opts)
	}
	if err == nil {
		t.Fatal("expected an error")
	}
	return err
}

func TestTSPortLanguageModelCancellation(t *testing.T) {
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > %s cancellation > should preserve the original %s from fetch
	for _, method := range []string{"generate", "stream"} {
		for _, name := range []string{"AbortError", "TimeoutError"} {
			t.Run(method+"/"+name, func(t *testing.T) {
				// AbortError is context.Canceled and TimeoutError is context.DeadlineExceeded in Go.
				orig, ctx := error(context.Canceled), context.Background()
				cancelFn := func() {}
				if name == "TimeoutError" {
					orig = context.DeadlineExceeded
					c, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
					ctx, cancelFn = c, cancel
				} else {
					c, cancel := context.WithCancel(ctx)
					cancel()
					ctx = c
				}
				defer cancelFn()
				err := tsgwCallErr(t, method, &tsgwTransport{err: orig}, ctx)
				var ge interface{ GatewayErrorMarker() }
				if !errors.Is(err, orig) || errors.As(err, &ge) {
					t.Fatalf("error = %T %v, want the original %v unwrapped by a gateway error", err, err, orig)
				}
			})
		}
	}
}
