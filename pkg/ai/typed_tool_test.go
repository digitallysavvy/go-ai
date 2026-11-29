package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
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

type ttBase struct {
	ID string `json:"id"`
}

type ttAddress struct {
	City string `json:"city"`
	Zip  *int   `json:"zip,omitempty"`
}

type ttInput struct {
	ttBase
	Names   []string        `json:"names"`
	Items   []ttAddress     `json:"items,omitempty"`
	Matrix  [][]int         `json:"matrix,omitempty"`
	Kind    string          `json:"kind" validate:"oneof=a b"`
	Count   int             `json:"count,omitempty"`
	Ratio   float64         `json:"ratio,omitempty"`
	When    time.Time       `json:"when,omitzero"`
	Raw     json.RawMessage `json:"raw,omitempty"`
	Opt     *string         `json:"opt,omitempty"`
	Skipped string          `json:"-"`
}

type ttCelsius float64

func (c *ttCelsius) UnmarshalJSON(b []byte) error {
	var s string
	if err := json.Unmarshal(b, &s); err != nil {
		return err
	}
	if !strings.HasSuffix(s, "C") {
		return errors.New("want a value like 21C")
	}
	var f float64
	if err := json.Unmarshal([]byte(strings.TrimSuffix(s, "C")), &f); err != nil {
		return err
	}
	*c = ttCelsius(f)
	return nil
}

type ttCustom struct {
	Temp ttCelsius `json:"temp"`
}

func ttEcho[In any](ctx context.Context, in In, _ types.ToolExecutionOptions) (In, error) {
	return in, nil
}

// parse runs the pipeline's own validation path for one call.
func ttParse(t *testing.T, tool types.Tool, args map[string]interface{}) (types.ToolCall, error) {
	t.Helper()
	call, _, err := doParseToolCall(types.ToolCall{ID: "c", ToolName: tool.Name, Arguments: args}, []types.Tool{tool})
	return call, err
}

func ttRun(t *testing.T, tool types.Tool, args map[string]interface{}) (interface{}, error) {
	t.Helper()
	call, err := ttParse(t, tool, args)
	if err != nil {
		return nil, err
	}
	return tool.Execute(context.Background(), call.Arguments, types.ToolExecutionOptions{ToolCallID: "c"})
}

func TestNewToolDecodesInput(t *testing.T) {
	tool := MustNewTool("t", "d", ttEcho[ttInput])
	tests := []struct {
		name string
		args map[string]interface{}
		want func(t *testing.T, got ttInput)
	}{
		{
			name: "array of strings",
			args: map[string]interface{}{"id": "1", "names": []interface{}{"a", "b"}, "kind": "a"},
			want: func(t *testing.T, got ttInput) {
				if !reflect.DeepEqual(got.Names, []string{"a", "b"}) || got.ID != "1" {
					t.Fatalf("got %+v", got)
				}
			},
		},
		{
			name: "array of structs, pointer field and nested slices",
			args: map[string]interface{}{
				"id": "1", "names": []interface{}{}, "kind": "b",
				"items":  []interface{}{map[string]interface{}{"city": "Oslo", "zip": 150.0}, map[string]interface{}{"city": "Rome"}},
				"matrix": []interface{}{[]interface{}{1.0, 2.0}, []interface{}{3.0}},
			},
			want: func(t *testing.T, got ttInput) {
				if len(got.Items) != 2 || got.Items[0].City != "Oslo" || got.Items[0].Zip == nil || *got.Items[0].Zip != 150 || got.Items[1].Zip != nil {
					t.Fatalf("items = %+v", got.Items)
				}
				if !reflect.DeepEqual(got.Matrix, [][]int{{1, 2}, {3}}) {
					t.Fatalf("matrix = %v", got.Matrix)
				}
			},
		},
		{
			name: "numbers follow field types",
			args: map[string]interface{}{"id": "1", "names": []interface{}{}, "kind": "a", "count": 42.0, "ratio": 0.5},
			want: func(t *testing.T, got ttInput) {
				if got.Count != 42 || got.Ratio != 0.5 {
					t.Fatalf("got %+v", got)
				}
			},
		},
		{
			name: "time.Time, RawMessage and optional pointer",
			args: map[string]interface{}{"id": "1", "names": []interface{}{}, "kind": "a", "when": "2024-05-06T07:08:09Z", "raw": map[string]interface{}{"k": []interface{}{1.0}}, "opt": "x"},
			want: func(t *testing.T, got ttInput) {
				if !got.When.Equal(time.Date(2024, 5, 6, 7, 8, 9, 0, time.UTC)) {
					t.Fatalf("when = %v", got.When)
				}
				if string(got.Raw) != `{"k":[1]}` || got.Opt == nil || *got.Opt != "x" {
					t.Fatalf("raw = %s opt = %v", got.Raw, got.Opt)
				}
			},
		},
		{
			name: "json:\"-\" fields are not decoded",
			args: map[string]interface{}{"id": "1", "names": []interface{}{}, "kind": "a"},
			want: func(t *testing.T, got ttInput) {
				if got.Skipped != "" || got.ID != "1" {
					t.Fatalf("got %+v", got)
				}
			},
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out, err := ttRun(t, tool, tc.args)
			if err != nil {
				t.Fatalf("error: %v", err)
			}
			got, ok := out.(ttInput)
			if !ok {
				t.Fatalf("result type %T, want ttInput (unchanged Out)", out)
			}
			tc.want(t, got)
		})
	}
}

