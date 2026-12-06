package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"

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
	// life bounds every flight started since the last close; it is created
	// by the first flight after a close (a reconnect starts a new lifetime).
	life       context.Context
	lifeCancel context.CancelFunc
}

type authFlight struct {
	done   chan struct{}
	result AuthResult
	err    error
	// fault is set when the flow panicked or ended its goroutine.
	fault *guard.Fault
}

func newTransportAuth(provider OAuthClientProvider, serverURL string, httpClient *http.Client) *transportAuth {
	if provider == nil {
		return nil
	}
	return &transportAuth{provider: provider, serverURL: serverURL, httpClient: httpClient}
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

// close ends the transport's lifetime: a flight in progress is cancelled
// (nothing redirects, its callers get the cancellation) and the next flight
// starts a new lifetime.
func (a *transportAuth) close() {
	if a == nil {
		return
	}
	a.mu.Lock()
	cancel := a.lifeCancel
	a.life, a.lifeCancel = nil, nil
	a.mu.Unlock()
	if cancel != nil {
		cancel()
	}
}

// authorizeOnce shares one OAuth flow between concurrent 401 responses. As in
// TS authorizeOnce, the flow is not tied to any request: it runs detached from
// the ctx of the caller that started it (values kept, cancellation dropped),
// bounded by the transport's lifetime (close). Each caller waits under its own
// ctx and gets its own ctx error if it leaves early; a caller that leaves
// never fails the others and never causes a redirect to authorization.
func (a *transportAuth) authorizeOnce(ctx context.Context, resourceMetadataURL *url.URL, scope string) (AuthResult, error) {
	a.mu.Lock()
	flight := a.inflight
	starter := flight == nil
	if starter {
		flight = &authFlight{done: make(chan struct{})}
		a.inflight = flight
		if a.life == nil {
			a.life, a.lifeCancel = context.WithCancel(context.Background())
		}
		a.startFlight(ctx, a.life, flight, resourceMetadataURL, scope)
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
func (a *transportAuth) startFlight(ctx, life context.Context, flight *authFlight, resourceMetadataURL *url.URL, scope string) {
	flowCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	stop := context.AfterFunc(life, cancel)
	guard.Go("OAuth authorization", func() {
		flight.result, flight.err = Auth(flowCtx, a.provider, AuthOptions{
			ServerURL:           a.serverURL,
			ResourceMetadataURL: resourceMetadataURL,
			Scope:               scope,
			HTTPClient:          a.httpClient,
		})
	}, func(f *guard.Fault) {
		stop()
		cancel()
		if f != nil {
			flight.fault = f
			flight.result, flight.err = "", errAuthFlowPanicked
		}
		a.mu.Lock()
		a.inflight = nil
		a.mu.Unlock()
		close(flight.done)
	})
}

// errAuthFlowPanicked is what requests waiting on a shared OAuth flow get when
// the flow panicked in the request that ran it.
var errAuthFlowPanicked = errors.New("mcp: OAuth authorization panicked")

// errOAuthRefreshPanicked is what callers waiting on a shared OAuthConfig
// token refresh get when RefreshTokenFunc panicked in the caller that ran it.
var errOAuthRefreshPanicked = errors.New("mcp: OAuth token refresh panicked")
