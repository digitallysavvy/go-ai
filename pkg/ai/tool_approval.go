package ai

import (
	"context"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/override"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

type ToolApprovalStatus = types.ToolApprovalStatus
type ToolApprovalResult = types.ToolApprovalResult

// ToolApprovalFunc re-exports the deprecated types.ToolApprovalFunc so
// ai.ToolApprovalFunc remains valid for existing callers of this package's
// own (equally deprecated, for the same reason) exported alias.
type ToolApprovalFunc = types.ToolApprovalFunc //nolint:staticcheck // re-exporting deprecated type alias for compatibility
type ToolApprovalValue = types.ToolApprovalValue
type ToolApprovalConfig = types.ToolApprovalConfig

const (
	ToolApprovalStatusNotApplicable = types.ToolApprovalStatusNotApplicable
	ToolApprovalStatusApproved      = types.ToolApprovalStatusApproved
	ToolApprovalStatusDenied        = types.ToolApprovalStatusDenied
	ToolApprovalStatusUserApproval  = types.ToolApprovalStatusUserApproval
)

func effectiveRuntimeContext(runtimeCtx, experimentalCtx interface{}) interface{} {
	if !override.Unset(runtimeCtx) {
		return runtimeCtx
	}
	return experimentalCtx
}

func normalizeToolApprovalResult(status interface{}) types.ToolApprovalResult {
	switch v := status.(type) {
	case nil:
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
	case types.ToolApprovalResult:
		return normalizeToolApprovalResult(&v)
	case *types.ToolApprovalResult:
		if v == nil {
			return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
		}
		// a copy: the configuration (a static per-tool or top-level entry) is
		// shared by every call and must not be written
		r := *v
		if r.Status == "" {
			r.Status = types.ToolApprovalStatusNotApplicable
		}
		return r
	case types.ToolApprovalStatus:
		return types.ToolApprovalResult{Status: v}
	case string:
		return types.ToolApprovalResult{Status: types.ToolApprovalStatus(v)}
	default:
		// A value the SDK does not understand is a denial, never "no approval
		// needed" (round 116).
		reason := cycleguard.Sprintf("unsupported tool approval value of type %T", status)
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
	}
}

// unconfiguredApprovalEntry reports whether a per-tool approval entry means
// "not configured": nil, or a typed nil *ToolApprovalResult. Such an entry
// leaves the tool's own approval setting in force, like an absent key.
func unconfiguredApprovalEntry(value interface{}) bool {
	if value == nil {
		return true
	}
	if p, ok := value.(*types.ToolApprovalResult); ok && p == nil {
		return true
	}
	return false
}

func normalizeToolApprovalStatus(status types.ToolApprovalStatus) types.ToolApprovalResult {
	if status == "" {
		status = types.ToolApprovalStatusNotApplicable
	}
	return types.ToolApprovalResult{Status: status}
}

// resolveToolApproval decides whether a tool call needs approval. It fails
// closed: a configuration value or status it doesn't recognize is an error,
// which fails the call (as a TS resolveToolApproval throw does) instead of
// running the tool.
//
// parents are the contexts the SDK derived ctx from, from the one the caller
// handed to the public entry point down to ctx's own parent. The caller's
// approval function may wait on any of them (the request's ctx, say) and
// return "approved" the moment one is done; Go closes a parent's Done before it
// cancels its children, so ctx can still be live for a moment. After a
// caller's function answered (approvalAnswer) every one of them is read again
// and, if one is done, the result is that context's cause and the tool does not
// run (the same error a ctx that ends during the wait gives, see
// approvalFaultOutcome). A call with no function to ask (a static status) is
// unchanged: its tool runs with the ctx the caller gave it, as TS does. Limit: an
// ancestor of the caller's own ctx that the SDK never saw is not checked
// (it cannot be).
func resolveToolApproval(
	ctx context.Context,
	call types.ToolCall,
	tools []types.Tool,
	messages []types.Message,
	runtimeCtx interface{},
	toolsCtx map[string]interface{},
	toolApproval interface{},
	parents ...context.Context,
) (types.ToolApprovalResult, error) {
	result, err := resolveToolApprovalValue(ctx, call, tools, messages, runtimeCtx, toolsCtx, toolApproval, parents)
	if err != nil {
		return types.ToolApprovalResult{}, err
	}
	return checkApprovalStatus(call, result)
}

// checkApprovalStatus fails a result whose status is not one of the four.
func checkApprovalStatus(call types.ToolCall, result types.ToolApprovalResult) (types.ToolApprovalResult, error) {
	switch result.Status {
	case types.ToolApprovalStatusNotApplicable, types.ToolApprovalStatusApproved,
		types.ToolApprovalStatusDenied, types.ToolApprovalStatusUserApproval:
		return result, nil
	}
	return types.ToolApprovalResult{}, fmt.Errorf("tool %q: unknown tool approval status %q (want %q, %q, %q or %q)",
		call.ToolName, result.Status, types.ToolApprovalStatusNotApplicable, types.ToolApprovalStatusApproved,
		types.ToolApprovalStatusDenied, types.ToolApprovalStatusUserApproval)
}

// namedApprovalFunc converts an unnamed function literal to the named
// approval function type with the same signature. Without it, a value such
// as ToolApproval: func(ctx context.Context, ...) bool {...} would match no
// case in the type switches below. Other values are returned unchanged.
func namedApprovalFunc(v interface{}) interface{} {
	switch fn := v.(type) {
	case func(context.Context, map[string]interface{}, types.ToolNeedsApprovalOptions) bool:
		return types.ToolNeedsApprovalFunc(fn)
	case func(context.Context, map[string]interface{}) bool:
		return types.NeedsApprovalFunc(fn) //nolint:staticcheck // legacy function type still accepted for backward compatibility
	case func(types.ToolApprovalOptions) types.ToolApprovalResult:
		return types.GenericToolApprovalFunc(fn)
	case func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult:
		return types.SingleToolApprovalFunc(fn)
	case func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult:
		return types.ToolApprovalFunc(fn) //nolint:staticcheck // legacy function type still accepted for backward compatibility
	}
	return v
}

func resolveToolApprovalValue(
	ctx context.Context,
	call types.ToolCall,
	tools []types.Tool,
	messages []types.Message,
	runtimeCtx interface{},
	toolsCtx map[string]interface{},
	toolApproval interface{},
	parents []context.Context,
) (types.ToolApprovalResult, error) {
	// A caller's approval function (ToolApproval, a per-tool entry,
	// NeedsApproval) that panics denies the call: fail closed, the run goes
	// on and the tool does not execute (round 114 ruling). The functions
	// themselves run isolated (below); this guard covers the rest of the
	// resolution that reaches caller values on the current goroutine.
	var resolved types.ToolApprovalResult
	var resolveErr error
	if f := guard.Call(approvalWhat, func() {
		resolved, resolveErr = resolveToolApprovalValueUnguarded(ctx, call, tools, messages, runtimeCtx, toolsCtx, toolApproval, parents)
	}); f != nil {
		return approvalFaultDenied(call.ToolName, f), nil
	}
	return resolved, resolveErr
}

func resolveToolApprovalValueUnguarded(
	ctx context.Context,
	call types.ToolCall,
	tools []types.Tool,
	messages []types.Message,
	runtimeCtx interface{},
	toolsCtx map[string]interface{},
	toolApproval interface{},
	parents []context.Context,
) (types.ToolApprovalResult, error) {
	tool := findToolForCall(call, tools)
	if toolApproval != nil {
		switch v := namedApprovalFunc(toolApproval).(type) {
		case types.GenericToolApprovalFunc:
			var out types.ToolApprovalResult
			if f := guard.CallIsolated(ctx, approvalWhat, func() {
				out = normalizeToolApprovalResult(v(types.ToolApprovalOptions{
					ToolCall:       call,
					Tools:          tools,
					ToolsContext:   toolsCtx,
					RuntimeContext: runtimeCtx,
					Messages:       messages,
				}))
			}, nil); f != nil {
				return approvalFaultOutcome(call.ToolName, f)
			}
			return approvalAnswer(out, parents)
		case types.ToolApprovalFunc: //nolint:staticcheck // legacy function type still accepted for backward compatibility
			var out types.ToolApprovalResult
			if f := guard.CallIsolated(ctx, approvalWhat, func() {
				out = normalizeToolApprovalResult(v(call, tools, messages, runtimeCtx, toolsCtx))
			}, nil); f != nil {
				return approvalFaultOutcome(call.ToolName, f)
			}
			return approvalAnswer(out, parents)
		case map[string]interface{}:
			// A nil entry is "not configured" (TS: `!= null`), so the tool's
			// own approval setting still applies.
			if value, ok := v[call.ToolName]; ok && !unconfiguredApprovalEntry(value) {
				return normalizePerToolApprovalValue(ctx, call, tool, tools, messages, value, runtimeCtx, toolsCtx, parents)
			}
		case map[string]types.ToolApprovalValue:
			if value, ok := v[call.ToolName]; ok && !unconfiguredApprovalEntry(value) {
				return normalizePerToolApprovalValue(ctx, call, tool, tools, messages, value, runtimeCtx, toolsCtx, parents)
			}
		default:
			return types.ToolApprovalResult{}, cycleguard.Errorf("unsupported ToolApproval option of type %T: use a GenericToolApprovalFunc or a map of tool name to approval value", toolApproval)
		}
	}

	if tool == nil {
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}, nil
	}

	setting := tool.ToolApproval
	if setting == nil {
		setting = tool.NeedsApproval
	}
	switch v := namedApprovalFunc(setting).(type) {
	case nil:
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}, nil
	case bool:
		if v {
			return types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}, nil
		}
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}, nil
	case types.ToolNeedsApprovalFunc:
		toolCtx, err := validateToolContextFor(tool, call.ToolName, toolsCtx[tool.Name])
		if err != nil {
			return types.ToolApprovalResult{}, err
		}
		var out types.ToolApprovalResult
		if f := guard.CallIsolated(ctx, approvalWhat, func() {
			if v(ctx, call.Arguments, types.ToolNeedsApprovalOptions{
				ToolCallID: call.ID,
				Messages:   messages,
				Context:    toolCtx,
			}) {
				out = types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}
				return
			}
			out = types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
		}, nil); f != nil {
			return approvalFaultOutcome(call.ToolName, f)
		}
		return approvalAnswer(out, parents)
	case types.NeedsApprovalFunc: //nolint:staticcheck // legacy function type still accepted for backward compatibility
		if _, err := validateToolContextFor(tool, call.ToolName, toolsCtx[tool.Name]); err != nil {
			return types.ToolApprovalResult{}, err
		}
		var out types.ToolApprovalResult
		if f := guard.CallIsolated(ctx, approvalWhat, func() {
			if v(ctx, call.Arguments) {
				out = types.ToolApprovalResult{Status: types.ToolApprovalStatusUserApproval}
				return
			}
			out = types.ToolApprovalResult{Status: types.ToolApprovalStatusNotApplicable}
		}, nil); f != nil {
			return approvalFaultOutcome(call.ToolName, f)
		}
		return approvalAnswer(out, parents)
	case types.ToolApprovalStatus:
		return normalizeToolApprovalStatus(v), nil
	case string:
		return normalizeToolApprovalStatus(types.ToolApprovalStatus(v)), nil
	}

	return types.ToolApprovalResult{}, cycleguard.Errorf("tool %q: unsupported ToolApproval value of type %T: use a bool, a ToolApprovalStatus or a ToolNeedsApprovalFunc", call.ToolName, setting)
}

