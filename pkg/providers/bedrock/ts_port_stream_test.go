package bedrock

import (
	"bytes"
	"context"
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

// Ports of packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-event-stream.test.ts,
// amazon-bedrock-event-stream-response-handler.test.ts and the streaming cases of
// amazon-bedrock-chat-language-model.test.ts / amazon-bedrock-usage-raw.test.ts.
//
// TS builds frames with the smithy EventStreamCodec and a fetch that returns a
// Response over a ReadableStream. Go builds the same binary frames with
// buildBedrockEventFrame (the package's event-stream fixture) and serves them
// through an in-memory http.RoundTripper; no listener is used. Differences
// common to all cases: a rejected stream is the error returned by Next (TS: the
// reader rejects); stream parts are provider.StreamChunk values.

// tsStreamFake is an in-memory fetch: it records the request and answers with
// the configured status, headers and body.
type tsStreamFake struct {
	status  int
	header  http.Header
	body    []byte
	req     *http.Request
	reqBody []byte
	// respond, when set, answers the request instead of header/body (route-dependent fetch).
	respond func(*http.Request) (header http.Header, body []byte)
}

func (f *tsStreamFake) RoundTrip(req *http.Request) (*http.Response, error) {
	f.req = req
	if req.Body != nil {
		f.reqBody, _ = io.ReadAll(req.Body)
	}
	status := f.status
	if status == 0 {
		status = 200
	}
	h, body := f.header, f.body
	if f.respond != nil {
		h, body = f.respond(req)
	}
	if h == nil {
		h = http.Header{"Content-Type": {"application/vnd.amazon.eventstream"}}
	}
	return &http.Response{StatusCode: status, Status: http.StatusText(status), Header: h, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
}

func tsStreamModelWith(t *testing.T, modelID string, f *tsStreamFake, mutate func(*Config)) *LanguageModel {
	t.Helper()
	t.Setenv("AWS_BEARER_TOKEN_BEDROCK", "")
	cfg := tsfSigV4Config()
	cfg.HTTPClient = &http.Client{Transport: f}
	if mutate != nil {
		mutate(&cfg)
	}
	m, err := New(cfg).LanguageModel(modelID)
	if err != nil {
		t.Fatal(err)
	}
	return m.(*LanguageModel)
}

// tsEventFrame is TS createEvent: an event frame with the given event type.
func tsEventFrame(eventType, data string) []byte {
	return buildBedrockEventFrame(map[string]string{":message-type": "event", ":event-type": eventType}, []byte(data))
}

func tsStreamOpts() *provider.GenerateOptions {
	return &provider.GenerateOptions{Prompt: types.Prompt{Text: "Hello"}}
}

// tsDrain reads a stream to its end and returns the chunks and the error that
// ended it (nil at a clean end).
func tsDrain(t *testing.T, m *LanguageModel, opts *provider.GenerateOptions) ([]*provider.StreamChunk, error) {
	t.Helper()
	s, err := m.DoStream(context.Background(), opts)
	if err != nil {
		t.Fatalf("DoStream: %v", err)
	}
	defer s.Close() //nolint:errcheck
	var out []*provider.StreamChunk
	for {
		c, err := s.Next()
		if errors.Is(err, io.EOF) {
			return out, nil
		}
		if err != nil {
			return out, err
		}
		out = append(out, c)
	}
}

func tsChunksOfType(chunks []*provider.StreamChunk, ty provider.ChunkType) []*provider.StreamChunk {
	var out []*provider.StreamChunk
	for _, c := range chunks {
		if c.Type == ty {
			out = append(out, c)
		}
	}
	return out
}

func tsJSONEqual(t *testing.T, got json.RawMessage, want string) {
	t.Helper()
	var g, w interface{}
	if err := json.Unmarshal(got, &g); err != nil {
		t.Fatalf("got %q: %v", got, err)
	}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(g, w) {
		t.Fatalf("got %s, want %s", got, want)
	}
}

const tsClaudeHaiku = "anthropic.claude-3-haiku-20240307-v1:0"

func TestTSPortEventStreamModel(t *testing.T) {
	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-event-stream.test.ts :: AmazonBedrockChatLanguageModel doStream > surfaces event stream decoding failures
	t.Run("surfaces event stream decoding failures", func(t *testing.T) {
		corrupted := tsEventFrame("contentBlockDelta", "corrupted")
		corrupted[len(corrupted)-1] ^= 0xff
		body := append(append([]byte{}, corrupted...), tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"later"}}`)...)
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
		chunks, err := tsDrain(t, m, tsStreamOpts())
		// TS expects the rejection text 'The message checksum' (the smithy codec's
		// wording); the Go decoder reports "message CRC mismatch", so the assertion
		// made is that the stream rejects with a checksum error and the later frame
		// is never delivered.
		if err == nil || !strings.Contains(err.Error(), "message CRC mismatch") {
			t.Fatalf("err = %v", err)
		}
		if n := len(tsChunksOfType(chunks, provider.ChunkTypeText)); n != 0 {
			t.Fatalf("%d text chunks delivered after the corrupted frame", n)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-event-stream.test.ts :: AmazonBedrockChatLanguageModel doStream > rejects a truncated event stream frame at EOF
	t.Run("rejects a truncated frame at EOF", func(t *testing.T) {
		text := tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"partial result"}}`)
		stop := tsEventFrame("messageStop", `{"stopReason":"end_turn"}`)
		body := append(append([]byte{}, text...), stop[:len(stop)-1]...)
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
		_, err := tsDrain(t, m, tsStreamOpts())
		if err == nil || !strings.Contains(err.Error(), "Incomplete Amazon Bedrock event-stream frame") {
			t.Fatalf("err = %v", err)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-event-stream.test.ts :: AmazonBedrockChatLanguageModel doStream > reports interruption at a complete frame boundary without messageStop
	t.Run("interruption at a frame boundary", func(t *testing.T) {
		body := tsEventFrame("contentBlockDelta", `{"contentBlockIndex":0,"delta":{"text":"complete frame"}}`)
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
		chunks, err := tsDrain(t, m, tsStreamOpts())
		if err != nil {
			t.Fatal(err)
		}
		var sawText bool
		for _, c := range chunks {
			if c.Type == provider.ChunkTypeText && c.Text == "complete frame" {
				sawText = true
			}
		}
		last := chunks[len(chunks)-1]
		if !sawText || last.Type != provider.ChunkTypeFinish || last.FinishReason != types.FinishReasonInterrupted {
			t.Fatalf("sawText=%v last=%+v", sawText, last)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-event-stream.test.ts :: AmazonBedrockChatLanguageModel doStream > surfaces $exceptionType frames as stream errors
	t.Run("surfaces exception frames as stream errors", func(t *testing.T) {
		for _, tc := range []struct {
			exceptionType string
			statusCode    int
			isRetryable   bool
		}{
			{"internalServerException", 500, true},
			{"modelStreamErrorException", 424, true},
			{"serviceUnavailableException", 503, true},
			{"throttlingException", 429, true},
			{"validationException", 400, false},
		} {
			t.Run(tc.exceptionType, func(t *testing.T) {
				message := "Modeled exception: " + tc.exceptionType
				frame := buildBedrockEventFrame(map[string]string{
					":message-type": "exception", ":exception-type": tc.exceptionType, ":content-type": "application/json",
				}, []byte(`{"message":"`+message+`"}`))
				m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: frame}, nil)
				chunks, err := tsDrain(t, m, tsStreamOpts())
				if err != nil {
					t.Fatal(err)
				}
				if len(chunks) < 2 {
					t.Fatalf("chunks = %v", chunks)
				}
				errPart, fin := chunks[len(chunks)-2], chunks[len(chunks)-1]
				var spe *providererrors.StreamProviderError
				if errPart.Type != provider.ChunkTypeError || !errors.As(errPart.Err, &spe) {
					t.Fatalf("second to last chunk = %+v", errPart)
				}
				if spe.Message != message || spe.Type != tc.exceptionType || spe.StatusCode == nil || *spe.StatusCode != tc.statusCode || spe.IsRetryable != tc.isRetryable {
					t.Fatalf("error = %+v", spe)
				}
				// data: { [exceptionType]: exception }
				wantData := map[string]interface{}{tc.exceptionType: map[string]interface{}{"message": message}}
				if !reflect.DeepEqual(spe.Data, wantData) {
					t.Fatalf("data = %#v, want %#v", spe.Data, wantData)
				}
				if fin.Type != provider.ChunkTypeFinish || fin.FinishReason != types.FinishReasonError {
					t.Fatalf("last chunk = %+v", fin)
				}
			})
		}
	})

	redacted := func(index int, payload string) []byte {
		return tsEventFrame("contentBlockDelta", `{"contentBlockIndex":`+string(rune('0'+index))+`,"delta":{"reasoningContent":{"redactedContent":"`+payload+`"}}}`)
	}
	stop := func(index int) []byte {
		return tsEventFrame("contentBlockStop", `{"contentBlockIndex":`+string(rune('0'+index))+`}`)
	}
	cat := func(parts ...[]byte) []byte { return bytes.Join(parts, nil) }
	both := func(v string) string {
		return `{"amazonBedrock":{"redactedContent":"` + v + `"},"bedrock":{"redactedContent":"` + v + `"}}`
	}

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-event-stream.test.ts :: AmazonBedrockChatLanguageModel doStream > streams reasoning redacted as `redactedContent` for replay
	t.Run("redacted reasoning for replay", func(t *testing.T) {
		body := cat(
			redacted(0, "encrypted-reasoning-"), redacted(0, "payload"), stop(0),
			tsEventFrame("contentBlockDelta", `{"contentBlockIndex":1,"delta":{"text":"The answer is 42."}}`), stop(1),
			tsEventFrame("messageStop", `{"stopReason":"end_turn"}`),
		)
		m := tsStreamModelWith(t, "us.openai.gpt-5.6-luna", &tsStreamFake{body: body}, nil)
		chunks, err := tsDrain(t, m, tsStreamOpts())
		if err != nil {
			t.Fatal(err)
		}
		if e := tsChunksOfType(chunks, provider.ChunkTypeError); len(e) != 0 {
			t.Fatalf("error chunks: %+v", e)
		}
		starts := tsChunksOfType(chunks, provider.ChunkTypeReasoningStart)
		ends := tsChunksOfType(chunks, provider.ChunkTypeReasoningEnd)
		if len(starts) != 1 || starts[0].ID != "0" || len(ends) != 1 || ends[0].ID != "0" {
			t.Fatalf("starts=%+v ends=%+v", starts, ends)
		}
		tsJSONEqual(t, ends[0].ProviderMetadata, both("encrypted-reasoning-payload"))
		var sawText bool
		for _, c := range chunks {
			if c.Type == provider.ChunkTypeText && c.Text == "The answer is 42." {
				sawText = true
			}
		}
		if !sawText {
			t.Fatal("no text-delta 'The answer is 42.'")
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model-event-stream.test.ts :: AmazonBedrockChatLanguageModel doStream > keeps multiple redacted reasoning blocks separate
	t.Run("multiple redacted reasoning blocks", func(t *testing.T) {
		body := cat(
			redacted(0, "first-payload"), stop(0),
			redacted(1, "second-payload"), stop(1),
			tsEventFrame("contentBlockDelta", `{"contentBlockIndex":2,"delta":{"text":"The answer is 42."}}`), stop(2),
			tsEventFrame("messageStop", `{"stopReason":"end_turn"}`),
		)
		m := tsStreamModelWith(t, "us.openai.gpt-5.6-luna", &tsStreamFake{body: body}, nil)
		chunks, err := tsDrain(t, m, tsStreamOpts())
		if err != nil {
			t.Fatal(err)
		}
		if e := tsChunksOfType(chunks, provider.ChunkTypeError); len(e) != 0 {
			t.Fatalf("error chunks: %+v", e)
		}
		ends := tsChunksOfType(chunks, provider.ChunkTypeReasoningEnd)
		if len(ends) != 2 || ends[0].ID != "0" || ends[1].ID != "1" {
			t.Fatalf("ends = %+v", ends)
		}
		tsJSONEqual(t, ends[0].ProviderMetadata, both("first-payload"))
		tsJSONEqual(t, ends[1].ProviderMetadata, both("second-payload"))
	})
}
