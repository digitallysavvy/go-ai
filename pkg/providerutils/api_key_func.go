package providerutils

import (
	"context"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// APIKeyFunc resolves a provider credential per request: the Go form of a TS
// `apiKey?: Resolvable<string>` given as a (possibly async) function
// (TS 7716e189ee). It is called before each request with that request's
// context, so it can look the key up, refresh it or rotate it. A returned
// error fails the request unchanged.
//
// Provider config fields of this type carry `json:"-"`: a func does not
// serialize, while a static APIKey stays serializable (TS keeps synchronous
// credentials serializable across workflow boundaries).
//
// The same type fits other per-request credentials, such as an Anthropic
// auth token (TS 63bf860638 `authToken?: Resolvable<string>`).
type APIKeyFunc func(ctx context.Context) (string, error)

// ResolveAPIKeyOptions describes one provider credential for ResolveAPIKey.
type ResolveAPIKeyOptions struct {
	// APIKey is the static credential (the TS string form).
	APIKey string
	// APIKeyFunc is the per-request credential (the TS function form).
	APIKeyFunc APIKeyFunc
	// EnvVar is the environment variable read when neither APIKey nor
	// APIKeyFunc is set (TS loadApiKey environmentVariableName). Empty means
	// no environment fallback.
	EnvVar string
	// Description names the provider in errors, e.g. "OpenAI" (TS loadApiKey
	// description).
	Description string
	// ParameterName names the credential in the both-set error; it defaults
	// to "apiKey", giving "apiKey/apiKeyFunc".
	ParameterName string
	// Optional returns ("", nil) instead of a *providererrors.LoadAPIKeyError
	// when no credential is found (TS loadOptionalSetting, as the gateway
	// uses before its OIDC fallback), and when an APIKeyFunc returns an empty
	// or blank key (the Open Responses key is optional).
	Optional bool
	// RequireNonEmpty is kept for callers of v0.5.x: every APIKeyFunc result
	// that is empty after a JavaScript trim is rejected with "<Description>
	// API key must be a non-empty string." whether it is set or not (unless
	// Optional).
	RequireNonEmpty bool
}

// ResolveAPIKey resolves a provider credential for one request, with the TS
// 7716e189ee precedence:
//
//  1. Setting both APIKey and APIKeyFunc is an *providererrors.InvalidArgumentError
//     ("Both apiKey and apiKeyFunc were provided. Please use only one."). TS
//     has a single field, so the two can never both be set there; Go rejects
//     the ambiguity the way TS rejects apiKey plus authToken.
//  2. APIKeyFunc, when set, is called with ctx; its error is returned
//     unchanged, and its value is returned as is, except that a result that
//     is empty after a JavaScript trim is a *providererrors.LoadAPIKeyError
//     (TS sends `Bearer ` for an empty resolved key: deliberate difference)
//     or, with Optional, ("", nil). The environment is not read.
//  3. Otherwise APIKey, else the EnvVar environment variable (read per
//     request), else a *providererrors.LoadAPIKeyError (or "" with
//     Optional).
func ResolveAPIKey(ctx context.Context, opts ResolveAPIKeyOptions) (string, error) {
	if opts.APIKey != "" && opts.APIKeyFunc != nil {
		name := opts.ParameterName
		if name == "" {
			name = "apiKey"
		}
		return "", &providererrors.InvalidArgumentError{
			Field:   name + "/" + name + "Func",
			Message: "Both " + name + " and " + name + "Func were provided. Please use only one.",
		}
	}

	if opts.APIKeyFunc != nil {
		if ctx == nil {
			ctx = context.Background()
		}
		key, err := callCredentialFunc(ctx, opts.Description, opts.APIKeyFunc)
		if err != nil {
			return "", err
		}
		// Round 117 ruling (deliberate difference from TS, which sends
		// `Bearer ` for an empty resolved key): an empty or blank credential
		// from the caller's function is an error with zero requests, never an
		// unauthenticated request.
		if JSTrim(key) == "" {
			if opts.Optional {
				// The credential is optional for this provider (Open
				// Responses: local servers need none): a function with no key
				// to give means no credential, as an empty APIKey does
				// (round 118; round 117 made this an error for every caller).
				return "", nil
			}
			return "", &providererrors.LoadAPIKeyError{Message: opts.Description + " API key must be a non-empty string."}
		}
		return key, nil
	}

	key := opts.APIKey
	if key == "" && opts.EnvVar != "" {
		key = APIKeyOrEnv("", opts.EnvVar)
	}
	if key == "" && !opts.Optional {
		return "", providererrors.NewLoadAPIKeyError(opts.Description, opts.EnvVar)
	}
	return key, nil
}

// RequestAuthHeaderFunc is RequestAuthHeader for a credential that may come
// from an APIKeyFunc: it resolves the key with ResolveAPIKey for this request
// and returns {header: prefix + key}. A caller that supplies the credential
// header itself through userHeaders (case-insensitive, or any name in
// alsoHeaders) keeps its own credential and gets (nil, nil) without the func
// being called.
func RequestAuthHeaderFunc(ctx context.Context, userHeaders map[string]string, opts ResolveAPIKeyOptions, header, prefix string, alsoHeaders ...string) (map[string]string, error) {
	for k := range userHeaders {
		if strings.EqualFold(k, header) {
			return nil, nil
		}
		for _, h := range alsoHeaders {
			if strings.EqualFold(k, h) {
				return nil, nil
			}
		}
	}
	key, err := ResolveAPIKey(ctx, opts)
	if err != nil {
		return nil, err
	}
	return map[string]string{header: prefix + key}, nil
}

// callCredentialFunc runs the caller's credential function for one request on
// its own goroutine, so that whatever it does ends the request and nothing
// else: an error is returned unchanged; a panic (any value, nil included) or
// runtime.Goexit becomes a *providererrors.LoadAPIKeyError; a function that
// blocks is abandoned when ctx ends (the request fails with the context's
// cause). Nothing is cached: the next request calls the function again.
func callCredentialFunc(ctx context.Context, description string, fn APIKeyFunc) (string, error) {
	var key string
	var err error
	// Already cancelled: the function still runs once and sees it (its error,
	// usually ctx.Err(), is the call's error), as when it was called directly,
	// so the isolated call gets a context that never ends.
	runCtx := ctx
	if ctx.Err() != nil {
		runCtx = context.WithoutCancel(ctx)
	}
	// late is nil: a fault of the function after the request already failed
	// with the context's cause changes nothing (nothing is cached, the key is
	// never kept).
	f := guard.CallIsolated(runCtx, "API key function", func() { key, err = fn(ctx) }, nil)
	if f == nil {
		// The error the function returns is its own type: the SDK reads it
		// (errors.As for the *LoadAPIKeyError, errors.Is for a cancellation, its
		// text) on the request's goroutine, so it is read once here, where a
		// panic or Goexit of its Error / Is / As / Unwrap method is the
		// function's fault like any other.
		_, f = guard.Inspect(runCtx, "API key function error", err, func(e error) struct{} {
			var lk *providererrors.LoadAPIKeyError
			_ = e.Error()
			_ = errwalk.AsTarget(e, &lk)
			_ = errwalk.Is(e, context.Canceled)
			_ = errwalk.Is(e, context.DeadlineExceeded)
			return struct{}{}
		})
	}
	switch {
	case f == nil:
		return key, err
	case f.Kind == guard.Canceled || f.Kind == guard.Abandoned:
		return "", context.Cause(ctx)
	case f.Kind == guard.Goexit:
		return "", &providererrors.LoadAPIKeyError{Message: description + " API key function ended its goroutine (runtime.Goexit) without returning a key."}
	}
	return "", &providererrors.LoadAPIKeyError{Message: description + " API key function panicked: " + f.Text}
}
