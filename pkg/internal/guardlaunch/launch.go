// Package guardlaunch dispatches prepared write-protection commands to sandbox
// adapters that can guarantee a clean environment at the first shell.
package guardlaunch

import (
	"context"
	"errors"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ErrUnsupported indicates that the session cannot establish a trusted guard
// process. Adapters returning this error must do so before starting a process.
var ErrUnsupported = errors.New("sandbox does not support a clean guard command launch")

// Implementations must start the first shell with an explicit environment
// containing only a trusted PATH and LC_ALL=C. They must honor the context,
// complete process cleanup before returning, and preserve any permission gates.
type runner interface {
	RunGuardCommand(context.Context, string) (providerutils.SandboxRunResult, error)
}

// Present reports whether session holds a live value without calling its methods.
func Present(session providerutils.SandboxSession) bool {
	return presentValue(session)
}

func presentValue(value any) bool {
	switch v := reflect.ValueOf(value); v.Kind() {
	case reflect.Invalid:
		return false
	case reflect.Chan, reflect.Func, reflect.Map, reflect.Pointer, reflect.Slice:
		return !v.IsNil()
	}
	return true
}

// Run passes prepared command text unchanged to the session's clean-launch
// capability. A completed result retains its exit status and output.
func Run(ctx context.Context, session providerutils.SandboxSession, command string) (providerutils.SandboxRunResult, error) {
	var result providerutils.SandboxRunResult
	if ctx == nil {
		return result, ErrUnsupported
	}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if !Present(session) {
		return result, ErrUnsupported
	}
	adapter, ok := session.(runner)
	if !ok {
		return result, ErrUnsupported
	}

	// Wait for the adapter to finish even if ctx ends, so the caller never
	// proceeds while a context-aware adapter is still stopping its child.
	var err error
	if fault := guard.CallIsolated(context.Background(), "run sandbox guard command", func() {
		if err = ctx.Err(); err == nil {
			result, err = adapter.RunGuardCommand(ctx, command)
		}
	}, nil); fault != nil {
		return result, fault
	}
	if err == nil {
		err = ctx.Err()
	}
	return result, err
}
