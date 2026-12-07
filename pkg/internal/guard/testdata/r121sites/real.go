package sites

import (
	"context"
	"errors"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// The two rewrites the round-3 verifier made against the real code (fx
// inspectHostToolError at d995826ed, providerutils callCredentialFunc at
// oct27-prov-c1), with local stand-ins for the types of other packages.

func inspectHostToolErrorReal(ctx context.Context, err error) *hostToolFailure {
	protected, f := guard.ErrorIs(ctx, "host tool error", err, ErrWriteProtectionViolation)
	if f != nil {
		return &hostToolFailure{err: errToolErrorUninspectable, text: errToolErrorUninspectable.Error(), protected: true}
	}
	type toolErrRead struct {
		rich *ToolResultError
		text string
	}
	r, f := guard.Inspect(ctx, "host tool error", err, func(e error) toolErrRead {
		var rich *ToolResultError
		if errors.As(e, &rich) {
			return toolErrRead{rich: rich}
		}
		return toolErrRead{text: e.Error()}
	})
	out := &hostToolFailure{err: err, protected: protected, rich: r.rich, text: r.text}
	if f != nil {
		out.text = errToolErrorUninspectable.Error()
	}
	return out
}

func callCredentialFuncReal(ctx context.Context, description string, fn APIKeyFunc) (string, error) {
	var key string
	var err error
	runCtx := ctx
	if ctx.Err() != nil {
		runCtx = context.WithoutCancel(ctx)
	}
	f := guard.CallIsolated(runCtx, "API key function", func() { key, err = fn(ctx) }, nil)
	if f == nil {
		_, f = guard.Inspect(runCtx, "API key function error", err, func(e error) struct{} {
			var lk *LoadAPIKeyError
			_ = e.Error()
			_ = errors.As(e, &lk)
			_ = errors.Is(e, context.Canceled)
			_ = errors.Is(e, context.DeadlineExceeded)
			return struct{}{}
		})
	}
	switch {
	case f == nil:
		return key, err
	case f.Kind == guard.Canceled || f.Kind == guard.Abandoned:
		return "", context.Cause(ctx)
	case f.Kind == guard.Goexit:
		return "", &LoadAPIKeyError{Message: description + " API key function ended its goroutine (runtime.Goexit) without returning a key."}
	}
	return "", &LoadAPIKeyError{Message: description + " API key function panicked: " + f.Text}
}
