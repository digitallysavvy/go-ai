package ai

import (
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// TS: packages/provider-utils/src/parse-json.test.ts :: parseJSON > should parse JSON with schema validation
func TestCodexPutilsParseJSONSchemaString(t *testing.T) {
	output := ObjectOutput[map[string]any](ObjectOutputOptions{
		Schema: schema.NewSimpleJSONSchema(map[string]any{
			"type":       "object",
			"properties": map[string]any{"foo": map[string]any{"type": "string"}},
			"required":   []any{"foo"},
		}),
	})
	got, err := output.ParseCompleteOutput(t.Context(), ParseCompleteOutputOptions{Text: `{"foo": "bar"}`})
	if want := (map[string]any{"foo": "bar"}); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("parsed output = %#v, %v, want %#v", got, err, want)
	}
}

// TS: packages/provider-utils/src/parse-json.test.ts :: parseJSON > should throw TypeValidationError for schema validation failures
func TestCodexPutilsParseJSONSchemaFailure(t *testing.T) {
	output := ObjectOutput[map[string]any](ObjectOutputOptions{
		Schema: schema.NewSimpleJSONSchema(map[string]any{
			"type":       "object",
			"properties": map[string]any{"foo": map[string]any{"type": "number"}},
			"required":   []any{"foo"},
		}),
	})
	_, err := output.ParseCompleteOutput(t.Context(), ParseCompleteOutputOptions{Text: `{"foo": "bar"}`})
	var validationErr *providererrors.TypeValidationError
	if !errors.As(err, &validationErr) {
		t.Fatalf("error = %v (%T), want TypeValidationError", err, err)
	}
}

// TS: packages/provider-utils/src/parse-json.test.ts :: safeParseJSON > should handle schema validation failures
func TestCodexPutilsParseJSONSchemaFailureKeepsRawValue(t *testing.T) {
	output := ObjectOutput[map[string]any](ObjectOutputOptions{
		Schema: schema.NewSimpleJSONSchema(map[string]any{
			"type":       "object",
			"properties": map[string]any{"age": map[string]any{"type": "number"}},
			"required":   []any{"age"},
		}),
	})
	got, err := output.ParseCompleteOutput(t.Context(), ParseCompleteOutputOptions{Text: `{"age": "twenty"}`})
	var validationErr *providererrors.TypeValidationError
	if got != nil || !errors.As(err, &validationErr) {
		t.Fatalf("result = %#v, %v (%T), want nil and TypeValidationError", got, err, err)
	}
	if want := (map[string]any{"age": "twenty"}); !reflect.DeepEqual(validationErr.Value, want) {
		t.Fatalf("error value = %#v, want %#v", validationErr.Value, want)
	}
}
