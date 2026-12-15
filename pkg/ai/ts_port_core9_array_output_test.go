package ai

import (
	"context"
	"reflect"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// array-output-stream.test.ts, streamText halves. Go idiom: elementStream is
// the ElementStreamWithOutput channel; the TS Zod schemas are JSON schemas.

func aosModelFor(text string) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		return testutil.NewMockTextStream(aosChunks(text)), nil
	}}
}

func aosChunks(text string) []provider.StreamChunk {
	chunks := []provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "1"}}
	for _, r := range text {
		chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeText, ID: "1", Text: string(r)})
	}
	return append(chunks, provider.StreamChunk{Type: provider.ChunkTypeTextEnd, ID: "1"}, tstoFinish(types.FinishReasonStop))
}

type aosValue struct {
	Value int `json:"value"`
}

func aosElements[T any](ch <-chan ElementStreamResult[T]) []T {
	var out []T
	for e := range ch {
		out = append(out, e.Element)
	}
	return out
}

func aosObjectSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "number"}}, "required": []interface{}{"value"}})
}

// TS: packages/ai/src/generate-text/array-output-stream.test.ts :: %s array streaming > retains compatibility with nonstandard envelopes through the existing parser
func TestTSPortCore9_ArrayStreamNonstandardEnvelope(t *testing.T) {
	output := ArrayOutput[aosValue](ArrayOutputOptions[aosValue]{ElementSchema: aosObjectSchema()})
	result, err := StreamText(context.Background(), StreamTextOptions{Model: aosModelFor(`{"other": [], "elements": [{"value":1}, {"value":2}]}`), Prompt: "Return elements", Output: output})
	if err != nil {
		t.Fatal(err)
	}
	got := aosElements(ElementStreamWithOutput[aosValue](result, output))
	if !reflect.DeepEqual(got, []aosValue{{1}, {2}}) {
		t.Fatalf("elements = %+v", got)
	}
}

// TS: packages/ai/src/generate-text/array-output-stream.test.ts :: resets incremental parsing after a failed stream attempt
func TestTSPortCore9_ArrayStreamResetsAfterFailedAttempt(t *testing.T) {
	var mu sync.Mutex
	calls := 0
	model := &testutil.MockLanguageModel{DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
		mu.Lock()
		n := calls
		calls++
		mu.Unlock()
		if n == 0 {
			return testutil.NewMockTextStream([]provider.StreamChunk{{Type: provider.ChunkTypeTextStart, ID: "1"},
				{Type: provider.ChunkTypeText, ID: "1", Text: `{"elements":[1,`}, tstoErrChunk("retry")}), nil
		}
		return testutil.NewMockTextStream(aosChunks(`{"elements":[2]}`)), nil
	}}
	output := ArrayOutput[float64](ArrayOutputOptions[float64]{ElementSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "number"})})
	retries := 1
	result, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "Return elements", Output: output, StreamRetries: &retries,
		OnError: tstoNoop, Internal: tstoInstantRetry()})
	if err != nil {
		t.Fatal(err)
	}
	got := aosElements(ElementStreamWithOutput[float64](result, output))
	if !reflect.DeepEqual(got, []float64{2}) {
		t.Fatalf("elements = %v", got)
	}
	if out := result.Output(); !reflect.DeepEqual(out, []float64{2}) {
		t.Fatalf("output = %#v", out)
	}
}

type aosOverrideOutput struct {
	Output[[]float64, []float64]
	mu    sync.Mutex
	calls int
}

func (o *aosOverrideOutput) ParsePartialOutput(context.Context, ParsePartialOutputOptions) (*PartialOutput[[]float64], error) {
	o.mu.Lock()
	o.calls++
	o.mu.Unlock()
	return &PartialOutput[[]float64]{Partial: []float64{99}}, nil
}

// TS: packages/ai/src/generate-text/array-output-stream.test.ts :: honors an overridden partial parser on a built-in array output
func TestTSPortCore9_ArrayStreamHonorsOverriddenPartialParser(t *testing.T) {
	base := ArrayOutput[float64](ArrayOutputOptions[float64]{ElementSchema: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "number"})})
	output := &aosOverrideOutput{Output: base}
	result, err := StreamText(context.Background(), StreamTextOptions{Model: aosModelFor(`{"elements":[1]}`), Prompt: "Return elements", Output: output})
	if err != nil {
		t.Fatal(err)
	}
	got := aosElements(ElementStreamWithOutput[float64](result, output))
	if !reflect.DeepEqual(got, []float64{99}) || output.calls == 0 {
		t.Fatalf("elements = %v, parser calls = %d", got, output.calls)
	}
}