func TestNewToolInvalidInputIsInvalidToolInput(t *testing.T) {
	tool := MustNewTool("t", "d", ttEcho[ttInput])
	custom := MustNewTool("c", "d", ttEcho[ttCustom])
	valid := func() map[string]interface{} {
		return map[string]interface{}{"id": "1", "names": []interface{}{"a"}, "kind": "a"}
	}
	with := func(k string, v interface{}) map[string]interface{} {
		m := valid()
		m[k] = v
		return m
	}
	tests := []struct {
		name string
		tool types.Tool
		args map[string]interface{}
	}{
		{"missing required", tool, map[string]interface{}{"kind": "a"}},
		{"nil input", tool, nil},
		{"empty input", tool, map[string]interface{}{}},
		{"wrong type", tool, with("names", "not-an-array")},
		{"wrong element type", tool, with("names", []interface{}{1.0})},
		{"bad enum", tool, with("kind", "z")},
		{"null for non-pointer", tool, with("count", nil)},
		{"fractional integer", tool, with("count", 1.5)},
		{"bad time passes nothing", tool, with("when", "yesterday")},
		{"passes schema, fails decode", custom, map[string]interface{}{"temp": 21.0}},
		{"custom UnmarshalJSON error", custom, map[string]interface{}{"temp": "21F"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ttParse(t, tc.tool, tc.args)
			var invalid *InvalidToolInputError
			if !errors.As(err, &invalid) {
				t.Fatalf("error = %v (%T), want *InvalidToolInputError", err, err)
			}
			var verr interface{ ErrorName() string }
			if !errors.As(invalid.Cause, &verr) || verr.ErrorName() != "AI_TypeValidationError" {
				t.Fatalf("cause = %v, want a type validation error", invalid.Cause)
			}
		})
	}
}

func TestNewToolValidInputEdges(t *testing.T) {
	type allOptional struct {
		A string `json:"a,omitempty"`
	}
	tool := MustNewTool("t", "d", ttEcho[allOptional])
	for _, args := range []map[string]interface{}{nil, {}, {"a": "x"}} {
		out, err := ttRun(t, tool, args)
		if err != nil {
			t.Fatalf("args %v: %v", args, err)
		}
		if _, ok := out.(allOptional); !ok {
			t.Fatalf("result %T", out)
		}
	}
	// Execute is also safe for a nil input when the validator was replaced.
	if _, err := tool.Execute(context.Background(), nil, types.ToolExecutionOptions{}); err != nil {
		t.Fatalf("nil input: %v", err)
	}
	if _, err := tool.ValidateInput(nil); err != nil {
		t.Fatalf("ValidateInput(nil): %v", err)
	}
}

