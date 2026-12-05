package ai

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/jsonparser"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type r103coreArgs struct {
	Name string `json:"name"`
	Sub  struct {
		A int `json:"a"`
	} `json:"sub"`
}

// A SchemaFor schema put in a request body (a tool's Parameters marshaled
// directly, as several providers do) must serialize as the closed schema the
// model is sent, as the SimpleJSONSchema it replaced did.
func TestR103coreSchemaForMarshalsAsTheSchema(t *testing.T) {
	data, err := json.Marshal(SchemaFor[r103coreArgs]())
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]interface{}
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := SchemaFor[r103coreArgs]().Validator().JSONSchema()
	wantData, _ := json.Marshal(want)
	var wantMap map[string]interface{}
	_ = json.Unmarshal(wantData, &wantMap)
	if !reflect.DeepEqual(got, wantMap) || got["additionalProperties"] != false || got["type"] != "object" {
		t.Fatalf("marshaled schema = %s", data)
	}
	data, err = json.Marshal(map[string]interface{}{"parameters": SchemaFor[r103coreArgs]()})
	if err != nil || string(data) == `{"parameters":{}}` {
		t.Fatalf("embedded schema = %s, %v", data, err)
	}
}

// zod's parse returns an object without the keys the schema does not declare;
// the legacy object paths (GenerateObject / StreamObject final and array
// elements) and the partial typed output keep none of them.
func TestR103coreObjectPathsStripUndeclaredKeys(t *testing.T) {
	s := SchemaFor[r103coreArgs]()
	obj, _, _, err := parseStreamFinal(ObjectModeObject, s, nil, `{"name":"a","NAME":"b","extra":1,"sub":{"a":1,"b":2}}`)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"name": "a", "sub": map[string]interface{}{"a": float64(1)}}
	if !reflect.DeepEqual(obj, want) {
		t.Fatalf("object = %#v", obj)
	}
	_, arr, _, err := parseStreamFinal(ObjectModeArray, s, nil, `{"elements":[{"name":"a","x":1,"sub":{"a":1}}]}`)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range arr {
		if _, has := e.(map[string]interface{})["x"]; has {
			t.Fatalf("array element kept an undeclared key: %#v", e)
		}
	}
	// A partial element of an array stream.
	pr, ok := parseStreamPartial(ObjectModeArray, s, nil, jsonparser.ParsePartialJSON(`{"elements":[{"name":"a","x":1,"sub":{"a":1}},{"na`))
	if !ok {
		t.Fatal("no partial")
	}
	if _, has := pr.([]interface{})[0].(map[string]interface{})["x"]; has {
		t.Fatalf("partial element kept an undeclared key: %#v", pr)
	}
	// Typed partial output decodes without a case-colliding undeclared key.
	out := ObjectOutput[r103coreArgs](ObjectOutputOptions{Schema: s})
	partial, err := out.ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: `{"name":"a","NAME":"b"`})
	if err != nil || partial == nil || partial.Partial.Name != "a" {
		t.Fatalf("partial = %#v, %v", partial, err)
	}
}

// A plain tool whose Parameters is a SchemaFor schema gets the parsed input
// without undeclared keys (zod z.object strip), as a typed tool does.
func TestR103coreSchemaForParametersToolStripsInput(t *testing.T) {
	tool := types.Tool{Name: "t", Parameters: SchemaFor[r103coreArgs]()}
	call := types.ToolCall{ID: "1", ToolName: "t", Arguments: map[string]interface{}{"name": "a", "NAME": "b", "extra": true, "sub": map[string]interface{}{"a": 1.0}}}
	parsed, _, err := doParseToolCall(call, []types.Tool{tool})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(parsed.Arguments, map[string]interface{}{"name": "a", "sub": map[string]interface{}{"a": 1.0}}) {
		t.Fatalf("arguments = %#v", parsed.Arguments)
	}
}

