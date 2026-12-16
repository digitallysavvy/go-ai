package ai

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of packages/ai/src/generate-text/output.test.ts. Go idioms: an
// unset text is the empty string (TS `text: undefined as any` has no Go
// form), a partial result of "undefined" is a nil *PartialOutput, and an
// array bound error is held by the constructor and returned by the first
// ResponseFormat / parse call (ArrayOutput has no error return).

func tsp5OutParse(text string) ParseCompleteOutputOptions {
	one, two, three := int64(1), int64(2), int64(3)
	return ParseCompleteOutputOptions{
		Text:     text,
		Response: &types.ResponseMetadata{ID: "123", Timestamp: time.Unix(1, 0), ModelID: "456"},
		Usage: &types.Usage{InputTokens: &one, OutputTokens: &two, TotalTokens: &three,
			InputDetails: &types.InputTokenDetails{NoCacheTokens: &one}, OutputDetails: &types.OutputTokenDetails{TextTokens: &two}},
		FinishReason: types.FinishReasonLength,
	}
}

// tsp5VerifyNoObject is TS verifyNoObjectGeneratedError with the shared context.
func tsp5VerifyNoObject(t *testing.T, err error, message string, opts ParseCompleteOutputOptions) *NoObjectGeneratedError {
	t.Helper()
	var e *NoObjectGeneratedError
	if !errors.As(err, &e) {
		t.Fatalf("err = %T %v, want *NoObjectGeneratedError", err, err)
	}
	if e.Message != message || !reflect.DeepEqual(e.Response, opts.Response) || !reflect.DeepEqual(e.Usage, opts.Usage) || e.FinishReason != opts.FinishReason {
		t.Errorf("NoObjectGeneratedError = message %q response %+v usage %+v finish %q", e.Message, e.Response, e.Usage, e.FinishReason)
	}
	return e
}

func tsp5Format(f *provider.ResponseFormat) map[string]interface{} {
	m := map[string]interface{}{"type": f.Type}
	if f.Schema != nil {
		m["schema"] = f.Schema
	}
	if f.Name != "" {
		m["name"] = f.Name
	}
	if f.Description != "" {
		m["description"] = f.Description
	}
	return m
}

func tsp5CheckFormat(t *testing.T, f *provider.ResponseFormat, err error, want string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	r87cstreambAssert(t, "responseFormat", tsp5Format(f), want)
}

func tsp5PartialIs[T any](t *testing.T, got *PartialOutput[T], err error, want string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	if want == "undefined" {
		if got != nil {
			t.Errorf("partial = %+v, want undefined (nil)", got)
		}
		return
	}
	if got == nil {
		t.Fatalf("partial is nil, want %s", want)
	}
	r87cstreambAssert(t, "partial", map[string]interface{}{"partial": got.Partial}, `{"partial":`+want+`}`)
}

const tsp5Content = `{"$schema":"http://json-schema.org/draft-07/schema#","additionalProperties":false,"properties":{"content":{"type":"string"}},"required":["content"],"type":"object"}`

func tsp5ContentSchema() map[string]interface{} {
	return map[string]interface{}{"$schema": "http://json-schema.org/draft-07/schema#", "additionalProperties": false, "type": "object",
		"properties": map[string]interface{}{"content": map[string]interface{}{"type": "string"}}, "required": []interface{}{"content"}}
}

func tsp5ObjectOutput(name, desc string) Output[map[string]interface{}, map[string]interface{}] {
	return ObjectOutput[map[string]interface{}](ObjectOutputOptions{Schema: schema.NewSimpleJSONSchema(tsp5ContentSchema()), Name: name, Description: desc})
}

func tsp5ElementSchema() schema.Schema {
	s := tsp5ContentSchema()
	delete(s, "$schema")
	return schema.NewSimpleJSONSchema(s)
}

func tsp5ArrayOutput(opts ArrayOutputOptions[map[string]interface{}]) Output[[]map[string]interface{}, []map[string]interface{}] {
	if opts.ElementSchema == nil {
		opts.ElementSchema = tsp5ElementSchema()
	}
	return ArrayOutput[map[string]interface{}](opts)
}

