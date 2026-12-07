package mcp

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

// gateProvider lets a test pause one provider callback.
type gateProvider struct {
	*fakeOAuthProvider
	cmu         sync.Mutex
	saveCalls   int
	blockSave   int // 1-based number of the SaveTokens call that blocks (0: none)
	blockRedir  bool
	redirCalls  int
	entered     chan struct{}
	release     chan struct{}
	onSave      func(ctx context.Context) error // runs inside SaveTokens, before it stores
	savedInside []error
}

func (g *gateProvider) SaveTokens(ctx context.Context, t OAuthTokens) error {
	g.cmu.Lock()
	g.saveCalls++
	n := g.saveCalls
	g.cmu.Unlock()
	if n == g.blockSave {
		close(g.entered)
		<-g.release
	}
	if g.onSave != nil {
		err := g.onSave(ctx)
		g.cmu.Lock()
		g.savedInside = append(g.savedInside, err)
		g.cmu.Unlock()
	}
	return g.fakeOAuthProvider.SaveTokens(ctx, t)
}

func (g *gateProvider) RedirectToAuthorization(ctx context.Context, u string) error {
	g.cmu.Lock()
	g.redirCalls++
	g.cmu.Unlock()
	if g.blockRedir {
		close(g.entered)
		<-g.release
	}
	return g.fakeOAuthProvider.RedirectToAuthorization(ctx, u)
}

func newGateEnv(e *authFlightEnv) *gateProvider {
	g := &gateProvider{fakeOAuthProvider: e.prov, entered: make(chan struct{}), release: make(chan struct{})}
	e.ta.provider = g
	return g
}

// The SDK cannot interrupt a provider callback: the callbacks of one
// transport's flows are serialised, the abandoned check is made after the gate
// is acquired, so the newer flow's token always lands LAST.
func TestTransportAuthStaleSaveDoesNotOverwriteNewerRefresh(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		e.ignoreCtx = true
		close(e.gate) // the first request answers "late" at once
		g := newGateEnv(e)
		g.blockSave = 1
		first := make(chan authFlightOutcome, 1)
		e.join(t.Context(), first)
		synctest.Wait()
		<-g.entered // the callback is running
		time.Sleep(authFlightBound + time.Minute)
		synctest.Wait()
		if got := <-first; !errors.As(got.err, new(*TimeoutError)) {
			t.Fatalf("waiter = %q, %v; want the timeout", got.result, got.err)
		}
		second := make(chan authFlightOutcome, 1)
		e.join(t.Context(), second)
		synctest.Wait()
		close(g.release) // the old callback finishes; the newer one was waiting for it
		synctest.Wait()
		if got := <-second; got.err != nil || got.result != AuthResultAuthorized {
			t.Fatalf("newer flight = %q, %v; want AUTHORIZED", got.result, got.err)
		}
		if tok := e.accessToken(); tok != "second" {
			t.Fatalf("stored token = %q, the newer flight's must land last", tok)
		}
	})
}

// Same for the authorization-code exchange: two flows of one transport (marked
// contexts sharing a gate), the first abandoned while its SaveTokens runs.
func TestTransportAuthStaleSaveDoesNotOverwriteNewerCodeExchange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		client := oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
			"/.well-known/oauth-protected-resource": func(*http.Request) (*http.Response, error) {
				return jsonResponse(200, `{"resource":"https://auth.example.com/mcp","authorization_servers":["https://auth.example.com"]}`), nil
			},
			"/.well-known/oauth-authorization-server": func(*http.Request) (*http.Response, error) {
				return jsonResponse(200, oauthFlowASMetadataJSON), nil
			},
			"/token": func(r *http.Request) (*http.Response, error) {
				b := make([]byte, 512)
				n, _ := r.Body.Read(b)
				if strings.Contains(string(b[:n]), "code=code1") {
					return jsonResponse(200, `{"access_token":"late","token_type":"Bearer"}`), nil
				}
				return jsonResponse(200, `{"access_token":"second","token_type":"Bearer"}`), nil
			},
		})
		base := newFakeOAuthProvider()
		base.clientInfo = &OAuthClientInformation{ClientID: "c"}
		base.codeVerifier = "v"
		base.asInfo = &OAuthAuthorizationServerInformation{Issuer: "https://auth.example.com", AuthorizationServerURL: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token"}
		g := &gateProvider{fakeOAuthProvider: base, blockSave: 1, entered: make(chan struct{}), release: make(chan struct{})}
		gate := make(chan struct{}, 1)
		run := func(ctx context.Context, code string) chan error {
			out := make(chan error, 1)
			ctx = context.WithValue(ctx, flightKey{}, &flightMark{gate: gate})
			go func() {
				_, err := authRun(ctx, g, AuthOptions{ServerURL: "https://auth.example.com/mcp", HasAuthorizationCode: true, AuthorizationCode: code, HTTPClient: client})
				out <- err
			}()
			return out
		}
		ctx1, cancel1 := context.WithTimeout(t.Context(), time.Minute)
		defer cancel1()
		first := run(ctx1, "code1")
		synctest.Wait()
		<-g.entered
		time.Sleep(2 * time.Minute) // the first flow's bound passes inside its callback
		synctest.Wait()
		second := run(t.Context(), "code2")
		synctest.Wait()
		close(g.release)
		synctest.Wait()
		<-first
		if err := <-second; err != nil {
			t.Fatalf("newer exchange: %v", err)
		}
		if base.tokens == nil || base.tokens.AccessToken != "second" {
			t.Fatalf("stored token = %+v, the newer exchange must land last", base.tokens)
		}
	})
}

