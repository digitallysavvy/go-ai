package workflow

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/workflow/src/serializable-schema.test.ts. The Go names:
// serializeToolSet is SerializeToolSetWithOptions, resolveSerializableTools is
// ResolveSerializableTools, and `asSchema(tool.inputSchema).validate` is the
// resolved tool's ValidateInput.

func wf2Serialize(t *testing.T, tools ...types.Tool) map[string]SerializableToolDef {
	t.Helper()
	out, err := SerializeToolSet(tools)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func wf2Resolve(t *testing.T, defs map[string]SerializableToolDef) map[string]types.Tool {
	t.Helper()
	out := map[string]types.Tool{}
	for _, tool := range ResolveSerializableTools(defs) {
		out[tool.Name] = tool
	}
	return out
}

func wf2QuerySchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{"query": map[string]interface{}{"type": "string"}}, "required": []interface{}{"query"}}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet > serializes function tools with description and inputSchema
//
// Go adds the tool's name and a parameters copy of the schema to the
// definition; TS keys the record by name and has no parameters field.
func TestTSPortWf2SerializeFunctionTool(t *testing.T) {
	schemaMap := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}}
	got := wf2Serialize(t, types.Tool{Name: "getWeather", Description: "Get weather for a city", Parameters: schemaMap})
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"getWeather":{"name":"getWeather","description":"Get weather for a city",
		"parameters":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]},
		"inputSchema":{"type":"object","properties":{"city":{"type":"string"}},"required":["city"]}}}`
	if !jsonEqualString(t, b, want) {
		t.Fatalf("serialized = %s, want %s", b, want)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet > records when a tool input schema has its own validator
func TestTSPortWf2SerializeRecordsOwnValidator(t *testing.T) {
	got := wf2Serialize(t,
		types.Tool{Name: "validated", Parameters: ownValidatorSchema{}},
		types.Tool{Name: "jsonOnly", Parameters: schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{"value": map[string]interface{}{"type": "number"}}})},
	)
	if !got["validated"].HasOwnValidator || got["jsonOnly"].HasOwnValidator {
		t.Fatalf("hasOwnValidator: validated=%v jsonOnly=%v, want true and false (unset)", got["validated"].HasOwnValidator, got["jsonOnly"].HasOwnValidator)
	}
	if b, _ := json.Marshal(got["jsonOnly"]); strings.Contains(string(b), "hasOwnValidator") {
		t.Fatalf("jsonOnly = %s, want no hasOwnValidator key", b)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet > preserves provider tool type, id, and args
func TestTSPortWf2SerializePreservesProviderTool(t *testing.T) {
	args := map[string]interface{}{"maxUses": float64(5), "allowedDomains": []interface{}{"vercel.com", "nextjs.org"}}
	got := wf2Serialize(t, types.Tool{Name: "webSearch", Type: "provider", ProviderID: "anthropic.web_search_20250305", ProviderExecuted: true, ProviderArgs: args, Parameters: wf2QuerySchema()})
	d := got["webSearch"]
	if d.Type != "provider" || d.ID != "anthropic.web_search_20250305" || !reflect.DeepEqual(d.Args, args) {
		t.Fatalf("webSearch = type %q id %q args %v, want provider, anthropic.web_search_20250305, %v", d.Type, d.ID, d.Args, args)
	}
}

// wf2Sandbox is TS createTestSandbox({description}).
type wf2Sandbox struct{ Description string }

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet > resolves descriptions from tool context and sandbox
func TestTSPortWf2SerializeResolvesDescriptionFromContextAndSandbox(t *testing.T) {
	tool := types.Tool{
		Name:       "getWeather",
		Parameters: map[string]interface{}{"type": "object", "properties": map[string]interface{}{}},
		DescriptionFunc: func(_ context.Context, o types.ToolDescriptionOptions) string {
			return o.Context.(map[string]interface{})["city"].(string) + " via " + o.ExperimentalSandbox.(wf2Sandbox).Description
		},
	}
	got, err := SerializeToolSetWithOptions(context.Background(), []types.Tool{tool}, SerializeToolSetOptions{
		ToolsContext:        map[string]interface{}{"getWeather": map[string]interface{}{"city": "Berlin"}},
		ExperimentalSandbox: wf2Sandbox{Description: "request sandbox"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got["getWeather"].Description != "Berlin via request sandbox" {
		t.Fatalf("description = %q, want %q", got["getWeather"].Description, "Berlin via request sandbox")
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > round-trips function tool input examples and provider options
func TestTSPortWf2ResolveRoundTripsInputExamplesAndProviderOptions(t *testing.T) {
	examples := []types.ToolInputExample{{Input: map[string]interface{}{"query": "workflow durability"}}}
	options := map[string]interface{}{"anthropic": map[string]interface{}{"cacheControl": map[string]interface{}{"type": "ephemeral"}}}
	got := wf2Resolve(t, wf2Serialize(t, types.Tool{Name: "search", Description: "Search documentation", Parameters: wf2QuerySchema(), InputExamples: examples, ProviderOptions: options}))["search"]
	if !reflect.DeepEqual(got.InputExamples, examples) || !reflect.DeepEqual(got.ProviderOptions, options) {
		t.Fatalf("resolved inputExamples = %v, providerOptions = %v; want %v and %v", got.InputExamples, got.ProviderOptions, examples, options)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > reconstructs function tools with Ajv validation
func TestTSPortWf2ResolveReconstructsFunctionTool(t *testing.T) {
	defs := map[string]SerializableToolDef{"getWeather": {
		Description: "Get weather for a city",
		InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"}, "additionalProperties": false},
	}}
	tool, ok := wf2Resolve(t, defs)["getWeather"]
	if !ok || tool.Description != "Get weather for a city" || tool.ValidateInput == nil {
		t.Fatalf("resolved tool = %+v (found %v), want the description and a validator", tool, ok)
	}
	if _, err := tool.ValidateInput(map[string]interface{}{"city": "Berlin"}); err != nil {
		t.Fatalf("valid input rejected: %v", err)
	}
	if _, err := tool.ValidateInput(map[string]interface{}{"city": "Berlin", "extra": true}); err == nil {
		t.Fatal("input with an extra property accepted, want the Ajv rejection")
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > defers validation to the original schema when it has its own validator
func TestTSPortWf2ResolveDefersToOwnValidator(t *testing.T) {
	tool := wf2Resolve(t, wf2Serialize(t, types.Tool{Name: "normalize", Parameters: ownValidatorSchema{}}))["normalize"]
	in := map[string]interface{}{"value": "42", "extra": true}
	out, err := tool.ValidateInput(in)
	if err != nil || !reflect.DeepEqual(out, in) {
		t.Fatalf("ValidateInput = %v, %v; want the input accepted unchanged", out, err)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > reports actionable details for every validation error
func TestTSPortWf2ResolveReportsActionableDetails(t *testing.T) {
	tools := wf2Resolve(t, map[string]SerializableToolDef{
		"interaction": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"action": map[string]interface{}{"enum": []interface{}{"click", "type", "scroll"}}}, "required": []interface{}{"action"}}},
		"edit": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"edits": map[string]interface{}{
			"type": "array",
			"items": map[string]interface{}{"type": "object", "additionalProperties": false,
				"properties": map[string]interface{}{"oldText": map[string]interface{}{"type": "string"}, "newText": map[string]interface{}{"type": "string"}},
				"required":   []interface{}{"oldText", "newText"}},
		}}, "required": []interface{}{"edits"}}},
	})
	_, err := tools["interaction"].ValidateInput(map[string]interface{}{"action": "press"})
	if err == nil || err.Error() != `data/action must be one of "click", "type", "scroll"` {
		t.Fatalf("enum error = %v, want exactly %q", err, `data/action must be one of "click", "type", "scroll"`)
	}
	_, err = tools["edit"].ValidateInput(map[string]interface{}{"edits": []interface{}{
		map[string]interface{}{"oldText": "a", "newText": "b", "path": "a.ts"},
		map[string]interface{}{"oldText": "c", "newText": "d", "path": "b.ts"},
	}})
	want := `data/edits/0 has unexpected property "path", data/edits/1 has unexpected property "path"`
	if err == nil || err.Error() != want {
		t.Fatalf("additionalProperties error = %v, want exactly %q", err, want)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > accepts tool schemas with formats, annotations, unions, and JSON Schema 2020-12 without warnings
//
// TS spies console.warn and asserts it stays silent; Go has no console, so the
// asserted behaviour is that resolving never fails or panics, that formats,
// annotations and union types are accepted as annotations, and that the
// 2020-12 dependentRequired keyword is enforced.
func TestTSPortWf2ResolveAcceptsFormatsAnnotationsAndModernSchemas(t *testing.T) {
	defs := map[string]SerializableToolDef{
		"formatted": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"email": map[string]interface{}{"type": "string", "format": "email"},
			"url":   map[string]interface{}{"type": "string", "format": "uri"},
			"id":    map[string]interface{}{"type": "string", "format": "uuid"},
		}}},
		"annotated": {InputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{
			"value": map[string]interface{}{"type": []interface{}{"string", "number"}, "example": "example", "x-order": float64(1)},
		}}},
		"modern": {InputSchema: map[string]interface{}{
			"$schema": "https://json-schema.org/draft/2020-12/schema", "type": "object",
			"properties":        map[string]interface{}{"creditCard": map[string]interface{}{"type": "number"}, "billingAddress": map[string]interface{}{"type": "string"}},
			"dependentRequired": map[string]interface{}{"creditCard": []interface{}{"billingAddress"}},
		}},
	}
	tools := wf2Resolve(t, defs)
	if len(tools) != 3 {
		t.Fatalf("resolved %d tools, want 3", len(tools))
	}
	if _, err := tools["formatted"].ValidateInput(map[string]interface{}{"email": "not-an-email", "url": "x", "id": "y"}); err != nil {
		t.Errorf("formats must not be asserted: %v", err)
	}
	if _, err := tools["annotated"].ValidateInput(map[string]interface{}{"value": float64(1)}); err != nil {
		t.Errorf("union type with annotations rejected: %v", err)
	}
	if _, err := tools["modern"].ValidateInput(map[string]interface{}{"creditCard": float64(1234)}); err == nil {
		t.Error("2020-12 dependentRequired violation accepted, want a failed validation")
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > reconstructs provider tools preserving type, id, and args
func TestTSPortWf2ResolveReconstructsProviderTool(t *testing.T) {
	args := map[string]interface{}{"maxUses": float64(5), "allowedDomains": []interface{}{"vercel.com"}}
	got := wf2Resolve(t, map[string]SerializableToolDef{"webSearch": {Type: "provider", ID: "anthropic.web_search_20250305", Args: args, InputSchema: wf2QuerySchema()}})["webSearch"]
	if got.Type != "provider" || got.ProviderID != "anthropic.web_search_20250305" || !reflect.DeepEqual(got.ProviderArgs, args) {
		t.Fatalf("webSearch = type %q id %q args %v, want provider, anthropic.web_search_20250305, %v", got.Type, got.ProviderID, got.ProviderArgs, args)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: resolveSerializableTools > round-trips provider tool display metadata and deferred result support
func TestTSPortWf2ResolveRoundTripsProviderToolDisplayMetadata(t *testing.T) {
	got := wf2Resolve(t, wf2Serialize(t, types.Tool{
		Name: "program", Type: "provider", Title: "Program", Metadata: map[string]interface{}{"source": "provider"}, ProviderID: "test.program", ProviderArgs: map[string]interface{}{},
		ProviderExecuted: true, SupportsDeferredResults: true,
		Parameters:   map[string]interface{}{"type": "object", "properties": map[string]interface{}{"code": map[string]interface{}{"type": "string"}}, "required": []interface{}{"code"}},
		OutputSchema: map[string]interface{}{"type": "object", "properties": map[string]interface{}{"status": map[string]interface{}{"type": "string"}}, "required": []interface{}{"status"}},
	}))["program"]
	if got.Title != "Program" || !reflect.DeepEqual(got.Metadata, map[string]interface{}{"source": "provider"}) || !got.SupportsDeferredResults {
		t.Fatalf("program = title %q metadata %v supportsDeferredResults %v, want Program, {source: provider}, true", got.Title, got.Metadata, got.SupportsDeferredResults)
	}
}

// The five "input schema reuse" cases test the WeakMap cache of converted input
// schemas (known-differences.mdx, "WorkflowAgent durable-runtime internals":
// performance only, no observable behavior). Their conversion-count assertions
// (convert toHaveBeenCalledTimes) are N/A; what is observable, that a repeated
// serialization returns the same definitions and that nothing but the schema
// conversion is reused, is asserted here.

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet input schema reuse > returns the same definitions as a first serialization for Zod schemas
func TestTSPortWf2SerializeRepeatedGivesSameDefinitions(t *testing.T) {
	create := func() []types.Tool {
		return []types.Tool{{Name: "search", Description: "Search", Parameters: schema.NewSimpleJSONSchema(map[string]interface{}{
			"type": "object",
			"properties": map[string]interface{}{
				"query": map[string]interface{}{"type": "string", "description": "Search query"},
				"limit": map[string]interface{}{"type": "integer", "minimum": float64(1), "maximum": float64(10)},
			},
			"required": []interface{}{"query"},
		})}}
	}
	tools := create()
	first, err := SerializeToolSet(tools)
	if err != nil {
		t.Fatal(err)
	}
	again, err := SerializeToolSet(tools)
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := SerializeToolSet(create())
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(again, first) || !reflect.DeepEqual(again, fresh) {
		t.Fatalf("second serialization differs: first %+v, again %+v, fresh tools %+v", first, again, fresh)
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet input schema reuse > converts a replaced input schema
func TestTSPortWf2SerializeConvertsReplacedSchema(t *testing.T) {
	props := func(name string) schema.Schema {
		return schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{name: map[string]interface{}{"type": "string"}}})
	}
	tool := types.Tool{Name: "getWeather", Description: "Get weather", Parameters: props("city")}
	if _, err := SerializeToolSet([]types.Tool{tool}); err != nil {
		t.Fatal(err)
	}
	tool.Parameters = props("country")
	got := wf2Serialize(t, tool)["getWeather"]
	if !reflect.DeepEqual(got.InputSchema["properties"], map[string]interface{}{"country": map[string]interface{}{"type": "string"}}) {
		t.Fatalf("inputSchema.properties = %v, want only country", got.InputSchema["properties"])
	}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet input schema reuse > reads all other tool fields again on every call
func TestTSPortWf2SerializeRereadsOtherFields(t *testing.T) {
	describeCalls := 0
	sharedSchema := schema.NewSimpleJSONSchema(map[string]interface{}{"type": "object", "properties": map[string]interface{}{}})
	create := func(strict *bool) types.Tool {
		return types.Tool{Name: "getWeather", Parameters: sharedSchema, Strict: strict,
			DescriptionFunc: func(_ context.Context, o types.ToolDescriptionOptions) string {
				describeCalls++
				return "Weather in " + o.Context.(map[string]interface{})["city"].(string)
			}}
	}
	yes := true
	berlin, err := SerializeToolSetWithOptions(context.Background(), []types.Tool{create(nil)}, SerializeToolSetOptions{ToolsContext: map[string]interface{}{"getWeather": map[string]interface{}{"city": "Berlin"}}})
	if err != nil {
		t.Fatal(err)
	}
	paris, err := SerializeToolSetWithOptions(context.Background(), []types.Tool{create(&yes)}, SerializeToolSetOptions{ToolsContext: map[string]interface{}{"getWeather": map[string]interface{}{"city": "Paris"}}})
	if err != nil {
		t.Fatal(err)
	}
	if describeCalls != 2 || berlin["getWeather"].Description != "Weather in Berlin" || berlin["getWeather"].Strict != nil ||
		paris["getWeather"].Description != "Weather in Paris" || paris["getWeather"].Strict == nil || !*paris["getWeather"].Strict {
		t.Fatalf("describe calls %d, berlin %+v, paris %+v; want 2 calls, each call's own description and strict", describeCalls, berlin["getWeather"], paris["getWeather"])
	}
}

// wf2FailOnceSchema fails the first JSON Schema conversion.
type wf2FailOnceSchema struct{ calls *int }

func (s wf2FailOnceSchema) Validator() schema.Validator { return wf2FailOnceValidator(s) }

type wf2FailOnceValidator struct{ calls *int }

func (wf2FailOnceValidator) Validate(interface{}) error { return nil }
func (v wf2FailOnceValidator) JSONSchema() map[string]interface{} {
	*v.calls++
	if *v.calls == 1 {
		panic(errors.New("conversion failed"))
	}
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}
}

// TS: packages/workflow/src/serializable-schema.test.ts :: serializeToolSet input schema reuse > does not keep a schema whose conversion fails
func TestTSPortWf2SerializeDoesNotKeepFailedConversion(t *testing.T) {
	calls := 0
	tools := []types.Tool{{Name: "broken", Parameters: wf2FailOnceSchema{calls: &calls}}}
	// TS throws the conversion error; a Go conversion that panics fails the
	// serialization the same way (as the panic value or an error).
	failure := func() (failure string) {
		defer func() {
			if r := recover(); r != nil {
				failure = fmt.Sprint(r)
			}
		}()
		if _, err := SerializeToolSet(tools); err != nil {
			return err.Error()
		}
		return ""
	}()
	if !strings.Contains(failure, "conversion failed") {
		t.Fatalf("first serialization failure = %q, want it to carry %q", failure, "conversion failed")
	}
	got, err := SerializeToolSet(tools)
	if err != nil {
		t.Fatalf("second serialization failed: %v", err)
	}
	if !reflect.DeepEqual(got["broken"].InputSchema, map[string]interface{}{"type": "object", "properties": map[string]interface{}{}}) {
		t.Fatalf("second serialization inputSchema = %v, want the converted object schema (the failure must not be kept)", got["broken"].InputSchema)
	}
}
