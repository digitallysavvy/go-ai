package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// ToolOption configures a typed tool built by NewTool, MustNewTool,
// NewStreamingTool or MustNewStreamingTool.
type ToolOption func(*typedToolConfig)

type typedToolConfig struct {
	schema schema.Schema
}

// WithToolSchema replaces the input schema generated from the input type with
// s: s is what the model is sent and what validates the call. The input is
// still decoded into the input type afterwards. Use it to send a hand-written
// schema; the default is SchemaFor[In]().
func WithToolSchema(s schema.Schema) ToolOption {
	return func(c *typedToolConfig) { c.schema = s }
}

// NewTool builds a types.Tool whose execute function receives its input
// already decoded into In, the Go form of TS tool({inputSchema, execute}).
// The result is an ordinary types.Tool: use it anywhere a hand-written one
// works (GenerateText, StreamText, agents, approval, strict mode).
//
// In must be a struct, a pointer to a struct, or a map with string keys; any
// other type is an error, because a tool input is a JSON object. The model is
// sent SchemaFor[In](), the schema rule of the whole package: json tags name
// the fields, a field is required unless it has omitempty or omitzero (a
// pointer is nullable and still required), validate:"oneof=..." becomes an
// enum, and embedded structs,
// time.Time, json.RawMessage and every array (with items) are described as
// encoding/json handles them. Use WithToolSchema to send a different schema.
//
// A call is validated exactly as an untyped tool's input is (Tool.ValidateInput
// runs the schema validator), then decoded into In with encoding/json:
// unknown fields are ignored and numbers follow In's field types. A schema or
// decode failure makes the call invalid (InvalidToolInputError, so repair
// works as for any tool). Out is returned as the tool result unchanged, so
// ToModelOutput and the other Tool fields see it as is.
//
// Every other types.Tool field (Title, Strict, ToolApproval, ToModelOutput,
// InputExamples, Metadata, ContextSchema, ...) is set on the returned value.
// Do not replace Parameters or ValidateInput afterwards; use WithToolSchema.
func NewTool[In, Out any](
	name, description string,
	execute func(ctx context.Context, input In, options types.ToolExecutionOptions) (Out, error),
	opts ...ToolOption,
) (types.Tool, error) {
	if execute == nil {
		return types.Tool{}, errors.New("ai.NewTool: execute is nil")
	}
	tool, err := newTypedTool[In](name, description, opts)
	if err != nil {
		return types.Tool{}, err
	}
	tool.Execute = func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) (interface{}, error) {
		in, err := decodeToolInput[In](input)
		if err != nil {
			return nil, err
		}
		out, err := execute(ctx, in, options)
		if err != nil {
			return nil, err
		}
		return typedToolResult(out), nil
	}
	return tool, nil
}

// typedToolResult is a typed output as the tool result: a nil pointer is no
// result (nil, as an untyped execute returning nothing), not a non-nil
// interface holding a nil pointer.
func typedToolResult[Out any](out Out) interface{} {
	if v := reflect.ValueOf(out); v.Kind() == reflect.Pointer && v.IsNil() {
		return nil
	}
	return out
}

// MustNewTool is NewTool that panics on a construction error (a non-object
// input type, an empty name or a nil execute), for tools declared as package
// variables or in a literal.
func MustNewTool[In, Out any](
	name, description string,
	execute func(ctx context.Context, input In, options types.ToolExecutionOptions) (Out, error),
	opts ...ToolOption,
) types.Tool {
	tool, err := NewTool[In, Out](name, description, execute, opts...)
	if err != nil {
		panic(err)
	}
	return tool
}

