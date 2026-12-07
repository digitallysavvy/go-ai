package policy

import (
	"context"
	"reflect"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsdate"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// ShadowOptions configures Shadow.
type ShadowOptions struct {
	Enforce bool
	// OnDecision receives every decision, in decision order, on a goroutine
	// of its own (one per Shadow), off the tool call's path. OnDecision must
	// not block: a slow callback delays the later events of that Shadow (the
	// decisions themselves are not delayed). The event's ToolCall.Input is a
	// copy of the tool arguments.
	OnDecision func(PolicyDecisionEvent)
}

// Shadow wraps approval in audit mode. By default the wrapped policy is
// evaluated and reported, but the effective decision is approved.
func Shadow(approval types.ToolApprovalConfig, opts ...ShadowOptions) types.GenericToolApprovalFunc {
	return NewShadow(approval, opts...).Func()
}

// ShadowApproval is Shadow with the WrapMCPTools fallback hook (TS fac1d6a588:
// shadow passes the hook of the policy it wraps on). Shadow itself returns
// the plain function.
type ShadowApproval struct {
	approval types.ToolApprovalConfig
	opts     []ShadowOptions
}

// NewShadow is Shadow returning the approval object.
func NewShadow(approval types.ToolApprovalConfig, opts ...ShadowOptions) *ShadowApproval {
	return &ShadowApproval{approval: approval, opts: opts}
}

// ApplyApprovalFallback implements FallbackApproval when the wrapped approval
// does; it returns nil otherwise (see CanApplyApprovalFallback).
func (s *ShadowApproval) ApplyApprovalFallback(fallback types.ToolApprovalStatus) types.GenericToolApprovalFunc {
	inner, ok := s.approval.(FallbackApproval)
	if !ok || nilApprovalObject(s.approval) {
		return s.Func()
	}
	return NewShadow(inner.ApplyApprovalFallback(fallback), s.opts...).Func()
}

// Func returns the shadow as a GenericToolApprovalFunc.
func (s *ShadowApproval) Func() types.GenericToolApprovalFunc {
	return shadowFunc(s.approval, s.opts...)
}

func shadowFunc(approval types.ToolApprovalConfig, opts ...ShadowOptions) types.GenericToolApprovalFunc {
	cfg := ShadowOptions{}
	if len(opts) > 0 {
		cfg = opts[0]
	}
	events := &shadowEventQueue{}
	return func(args types.ToolApprovalOptions) types.ToolApprovalResult {
		raw := evaluateApprovalConfigGuarded(approval, args)
		decision := decisionFromApproval(raw)
		effective := PolicyDecision{Type: types.ToolApprovalStatusApproved}
		if cfg.Enforce {
			effective = decision
		}
		if cfg.OnDecision != nil {
			event := PolicyDecisionEvent{
				ToolCall: PolicyToolCall{
					ToolName:   args.ToolCall.ToolName,
					ToolCallID: args.ToolCall.ID,
					Input:      shadowEventInput(args.ToolCall.Arguments),
				},
				Decision:  decision,
				Enforced:  cfg.Enforce,
				Effective: effective,
				Timestamp: isoTimestampMillis(time.Now()),
			}
			events.push(func() { cfg.OnDecision(event) })
		}
		return approvalFromDecision(effective)
	}
}

// evaluateApprovalConfigGuarded is evaluateApprovalConfig (and through it
// evaluateApprovalValue) with a Goexit-safe, panic-safe boundary: the one entry
// the policy package's wrappers call.
//
// The approval runs isolated: a panic is a denial through approvalFaultDenied,
// and so is runtime.Goexit, which would otherwise end the goroutine the
// approval runs on (often one the SDK started) with the tool call undecided.
func evaluateApprovalConfigGuarded(approval types.ToolApprovalConfig, args types.ToolApprovalOptions) (result any) {
	if f := guard.CallIsolated(context.Background(), approvalWhat, func() { result = evaluateApprovalConfig(approval, args) }, nil); f != nil {
		return approvalFaultDenied(f)
	}
	return result
}

func evaluateApprovalConfig(approval types.ToolApprovalConfig, args types.ToolApprovalOptions) (result any) {
	switch v := namedApproval(approval).(type) {
	case nil:
		return nil
	case *OPAApproval:
		return v.Func()(args)
	case *ShadowApproval:
		return v.Func()(args)
	case types.GenericToolApprovalFunc:
		return v(args)
	case types.ToolApprovalFunc: //nolint:staticcheck // legacy function type still accepted for backward compatibility
		return v(args.ToolCall, args.Tools, args.Messages, args.RuntimeContext, args.ToolsContext)
	case map[string]types.ToolApprovalValue:
		return evaluateApprovalValue(v[args.ToolCall.ToolName], args)
	case map[string]interface{}:
		return evaluateApprovalValue(v[args.ToolCall.ToolName], args)
	case string, types.ToolApprovalStatus, types.ToolApprovalResult, PolicyDecision:
		// A recognised static status applies to every call (v0.5.3 did so):
		// decisionFromApproval reads it, and denies a word it does not know.
		return v
	case *types.ToolApprovalResult:
		if v == nil {
			return unsupportedApprovalDenied(v)
		}
		return v
	case *PolicyDecision:
		if v == nil {
			return unsupportedApprovalDenied(v)
		}
		return v
	case map[string]string:
		// v0.5.3 read every map[string]string with a "type" member as the
		// decision for every call ({"type": status[, "reason": text]}, other
		// members ignored). Keep that: a deny must not become "no rule". A map
		// that holds exactly those members is that decision. A map that holds
		// more is also a per-tool map (a tool listed in it has its own entry):
		// the two readings cannot loosen each other, the stricter one applies.
		if _, ok := v["type"]; ok {
			obj := map[string]string{"type": v["type"]}
			if reason, ok := v["reason"]; ok {
				obj["reason"] = reason
			}
			if len(obj) == len(v) {
				return v
			}
			decision := decisionFromApproval(obj)
			name := args.ToolCall.ToolName
			if own, listed := v[name]; listed && name != "type" && name != "reason" {
				if d := decisionFromApproval(evaluateApprovalValue(own, args)); decisionRank(d.Type) > decisionRank(decision.Type) {
					decision = d
				}
			}
			return decision
		}
		if value, ok := stringKeyedLookup(v, args.ToolCall.ToolName); ok {
			return evaluateApprovalValue(value, args)
		}
		return unsupportedApprovalDenied(v)
	default:
		// Any other map keyed by strings is a per-tool map too (TS: every
		// object is one); a value of another type is no approval
		// configuration pkg/ai accepts (it fails the call there), so it
		// denies here instead of becoming not-applicable.
		if value, ok := stringKeyedLookup(v, args.ToolCall.ToolName); ok {
			return evaluateApprovalValue(value, args)
		}
		return unsupportedApprovalDenied(v)
	}
}

func evaluateApprovalValue(value any, args types.ToolApprovalOptions) (result any) {
	switch v := namedApproval(value).(type) {
	case nil:
		return nil
	case types.GenericToolApprovalFunc:
		return v(args)
	case types.ToolApprovalFunc: //nolint:staticcheck // legacy function type still accepted for backward compatibility
		return v(args.ToolCall, args.Tools, args.Messages, args.RuntimeContext, args.ToolsContext)
	case types.SingleToolApprovalFunc:
		return v(args.ToolCall.Arguments, types.SingleToolApprovalOptions{
			RuntimeContext: args.RuntimeContext,
			ToolCallID:     args.ToolCall.ID,
			Messages:       args.Messages,
		})
	case string, types.ToolApprovalStatus, types.ToolApprovalResult, *types.ToolApprovalResult, PolicyDecision, *PolicyDecision, map[string]any, map[string]string:
		// A per-tool decision object ({"type": ..., "reason": ...}) is TS
		// parity: decisionFromApproval reads it.
		return v
	default:
		// pkg/ai fails the call on a per-tool value of another type; under
		// Shadow it denies (never not-applicable, which would let an
		// enforced policy run the tool).
		return unsupportedApprovalDenied(v)
	}
}

// isoTimestampMillis is Date#toISOString (jsdate.ISOString: expanded years
// outside 0..9999); the wall clock is always inside the ECMAScript range.
func isoTimestampMillis(t time.Time) string {
	s, _ := jsdate.ISOString(t)
	return s
}

// shadowEventQueue delivers OnDecision calls off the caller's goroutine, one at
// a time and in the order the decisions were made. TS calls onDecision in the
// order of the decisions without awaiting it; a goroutine per event would
// reorder them.
type shadowEventQueue struct {
	mu      sync.Mutex
	pending []func()
	running bool
}

func (q *shadowEventQueue) push(deliver func()) {
	q.mu.Lock()
	q.pending = append(q.pending, deliver)
	if q.running {
		q.mu.Unlock()
		return
	}
	q.running = true
	q.mu.Unlock()
	q.start()
}

// start runs the delivery loop on a guard.Go goroutine. A throwing logger is
// contained per event (guard.Call); runtime.Goexit in OnDecision ends the
// goroutine past it: the queue would stay "running" with nobody delivering,
// and every later event would be lost, so done hands the queue to a new
// goroutine (or marks it idle) when the loop did not leave normally. The event
// being delivered when it ended is not delivered again.
func (q *shadowEventQueue) start() {
	guard.Go("OnDecision", q.run, q.runDone)
}

func (q *shadowEventQueue) runDone(f *guard.Fault) {
	if f == nil {
		return // the loop marked the queue idle itself
	}
	q.mu.Lock()
	if len(q.pending) == 0 {
		q.running = false
		q.mu.Unlock()
		return
	}
	q.mu.Unlock()
	q.start()
}

func (q *shadowEventQueue) run() {
	for {
		q.mu.Lock()
		if len(q.pending) == 0 {
			q.running = false
			q.mu.Unlock()
			return
		}
		deliver := q.pending[0]
		q.pending[0] = nil
		q.pending = q.pending[1:]
		q.mu.Unlock()
		// A throwing logger must not affect enforcement or later events.
		_ = guard.Call("OnDecision", deliver)
	}
}

// shadowEventInput is the tool input as the event reports it. OnDecision runs
// on another goroutine while the tool call goes on to its tool, so the event
// gets a copy: a logger that reads the input must not race with a tool that
// writes its arguments (a concurrent map read and write is a fatal error), and
// a logger that writes it must not change what the tool runs with. TS hands
// both the same object on one thread.
func shadowEventInput(in map[string]interface{}) any {
	return cloneToolInput(in)
}

// approvalWhat names a caller's approval function in a guard fault.
const approvalWhat = "approval function"

// approvalFaultDenied is the denial for an approval function that faulted (the
// fault of guard.CallIsolated at every approval site of this package).
func approvalFaultDenied(f *guard.Fault) types.ToolApprovalResult {
	reason := "approval function panicked: " + f.Text
	if f.Kind == guard.Goexit {
		reason = "approval function ended its goroutine without returning"
	}
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
}

// namedApproval converts an unnamed approval function literal to the named
// type with the same signature, as pkg/ai does before it calls one. Without it
// a literal passed to Shadow or WrapMCPTools matches no case: it is never
// called and an enforced deny becomes not-applicable (the tool runs).
func namedApproval(v any) any {
	switch fn := v.(type) {
	case func(types.ToolApprovalOptions) types.ToolApprovalResult:
		return types.GenericToolApprovalFunc(fn)
	case func(map[string]interface{}, types.SingleToolApprovalOptions) types.ToolApprovalResult:
		return types.SingleToolApprovalFunc(fn)
	case func(types.ToolCall, []types.Tool, []types.Message, interface{}, map[string]interface{}) types.ToolApprovalResult:
		return types.ToolApprovalFunc(fn) //nolint:staticcheck // legacy function type still accepted for backward compatibility
	}
	return v
}

// stringKeyedLookup reads entry name of a map whose key kind is string (for
// example map[string]types.GenericToolApprovalFunc or a map of unnamed
// function literals). ok is false for a value that is not such a map. A
// missing entry is (nil, true): not configured.
func stringKeyedLookup(v any, name string) (any, bool) {
	rv := reflect.ValueOf(v)
	if rv.Kind() != reflect.Map || rv.Type().Key().Kind() != reflect.String {
		return nil, false
	}
	if rv.IsNil() {
		return nil, true
	}
	e := rv.MapIndex(reflect.ValueOf(name).Convert(rv.Type().Key()))
	if !e.IsValid() {
		return nil, true
	}
	return e.Interface(), true
}

// unsupportedApprovalDenied is the decision for an approval value of a type
// no case accepts: denied, naming the type (fail closed).
func unsupportedApprovalDenied(v any) types.ToolApprovalResult {
	reason := cycleguard.Sprintf("unsupported tool approval value of type %T", v)
	return types.ToolApprovalResult{Status: types.ToolApprovalStatusDenied, Reason: &reason}
}

// decisionRank orders decisions by how much they restrict: denied, then
// user-approval, then the ones that let the call run.
func decisionRank(t types.ToolApprovalStatus) int {
	switch t {
	case types.ToolApprovalStatusDenied:
		return 2
	case types.ToolApprovalStatusUserApproval:
		return 1
	}
	return 0
}