func TestNewToolInputTypes(t *testing.T) {
	type s struct{ A string }
	tests := []struct {
		name string
		err  bool
		fn   func() (types.Tool, error)
	}{
		{"struct", false, func() (types.Tool, error) { return NewTool("t", "", ttEcho[s]) }},
		{"pointer to struct", false, func() (types.Tool, error) { return NewTool("t", "", ttEcho[*s]) }},
		{"string map", false, func() (types.Tool, error) { return NewTool("t", "", ttEcho[map[string]int]) }},
		{"int map", true, func() (types.Tool, error) { return NewTool("t", "", ttEcho[map[int]int]) }},
		{"string", true, func() (types.Tool, error) { return NewTool("t", "", ttEcho[string]) }},
		{"slice", true, func() (types.Tool, error) { return NewTool("t", "", ttEcho[[]string]) }},
		{"any", true, func() (types.Tool, error) { return NewTool("t", "", ttEcho[any]) }},
		{"empty name", true, func() (types.Tool, error) { return NewTool("", "", ttEcho[s]) }},
		{"nil execute", true, func() (types.Tool, error) {
			return NewTool[s, string]("t", "", nil)
		}},
		{"nil streaming execute", true, func() (types.Tool, error) {
			return NewStreamingTool[s, string]("t", "", nil)
		}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tool, err := tc.fn()
			if (err != nil) != tc.err {
				t.Fatalf("err = %v, want error %v", err, tc.err)
			}
			if err != nil && tool.Execute != nil {
				t.Fatal("a failed construction must return a zero tool")
			}
		})
	}
	t.Run("Must panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("MustNewTool did not panic")
			}
		}()
		MustNewTool("t", "", ttEcho[string])
	})
	t.Run("MustStreaming panics", func(t *testing.T) {
		defer func() {
			if recover() == nil {
				t.Fatal("MustNewStreamingTool did not panic")
			}
		}()
		MustNewStreamingTool[string, string]("t", "", nil)
	})
}

func TestNewToolSchemaForModel(t *testing.T) {
	tool := MustNewTool("t", "does things", ttEcho[ttInput])
	if tool.Name != "t" || tool.Description != "does things" {
		t.Fatalf("tool = %+v", tool)
	}
	m, ok := schema.ParametersMap(tool.Parameters)
	if !ok {
		t.Fatal("no parameters map")
	}
	props := m["properties"].(map[string]interface{})
	for _, key := range []string{"id", "names", "items", "matrix", "kind", "when", "raw"} {
		if _, ok := props[key]; !ok {
			t.Errorf("property %q missing from %v", key, props)
		}
	}
	if _, ok := props["Skipped"]; ok {
		t.Error("json:\"-\" field in schema")
	}
	// every array carries items
	for _, key := range []string{"names", "items", "matrix"} {
		p := props[key].(map[string]interface{})
		if _, ok := p["items"]; !ok {
			t.Errorf("array %q has no items: %v", key, p)
		}
	}
	if enum, _ := props["kind"].(map[string]interface{})["enum"].([]interface{}); len(enum) != 2 {
		t.Errorf("kind enum = %v", props["kind"])
	}
	if req, _ := m["required"].([]interface{}); len(req) == 0 {
		// required may be []string depending on the generator
		if reqS, _ := m["required"].([]string); len(reqS) != 3 {
			t.Errorf("required = %v", m["required"])
		}
	}
}

func TestNewToolWithToolSchema(t *testing.T) {
	type in struct {
		Q string `json:"q"`
	}
	// The default is SchemaFor: q has no omitempty, so it is required.
	def := MustNewTool("t", "", ttEcho[in])
	if _, err := ttParse(t, def, map[string]interface{}{}); err == nil {
		t.Fatal("default schema marks q required: want an invalid input error")
	}
	// WithToolSchema overrides it: a hand-written schema with no required keys.
	open := schema.NewSimpleJSONSchema(map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"q": map[string]interface{}{"type": "string"}},
	})
	tool := MustNewTool("t", "", ttEcho[in], WithToolSchema(open), nil)
	if _, err := ttParse(t, tool, map[string]interface{}{}); err != nil {
		t.Fatalf("override schema accepts a missing q: %v", err)
	}
	if _, err := ttRun(t, tool, map[string]interface{}{"q": "x"}); err != nil {
		t.Fatal(err)
	}
	if _, err := NewTool("t", "", ttEcho[in], WithToolSchema(&schema.SimpleJSONSchema{})); err == nil {
		t.Fatal("a schema without a validator must be an error")
	}
}

func TestNewToolFieldsStaySettable(t *testing.T) {
	tool := MustNewTool("t", "", ttEcho[ttCustom])
	strict := true
	tool.Title = "T"
	tool.Strict = &strict
	tool.ToolApproval = true
	tool.ToModelOutput = func(context.Context, types.ToModelOutputOptions) (*types.ToolResultOutput, error) { return nil, nil }
	if _, err := ttRun(t, tool, map[string]interface{}{"temp": "3C"}); err != nil {
		t.Fatal(err)
	}
}

