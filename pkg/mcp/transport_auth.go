package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// UnauthorizedError is returned (and reported through the transport's error
// callback) when the server answered 401 and the OAuth flow could not produce
// a usable token without user interaction, matching TS UnauthorizedError
// (oauth.ts). Complete the authorization (the provider's
// RedirectToAuthorization has been called) and call Auth with the
// authorization code, then retry.
type UnauthorizedError struct {
	Message string
}

func (e *UnauthorizedError) Error() string {
	if e.Message == "" {
		return "Unauthorized"
	}
	return e.Message
}

// transportAuth drives an OAuthClientProvider for the HTTP and SSE
// transports, matching the authProvider handling in TS HttpMCPTransport and
// SseMCPTransport: bearer tokens from provider.Tokens on every request, and a
// single shared authorization attempt (Auth) for concurrent 401 responses.
type transportAuth struct {
	provider   OAuthClientProvider
	serverURL  string
	httpClient *http.Client

	mu       sync.Mutex
	inflight *authFlight
	// callbackGate serialises the provider's write / act callbacks of this
	// transport's flows (see gatedCallback).
	callbackGate chan struct{}
}

type authFlight struct {
	done   chan struct{}
	result AuthResult
	err    error
	// fault is set when the flow panicked or ended its goroutine.
	fault *guard.Fault
	// finished is set (under transportAuth.mu) by the first finishFlight.
	finished bool
}

func newTransportAuth(provider OAuthClientProvider, serverURL string, httpClient *http.Client) *transportAuth {
	if provider == nil {
		return nil
	}
	return &transportAuth{provider: provider, serverURL: serverURL, httpClient: httpClient, callbackGate: make(chan struct{}, 1)}
}

func (a *transportAuth) enabled() bool { return a != nil }

// setBearer sets the Authorization header from the provider's current tokens.
func (a *transportAuth) setBearer(ctx context.Context, header http.Header) error {
	if a == nil {
		return nil
	}
	tokens, err := a.provider.Tokens(ctx)
	if err != nil {
		return err
	}
	if tokens != nil && tokens.AccessToken != "" {
		header.Set("Authorization", "Bearer "+tokens.AccessToken)
	}
	return nil
}

// tokenChanged reports whether the provider now holds an access token other
// than the one a request was sent with (another request already refreshed it).
// A Tokens error is returned, as TS accessTokenChanged lets tokens() throw out
// of the request instead of running the OAuth flow.
func (a *transportAuth) tokenChanged(ctx context.Context, requestAuthorization string) (bool, error) {
	tokens, err := a.provider.Tokens(ctx)
	if err != nil {
		return false, err
	}
	if tokens == nil || tokens.AccessToken == "" {
		return false, nil
	}
	return requestAuthorization != "Bearer "+tokens.AccessToken, nil
}

// authorize runs the OAuth recovery for a 401 response (TS authorizeOnce plus
// the AUTHORIZED check). It returns nil when the request can be retried.
func (a *transportAuth) authorize(ctx context.Context, resp *http.Response) error {
	params := ExtractWWWAuthenticateParams(resp)
	result, err := a.authorizeOnce(ctx, params.ResourceMetadataURL, params.Scope)
	if err != nil {
		return err
	}
	if result != AuthResultAuthorized {
		return &UnauthorizedError{}
	}
	return nil
}

