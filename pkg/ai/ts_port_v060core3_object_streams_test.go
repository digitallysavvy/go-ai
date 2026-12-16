package ai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Go StreamObject is not lazy: it returns once the stream finished, so the TS
// stream facets are the recorded parts on the result (FullStream, TextStream,
// ElementStream, ToTextStreamResponse, PipeTextStreamToResponse), and
// OnStreamPart delivers each part as it happens.

// v060c3HelloFinish is TS createTestModel's finish part: stop, usage 3/10,
// provider metadata testProvider.testKey.
func v060c3HelloChunks() []provider.StreamChunk {
	chunks := core23HelloChunks()
	chunks[len(chunks)-1].ProviderMetadata = json.RawMessage(`{"testProvider":{"testKey":"testValue"}}`)
	return chunks
}

var v060c3HelloText = []string{"{ ", `"content": "Hello, `, "world", `!"`, " }"}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.fullStream > should send full stream data
func TestV060Core3StreamObjectFullStream(t *testing.T) {
	var live []ObjectStreamPart
	var mu sync.Mutex
	res, err := core23StreamObj(t, core23StreamModel(nil, v060c3HelloChunks()...), func(o *StreamObjectOptions) {
		o.OnStreamPart = func(p ObjectStreamPart) { mu.Lock(); live = append(live, p); mu.Unlock() }
	})
	if err != nil {
		t.Fatal(err)
	}
	obj := func(o interface{}) ObjectStreamPart { return ObjectStreamPart{Type: ObjectStreamPartObject, Object: o} }
	delta := func(d string) ObjectStreamPart {
		return ObjectStreamPart{Type: ObjectStreamPartTextDelta, TextDelta: d}
	}
	want := []ObjectStreamPart{
		obj(map[string]interface{}{}), delta("{ "),
		obj(map[string]interface{}{"content": "Hello, "}), delta(`"content": "Hello, `),
		obj(map[string]interface{}{"content": "Hello, world"}), delta("world"),
		obj(map[string]interface{}{"content": "Hello, world!"}), delta(`!"`),
		delta(" }"),
	}
	got := res.FullStream()
	if len(got) != len(want)+1 {
		t.Fatalf("full stream has %d parts, want %d: %#v", len(got), len(want)+1, got)
	}
	if !reflect.DeepEqual(got[:len(want)], want) {
		t.Fatalf("full stream = %#v, want %#v", got[:len(want)], want)
	}
	fin := got[len(want)]
	if fin.Type != ObjectStreamPartFinish || fin.FinishReason != types.FinishReasonStop ||
		!reflect.DeepEqual(fin.Usage, *usage(3, 10)) ||
		!reflect.DeepEqual(fin.ProviderMetadata, map[string]interface{}{"testProvider": map[string]interface{}{"testKey": "testValue"}}) ||
		fin.Response.ID != "id-0" || fin.Response.ModelID != "mock-model-id" || !fin.Response.Timestamp.Equal(time.UnixMilli(0)) {
		t.Fatalf("finish part = %#v", fin)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(live, got) {
		t.Fatalf("OnStreamPart got %#v, want the recorded parts", live)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.textStream > should send text stream
func TestV060Core3StreamObjectTextStream(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, v060c3HelloChunks()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.TextStream(); !reflect.DeepEqual(got, v060c3HelloText) {
		t.Fatalf("textStream = %q, want %q", got, v060c3HelloText)
	}
	if _, err := res.ElementStream(); err == nil {
		t.Fatal("elementStream in object mode: want an error (TS UnsupportedFunctionalityError)")
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.toTextStreamResponse > should create a Response with a text stream
func TestV060Core3StreamObjectToTextStreamResponse(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, v060c3HelloChunks()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	resp, err := res.ToTextStreamResponse(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "text/plain; charset=utf-8" {
		t.Fatalf("status %d content-type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	// The TS assertion is on the decoded chunks; a Go body is one byte
	// stream, so its text is the chunks joined.
	if string(body) != strings.Join(v060c3HelloText, "") {
		t.Fatalf("body = %q", body)
	}
}

// v060c3ResponseWriter records each Write (TS createMockServerResponse
// getDecodedChunks).
type v060c3ResponseWriter struct {
	header http.Header
	status int
	writes []string
}

func (w *v060c3ResponseWriter) Header() http.Header    { return w.header }
func (w *v060c3ResponseWriter) WriteHeader(status int) { w.status = status }
func (w *v060c3ResponseWriter) Write(p []byte) (int, error) {
	w.writes = append(w.writes, string(p))
	return len(p), nil
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.pipeTextStreamToResponse > should write text deltas to a Node.js response-like object
func TestV060Core3StreamObjectPipeTextStreamToResponse(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, v060c3HelloChunks()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	w := &v060c3ResponseWriter{header: http.Header{}}
	if err := res.PipeTextStreamToResponse(context.Background(), w, nil); err != nil {
		t.Fatal(err)
	}
	if w.status != 200 || !reflect.DeepEqual(w.header, http.Header{"Content-Type": {"text/plain; charset=utf-8"}}) {
		t.Fatalf("status %d headers %v", w.status, w.header)
	}
	if !reflect.DeepEqual(w.writes, v060c3HelloText) {
		t.Fatalf("chunks = %q, want %q", w.writes, v060c3HelloText)
	}
}

func v060c3ArrayResult(t *testing.T, deltas ...string) *GenerateObjectResult {
	t.Helper()
	_, res, _ := core23ArrayRun(t, deltas...)
	return res
}

func TestV060Core3StreamObjectArrayStreams(t *testing.T) {
	three := []interface{}{core23El("element 1"), core23El("element 2"), core23El("element 3")}
	two := []interface{}{core23El("element 1"), core23El("element 2")}
	oneChunk := `{"elements":[{"content":"element 1"},{"content":"element 2"}]}`

	// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 3 elements > should stream only complete objects in textStream
	t.Run("array with 3 elements textStream", func(t *testing.T) {
		want := []string{"[", `{"content":"element 1"}`, `,{"content":"element 2"}`, `,{"content":"element 3"}]`}
		if got := v060c3ArrayResult(t, core23Array3()...).TextStream(); !reflect.DeepEqual(got, want) {
			t.Fatalf("textStream = %q, want %q", got, want)
		}
	})
	// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 3 elements > should stream elements individually in elementStream
	t.Run("array with 3 elements elementStream", func(t *testing.T) {
		got, err := v060c3ArrayResult(t, core23Array3()...).ElementStream()
		if err != nil || !reflect.DeepEqual(got, three) {
			t.Fatalf("elementStream = %#v (%v), want %#v", got, err, three)
		}
	})
	// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 2 elements streamed in 1 chunk > should stream only complete objects in textStream
	t.Run("array with 2 elements in 1 chunk textStream", func(t *testing.T) {
		want := []string{`[{"content":"element 1"},{"content":"element 2"}]`}
		if got := v060c3ArrayResult(t, oneChunk).TextStream(); !reflect.DeepEqual(got, want) {
			t.Fatalf("textStream = %q, want %q", got, want)
		}
	})
	// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 2 elements streamed in 1 chunk > should stream elements individually in elementStream
	t.Run("array with 2 elements in 1 chunk elementStream", func(t *testing.T) {
		got, err := v060c3ArrayResult(t, oneChunk).ElementStream()
		if err != nil || !reflect.DeepEqual(got, two) {
			t.Fatalf("elementStream = %#v (%v), want %#v", got, err, two)
		}
	})
}

// TestV060Core3StreamObjectArrayReparseTextStream: the reparsing path (an
// envelope the incremental parser does not take) gives the same text deltas
// (TS arrayOutputStrategy.validatePartialResult).
func TestV060Core3StreamObjectArrayReparseTextStream(t *testing.T) {
	// A key before "elements" makes the incremental parser fall back.
	res := v060c3ArrayResult(t, `{"note":"x","elements":[`, `{"content":"element 1"},`, `{"content":"element 2"}`, `]}`)
	want := []string{"[", `{"content":"element 1"}`, `,{"content":"element 2"}]`}
	if got := res.TextStream(); !reflect.DeepEqual(got, want) {
		t.Fatalf("textStream = %q, want %q", got, want)
	}
}

// TestV060Core3StreamObjectErrorPart: an error part is in the full stream,
// and OnStreamPart sees it although StreamObject then returns the error.
func TestV060Core3StreamObjectErrorPart(t *testing.T) {
	boom := provider.StreamChunk{Type: provider.ChunkTypeError, Text: "test error"}
	var parts []ObjectStreamPart
	_, err := core23StreamObj(t, core23StreamModel(nil, boom, finishChunk()), func(o *StreamObjectOptions) {
		o.OnStreamPart = func(p ObjectStreamPart) { parts = append(parts, p) }
	})
	if err == nil {
		t.Fatal("want the stream error")
	}
	if len(parts) != 2 || parts[0].Type != ObjectStreamPartError || parts[0].Error == nil || parts[1].Type != ObjectStreamPartFinish || parts[1].FinishReason != types.FinishReasonError {
		t.Fatalf("parts = %#v, want error then finish(error)", parts)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > result.toJsonResponse > should return JSON response
func TestV060Core3GenerateObjectToJSONResponse(t *testing.T) {
	model := &testutil.MockLanguageModel{StructuredSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: `{ "content": "Hello, world!" }`, FinishReason: types.FinishReasonStop}, nil
		}}
	res, err := GenerateObject(context.Background(), GenerateObjectOptions{Model: model, Schema: core23ContentSchema(), Prompt: "prompt"})
	if err != nil {
		t.Fatal(err)
	}
	resp, err := res.ToJSONResponse(nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != 200 || resp.Header.Get("Content-Type") != "application/json; charset=utf-8" {
		t.Fatalf("status %d content-type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	body, _ := io.ReadAll(resp.Body)
	if string(body) != `{"content":"Hello, world!"}` {
		t.Fatalf("body = %s", body)
	}
	// Init overrides (TS prepareHeaders: given headers win).
	resp, _ = res.ToJSONResponse(&TextStreamResponseInit{Status: 201, Headers: map[string]string{"content-type": "application/vnd.test+json", "x-test": "1"}})
	if resp.StatusCode != 201 || resp.Header.Get("Content-Type") != "application/vnd.test+json" || resp.Header.Get("X-Test") != "1" {
		t.Fatalf("init: status %d headers %v", resp.StatusCode, resp.Header)
	}
	if _, err := res.ElementStream(); err == nil {
		t.Fatal("ElementStream of a GenerateObject result: want an error")
	}
}
