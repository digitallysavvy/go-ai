package ai_test

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"hash/crc32"
	"io"
	"net/http"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	"github.com/digitallysavvy/go-ai/pkg/providers/deepseek"
	"github.com/digitallysavvy/go-ai/pkg/providers/gateway"
	"github.com/digitallysavvy/go-ai/pkg/providers/groq"
	"github.com/digitallysavvy/go-ai/pkg/providers/huggingface"
	"github.com/digitallysavvy/go-ai/pkg/providers/moonshot"
	"github.com/digitallysavvy/go-ai/pkg/providers/openai"
	"github.com/digitallysavvy/go-ai/pkg/providers/xai"
)

// stream-provider-error.integration.test.ts. The TS test server is an
// in-memory http.RoundTripper that answers every request with the recorded
// stream body (no listener, no network).

type tsp9bStreamTransport struct {
	contentType string
	body        []byte
}

func (s tsp9bStreamTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.Body != nil {
		_, _ = io.Copy(io.Discard, r.Body)
		_ = r.Body.Close()
	}
	return &http.Response{
		StatusCode: http.StatusOK, Status: "200 OK",
		Header:  http.Header{"Content-Type": []string{s.contentType}},
		Body:    io.NopCloser(bytes.NewReader(s.body)),
		Request: r,
	}, nil
}

func tsp9bSSEClient(events ...string) *http.Client {
	var b bytes.Buffer
	for _, e := range events {
		b.WriteString("data: " + e + "\n\n")
	}
	return &http.Client{Transport: tsp9bStreamTransport{contentType: "text/event-stream", body: b.Bytes()}}
}