// An aborted StreamText run reports the finished steps to the telemetry
// abort event with their runtime context restricted, and SensitiveRuntimeContext
// (Go) empties it even for included keys.
func TestR103coreAbortStepsHideSensitiveRuntimeContext(t *testing.T) {
	for _, sensitive := range []bool{false, true} {
		rec := &r102telRecorder{}
		settings := &telemetry.Options{
			Integrations:          []telemetry.TelemetryIntegration{rec},
			IncludeRuntimeContext: map[string]bool{"keep": true},
		}
		ctx, cancel := context.WithCancel(context.Background())
		calls := 0
		model := &testutil.MockLanguageModel{
			ProviderName: "prov", ModelName: "mod",
			DoStreamFunc: func(c context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
				calls++
				if calls == 1 {
					return testutil.NewMockTextStream([]provider.StreamChunk{
						{Type: provider.ChunkTypeToolCall, ToolCall: &types.ToolCall{ID: "c1", ToolName: "t", Arguments: map[string]interface{}{}}},
						{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls},
					}), nil
				}
				cancel()
				return nil, context.Canceled
			},
		}
		tool := types.Tool{Name: "t", Parameters: map[string]interface{}{"type": "object"},
			Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
				return "ok", nil
			}}
		r, err := StreamText(ctx, StreamTextOptions{Model: model, Prompt: "hi", Telemetry: settings, Tools: []types.Tool{tool},
			StopWhen:       []StopCondition{StepCountIs(3)},
			RuntimeContext: map[string]interface{}{"keep": "kept-r103"}, SensitiveRuntimeContext: sensitive})
		if err != nil {
			t.Fatal(err)
		}
		_ = r.ConsumeStream()
		if len(rec.aborts) != 1 || len(rec.aborts[0].Steps) != 1 {
			t.Fatalf("sensitive=%v: aborts = %+v", sensitive, rec.aborts)
		}
		got := r102telJSON(t, rec.aborts[0].Steps[0].RuntimeContext)
		if sensitive && strings.Contains(got, "kept-r103") {
			t.Fatalf("sensitive runtime context in the abort step: %s", got)
		}
		if !sensitive && !strings.Contains(got, "kept-r103") {
			t.Fatalf("included key missing from the abort step: %s", got)
		}
	}
}

// r103coreBlockingCloseStream is a TextStream whose Close waits for its
// reader goroutine, which ends only when the call's context does.
type r103coreBlockingCloseStream struct {
	ctx  context.Context
	sent bool
}

func (s *r103coreBlockingCloseStream) Next() (*provider.StreamChunk, error) {
	if !s.sent {
		s.sent = true
		return &provider.StreamChunk{Type: provider.ChunkTypeText, Text: "a"}, nil
	}
	<-s.ctx.Done()
	return nil, s.ctx.Err()
}
func (s *r103coreBlockingCloseStream) Err() error { return nil }
func (s *r103coreBlockingCloseStream) Close() error {
	<-s.ctx.Done()
	return nil
}

// Close cancels the generation before it closes the provider stream, so a
// stream whose Close waits for the call's context returns.
func TestR103coreCloseCancelsBeforeClosingTheProviderStream(t *testing.T) {
	model := &testutil.MockLanguageModel{
		ProviderName: "prov", ModelName: "mod",
		DoStreamFunc: func(c context.Context, _ *provider.GenerateOptions) (provider.TextStream, error) {
			return &r103coreBlockingCloseStream{ctx: c}, nil
		},
	}
	r, err := StreamText(context.Background(), StreamTextOptions{Model: model, Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	for range r.AllChunks(context.Background()) {
		break // the first chunk is in; the stream now waits for its context
	}
	done := make(chan error, 1)
	go func() { done <- r.Close() }()
	select {
	case <-done:
	case <-time.After(20 * time.Second):
		t.Fatal("Close did not return: the provider stream was closed before the generation was cancelled")
	}
}
