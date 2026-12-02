package policy

import (
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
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
	if !ok {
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
		raw := evaluateApprovalConfig(approval, args)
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

func evaluateApprovalConfig(approval types.ToolApprovalConfig, args types.ToolApprovalOptions) (result any) {
	defer recoverApprovalPanic(&result)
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
	default:
		return v
	}
}

func evaluateApprovalValue(value any, args types.ToolApprovalOptions) (result any) {
	defer recoverApprovalPanic(&result)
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
	default:
		return v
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
	go q.run()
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
		func() {
			// A throwing logger must not affect enforcement or later events.
			defer func() { _ = recover() }()
			deliver()
		}()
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

// recoverApprovalPanic turns a panic of a caller's approval function into a
// denial (fail closed; round 114 ruling). The reason names the panic value,
// formatted with cycleguard because it may contain itself. Deferred directly
// by every function that calls a caller-supplied approval function.
func recoverApprovalPanic(result *any) {
	if r := recover(); r != nil {
		*result = approvalPanicDenied(r)
	}
}

func approvalPanicDenied(r any) types.ToolApprovalResult {
	reason := cycleguard.Sprintf("approval function panicked: %v", r)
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