func TestNewToolExecuteError(t *testing.T) {
	boom := errors.New("boom")
	tool := MustNewTool("t", "", func(context.Context, ttCustom, types.ToolExecutionOptions) (string, error) {
		return "partial", boom
	})
	out, err := ttRun(t, tool, map[string]interface{}{"temp": "3C"})
	if !errors.Is(err, boom) || out != nil {
		t.Fatalf("out = %v err = %v", out, err)
	}
}

func TestNewToolPassesOptions(t *testing.T) {
	tool := MustNewTool("t", "", func(_ context.Context, _ ttCustom, o types.ToolExecutionOptions) (string, error) {
		return o.ToolCallID, nil
	})
	out, err := ttRun(t, tool, map[string]interface{}{"temp": "3C"})
	if err != nil || out != "c" {
		t.Fatalf("out = %v err = %v", out, err)
	}
}

func TestNewToolMapInput(t *testing.T) {
	tool := MustNewTool("t", "", ttEcho[map[string]int])
	out, err := ttRun(t, tool, map[string]interface{}{"a": 1.0, "b": 2.0})
	if err != nil || !reflect.DeepEqual(out, map[string]int{"a": 1, "b": 2}) {
		t.Fatalf("out = %v err = %v", out, err)
	}
	if _, err := ttParse(t, tool, map[string]interface{}{"a": "x"}); err == nil {
		t.Fatal("string value for an int map must be invalid")
	}
}

func TestNewToolPointerInput(t *testing.T) {
	tool := MustNewTool("t", "", func(_ context.Context, in *ttCustom, _ types.ToolExecutionOptions) (float64, error) {
		return float64(in.Temp), nil
	})
	out, err := ttRun(t, tool, map[string]interface{}{"temp": "3.5C"})
	if err != nil || out != 3.5 {
		t.Fatalf("out = %v err = %v", out, err)
	}
}

