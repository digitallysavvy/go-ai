// Package sites holds the 8 planned guard.Inspect replacement sites, written as
// the author's table says (direct translation), with local stand-ins for the
// types of other packages.
package sites

import (
	"context"
	"errors"
	"sync"
	"time"
)

type ToolResultError struct{ Result any }

func (e *ToolResultError) Error() string { return "tool result" }

var ErrWriteProtectionViolation = errors.New("write protection")
var errToolErrorUninspectable = errors.New("the host tool's error could not be inspected")

type hostToolFailure struct {
	err       error
	text      string
	rich      *ToolResultError
	protected bool
}

type ToolResult struct {
	Content   string
	Rich      bool
	IsError   bool
	Cancelled bool
}

func hostToolContent(v any) (string, bool, error) { return "", false, nil }

type Tool struct {
	Execute func(ctx context.Context, in []byte) (any, error)
}

type Agent struct {
	mu    sync.Mutex
	tools map[string]Tool
}

type Engine struct{}

func (e *Engine) newEffect() (context.Context, func()) {
	return context.WithCancel(context.Background())
}
func (e *Engine) executeTool(ctx context.Context, name string) (ToolResult, error) {
	return ToolResult{}, nil
}
func (e *Engine) send(any) error { return nil }

type turnDriver struct {
	ctx            context.Context
	ownCancelBound time.Duration
}

const ownCancelReadBound = 5 * time.Second

type MarshalPanicError struct{ Text string }

func (e *MarshalPanicError) Error() string { return e.Text }
func boundText(t string) string            { return t }

type UnsupportedValueError struct{}

func (*UnsupportedValueError) Error() string { return "unsupported" }

type Session[T any] struct {
	mu     sync.Mutex
	err    error
	closed bool
}

type APIKeyFunc func(ctx context.Context) (string, error)

type LoadAPIKeyError struct{ Message string }

func (e *LoadAPIKeyError) Error() string { return e.Message }
