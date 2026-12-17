package ai

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// array-output-stream.test.ts, remaining case (helpers from
// ts_port_core9_array_output_test.go). Each TS createResult() is a fresh call.

// TS: packages/ai/src/generate-text/array-output-stream.test.ts :: %s array streaming > hands published array state back to the existing parser without duplicate partials or text
func TestTSPortCore9b_ArrayStreamNoDuplicatePartialsOrText(t *testing.T) {
	const text = `{"elements":[1,2],"other":3}`
	number := func() schema.Schema { return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "number"}) }
	wantPartials := []interface{}{[]interface{}{}, []interface{}{float64(1)}, []interface{}{float64(1), float64(2)}}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	t.Run("streamText", func(t *testing.T) {
		create := func() (*StreamTextResult, Output[[]float64, []float64]) {
			output := ArrayOutput[float64](ArrayOutputOptions[float64]{ElementSchema: number()})
			r, err := StreamText(ctx, StreamTextOptions{Model: aosModelFor(text), Prompt: "Return elements", Output: output})
			if err != nil {
				t.Fatal(err)
			}
			return r, output
		}
		r, _ := create()
		var partials []interface{}
		for p, err := range r.AllPartialOutputs(ctx) {
			if err != nil {
				t.Fatal(err)
			}
			partials = append(partials, tsp9bJSONValue(t, p))
		}
		if !reflect.DeepEqual(partials, wantPartials) {
			t.Fatalf("partials = %#v, want [[] [1] [1 2]]", partials)
		}
		r2, out2 := create()
		if got := aosElements(ElementStreamWithOutput[float64](r2, out2)); !reflect.DeepEqual(got, []float64{1, 2}) {
			t.Fatalf("elements = %v", got)
		}
		r3, _ := create()
		var sb strings.Builder
		for d, err := range r3.TextDeltas(ctx) {
			if err != nil {
				t.Fatal(err)
			}
			sb.WriteString(d)
		}
		if sb.String() != text {
			t.Fatalf("text = %q, want %q", sb.String(), text)
		}
	})

	t.Run("streamObject", func(t *testing.T) {
		create := func() *GenerateObjectResult {
			r, err := StreamObject(ctx, StreamObjectOptions{Model: aosModelFor(text), Prompt: "Return elements", Schema: number(), OutputMode: ObjectModeArray})
			if err != nil {
				t.Fatal(err)
			}
			return r
		}
		var partials []interface{}
		for _, part := range create().FullStream() {
			if part.Type == ObjectStreamPartObject {
				partials = append(partials, tsp9bJSONValue(t, part.Object))
			}
		}
		if !reflect.DeepEqual(partials, wantPartials) {
			t.Fatalf("partials = %#v, want [[] [1] [1 2]]", partials)
		}
		elements, err := create().ElementStream()
		if err != nil || !reflect.DeepEqual(elements, []interface{}{float64(1), float64(2)}) {
			t.Fatalf("elements = %#v, err = %v", elements, err)
		}
		if got := strings.Join(create().TextStream(), ""); got != "[1,2]" {
			t.Fatalf("text = %q, want [1,2]", got)
		}
	})
}

func tsp9bJSONValue(t *testing.T, v interface{}) interface{} {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// tsp9bCountingSchema is the TS superRefine(validate) spy: an object schema
// {value: string} whose validator counts its calls.
type tsp9bCountingSchema struct {
	inner schema.Validator
	mu    sync.Mutex
	calls int
}

func (s *tsp9bCountingSchema) Validator() schema.Validator { return s }
func (s *tsp9bCountingSchema) JSONSchema() map[string]interface{} {
	return s.inner.JSONSchema()
}
func (s *tsp9bCountingSchema) Validate(data interface{}) error {
	s.mu.Lock()
	s.calls++
	s.mu.Unlock()
	return s.inner.Validate(data)
}

func (s *tsp9bCountingSchema) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls
}

func newTsp9bCountingSchema() *tsp9bCountingSchema {
	return &tsp9bCountingSchema{inner: schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"},
	}).Validator()}
}

type tsp9bStringValue struct {
	Value string `json:"value"`
}

// TS: packages/ai/src/generate-text/array-output-stream.test.ts :: %s array streaming > validates each completed element once, then validates the final output with Zod %s
//
// The Zod v3 / v4 rows are one Go schema kind (a JSON schema validator), so
// each API runs once.
func TestTSPortCore9b_ArrayStreamValidatesEachElementOnceThenFinal(t *testing.T) {
	var values []tsp9bStringValue
	var plain []interface{}
	for i := 0; i < 20; i++ {
		values = append(values, tsp9bStringValue{Value: fmt.Sprintf("value %d", i)})
		plain = append(plain, map[string]interface{}{"value": fmt.Sprintf("value %d", i)})
	}
	raw, _ := json.Marshal(map[string]interface{}{"elements": values})
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	t.Run("streamText", func(t *testing.T) {
		s := newTsp9bCountingSchema()
		output := ArrayOutput[tsp9bStringValue](ArrayOutputOptions[tsp9bStringValue]{ElementSchema: s})
		r, err := StreamText(ctx, StreamTextOptions{Model: aosModelFor(string(raw)), Prompt: "Return elements", Output: output})
		if err != nil {
			t.Fatal(err)
		}
		if got := aosElements(ElementStreamWithOutput[tsp9bStringValue](r, output)); !reflect.DeepEqual(got, values) {
			t.Fatalf("elements = %v", got)
		}
		if out := r.Output(); !reflect.DeepEqual(tsp9bJSONValue(t, out), tsp9bJSONValue(t, values)) {
			t.Fatalf("output = %#v", out)
		}
		if n := s.count(); n != 40 {
			t.Fatalf("validator calls = %d, want 40", n)
		}
	})

	t.Run("streamObject", func(t *testing.T) {
		s := newTsp9bCountingSchema()
		r, err := StreamObject(ctx, StreamObjectOptions{Model: aosModelFor(string(raw)), Prompt: "Return elements", Schema: s, OutputMode: ObjectModeArray})
		if err != nil {
			t.Fatal(err)
		}
		elements, err := r.ElementStream()
		if err != nil || !reflect.DeepEqual(elements, plain) {
			t.Fatalf("elements = %#v, err = %v", elements, err)
		}
		if !reflect.DeepEqual(tsp9bJSONValue(t, r.Object), plain) {
			t.Fatalf("object = %#v", r.Object)
		}
		if n := s.count(); n != 40 {
			t.Fatalf("validator calls = %d, want 40", n)
		}
	})
}