func tsp9bJSONText(t *testing.T, v interface{}) string {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// tsp9bBedrockExceptionFrame encodes one AWS event-stream exception message,
// as the TS createAmazonBedrockExceptionStream does with EventStreamCodec.
func tsp9bBedrockExceptionFrame(exceptionType string, body []byte) []byte {
	var headers bytes.Buffer
	for _, h := range [][2]string{{":message-type", "exception"}, {":exception-type", exceptionType}, {":content-type", "application/json"}} {
		headers.WriteByte(byte(len(h[0])))
		headers.WriteString(h[0])
		headers.WriteByte(7) // string
		_ = binary.Write(&headers, binary.BigEndian, uint16(len(h[1])))
		headers.WriteString(h[1])
	}
	total := 12 + headers.Len() + len(body) + 4
	var msg bytes.Buffer
	_ = binary.Write(&msg, binary.BigEndian, uint32(total))
	_ = binary.Write(&msg, binary.BigEndian, uint32(headers.Len()))
	_ = binary.Write(&msg, binary.BigEndian, crc32.ChecksumIEEE(msg.Bytes()))
	msg.Write(headers.Bytes())
	msg.Write(body)
	_ = binary.Write(&msg, binary.BigEndian, crc32.ChecksumIEEE(msg.Bytes()))
	return msg.Bytes()
}

type tsp9bWantStreamError struct {
	message     string
	errType     string
	code        interface{}
	statusCode  int
	isRetryable bool
	data        interface{}
}

// tsp9bExpectNormalizedProviderError is the TS expectNormalizedProviderError:
// the full stream has an error part whose error is a StreamProviderError
// with the expected fields, and OnError receives that same error.
func tsp9bExpectNormalizedProviderError(t *testing.T, model provider.LanguageModel, want tsp9bWantStreamError) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second) // watchdog
	defer cancel()
	var mu sync.Mutex
	var onErrorValue error
	result, err := ai.StreamText(ctx, ai.StreamTextOptions{
		Model: model, Prompt: "Test prompt",
		OnError: func(_ context.Context, err error) {
			mu.Lock()
			onErrorValue = err
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatalf("StreamText: %v", err)
	}
	stream := result.Stream()
	defer func() { _ = stream.Close() }()
	var errorPart *provider.StreamChunk
	for {
		chunk, err := stream.Next()
		if err != nil {
			break
		}
		if chunk.Type == provider.ChunkTypeError && errorPart == nil {
			c := *chunk
			errorPart = &c
		}
	}
	if ctx.Err() != nil {
		t.Fatal("watchdog: stream did not finish")
	}
	if errorPart == nil {
		t.Fatal("expected an error part")
	}
	var se *providererrors.StreamProviderError
	if !errors.As(errorPart.Err, &se) {
		t.Fatalf("error part error = %T %v, want *StreamProviderError", errorPart.Err, errorPart.Err)
	}
	status := -1
	if se.StatusCode != nil {
		status = *se.StatusCode
	}
	wantData := want.data
	if raw, err := json.Marshal(want.data); err == nil {
		_ = json.Unmarshal(raw, &wantData)
	}
	gotData := se.Data
	if raw, err := json.Marshal(se.Data); err == nil {
		_ = json.Unmarshal(raw, &gotData)
	}
	if se.Message != want.message || se.Type != want.errType || !reflect.DeepEqual(se.Code, want.code) ||
		status != want.statusCode || se.IsRetryable != want.isRetryable || !reflect.DeepEqual(gotData, wantData) {
		t.Fatalf("got message=%q type=%q code=%#v status=%d retryable=%v data=%#v\nwant message=%q type=%q code=%#v status=%d retryable=%v data=%#v",
			se.Message, se.Type, se.Code, status, se.IsRetryable, gotData,
			want.message, want.errType, want.code, want.statusCode, want.isRetryable, wantData)
	}
	mu.Lock()
	defer mu.Unlock()
	if onErrorValue != errorPart.Err {
		t.Fatalf("OnError value %v (%T) is not the error part's error %v (%T)", onErrorValue, onErrorValue, errorPart.Err, errorPart.Err)
	}
}

func tsp9bModel(t *testing.T, m provider.LanguageModel, err error) provider.LanguageModel {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func TestTSPortCore9b_StreamProviderErrorIntegration(t *testing.T) {
	const key = "test-api-key"
	m := tsp9bM

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual Gateway mid-stream error once for callbacks and consumers
	t.Run("gateway", func(t *testing.T) {
		data := m("message", "Upstream provider overloaded", "type", "provider_overloaded", "code", "upstream_overloaded", "statusCode", 503, "isRetryable", true)
		client := tsp9bSSEClient(
			tsp9bJSONText(t, m("type", "stream-start", "warnings", []interface{}{})),
			tsp9bJSONText(t, m("type", "text-start", "id", "text-1")),
			tsp9bJSONText(t, m("type", "text-delta", "id", "text-1", "delta", "Partial output")),
			tsp9bJSONText(t, m("type", "error", "error", data)),
		)
		p, err := gateway.New(gateway.Config{APIKey: key, BaseURL: "https://api.test.com", HTTPClient: client})
		if err != nil {
			t.Fatal(err)
		}
		model, err := p.LanguageModel("test-model")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "Upstream provider overloaded", errType: "provider_overloaded", code: "upstream_overloaded", statusCode: 503, isRetryable: true, data: data,
		})
	})

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual Amazon Bedrock modeled exception with its documented metadata
	t.Run("amazon bedrock", func(t *testing.T) {
		details := m("message", "The model stream failed", "originalStatusCode", 503, "originalMessage", "Upstream service unavailable")
		body := []byte(tsp9bJSONText(t, details))
		client := &http.Client{Transport: tsp9bStreamTransport{contentType: "application/vnd.amazon.eventstream", body: tsp9bBedrockExceptionFrame("modelStreamErrorException", body)}}
		p := bedrock.New(bedrock.Config{AWSAccessKeyID: "AKIAIOSFODNN7EXAMPLE", AWSSecretAccessKey: "FAKEsecretFAKEsecret", Region: "us-east-1", BaseURL: "https://api.test.com/bedrock", HTTPClient: client})
		model, err := p.LanguageModel("anthropic.claude-3-haiku-20240307-v1:0")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "The model stream failed", errType: "modelStreamErrorException", statusCode: 424, isRetryable: true,
			data: m("modelStreamErrorException", details),
		})
	})

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual Hugging Face Responses error event without merging type and code
	t.Run("hugging face responses", func(t *testing.T) {
		data := m("type", "error", "code", "503", "message", "Service unavailable", "param", nil, "sequence_number", 1)
		p := huggingface.New(huggingface.Config{APIKey: key, BaseURL: "https://api.test.com/huggingface", HTTPClient: tsp9bSSEClient(tsp9bJSONText(t, data))})
		model, err := p.ResponsesModel("test-model")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "Service unavailable", errType: "error", code: "503", statusCode: 503, isRetryable: true, data: data,
		})
	})

	openAIEvents := func(t *testing.T, id string, data map[string]interface{}) *http.Client {
		return tsp9bSSEClient(
			tsp9bJSONText(t, m("type", "response.created", "sequence_number", 0, "response", m("id", id, "created_at", 1741269019, "model", "gpt-4o-mini", "service_tier", nil))),
			tsp9bJSONText(t, m("type", "response.output_item.added", "sequence_number", 1, "output_index", 0, "item", m("id", "msg_test", "type", "message"))),
			tsp9bJSONText(t, data),
		)
	}

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual OpenAI Responses rate-limit event with provider-owned metadata
	t.Run("openai responses rate limit", func(t *testing.T) {
		data := m("type", "error", "sequence_number", 2, "code", "rate_limit_exceeded", "message", "Rate limit reached", "param", nil)
		p := openai.New(openai.Config{APIKey: key, BaseURL: "https://api.test.com/openai/v1", HTTPClient: openAIEvents(t, "resp_test", data)})
		model, err := p.ResponsesModel("gpt-4o-mini")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "Rate limit reached", errType: "error", code: "rate_limit_exceeded", statusCode: 429, isRetryable: true, data: data,
		})
	})

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > exposes OpenAI insufficient quota as non-retryable to callbacks and consumers
	t.Run("openai insufficient quota", func(t *testing.T) {
		data := m("type", "error", "sequence_number", 2, "code", "insufficient_quota", "message", "You exceeded your current quota.", "param", nil)
		p := openai.New(openai.Config{APIKey: key, BaseURL: "https://api.test.com/openai/v1", HTTPClient: openAIEvents(t, "resp_quota", data)})
		model, err := p.ResponsesModel("gpt-4o-mini")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "You exceeded your current quota.", errType: "error", code: "insufficient_quota", statusCode: 429, isRetryable: false, data: data,
		})
	})

	partialChunk := func(t *testing.T) string {
		return tsp9bJSONText(t, m("id", "chatcmpl-test", "choices", []interface{}{m("delta", m("role", "assistant", "content", "Partial output"), "finish_reason", nil)}))
	}

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual DeepSeek rate-limit event with provider-owned metadata
	t.Run("deepseek", func(t *testing.T) {
		data := m("error", m("message", "Rate limit reached", "type", "rate_limit_error", "code", "rate_limit_exceeded"))
		p := deepseek.New(deepseek.Config{APIKey: key, BaseURL: "https://api.test.com/deepseek", HTTPClient: tsp9bSSEClient(partialChunk(t), tsp9bJSONText(t, data), "[DONE]")})
		model, err := p.LanguageModel("deepseek-chat")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "Rate limit reached", errType: "rate_limit_error", code: "rate_limit_exceeded", statusCode: 429, isRetryable: true, data: data,
		})
	})

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual Moonshot AI server event with provider-owned metadata
	t.Run("moonshot", func(t *testing.T) {
		data := m("error", m("message", "Internal server error", "type", "server_error"))
		p := moonshot.New(moonshot.Config{APIKey: key, BaseURL: "https://api.test.com/moonshot/v1", HTTPClient: tsp9bSSEClient(partialChunk(t), tsp9bJSONText(t, data), "[DONE]")})
		model, err := p.LanguageModel("kimi-k3")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "Internal server error", errType: "server_error", statusCode: 500, isRetryable: true, data: data,
		})
	})

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual Groq rate-limit event with provider-owned metadata
	t.Run("groq", func(t *testing.T) {
		data := m("error", m("message", "Rate limit reached", "type", "rate_limit_error"))
		p := groq.New(groq.Config{APIKey: key, BaseURL: "https://api.test.com/groq/v1", HTTPClient: tsp9bSSEClient(tsp9bJSONText(t, data), "[DONE]")})
		model, err := p.LanguageModel("llama-3.3-70b-versatile")
		tsp9bExpectNormalizedProviderError(t, tsp9bModel(t, model, err), tsp9bWantStreamError{
			message: "Rate limit reached", errType: "rate_limit_error", statusCode: 429, isRetryable: true, data: data,
		})
	})

	// TS: packages/ai/src/generate-text/stream-provider-error.integration.test.ts :: stream provider error integration > normalizes an actual xAI response.failed event with provider-owned metadata
	t.Run("xai responses", func(t *testing.T) {
		data := m("type", "response.failed", "response", m("error", m("code", "server_error", "message", "Internal server error"), "incomplete_details", nil, "usage", nil))
		client := tsp9bSSEClient(
			tsp9bJSONText(t, m("type", "response.created", "response", m("id", "resp_test", "object", "response", "model", "grok-4-fast-non-reasoning", "output", []interface{}{}))),
			tsp9bJSONText(t, data), "[DONE]")
		p := xai.New(xai.Config{APIKey: key, BaseURL: "https://api.test.com/xai/v1", HTTPClient: client})
		tsp9bExpectNormalizedProviderError(t, xai.NewResponsesLanguageModel(p, "grok-4-fast-non-reasoning"), tsp9bWantStreamError{
			message: "Internal server error", errType: "response.failed", code: "server_error", statusCode: 500, isRetryable: true, data: data,
		})
	})
}

func tsp9bM(v ...interface{}) map[string]interface{} {
	out := map[string]interface{}{}
	for i := 0; i+1 < len(v); i += 2 {
		out[v[i].(string)] = v[i+1]
	}
	return out
}
