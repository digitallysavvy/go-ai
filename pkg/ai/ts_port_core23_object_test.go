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
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

const core23GO = "packages/ai/src/generate-object/generate-object.test.ts"

// core23ObjModel is the TS MockLanguageModelV4 with dummyResponseValues: finish stop/stop, usage
// input 10 / output 20, response {id-1, 123ms, m-1}, no warnings; text is the one text content part.
func core23ObjModel(text string, edit func(*types.GenerateResult), seen func(*provider.GenerateOptions)) *testutil.MockLanguageModel {
	return &testutil.MockLanguageModel{
		ProviderName: "mock-provider", ModelName: "mock-model-id",
		StructuredSupport: true,
		DoGenerateFunc: func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
			if seen != nil {
				seen(o)
			}
			res := &types.GenerateResult{
				Text: text, FinishReason: types.FinishReasonStop, RawFinishReason: "stop", Usage: *usage(10, 20),
				ResponseMetadata: &types.ResponseMetadata{ID: "id-1", Timestamp: time.UnixMilli(123), ModelID: "m-1"},
			}
			if edit != nil {
				edit(res)
			}
			return res, nil
		},
	}
}

// core23ContentSchema is z.object({content: z.string()}) as zod 4 emits it (draft-07 $schema included).
func core23ContentSchema() schema.Schema {
	return schema.NewSimpleJSONSchema(core23WantSchema())
}

// core23WantSchema is the JSON schema zod produces for z.object({content: z.string()}).
func core23WantSchema() map[string]interface{} {
	return map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false,
		"properties": map[string]interface{}{"content": map[string]interface{}{"type": "string"}},
		"required":   []interface{}{"content"}, "type": "object",
	}
}

func core23LogWarnings(t *testing.T) func() []LogWarningsOptions {
	t.Helper()
	var mu sync.Mutex
	var got []LogWarningsOptions
	SetLogWarnings(func(o LogWarningsOptions) { mu.Lock(); got = append(got, o); mu.Unlock() })
	t.Cleanup(func() { SetLogWarnings(nil) })
	return func() []LogWarningsOptions {
		mu.Lock()
		defer mu.Unlock()
		return append([]LogWarningsOptions(nil), got...)
	}
}

