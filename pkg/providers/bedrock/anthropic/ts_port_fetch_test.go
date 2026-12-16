package anthropic

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts.
//
// TS createAmazonBedrockAnthropicFetch wraps fetch: it rewrites an event-stream
// response into SSE and a non-ok body into Anthropic error JSON. In Go the same two
// rewrites are the anthropic.Config hooks TransformStreamBody (body and headers) and
// TransformErrorBody (body), installed in provider.go. The stream cases call
// transformStreamBody with a response header that has the event-stream content type;
// the TS Response/ReadableStream becomes an io.Reader of real binary frames
// (encodeEventStreamMessage); the TS reader.read() loop becomes io.ReadAll (TS
// asserts the first read value or the concatenation of all reads, the same bytes).
// The error cases check the hook output and the request path through DoGenerate.

const tsEventStreamType = "application/vnd.amazon.eventstream"

func tsfRun(t *testing.T, frames ...[]byte) (string, http.Header) {
	t.Helper()
	h := http.Header{"Content-Type": {tsEventStreamType}}
	out := transformStreamBody(io.NopCloser(bytes.NewReader(bytes.Join(frames, nil))), h)
	data, err := io.ReadAll(out)
	if err != nil {
		t.Fatal(err)
	}
	return string(data), h
}

func tsfChunk(t *testing.T, payload string) []byte {
	return encodeEventStreamMessage(t, map[string]string{":message-type": "event", ":event-type": "chunk"}, []byte(payload))
}

func tsfBytesPayload(event string) string {
	return `{"bytes":"` + base64.StdEncoding.EncodeToString([]byte(event)) + `"}`
}

func tsfStop(t *testing.T) []byte {
	return encodeEventStreamMessage(t, map[string]string{":message-type": "event", ":event-type": "messageStop"}, []byte(`{}`))
}

type tsfFake struct {
	status int
	header http.Header
	body   string
}

func (f *tsfFake) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: f.status, Status: http.StatusText(f.status), Header: f.header, Body: io.NopCloser(strings.NewReader(f.body)), Request: req}, nil
}

// tsfErrorCall sends a request answered by a non-ok response and returns the
// transformed body (hook) and the error the model reports (full path).
func tsfErrorCall(t *testing.T, status int, contentType, body string) (map[string]interface{}, *providererrors.ProviderError) {
	t.Helper()
	var parsed map[string]interface{}
	if err := json.Unmarshal(transformErrorBody([]byte(body)), &parsed); err != nil {
		t.Fatalf("hook output is not JSON: %v", err)
	}
	f := &tsfFake{status: status, header: http.Header{"Content-Type": {contentType}}, body: body}
	p := New(Config{BaseURL: "https://bedrock-runtime.us-east-1.amazonaws.com", BearerToken: "t", HTTPClient: &http.Client{Transport: f}})
	m, err := p.LanguageModel("anthropic.claude-sonnet-4-5-20250929-v1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(context.Background(), &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v (%T)", err, err)
	}
	return parsed, pe
}