func tsp5StringArray(opts ArrayOutputOptions[string]) Output[[]string, []string] {
	opts.ElementSchema = schema.NewSimpleJSONSchema(map[string]interface{}{"type": "string"})
	return ArrayOutput[string](opts)
}

func tsp5ChoiceOutput(name, desc string) Output[string, string] {
	return ChoiceOutput[string](ChoiceOutputOptions[string]{Options: []string{"aaa", "aab", "ccc"}, Name: name, Description: desc})
}

// --- Output.text ---

// TS: packages/ai/src/generate-text/output.test.ts :: Output.text > responseFormat > should return the text as is
func TestTSPortCore5_OutputTextResponseFormat(t *testing.T) {
	f, err := TextOutput().ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"type":"text"}`)
}

func TestTSPortCore5_OutputTextParseComplete(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.text > parseCompleteOutput > should return the text as is
		{"text as is", "some output"},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.text > parseCompleteOutput > should handle empty string
		{"empty string", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := TextOutput().ParseCompleteOutput(context.Background(), tsp5OutParse(tc.text))
			if err != nil || got != tc.text {
				t.Errorf("ParseCompleteOutput(%q) = %q, %v", tc.text, got, err)
			}
		})
	}
}

func TestTSPortCore5_OutputTextParsePartial(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.text > parsePartialOutput > should return the string as partial
		{"string as partial", "partial text"},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.text > parsePartialOutput > should handle empty string partial
		{"empty string partial", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := TextOutput().ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: tc.text})
			if err != nil || got == nil || got.Partial != tc.text {
				t.Errorf("ParsePartialOutput(%q) = %+v, %v", tc.text, got, err)
			}
		})
	}
}

// --- Output.object ---

// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > responseFormat > should return the JSON schema for the object
func TestTSPortCore5_OutputObjectResponseFormat(t *testing.T) {
	f, err := tsp5ObjectOutput("", "").ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"schema":`+tsp5Content+`,"type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > responseFormat > should include name and description when provided
func TestTSPortCore5_OutputObjectResponseFormatNameDescription(t *testing.T) {
	f, err := tsp5ObjectOutput("test-name", "test description").ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"description":"test description","name":"test-name","schema":`+tsp5Content+`,"type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parseCompleteOutput > should parse the output of the model
func TestTSPortCore5_OutputObjectParseComplete(t *testing.T) {
	got, err := tsp5ObjectOutput("", "").ParseCompleteOutput(context.Background(), tsp5OutParse(`{ "content": "test" }`))
	if err != nil || !reflect.DeepEqual(got, map[string]interface{}{"content": "test"}) {
		t.Fatalf("got %#v, %v", got, err)
	}
}

func TestTSPortCore5_OutputObjectParseCompleteErrors(t *testing.T) {
	// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parseCompleteOutput > should throw NoObjectGeneratedError when parsing fails
	t.Run("parsing fails", func(t *testing.T) {
		opts := tsp5OutParse(`{ broken json`)
		_, err := tsp5ObjectOutput("", "").ParseCompleteOutput(context.Background(), opts)
		_ = tsp5VerifyNoObject(t, err, "No object generated: could not parse the response.", opts)
	})
	// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parseCompleteOutput > should throw NoObjectGeneratedError when schema validation fails
	t.Run("schema validation fails", func(t *testing.T) {
		opts := tsp5OutParse(`{ "content": 123 }`)
		_, err := tsp5ObjectOutput("", "").ParseCompleteOutput(context.Background(), opts)
		_ = tsp5VerifyNoObject(t, err, "No object generated: response did not match schema.", opts)
	})
}

func TestTSPortCore5_OutputObjectParsePartial(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parsePartialOutput > should return partial object for valid JSON
		{"valid JSON", `{ "content": "test" }`, `{"content":"test"}`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parsePartialOutput > should return partial object for repairable JSON
		{"repairable JSON", `{ "content": "test"`, `{"content":"test"}`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parsePartialOutput > should handle partial object with missing closing brace
		{"missing closing brace", `{ "content": "partial", "count": 42`, `{"content":"partial","count":42}`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parsePartialOutput > should handle empty string input
		{"empty string", ``, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parsePartialOutput > should handle partial string value
		{"partial string value", `{ "content": "partial str`, `{"content":"partial str"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tsp5ObjectOutput("", "").ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: tc.text})
			tsp5PartialIs(t, got, err, tc.want)
		})
	}
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.object > parsePartialOutput > should handle partial array
func TestTSPortCore5_OutputObjectParsePartialArray(t *testing.T) {
	out := ObjectOutput[map[string]interface{}](ObjectOutputOptions{Schema: schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"items": map[string]interface{}{"type": "array", "items": map[string]interface{}{"type": "string"}}}, "required": []interface{}{"items"}})})
	got, err := out.ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: `{ "items": ["a", "b"`})
	tsp5PartialIs(t, got, err, `{"items":["a","b"]}`)
}