// approvalWhat names a caller's approval function in a guard fault.
const approvalWhat = "approval function"

// approvalFaultOutcome is the outcome of an approval function that did not
// answer (the fault of guard.CallIsolated at every approval site). A panic is
// a denial (fail closed, round 114 ruling) and so is runtime.Goexit, which
// would otherwise end the goroutine the approval runs on (the caller's, or one
// the SDK started: StreamText failed the whole stream) with the tool call
// undecided; both take the same route. A ctx that is done before the function
// returns (the fault is Canceled) ends the wait with the ctx cause: the tool
// does not run, whatever the function answers later.
func approvalFaultOutcome(toolName string, f *guard.Fault) (types.ToolApprovalResult, error) {
	if f.Kind == guard.Canceled {
		return types.ToolApprovalResult{}, f.Err
	}
	return approvalFaultDenied(toolName, f), nil
}

// approvalAnswer is the answer of a caller's approval function that arrived
// with ctx live: unless a ctx of parents (see resolveToolApproval) is done, in
// which case it is that ctx's cause and the tool does not run.
func approvalAnswer(out types.ToolApprovalResult, parents []context.Context) (types.ToolApprovalResult, error) {
	for _, p := range parents {
		if p != nil && p.Err() != nil {
			return types.ToolApprovalResult{}, context.Cause(p)
		}
	}
	return out, nil
}