func TestNewStreamingTool(t *testing.T) {
	type in struct {
		N int `json:"n"`
	}
	tool := MustNewStreamingTool("t", "", func(_ context.Context, in in, _ types.ToolExecutionOptions) iter.Seq2[int, error] {
		return func(yield func(int, error) bool) {
			for i := 1; i <= in.N; i++ {
				if !yield(i, nil) {
					return
				}
			}
		}
	})
	call, err := ttParse(t, tool, map[string]interface{}{"n": 3.0})
	if err != nil {
		t.Fatal(err)
	}
	var prelim []interface{}
	out, err := tool.Execute(context.Background(), call.Arguments, types.ToolExecutionOptions{OnPreliminaryResult: func(o interface{}) { prelim = append(prelim, o) }})
	if err != nil || out != 3 || !reflect.DeepEqual(prelim, []interface{}{1, 2, 3}) {
		t.Fatalf("out = %v prelim = %v err = %v", out, prelim, err)
	}
	if _, err := ttParse(t, tool, map[string]interface{}{}); err == nil {
		t.Fatal("missing n must be invalid")
	}
	// A decode failure inside Execute (validator replaced) is a tool error.
	tool.ValidateInput = nil
	if _, err := tool.Execute(context.Background(), map[string]interface{}{"n": "x"}, types.ToolExecutionOptions{}); err == nil {
		t.Fatal("undecodable input must error")
	}
	boom := errors.New("boom")
	failing := MustNewStreamingTool("f", "", func(context.Context, in, types.ToolExecutionOptions) iter.Seq2[int, error] {
		return func(yield func(int, error) bool) { yield(0, boom) }
	})
	if _, err := failing.Execute(context.Background(), map[string]interface{}{"n": 1.0}, types.ToolExecutionOptions{}); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

func ttModel(calls []types.ToolCall, onSecondPrompt func(*provider.GenerateOptions)) *testutil.MockLanguageModel {
	var mu sync.Mutex
	n := 0
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(_ context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
			mu.Lock()
			n++
			step := n
			mu.Unlock()
			if step == 1 {
				return &types.GenerateResult{ToolCalls: calls, FinishReason: types.FinishReasonToolCalls}, nil
			}
			if onSecondPrompt != nil {
				onSecondPrompt(opts)
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
	}
}

func TestNewToolGenerateTextEndToEnd(t *testing.T) {
	type in struct {
		Cities []string `json:"cities"`
	}
	var mu sync.Mutex
	var seen []string
	tool := MustNewTool("weather", "weather", func(_ context.Context, in in, _ types.ToolExecutionOptions) (map[string]int, error) {
		mu.Lock()
		defer mu.Unlock()
		seen = append(seen, in.Cities...)
		return map[string]int{"n": len(in.Cities)}, nil
	})
	var sentTools []types.Tool
	model := ttModel([]types.ToolCall{{
		ID: "1", ToolName: "weather",
		RawArguments: `{"cities":["Oslo","Rome"]}`,
	}}, nil)
	inner := model.DoGenerateFunc
	model.DoGenerateFunc = func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
		if sentTools == nil {
			sentTools = opts.Tools
		}
		return inner(ctx, opts)
	}
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Text != "done" || len(res.Steps) != 2 || len(res.Steps[0].ToolResults) != 1 {
		t.Fatalf("text = %q steps = %d", res.Text, len(res.Steps))
	}
	tr := res.Steps[0].ToolResults[0]
	if tr.Error != nil || !reflect.DeepEqual(tr.Result, map[string]int{"n": 2}) {
		t.Fatalf("tool result = %+v", tr)
	}
	if !reflect.DeepEqual(seen, []string{"Oslo", "Rome"}) {
		t.Fatalf("seen = %v", seen)
	}
	if len(sentTools) != 1 || sentTools[0].Name != "weather" {
		t.Fatalf("model tools = %+v", sentTools)
	}
}

func TestNewToolGenerateTextInvalidCall(t *testing.T) {
	type in struct {
		Cities []string `json:"cities"`
	}
	executed := false
	tool := MustNewTool("weather", "", func(context.Context, in, types.ToolExecutionOptions) (string, error) {
		executed = true
		return "x", nil
	})
	model := ttModel([]types.ToolCall{{ID: "1", ToolName: "weather", RawArguments: `{"cities":"Oslo"}`}}, nil)
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)}})
	if err != nil {
		t.Fatal(err)
	}
	if executed {
		t.Fatal("execute ran for an invalid call")
	}
	var toolErr *types.ToolErrorContent
	for _, part := range res.Steps[0].Content {
		if e, ok := part.(types.ToolErrorContent); ok {
			toolErr = &e
		}
	}
	if toolErr == nil {
		t.Fatalf("no tool-error part in %+v", res.Steps[0].Content)
	}
	var invalid *InvalidToolInputError
	if !errors.As(toolErr.Err, &invalid) {
		t.Fatalf("error = %v", toolErr.Err)
	}
}

func TestNewToolParallelCalls(t *testing.T) {
	type in struct {
		N int `json:"n"`
	}
	var mu sync.Mutex
	total := 0
	tool := MustNewTool("add", "", func(_ context.Context, in in, _ types.ToolExecutionOptions) (int, error) {
		mu.Lock()
		defer mu.Unlock()
		total += in.N
		return in.N * 2, nil
	})
	var calls []types.ToolCall
	for i := 1; i <= 20; i++ {
		calls = append(calls, types.ToolCall{ID: string(rune('a' + i)), ToolName: "add", RawArguments: `{"n":` + itoa(i) + `}`})
	}
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: ttModel(calls, nil), Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)}})
	if err != nil {
		t.Fatal(err)
	}
	trs := res.Steps[0].ToolResults
	if len(trs) != 20 || total != 210 {
		t.Fatalf("results = %d total = %d", len(trs), total)
	}
	for i, r := range trs {
		if r.Error != nil || r.Result != (i+1)*2 {
			t.Fatalf("result %d = %+v", i, r)
		}
	}

	// The same tool value used from many goroutines.
	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			out, err := ttRun(t, tool, map[string]interface{}{"n": 1.0})
			if err != nil || out != 2 {
				t.Errorf("out = %v err = %v", out, err)
			}
		}()
	}
	wg.Wait()
}

func itoa(i int) string {
	b, _ := json.Marshal(i)
	return string(b)
}

func TestNewToolUsesSchemaFor(t *testing.T) {
	tool := MustNewTool("t", "", ttEcho[ttInput])
	pm, _ := schema.ParametersMap(tool.Parameters)
	got, _ := json.Marshal(pm)
	want, _ := json.Marshal(SchemaFor[ttInput]().Validator().JSONSchema())
	if string(got) != string(want) {
		t.Fatalf("tool schema differs from SchemaFor:\n%s\n%s", got, want)
	}
	// the same required rule as ObjectOutput: a field without omitempty is required
	_, err := ttParse(t, tool, map[string]interface{}{"id": "1", "kind": "a"})
	if err == nil {
		t.Fatal("names is required by the unified rule")
	}
}

