package telemetry

import (
	"context"
	"fmt"
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/sdkversion"
	"github.com/digitallysavvy/go-ai/pkg/internal/urlnorm"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// LanguageModelCallExecutor is implemented by an integration that runs the
// provider call in its own context (TS Telemetry.executeLanguageModelCall),
// so auto-instrumented provider requests become children of its model-call
// span. It is optional: integrations that do not implement it are skipped,
// and existing integrations keep compiling.
//
// e is the model-call start event, filtered and redacted like every event an
// integration receives (AIVersion set). execute performs the provider call
// (one attempt; a retried call runs the chain again) and should be called
// once. Its result is a telemetry view: provider credentials in the request
// body and in the error are redacted, while the application keeps the
// originals. The implementation returns execute's result or a replacement of
// the same Go type (for example a stream that wraps the one it got:
// *types.GenerateResult for GenerateText, provider.TextStream for
// StreamText); returning the view unchanged gives the application the
// original. Integrations are wrapped in registration order, so the last one
// is outermost (as ExecuteTool).
type LanguageModelCallExecutor interface {
	ExecuteLanguageModelCall(
		ctx context.Context,
		e LanguageModelCallStartEvent,
		execute func(ctx context.Context) (interface{}, error),
	) (interface{}, error)
}

// ModelCallView gives integrations a redacted view of a model-call result
// whose type this package cannot walk itself (a stream). Redact returns the
// view and whether it differs from result; Restore maps the value an
// integration returned back to the value the application gets (the original
// when the integration returned the view unchanged). Nil functions mean no
// redaction and the returned value as is.
type ModelCallView[T any] struct {
	Redact  func(result T) (view T, changed bool)
	Restore func(original, view, returned T) T
}

// GenerateResultView redacts a DoGenerate result for executors (TS
// redactTelemetryCredentials over the result, after sanitizeRequestMetadata):
// the raw request and response bodies by the body rules, the response
// headers by the header rules, and the request URL reduced to its origin. It
// gives the application the original when an executor returns the view.
var GenerateResultView = ModelCallView[*types.GenerateResult]{
	Redact: func(r *types.GenerateResult) (*types.GenerateResult, bool) {
		if r == nil {
			return r, false
		}
		cp, changed := *r, false
		if b, ok := redactBody(r.RawRequest); ok {
			cp.RawRequest, changed = b, true
		}
		if b, ok := redactBody(r.RawResponse); ok {
			cp.RawResponse, changed = b, true
		}
		if h, ok := redactHeaderMap(reflect.ValueOf(r.ResponseHeaders)); ok {
			if m, isMap := h.Interface().(map[string]string); isMap {
				cp.ResponseHeaders, changed = m, true
			}
		}
		if origin := urlnorm.RequestOrigin(r.RequestURL); origin != r.RequestURL {
			cp.RequestURL, changed = origin, true
		}
		if !changed {
			return r, false
		}
		return &cp, true
	},
	Restore: func(original, view, returned *types.GenerateResult) *types.GenerateResult {
		if returned == view {
			return original
		}
		return returned
	},
}

// RedactModelCallMetadata returns the request body, request URL and response
// headers of a model call as telemetry shows them: the body by the body
// rules, the URL reduced to its origin, the headers by the header rules. The
// arguments are not modified. Used for the stream view of
// ExecuteLanguageModelCall.
func RedactModelCallMetadata(body interface{}, url string, headers map[string]string) (interface{}, string, map[string]string) {
	if b, ok := redactBody(body); ok {
		body = b
	}
	if h, ok := redactHeaderMap(reflect.ValueOf(headers)); ok {
		// Fail closed: a redacted map of another type is not shown at all.
		m, _ := h.Interface().(map[string]string)
		headers = m
	}
	return body, urlnorm.RequestOrigin(url), headers
}

// ExecuteLanguageModelCall runs execute inside every registered
// LanguageModelCallExecutor (TS createTelemetryDispatcher
// executeLanguageModelCall): with telemetry disabled or no executor it calls
// execute directly. Each executor sees a redacted view of the result and the
// error (view for the result, the event error rules for the error); a view
// that cannot be built is not shown (the executor gets the zero value, fail
// closed). When an executor returns the view (or the redacted error) it got,
// the caller receives the original. An executor that returns a value of
// another type is an error.
func ExecuteLanguageModelCall[T any](
	ctx context.Context,
	e LanguageModelCallStartEvent,
	execute func(ctx context.Context) (T, error),
	view ModelCallView[T],
) (T, error) {
	if telemetryDisabled(e.Settings) {
		return execute(ctx)
	}
	var executors []LanguageModelCallExecutor
	for _, integration := range snapshotFor(e.Settings) {
		if x, ok := integration.(LanguageModelCallExecutor); ok {
			executors = append(executors, x)
		}
	}
	if len(executors) == 0 {
		return execute(ctx)
	}
	e.AIVersion = sdkversion.Version
	e = FilterEvent(e, e.Settings)
	next := execute
	for _, executor := range executors {
		next = wrapLanguageModelCall(executor, e, next, view)
	}
	return next(ctx)
}

func wrapLanguageModelCall[T any](
	executor LanguageModelCallExecutor,
	e LanguageModelCallStartEvent,
	inner func(context.Context) (T, error),
	view ModelCallView[T],
) func(context.Context) (T, error) {
	return func(ctx context.Context) (T, error) {
		var (
			ran                bool
			original, shown    T
			originalErr, shErr error
		)
		got, err := executor.ExecuteLanguageModelCall(ctx, e, func(ctx context.Context) (interface{}, error) {
			res, ierr := inner(ctx)
			ran, original, originalErr = true, res, ierr
			shown = redactModelCallResult(res, view)
			shErr = redactModelCallError(ierr)
			return shown, shErr
		})
		var zero T
		res := zero
		if got != nil {
			typed, ok := got.(T)
			if !ok {
				return zero, fmt.Errorf("telemetry integration %T: ExecuteLanguageModelCall returned %T, want %T", executor, got, zero)
			}
			res = typed
		}
		if ran && view.Restore != nil {
			res = view.Restore(original, shown, res)
		}
		if err != nil && ran && sameError(err, shErr) {
			err = originalErr
		}
		return res, err
	}
}

// redactModelCallResult is the view of res an executor gets; the zero value
// when the view cannot be built (fail closed).
func redactModelCallResult[T any](res T, view ModelCallView[T]) T {
	if view.Redact == nil {
		return res
	}
	shown := res
	fault := guard.CallIsolated(context.Background(), "telemetry redaction", func() {
		if r, changed := view.Redact(res); changed {
			shown = r
		}
	}, nil)
	if fault != nil {
		var zero T
		return zero
	}
	return shown
}

// redactModelCallError is err as an event's error field shows it (download
// URLs and provider error headers redacted).
func redactModelCallError(err error) error {
	if err == nil {
		return nil
	}
	v := reflect.New(errorInterface).Elem()
	v.Set(reflect.ValueOf(err))
	out, changed := redactErrorValue(v)
	if !changed {
		return err
	}
	redacted, _ := out.Interface().(error)
	return redacted
}

// sameError reports whether a and b are the same error value; values of an
// uncomparable type are never the same.
func sameError(a, b error) (same bool) {
	defer func() {
		if recover() != nil {
			same = false
		}
	}()
	return a == b
}
