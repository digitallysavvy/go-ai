package ai

import (
	"context"
	"errors"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Ports of resolve-tool-approval.test.ts. Go idioms: approval functions are
// synchronous (the Promise twins are proposed N/A), "undefined" is a zero
// ToolApprovalResult, vi.fn call checks are recorded options.

const tsp7RTAFile = "packages/ai/src/generate-text/resolve-tool-approval.test.ts"

func tsp7RTACall(name string) types.ToolCall {
	return types.ToolCall{ID: "call-1", ToolName: name, Arguments: map[string]interface{}{"city": "Berlin"}}
}

func tsp7RTAMessages() []types.Message {
	return []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "hello"}}}}
}

func tsp7RTATool(mod func(*types.Tool)) []types.Tool {
	tool := types.Tool{Name: "weather", Parameters: map[string]interface{}{
		"type": "object", "properties": map[string]interface{}{"city": map[string]interface{}{"type": "string"}}, "required": []interface{}{"city"},
	}}
	if mod != nil {
		mod(&tool)
	}
	return []types.Tool{tool}
}

func tsp7RTAApiKeySchema() schema.Schema {
	return schema.NewSimpleJSONSchema(map[string]interface{}{
		"type": "object", "required": []string{"apiKey"},
		"properties": map[string]interface{}{"apiKey": map[string]interface{}{"type": "string"}},
	})
}

func tsp7RTAWant(t *testing.T, got types.ToolApprovalResult, err error, status types.ToolApprovalStatus, reason string) {
	t.Helper()
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	var want *string
	if reason != "" {
		want = &reason
	}
	if got.Status != status || !reflect.DeepEqual(got.Reason, want) {
		t.Fatalf("result = %+v (reason %v), want status %q reason %v", got, got.Reason, status, want)
	}
}