func TestNewToolRecursiveInput(t *testing.T) {
	tool := MustNewTool("t", "", ttEcho[sfNode])
	out, err := ttRun(t, tool, map[string]interface{}{
		"name": "r",
		"children": []interface{}{
			map[string]interface{}{"name": "c", "children": []interface{}{}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if n := out.(sfNode); len(n.Children) != 1 || n.Children[0].Name != "c" {
		t.Fatalf("out = %+v", n)
	}
}

// TS zodSchema sends a closed schema but validates with zod, whose object
// parse strips unknown keys: an extra key is not an invalid call.
func TestNewToolIgnoresUnknownKeys(t *testing.T) {
	type in struct {
		A string `json:"a"`
	}
	tool := MustNewTool("t", "", ttEcho[in])
	got, err := ttRun(t, tool, map[string]interface{}{"a": "x", "extra": true})
	if err != nil || got.(in).A != "x" {
		t.Fatalf("got %v, %v", got, err)
	}
	// json:"-" and unexported fields are not in the schema: a model key for them is ignored, never set.
	type skip struct {
		A string `json:"a"`
		S string `json:"-"`
		u string
	}
	got, err = ttRun(t, MustNewTool("t", "", ttEcho[skip]), map[string]interface{}{"a": "x", "S": "s", "u": "u"})
	if err != nil || got.(skip).S != "" || got.(skip).u != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
	// A wrong type still fails.
	if _, err := ttParse(t, tool, map[string]interface{}{"a": 1}); err == nil {
		t.Fatal("a wrong type must make the call invalid")
	}
}

func TestNewToolStrictEndToEndSendsClosedSchema(t *testing.T) {
	type addr struct {
		City string `json:"city"`
	}
	type in struct {
		Addrs []addr          `json:"addrs"`
		Tree  *sfNode         `json:"tree,omitempty"`
		Tags  map[string]addr `json:"tags,omitempty"`
	}
	strict := true
	tool := MustNewTool("t", "d", ttEcho[in])
	tool.Strict = &strict
	var sent []types.Tool
	model := ttModel([]types.ToolCall{{ID: "1", ToolName: "t", RawArguments: `{"addrs":[{"city":"Oslo"}]}`}}, nil)
	inner := model.DoGenerateFunc
	model.DoGenerateFunc = func(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
		if sent == nil {
			sent = opts.Tools
		}
		return inner(ctx, opts)
	}
	res, err := GenerateText(context.Background(), GenerateTextOptions{Model: model, Prompt: "hi", Tools: []types.Tool{tool}, StopWhen: []StopCondition{StepCountIs(3)}})
	if err != nil {
		t.Fatal(err)
	}
	if res.Steps[0].ToolResults[0].Error != nil {
		t.Fatalf("tool error: %v", res.Steps[0].ToolResults[0].Error)
	}
	if len(sent) != 1 || sent[0].Strict == nil || !*sent[0].Strict {
		t.Fatalf("sent tools = %+v", sent)
	}
	pm, _ := schema.ParametersMap(sent[0].Parameters)
	var open []string
	var walk func(path string, n interface{})
	walk = func(path string, n interface{}) {
		switch m := n.(type) {
		case map[string]interface{}:
			if m["type"] == "object" {
				if m["properties"] != nil && m["additionalProperties"] != false {
					open = append(open, path)
				}
			}
			for k, v := range m {
				walk(path+"/"+k, v)
			}
		case []interface{}:
			for i, v := range m {
				walk(fmt.Sprintf("%s/%d", path, i), v)
			}
		}
	}
	walk("", pm)
	if len(open) != 0 {
		t.Fatalf("struct objects not closed: %v\n%v", open, pm)
	}
	if pm["additionalProperties"] != false {
		t.Fatalf("root not closed: %v", pm)
	}
	tags := pm["properties"].(map[string]interface{})["tags"].(map[string]interface{})
	if _, ok := tags["additionalProperties"].(map[string]interface{}); !ok {
		t.Fatalf("a map keeps its value schema: %v", tags)
	}
}