// NewStreamingTool is NewTool for a generator-style tool, the typed twin of
// types.StreamingExecutor: every value the sequence yields is a preliminary
// result, and the last one is the tool's output.
func NewStreamingTool[In, Out any](
	name, description string,
	execute func(ctx context.Context, input In, options types.ToolExecutionOptions) iter.Seq2[Out, error],
	opts ...ToolOption,
) (types.Tool, error) {
	if execute == nil {
		return types.Tool{}, errors.New("ai.NewStreamingTool: execute is nil")
	}
	tool, err := newTypedTool[In](name, description, opts)
	if err != nil {
		return types.Tool{}, err
	}
	tool.Execute = types.StreamingExecutor(func(ctx context.Context, input map[string]interface{}, options types.ToolExecutionOptions) iter.Seq2[interface{}, error] {
		in, err := decodeToolInput[In](input)
		if err != nil {
			return func(yield func(interface{}, error) bool) { yield(nil, err) }
		}
		return func(yield func(interface{}, error) bool) {
			seq := execute(ctx, in, options)
			if seq == nil {
				return // nothing yielded: a nil output, as for any generator tool
			}
			for out, err := range seq {
				if !yield(typedToolResult(out), err) {
					return
				}
			}
		}
	})
	return tool, nil
}

// MustNewStreamingTool is NewStreamingTool that panics on a construction
// error.
func MustNewStreamingTool[In, Out any](
	name, description string,
	execute func(ctx context.Context, input In, options types.ToolExecutionOptions) iter.Seq2[Out, error],
	opts ...ToolOption,
) types.Tool {
	tool, err := NewStreamingTool[In, Out](name, description, execute, opts...)
	if err != nil {
		panic(err)
	}
	return tool
}

// newTypedTool builds the tool without its Execute: name, description, the
// input schema and the validator that also checks the input decodes into In.
func newTypedTool[In any](name, description string, opts []ToolOption) (types.Tool, error) {
	if name == "" {
		return types.Tool{}, errors.New("ai.NewTool: name is empty")
	}
	t := reflect.TypeFor[In]()
	if !isObjectInputType(t) {
		return types.Tool{}, cycleguard.Errorf("ai.NewTool: tool %q: input type %s must be a struct, a pointer to a struct or a map with string keys", name, t)
	}
	if cycleguard.HasSelfPointerType(t) {
		// encoding/json never returns from a decode into such a type.
		return types.Tool{}, cycleguard.Errorf("ai.NewTool: tool %q: input type %s holds a pointer type that points to itself", name, t)
	}
	var cfg typedToolConfig
	for _, opt := range opts {
		if opt != nil {
			opt(&cfg)
		}
	}
	sch := cfg.schema
	if sch == nil {
		sch = sfSchemaOf(t, true)
	}
	if schema.IsNone(sch) {
		return types.Tool{}, fmt.Errorf("ai.NewTool: tool %q: schema has no validator", name)
	}
	validator := sch.Validator()
	return types.Tool{
		Name:        name,
		Description: description,
		Parameters:  sch,
		ValidateInput: func(input interface{}) (interface{}, error) {
			if input == nil {
				input = map[string]interface{}{}
			}
			if err := validator.Validate(input); err != nil {
				return nil, err
			}
			// The validated value is the call's input, as TS's is the zod
			// parse result: a SchemaFor schema drops undeclared keys.
			input = sfStripUnknown(sch, input)
			if _, err := decodeToolInput[In](input); err != nil {
				return nil, err
			}
			return input, nil
		},
	}, nil
}

// isObjectInputType reports whether t decodes from a JSON object: a struct, a
// pointer to a struct, or a map keyed by a string kind.
func isObjectInputType(t reflect.Type) bool {
	if t == nil {
		return false
	}
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		return true
	case reflect.Map:
		return t.Key().Kind() == reflect.String
	}
	return false
}

// decodeToolInput decodes a validated tool input into In through its JSON
// text, so json tags, embedded structs, time.Time, json.RawMessage and custom
// UnmarshalJSON behave as they do for any encoding/json decode.
func decodeToolInput[In any](input interface{}) (In, error) {
	var in In
	if input == nil {
		input = map[string]interface{}{}
	}
	data, err := jsonstr.StdMarshalRecovering(input)
	if err != nil {
		return in, fmt.Errorf("$: %w", err)
	}
	if err := json.Unmarshal(data, &in); err != nil {
		return in, fmt.Errorf("$: %w", err)
	}
	return in, nil
}