func TestTSPortCore7_ResolveToolApproval(t *testing.T) {
	ctx := context.Background()
	call := tsp7RTACall("weather")
	msgs := tsp7RTAMessages()

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > returns not-applicable when neither user-defined nor tool-defined approval is configured
	t.Run("not-applicable when nothing configured", func(t *testing.T) {
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{}, nil)
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusNotApplicable, "")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > GenericToolApprovalFunction (toolApproval as a function) > invokes the generic function and normalizes a string status
	t.Run("generic function normalizes a string status", func(t *testing.T) {
		generic, toolDefined := 0, 0
		tools := tsp7RTATool(func(tl *types.Tool) {
			tl.ToolApproval = types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				toolDefined++
				return true
			})
		})
		got, err := resolveToolApproval(ctx, call, tools, msgs, map[string]interface{}{}, map[string]interface{}{},
			types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
				generic++
				return types.ToolApprovalResult{Status: "denied"}
			}))
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusDenied, "")
		if generic != 1 || toolDefined != 0 {
			t.Fatalf("generic calls = %d, tool-defined calls = %d", generic, toolDefined)
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > GenericToolApprovalFunction (toolApproval as a function) > passes toolCall, tools, toolsContext, messages, and runtimeContext to the generic function
	t.Run("generic function receives its options", func(t *testing.T) {
		tools := tsp7RTATool(nil)
		toolsContext := map[string]interface{}{"weather": map[string]interface{}{"requestId": "req-1"}}
		runtimeContext := map[string]interface{}{"tenantId": "t-1"}
		var seen types.ToolApprovalOptions
		_, err := resolveToolApproval(ctx, call, tools, msgs, runtimeContext, toolsContext,
			types.GenericToolApprovalFunc(func(o types.ToolApprovalOptions) types.ToolApprovalResult {
				seen = o
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
			}))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(seen.ToolCall, call) || !reflect.DeepEqual(seen.Tools, tools) || !reflect.DeepEqual(seen.ToolsContext, toolsContext) ||
			!reflect.DeepEqual(seen.Messages, msgs) || !reflect.DeepEqual(seen.RuntimeContext, runtimeContext) {
			t.Fatalf("options = %+v", seen)
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > GenericToolApprovalFunction (toolApproval as a function) > treats undefined returned by the generic function as not-applicable
	t.Run("generic function returning nothing is not-applicable", func(t *testing.T) {
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{},
			types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult { return types.ToolApprovalResult{} }))
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusNotApplicable, "")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > GenericToolApprovalFunction (toolApproval as a function) > passes through an object status including reason from the generic function
	t.Run("generic function object status keeps its reason", func(t *testing.T) {
		reason := "policy block"
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{},
			types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
			}))
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusDenied, "policy block")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > GenericToolApprovalFunction (toolApproval as a function) > passes the same messages and toolsContext references to the generic function
	t.Run("generic function gets the same messages and toolsContext", func(t *testing.T) {
		modelMessages := []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "first"}}},
			{Role: types.RoleAssistant, Content: []types.ContentPart{types.TextContent{Text: "second"}}},
		}
		toolsContext := map[string]interface{}{"weather": map[string]interface{}{"scope": "read"}, "otherTool": map[string]interface{}{"flag": true}}
		runtimeContext := map[string]interface{}{"traceId": "trace-1"}
		var seen types.ToolApprovalOptions
		called := false
		_, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), modelMessages, runtimeContext, toolsContext,
			types.GenericToolApprovalFunc(func(o types.ToolApprovalOptions) types.ToolApprovalResult {
				called, seen = true, o
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
			}))
		if err != nil || !called {
			t.Fatalf("err = %v, called = %v", err, called)
		}
		if &seen.Messages[0] != &modelMessages[0] || len(seen.Messages) != len(modelMessages) {
			t.Fatal("messages are not the same slice")
		}
		if reflect.ValueOf(seen.ToolsContext).Pointer() != reflect.ValueOf(toolsContext).Pointer() {
			t.Fatal("toolsContext is not the same map")
		}
		if reflect.ValueOf(seen.RuntimeContext.(map[string]interface{})).Pointer() != reflect.ValueOf(runtimeContext).Pointer() {
			t.Fatal("runtimeContext is not the same map")
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > SingleToolApprovalFunction (per-tool approval) > passes the same messages reference and validated toolContext to the per-tool function
	t.Run("per-tool function gets the same messages and validated context", func(t *testing.T) {
		modelMessages := []types.Message{
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "step 1"}}},
			{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "step 2"}}},
		}
		var gotInput map[string]interface{}
		var gotOpts types.SingleToolApprovalOptions
		_, err := resolveToolApproval(ctx, call, tsp7RTATool(func(tl *types.Tool) { tl.ContextSchema = tsp7RTAApiKeySchema() }), modelMessages,
			map[string]interface{}{}, map[string]interface{}{"weather": map[string]interface{}{"apiKey": "secret"}},
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(in map[string]interface{}, o types.SingleToolApprovalOptions) types.ToolApprovalResult {
				gotInput, gotOpts = in, o
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
			})})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotInput, map[string]interface{}{"city": "Berlin"}) || gotOpts.ToolCallID != "call-1" ||
			!reflect.DeepEqual(gotOpts.ToolContext, map[string]interface{}{"apiKey": "secret"}) ||
			!reflect.DeepEqual(gotOpts.RuntimeContext, map[string]interface{}{}) {
			t.Fatalf("input = %v, options = %+v", gotInput, gotOpts)
		}
		if &gotOpts.Messages[0] != &modelMessages[0] || len(gotOpts.Messages) != 2 {
			t.Fatal("messages are not the same slice")
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > SingleToolApprovalFunction (per-tool approval) > passes toolsContext entry through as toolContext after schema validation
	t.Run("per-tool function gets the schema-defaulted tool context", func(t *testing.T) {
		var gotOpts types.SingleToolApprovalOptions
		_, err := resolveToolApproval(ctx, call, tsp7RTATool(func(tl *types.Tool) {
			tl.ContextSchema = schema.NewSimpleJSONSchema(map[string]interface{}{
				"type": "object", "required": []string{"apiKey"},
				"properties": map[string]interface{}{
					"apiKey": map[string]interface{}{"type": "string"},
					"region": map[string]interface{}{"type": "string", "default": "us-east-1"},
				},
			})
		}), msgs, map[string]interface{}{}, map[string]interface{}{"weather": map[string]interface{}{"apiKey": "k"}},
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(_ map[string]interface{}, o types.SingleToolApprovalOptions) types.ToolApprovalResult {
				gotOpts = o
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
			})})
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]interface{}{"apiKey": "k", "region": "us-east-1"}; !reflect.DeepEqual(gotOpts.ToolContext, want) {
			t.Fatalf("toolContext = %#v, want %#v", gotOpts.ToolContext, want)
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > SingleToolApprovalFunction (per-tool approval) > treats undefined returned by a per-tool approval function as not-applicable
	t.Run("per-tool function returning nothing is not-applicable", func(t *testing.T) {
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{},
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
				return types.ToolApprovalResult{}
			})})
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusNotApplicable, "")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > normalizes a user-defined static string approval value before checking tool-defined approval
	t.Run("static string beats tool-defined approval", func(t *testing.T) {
		toolDefined := 0
		tools := tsp7RTATool(func(tl *types.Tool) {
			tl.ToolApproval = types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				toolDefined++
				return true
			})
		})
		got, err := resolveToolApproval(ctx, call, tools, msgs, map[string]interface{}{}, map[string]interface{}{}, map[string]interface{}{"weather": "denied"})
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusDenied, "")
		if toolDefined != 0 {
			t.Fatalf("tool-defined approval ran %d times", toolDefined)
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > passes through a user-defined object approval value including its reason
	t.Run("object approval value keeps its reason", func(t *testing.T) {
		reason := "blocked by policy"
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{},
			map[string]interface{}{"weather": types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}})
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusDenied, "blocked by policy")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > uses a user-defined approval callback before tool-defined approval
	t.Run("user callback runs before tool-defined approval", func(t *testing.T) {
		toolDefined, user := 0, 0
		var gotInput map[string]interface{}
		var gotOpts types.SingleToolApprovalOptions
		tools := tsp7RTATool(func(tl *types.Tool) {
			tl.ContextSchema = tsp7RTAApiKeySchema()
			tl.ToolApproval = types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				toolDefined++
				return true
			})
		})
		got, err := resolveToolApproval(ctx, call, tools, msgs, map[string]interface{}{}, map[string]interface{}{"weather": map[string]interface{}{"apiKey": "secret"}},
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(in map[string]interface{}, o types.SingleToolApprovalOptions) types.ToolApprovalResult {
				user++
				gotInput, gotOpts = in, o
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved}
			})})
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusApproved, "")
		if user != 1 || toolDefined != 0 {
			t.Fatalf("user calls = %d, tool-defined calls = %d", user, toolDefined)
		}
		if !reflect.DeepEqual(gotInput, map[string]interface{}{"city": "Berlin"}) || gotOpts.ToolCallID != "call-1" || !reflect.DeepEqual(gotOpts.Messages, msgs) ||
			!reflect.DeepEqual(gotOpts.ToolContext, map[string]interface{}{"apiKey": "secret"}) || !reflect.DeepEqual(gotOpts.RuntimeContext, map[string]interface{}{}) {
			t.Fatalf("input = %v, options = %+v", gotInput, gotOpts)
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > passes through a reason returned by a user-defined approval callback
	t.Run("user callback reason is kept", func(t *testing.T) {
		reason := "trusted internal tool"
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{},
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusApproved, Reason: &reason}
			})})
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusApproved, "trusted internal tool")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > passes tool input and options to a user-defined approval callback without a context schema
	t.Run("user callback options without a context schema", func(t *testing.T) {
		var gotInput map[string]interface{}
		var gotOpts types.SingleToolApprovalOptions
		_, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{},
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(in map[string]interface{}, o types.SingleToolApprovalOptions) types.ToolApprovalResult {
				gotInput, gotOpts = in, o
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}
			})})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(gotInput, map[string]interface{}{"city": "Berlin"}) || gotOpts.ToolCallID != "call-1" || !reflect.DeepEqual(gotOpts.Messages, msgs) ||
			gotOpts.ToolContext != nil || !reflect.DeepEqual(gotOpts.RuntimeContext, map[string]interface{}{}) {
			t.Fatalf("input = %v, options = %+v", gotInput, gotOpts)
		}
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > normalizes a string status returned by a user-defined approval callback
	t.Run("user callback string status", func(t *testing.T) {
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(nil), msgs, map[string]interface{}{}, map[string]interface{}{},
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
				return types.ToolApprovalResult{Status: "user-approval"}
			})})
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusUserApproval, "")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > maps tool-defined boolean approval to the public approval state
	t.Run("tool-defined boolean approval", func(t *testing.T) {
		got, err := resolveToolApproval(ctx, call, tsp7RTATool(func(tl *types.Tool) { tl.ToolApproval = true }), msgs, map[string]interface{}{}, map[string]interface{}{}, nil)
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusUserApproval, "")
		got, err = resolveToolApproval(ctx, call, tsp7RTATool(func(tl *types.Tool) { tl.ToolApproval = false }), msgs, map[string]interface{}{}, map[string]interface{}{}, nil)
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusNotApplicable, "")
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > passes tool input and validated context to a tool-defined approval callback
	t.Run("tool-defined callback input and validated context", func(t *testing.T) {
		var gotInput map[string]interface{}
		var gotOpts types.ToolNeedsApprovalOptions
		tools := tsp7RTATool(func(tl *types.Tool) {
			tl.ContextSchema = tsp7RTAApiKeySchema()
			tl.ToolApproval = types.ToolNeedsApprovalFunc(func(_ context.Context, in map[string]interface{}, o types.ToolNeedsApprovalOptions) bool {
				gotInput, gotOpts = in, o
				return true
			})
		})
		got, err := resolveToolApproval(ctx, call, tools, msgs, map[string]interface{}{}, map[string]interface{}{"weather": map[string]interface{}{"apiKey": "secret"}}, nil)
		tsp7RTAWant(t, got, err, types.ToolApprovalStatusUserApproval, "")
		if !reflect.DeepEqual(gotInput, map[string]interface{}{"city": "Berlin"}) || gotOpts.ToolCallID != "call-1" || !reflect.DeepEqual(gotOpts.Messages, msgs) ||
			!reflect.DeepEqual(gotOpts.Context, map[string]interface{}{"apiKey": "secret"}) {
			t.Fatalf("input = %v, options = %+v", gotInput, gotOpts)
		}
	})

	invalidContext := map[string]interface{}{"weather": map[string]interface{}{"apiKey": 123}}
	assertToolContextError := func(t *testing.T, err error) {
		t.Helper()
		var ve *providererrors.ValidationError
		if !errors.As(err, &ve) {
			t.Fatalf("err = %v (%T), want a type validation error", err, err)
		}
		if !reflect.DeepEqual(ve.Value, map[string]interface{}{"apiKey": 123}) {
			t.Fatalf("error value = %#v", ve.Value)
		}
		if ve.Context == nil || ve.Context.Field != "tool context" || ve.Context.EntityName != "weather" {
			t.Fatalf("error context = %+v", ve.Context)
		}
	}

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > throws TypeValidationError before invoking a user-defined approval callback
	t.Run("invalid context before user callback", func(t *testing.T) {
		called := false
		_, err := resolveToolApproval(ctx, call, tsp7RTATool(func(tl *types.Tool) {
			tl.ContextSchema = tsp7RTAApiKeySchema()
			tl.ToolApproval = true
		}), msgs, map[string]interface{}{}, invalidContext,
			map[string]interface{}{"weather": types.SingleToolApprovalFunc(func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult {
				called = true
				return types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}
			})})
		if called {
			t.Fatal("user callback ran")
		}
		assertToolContextError(t, err)
	})

	// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > throws TypeValidationError before invoking a tool-defined approval callback
	t.Run("invalid context before tool-defined callback", func(t *testing.T) {
		called := false
		_, err := resolveToolApproval(ctx, call, tsp7RTATool(func(tl *types.Tool) {
			tl.ContextSchema = tsp7RTAApiKeySchema()
			tl.ToolApproval = types.ToolNeedsApprovalFunc(func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool {
				called = true
				return true
			})
		}), msgs, map[string]interface{}{}, invalidContext, nil)
		if called {
			t.Fatal("tool-defined callback ran")
		}
		assertToolContextError(t, err)
	})

	// Tool names that are inherited-property names in JS (constructor, toString,
	// valueOf) are ordinary names in Go; the same three outcomes must hold.
	for _, name := range []string{"constructor", "toString", "valueOf"} {
		named := tsp7RTACall(name)
		namedTools := []types.Tool{{Name: name, Parameters: map[string]interface{}{"type": "object"}}}
		// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > tool names that match inherited object properties > does not execute a tool named "${toolName}" when the fallback is denied
		t.Run(name+" denied fallback", func(t *testing.T) {
			got, err := resolveToolApproval(ctx, named, namedTools, msgs, map[string]interface{}{}, map[string]interface{}{}, map[string]interface{}{name: "denied"})
			tsp7RTAWant(t, got, err, types.ToolApprovalStatusDenied, "")
		})
		// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > tool names that match inherited object properties > pauses a tool named "${toolName}" for approval when the fallback is user-approval
		t.Run(name+" user-approval fallback", func(t *testing.T) {
			got, err := resolveToolApproval(ctx, named, namedTools, msgs, map[string]interface{}{}, map[string]interface{}{}, map[string]interface{}{name: "user-approval"})
			tsp7RTAWant(t, got, err, types.ToolApprovalStatusUserApproval, "")
		})
		// TS: packages/ai/src/generate-text/resolve-tool-approval.test.ts :: resolveToolApproval > tool names that match inherited object properties > treats an unconfigured tool named "${toolName}" as not-applicable rather than reading the inherited property
		t.Run(name+" unconfigured", func(t *testing.T) {
			got, err := resolveToolApproval(ctx, named, namedTools, msgs, map[string]interface{}{}, map[string]interface{}{}, map[string]interface{}{"weather": "denied"})
			tsp7RTAWant(t, got, err, types.ToolApprovalStatusNotApplicable, "")
		})
	}
}
