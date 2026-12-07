package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r104coreFlat struct {
	Name string `json:"name"`
	Age  int    `json:"age"`
}

type r104coreNode struct {
	Name     string         `json:"name"`
	Children []r104coreNode `json:"children,omitempty"`
}

type r104coreKinds struct {
	Color  string                  `json:"color" validate:"oneof=red green"`
	Opt    *string                 `json:"opt,omitempty"`
	Tags   []string                `json:"tags"`
	Attrs  map[string]int          `json:"attrs"`
	Nested r104coreFlat            `json:"nested"`
	Nodes  []r104coreNode          `json:"nodes"`
	When   time.Time               `json:"when"`
	ByName map[string]r104coreFlat `json:"byName"`
}

// A collision-prone declared name: encoding/json decodes the keys in sorted
// order, so an undeclared "name" arrives after the declared "Name" and wins
// unless the strip removed it.
type r104coreCapital struct {
	Name string `json:"Name"`
}

func r104coreMarshalPair[T any](t *testing.T) (got, want []byte) {
	t.Helper()
	s := SchemaFor[T]()
	got, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	want, ok, err := schema.MarshalSchema(s)
	if err != nil || !ok {
		t.Fatalf("MarshalSchema: %v %v", ok, err)
	}
	return got, want
}

// json.Marshal of a SchemaFor schema writes the bytes the provider conversion
// path (schema.MarshalSchema) writes, for every kind of type.
func TestR104coreSchemaForMarshalEqualsConversionPath(t *testing.T) {
	cases := map[string][2][]byte{}
	add := func(name string, got, want []byte) { cases[name] = [2][]byte{got, want} }
	g, w := r104coreMarshalPair[r104coreFlat](t)
	add("flat", g, w)
	g, w = r104coreMarshalPair[r104coreNode](t)
	add("recursive", g, w)
	g, w = r104coreMarshalPair[r104coreKinds](t)
	add("kinds", g, w)
	g, w = r104coreMarshalPair[[]r104coreFlat](t)
	add("slice", g, w)
	g, w = r104coreMarshalPair[map[string]r104coreFlat](t)
	add("map", g, w)
	for name, c := range cases {
		if !bytes.Equal(c[0], c[1]) || len(c[0]) < 3 {
			t.Errorf("%s: json.Marshal = %s, conversion path = %s", name, c[0], c[1])
		}
	}
	var recursive map[string]interface{}
	_ = json.Unmarshal(cases["recursive"][0], &recursive)
	if _, ok := recursive["definitions"]; !ok {
		t.Errorf("recursive schema lost its definitions: %s", cases["recursive"][0])
	}
	// A nil or zero schema is not a panic.
	var nilSchema *sfSchema
	if b, err := json.Marshal(nilSchema); err != nil || string(b) != "null" {
		t.Errorf("nil *sfSchema = %s, %v", b, err)
	}
	if b, err := json.Marshal(&sfSchema{}); err != nil || string(b) != "{}" {
		t.Errorf("zero sfSchema = %s, %v", b, err)
	}
	var nilValidator *sfValidator
	if b, err := nilValidator.MarshalJSON(); err != nil || string(b) != "{}" {
		t.Errorf("nil sfValidator = %s, %v", b, err)
	}
}

// The undeclared key never reaches the typed partial output, the partial
// array elements of ArrayOutput, or the elements of an array object stream.
func TestR104coreStripReachesEveryTypedPath(t *testing.T) {
	s := SchemaFor[r104coreCapital]()
	out := ObjectOutput[r104coreCapital](ObjectOutputOptions{Schema: s})
	partial, err := out.ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: `{"Name":"a","name":"b"`})
	if err != nil || partial == nil || partial.Partial.Name != "a" {
		t.Fatalf("typed partial = %#v, %v", partial, err)
	}
	arr := ArrayOutput[r104coreCapital](ArrayOutputOptions[r104coreCapital]{ElementSchema: s})
	ap, err := arr.ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: `{"elements":[{"Name":"a","name":"b"},{"Na`})
	if err != nil || ap == nil || len(ap.Partial) != 1 || ap.Partial[0].Name != "a" {
		t.Fatalf("array partial = %#v, %v", ap, err)
	}
	p := newObjectArrayStreamParser(s)
	if !p.elementDone(`{"Name":"a","name":"b","x":1}`) {
		t.Fatal("elementDone fell back")
	}
	if !reflect.DeepEqual(p.pending, []interface{}{map[string]interface{}{"Name": "a"}}) {
		t.Fatalf("array stream element = %#v", p.pending)
	}
	// A schema that is not SchemaFor's keeps the element as it is.
	q := newObjectArrayStreamParser(schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object"}))
	if !q.elementDone(`{"x":1}`) || !reflect.DeepEqual(q.pending, []interface{}{map[string]interface{}{"x": 1.0}}) {
		t.Fatalf("hand-written schema element = %#v", q.pending)
	}
}