// --- Output.array ---

const tsp5ArrayFormat = `{"$schema":"http://json-schema.org/draft-07/schema#","additionalProperties":false,"properties":{"elements":{"items":{"additionalProperties":false,"properties":{"content":{"type":"string"}},"required":["content"],"type":"object"},"type":"array"}},"required":["elements"],"type":"object"}`

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > responseFormat > should return the JSON schema for the array
func TestTSPortCore5_OutputArrayResponseFormat(t *testing.T) {
	f, err := tsp5ArrayOutput(ArrayOutputOptions[map[string]interface{}]{}).ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"schema":`+tsp5ArrayFormat+`,"type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > responseFormat > should include minItems and maxItems in the array schema
func TestTSPortCore5_OutputArrayResponseFormatBounds(t *testing.T) {
	zero, three := 0, 3
	f, err := tsp5StringArray(ArrayOutputOptions[string]{MinItems: &zero, MaxItems: &three}).ResponseFormat(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	elements := f.Schema.(map[string]interface{})["properties"].(map[string]interface{})["elements"].(map[string]interface{})
	if elements["type"] != "array" || elements["minItems"] != 0 || elements["maxItems"] != 3 {
		t.Errorf("elements schema = %v", elements)
	}
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > responseFormat > should include name and description when provided
func TestTSPortCore5_OutputArrayResponseFormatNameDescription(t *testing.T) {
	f, err := tsp5ArrayOutput(ArrayOutputOptions[map[string]interface{}]{Name: "test-array-name", Description: "test array description"}).ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"description":"test array description","name":"test-array-name","schema":`+tsp5ArrayFormat+`,"type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > responseFormat > should preserve root-level %s when wrapping the element schema
func TestTSPortCore5_OutputArrayPreservesRootDefinitions(t *testing.T) {
	for _, keyword := range []string{"definitions", "$defs"} {
		t.Run(keyword, func(t *testing.T) {
			ref := "#/definitions/Shared"
			if keyword == "$defs" {
				ref = "#/$defs/Shared"
			}
			element := map[string]interface{}{
				"type": "object", "properties": map[string]interface{}{"shared": map[string]interface{}{"$ref": ref}},
				"required": []interface{}{"shared"}, "additionalProperties": false,
				keyword: map[string]interface{}{"Shared": map[string]interface{}{"type": "string"}},
			}
			f, err := tsp5ArrayOutput(ArrayOutputOptions[map[string]interface{}]{ElementSchema: schema.NewSimpleJSONSchema(element)}).ResponseFormat(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			root := f.Schema.(map[string]interface{})
			if !reflect.DeepEqual(root[keyword], map[string]interface{}{"Shared": map[string]interface{}{"type": "string"}}) {
				t.Errorf("root %s = %v", keyword, root[keyword])
			}
			items := root["properties"].(map[string]interface{})["elements"].(map[string]interface{})["items"].(map[string]interface{})
			if !reflect.DeepEqual(items["properties"], map[string]interface{}{"shared": map[string]interface{}{"$ref": ref}}) {
				t.Errorf("items properties = %v", items["properties"])
			}
			if _, has := items[keyword]; has {
				t.Errorf("items still has %s", keyword)
			}
		})
	}
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > bounds validation > should reject invalid $name values
//
// Go idiom: minItems/maxItems are *int, so the 1.5 values cannot be written;
// the negative values are rejected with an InvalidArgumentError.
func TestTSPortCore5_OutputArrayRejectsInvalidBounds(t *testing.T) {
	neg := -1
	for name, opts := range map[string]ArrayOutputOptions[string]{"minItems": {MinItems: &neg}, "maxItems": {MaxItems: &neg}} {
		_, err := tsp5StringArray(opts).ResponseFormat(context.Background())
		var invalid *providererrors.InvalidArgumentError
		if !errors.As(err, &invalid) || invalid.Field != name {
			t.Errorf("%s -1: err = %v, want InvalidArgumentError for %s", name, err, name)
		}
	}
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > bounds validation > should reject minItems greater than maxItems
func TestTSPortCore5_OutputArrayRejectsMinGreaterThanMax(t *testing.T) {
	three, two := 3, 2
	_, err := tsp5StringArray(ArrayOutputOptions[string]{MinItems: &three, MaxItems: &two}).ResponseFormat(context.Background())
	var invalid *providererrors.InvalidArgumentError
	if !errors.As(err, &invalid) || invalid.Field != "minItems" || invalid.Value != 3 || invalid.Message != "minItems must be less than or equal to maxItems" {
		t.Fatalf("err = %#v", err)
	}
}

func TestTSPortCore5_OutputArrayParseComplete(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []map[string]interface{}
	}{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > parseCompleteOutput > should parse the output of the model
		{`{ "elements": [{ "content": "test" }] }`, []map[string]interface{}{{"content": "test"}}},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > parseCompleteOutput > should return validated values for multiple elements
		{`{ "elements": [{ "content": "a" }, { "content": "b" }, { "content": "c" }] }`, []map[string]interface{}{{"content": "a"}, {"content": "b"}, {"content": "c"}}},
	} {
		t.Run(tc.text, func(t *testing.T) {
			got, err := tsp5ArrayOutput(ArrayOutputOptions[map[string]interface{}]{}).ParseCompleteOutput(context.Background(), tsp5OutParse(tc.text))
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Errorf("ParseCompleteOutput(%s) = %#v, %v", tc.text, got, err)
			}
		})
	}
}

func TestTSPortCore5_OutputArrayParseCompleteErrors(t *testing.T) {
	// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > parseCompleteOutput > should throw NoObjectGeneratedError when parsing fails
	t.Run("parsing fails", func(t *testing.T) {
		opts := tsp5OutParse(`{ broken json`)
		_, err := tsp5ArrayOutput(ArrayOutputOptions[map[string]interface{}]{}).ParseCompleteOutput(context.Background(), opts)
		_ = tsp5VerifyNoObject(t, err, "No object generated: could not parse the response.", opts)
	})
	// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > parseCompleteOutput > should throw NoObjectGeneratedError when schema validation fails
	t.Run("schema validation fails", func(t *testing.T) {
		opts := tsp5OutParse(`{ "elements": [{ "content": 123 }] }`)
		_, err := tsp5ArrayOutput(ArrayOutputOptions[map[string]interface{}]{}).ParseCompleteOutput(context.Background(), opts)
		_ = tsp5VerifyNoObject(t, err, "No object generated: response did not match schema.", opts)
	})
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > parseCompleteOutput > should accept output within the configured bounds
func TestTSPortCore5_OutputArrayAcceptsWithinBounds(t *testing.T) {
	two, three := 2, 3
	got, err := tsp5StringArray(ArrayOutputOptions[string]{MinItems: &two, MaxItems: &three}).ParseCompleteOutput(context.Background(), tsp5OutParse(`{ "elements": ["a", "b"] }`))
	if err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("got %#v, %v", got, err)
	}
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > parseCompleteOutput > should reject output $name
func TestTSPortCore5_OutputArrayRejectsOutOfBounds(t *testing.T) {
	two := 2
	for _, tc := range []struct {
		name  string
		opts  ArrayOutputOptions[string]
		text  string
		cause string
	}{
		{"below minItems", ArrayOutputOptions[string]{MinItems: &two}, `{ "elements": ["a"] }`, "elements array must contain at least 2 items"},
		{"above maxItems", ArrayOutputOptions[string]{MaxItems: &two}, `{ "elements": ["a", "b", "c"] }`, "elements array must contain at most 2 items"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			opts := tsp5OutParse(tc.text)
			_, err := tsp5StringArray(tc.opts).ParseCompleteOutput(context.Background(), opts)
			e := tsp5VerifyNoObject(t, err, "No object generated: response did not match schema.", opts)
			var validation *providererrors.TypeValidationError
			if !errors.As(e.Cause, &validation) || !strings.Contains(validation.Error(), tc.cause) {
				t.Errorf("cause = %#v, want a TypeValidationError containing %q", e.Cause, tc.cause)
			}
		})
	}
}

func TestTSPortCore5_OutputArrayParsePartial(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > array.parsePartialOutput > should parse partial output successfully for successful-parse
		{"successful-parse", `{ "elements": [{ "content": "a" }, { "content": "b" }] }`, `[{"content":"a"},{"content":"b"}]`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > array.parsePartialOutput > should parse partial output successfully for repaired-parse (returns all but last element)
		{"repaired-parse", `{ "elements": [{ "content": "a" }, { "content": "b" }`, `[{"content":"a"}]`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > array.parsePartialOutput > should return undefined for failed-parse
		{"failed-parse", `{ not valid json`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > array.parsePartialOutput > should return undefined if elements is missing
		{"elements missing", `{ "foo": [1,2,3] }`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > array.parsePartialOutput > should return undefined if elements is not an array
		{"elements not an array", `{ "elements": "not-an-array" }`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.array > array.parsePartialOutput > should handle an empty array of elements
		{"empty elements", `{ "elements": [] }`, `[]`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tsp5ArrayOutput(ArrayOutputOptions[map[string]interface{}]{}).ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: tc.text})
			tsp5PartialIs(t, got, err, tc.want)
		})
	}
}

// --- Output.choice ---

const tsp5ChoiceFormat = `{"$schema":"http://json-schema.org/draft-07/schema#","additionalProperties":false,"properties":{"result":{"enum":["aaa","aab","ccc"],"type":"string"}},"required":["result"],"type":"object"}`

// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > responseFormat > should return the JSON schema for the choice
func TestTSPortCore5_OutputChoiceResponseFormat(t *testing.T) {
	f, err := tsp5ChoiceOutput("", "").ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"schema":`+tsp5ChoiceFormat+`,"type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > responseFormat > should include name and description when provided
func TestTSPortCore5_OutputChoiceResponseFormatNameDescription(t *testing.T) {
	f, err := tsp5ChoiceOutput("test-choice-name", "test choice description").ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"description":"test choice description","name":"test-choice-name","schema":`+tsp5ChoiceFormat+`,"type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parseCompleteOutput > should parse a valid choice output
func TestTSPortCore5_OutputChoiceParseComplete(t *testing.T) {
	got, err := tsp5ChoiceOutput("", "").ParseCompleteOutput(context.Background(), tsp5OutParse(`{ "result": "aaa" }`))
	if err != nil || got != "aaa" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestTSPortCore5_OutputChoiceParseCompleteErrors(t *testing.T) {
	for _, tc := range []struct{ name, text, message string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parseCompleteOutput > should throw NoObjectGeneratedError if JSON is invalid
		{"JSON is invalid", `{ broken json`, "No object generated: could not parse the response."},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parseCompleteOutput > should throw NoObjectGeneratedError if result is missing
		{"result is missing", `{}`, "No object generated: response did not match schema."},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parseCompleteOutput > should throw NoObjectGeneratedError if result value is not a valid choice
		{"not a valid choice", `{ "result": "d" }`, "No object generated: response did not match schema."},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parseCompleteOutput > should throw NoObjectGeneratedError if result is not a string
		{"result is not a string", `{ "result": 5 }`, "No object generated: response did not match schema."},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parseCompleteOutput > should throw NoObjectGeneratedError if top-level is not an object
		{"top-level is not an object", `"a"`, "No object generated: response did not match schema."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tsp5ChoiceOutput("", "").ParseCompleteOutput(context.Background(), tsp5OutParse(tc.text))
			var e *NoObjectGeneratedError
			if !errors.As(err, &e) || e.Message != tc.message {
				t.Fatalf("err = %v, want NoObjectGeneratedError %q", err, tc.message)
			}
		})
	}
}

func TestTSPortCore5_OutputChoiceParsePartial(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should parse a valid exact partial choice output
		{"exact partial", `{ "result": "aaa" }`, `"aaa"`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined if JSON is invalid
		{"JSON is invalid", `{ broken json`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined if result is missing
		{"result is missing", `{}`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return ambiguous if result is a prefix matching multiple options (repaired-parse)
		{"prefix matching multiple options (empty prefix, repaired)", `{ "result": "`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return the single matching partial if only one option matches (repaired-parse)
		{"single matching option (repaired)", `{ "result": "c`, `"ccc"`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined if result does not match any choice
		{"result matches no choice", `{ "result": "z" }`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined if result is not a string
		{"result is not a string", `{ "result": 5 }`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined if top-level is not an object
		{"top-level is not an object", `"a"`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return full match as partial for "successful-parse" and valid choice
		{"full match for successful-parse", `{ "result": "aab" }`, `"aab"`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined for an incomplete prefix that doesn't match any choice
		{"incomplete prefix that matches no choice", `{ "result": "x" }`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined for a prefix matching multiple options
		{"prefix matching multiple options", `{ "result": "a`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.choice > parsePartialOutput > should return undefined if partial result is null
		{"partial result is null", `null`, `undefined`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tsp5ChoiceOutput("", "").ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: tc.text})
			tsp5PartialIs(t, got, err, tc.want)
		})
	}
}

// --- Output.json ---

// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > responseFormat > should return json responseFormat
func TestTSPortCore5_OutputJSONResponseFormat(t *testing.T) {
	f, err := JSONOutput(JSONOutputOptions{}).ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > responseFormat > should include name and description when provided
func TestTSPortCore5_OutputJSONResponseFormatNameDescription(t *testing.T) {
	f, err := JSONOutput(JSONOutputOptions{Name: "test-json-name", Description: "test json description"}).ResponseFormat(context.Background())
	tsp5CheckFormat(t, f, err, `{"description":"test json description","name":"test-json-name","type":"json"}`)
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parseCompleteOutput > should parse valid JSON
func TestTSPortCore5_OutputJSONParseComplete(t *testing.T) {
	got, err := JSONOutput(JSONOutputOptions{}).ParseCompleteOutput(context.Background(), tsp5OutParse(`{"a": 1, "b": [2,3]}`))
	r87cstreambAssert(t, "output", got, `{"a":1,"b":[2,3]}`)
	if err != nil {
		t.Fatal(err)
	}
}

func TestTSPortCore5_OutputJSONParseCompleteErrors(t *testing.T) {
	for _, tc := range []struct{ name, text string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parseCompleteOutput > should throw if JSON is invalid
		{"JSON is invalid", `{ a: 1 }`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parseCompleteOutput > should throw if JSON is just text
		{"JSON is just text", `foo`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := JSONOutput(JSONOutputOptions{}).ParseCompleteOutput(context.Background(), tsp5OutParse(tc.text))
			if err == nil || !strings.Contains(err.Error(), "No object generated: could not parse the response.") {
				t.Errorf("ParseCompleteOutput(%q) err = %v", tc.text, err)
			}
		})
	}
}

func TestTSPortCore5_OutputJSONParsePartial(t *testing.T) {
	for _, tc := range []struct{ name, text, want string }{
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parsePartialOutput > should parse partial valid JSON (successful-parse)
		{"successful-parse", `{ "foo": 1, "bar": [2, 3] }`, `{"foo":1,"bar":[2,3]}`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parsePartialOutput > should return undefined for invalid partial
		{"invalid partial", `invalid!`, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parsePartialOutput > should return undefined for undefined input
		{"empty input", ``, `undefined`},
		// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parsePartialOutput > should return undefined if parsed value is undefined
		{"parsed value undefined", `undefined`, `undefined`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := JSONOutput(JSONOutputOptions{}).ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: tc.text})
			tsp5PartialIs(t, got, err, tc.want)
		})
	}
}

// TS: packages/ai/src/generate-text/output.test.ts :: Output.json > parsePartialOutput > should parse partial valid JSON (repaired-parse)
func TestTSPortCore5_OutputJSONParsePartialRepaired(t *testing.T) {
	got, err := JSONOutput(JSONOutputOptions{}).ParsePartialOutput(context.Background(), ParsePartialOutputOptions{Text: `{ "foo": 123`})
	if err != nil {
		t.Fatal(err)
	}
	// TS accepts undefined or any partial value.
	if got != nil && got.Partial == nil {
		t.Errorf("partial = %+v, want undefined or a value", got)
	}
}
