package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Go StreamObject is a blocking call that returns the final result and reports partial
// objects through OnChunk, so TS partialObjectStream rows are asserted on the OnChunk
// sequence. The TS stream facets (textStream, fullStream, elementStream, Response helpers)
// are the recorded parts on the result (ts_port_v060core3_object_streams_test.go).

// core23HelloChunks is TS createTestModel's default stream: object deltas for
// {"content":"Hello, world!"}, finish stop, usage 3/10.
func core23HelloChunks(extra ...provider.StreamChunk) []provider.StreamChunk {
	c := []provider.StreamChunk{
		{Type: provider.ChunkTypeStreamStart},
		{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.UnixMilli(0)}},
	}
	c = append(c, textChunks("{ ", `"content": `, `"Hello, `, `world`, `!"`, " }")...)
	c = append(c, extra...)
	return append(c, finishChunk())
}

func core23StreamModel(seen func(*provider.GenerateOptions), chunks ...provider.StreamChunk) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ProviderName: "mock-provider", ModelName: "mock-model-id", StructuredSupport: true,
		DoStreamFunc: func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
			if seen != nil {
				seen(o)
			}
			return testutil.NewMockTextStream(append([]provider.StreamChunk(nil), chunks...)), nil
		},
	}
}

func core23StreamObj(t *testing.T, model provider.LanguageModel, edit func(*StreamObjectOptions)) (*GenerateObjectResult, error) {
	t.Helper()
	o := StreamObjectOptions{Model: model, Schema: core23ContentSchema(), Prompt: "prompt"}
	if edit != nil {
		edit(&o)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return StreamObject(ctx, o)
}

func core23Partials(dst *[]interface{}, mu *sync.Mutex) func(interface{}) {
	return func(p interface{}) { mu.Lock(); *dst = append(*dst, p); mu.Unlock() }
}

func core23HelloPartials() []interface{} {
	return []interface{}{
		map[string]interface{}{},
		map[string]interface{}{"content": "Hello, "},
		map[string]interface{}{"content": "Hello, world"},
		map[string]interface{}{"content": "Hello, world!"},
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.objectStream > should send object deltas
func TestTSPortCore23StreamObjectDeltas(t *testing.T) {
	logged := core23LogWarnings(t)
	var partials []interface{}
	var mu sync.Mutex
	res, err := core23StreamObj(t, core23StreamModel(nil, core23HelloChunks()...), func(o *StreamObjectOptions) { o.OnChunk = core23Partials(&partials, &mu) })
	if err != nil {
		t.Fatal(err)
	}
	calls := logged()
	if len(calls) == 0 || !reflect.DeepEqual(calls[0].Warnings, []types.Warning{{Type: "deprecated", Setting: "streamObject", Message: "Use streamText with an output setting instead."}}) {
		t.Fatalf("first logWarnings call = %+v", calls)
	}
	if !reflect.DeepEqual(partials, core23HelloPartials()) {
		t.Fatalf("partials = %#v", partials)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.objectStream > should use name and description
func TestTSPortCore23StreamObjectNameDescription(t *testing.T) {
	var seen *provider.GenerateOptions
	_, err := core23StreamObj(t, core23StreamModel(func(o *provider.GenerateOptions) { seen = o }, core23HelloChunks()...), func(o *StreamObjectOptions) {
		o.SchemaName, o.SchemaDescription = "test-name", "test description"
	})
	if err != nil {
		t.Fatal(err)
	}
	rf := seen.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "test-name" || rf.Description != "test description" || !reflect.DeepEqual(responseFormatSchema(t, rf), core23WantSchema()) {
		t.Fatalf("responseFormat = %+v", rf)
	}
	if !reflect.DeepEqual(seen.Prompt.Messages, core23UserPrompt()) {
		t.Fatalf("prompt = %+v", seen.Prompt.Messages)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.objectStream > should suppress error in partialObjectStream
func TestTSPortCore23StreamObjectSuppressesErrorInPartials(t *testing.T) {
	boom := errors.New("test error")
	var partials []interface{}
	var mu sync.Mutex
	_, err := core23StreamObj(t, core23StreamModel(nil, provider.StreamChunk{Type: provider.ChunkTypeError, Err: boom, Text: boom.Error()}), func(o *StreamObjectOptions) {
		o.OnChunk = core23Partials(&partials, &mu)
		o.OnError = func(context.Context, error) {}
	})
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	if len(partials) != 0 {
		t.Fatalf("partials = %#v, want none (the error is not a partial)", partials)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.objectStream > should invoke onError callback with Error
func TestTSPortCore23StreamObjectOnErrorCallback(t *testing.T) {
	boom := errors.New("test error")
	var got []error
	_, _ = core23StreamObj(t, core23StreamModel(nil, provider.StreamChunk{Type: provider.ChunkTypeError, Err: boom, Text: boom.Error()}), func(o *StreamObjectOptions) {
		o.OnError = func(_ context.Context, e error) { got = append(got, e) }
	})
	if len(got) != 1 || !errors.Is(got[0], boom) {
		t.Fatalf("onError = %v, want one call with the stream error", got)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.usage > should resolve with token usage
func TestTSPortCore23StreamObjectUsage(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, core23HelloChunks()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Usage, *usage(3, 10)) {
		t.Fatalf("usage = %+v, want 3/10/13", res.Usage)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.providerMetadata > should resolve with provider metadata
func TestTSPortCore23StreamObjectProviderMetadata(t *testing.T) {
	fin := finishChunk()
	fin.ProviderMetadata = json.RawMessage(`{"testProvider":{"testKey":"testValue"}}`)
	chunks := append(textChunks("{ ", `"content": `, `"Hello, world!"`, " }"), fin)
	res, err := core23StreamObj(t, core23StreamModel(nil, chunks...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"testProvider": map[string]interface{}{"testKey": "testValue"}}; !reflect.DeepEqual(res.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", res.ProviderMetadata, want)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.response > should resolve with response information
func TestTSPortCore23StreamObjectResponse(t *testing.T) {
	meta := provider.StreamChunk{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.UnixMilli(0), Headers: map[string]string{"custom-response-header": "response-header-value"}}}
	chunks := append([]provider.StreamChunk{meta}, textChunks("{ ", `"content": `, `"Hello, world!"`, " }")...)
	res, err := core23StreamObj(t, core23StreamModel(nil, append(chunks, finishChunk())...), nil)
	if err != nil {
		t.Fatal(err)
	}
	r := res.Response
	if r.ID != "id-0" || r.ModelID != "mock-model-id" || !r.Timestamp.Equal(time.UnixMilli(0)) || r.Headers["custom-response-header"] != "response-header-value" {
		t.Fatalf("response = %+v", r)
	}
}

// requestStream adds the optional request-body capability to a mock stream.
type core23ReqStream struct {
	provider.TextStream
	body interface{}
	url  string
}

func (s core23ReqStream) RequestBody() interface{} { return s.body }
func (s core23ReqStream) RequestURL() string       { return s.url }

func core23ReqModel(body interface{}, url string, chunks []provider.StreamChunk) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ProviderName: "mock-provider", ModelName: "mock-model-id", StructuredSupport: true,
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			return core23ReqStream{TextStream: testutil.NewMockTextStream(append([]provider.StreamChunk(nil), chunks...)), body: body, url: url}, nil
		},
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.request > should contain request information
func TestTSPortCore23StreamObjectRequest(t *testing.T) {
	res, err := core23StreamObj(t, core23ReqModel("test body", "", core23HelloChunks()), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Request.Body != "test body" {
		t.Fatalf("request = %+v", res.Request)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: sanitizes provider request URLs in streamed object results and callbacks
func TestTSPortCore23StreamObjectSanitizesRequestURL(t *testing.T) {
	model := core23ReqModel(nil, "https://user:password@model.example.test:8443/private?key=secret#fragment", core23HelloChunks())
	var mu sync.Mutex
	var step ObjectOnStepFinishEvent
	var end ObjectOnFinishEvent
	res, err := core23StreamObj(t, model, func(o *StreamObjectOptions) {
		o.OnStepEnd = func(_ context.Context, e ObjectOnStepFinishEvent) { mu.Lock(); step = e; mu.Unlock() }
		o.OnEnd = func(_ context.Context, e ObjectOnFinishEvent) { mu.Lock(); end = e; mu.Unlock() }
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "https://model.example.test:8443"
	mu.Lock()
	defer mu.Unlock()
	if res.Request.URL != want || step.Request.URL != want || end.Request.URL != want {
		t.Fatalf("urls result=%q step=%q end=%q", res.Request.URL, step.Request.URL, end.Request.URL)
	}
	b, _ := json.Marshal([]interface{}{res.Request, step.Request, end.Request})
	for _, bad := range []string{"password", "private", "secret", "fragment"} {
		if strings.Contains(string(b), bad) {
			t.Fatalf("request metadata leaks %q: %s", bad, b)
		}
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.object > should resolve with typed object
func TestTSPortCore23StreamObjectTypedObject(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, core23HelloChunks()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.object > should reject object promise when the streamed object does not match the schema
func TestTSPortCore23StreamObjectRejectsInvalid(t *testing.T) {
	chunks := append(textChunks("{ ", `"invalid": `, `"Hello, world!"`, " }"), finishChunk())
	_, err := core23StreamObj(t, core23StreamModel(nil, chunks...), nil)
	var nog *NoObjectGeneratedError
	if !errors.As(err, &nog) {
		t.Fatalf("err = %v (%T), want NoObjectGeneratedError", err, err)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > result.finishReason > should resolve with finish reason
func TestTSPortCore23StreamObjectFinishReason(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, core23HelloChunks()...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.FinishReason != types.FinishReasonStop {
		t.Fatalf("finishReason = %v", res.FinishReason)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > options.onFinish > should be called when a valid object is generated
func TestTSPortCore23StreamObjectOnFinishValid(t *testing.T) {
	fin := finishChunk()
	fin.ProviderMetadata = json.RawMessage(`{"testProvider":{"testKey":"testValue"}}`)
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeResponseMetadata, ResponseMetadata: &provider.ResponseMetadata{ID: "id-0", ModelID: "mock-model-id", Timestamp: time.UnixMilli(0)}}}
	chunks = append(chunks, textChunks(`{ "content": "Hello, world!" }`)...)
	var ev ObjectOnFinishEvent
	_, err := core23StreamObj(t, core23StreamModel(nil, append(chunks, fin)...), func(o *StreamObjectOptions) {
		o.OnEnd = func(_ context.Context, e ObjectOnFinishEvent) { ev = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ev.Object, map[string]interface{}{"content": "Hello, world!"}) || ev.Error != nil || ev.FinishReason != types.FinishReasonStop ||
		!reflect.DeepEqual(ev.Usage, *usage(3, 10)) || ev.Response.ID != "id-0" || ev.Response.ModelID != "mock-model-id" ||
		!reflect.DeepEqual(ev.ProviderMetadata, map[string]interface{}{"testProvider": map[string]interface{}{"testKey": "testValue"}}) {
		t.Fatalf("onFinish event = %+v", ev)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > options.onFinish > should be called when object doesn't match the schema
func TestTSPortCore23StreamObjectOnFinishInvalid(t *testing.T) {
	chunks := append(textChunks("{ ", `"invalid": `, `"Hello, world!"`, " }"), finishChunk())
	var ev ObjectOnFinishEvent
	called := false
	_, _ = core23StreamObj(t, core23StreamModel(nil, chunks...), func(o *StreamObjectOptions) {
		o.OnEnd = func(_ context.Context, e ObjectOnFinishEvent) { ev, called = e, true }
	})
	var nog *NoObjectGeneratedError
	if !called || ev.Object != nil || !errors.As(ev.Error, &nog) || ev.FinishReason != types.FinishReasonStop || !reflect.DeepEqual(ev.Usage, *usage(3, 10)) {
		t.Fatalf("onFinish event = %+v (called=%v)", ev, called)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > options.headers > should pass headers to model
func TestTSPortCore23StreamObjectHeaders(t *testing.T) {
	var seen *provider.GenerateOptions
	_, err := core23StreamObj(t, core23StreamModel(func(o *provider.GenerateOptions) { seen = o }, core23HelloChunks()...), func(o *StreamObjectOptions) {
		o.Headers = map[string]string{"custom-request-header": "request-header-value"}
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS streamObject passes the headers through unchanged (toStrictEqual, no user-agent).
	if !reflect.DeepEqual(seen.Headers, map[string]string{"custom-request-header": "request-header-value"}) {
		t.Fatalf("headers = %v", seen.Headers)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > options.providerOptions > should pass provider options to model
func TestTSPortCore23StreamObjectProviderOptions(t *testing.T) {
	var seen *provider.GenerateOptions
	po := map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}}
	_, err := core23StreamObj(t, core23StreamModel(func(o *provider.GenerateOptions) { seen = o }, core23HelloChunks()...), func(o *StreamObjectOptions) { o.ProviderOptions = po })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(seen.ProviderOptions, po) {
		t.Fatalf("providerOptions = %v", seen.ProviderOptions)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > custom schema > should send object deltas
func TestTSPortCore23StreamObjectCustomSchema(t *testing.T) {
	var seen *provider.GenerateOptions
	custom := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"content": map[string]interface{}{"type": "string"}}, "required": []interface{}{"content"}, "additionalProperties": false}
	var partials []interface{}
	var mu sync.Mutex
	_, err := core23StreamObj(t, core23StreamModel(func(o *provider.GenerateOptions) { seen = o }, core23HelloChunks()...), func(o *StreamObjectOptions) {
		o.Schema = schema.NewSimpleJSONSchema(custom)
		o.OnChunk = core23Partials(&partials, &mu)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(partials, core23HelloPartials()) || !reflect.DeepEqual(responseFormatSchema(t, seen.ResponseFormat), custom) {
		t.Fatalf("partials = %#v, schema = %v", partials, responseFormatSchema(t, seen.ResponseFormat))
	}
}

func core23El(s string) interface{} { return map[string]interface{}{"content": s} }

func core23ArrayRun(t *testing.T, deltas ...string) (partials []interface{}, res *GenerateObjectResult, end ObjectOnFinishEvent) {
	t.Helper()
	var mu sync.Mutex
	res, err := core23StreamObj(t, core23StreamModel(nil, append(textChunks(deltas...), finishChunk())...), func(o *StreamObjectOptions) {
		o.OutputMode = ObjectModeArray
		o.OnChunk = core23Partials(&partials, &mu)
		o.OnEnd = func(_ context.Context, e ObjectOnFinishEvent) { end = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	return partials, res, end
}

func core23Array3() []string {
	return []string{`{"elements":[`, `{`, `"content":`, `"element 1"`, `},`, `{ `, `"content": `, `"element 2"`, `},`, `{`, `"content":`, `"element 3"`, `}`, `]`, `}`}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 3 elements > should stream only complete objects in partialObjectStream
func TestTSPortCore23StreamObjectArray3Partials(t *testing.T) {
	partials, _, _ := core23ArrayRun(t, core23Array3()...)
	want := []interface{}{
		[]interface{}{},
		[]interface{}{core23El("element 1")},
		[]interface{}{core23El("element 1"), core23El("element 2")},
		[]interface{}{core23El("element 1"), core23El("element 2"), core23El("element 3")},
	}
	if !reflect.DeepEqual(partials, want) {
		t.Fatalf("partials = %#v\nwant %#v", partials, want)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 3 elements > should have the correct object result
func TestTSPortCore23StreamObjectArray3Result(t *testing.T) {
	_, res, _ := core23ArrayRun(t, core23Array3()...)
	want := []interface{}{core23El("element 1"), core23El("element 2"), core23El("element 3")}
	if !reflect.DeepEqual(res.Array, want) {
		t.Fatalf("array = %#v", res.Array)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 3 elements > should call onFinish callback with full array
func TestTSPortCore23StreamObjectArray3OnFinish(t *testing.T) {
	_, _, end := core23ArrayRun(t, core23Array3()...)
	want := []interface{}{core23El("element 1"), core23El("element 2"), core23El("element 3")}
	if !reflect.DeepEqual(end.Object, want) {
		t.Fatalf("onFinish object = %#v", end.Object)
	}
}

const core23Array2One = `{"elements":[{"content":"element 1"},{"content":"element 2"}]}`

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 2 elements streamed in 1 chunk > should stream only complete objects in partialObjectStream
func TestTSPortCore23StreamObjectArray2Partials(t *testing.T) {
	partials, _, _ := core23ArrayRun(t, core23Array2One)
	want := []interface{}{[]interface{}{core23El("element 1"), core23El("element 2")}}
	if !reflect.DeepEqual(partials, want) {
		t.Fatalf("partials = %#v\nwant %#v", partials, want)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 2 elements streamed in 1 chunk > should have the correct object result
func TestTSPortCore23StreamObjectArray2Result(t *testing.T) {
	_, res, _ := core23ArrayRun(t, core23Array2One)
	if want := []interface{}{core23El("element 1"), core23El("element 2")}; !reflect.DeepEqual(res.Array, want) {
		t.Fatalf("array = %#v", res.Array)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "array" > array with 2 elements streamed in 1 chunk > should call onFinish callback with full array
func TestTSPortCore23StreamObjectArray2OnFinish(t *testing.T) {
	_, _, end := core23ArrayRun(t, core23Array2One)
	if want := []interface{}{core23El("element 1"), core23El("element 2")}; !reflect.DeepEqual(end.Object, want) {
		t.Fatalf("onFinish object = %#v", end.Object)
	}
}

func core23EnumRun(t *testing.T, enum []string, deltas ...string) (partials []interface{}, res *GenerateObjectResult, seen *provider.GenerateOptions, err error) {
	t.Helper()
	var mu sync.Mutex
	res, err = core23StreamObj(t, core23StreamModel(func(o *provider.GenerateOptions) { seen = o }, append(textChunks(deltas...), finishChunk())...), func(o *StreamObjectOptions) {
		o.Schema, o.OutputMode, o.EnumValues = nil, ObjectModeEnum, enum
		o.OnChunk = core23Partials(&partials, &mu)
	})
	return
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "enum" > should stream an enum value
func TestTSPortCore23StreamObjectEnumValue(t *testing.T) {
	partials, res, seen, err := core23EnumRun(t, []string{"sunny", "rainy", "snowy"}, `{ `, `"result": `, `"su`, `nny`, `"`, ` }`)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(partials, []interface{}{"sunny"}) || res.EnumValue != "sunny" {
		t.Fatalf("partials = %#v, enum = %q", partials, res.EnumValue)
	}
	wantSchema := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false, "required": []interface{}{"result"}, "type": "object",
		"properties": map[string]interface{}{"result": map[string]interface{}{"type": "string", "enum": []interface{}{"sunny", "rainy", "snowy"}}},
	}
	rf := seen.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "" || rf.Description != "" || !reflect.DeepEqual(responseFormatSchema(t, rf), wantSchema) {
		t.Fatalf("responseFormat = %+v", rf)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "enum" > should not stream incorrect values
func TestTSPortCore23StreamObjectEnumIncorrect(t *testing.T) {
	partials, _, _, _ := core23EnumRun(t, []string{"sunny", "rainy", "snowy"}, `{ `, `"result": `, `"foo`, `bar`, `"`, ` }`)
	if len(partials) != 0 {
		t.Fatalf("partials = %#v, want none", partials)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "enum" > should handle ambiguous values
func TestTSPortCore23StreamObjectEnumAmbiguous(t *testing.T) {
	// No text-end chunk in the TS stream: the prefix stays ambiguous between foobar and foobar2.
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "1"}}
	for _, d := range []string{`{ `, `"result": `, `"foo`, `bar`, `"`, ` }`} {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: d})
	}
	var partials []interface{}
	var mu sync.Mutex
	_, _ = core23StreamObj(t, core23StreamModel(nil, append(chunks, finishChunk())...), func(o *StreamObjectOptions) {
		o.Schema, o.OutputMode, o.EnumValues = nil, ObjectModeEnum, []string{"foobar", "foobar2"}
		o.OnChunk = core23Partials(&partials, &mu)
	})
	if want := []interface{}{"foo", "foobar"}; !reflect.DeepEqual(partials, want) {
		t.Fatalf("partials = %#v, want %#v", partials, want)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "enum" > should handle non-ambiguous values
func TestTSPortCore23StreamObjectEnumNonAmbiguous(t *testing.T) {
	partials, _, _, _ := core23EnumRun(t, []string{"foobar", "barfoo"}, `{ `, `"result": `, `"foo`, `bar`, `"`, ` }`)
	if want := []interface{}{"foobar"}; !reflect.DeepEqual(partials, want) {
		t.Fatalf("partials = %#v, want %#v", partials, want)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "no-schema" > should send object deltas
func TestTSPortCore23StreamObjectNoSchema(t *testing.T) {
	var partials []interface{}
	var mu sync.Mutex
	var seen *provider.GenerateOptions
	_, err := core23StreamObj(t, core23StreamModel(func(o *provider.GenerateOptions) { seen = o }, append(textChunks("{ ", `"content": `, `"Hello, `, `world`, `!"`, " }"), finishChunk())...), func(o *StreamObjectOptions) {
		o.Schema, o.OutputMode = nil, ObjectModeNoSchema
		o.OnChunk = core23Partials(&partials, &mu)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(partials, core23HelloPartials()) {
		t.Fatalf("partials = %#v", partials)
	}
	if rf := seen.ResponseFormat; rf == nil || rf.Type != "json" || rf.Schema != nil || rf.Name != "" || rf.Description != "" {
		t.Fatalf("responseFormat = %+v", rf)
	}
}

func core23StreamText(text string) []provider.StreamChunk {
	return append(textChunks(text), finishChunk())
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > options.repairText > should be able to repair a JSONParseError
func TestTSPortCore23StreamObjectRepairJSONParseError(t *testing.T) {
	var gotErr error
	var gotText string
	text := `{ "content": "provider metadata test" `
	res, err := core23StreamObj(t, core23StreamModel(nil, core23StreamText(text)...), func(o *StreamObjectOptions) {
		o.RepairText = func(_ context.Context, text string, e error) (*string, error) {
			gotText, gotErr = text, e
			s := text + "}"
			return &s, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := errorsAsJSONParse(gotErr); !ok || gotText != text {
		t.Fatalf("repair got %q, %v (%T)", gotText, gotErr, gotErr)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "provider metadata test"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > options.repairText > should be able to repair a TypeValidationError
func TestTSPortCore23StreamObjectRepairTypeValidationError(t *testing.T) {
	var gotErr error
	text := `{ "content-a": "provider metadata test" }`
	res, err := core23StreamObj(t, core23StreamModel(nil, core23StreamText(text)...), func(o *StreamObjectOptions) {
		o.RepairText = func(_ context.Context, _ string, e error) (*string, error) {
			gotErr = e
			s := `{ "content": "provider metadata test" }`
			return &s, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := errorsAsTypeValidation(gotErr); !ok {
		t.Fatalf("repair error = %v (%T), want TypeValidationError", gotErr, gotErr)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "provider metadata test"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > options.repairText > should be able to handle repair that returns null
func TestTSPortCore23StreamObjectRepairNull(t *testing.T) {
	_, err := core23StreamObj(t, core23StreamModel(nil, core23StreamText(`{ "content-a": "x" }`)...), func(o *StreamObjectOptions) {
		o.RepairText = func(context.Context, string, error) (*string, error) { return nil, nil }
	})
	var nog *NoObjectGeneratedError
	if !errors.As(err, &nog) || nog.Error() != "No object generated: response did not match schema." {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > options.repairText > should be able to repair JSON wrapped with markdown code blocks
func TestTSPortCore23StreamObjectRepairMarkdown(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, core23StreamText("```json\n{ \"content\": \"test message\" }\n```")...), func(o *StreamObjectOptions) {
		o.RepairText = func(_ context.Context, text string, _ error) (*string, error) {
			s := strings.TrimSuffix(strings.TrimPrefix(text, "```json\n"), "\n```")
			return &s, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "test message"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > options.repairText > should throw NoObjectGeneratedError when parsing fails with repairText
func TestTSPortCore23StreamObjectRepairStillFails(t *testing.T) {
	_, err := core23StreamObj(t, core23StreamModel(nil, core23StreamText(`{ broken json`)...), func(o *StreamObjectOptions) {
		o.RepairText = func(_ context.Context, text string, _ error) (*string, error) { s := text + "{"; return &s, nil }
	})
	var nog *NoObjectGeneratedError
	if !errors.As(err, &nog) || nog.Error() != "No object generated: could not parse the response." {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > options.repairText > should support the deprecated experimental_repairText option
func TestTSPortCore23StreamObjectDeprecatedRepairText(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, core23StreamText(`{ "content": "repaired"`)...), func(o *StreamObjectOptions) { o.ExperimentalRepairText = repairWith(" }") })
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "repaired"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > options.repairText > should prefer repairText over experimental_repairText
func TestTSPortCore23StreamObjectPreferRepairText(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, core23StreamText(`{ "content": "repaired"`)...), func(o *StreamObjectOptions) {
		o.RepairText = repairWith(" }")
		o.ExperimentalRepairText = func(context.Context, string, error) (*string, error) {
			return nil, errors.New("deprecated alias should not be called")
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "repaired"})
}

func core23WarnChunks(w []types.Warning) []provider.StreamChunk {
	return append([]provider.StreamChunk{{Type: provider.ChunkTypeStreamStart, Warnings: w}}, core23StreamText(`{ "content": "Hello, world!" }`)...)
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > warnings > should resolve warnings promise with undefined when no warnings are present
func TestTSPortCore23StreamObjectNoWarnings(t *testing.T) {
	core23LogWarnings(t)
	res, err := core23StreamObj(t, core23StreamModel(nil, core23WarnChunks(nil)...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Warnings) != 0 {
		t.Fatalf("warnings = %+v, want none", res.Warnings)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > warnings > should resolve warnings promise with warnings when warnings are present
func TestTSPortCore23StreamObjectResultWarnings(t *testing.T) {
	core23LogWarnings(t)
	want := []types.Warning{
		{Type: "unsupported", Feature: "frequency_penalty", Details: "This model does not support the frequency_penalty setting."},
		{Type: "other", Message: "Test warning message"},
	}
	res, err := core23StreamObj(t, core23StreamModel(nil, core23WarnChunks(want)...), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(res.Warnings, want) {
		t.Fatalf("warnings = %+v, want %+v", res.Warnings, want)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > warnings > should call logWarnings with the correct warnings
func TestTSPortCore23StreamObjectLogWarnings(t *testing.T) {
	logged := core23LogWarnings(t)
	want := []types.Warning{{Type: "other", Message: "Setting is not supported"}, {Type: "unsupported", Feature: "temperature", Details: "Temperature parameter not supported"}}
	if _, err := core23StreamObj(t, core23StreamModel(nil, core23WarnChunks(want)...), nil); err != nil {
		t.Fatal(err)
	}
	calls := logged()
	if len(calls) != 2 || !reflect.DeepEqual(calls[1].Warnings, want) || calls[1].Provider != "mock-provider" || calls[1].Model != "mock-model-id" {
		t.Fatalf("logWarnings calls = %+v", calls)
	}
}

func core23StreamOrder(t *testing.T, set func(o *StreamObjectOptions, ev func(string)), want []string) {
	t.Helper()
	var mu sync.Mutex
	var events []string
	ev := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	model := core23StreamModel(func(*provider.GenerateOptions) { ev("doStream") }, core23HelloChunks()...)
	if _, err := core23StreamObj(t, model, func(o *StreamObjectOptions) { set(o, ev) }); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > onStart > should call onStart before the model call
func TestTSPortCore23StreamObjectOnStartBeforeModel(t *testing.T) {
	core23StreamOrder(t, func(o *StreamObjectOptions, ev func(string)) {
		o.OnStart = func(context.Context, ObjectOnStartEvent) { ev("onStart") }
	}, []string{"onStart", "doStream"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > onStart > should send correct information with text prompt
func TestTSPortCore23StreamObjectOnStartInfo(t *testing.T) {
	var ev ObjectOnStartEvent
	temp, maxTok := 0.5, 100
	model := core23StreamModel(nil, core23HelloChunks()...)
	model.ProviderName, model.ModelName = "test-provider", "test-model"
	_, err := core23StreamObj(t, model, func(o *StreamObjectOptions) {
		o.SchemaName, o.SchemaDescription, o.Prompt, o.Temperature, o.MaxTokens = "test-schema", "A test schema", "test-prompt", &temp, &maxTok
		o.OnStart = func(_ context.Context, e ObjectOnStartEvent) { ev = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.CallID == "" || ev.OperationID != "ai.streamObject" || ev.Provider != "test-provider" || ev.ModelID != "test-model" || ev.Output != ObjectModeObject ||
		ev.Prompt != "test-prompt" || ev.SchemaName != "test-schema" || ev.SchemaDescription != "A test schema" || ev.MaxRetries != 2 || len(ev.Messages) != 0 ||
		ev.Temperature == nil || *ev.Temperature != 0.5 || ev.MaxOutputTokens == nil || *ev.MaxOutputTokens != 100 ||
		ev.TopP != nil || ev.TopK != nil || ev.Seed != nil || ev.ProviderOptions != nil || ev.System != "" {
		t.Fatalf("start event = %+v", ev)
	}
	if !reflect.DeepEqual(core23NormAny(t, ev.Schema), core23NormAny(t, core23WantSchema())) {
		t.Fatalf("schema = %v", ev.Schema)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > onStepStart > should call onStepStart before the model call
func TestTSPortCore23StreamObjectOnStepStartBeforeModel(t *testing.T) {
	core23StreamOrder(t, func(o *StreamObjectOptions, ev func(string)) {
		o.OnStepStart = func(context.Context, ObjectOnStepStartEvent) { ev("onStepStart") }
	}, []string{"onStepStart", "doStream"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > onStepStart > should provide stepNumber 0 and model info
func TestTSPortCore23StreamObjectOnStepStartInfo(t *testing.T) {
	var ev ObjectOnStepStartEvent
	model := core23StreamModel(nil, core23HelloChunks()...)
	model.ProviderName, model.ModelName = "test-provider", "test-model"
	if _, err := core23StreamObj(t, model, func(o *StreamObjectOptions) {
		o.OnStepStart = func(_ context.Context, e ObjectOnStepStartEvent) { ev = e }
	}); err != nil {
		t.Fatal(err)
	}
	if ev.StepNumber != 0 || ev.Provider != "test-provider" || ev.ModelID != "test-model" || ev.CallID == "" || ev.PromptMessages == nil {
		t.Fatalf("step start event = %+v", ev)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > onStepFinish > should call onStepFinish after streaming completes
func TestTSPortCore23StreamObjectOnStepFinishAfterStream(t *testing.T) {
	core23StreamOrder(t, func(o *StreamObjectOptions, ev func(string)) {
		o.OnStepFinish = func(context.Context, ObjectOnStepFinishEvent) { ev("onStepFinish") }
	}, []string{"doStream", "onStepFinish"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > onStepFinish > should provide the raw objectText and usage
func TestTSPortCore23StreamObjectOnStepFinishRawText(t *testing.T) {
	var ev ObjectOnStepFinishEvent
	model := core23StreamModel(nil, core23HelloChunks()...)
	model.ProviderName, model.ModelName = "test-provider", "test-model"
	if _, err := core23StreamObj(t, model, func(o *StreamObjectOptions) {
		o.OnStepFinish = func(_ context.Context, e ObjectOnStepFinishEvent) { ev = e }
	}); err != nil {
		t.Fatal(err)
	}
	if ev.StepNumber != 0 || ev.Provider != "test-provider" || ev.ModelID != "test-model" || ev.ObjectText != `{ "content": "Hello, world!" }` ||
		ev.FinishReason != types.FinishReasonStop || !reflect.DeepEqual(ev.Usage, *usage(3, 10)) || ev.CallID == "" {
		t.Fatalf("step finish event = %+v", ev)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > callback ordering > should fire callbacks in order: onStart -> onStepStart -> doStream -> onStepFinish -> onFinish
func TestTSPortCore23StreamObjectCallbackOrdering(t *testing.T) {
	core23StreamOrder(t, func(o *StreamObjectOptions, ev func(string)) {
		o.OnStart = func(context.Context, ObjectOnStartEvent) { ev("onStart") }
		o.OnStepStart = func(context.Context, ObjectOnStepStartEvent) { ev("onStepStart") }
		o.OnStepFinish = func(context.Context, ObjectOnStepFinishEvent) { ev("onStepFinish") }
		o.OnFinishEvent = func(context.Context, ObjectOnFinishEvent) { ev("onFinish") }
	}, []string{"onStart", "onStepStart", "doStream", "onStepFinish", "onFinish"})
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > callback ordering > should correlate all events with the same callId
func TestTSPortCore23StreamObjectCallbackCallID(t *testing.T) {
	var mu sync.Mutex
	set := map[string]bool{}
	n := 0
	add := func(id string) { mu.Lock(); set[id] = true; n++; mu.Unlock() }
	if _, err := core23StreamObj(t, core23StreamModel(nil, core23HelloChunks()...), func(o *StreamObjectOptions) {
		o.OnStart = func(_ context.Context, e ObjectOnStartEvent) { add(e.CallID) }
		o.OnStepStart = func(_ context.Context, e ObjectOnStepStartEvent) { add(e.CallID) }
		o.OnStepFinish = func(_ context.Context, e ObjectOnStepFinishEvent) { add(e.CallID) }
		o.OnFinishEvent = func(_ context.Context, e ObjectOnFinishEvent) { add(e.CallID) }
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if n != 4 || len(set) != 1 {
		t.Fatalf("callIds = %v over %d events", set, n)
	}
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > callbacks > error handling in callbacks > should not break the stream when a callback throws
func TestTSPortCore23StreamObjectCallbackThrows(t *testing.T) {
	res, err := core23StreamObj(t, core23StreamModel(nil, core23HelloChunks()...), func(o *StreamObjectOptions) {
		o.OnStart = func(context.Context, ObjectOnStartEvent) { panic("onStart error") }
		o.OnStepStart = func(context.Context, ObjectOnStepStartEvent) { panic("onStepStart error") }
		o.OnStepFinish = func(context.Context, ObjectOnStepFinishEvent) { panic("onStepFinish error") }
		o.OnFinishEvent = func(context.Context, ObjectOnFinishEvent) { panic("onFinish error") }
	})
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
}

type core23CloseSpy struct {
	provider.TextStream
	closed chan struct{}
	once   sync.Once
}

func (s *core23CloseSpy) Close() error {
	s.once.Do(func() { close(s.closed) })
	return s.TextStream.Close()
}

// TS: packages/ai/src/generate-object/stream-object.test.ts :: streamObject > output = "object" > error handling > should not emit background errors when cancelled before the provider stream is registered
func TestTSPortCore23StreamObjectCancelBeforeProviderStream(t *testing.T) {
	gate := make(chan struct{})
	entered := make(chan struct{})
	spy := &core23CloseSpy{TextStream: testutil.NewMockTextStream(nil), closed: make(chan struct{})}
	var mu sync.Mutex
	var onErrors []error
	model := &testutil.MockLanguageModel{
		ProviderName: "mock-provider", ModelName: "mock-model-id", StructuredSupport: true,
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			close(entered)
			select {
			case <-gate:
			case <-time.After(10 * time.Second):
			}
			return spy, nil
		},
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := StreamObject(ctx, StreamObjectOptions{Model: model, Schema: core23ContentSchema(), Prompt: "prompt",
			OnError: func(_ context.Context, e error) { mu.Lock(); onErrors = append(onErrors, e); mu.Unlock() }})
		done <- err
	}()
	select {
	case <-entered:
	case <-time.After(10 * time.Second):
		t.Fatal("doStream never called")
	}
	cancel()
	close(gate)
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("cancelled StreamObject returned no error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("StreamObject did not return after cancellation")
	}
	// The provider stream that appears after the cancel must be closed, not leaked.
	select {
	case <-spy.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("provider stream created after cancellation was never closed")
	}
}
