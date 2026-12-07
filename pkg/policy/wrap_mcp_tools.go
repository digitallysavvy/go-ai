package policy

import (
	"context"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// WrappedMCPTools is the result returned by WrapMCPTools.
type WrappedMCPTools struct {
	Tools        map[string]types.Tool
	ToolApproval types.ToolApprovalConfig
}

// WrapMCPTools makes approval total over a discovered tool surface, falling
// back to user-approval for uncovered or not-applicable tools by default.
//
// An OPA policy gets the fallback for every one of its evaluations, whether
// it is passed as OPAPolicy(...), NewOPAPolicy(...) or under Shadow (TS
// fac1d6a588). The plain function carries no hook in Go, so the wrapper hands
// the fallback to the function in the options of each call.
func WrapMCPTools(tools map[string]types.Tool, approval types.ToolApprovalConfig, defaults ...types.ToolApprovalStatus) WrappedMCPTools {
	approval = namedApproval(approval)
	if nilApprovalObject(approval) {
		// A typed nil *OPAApproval / *ShadowApproval has no policy to ask: it
		// denies every call (as Shadow does), it does not panic here.
		nilObject := approval
		approval = types.GenericToolApprovalFunc(func(types.ToolApprovalOptions) types.ToolApprovalResult {
			return unsupportedApprovalDenied(nilObject)
		})
	}
	fallback := types.ToolApprovalStatusUserApproval
	if len(defaults) > 0 && defaults[0] != "" {
		fallback = defaults[0]
	}
	// An OPA approval applies the fallback to every policy evaluation itself
	// (TS fac1d6a588): the policy can decide one tool call twice, with and
	// without the earlier calls of the response, and a fallback of denied
	// has to deny the unmatched evaluation even when the other one asks for
	// user approval.
	if fa, ok := approval.(FallbackApproval); ok {
		approval = fa.ApplyApprovalFallback(fallback)
	}
	approval = perToolMapOf(approval)
	switch v := approval.(type) {
	case types.GenericToolApprovalFunc, types.ToolApprovalFunc, *OPAApproval, *ShadowApproval, //nolint:staticcheck // legacy function type still accepted for backward compatibility
		// A static value applies to every tool, read exactly as Shadow reads
		// it: the four statuses are honoured, anything else (an unknown word,
		// a nil pointer) denies. v0.5.3 ignored a top-level static value and
		// gave every tool the fallback.
		string, types.ToolApprovalStatus, types.ToolApprovalResult, *types.ToolApprovalResult, PolicyDecision, *PolicyDecision:
		return WrappedMCPTools{
			Tools: tools,
			ToolApproval: types.GenericToolApprovalFunc(func(args types.ToolApprovalOptions) types.ToolApprovalResult {
				if _, plain := v.(types.GenericToolApprovalFunc); plain {
					args = withApprovalFallback(args, fallback)
				}
				decision := decisionFromApproval(evaluateApprovalConfigGuarded(v, args))
				if decision.Type == types.ToolApprovalStatusNotApplicable {
					return types.ToolApprovalResult{Status: fallback}
				}
				return approvalFromDecision(decision)
			}),
		}
	case map[string]types.ToolApprovalValue:
		filled := make(map[string]types.ToolApprovalValue, len(tools))
		for name := range tools {
			if value, ok := v[name]; ok && !unconfiguredApprovalEntry(value) {
				filled[name] = wrapPerToolApproval(value, fallback)
			} else {
				filled[name] = fallback
			}
		}
		return WrappedMCPTools{Tools: tools, ToolApproval: filled}
	case map[string]interface{}:
		filled := make(map[string]interface{}, len(tools))
		for name := range tools {
			if value, ok := v[name]; ok && !unconfiguredApprovalEntry(value) {
				filled[name] = wrapPerToolApproval(value, fallback)
			} else {
				filled[name] = string(fallback)
			}
		}
		return WrappedMCPTools{Tools: tools, ToolApproval: filled}
	default:
		filled := make(map[string]interface{}, len(tools))
		for name := range tools {
			if v != nil {
				// A configuration of a type pkg/ai does not accept denies
				// every tool (pkg/ai would fail the call); it never takes
				// the fallback, which may be approved.
				filled[name] = unsupportedApprovalDenied(v)
			} else {
				filled[name] = string(fallback)
			}
		}
		return WrappedMCPTools{Tools: tools, ToolApproval: filled}
	}
}

// unconfiguredApprovalEntry is pkg/ai's reading of a per-tool entry that
// configures nothing: nil, or a typed nil *ToolApprovalResult (pkg/ai then
// applies the tool's own setting, which may be none). WrapMCPTools must give
// such an entry the fallback, as it does an absent one (TS: `configured == null`).
func unconfiguredApprovalEntry(value any) bool {
	if value == nil {
		return true
	}
	p, ok := value.(*types.ToolApprovalResult)
	return ok && p == nil
}

func nilApprovalObject(v any) bool {
	switch a := v.(type) {
	case *OPAApproval:
		return a == nil
	case *ShadowApproval:
		return a == nil
	}
	return false
}

// perToolMapOf turns a map keyed by strings of any other value type (for
// example map[string]types.GenericToolApprovalFunc) into the
// map[string]interface{} form; other values are returned unchanged.
func perToolMapOf(v any) any {
	switch v.(type) {
	case nil, map[string]interface{}, map[string]types.ToolApprovalValue:
		return v
	}
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return v
	}
	out := make(map[string]interface{}, rv.Len())
	iter := rv.MapRange()
	for iter.Next() {
		out[iter.Key().String()] = iter.Value().Interface()
	}
	return out
}

// wrapPerToolApproval mirrors the generic-function form for per-tool approval
// functions so a "no opinion" result (not-applicable or empty) is forced
// through the fallback instead of letting the tool run unapproved (TS
// 47bd0a6). Static statuses the user configured are kept as-is.
func wrapPerToolApproval(value types.ToolApprovalValue, fallback types.ToolApprovalStatus) types.ToolApprovalValue {
	// orFallback calls the caller's function; a panic is a denial (fail
	// closed, round 114 ruling), never the fallback.
	orFallback := func(call func() types.ToolApprovalResult) (result types.ToolApprovalResult) {
		if f := guard.CallIsolated(context.Background(), approvalWhat, func() { result = call() }, nil); f != nil {
			result = approvalFaultDenied(f)
		}
		if result.Status == "" || result.Status == types.ToolApprovalStatusNotApplicable {
			return types.ToolApprovalResult{Status: fallback}
		}
		return result
	}
	switch fn := namedApproval(value).(type) {
	case types.SingleToolApprovalFunc:
		return types.SingleToolApprovalFunc(func(args map[string]interface{}, opts types.SingleToolApprovalOptions) types.ToolApprovalResult {
			return orFallback(func() types.ToolApprovalResult { return fn(args, opts) })
		})
	case types.GenericToolApprovalFunc:
		return types.GenericToolApprovalFunc(func(opts types.ToolApprovalOptions) types.ToolApprovalResult {
			return orFallback(func() types.ToolApprovalResult { return fn(opts) })
		})
	case types.ToolApprovalFunc: //nolint:staticcheck // legacy function type still accepted for backward compatibility
		return types.ToolApprovalFunc(func(toolCall types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}) types.ToolApprovalResult { //nolint:staticcheck // wrapping deprecated ToolApprovalFunc for compatibility
			return orFallback(func() types.ToolApprovalResult { return fn(toolCall, tools, messages, runtimeCtx, toolsCtx) })
		})
	default:
		return value
	}
}
