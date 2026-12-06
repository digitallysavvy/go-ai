package sites

import (
	"context"
	"errors"
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// 1. fx/session.go inspectHostToolError (two calls: decision, then text).
func inspectHostToolError(ctx context.Context, err error) *hostToolFailure {
	prot, f := guard.ErrorIs(ctx, "host tool error", err, ErrWriteProtectionViolation)
	if f != nil {
		return &hostToolFailure{err: errToolErrorUninspectable, text: errToolErrorUninspectable.Error(), protected: true}
	}
	type rd struct {
		rich *ToolResultError
		text string
	}
	r, f := guard.Inspect(ctx, "host tool error text", err, func(e error) rd {
		var rich *ToolResultError
		if errors.As(e, &rich) {
			return rd{rich: rich}
		}
		return rd{text: e.Error()}
	})
	out := &hostToolFailure{err: err, protected: prot, rich: r.rich, text: r.text}
	if f != nil {
		out.text = errToolErrorUninspectable.Error()
	}
	return out
}

// 2. toolbash readWaitError.
func readWaitError(ctx context.Context, err error) (waitFault, readFault, benign bool) {
	type wr struct{ waitFault, benign bool }
	r, f := guard.Inspect(ctx, "sandbox Wait error", err, func(e error) wr {
		var g *guard.Fault
		return wr{errors.As(e, &g), errors.Is(e, context.DeadlineExceeded) || errors.Is(e, context.Canceled)}
	})
	if f != nil {
		return false, f.Kind != guard.Abandoned, false
	}
	return r.waitFault, false, r.benign
}

// 3. libfx turn.go executeHostTool (the tool error read).
func (a *Agent) executeHostTool(ctx context.Context, name string, input []byte) (ToolResult, error) {
	a.mu.Lock()
	tool, ok := a.tools[name]
	a.mu.Unlock()
	tctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var res ToolResult
	if !ok || tool.Execute == nil {
		res = ToolResult{Content: "unknown host tool: " + name, IsError: true}
	} else {
		value, err := tool.Execute(tctx, input)
		switch {
		case tctx.Err() != nil:
		case err != nil:
			res.IsError = true
			type tc struct {
				content string
				rich    bool
			}
			c, f := guard.Inspect(tctx, "fx runtime: host tool error", err, func(e error) tc {
				var typed *ToolResultError
				if errors.As(e, &typed) {
					content, rich, cerr := hostToolContent(typed.Result)
					if cerr != nil {
						return tc{e.Error(), false}
					}
					return tc{content, rich}
				}
				return tc{e.Error(), false}
			})
			if f == nil {
				res.Content, res.Rich = c.content, c.rich
			}
		default:
			content, rich, cerr := hostToolContent(value)
			if cerr != nil {
				res = ToolResult{Content: cerr.Error(), IsError: true}
			} else {
				res.Content, res.Rich = content, rich
			}
		}
	}
	if res.IsError && res.Content == "" {
		res.Content = fmt.Sprintf("Tool %s failed without a message", name)
	}
	res.Cancelled = tctx.Err() != nil
	return res, nil
}

// 4. libfx engine.go handleCoreRequest (tool error text, Inspect not ErrorText).
func (e *Engine) handleCoreRequest(method, name string) {
	switch method {
	case "libfx/journal_flush":
		_ = e.send(nil)
	case "libfx/tool_call":
		ctx, release := e.newEffect()
		res, err := e.executeTool(ctx, name)
		aborted := ctx.Err() != nil
		if err != nil {
			res = ToolResult{IsError: true}
			text, f := guard.Inspect(ctx, "fx runtime: host tool error", err, func(e error) string { return e.Error() })
			if f != nil {
				text = ""
			}
			res.Content = text
			if res.Content == "" {
				res.Content = fmt.Sprintf("Tool %s failed without a message", name)
			}
		}
		release()
		if res.Cancelled || aborted {
			return
		}
		_ = e.send(res)
	}
}

// 5. run_prompt endedByOwnCancel.
func (d *turnDriver) endedByOwnCancel(err error) bool {
	ctxErr := d.ctx.Err()
	if ctxErr == nil {
		return false
	}
	bound := d.ownCancelBound
	if bound == 0 {
		bound = ownCancelReadBound
	}
	ctx, cancel := context.WithTimeout(context.Background(), bound)
	defer cancel()
	own, f := guard.ErrorIs(ctx, "turn error check", err, ctxErr)
	return f == nil && own
}

// 6. jsonstr inspectable.
func inspectable(err error) error {
	_, f := guard.Inspect(context.Background(), "error returned by a marshaler method", err, func(e error) struct{} {
		var unsupported *UnsupportedValueError
		_ = e.Error()
		_ = errors.As(e, &unsupported)
		_ = errors.Is(e, context.Canceled)
		return struct{}{}
	})
	if f == nil {
		return err
	}
	return &MarshalPanicError{Text: boundText("the error a marshaler method returned panicked when inspected: " + f.Text)}
}

// 7. websocket Session.SetErr (as in the table: err = f on a fault).
func (s *Session[T]) SetErr(err error) {
	if err == nil {
		return
	}
	canceled, f := guard.Inspect(context.Background(), "stream error", err, func(e error) bool {
		_ = e.Error()
		return errors.Is(e, context.Canceled)
	})
	if f != nil {
		err = f
	}
	s.mu.Lock()
	if s.err == nil && (!s.closed || !canceled) {
		s.err = err
	}
	s.mu.Unlock()
}

// 8. api_key_func callCredentialFunc (as in the table: CallIsolated for fn, then Inspect).
func callCredentialFunc(ctx context.Context, description string, fn APIKeyFunc) (string, error) {
	var key string
	var err error
	runCtx := ctx
	if ctx.Err() != nil {
		runCtx = context.WithoutCancel(ctx)
	}
	f := guard.CallIsolated(runCtx, "API key function", func() { key, err = fn(ctx) }, nil)
	switch {
	case f == nil:
	case f.Kind == guard.Canceled:
		return "", context.Cause(ctx)
	case f.Kind == guard.Goexit:
		return "", &LoadAPIKeyError{Message: description + " API key function ended its goroutine (runtime.Goexit) without returning a key."}
	default:
		return "", &LoadAPIKeyError{Message: description + " API key function panicked: " + f.Text}
	}
	type kr struct{ lk *LoadAPIKeyError }
	_, f2 := guard.Inspect(runCtx, "API key function error", err, func(e error) kr {
		var lk *LoadAPIKeyError
		_ = e.Error()
		_ = errors.As(e, &lk)
		_ = errors.Is(e, context.Canceled)
		_ = errors.Is(e, context.DeadlineExceeded)
		return kr{lk}
	})
	switch {
	case f2 == nil:
		return key, err
	case f2.Kind == guard.Abandoned:
		return "", context.Cause(ctx)
	case f2.Kind == guard.Goexit:
		return "", &LoadAPIKeyError{Message: description + " API key function ended its goroutine (runtime.Goexit) without returning a key."}
	}
	return "", &LoadAPIKeyError{Message: description + " API key function panicked: " + f2.Text}
}
