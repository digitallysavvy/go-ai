package mcp

import (
	"context"
	"errors"
	"net/http"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// authFlightEnv is a transportAuth over a provider with a refresh token and a
// token endpoint that holds every refresh request until gate is closed. The
// endpoint answers with the request's own ctx error when that ctx ends first,
// so a flow that runs under a caller's ctx shows up as a failed refresh.
type authFlightEnv struct {
	prov *fakeOAuthProvider
	ta   *transportAuth
	gate chan struct{}

	mu       sync.Mutex
	requests int
	failTok  bool
}

func newAuthFlightEnv() *authFlightEnv {
	e := &authFlightEnv{gate: make(chan struct{})}
	p := newFakeOAuthProvider()
	p.clientInfo = &OAuthClientInformation{ClientID: "c"}
	p.tokens = &OAuthTokens{AccessToken: "old", RefreshToken: "r0", Issuer: "http://localhost:4000", AuthorizationServer: "http://localhost:4000/", TokenEndpoint: "http://localhost:4000/token"}
	e.prov = p
	client := &http.Client{Transport: oauthRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/.well-known/oauth-protected-resource"):
			return jsonResponse(200, `{"resource":"http://localhost:4000/mcp","authorization_servers":["http://localhost:4000"]}`), nil
		case strings.HasSuffix(req.URL.Path, "/.well-known/oauth-authorization-server"):
			return jsonResponse(200, `{"issuer":"http://localhost:4000","authorization_endpoint":"http://localhost:4000/authorize","token_endpoint":"http://localhost:4000/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"],"grant_types_supported":["refresh_token"],"token_endpoint_auth_methods_supported":["none"]}`), nil
		case req.URL.Path == "/token":
			e.mu.Lock()
			e.requests++
			fail := e.failTok
			e.mu.Unlock()
			select {
			case <-e.gate:
			case <-req.Context().Done():
				return nil, req.Context().Err()
			}
			if fail {
				return jsonResponse(500, `{"error":"server_error"}`), nil
			}
			return jsonResponse(200, `{"access_token":"fresh","token_type":"Bearer","refresh_token":"r1"}`), nil
		}
		return jsonResponse(404, ``), nil
	})}
	e.ta = newTransportAuth(p, "http://localhost:4000/mcp", client)
	return e
}

func (e *authFlightEnv) tokenRequests() int { e.mu.Lock(); defer e.mu.Unlock(); return e.requests }

func (e *authFlightEnv) accessToken() string {
	e.prov.mu.Lock()
	defer e.prov.mu.Unlock()
	return e.prov.tokens.AccessToken
}

func (e *authFlightEnv) redirects() []string {
	e.prov.mu.Lock()
	defer e.prov.mu.Unlock()
	return append([]string(nil), e.prov.redirectedTo...)
}

type authFlightOutcome struct {
	result AuthResult
	err    error
}

func (e *authFlightEnv) join(ctx context.Context, out chan<- authFlightOutcome) {
	go func() {
		r, err := e.ta.authorizeOnce(ctx, nil, "")
		out <- authFlightOutcome{r, err}
	}()
}

// The shared flight is not tied to any one caller's ctx (TS authorizeOnce is
// not tied to a request's abort signal): when the caller that started it
// leaves, the callers still waiting get the flight's result, no authorization
// redirect fires, and the first caller gets its own ctx error.
func TestTransportAuthFirstCallerCancelledWhileOthersWait(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		ctxA, cancelA := context.WithCancel(t.Context())
		a := make(chan authFlightOutcome, 1)
		e.join(ctxA, a)
		synctest.Wait()
		b, c := make(chan authFlightOutcome, 1), make(chan authFlightOutcome, 1)
		e.join(t.Context(), b)
		e.join(t.Context(), c)
		synctest.Wait()
		cancelA()
		synctest.Wait()
		close(e.gate)
		synctest.Wait()
		if got := <-a; !errors.Is(got.err, context.Canceled) {
			t.Errorf("first caller = %v, %v; want its own ctx error", got.result, got.err)
		}
		for name, ch := range map[string]chan authFlightOutcome{"B": b, "C": c} {
			if got := <-ch; got.err != nil || got.result != AuthResultAuthorized {
				t.Errorf("waiter %s = %q, %v; want AUTHORIZED", name, got.result, got.err)
			}
		}
		if n := e.tokenRequests(); n != 1 {
			t.Errorf("token requests = %d, want 1", n)
		}
		if got := e.redirects(); len(got) != 0 {
			t.Errorf("authorization redirects = %v, want none", got)
		}
		if got := e.accessToken(); got != "fresh" {
			t.Errorf("stored access token = %q, want the refreshed one", got)
		}
	})
}