// PINS the documented behaviour (docs note 12): a callback already running when
// the bound passes still completes. The waiters were told the refresh timed
// out, the token is saved (once) and used by the next request.
func TestTransportAuthCallbackRunningAtTheBoundStillSavesItsToken(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		e.ignoreCtx = true
		close(e.gate)
		g := newGateEnv(e)
		g.blockSave = 1
		first := make(chan authFlightOutcome, 1)
		e.join(t.Context(), first)
		synctest.Wait()
		<-g.entered
		time.Sleep(authFlightBound + time.Minute)
		synctest.Wait()
		if got := <-first; !errors.As(got.err, new(*TimeoutError)) {
			t.Fatalf("waiter = %q, %v; want the timeout", got.result, got.err)
		}
		close(g.release)
		synctest.Wait()
		if tok := e.accessToken(); tok != "late" {
			t.Fatalf("token = %q, want the one the running callback saved", tok)
		}
		if n := len(e.prov.savedTokens); n != 1 {
			t.Fatalf("SaveTokens stored %d times, want once", n)
		}
	})
}

// PINS the same for the redirect: a RedirectToAuthorization already running at
// the bound completes, once, although the waiters were told it timed out.
func TestTransportAuthRedirectRunningAtTheBoundStillCompletes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		e.prov.tokens = nil
		g := newGateEnv(e)
		g.blockRedir = true
		first := make(chan authFlightOutcome, 1)
		e.join(t.Context(), first)
		synctest.Wait()
		<-g.entered
		time.Sleep(authFlightBound + time.Minute)
		synctest.Wait()
		if got := <-first; !errors.As(got.err, new(*TimeoutError)) {
			t.Fatalf("waiter = %q, %v; want the timeout", got.result, got.err)
		}
		close(g.release)
		synctest.Wait()
		if n := len(e.redirects()); n != 1 || g.redirCalls != 1 {
			t.Fatalf("redirects = %d, callback calls = %d, want once", n, g.redirCalls)
		}
	})
}

// A flow abandoned at the bound that has NOT entered its callback never runs
// it: nothing is saved, nothing redirects.
func TestTransportAuthAbandonedFlowDoesNotEnterItsCallback(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		e.ignoreCtx = true
		g := newGateEnv(e) // first request is held on e.gate: the callback is not reached
		first := make(chan authFlightOutcome, 1)
		e.join(t.Context(), first)
		synctest.Wait()
		time.Sleep(authFlightBound + time.Minute)
		synctest.Wait()
		<-first
		close(e.gate)
		synctest.Wait()
		if g.saveCalls != 0 || g.redirCalls != 0 {
			t.Fatalf("callbacks ran after the bound: SaveTokens %d, Redirect %d", g.saveCalls, g.redirCalls)
		}
	})
}

// A provider callback that calls the public Auth with its own ctx: the call is
// an ordinary Auth call (the flight mark is dropped): it neither deadlocks on
// the callback gate nor does nothing, before the bound and after it.
func TestTransportAuthCallbackCallingPublicAuth(t *testing.T) {
	for _, afterBound := range []bool{false, true} {
		name := "before the bound"
		if afterBound {
			name = "after the bound"
		}
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newAuthFlightEnv()
				e.ignoreCtx = true
				close(e.gate)
				g := newGateEnv(e)
				inner := newFakeOAuthProvider()
				inner.clientInfo = &OAuthClientInformation{ClientID: "c"}
				innerClient := oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
					"/.well-known/oauth-protected-resource": func(*http.Request) (*http.Response, error) {
						return jsonResponse(200, `{"resource":"https://auth.example.com/mcp","authorization_servers":["https://auth.example.com"]}`), nil
					},
					"/.well-known/oauth-authorization-server": func(*http.Request) (*http.Response, error) {
						return jsonResponse(200, oauthFlowASMetadataJSON), nil
					},
					"/register": func(*http.Request) (*http.Response, error) { return jsonResponse(201, `{"client_id":"c"}`), nil },
				})
				var nestedErr error
				var nestedResult AuthResult
				done := make(chan struct{})
				g.onSave = func(ctx context.Context) error {
					if afterBound {
						<-ctx.Done() // wait for the bound inside the callback
					}
					nestedResult, nestedErr = Auth(ctx, inner, AuthOptions{ServerURL: "https://auth.example.com/mcp", HTTPClient: innerClient})
					close(done)
					return nil
				}
				first := make(chan authFlightOutcome, 1)
				e.join(t.Context(), first)
				synctest.Wait()
				if afterBound {
					time.Sleep(authFlightBound + time.Minute)
					synctest.Wait()
				}
				select {
				case <-done:
				default:
					t.Fatal("the nested Auth did not return (deadlock on the callback gate)")
				}
				// ordinary Auth behaviour, with the ctx it was given (here a done ctx
				// and a client that ignores it, as for any caller of Auth)
				if nestedErr != nil || nestedResult != AuthResultRedirect || len(inner.redirectedTo) != 1 {
					t.Fatalf("nested Auth = %q, %v, redirects %v; want an ordinary REDIRECT", nestedResult, nestedErr, inner.redirectedTo)
				}
			})
		})
	}
}
