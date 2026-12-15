package bedrock

import (
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of amazon-bedrock-event-stream-response-handler.test.ts and
// amazon-bedrock-usage-raw.test.ts (streaming cases).
//
// TS calls createAmazonBedrockEventStreamResponseHandler(testSchema) directly with
// a mocked EventStreamCodec (vi.mock constructor), a custom zod schema and frames
// of arbitrary bytes. Go has no standalone handler: the same decisions are made
// inside DoStream's decoder and its fixed Converse stream schema. Each case is
// driven through DoStream with real binary frames (buildBedrockEventFrame);
// the TS success/failure result object becomes the stream chunks that the
// product emits for it, and the custom testSchema is replaced by Go's own
// stream schema (stated per case).

func tsChunkEvent(body string) []byte { return tsEventFrame("chunk", body) }

func TestTSPortEventStreamResponseHandler(t *testing.T) {
	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-response-handler.test.ts :: createEventSourceResponseHandler > throws EmptyResponseBodyError when response body is null
	t.Run("null body", func(t *testing.T) {
		// TS new Response(null). fetch gives a null body to a 204; a Go 200 with an empty
		// body is an empty stream, so the nearest input is status 204 (no content).
		f := &tsStreamFake{status: http.StatusNoContent}
		m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
		_, err := m.DoStream(t.Context(), tsStreamOpts())
		var empty *providererrors.EmptyResponseBodyError
		if !errors.As(err, &empty) {
			t.Fatalf("err = %v (%T)", err, err)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-response-handler.test.ts :: createEventSourceResponseHandler > successfully processes valid event stream data
	t.Run("valid event stream data", func(t *testing.T) {
		// TS decodes {headers: event/chunk, body: {content:'test message'}} and expects
		// {success:true, value:{chunk:{content}}, rawValue:{chunk:{content}}}. The
		// observable in Go is the raw chunk (includeRawChunks) carrying the wrapped value,
		// and the absence of an error chunk. 'chunk' is not a Converse event type, so the
		// Go schema passes it through like TS's testSchema accepts it.
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: tsChunkEvent(`{"content":"test message"}`)}, nil)
		opts := tsStreamOpts()
		opts.IncludeRawChunks = true
		chunks, err := tsDrain(t, m, opts)
		if err != nil {
			t.Fatal(err)
		}
		raws := tsChunksOfType(chunks, provider.ChunkTypeRaw)
		want := map[string]interface{}{"chunk": map[string]interface{}{"content": "test message"}}
		if len(raws) != 1 || !reflect.DeepEqual(raws[0].Raw, want) {
			t.Fatalf("raw chunks = %+v", raws)
		}
		if n := len(tsChunksOfType(chunks, provider.ChunkTypeError)); n != 0 {
			t.Fatalf("%d error chunks", n)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-response-handler.test.ts :: createEventSourceResponseHandler > handles invalid JSON data
	t.Run("invalid JSON data", func(t *testing.T) {
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: tsChunkEvent("invalid json")}, nil)
		chunks, err := tsDrain(t, m, tsStreamOpts())
		if err != nil {
			t.Fatal(err)
		}
		errs := tsChunksOfType(chunks, provider.ChunkTypeError)
		var perr *providererrors.JSONParseError
		if len(errs) != 1 || errs[0].Err == nil || !errors.As(errs[0].Err, &perr) {
			t.Fatalf("error chunks = %+v", errs)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-response-handler.test.ts :: createEventSourceResponseHandler > handles schema validation failures
	t.Run("schema validation failure", func(t *testing.T) {
		// TS validates {chunk:{invalid:'data'}} against its own testSchema. Go validates
		// against the Converse stream schema, which does not constrain 'chunk', so the
		// nearest input is a Converse event whose payload breaks the schema:
		// contentBlockDelta without contentBlockIndex and delta, body {invalid:'data'}.
		body := tsEventFrame("contentBlockDelta", `{"invalid":"data"}`)
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
		chunks, err := tsDrain(t, m, tsStreamOpts())
		if err != nil {
			t.Fatal(err)
		}
		errs := tsChunksOfType(chunks, provider.ChunkTypeError)
		var verr *providererrors.ValidationError
		if len(errs) != 1 || !errors.As(errs[0].Err, &verr) {
			t.Fatalf("error chunks = %+v", errs)
		}
	})

	// TS: packages/amazon-bedrock/src/amazon-bedrock-event-stream-response-handler.test.ts :: createEventSourceResponseHandler > surfaces event stream decoding failures
	t.Run("decoding failure", func(t *testing.T) {
		// TS frame: a 4-byte length prefix (6) and the payload [13, 14]; the mocked
		// codec throws Error('Invalid event stream frame') and read() rejects with that
		// exact error. Go cannot mock the codec; the same bytes are an invalid frame to the
		// product decoder, and the stream ends with the decoder's error (its text differs
		// from the mock's, so only that the error is returned by Next is asserted).
		frame := []byte{0, 0, 0, 6, 13, 14}
		m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: frame}, nil)
		_, err := tsDrain(t, m, tsStreamOpts())
		if err == nil || !strings.Contains(err.Error(), "invalid frame length 6") {
			t.Fatalf("err = %v", err)
		}
	})
}

const tsCompleteUsage = `{"inputTokens":13,"outputTokens":5,"totalTokens":18,"cacheReadInputTokens":3,"cacheWriteInputTokens":2,` +
	`"cacheDetails":[{"inputTokens":2,"ttl":"T5M","providerCacheMetadata":{"source":"provider"}}],"providerUsageMetadata":{"serverToolUsage":{}}}`

func tsUsageStream(t *testing.T, usage string) []*provider.StreamChunk {
	t.Helper()
	body := append(tsEventFrame("messageStop", `{"stopReason":"end_turn"}`), tsEventFrame("metadata", `{"metrics":{"latencyMs":1},"usage":`+usage+`}`)...)
	m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{body: body}, nil)
	chunks, err := tsDrain(t, m, tsStreamOpts())
	if err != nil {
		t.Fatal(err)
	}
	return chunks
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-usage-raw.test.ts :: AmazonBedrockChatLanguageModel raw usage > preserves complete raw usage through the event-stream parser
func TestTSPortUsageRawStream(t *testing.T) {
	fin := tsChunksOfType(tsUsageStream(t, tsCompleteUsage), provider.ChunkTypeFinish)
	if len(fin) != 1 {
		t.Fatalf("finish chunks = %d", len(fin))
	}
	u := fin[0].Usage
	var want map[string]interface{}
	if err := json.Unmarshal([]byte(tsCompleteUsage), &want); err != nil {
		t.Fatal(err)
	}
	var got map[string]interface{}
	raw, _ := json.Marshal(u.Raw)
	_ = json.Unmarshal(raw, &got)
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("raw usage = %s", raw)
	}
	i := func(p *int64) int64 {
		if p == nil {
			return -1
		}
		return *p
	}
	if i(u.InputTokens) != 18 || i(u.InputDetails.NoCacheTokens) != 13 || i(u.InputDetails.CacheReadTokens) != 3 || i(u.InputDetails.CacheWriteTokens) != 2 ||
		i(u.OutputTokens) != 5 || i(u.OutputDetails.TextTokens) != 5 || u.OutputDetails.ReasoningTokens != nil {
		t.Fatalf("usage = %+v in=%+v out=%+v", u, u.InputDetails, u.OutputDetails)
	}
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-usage-raw.test.ts :: AmazonBedrockChatLanguageModel raw usage > validates totalTokens in streaming usage
func TestTSPortUsageRawValidatesTotalTokens(t *testing.T) {
	bad := strings.Replace(tsCompleteUsage, `"totalTokens":18`, `"totalTokens":"18"`, 1)
	errs := tsChunksOfType(tsUsageStream(t, bad), provider.ChunkTypeError)
	if len(errs) == 0 {
		t.Fatal("no error chunk")
	}
	found := false
	for _, e := range errs {
		if e.Err != nil && strings.Contains(e.Err.Error(), "totalTokens") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no error mentions totalTokens: %+v", errs)
	}
}