// Every caller leaves before the refresh answers: each gets its own ctx error,
// the flight still completes, stores the refreshed token, and releases the
// slot; nothing redirects.
func TestTransportAuthLastWaiterLeavesFlightStillCompletes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		ctxA, cancelA := context.WithCancel(t.Context())
		ctxB, cancelB := context.WithCancel(t.Context())
		a, b := make(chan authFlightOutcome, 1), make(chan authFlightOutcome, 1)
		e.join(ctxA, a)
		synctest.Wait()
		e.join(ctxB, b)
		synctest.Wait()
		cancelA()
		cancelB()
		synctest.Wait()
		for name, ch := range map[string]chan authFlightOutcome{"A": a, "B": b} {
			if got := <-ch; !errors.Is(got.err, context.Canceled) {
				t.Errorf("caller %s = %q, %v; want its own ctx error", name, got.result, got.err)
			}
		}
		close(e.gate)
		synctest.Wait()
		if got := e.accessToken(); got != "fresh" {
			t.Errorf("stored access token = %q, want the flight to finish and store the refreshed one", got)
		}
		if got := e.redirects(); len(got) != 0 {
			t.Errorf("authorization redirects = %v, want none", got)
		}
		e.ta.mu.Lock()
		left := e.ta.inflight
		e.ta.mu.Unlock()
		if left != nil {
			t.Error("the finished flight is still in the slot")
		}
	})
}

// Closing the transport ends the flight: callers still waiting get an error
// that is a cancellation, nothing redirects, the slot is free, and a later
// authorization (after a reconnect) runs a fresh flight.
func TestTransportAuthCloseDuringFlight(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		a, b := make(chan authFlightOutcome, 1), make(chan authFlightOutcome, 1)
		e.join(t.Context(), a)
		synctest.Wait()
		e.join(t.Context(), b)
		synctest.Wait()
		e.ta.close()
		synctest.Wait()
		for name, ch := range map[string]chan authFlightOutcome{"A": a, "B": b} {
			if got := <-ch; !errors.Is(got.err, context.Canceled) {
				t.Errorf("caller %s = %q, %v; want a cancellation", name, got.result, got.err)
			}
		}
		if got := e.redirects(); len(got) != 0 {
			t.Errorf("authorization redirects = %v, want none", got)
		}
		close(e.gate)
		again := make(chan authFlightOutcome, 1)
		e.join(t.Context(), again)
		synctest.Wait()
		if got := <-again; got.err != nil || got.result != AuthResultAuthorized {
			t.Errorf("after the close a new flight = %q, %v; want AUTHORIZED", got.result, got.err)
		}
	})
}

// A refresh that really fails (the authorization server answers 500, which the
// flow answers with the authorization redirect, as TS does) is one flight: the
// request is made once, the redirect fires once, and every waiter sees the
// same result.
func TestTransportAuthRefreshFailsForRealAllWaitersSeeItOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		e.failTok = true
		outs := make([]chan authFlightOutcome, 3)
		for i := range outs {
			outs[i] = make(chan authFlightOutcome, 1)
			e.join(t.Context(), outs[i])
			synctest.Wait()
		}
		close(e.gate)
		synctest.Wait()
		for i, ch := range outs {
			if got := <-ch; got.err != nil || got.result != AuthResultRedirect {
				t.Errorf("caller %d = %q, %v; want REDIRECT", i, got.result, got.err)
			}
		}
		if n := e.tokenRequests(); n != 1 {
			t.Errorf("token requests = %d, want 1", n)
		}
		if got := e.redirects(); len(got) != 1 {
			t.Errorf("authorization redirects = %v, want exactly one", got)
		}
	})
}

// A flow that ends its goroutine (runtime.Goexit in the caller's HTTP client or
// provider) releases the slot and its callers get errAuthFlowPanicked.
func TestTransportAuthFlowGoexitIsReleased(t *testing.T) {
	client := &http.Client{Transport: oauthRoundTripFunc(func(*http.Request) (*http.Response, error) {
		runtime.Goexit()
		return nil, nil
	})}
	a := newTransportAuth(newFakeOAuthProvider(), "https://auth.example.com/mcp", client)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.authorizeOnce(ctx, nil, ""); !errors.Is(err, errAuthFlowPanicked) {
		t.Fatalf("err = %v, want errAuthFlowPanicked", err)
	}
	a.mu.Lock()
	left := a.inflight
	a.mu.Unlock()
	if left != nil {
		t.Fatal("the flow is still in the slot")
	}
}