// The strip follows nested objects, arrays, maps and recursive definitions,
// and leaves the keys of a map alone.
func TestR104coreStripNestedShapes(t *testing.T) {
	s := SchemaFor[r104coreKinds]()
	in := `{"color":"red","tags":["a"],"attrs":{"keep":1,"also":2},"nested":{"name":"n","age":1,"junk":true},` +
		`"nodes":[{"name":"r","junk":1,"children":[{"name":"c","junk":2,"children":[{"name":"d","junk":3}]}]}],` +
		`"when":"2020-01-01T00:00:00Z","byName":{"k":{"name":"x","age":2,"junk":1}},"junk":{"a":1}}`
	obj, _, _, err := parseStreamFinal(ObjectModeObject, s, nil, in)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{
		"color": "red", "tags": []interface{}{"a"},
		"attrs":  map[string]interface{}{"keep": 1.0, "also": 2.0},
		"nested": map[string]interface{}{"name": "n", "age": 1.0},
		"nodes": []interface{}{map[string]interface{}{"name": "r", "children": []interface{}{
			map[string]interface{}{"name": "c", "children": []interface{}{map[string]interface{}{"name": "d"}}}}}},
		"when":   "2020-01-01T00:00:00Z",
		"byName": map[string]interface{}{"k": map[string]interface{}{"name": "x", "age": 2.0}},
	}
	if !reflect.DeepEqual(obj, want) {
		t.Fatalf("stripped = %#v", obj)
	}
	// A partial object that is cut mid-stream is not corrupted.
	pr := jsonparser.ParsePartialJSON(`{"color":"red","nested":{"name":"n","jun`)
	typed := ObjectOutput[r104coreKinds](ObjectOutputOptions{Schema: s})
	got, err := typed.ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: `{"color":"red","nested":{"name":"n","jun`})
	if err != nil || got == nil || got.Partial.Color != "red" || got.Partial.Nested.Name != "n" {
		t.Fatalf("partial = %#v, %v (%v)", got, err, pr.State)
	}
}

// Only a SchemaFor schema strips: a hand-written schema with additionalProperties
// unset or true keeps every key a call carries.
func TestR104coreHandWrittenSchemasKeepUnknownKeys(t *testing.T) {
	for name, params := range map[string]interface{}{
		"unset": map[string]interface{}{"type": "object", "properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}},
		"true": map[string]interface{}{"type": "object", "additionalProperties": true,
			"properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}},
		"simple": schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object",
			"properties": map[string]interface{}{"a": map[string]interface{}{"type": "string"}}}),
	} {
		tool := types.Tool{Name: "t", Parameters: params}
		call := types.ToolCall{ID: "1", ToolName: "t", Arguments: map[string]interface{}{"a": "x", "extra": 1.0}}
		parsed, _, err := doParseToolCall(call, []types.Tool{tool})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(parsed.Arguments, map[string]interface{}{"a": "x", "extra": 1.0}) {
			t.Errorf("%s: arguments = %#v", name, parsed.Arguments)
		}
	}
	// A SchemaFor tool with a nil input is not a panic and not an error for a
	// type without required fields.
	type none struct {
		A string `json:"a,omitempty"`
	}
	tool := types.Tool{Name: "t", Parameters: SchemaFor[none]()}
	if got := stripUndeclaredProviderToolInput(&tool, nil); got != nil {
		t.Errorf("nil input = %#v", got)
	}
	if got := stripUndeclaredProviderToolInput(nil, map[string]interface{}{"a": 1}); !reflect.DeepEqual(got, map[string]interface{}{"a": 1}) {
		t.Errorf("nil tool = %#v", got)
	}
}

// Close while a tool is executing cancels the tool's context and returns; a
// second Close is a no-op.
func TestR104coreCloseDuringToolExecution(t *testing.T) {
	started := make(chan struct{})
	toolDone := make(chan error, 1)
	model := &testutil.MockLanguageModel{
		ProviderName: "prov", ModelName: "mod",
		DoStreamFunc: func(c context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
			return testutil.NewMockTextStream([]provider.StreamChunk{
				{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}},
				{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
			}), nil
		},
	}
	tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
		Execute: func(ctx context.Context, _ map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			close(started)
			<-ctx.Done()
			toolDone <- ctx.Err()
			return nil, ctx.Err()
		}}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)}})
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.ConsumeStream() }()
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("the tool never started")
	}
	closed := make(chan error, 1)
	go func() {
		first := r.Close()
		_ = r.Close()
		closed <- first
	}()
	select {
	case <-closed:
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not return while a tool was executing")
	}
	select {
	case <-toolDone:
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not cancel the running tool")
	}
}

// Close racing the natural end of the stream, twice and from two goroutines.
func TestR104coreCloseRacesTheNaturalEnd(t *testing.T) {
	for i := 0; i < 20; i++ {
		model := &testutil.MockLanguageModel{
			ProviderName: "prov", ModelName: "mod",
			DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
				return testutil.NewMockTextStream([]provider.StreamChunk{
					{Type: provider.ChunkTypeText, Text: "a"},
					{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
				}), nil
			},
		}
		r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi"})
		if err != nil {
			t.Fatal(err)
		}
		var wg sync.WaitGroup
		for j := 0; j < 3; j++ {
			wg.Add(1)
			go func() { defer wg.Done(); _ = r.Close() }()
		}
		wg.Add(1)
		go func() { defer wg.Done(); _ = r.ConsumeStream() }()
		wg.Wait()
	}
}