// authorizeOnce shares one OAuth flow between concurrent 401 responses. As in
// TS authorizeOnce, the flow is not tied to any request: it runs detached from
// the ctx of the caller that started it (values kept, cancellation dropped)
// and, as in TS, is not cancelled by a Close of the transport either: it ends
// by itself, bounded by the timeouts of the OAuth HTTP client. Each caller
// waits under its own ctx and gets its own ctx error if it leaves early; a
// caller that leaves never fails the others and never causes a redirect to
// authorization.
func (a *transportAuth) authorizeOnce(ctx context.Context, resourceMetadataURL *url.URL, scope string) (AuthResult, error) {
	a.mu.Lock()
	flight := a.inflight
	starter := flight == nil
	if starter {
		flight = &authFlight{done: make(chan struct{})}
		a.inflight = flight
		a.startFlight(ctx, flight, resourceMetadataURL, scope)
	}
	a.mu.Unlock()

	select {
	case <-flight.done:
		if starter && flight.fault != nil && flight.fault.Kind == guard.Panic {
			// The panic continues in the request that started the flow.
			panic(flight.fault.Value)
		}
		return flight.result, flight.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// startFlight runs the shared OAuth flow on its own goroutine and always
// releases it, like TS authorizeOnce's `.finally(() => { this.authPromise =
// undefined })`: a provider callback that panics or ends its goroutine must
// not leave the flight in place, or every later 401 would wait on it until its
// own ctx ended. The waiters then see errAuthFlowPanicked.
func (a *transportAuth) startFlight(ctx context.Context, flight *authFlight, resourceMetadataURL *url.URL, scope string) {
	bound := authFlightBound
	flowCtx, cancelFlow := context.WithTimeoutCause(context.WithoutCancel(ctx), bound, errAuthFlightBound)
	flowCtx = context.WithValue(flowCtx, flightKey{}, &flightMark{gate: a.callbackGate})
	ended := make(chan struct{})
	var result AuthResult
	var err error
	guard.Go("OAuth authorization", func() {
		result, err = authRun(flowCtx, a.provider, AuthOptions{
			ServerURL:           a.serverURL,
			ResourceMetadataURL: resourceMetadataURL,
			Scope:               scope,
			HTTPClient:          a.httpClient,
		})
	}, func(f *guard.Fault) {
		close(ended)
		cancelFlow()
		switch {
		case f != nil:
			a.finishFlight(flight, "", errAuthFlowPanicked, f)
		case err != nil && errors.Is(context.Cause(flowCtx), errAuthFlightBound):
			// the SDK's bound ended the flight: a timeout, not an
			// authorization failure
			a.finishFlight(flight, "", newRequestTimeoutError("OAuth authorization", bound), nil)
		default:
			a.finishFlight(flight, result, err, nil)
		}
	})
	// The bound releases the waiters and the slot even when the caller's
	// RoundTripper ignores ctx and never returns (that goroutine stays until
	// the caller's transport does): what the abandoned flow produces later is
	// discarded (flightAbandoned, finishFlight).
	guard.Go("OAuth authorization bound", func() {
		select {
		case <-flowCtx.Done():
		case <-ended:
		}
	}, func(*guard.Fault) {
		if errors.Is(context.Cause(flowCtx), errAuthFlightBound) {
			a.finishFlight(flight, "", newRequestTimeoutError("OAuth authorization", bound), nil)
		}
	})
}

// finishFlight ends the flight once: the first call wins, later results of an
// abandoned flow are dropped. It frees the slot only if the flight still holds
// it, and wakes the waiters.
func (a *transportAuth) finishFlight(flight *authFlight, result AuthResult, err error, fault *guard.Fault) {
	a.mu.Lock()
	if flight.finished {
		a.mu.Unlock()
		return
	}
	flight.finished = true
	flight.result, flight.err, flight.fault = result, err, fault
	if a.inflight == flight {
		a.inflight = nil
	}
	a.mu.Unlock()
	close(flight.done)
}

// authFlightBound bounds every shared OAuth flight: the flight is detached from
// its callers and from Close, so the SDK ends it (a variable for the tests'
// fake clock). A caller's http.Client.Timeout, when smaller, applies per
// request as it always did.
var authFlightBound = 5 * time.Minute

// errAuthFlightBound is the cause of the flight context's deadline.
var errAuthFlightBound = errors.New("mcp: OAuth authorization flight bound reached")

// errAuthFlowPanicked is what requests waiting on a shared OAuth flow get when
// the flow panicked in the request that ran it.
var errAuthFlowPanicked = errors.New("mcp: OAuth authorization panicked")

// errOAuthRefreshPanicked is what callers waiting on a shared OAuthConfig
// token refresh get when RefreshTokenFunc panicked in the caller that ran it.
var errOAuthRefreshPanicked = errors.New("mcp: OAuth token refresh panicked")
