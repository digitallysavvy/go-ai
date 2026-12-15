package ai

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// r2PartialSequence runs StreamText over one model step with the test seam
// that logs every publication of the output stage (InternalOptions.
// recordPartials), consumes the stream and returns the whole publication
// sequence as JSON, so a published JSON null, a published empty string and no
// publication at all are distinct ("[null]", `[""]`, "[]"). The public
// PartialOutput() accessor cannot show this (see
// TestStreamText_PartialOutputShowsPublishedNull).
func r2PartialSequence(t *testing.T, chunks []provider.StreamChunk, output interface{}) (string, *StreamTextResult) {
	t.Helper()
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, chunks), Prompt: "prompt", Output: output,
		Internal: &InternalOptions{recordPartials: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	seq := []interface{}{}
	for i := 0; ; i++ {
		v, ok, perr := r.partials.next(i, nil)
		if perr != nil {
			t.Fatalf("partial log error: %v", perr)
		}
		if !ok {
			break
		}
		seq = append(seq, v)
	}
	b, err := json.Marshal(seq)
	if err != nil {
		t.Fatal(err)
	}
	return string(b), r
}

func r2AssertSequence(t *testing.T, chunks []provider.StreamChunk, output interface{}, want string) {
	t.Helper()
	got, _ := r2PartialSequence(t, chunks, output)
	if got != want {
		t.Errorf("partial output sequence = %s, want %s", got, want)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > text output (default) > should send partial output stream
func TestStreamText_DefaultTextPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambHelloWorldStep(), nil, `["Hello, ","Hello, world!"]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > text output > should send partial output stream
func TestStreamText_TextPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambHelloWorldStep(), TextOutput(), `["Hello, ","Hello, world!"]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should send partial output stream
func TestStreamText_ObjectPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambSixDeltas...), r87cstreambValueOutput(),
		`[{},{"value":"Hello, "},{"value":"Hello, world"},{"value":"Hello, world!"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should send partial output stream when last chunk contains content
func TestStreamText_ObjectPartialOutputSequenceLastChunkContent(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(`{ `, `"value": `, `"Hello, `, `world!" }`), r87cstreambValueOutput(),
		`[{},{"value":"Hello, "},{"value":"Hello, world!"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > array with 3 elements > should stream only complete objects in partialObjectStream
func TestStreamText_Array3PartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambArray3...), r87cstreambArrayOutput(),
		`[[],[{"content":"element 1"}],[{"content":"element 1"},{"content":"element 2"}],[{"content":"element 1"},{"content":"element 2"},{"content":"element 3"}]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > array with 2 elements streamed in 1 chunk > should stream only complete objects in partialObjectStream
func TestStreamText_Array2PartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambArray2...), r87cstreambArrayOutput(),
		`[[{"content":"element 1"},{"content":"element 2"}]]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > json output > should stream null and empty string values
func TestStreamText_JSONOutputNullAndEmptyStringSequence(t *testing.T) {
	cases := []struct {
		text    string
		wantSeq string
		want    interface{}
	}{
		{text: "null", wantSeq: `[null]`, want: nil},
		{text: `""`, wantSeq: `[""]`, want: ""},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			got, r := r2PartialSequence(t, r87cstreambObjectStep(tc.text), JSONOutput(JSONOutputOptions{}))
			if got != tc.wantSeq {
				t.Errorf("partial output sequence = %s, want %s", got, tc.wantSeq)
			}
			if r.OutputErr() != nil || r.Output() != tc.want {
				t.Errorf("output = %#v, error = %v, want %#v", r.Output(), r.OutputErr(), tc.want)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > choice output > should stream an choice value
func TestStreamText_ChoicePartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(r87cstreambSunny...), r87cstreambWeather(), `["sunny"]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > choice output > should handle non-ambiguous values
func TestStreamText_ChoiceNonAmbiguousPartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(`{ `, `"result": `, `"foo`, `bar`, `"`, ` }`),
		ChoiceOutput[string](ChoiceOutputOptions[string]{Options: []string{"foobar", "barfoo"}}), `["foobar"]`)
}

// Product finding: the public accessor cannot tell a published JSON null from
// no publication. TS partialOutputStream yields [null] for a model that
// streams `null` and [] for one that streams nothing; PartialOutput() returns
// nil in both cases. This test keeps failing until Go exposes the sequence.
func TestStreamText_PartialOutputShowsPublishedNull(t *testing.T) {
	published := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep("null")), Prompt: "prompt", Output: JSONOutput(JSONOutputOptions{})})
	none := r71streamRun(t, StreamTextOptions{Model: r71streamModel(nil, r87cstreambObjectStep()), Prompt: "prompt", Output: JSONOutput(JSONOutputOptions{})})
	if published.PartialOutput() == nil && none.PartialOutput() == nil {
		t.Errorf("PartialOutput() is nil both after a published JSON null and after no publication; the public API cannot show the TS partialOutputStream sequence [null]")
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > choice output > should not stream incorrect values
func TestStreamText_ChoiceIncorrectValuePartialOutputSequence(t *testing.T) {
	r2AssertSequence(t, r87cstreambObjectStep(`{ `, `"result": `, `"foo`, `bar`, `"`, ` }`), r87cstreambWeather(), `[]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > choice output > should handle ambiguous values
func TestStreamText_ChoiceAmbiguousPartialOutputSequence(t *testing.T) {
	// The TS fixture has no text-end part.
	chunks := append(r2TextDeltasNoEnd(`{ `, `"result": `, `"foo`, `bar`, `"`, ` }`), r87cstreambFinish(types.FinishReasonStop, "stop"))
	r2AssertSequence(t, chunks, ChoiceOutput[string](ChoiceOutputOptions[string]{Options: []string{"foobar", "foobar2"}}), `["foobar"]`)
}

func r2TextDeltasNoEnd(deltas ...string) []provider.StreamChunk {
	out := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "1"}}
	for _, d := range deltas {
		out = append(out, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: d})
	}
	return out
}

// r2ToolThenAnswer is the TS two-step model of the "after an earlier tool
// step emits text" cases: step 0 streams "Checking the value." under block id
// introID and calls lookup, step 1 streams answer under block id "answer".
func r2ToolThenAnswer(introID, answer string) *testutil.MockLanguageModel {
	step0 := r87cstreambJoin(
		r87cstreambText(introID, "Checking the value."),
		[]provider.StreamChunk{r87cstreambCall("call-1", "lookup", `{}`), r87cstreambFinish(types.FinishReasonToolCalls, "tool-calls")},
	)
	step1 := r87cstreambJoin(r87cstreambText("answer", answer), []provider.StreamChunk{r87cstreambFinish(types.FinishReasonStop, "stop")})
	return r71streamModel(nil, step0, step1)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should stream structured output after an earlier tool step emits text
func TestStreamText_ObjectOutputAfterEarlierToolStepSequence(t *testing.T) {
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r2ToolThenAnswer("intro", `{"value":"done"}`), Prompt: "Look up the value and return it.",
		Tools: []types.Tool{lookupTool()}, Output: r87cstreambValueOutput(), StopWhen: []StopCondition{IsStepCount(2)},
		Internal: &InternalOptions{recordPartials: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	var seq []interface{}
	for i := 0; ; i++ {
		v, ok, _ := r.partials.next(i, nil)
		if !ok {
			break
		}
		seq = append(seq, v)
	}
	r87cstreambAssert(t, "partialOutputStream", seq, `[{"value":"done"}]`)
	r87cstreambAssert(t, "output", r.Output(), `{"value":"done"}`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > should stream array elements after an earlier tool step emits text
func TestStreamText_ArrayOutputAfterEarlierToolStep(t *testing.T) {
	elemSchema := schema.NewSimpleJSONSchema(map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false, "type": "object",
		"properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"},
	})
	output := ArrayOutput[map[string]interface{}](ArrayOutputOptions[map[string]interface{}]{ElementSchema: elemSchema})
	newRun := func() *StreamTextResult {
		r, err := StreamText(context.Background(), StreamTextOptions{
			Model: r2ToolThenAnswer("answer", `{"elements":[{"value":"done"}]}`), Prompt: "Look up the value and return it.",
			Tools: []types.Tool{lookupTool()}, Output: output, StopWhen: []StopCondition{IsStepCount(2)},
			Internal: &InternalOptions{recordPartials: true},
		})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	r := newRun()
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	var partials []interface{}
	for i := 0; ; i++ {
		v, ok, _ := r.partials.next(i, nil)
		if !ok {
			break
		}
		partials = append(partials, v)
	}
	r87cstreambAssert(t, "partialOutputStream", partials, `[[{"value":"done"}]]`)
	r87cstreambAssert(t, "output", r.Output(), `[{"value":"done"}]`)

	var elements []interface{}
	for e := range ElementStream[map[string]interface{}](newRun(), ElementStreamOptions[map[string]interface{}]{ElementSchema: elemSchema}) {
		elements = append(elements, e.Element)
	}
	r87cstreambAssert(t, "elementStream", elements, `[{"value":"done"}]`)
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > array output > should error elementStream when the model exceeds maxItems
func TestStreamText_ArrayOutputMaxItemsElementStreamError(t *testing.T) {
	maxItems := 2
	strSchema := schema.NewSimpleJSONSchema(map[string]interface{}{"$schema": "http://json-schema.org/draft-07/schema#", "type": "string"})
	output := ArrayOutput[string](ArrayOutputOptions[string]{ElementSchema: strSchema, MaxItems: &maxItems})
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model:  r71streamModel(nil, r87cstreambObjectStep(`{"elements":[`, `"element 1",`, `"element 2",`, `"element 3"]}`)),
		Prompt: "prompt", Output: output,
	})
	if err != nil {
		t.Fatal(err)
	}
	var streamErr error
	elements := []string{}
	for e := range ElementStream[string](r, ElementStreamOptions[string]{ElementSchema: strSchema, MaxItems: &maxItems, OnError: func(e error) { streamErr = e }}) {
		elements = append(elements, e.Element)
	}
	if !reflect.DeepEqual(elements, []string{"element 1", "element 2"}) {
		t.Errorf("elements = %q", elements)
	}
	var tve *providererrors.TypeValidationError
	if !errors.As(streamErr, &tve) || !strings.Contains(streamErr.Error(), "elements array must contain at most 2 items") {
		t.Errorf("element stream error = %v, want a TypeValidationError containing the maxItems message", streamErr)
	}
	_ = r.ConsumeStream()
	var nog *NoObjectGeneratedError
	if err := r.OutputErr(); !errors.As(err, &nog) {
		t.Fatalf("output error = %v, want NoObjectGeneratedError", err)
	} else if !errors.As(nog.Cause, &tve) {
		t.Errorf("output error cause = %v, want TypeValidationError", nog.Cause)
	}
}

// countingOutput counts ParseCompleteOutput calls of the wrapped output (TS
// vi.spyOn(output, 'parseCompleteOutput')).
type countingOutput struct {
	outputProcessor
	calls *int32
}

func (c countingOutput) parseCompleteOutput(ctx context.Context, o ParseCompleteOutputOptions) (interface{}, error) {
	atomic.AddInt32(c.calls, 1)
	return c.outputProcessor.parseCompleteOutput(ctx, o)
}

const r2HelloObject = `{ "value": "Hello, world!" }`

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should not delay output for an active onEnd callback
func TestStreamText_ObjectOutputNotDelayedByActiveOnEnd(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	var once sync.Once
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, r87cstreambObjectStep(r2HelloObject)), Output: r87cstreambValueOutput(), Prompt: "prompt",
		OnEndEvent: func(context.Context, OnFinishEvent) {
			close(started)
			<-release
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	releaseOnce := func() { once.Do(func() { close(release) }) }
	defer releaseOnce()
	consumed := make(chan error, 1)
	go func() { consumed <- r.ConsumeStream() }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("onEnd was not called")
	}
	deadline := time.After(5 * time.Second)
	for r.Output() == nil && r.OutputErr() == nil {
		select {
		case <-deadline:
			t.Fatal("output was not available while onEnd is still running")
		case <-time.After(time.Millisecond):
		}
	}
	r87cstreambAssert(t, "output", r.Output(), `{"value":"Hello, world!"}`)
	releaseOnce()
	if err := <-consumed; err != nil {
		t.Fatal(err)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should parse complete output once for onEnd and the output promise
func TestStreamText_ObjectOutputParsedOnceForOnEndAndOutput(t *testing.T) {
	var calls int32
	spec := countingOutput{outputProcessor: r87cstreambValueOutput().(outputProcessor), calls: &calls}
	var mu sync.Mutex
	var onEnd interface{}
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, r87cstreambObjectStep(r2HelloObject)), Output: spec, Prompt: "prompt",
		OnEndEvent: func(_ context.Context, e OnFinishEvent) { mu.Lock(); onEnd = e.Output; mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	r87cstreambAssert(t, "output", r.Output(), `{"value":"Hello, world!"}`)
	mu.Lock()
	r87cstreambAssert(t, "onEnd output", onEnd, `{"value":"Hello, world!"}`)
	mu.Unlock()
	if n := atomic.LoadInt32(&calls); n != 1 {
		t.Errorf("parseCompleteOutput calls = %d, want 1", n)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should provide undefined output to onEnd when parsing fails
func TestStreamText_ObjectOutputOnEndUndefinedWhenParsingFails(t *testing.T) {
	var mu sync.Mutex
	var called bool
	var onEnd interface{} = "unset"
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, r87cstreambObjectStep(`{ "value": 42 }`)), Output: r87cstreambValueOutput(), Prompt: "prompt",
		OnEndEvent: func(_ context.Context, e OnFinishEvent) { mu.Lock(); called, onEnd = true, e.Output; mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	if !called || onEnd != nil {
		t.Errorf("onEnd called = %t, output = %#v, want called with no output", called, onEnd)
	}
	mu.Unlock()
	if err := r.OutputErr(); err == nil || err.Error() != "No object generated: response did not match schema." {
		t.Errorf("output error = %v, want \"No object generated: response did not match schema.\"", err)
	}
}

// TS: packages/ai/src/generate-text/stream-text.test.ts :: streamText > options.output > object output > should allow onEnd to await the output promise after asynchronous work
func TestStreamText_ObjectOutputOnEndReadsOutputAfterAsyncWork(t *testing.T) {
	var mu sync.Mutex
	var inCallback interface{}
	var res *StreamTextResult
	started := make(chan struct{})
	r, err := StreamText(context.Background(), StreamTextOptions{
		Model: r71streamModel(nil, r87cstreambObjectStep(r2HelloObject)), Output: r87cstreambValueOutput(), Prompt: "prompt",
		OnEndEvent: func(context.Context, OnFinishEvent) {
			<-started
			time.Sleep(time.Millisecond)
			mu.Lock()
			inCallback = res.Output()
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	res = r
	mu.Unlock()
	close(started)
	if err := r.ConsumeStream(); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	r87cstreambAssert(t, "output read inside onEnd", inCallback, `{"value":"Hello, world!"}`)
	mu.Unlock()
	r87cstreambAssert(t, "output", r.Output(), `{"value":"Hello, world!"}`)
}