// approvalFaultDenied is the denial for an approval function that faulted.
func approvalFaultDenied(toolName string, f *guard.Fault) types.ToolApprovalResult {
	if f.Kind == guard.Goexit {
		reason := fmt.Sprintf("tool %q: approval function ended its goroutine without returning", toolName)
		return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
	}
	reason := fmt.Sprintf("tool %q: approval function panicked: %s", toolName, f.Text)
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
}

func findToolForCall(call types.ToolCall, tools []types.Tool) *types.Tool {
	for i := range tools {
		if tools[i].Name == call.ToolName {
			return &tools[i]
		}
	}
	return nil
}

func normalizePerToolApprovalValue(
	ctx context.Context,
	call types.ToolCall,
	tool *types.Tool,
	tools []types.Tool,
	messages []types.Message,
	value interface{},
	runtimeCtx interface{},
	toolsCtx map[string]interface{},
	parents []context.Context,
) (types.ToolApprovalResult, error) {
	switch fn := namedApprovalFunc(value).(type) {
	case types.SingleToolApprovalFunc:
		toolCtx, err := validateToolContextFor(tool, call.ToolName, toolsCtx[call.ToolName])
		if err != nil {
			return types.ToolApprovalResult{}, err
		}
		var out types.ToolApprovalResult
		if f := guard.CallIsolated(ctx, approvalWhat, func() {
			out = normalizeToolApprovalResult(fn(call.Arguments, types.SingleToolApprovalOptions{
				ToolContext:    toolCtx,
				RuntimeContext: runtimeCtx,
				ToolCallID:     call.ID,
				Messages:       messages,
			}))
		}, nil); f != nil {
			return approvalFaultOutcome(call.ToolName, f)
		}
		return approvalAnswer(out, parents)
	case types.GenericToolApprovalFunc:
		var out types.ToolApprovalResult
		if f := guard.CallIsolated(ctx, approvalWhat, func() {
			out = normalizeToolApprovalResult(fn(types.ToolApprovalOptions{
				ToolCall:       call,
				Tools:          tools,
				ToolsContext:   toolsCtx,
				RuntimeContext: runtimeCtx,
				Messages:       messages,
			}))
		}, nil); f != nil {
			return approvalFaultOutcome(call.ToolName, f)
		}
		return approvalAnswer(out, parents)
	case types.ToolApprovalFunc: //nolint:staticcheck // legacy function type still accepted for backward compatibility
		var out types.ToolApprovalResult
		if f := guard.CallIsolated(ctx, approvalWhat, func() {
			out = normalizeToolApprovalResult(fn(call, tools, messages, runtimeCtx, toolsCtx))
		}, nil); f != nil {
			return approvalFaultOutcome(call.ToolName, f)
		}
		return approvalAnswer(out, parents)
	case types.ToolApprovalStatus:
		return normalizeToolApprovalResult(fn), nil
	case string:
		return normalizeToolApprovalResult(types.ToolApprovalStatus(fn)), nil
	case nil, types.ToolApprovalResult, *types.ToolApprovalResult:
		return normalizeToolApprovalResult(value), nil
	default:
		return types.ToolApprovalResult{}, cycleguard.Errorf("tool %q: unsupported tool approval value of type %T", call.ToolName, value)
	}
}