func TestTSPortAnthropicFetch(t *testing.T) {
	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should pass through non-streaming responses unchanged
	t.Run("non-streaming passes through", func(t *testing.T) {
		jsonBody := `{"id":"msg_123","content":[]}`
		h := http.Header{"Content-Type": {"application/json"}}
		out := transformStreamBody(io.NopCloser(strings.NewReader(jsonBody)), h)
		data, err := io.ReadAll(out)
		if err != nil || string(data) != jsonBody || h.Get("Content-Type") != "application/json" {
			t.Fatalf("body = %q header = %v err = %v", data, h, err)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should transform Bedrock event stream to SSE format
	t.Run("event stream to SSE", func(t *testing.T) {
		event := `{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello"}}`
		got, h := tsfRun(t, tsfChunk(t, tsfBytesPayload(event)))
		if h.Get("Content-Type") != "text/event-stream" || got != "data: "+event+"\n\n" {
			t.Fatalf("content-type = %q body = %q", h.Get("Content-Type"), got)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should handle messageStop event and emit [DONE]
	t.Run("messageStop emits DONE", func(t *testing.T) {
		if got, _ := tsfRun(t, tsfStop(t)); got != "data: [DONE]\n\n" {
			t.Fatalf("got %q", got)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should handle exception messages
	t.Run("exception messages", func(t *testing.T) {
		frame := encodeEventStreamMessage(t, map[string]string{":message-type": "exception", ":exception-type": "ThrottlingException"}, []byte(`{"message":"Rate limit exceeded"}`))
		got, _ := tsfRun(t, frame)
		// TS compares the exact string with the keys in the order type, message,
		// statusCode, isRetryable, data. Go writes the same object with its keys in
		// sorted order, so the assertion made is JSON equality of the data line; the
		// byte order of the keys is not asserted.
		if !strings.HasPrefix(got, "data: ") || !strings.HasSuffix(got, "\n\n") {
			t.Fatalf("got %q", got)
		}
		var parsed, want interface{}
		if err := json.Unmarshal([]byte(strings.TrimSuffix(strings.TrimPrefix(got, "data: "), "\n\n")), &parsed); err != nil {
			t.Fatal(err)
		}
		_ = json.Unmarshal([]byte(`{"type":"error","error":{"type":"ThrottlingException","message":"Rate limit exceeded","statusCode":429,"isRetryable":true,"data":{"message":"Rate limit exceeded"}}}`), &want)
		if !reflect.DeepEqual(parsed, want) {
			t.Fatalf("got %q", got)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should handle multiple events in sequence
	t.Run("multiple events", func(t *testing.T) {
		event1 := `{"type":"message_start","message":{"id":"msg_123"}}`
		event2 := `{"type":"content_block_delta","delta":{"text":"Hi"}}`
		got, _ := tsfRun(t, tsfChunk(t, tsfBytesPayload(event1)), tsfChunk(t, tsfBytesPayload(event2)), tsfStop(t))
		for _, want := range []string{"data: " + event1 + "\n\n", "data: " + event2 + "\n\n", "data: [DONE]\n\n"} {
			if !strings.Contains(got, want) {
				t.Fatalf("output %q missing %q", got, want)
			}
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should handle chunked event data spanning multiple network chunks
	t.Run("chunked event data", func(t *testing.T) {
		event := `{"type":"content_block_delta","delta":{"text":"Hello World"}}`
		frame := tsfChunk(t, tsfBytesPayload(event))
		mid := len(frame) / 2
		h := http.Header{"Content-Type": {tsEventStreamType}}
		out := transformStreamBody(io.NopCloser(io.MultiReader(bytes.NewReader(frame[:mid]), bytes.NewReader(frame[mid:]))), h)
		data, err := io.ReadAll(out)
		if err != nil || string(data) != "data: "+event+"\n\n" {
			t.Fatalf("got %q err %v", data, err)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should handle chunk events with missing bytes field
	t.Run("missing bytes field", func(t *testing.T) {
		payload := `{"someOtherField":"value"}`
		if got, _ := tsfRun(t, tsfChunk(t, payload)); got != "data: "+payload+"\n\n" {
			t.Fatalf("got %q", got)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should correctly decode multi-byte UTF-8 characters (emoji and non-Latin scripts)
	t.Run("multi-byte UTF-8", func(t *testing.T) {
		event := `{"type":"content_block_delta","delta":{"type":"text_delta","text":"Hello! 👋🌍 Привет 你好 مرحبا"}}`
		got, _ := tsfRun(t, tsfChunk(t, tsfBytesPayload(event)))
		if got != "data: "+event+"\n\n" {
			t.Fatalf("got %q", got)
		}
		for _, s := range []string{"👋", "🌍", "Привет", "你好", "مرحبا"} {
			if !strings.Contains(got, s) {
				t.Fatalf("%q missing from %q", s, got)
			}
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should transform Bedrock error with message into Anthropic error format
	t.Run("error with message", func(t *testing.T) {
		msg := "cache_control: Extra inputs are not permitted"
		parsed, pe := tsfErrorCall(t, 400, "application/json", `{"message":"`+msg+`"}`)
		want := map[string]interface{}{"type": "error", "error": map[string]interface{}{"type": "error", "message": msg}}
		if !reflect.DeepEqual(parsed, want) {
			t.Fatalf("hook output = %v", parsed)
		}
		// TS also asserts status 400 and statusText 'Bad Request' on the response; Go
		// shows the status through the reported error (the status text is not exposed).
		if pe.StatusCode != 400 || !strings.Contains(pe.Message, msg) {
			t.Fatalf("error = %+v", pe)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should transform Bedrock error with extra fields into Anthropic error format
	t.Run("error with extra fields", func(t *testing.T) {
		msg := "tools.0.custom.input_schema.type: Field required"
		parsed, pe := tsfErrorCall(t, 400, "application/json", `{"message":"`+msg+`","someOtherField":"value"}`)
		if e, _ := parsed["error"].(map[string]interface{}); e["message"] != msg {
			t.Fatalf("hook output = %v", parsed)
		}
		if !strings.Contains(pe.Message, msg) {
			t.Fatalf("error = %+v", pe)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should use raw text as message when Bedrock error has no message field
	t.Run("error without message field", func(t *testing.T) {
		body := `{"code":"ValidationException"}`
		parsed, pe := tsfErrorCall(t, 400, "application/json", body)
		if e, _ := parsed["error"].(map[string]interface{}); e["message"] != body {
			t.Fatalf("hook output = %v", parsed)
		}
		if !strings.Contains(pe.Message, body) {
			t.Fatalf("error = %+v", pe)
		}
	})

	// TS: packages/amazon-bedrock/src/anthropic/amazon-bedrock-anthropic-fetch.test.ts :: createAmazonBedrockAnthropicFetch > should use raw text as message when Bedrock error is not valid JSON
	t.Run("error not valid JSON", func(t *testing.T) {
		parsed, pe := tsfErrorCall(t, 500, "text/plain", "Internal Server Error")
		if e, _ := parsed["error"].(map[string]interface{}); e["message"] != "Internal Server Error" {
			t.Fatalf("hook output = %v", parsed)
		}
		if pe.StatusCode != 500 || !strings.Contains(pe.Message, "Internal Server Error") {
			t.Fatalf("error = %+v", pe)
		}
	})
}