func core23GenObj(t *testing.T, model provider.LanguageModel, edit func(*GenerateObjectOptions)) (*GenerateObjectResult, error) {
	t.Helper()
	o := GenerateObjectOptions{Model: model, Schema: core23ContentSchema(), Prompt: "prompt"}
	if edit != nil {
		edit(&o)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	return GenerateObject(ctx, o)
}

func core23Obj(t *testing.T, v interface{}, want map[string]interface{}) {
	t.Helper()
	if !reflect.DeepEqual(v, want) {
		t.Fatalf("object = %#v, want %#v", v, want)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > result.object > should parse structured output text while preserving raw callback text and response metadata
func TestTSPortCore23ObjectStructuredOutputText(t *testing.T) {
	draft, final := `{"content":"draft"}`, `{"content":"final"}`
	body := map[string]interface{}{"output": []interface{}{draft, final}}
	model := core23ObjModel(draft+final, func(r *types.GenerateResult) {
		r.StructuredOutputText = &final
		r.Content = []types.ContentPart{types.ReasoningContent{Text: "Checking both answers."}, types.TextContent{Text: draft}, types.TextContent{Text: final}}
		r.RawResponse = body
	}, nil)
	var mu sync.Mutex
	var step ObjectOnStepFinishEvent
	var steps int
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.OnStepEnd = func(_ context.Context, e ObjectOnStepFinishEvent) { mu.Lock(); step = e; steps++; mu.Unlock() }
	})
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "final"})
	if res.Reasoning != "Checking both answers." {
		t.Fatalf("reasoning = %q", res.Reasoning)
	}
	if !reflect.DeepEqual(res.Response.Body, body) {
		t.Fatalf("response body = %#v, want %#v", res.Response.Body, body)
	}
	if !reflect.DeepEqual(res.Usage, *usage(10, 20)) {
		t.Fatalf("usage = %+v", res.Usage)
	}
	mu.Lock()
	defer mu.Unlock()
	if steps != 1 {
		t.Fatalf("onStepEnd calls = %d, want 1", steps)
	}
	// TS: objectContaining {objectText: draft+final, reasoning, response: result.response, usage: result.usage}.
	if step.ObjectText != draft+final || step.Reasoning != "Checking both answers." || !reflect.DeepEqual(step.Usage, res.Usage) || !reflect.DeepEqual(step.Response.Body, res.Response.Body) {
		t.Fatalf("step event text=%q reasoning=%q usage=%+v body=%v", step.ObjectText, step.Reasoning, step.Usage, step.Response.Body)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > result.object > should generate object
func TestTSPortCore23ObjectGenerateObject(t *testing.T) {
	logged := core23LogWarnings(t)
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{ "content": "Hello, world!" }`, nil, func(o *provider.GenerateOptions) { seen = o })
	res, err := core23GenObj(t, model, nil)
	if err != nil {
		t.Fatal(err)
	}
	calls := logged()
	if len(calls) == 0 || !reflect.DeepEqual(calls[0].Warnings, []types.Warning{{Type: "deprecated", Setting: "generateObject", Message: "Use generateText with an output setting instead."}}) {
		t.Fatalf("first logWarnings call = %+v", calls)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
	wantPrompt := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "prompt"}}}}
	if !reflect.DeepEqual(seen.Prompt.Messages, wantPrompt) {
		t.Fatalf("prompt = %+v, want %+v", seen.Prompt.Messages, wantPrompt)
	}
	rf := seen.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "" || rf.Description != "" {
		t.Fatalf("responseFormat = %+v, want type json without name/description", rf)
	}
	if got := responseFormatSchema(t, rf); !reflect.DeepEqual(got, core23WantSchema()) {
		t.Fatalf("response schema = %v, want %v", got, core23WantSchema())
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > result.object > should use name and description
func TestTSPortCore23ObjectNameAndDescription(t *testing.T) {
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{ "content": "Hello, world!" }`, nil, func(o *provider.GenerateOptions) { seen = o })
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) { o.SchemaName = "test-name"; o.SchemaDescription = "test description" })
	if err != nil {
		t.Fatal(err)
	}
	rf := seen.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "test-name" || rf.Description != "test description" ||
		!reflect.DeepEqual(responseFormatSchema(t, rf), core23WantSchema()) {
		t.Fatalf("responseFormat = %+v", rf)
	}
	wantPrompt := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "prompt"}}}}
	if !reflect.DeepEqual(seen.Prompt.Messages, wantPrompt) {
		t.Fatalf("prompt = %+v", seen.Prompt.Messages)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > should return warnings
func TestTSPortCore23ObjectReturnsWarnings(t *testing.T) {
	core23LogWarnings(t)
	model := core23ObjModel(`{ "content": "Hello, world!" }`, func(r *types.GenerateResult) {
		r.Warnings = []types.Warning{{Type: "other", Message: "Setting is not supported"}}
	}, nil)
	res, err := core23GenObj(t, model, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []types.Warning{{Type: "other", Message: "Setting is not supported"}}; !reflect.DeepEqual(res.Warnings, want) {
		t.Fatalf("warnings = %+v, want %+v", res.Warnings, want)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > should call logWarnings with the correct warnings
func TestTSPortCore23ObjectLogWarningsCorrect(t *testing.T) {
	logged := core23LogWarnings(t)
	want := []types.Warning{
		{Type: "other", Message: "Setting is not supported"},
		{Type: "unsupported", Feature: "temperature", Details: "Temperature parameter not supported"},
	}
	model := core23ObjModel(`{ "content": "Hello, world!" }`, func(r *types.GenerateResult) { r.Warnings = want }, nil)
	if _, err := core23GenObj(t, model, nil); err != nil {
		t.Fatal(err)
	}
	calls := logged()
	if len(calls) != 2 {
		t.Fatalf("logWarnings calls = %d, want 2 (deprecation, then the model warnings)", len(calls))
	}
	if !reflect.DeepEqual(calls[1].Warnings, want) || calls[1].Provider != "mock-provider" || calls[1].Model != "mock-model-id" {
		t.Fatalf("second call = %+v, want warnings %+v for mock-provider/mock-model-id", calls[1], want)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > options.headers > should pass headers to model
func TestTSPortCore23ObjectHeaders(t *testing.T) {
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{ "content": "headers test" }`, nil, func(o *provider.GenerateOptions) { seen = o })
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.Headers = map[string]string{"custom-request-header": "request-header-value"}
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS toStrictEqual {custom-request-header, user-agent: 'ai/0.0.0-test'}; the Go version string
	// differs (the TS test mocks VERSION), so the user-agent is checked to start with "ai/".
	if len(seen.Headers) != 2 || seen.Headers["custom-request-header"] != "request-header-value" || len(seen.Headers["user-agent"]) < 4 || seen.Headers["user-agent"][:3] != "ai/" {
		t.Fatalf("headers = %v", seen.Headers)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "headers test"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > options.providerOptions > should pass provider options to model
func TestTSPortCore23ObjectProviderOptions(t *testing.T) {
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{ "content": "provider metadata test" }`, nil, func(o *provider.GenerateOptions) { seen = o })
	po := map[string]interface{}{"aProvider": map[string]interface{}{"someKey": "someValue"}}
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) { o.ProviderOptions = po })
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(seen.ProviderOptions, po) {
		t.Fatalf("providerOptions = %v, want %v", seen.ProviderOptions, po)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "provider metadata test"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > result.request > should contain request information
func TestTSPortCore23ObjectRequestInfo(t *testing.T) {
	model := core23ObjModel(`{ "content": "Hello, world!" }`, func(r *types.GenerateResult) { r.RawRequest = "test body" }, nil)
	res, err := core23GenObj(t, model, nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Request.Body != "test body" {
		t.Fatalf("request = %+v, want body \"test body\"", res.Request)
	}
}

func core23NoObject(t *testing.T, err error, message string) {
	t.Helper()
	var nog *NoObjectGeneratedError
	if !errors.As(err, &nog) {
		t.Fatalf("error = %v (%T), want NoObjectGeneratedError", err, err)
	}
	if nog.Message != message {
		t.Fatalf("message = %q, want %q", nog.Message, message)
	}
	// TS verifyNoObjectGeneratedError: response {id-1, 123ms, m-1}, usage 10/20/30 with details, finishReason stop.
	if nog.Response == nil || nog.Response.ID != "id-1" || !nog.Response.Timestamp.Equal(time.UnixMilli(123)) || nog.Response.ModelID != "m-1" {
		t.Fatalf("response = %+v, want id-1 / 123ms / m-1", nog.Response)
	}
	if nog.Usage == nil || nog.Usage.InputTokens == nil || *nog.Usage.InputTokens != 10 || nog.Usage.OutputTokens == nil || *nog.Usage.OutputTokens != 20 || nog.Usage.TotalTokens == nil || *nog.Usage.TotalTokens != 30 {
		t.Fatalf("usage = %+v, want 10/20/30", nog.Usage)
	}
	if nog.FinishReason != types.FinishReasonStop {
		t.Fatalf("finishReason = %v, want stop", nog.FinishReason)
	}
}

func TestTSPortCore23ObjectErrorHandling(t *testing.T) {
	rows := []struct {
		name    string
		text    string
		repair  RepairTextFunc
		message string
	}{
		// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > error handling > should throw NoObjectGeneratedError when schema validation fails
		{"schema-validation", `{ "content": 123 }`, nil, "No object generated: response did not match schema."},
		// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > error handling > should throw NoObjectGeneratedError when parsing fails
		{"parsing", `{ broken json`, nil, "No object generated: could not parse the response."},
		// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > error handling > should throw NoObjectGeneratedError when parsing fails with repairResponse
		{"parsing-repair", `{ broken json`, func(_ context.Context, text string, _ error) (*string, error) { s := text + "{"; return &s, nil }, "No object generated: could not parse the response."},
		// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > error handling > should throw NoObjectGeneratedError when no text is available
		{"no-text", ``, nil, "No object generated: the model did not return a response."},
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			core23LogWarnings(t)
			_, err := core23GenObj(t, core23ObjModel(r.text, nil, nil), func(o *GenerateObjectOptions) { o.RepairText = r.repair })
			core23NoObject(t, err, r.message)
		})
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > options.repairText > should be able to repair a JSONParseError
func TestTSPortCore23ObjectRepairJSONParseError(t *testing.T) {
	var gotText string
	var gotErr error
	text := `{ "content": "provider metadata test" `
	res, err := core23GenObj(t, core23ObjModel(text, nil, nil), func(o *GenerateObjectOptions) {
		o.RepairText = func(_ context.Context, text string, e error) (*string, error) {
			gotText, gotErr = text, e
			s := text + "}"
			return &s, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotText != text {
		t.Fatalf("repair text = %q, want %q", gotText, text)
	}
	if _, ok := errorsAsJSONParse(gotErr); !ok {
		t.Fatalf("repair error = %v (%T), want a JSONParseError", gotErr, gotErr)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "provider metadata test"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > options.repairText > should be able to repair a TypeValidationError
func TestTSPortCore23ObjectRepairTypeValidationError(t *testing.T) {
	var gotText string
	var gotErr error
	text := `{ "content-a": "provider metadata test" }`
	res, err := core23GenObj(t, core23ObjModel(text, nil, nil), func(o *GenerateObjectOptions) {
		o.RepairText = func(_ context.Context, text string, e error) (*string, error) {
			gotText, gotErr = text, e
			s := `{ "content": "provider metadata test" }`
			return &s, nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if gotText != text {
		t.Fatalf("repair text = %q, want %q", gotText, text)
	}
	if _, ok := errorsAsTypeValidation(gotErr); !ok {
		t.Fatalf("repair error = %v (%T), want a TypeValidationError", gotErr, gotErr)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "provider metadata test"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > options.repairText > should be able to handle repair that returns null
func TestTSPortCore23ObjectRepairReturnsNull(t *testing.T) {
	var gotText string
	var gotErr error
	text := `{ "content-a": "provider metadata test" }`
	_, err := core23GenObj(t, core23ObjModel(text, nil, nil), func(o *GenerateObjectOptions) {
		o.RepairText = func(_ context.Context, text string, e error) (*string, error) {
			gotText, gotErr = text, e
			return nil, nil
		}
	})
	if err == nil || err.Error() != "No object generated: response did not match schema." {
		t.Fatalf("err = %v, want No object generated: response did not match schema.", err)
	}
	if _, ok := errorsAsTypeValidation(gotErr); gotText != text || !ok {
		t.Fatalf("repair got %q, %v (%T)", gotText, gotErr, gotErr)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > options.repairText > should support the deprecated experimental_repairText option
func TestTSPortCore23ObjectDeprecatedRepairText(t *testing.T) {
	res, err := core23GenObj(t, core23ObjModel(`{ "content": "repaired"`, nil, nil), func(o *GenerateObjectOptions) { o.ExperimentalRepairText = repairWith(" }") })
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "repaired"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > options.repairText > should prefer repairText over experimental_repairText
func TestTSPortCore23ObjectPreferRepairText(t *testing.T) {
	res, err := core23GenObj(t, core23ObjModel(`{ "content": "repaired"`, nil, nil), func(o *GenerateObjectOptions) {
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

func errorsAsJSONParse(err error) (*providererrors.JSONParseError, bool) {
	var e *providererrors.JSONParseError
	return e, errors.As(err, &e)
}

func errorsAsTypeValidation(err error) (*providererrors.TypeValidationError, bool) {
	var e *providererrors.TypeValidationError
	return e, errors.As(err, &e)
}

func core23UserPrompt() []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "prompt"}}}}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > result.response > should contain response information
func TestTSPortCore23ObjectResponseInfo(t *testing.T) {
	model := core23ObjModel(`{ "content": "Hello, world!" }`, func(r *types.GenerateResult) {
		r.ResponseMetadata = &types.ResponseMetadata{
			ID: "test-id-from-model", Timestamp: time.UnixMilli(10000), ModelID: "test-response-model-id",
			Headers: map[string]string{"custom-response-header": "response-header-value", "user-agent": "ai/0.0.0-test"},
		}
		r.RawResponse = "test body"
	}, nil)
	res, err := core23GenObj(t, model, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := res.Response
	if got.ID != "test-id-from-model" || !got.Timestamp.Equal(time.UnixMilli(10000)) || got.ModelID != "test-response-model-id" ||
		!reflect.DeepEqual(got.Headers, map[string]string{"custom-response-header": "response-header-value", "user-agent": "ai/0.0.0-test"}) || got.Body != "test body" {
		t.Fatalf("response = %+v", got)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > custom schema > should generate object
func TestTSPortCore23ObjectCustomSchema(t *testing.T) {
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{ "content": "Hello, world!" }`, nil, func(o *provider.GenerateOptions) { seen = o })
	custom := map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"content": map[string]interface{}{"type": "string"}},
		"required": []interface{}{"content"}, "additionalProperties": false,
	}
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) { o.Schema = schema.NewSimpleJSONSchema(custom) })
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
	if !reflect.DeepEqual(seen.Prompt.Messages, core23UserPrompt()) {
		t.Fatalf("prompt = %+v", seen.Prompt.Messages)
	}
	rf := seen.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "" || rf.Description != "" || !reflect.DeepEqual(responseFormatSchema(t, rf), custom) {
		t.Fatalf("responseFormat = %+v, want the custom schema unchanged (no $schema added)", rf)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "object" > result.providerMetadata > should contain provider metadata
func TestTSPortCore23ObjectProviderMetadata(t *testing.T) {
	model := core23ObjModel(`{ "content": "Hello, world!" }`, func(r *types.GenerateResult) {
		r.ProviderMetadata = map[string]interface{}{"exampleProvider": map[string]interface{}{"a": 10, "b": 20}}
	}, nil)
	res, err := core23GenObj(t, model, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := map[string]interface{}{"exampleProvider": map[string]interface{}{"a": 10, "b": 20}}; !reflect.DeepEqual(res.ProviderMetadata, want) {
		t.Fatalf("providerMetadata = %#v, want %#v", res.ProviderMetadata, want)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "array" > should generate an array with 3 elements
func TestTSPortCore23ObjectArray(t *testing.T) {
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{"elements":[{"content":"element 1"},{"content":"element 2"},{"content":"element 3"}]}`, nil, func(o *provider.GenerateOptions) { seen = o })
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) { o.OutputMode = ObjectModeArray })
	if err != nil {
		t.Fatal(err)
	}
	want := []interface{}{map[string]interface{}{"content": "element 1"}, map[string]interface{}{"content": "element 2"}, map[string]interface{}{"content": "element 3"}}
	if !reflect.DeepEqual(res.Array, want) {
		t.Fatalf("array = %#v, want %#v", res.Array, want)
	}
	if !reflect.DeepEqual(seen.Prompt.Messages, core23UserPrompt()) {
		t.Fatalf("prompt = %+v", seen.Prompt.Messages)
	}
	wantSchema := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false, "required": []interface{}{"elements"}, "type": "object",
		"properties": map[string]interface{}{"elements": map[string]interface{}{"type": "array", "items": core23WantSchema()}},
	}
	// TS items carry no $schema of their own.
	delete(wantSchema["properties"].(map[string]interface{})["elements"].(map[string]interface{})["items"].(map[string]interface{}), "$schema")
	rf := seen.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "" || rf.Description != "" || !reflect.DeepEqual(responseFormatSchema(t, rf), wantSchema) {
		t.Fatalf("responseFormat = %+v, schema %v", rf, responseFormatSchema(t, rf))
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "enum" > should generate an enum value
func TestTSPortCore23ObjectEnum(t *testing.T) {
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{"result":"sunny"}`, nil, func(o *provider.GenerateOptions) { seen = o })
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.Schema, o.OutputMode, o.EnumValues = nil, ObjectModeEnum, []string{"sunny", "rainy", "snowy"}
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.EnumValue != "sunny" {
		t.Fatalf("enum = %q, want sunny", res.EnumValue)
	}
	if !reflect.DeepEqual(seen.Prompt.Messages, core23UserPrompt()) {
		t.Fatalf("prompt = %+v", seen.Prompt.Messages)
	}
	wantSchema := map[string]interface{}{
		"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false, "required": []interface{}{"result"}, "type": "object",
		"properties": map[string]interface{}{"result": map[string]interface{}{"type": "string", "enum": []interface{}{"sunny", "rainy", "snowy"}}},
	}
	rf := seen.ResponseFormat
	if rf == nil || rf.Type != "json" || rf.Name != "" || rf.Description != "" || !reflect.DeepEqual(responseFormatSchema(t, rf), wantSchema) {
		t.Fatalf("responseFormat = %+v, schema %v", rf, responseFormatSchema(t, rf))
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > output = "no-schema" > should generate object
func TestTSPortCore23ObjectNoSchema(t *testing.T) {
	var seen *provider.GenerateOptions
	model := core23ObjModel(`{ "content": "Hello, world!" }`, nil, func(o *provider.GenerateOptions) { seen = o })
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) { o.Schema, o.OutputMode = nil, ObjectModeNoSchema })
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
	if !reflect.DeepEqual(seen.Prompt.Messages, core23UserPrompt()) {
		t.Fatalf("prompt = %+v", seen.Prompt.Messages)
	}
	if rf := seen.ResponseFormat; rf == nil || rf.Type != "json" || rf.Schema != nil || rf.Name != "" || rf.Description != "" {
		t.Fatalf("responseFormat = %+v, want {type: json} only", rf)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > reasoning > should include reasoning in the result
func TestTSPortCore23ObjectReasoning(t *testing.T) {
	model := core23ObjModel(`{ "content": "Hello, world!" }`, func(r *types.GenerateResult) {
		r.Content = []types.ContentPart{types.ReasoningContent{Text: "This is a test reasoning."}, types.ReasoningContent{Text: "This is another test reasoning."}, types.TextContent{Text: `{ "content": "Hello, world!" }`}}
	}, nil)
	res, err := core23GenObj(t, model, nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := "This is a test reasoning.\nThis is another test reasoning."; res.Reasoning != want {
		t.Fatalf("reasoning = %q, want %q", res.Reasoning, want)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
}

// core23ObjNamed is core23ObjModel with provider test-provider / model test-model.
func core23ObjNamed(text string, edit func(*types.GenerateResult), seen func(*provider.GenerateOptions)) *testutil.MockLanguageModel {
	m := core23ObjModel(text, edit, seen)
	m.ProviderName, m.ModelName = "test-provider", "test-model"
	return m
}

func core23ObjOrder(t *testing.T, set func(o *GenerateObjectOptions, ev func(string)), want []string) {
	t.Helper()
	var mu sync.Mutex
	var events []string
	ev := func(s string) { mu.Lock(); events = append(events, s); mu.Unlock() }
	model := core23ObjModel(`{ "content": "Hello, world!" }`, nil, func(*provider.GenerateOptions) { ev("doGenerate") })
	if _, err := core23GenObj(t, model, func(o *GenerateObjectOptions) { set(o, ev) }); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !reflect.DeepEqual(events, want) {
		t.Fatalf("events = %v, want %v", events, want)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStart > should call onStart before the model call
func TestTSPortCore23ObjectOnStartBeforeModel(t *testing.T) {
	core23ObjOrder(t, func(o *GenerateObjectOptions, ev func(string)) {
		o.OnStart = func(context.Context, ObjectOnStartEvent) { ev("onStart") }
	}, []string{"onStart", "doGenerate"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStart > should send correct information with text prompt
func TestTSPortCore23ObjectOnStartEventInfo(t *testing.T) {
	var ev ObjectOnStartEvent
	temp, maxTok := 0.5, 100
	model := core23ObjNamed(`{ "content": "Hello, world!" }`, nil, nil)
	_, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.SchemaName, o.SchemaDescription, o.Prompt, o.Temperature, o.MaxTokens = "test-schema", "A test schema", "test-prompt", &temp, &maxTok
		o.Telemetry = &TelemetrySettings{FunctionID: "test-function"}
		o.OnStart = func(_ context.Context, e ObjectOnStartEvent) { ev = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS also sets _internal.generateId => callId "test-call-id"; GenerateObjectOptions has no call-id
	// generator, so callId is only checked to be set.
	if ev.CallID == "" {
		t.Fatal("callId empty")
	}
	if ev.OperationID != "ai.generateObject" || ev.Provider != "test-provider" || ev.ModelID != "test-model" || ev.Output != ObjectModeObject ||
		ev.Prompt != "test-prompt" || ev.SchemaName != "test-schema" || ev.SchemaDescription != "A test schema" || ev.MaxRetries != 2 || len(ev.Messages) != 0 || ev.System != "" {
		t.Fatalf("start event = %+v", ev)
	}
	if ev.Temperature == nil || *ev.Temperature != 0.5 || ev.MaxOutputTokens == nil || *ev.MaxOutputTokens != 100 ||
		ev.TopP != nil || ev.TopK != nil || ev.PresencePenalty != nil || ev.FrequencyPenalty != nil || ev.Seed != nil || ev.ProviderOptions != nil {
		t.Fatalf("start event settings = %+v", ev)
	}
	if len(ev.Headers) != 1 || len(ev.Headers["user-agent"]) < 4 || ev.Headers["user-agent"][:3] != "ai/" {
		t.Fatalf("headers = %v, want only user-agent ai/<version>", ev.Headers)
	}
	if !reflect.DeepEqual(core23NormAny(t, ev.Schema), core23NormAny(t, core23WantSchema())) {
		t.Fatalf("schema = %v", ev.Schema)
	}
}

func core23NormAny(t *testing.T, v interface{}) interface{} {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out interface{}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStepStart > should call onStepStart before the model call
func TestTSPortCore23ObjectOnStepStartBeforeModel(t *testing.T) {
	core23ObjOrder(t, func(o *GenerateObjectOptions, ev func(string)) {
		o.OnStepStart = func(context.Context, ObjectOnStepStartEvent) { ev("onStepStart") }
	}, []string{"onStepStart", "doGenerate"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStepStart > should provide stepNumber 0 and model info
func TestTSPortCore23ObjectOnStepStartInfo(t *testing.T) {
	var ev ObjectOnStepStartEvent
	_, err := core23GenObj(t, core23ObjNamed(`{ "content": "Hello, world!" }`, nil, nil), func(o *GenerateObjectOptions) {
		o.OnStepStart = func(_ context.Context, e ObjectOnStepStartEvent) { ev = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.StepNumber != 0 || ev.Provider != "test-provider" || ev.ModelID != "test-model" || ev.CallID == "" || ev.PromptMessages == nil {
		t.Fatalf("step start event = %+v", ev)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStepFinish > should call onStepFinish after the model call with raw result
func TestTSPortCore23ObjectOnStepFinishAfterModel(t *testing.T) {
	core23ObjOrder(t, func(o *GenerateObjectOptions, ev func(string)) {
		o.OnStepFinish = func(context.Context, ObjectOnStepFinishEvent) { ev("onStepFinish") }
	}, []string{"doGenerate", "onStepFinish"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStepFinish > should provide the raw objectText and usage
func TestTSPortCore23ObjectOnStepFinishRawText(t *testing.T) {
	var ev ObjectOnStepFinishEvent
	_, err := core23GenObj(t, core23ObjNamed(`{ "content": "Hello, world!" }`, nil, nil), func(o *GenerateObjectOptions) {
		o.OnStepFinish = func(_ context.Context, e ObjectOnStepFinishEvent) { ev = e }
	})
	if err != nil {
		t.Fatal(err)
	}
	if ev.StepNumber != 0 || ev.Provider != "test-provider" || ev.ModelID != "test-model" || ev.ObjectText != `{ "content": "Hello, world!" }` ||
		ev.FinishReason != types.FinishReasonStop || !reflect.DeepEqual(ev.Usage, *usage(10, 20)) || ev.CallID == "" {
		t.Fatalf("step finish event = %+v", ev)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onStepFinish > should include reasoning in step finish event
func TestTSPortCore23ObjectOnStepFinishReasoning(t *testing.T) {
	var ev ObjectOnStepFinishEvent
	model := core23ObjModel(`{ "content": "Hello" }`, func(r *types.GenerateResult) {
		r.Content = []types.ContentPart{types.ReasoningContent{Text: "thinking..."}, types.TextContent{Text: `{ "content": "Hello" }`}}
	}, nil)
	if _, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.OnStepFinish = func(_ context.Context, e ObjectOnStepFinishEvent) { ev = e }
	}); err != nil {
		t.Fatal(err)
	}
	if ev.Reasoning != "thinking..." {
		t.Fatalf("reasoning = %q", ev.Reasoning)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onFinish > should call onFinish after parsing with the typed object
func TestTSPortCore23ObjectOnFinishAfterModel(t *testing.T) {
	core23ObjOrder(t, func(o *GenerateObjectOptions, ev func(string)) {
		o.OnFinishEvent = func(context.Context, ObjectOnFinishEvent) { ev("onFinish") }
	}, []string{"doGenerate", "onFinish"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onFinish > should provide the parsed object and metadata
func TestTSPortCore23ObjectOnFinishObjectAndMetadata(t *testing.T) {
	var ev ObjectOnFinishEvent
	model := core23ObjNamed(`{ "content": "Hello, world!" }`, func(r *types.GenerateResult) {
		r.ProviderMetadata = map[string]interface{}{"test": map[string]interface{}{"key": "value"}}
	}, nil)
	if _, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.OnFinishEvent = func(_ context.Context, e ObjectOnFinishEvent) { ev = e }
	}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ev.Object, map[string]interface{}{"content": "Hello, world!"}) || ev.FinishReason != types.FinishReasonStop ||
		!reflect.DeepEqual(ev.Usage, *usage(10, 20)) || ev.CallID == "" ||
		!reflect.DeepEqual(ev.ProviderMetadata, map[string]interface{}{"test": map[string]interface{}{"key": "value"}}) {
		t.Fatalf("finish event = %+v", ev)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > onFinish > should include reasoning in finish event
func TestTSPortCore23ObjectOnFinishReasoning(t *testing.T) {
	var ev ObjectOnFinishEvent
	model := core23ObjModel(`{ "content": "Hello" }`, func(r *types.GenerateResult) {
		r.Content = []types.ContentPart{types.ReasoningContent{Text: "thinking..."}, types.TextContent{Text: `{ "content": "Hello" }`}}
	}, nil)
	if _, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.OnFinishEvent = func(_ context.Context, e ObjectOnFinishEvent) { ev = e }
	}); err != nil {
		t.Fatal(err)
	}
	if ev.Reasoning != "thinking..." {
		t.Fatalf("reasoning = %q", ev.Reasoning)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > callback ordering > should fire callbacks in order: onStart -> onStepStart -> onStepFinish -> onFinish
func TestTSPortCore23ObjectCallbackOrdering(t *testing.T) {
	core23ObjOrder(t, func(o *GenerateObjectOptions, ev func(string)) {
		o.OnStart = func(context.Context, ObjectOnStartEvent) { ev("onStart") }
		o.OnStepStart = func(context.Context, ObjectOnStepStartEvent) { ev("onStepStart") }
		o.OnStepFinish = func(context.Context, ObjectOnStepFinishEvent) { ev("onStepFinish") }
		o.OnFinishEvent = func(context.Context, ObjectOnFinishEvent) { ev("onFinish") }
	}, []string{"onStart", "onStepStart", "doGenerate", "onStepFinish", "onFinish"})
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > callback ordering > should correlate all events with the same callId
func TestTSPortCore23ObjectCallbackCallID(t *testing.T) {
	var mu sync.Mutex
	var ids []string
	add := func(id string) { mu.Lock(); ids = append(ids, id); mu.Unlock() }
	if _, err := core23GenObj(t, core23ObjModel(`{ "content": "Hello, world!" }`, nil, nil), func(o *GenerateObjectOptions) {
		o.OnStart = func(_ context.Context, e ObjectOnStartEvent) { add(e.CallID) }
		o.OnStepStart = func(_ context.Context, e ObjectOnStepStartEvent) { add(e.CallID) }
		o.OnStepFinish = func(_ context.Context, e ObjectOnStepFinishEvent) { add(e.CallID) }
		o.OnFinishEvent = func(_ context.Context, e ObjectOnFinishEvent) { add(e.CallID) }
	}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	set := map[string]bool{}
	for _, id := range ids {
		set[id] = true
	}
	if len(ids) != 4 || len(set) != 1 {
		t.Fatalf("callIds = %v, want 4 events with one distinct id", ids)
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: generateObject > callbacks > error handling in callbacks > should not break the generation when a callback throws
func TestTSPortCore23ObjectCallbackThrows(t *testing.T) {
	// A TS throw is a Go panic; the SDK recovers it and generation continues.
	res, err := core23GenObj(t, core23ObjModel(`{ "content": "Hello, world!" }`, nil, nil), func(o *GenerateObjectOptions) {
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

// Supporting check for the experimental_telemetry alias row (settled only by the tsportred test, which fails).
func TestTSPortCore23ObjectExperimentalTelemetryAliasAccepted(t *testing.T) {
	enabled := true
	alias := &TelemetrySettings{IsEnabled: &enabled, FunctionID: "deprecated-fn"}
	if got := effectiveTelemetrySettings(nil, alias); got != alias {
		t.Fatalf("effective telemetry = %+v, want the deprecated alias when Telemetry is unset", got)
	}
	called := false
	res, err := core23GenObj(t, core23ObjModel(`{ "content": "Hello, world!" }`, nil, nil), func(o *GenerateObjectOptions) {
		o.ExperimentalTelemetry = alias
		o.OnStart = func(context.Context, ObjectOnStartEvent) { called = true }
	})
	if err != nil {
		t.Fatal(err)
	}
	core23Obj(t, res.Object, map[string]interface{}{"content": "Hello, world!"})
	if !called {
		t.Fatal("onStart not called")
	}
}

// TS: packages/ai/src/generate-object/generate-object.test.ts :: sanitizes provider request URLs in object results and callbacks
func TestTSPortCore23ObjectSanitizesRequestURL(t *testing.T) {
	model := core23ObjModel(`{"value":"hello"}`, func(r *types.GenerateResult) {
		r.RequestURL = "https://user:password@model.example.test:8443/private?key=secret#fragment"
	}, nil)
	var mu sync.Mutex
	var stepEvt ObjectOnStepFinishEvent
	var endEvt ObjectOnFinishEvent
	res, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
		o.Schema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "string"}}, "required": []interface{}{"value"}})
		o.OnStepEnd = func(_ context.Context, e ObjectOnStepFinishEvent) { mu.Lock(); stepEvt = e; mu.Unlock() }
		o.OnEnd = func(_ context.Context, e ObjectOnFinishEvent) { mu.Lock(); endEvt = e; mu.Unlock() }
	})
	if err != nil {
		t.Fatal(err)
	}
	const want = "https://model.example.test:8443"
	mu.Lock()
	defer mu.Unlock()
	if res.Request.URL != want || stepEvt.Request.URL != want || endEvt.Request.URL != want {
		t.Fatalf("urls result=%q step=%q end=%q, want %q", res.Request.URL, stepEvt.Request.URL, endEvt.Request.URL, want)
	}
	b, _ := json.Marshal([]interface{}{stepEvt.Request, endEvt.Request, res.Request})
	for _, bad := range []string{"password", "private", "secret", "fragment"} {
		if strings.Contains(string(b), bad) {
			t.Fatalf("serialized request metadata leaks %q: %s", bad, b)
		}
	}
}

// TS: packages/ai/src/generate-object/output-strategy.test.ts :: array output strategy > should preserve root-level %s when wrapping the element schema
func TestTSPortCore23ObjectArrayPreservesRootDefs(t *testing.T) {
	for _, keyword := range []string{"definitions", "$defs"} {
		t.Run(keyword, func(t *testing.T) {
			ref := "#/definitions/Shared"
			if keyword == "$defs" {
				ref = "#/$defs/Shared"
			}
			var seen *provider.GenerateOptions
			model := core23ObjModel(`{"elements":[{"shared":"x"}]}`, nil, func(o *provider.GenerateOptions) { seen = o })
			_, err := core23GenObj(t, model, func(o *GenerateObjectOptions) {
				o.OutputMode = ObjectModeArray
				o.Schema = schema.NewSimpleJSONSchema(map[string]interface{}{
					"type": "object", "properties": map[string]interface{}{"shared": map[string]interface{}{"$ref": ref}},
					"required": []interface{}{"shared"}, "additionalProperties": false,
					keyword: map[string]interface{}{"Shared": map[string]interface{}{"type": "string"}},
				})
			})
			if err != nil {
				t.Fatal(err)
			}
			got := core23NormAny(t, responseFormatSchema(t, seen.ResponseFormat)).(map[string]interface{})
			if !reflect.DeepEqual(got[keyword], map[string]interface{}{"Shared": map[string]interface{}{"type": "string"}}) {
				t.Fatalf("root %s = %v", keyword, got[keyword])
			}
			elements := got["properties"].(map[string]interface{})["elements"].(map[string]interface{})
			items := elements["items"].(map[string]interface{})
			if !reflect.DeepEqual(items["properties"], map[string]interface{}{"shared": map[string]interface{}{"$ref": ref}}) {
				t.Fatalf("items.properties = %v", items["properties"])
			}
			if _, ok := items[keyword]; ok {
				t.Fatalf("items still carries %s", keyword)
			}
		})
	}
}