// validateToolContext is TS resolveToolContext for one tool: the tool's entry in
// the tools context with its context schema's defaults applied, validated
// against that schema. A tool without a context schema gets the value back
// unchanged. A schema failure is a ValidationError carrying the field
// "tool context" and the tool name.
func validateToolContext(tool *types.Tool, toolName string, ctxValue interface{}) (interface{}, error) {
	if tool == nil || schema.IsNone(tool.ContextSchema) {
		return ctxValue, nil
	}
	normalized, err := schema.ApplyDefaultsErr(ctxValue, tool.ContextSchema)
	if err == nil {
		err = tool.ContextSchema.Validator().Validate(normalized)
	}
	if err != nil {
		return nil, providererrors.NewValidationErrorWithContext(
			normalized,
			fmt.Sprintf("invalid tool context for %s: %v", toolName, err),
			err,
			&providererrors.ValidationContext{Field: "tool context", EntityName: toolName},
		)
	}
	return normalized, nil
}

func validateToolContextFor(tool *types.Tool, toolName string, ctxValue interface{}) (interface{}, error) {
	return validateToolContext(tool, toolName, ctxValue)
}

func mergeProviderMetadataMaps(primary, fallback map[string]interface{}) map[string]interface{} {
	if len(primary) == 0 && len(fallback) == 0 {
		return nil
	}
	merged := make(map[string]interface{}, len(primary)+len(fallback))
	for k, v := range fallback {
		merged[k] = v
	}
	for k, v := range primary {
		merged[k] = v
	}
	return merged
}
