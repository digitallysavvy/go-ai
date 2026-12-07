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
	// onError receives what no request can see any more: the fault of a
	// provider callback of a flight that already released its waiters (the
	// transport's OnError, through its guarded path). May be nil.
	onError func(error)
}

type authFlight struct {
	a *transportAuth
	authFlightState
	// slotFree is closed when the flight no longer holds the transport's slot.
	slotFree chan struct{}
	done     chan struct{}
	result   AuthResult
	err      error
	// fault is set when the flow panicked or ended its goroutine.
	fault *guard.Fault
	// finished is set (under transportAuth.mu) by the first finishFlight; waiters
	// counts the callers waiting for the result (also under transportAuth.mu).
	finished bool
	waiters  int
}

func newTransportAuth(provider OAuthClientProvider, serverURL string, httpClient *http.Client) *transportAuth {
	if provider == nil {
		return nil
	}
	return &transportAuth{provider: provider, serverURL: serverURL, httpClient: httpClient}
}

// withOnError sets the report path of faults nobody waits for (nil-safe).
func (a *transportAuth) withOnError(f func(error)) *transportAuth {
	if a != nil {
		a.onError = f
	}
	return a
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
	var flight *authFlight
	var starter bool
	for {
		a.mu.Lock()
		flight = a.inflight
		if flight == nil {
			flight = &authFlight{a: a, done: make(chan struct{}), slotFree: make(chan struct{})}
			a.inflight = flight
			starter = true
			flight.waiters++
			a.startFlight(ctx, flight, resourceMetadataURL, scope)
			a.mu.Unlock()
			break
		}
		a.mu.Unlock()
		if !flight.isAbandoned() {
			a.mu.Lock()
			if flight.finished { // published meanwhile: look again
				a.mu.Unlock()
				continue
			}
			flight.waiters++
			a.mu.Unlock()
			break // joined it
		}
		// An abandoned flight (its bound passed) still holds the slot because a
		// provider callback of it is running: no new flow may start until that
		// callback returns. The caller waits for it under its own ctx and its
		// own bound, and then starts a fresh flow.
		timer := time.NewTimer(authFlightBound)
		select {
		case <-flight.slotFree:
			timer.Stop()
		case <-ctx.Done():
			timer.Stop()
			return "", ctx.Err()
		case <-timer.C:
			return "", newRequestTimeoutError("OAuth authorization", authFlightBound)
		}
	}

	select {
	case <-flight.done:
		if starter && flight.fault != nil && flight.fault.Kind == guard.Panic {
			// The panic continues in the request that started the flow.
			panic(flight.fault.Value)
		}
		return flight.result, flight.err
	case <-ctx.Done():
		if a.leave(flight) {
			return flight.result, flight.err // published at the same moment: it is this caller's result
		}
		return "", ctx.Err()
	}
}

// leave removes a waiter whose ctx ended. It reports whether the flight had
// already published its result: then the caller received it (it is not counted
// as gone, so a fault in it is not also reported to OnError).
func (a *transportAuth) leave(flight *authFlight) (published bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if flight.finished {
		return true
	}
	flight.waiters--
	return false
}

// startFlight runs the shared OAuth flow on its own goroutine and always
// releases it, like TS authorizeOnce's `.finally(() => { this.authPromise =
// undefined })`: a provider callback that panics or ends its goroutine must
// not leave the flight in place, or every later 401 would wait on it until its
// own ctx ended. The waiters then see errAuthFlowPanicked. The flow reaches the
// provider only through flightProvider (see oauth_flight_provider.go).
func (a *transportAuth) startFlight(ctx context.Context, flight *authFlight, resourceMetadataURL *url.URL, scope string) {
	bound := authFlightBound
	flowCtx, cancelFlow := context.WithTimeoutCause(context.WithoutCancel(ctx), bound, errAuthFlightBound)
	ended := make(chan struct{})
	var result AuthResult
	var err error
	guard.Go("OAuth authorization", func() {
		result, err = Auth(flowCtx, &flightProvider{inner: a.provider, f: flight}, AuthOptions{
			ServerURL:           a.serverURL,
			ResourceMetadataURL: resourceMetadataURL,
			Scope:               scope,
			HTTPClient:          a.httpClient,
		})
	}, func(f *guard.Fault) {
		close(ended)
		cancelFlow()
		flight.endFlow()
		switch {
		case f != nil:
			if a.finishFlight(flight, "", errAuthFlowPanicked, f) && a.onError != nil {
				// no waiter received the fault as its error (they left, or the
				// bound released them): it is reported to OnError, once
				a.onError(NewMCPClientError(0, "OAuth authorization failed with no request waiting for it: "+f.Error(), f))
			}
		case err != nil && errors.Is(context.Cause(flowCtx), errAuthFlightBound):
			// the SDK's bound ended the flight: a timeout, not an
			// authorization failure
			a.finishFlight(flight, "", newRequestTimeoutError("OAuth authorization", bound), nil)
		default:
			a.finishFlight(flight, result, err, nil)
		}
	})
	// The bound releases the waiters even when the caller's RoundTripper
	// ignores ctx and never returns (that goroutine stays until the caller's
	// transport does), and abandons the flight: a callback that has not
	// started never will; one that is running finishes, and only then is the
	// slot freed.
	guard.Go("OAuth authorization bound", func() {
		select {
		case <-flowCtx.Done():
		case <-ended:
		}
	}, func(*guard.Fault) {
		if errors.Is(context.Cause(flowCtx), errAuthFlightBound) {
			flight.abandon()
			a.finishFlight(flight, "", newRequestTimeoutError("OAuth authorization", bound), nil)
		}
	})
}

// abandon marks the flight abandoned (the bound passed) and frees the slot if
// no callback is running.
func (f *authFlight) abandon() {
	f.smu.Lock()
	f.abandoned = true
	f.smu.Unlock()
	f.settle()
}

func (f *authFlight) isAbandoned() bool {
	f.smu.Lock()
	defer f.smu.Unlock()
	return f.abandoned
}

// endFlow records that the flow's goroutine returned (no callback runs any
// more) and frees the slot.
func (f *authFlight) endFlow() {
	f.smu.Lock()
	f.flowEnded = true
	f.smu.Unlock()
	f.settle()
}

// settle frees the transport's slot once the flow ended or was abandoned and no
// callback of it is running. f.smu is never held while taking a.mu.
func (f *authFlight) settle() {
	f.smu.Lock()
	free := !f.slotFreed && (f.flowEnded || f.abandoned) && f.inCallback == 0
	if free {
		f.slotFreed = true
	}
	f.smu.Unlock()
	if !free {
		return
	}
	f.a.mu.Lock()
	if f.a.inflight == f {
		f.a.inflight = nil
	}
	f.a.mu.Unlock()
	close(f.slotFree)
}

// finishFlight releases the waiters of the flight once: the first call wins,
// later results of an abandoned flow are dropped. It reports whether a FAULT
// (non-nil fault) reached nobody: the flight was already finished (the bound
// released its waiters with the timeout), or no waiter was present when the
// result was published. Decided under a.mu with the publication, and a waiter
// that leaves takes the same lock (leave), so a fault goes to a waiter or to
// OnError, never both and never neither.
func (a *transportAuth) finishFlight(flight *authFlight, result AuthResult, err error, fault *guard.Fault) bool {
	a.mu.Lock()
	if flight.finished {
		a.mu.Unlock()
		return fault != nil
	}
	flight.finished = true
	flight.result, flight.err, flight.fault = result, err, fault
	unseen := fault != nil && flight.waiters == 0
	a.mu.Unlock()
	close(flight.done)
	return unseen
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
