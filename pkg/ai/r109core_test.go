package ai

import (
	"context"
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func r109coreNoSchemas() map[string]schema.Schema {
	return map[string]schema.Schema{
		"nil interface":     nil,
		"nil SimpleJSON":    (*schema.SimpleJSONSchema)(nil),
		"zero SimpleJSON":   &schema.SimpleJSONSchema{},
		"nil SimpleStruct":  (*schema.SimpleStructSchema)(nil),
		"zero SimpleStruct": &schema.SimpleStructSchema{},
		"nil Ordered":       (*schema.OrderedSchema)(nil),
	}
}

func r109coreRequireNoPanic(t *testing.T, name string, f func()) {
	t.Helper()
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("%s panicked: %v", name, r)
		}
	}()
	f()
}

// A typed nil or empty schema wrapper is no schema: GenerateObject and
// StreamObject answer an object / array request without one with the
// "schema is required" argument error (v0.5.2 did not panic on these; the
// nil Validator() of a wrapper was called through).
func TestR109coreObjectEntryPointsTreatNoSchemaAsNone(t *testing.T) {
	model := &testutil.MockLanguageModel{
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			return &types.GenerateResult{Text: "{}", FinishReason: types.FinishReasonStop}, nil
		},
	}
	for name, s := range r109coreNoSchemas() {
		for _, mode := range []ObjectOutputMode{ObjectModeObject, ObjectModeArray} {
			r109coreRequireNoPanic(t, "GenerateObject "+name, func() {
				_, err := GenerateObject(context.Background(), GenerateObjectOptions{Model: model, Prompt: "x", Schema: s, OutputMode: mode})
				var inv *providererrors.InvalidArgumentError
				if !errors.As(err, &inv) || inv.Field != "schema" {
					t.Errorf("GenerateObject %s %s: err = %v, want InvalidArgumentError on schema", name, mode, err)
				}
			})
			r109coreRequireNoPanic(t, "StreamObject "+name, func() {
				_, err := StreamObject(context.Background(), StreamObjectOptions{Model: model, Prompt: "x", Schema: s, OutputMode: mode})
				var inv *providererrors.InvalidArgumentError
				if !errors.As(err, &inv) || inv.Field != "schema" {
					t.Errorf("StreamObject %s %s: err = %v, want InvalidArgumentError on schema", name, mode, err)
				}
			})
		}
	}
}

// ObjectOutput and ArrayOutput without a schema report the required-schema
// error from every method instead of calling Validator() on nothing.
func TestR109coreOutputsWithoutSchemaReportRequiredSchema(t *testing.T) {
	ctx := context.Background()
	for name, s := range r109coreNoSchemas() {
		obj := ObjectOutput[map[string]any](ObjectOutputOptions{Schema: s})
		arr := ArrayOutput[map[string]any](ArrayOutputOptions[map[string]any]{ElementSchema: s})
		r109coreRequireNoPanic(t, "ObjectOutput "+name, func() {
			if _, err := obj.ResponseFormat(ctx); err == nil {
				t.Errorf("ObjectOutput %s: ResponseFormat error = nil", name)
			}
			if _, err := obj.ParseCompleteOutput(ctx, ParseCompleteOutputOptions{Text: `{"a":1}`}); err == nil {
				t.Errorf("ObjectOutput %s: ParseCompleteOutput error = nil", name)
			}
			if got, err := obj.ParsePartialOutput(ctx, ParsePartialOutputOptions{Text: `{"a":1`}); got != nil || err != nil {
				t.Errorf("ObjectOutput %s: ParsePartialOutput = %v, %v; want nil, nil", name, got, err)
			}
		})
		r109coreRequireNoPanic(t, "ArrayOutput "+name, func() {
			if _, err := arr.ResponseFormat(ctx); err == nil {
				t.Errorf("ArrayOutput %s: ResponseFormat error = nil", name)
			}
			if _, err := arr.ParseCompleteOutput(ctx, ParseCompleteOutputOptions{Text: `{"elements":[{"a":1}]}`}); err == nil {
				t.Errorf("ArrayOutput %s: ParseCompleteOutput error = nil", name)
			}
			if got, err := arr.ParsePartialOutput(ctx, ParsePartialOutputOptions{Text: `{"elements":[{"a":1}`}); got != nil || err != nil {
				t.Errorf("ArrayOutput %s: ParsePartialOutput = %v, %v; want nil, nil", name, got, err)
			}
		})
	}
	// A real schema is unchanged.
	real := schema.NewSimpleJSONSchema(map[string]any{"type": "object"})
	rf, err := ObjectOutput[map[string]any](ObjectOutputOptions{Schema: real}).ResponseFormat(ctx)
	if err != nil || rf == nil || rf.Schema == nil {
		t.Fatalf("ObjectOutput with a schema: %v, %v", rf, err)
	}
}

// A typed nil or empty schema wrapper as a tool's ContextSchema or the UI
// message MetadataSchema is no schema: the value passes unchanged.
func TestR109coreNoSchemaWrapperAsContextAndMetadataSchema(t *testing.T) {
	for name, s := range r109coreNoSchemas() {
		r109coreRequireNoPanic(t, "validateToolContext "+name, func() {
			got, err := validateToolContext(&types.Tool{ContextSchema: s}, "t", map[string]any{"a": 1})
			if err != nil || got == nil {
				t.Errorf("validateToolContext %s = %v, %v; want the value unchanged", name, got, err)
			}
		})
		r109coreRequireNoPanic(t, "ValidateUIMessages "+name, func() {
			msgs := []map[string]any{{"id": "m1", "role": "user", "parts": []any{map[string]any{"type": "text", "text": "hi"}}, "metadata": map[string]any{"k": 1}}}
			if _, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: msgs, MetadataSchema: s}); err != nil {
				t.Errorf("ValidateUIMessages %s: %v", name, err)
			}
		})
	}
}
