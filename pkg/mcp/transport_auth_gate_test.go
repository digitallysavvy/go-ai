package mcp

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/gosnap"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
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

// The SDK cannot interrupt a provider callback: the slot of an abandoned flight
// stays held while a callback of it runs, so the newer flow starts only after
// it returned and its token always lands LAST.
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

// The abandoned redirect flow must not write its PKCE verifier after the newer
// flow finished (SaveState / SaveAuthorizationServerInformation are callbacks of
// the old flow too): the code exchange of the newer redirect must succeed.
func TestTransportAuthAbandonedRedirectFlowDoesNotOverwriteVerifier(t *testing.T) {
	for _, where := range []string{"SaveState", "SaveAuthorizationServerInformation"} {
		t.Run(where, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				e := newAuthFlightEnv()
				e.prov.tokens = nil
				e.prov.state = "s"
				v := &verifierProvider{fakeOAuthProvider: e.prov, blockIn: where, entered: make(chan struct{}), release: make(chan struct{})}
				e.ta.provider = v
				first := make(chan authFlightOutcome, 1)
				e.join(t.Context(), first)
				synctest.Wait()
				<-v.entered
				time.Sleep(authFlightBound + time.Minute)
				synctest.Wait()
				<-first
				second := make(chan authFlightOutcome, 1)
				e.join(t.Context(), second)
				synctest.Wait()
				close(v.release)
				synctest.Wait()
				if got := <-second; got.err != nil || got.result != AuthResultRedirect {
					t.Fatalf("newer flow = %q, %v; want REDIRECT", got.result, got.err)
				}
				reds := e.redirects()
				if len(reds) != 1 {
					t.Fatalf("redirects = %d, want the newer flow's only", len(reds))
				}
				u, _ := url.Parse(reds[0])
				sum := sha256.Sum256([]byte(e.prov.codeVerifier))
				if base64.RawURLEncoding.EncodeToString(sum[:]) != u.Query().Get("code_challenge") {
					t.Fatal("the stored code verifier does not match the redirect the user got: the abandoned flow overwrote it")
				}
			})
		})
	}
}

type verifierProvider struct {
	*fakeOAuthProvider
	vmu     sync.Mutex
	blockIn string
	blocked bool
	entered chan struct{}
	release chan struct{}
}

func (v *verifierProvider) maybe(name string) {
	v.vmu.Lock()
	b := v.blockIn == name && !v.blocked
	if b {
		v.blocked = true
	}
	v.vmu.Unlock()
	if b {
		close(v.entered)
		<-v.release
	}
}

func (v *verifierProvider) SaveState(ctx context.Context, s string) error {
	v.maybe("SaveState")
	return v.fakeOAuthProvider.SaveState(ctx, s)
}

func (v *verifierProvider) SaveAuthorizationServerInformation(ctx context.Context, i OAuthAuthorizationServerInformation) error {
	v.maybe("SaveAuthorizationServerInformation")
	return v.fakeOAuthProvider.SaveAuthorizationServerInformation(ctx, i)
}

// A callback running at the bound: the waiters time out, the slot stays held,
// a newer caller times out at ITS OWN bound, the callback returns, the next
// caller refreshes fresh, with exactly one save of each.
func TestTransportAuthCallbackRunningAtTheBoundHoldsTheSlot(t *testing.T) {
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
		e.ta.mu.Lock()
		held := e.ta.inflight != nil
		e.ta.mu.Unlock()
		if !held {
			t.Fatal("the slot was freed while a callback of the abandoned flight is running")
		}
		// a newer caller cannot start a flow: it times out at its own bound
		late := make(chan authFlightOutcome, 1)
		start := time.Now()
		e.join(t.Context(), late)
		synctest.Wait()
		time.Sleep(authFlightBound + time.Second)
		synctest.Wait()
		got := <-late
		if !errors.As(got.err, new(*TimeoutError)) || time.Since(start) > authFlightBound+2*time.Second {
			t.Fatalf("newer caller = %q, %v after %v; want the timeout at its own bound", got.result, got.err, time.Since(start))
		}
		if n := e.tokenRequests(); n != 1 {
			t.Fatalf("token requests = %d: a newer flow started while the callback ran", n)
		}
		close(g.release) // the callback returns: the slot is free
		synctest.Wait()
		next := make(chan authFlightOutcome, 1)
		e.join(t.Context(), next)
		synctest.Wait()
		if got := <-next; got.err != nil || got.result != AuthResultAuthorized {
			t.Fatalf("next caller = %q, %v; want a fresh AUTHORIZED", got.result, got.err)
		}
		if n := e.tokenRequests(); n != 2 || e.accessToken() != "second" {
			t.Fatalf("token requests = %d, token %q; want a fresh refresh", n, e.accessToken())
		}
		if n := len(e.prov.savedTokens); n != 2 {
			t.Fatalf("SaveTokens stored %d times, want one per flow", n)
		}
	})
}

// A callback that never returns keeps this transport's slot: later attempts each
// time out at their own bound and no goroutines pile up beyond the stuck one.
func TestTransportAuthNeverReturningCallbackDoesNotPileUp(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		e.ignoreCtx = true
		close(e.gate)
		stuck := &stuckProvider{fakeOAuthProvider: e.prov, release: make(chan struct{})}
		e.ta.provider = stuck
		snap := gosnap.Take()
		for i := 0; i < 50; i++ {
			out := make(chan authFlightOutcome, 1)
			e.join(t.Context(), out)
			synctest.Wait()
			time.Sleep(authFlightBound + time.Second)
			synctest.Wait()
			if got := <-out; !errors.As(got.err, new(*TimeoutError)) {
				t.Fatalf("attempt %d = %q, %v; want the timeout", i, got.result, got.err)
			}
		}
		if n := len(snap.Started()); n > 3 {
			t.Fatalf("%d goroutines started and alive after 50 attempts, want only the stuck callback's flow", n)
		}
		close(stuck.release)
		synctest.Wait()
	})
}

type stuckProvider struct {
	*fakeOAuthProvider
	release chan struct{}
}

func (s *stuckProvider) SaveTokens(ctx context.Context, t OAuthTokens) error {
	<-s.release
	return s.fakeOAuthProvider.SaveTokens(ctx, t)
}

// A panic or Goexit inside a callback runs exitCallback: the slot is freed and
// the next refresh works.
func TestTransportAuthCallbackFaultFreesTheSlot(t *testing.T) {
	for _, mode := range []string{"panic", "goexit"} {
		t.Run(mode, func(t *testing.T) {
			e := newAuthFlightEnv()
			close(e.gate)
			f := &faultingSaveProvider{fakeOAuthProvider: e.prov, mode: mode}
			e.ta.provider = f
			func() {
				defer func() { _ = recover() }() // the panic continues in the starter
				_, _ = e.ta.authorizeOnce(t.Context(), nil, "")
			}()
			e.ta.mu.Lock()
			held := e.ta.inflight != nil
			e.ta.mu.Unlock()
			if held {
				t.Fatal("the slot is still held after a fault in a callback")
			}
			if got, err := e.ta.authorizeOnce(t.Context(), nil, ""); err != nil || got != AuthResultAuthorized {
				t.Fatalf("next refresh = %q, %v; want AUTHORIZED", got, err)
			}
		})
	}
}

type faultingSaveProvider struct {
	*fakeOAuthProvider
	mode string
	mu   sync.Mutex
	n    int
}

func (f *faultingSaveProvider) SaveTokens(ctx context.Context, t OAuthTokens) error {
	f.mu.Lock()
	f.n++
	n := f.n
	f.mu.Unlock()
	if n == 1 {
		if f.mode == "panic" {
			panic("callback panic")
		}
		runtime.Goexit()
	}
	return f.fakeOAuthProvider.SaveTokens(ctx, t)
}

// R1: every method of every provider interface the flow can call is routed
// through the flight (enterCallback / exitCallback): an abandoned flight refuses
// it (the inner provider is not called), a live one runs it inside a callback.
func TestFlightProviderRoutesEveryMethod(t *testing.T) {
	ifaces := []reflect.Type{
		reflect.TypeOf((*OAuthClientProvider)(nil)).Elem(),
		reflect.TypeOf((*OAuthClientAuthenticator)(nil)).Elem(),
		reflect.TypeOf((*OAuthCredentialInvalidator)(nil)).Elem(),
		reflect.TypeOf((*OAuthTokenInvalidator)(nil)).Elem(),
		reflect.TypeOf((*OAuthDynamicRegistrationReporter)(nil)).Elem(),
		reflect.TypeOf((*OAuthClientInformationSaver)(nil)).Elem(),
		reflect.TypeOf((*OAuthAuthorizationServerInformationStore)(nil)).Elem(),
		reflect.TypeOf((*OAuthAuthorizationServerURLValidator)(nil)).Elem(),
		reflect.TypeOf((*OAuthStateProvider)(nil)).Elem(),
		reflect.TypeOf((*OAuthResourceURLValidator)(nil)).Elem(),
	}
	// a provider with every capability, recording its calls
	rec := &recordingProvider{fakeOAuthProvider: newFakeOAuthProvider()}
	for _, iface := range ifaces {
		for _, abandoned := range []bool{true, false} {
			f := &authFlight{a: &transportAuth{}, slotFree: make(chan struct{})}
			f.abandoned = abandoned
			var wrapped any
			fp := &flightProvider{inner: rec, f: f}
			if iface == ifaces[0] {
				wrapped = fp
			} else {
				wrapped = capabilityOf(t, iface, fp)
			}
			v := reflect.ValueOf(wrapped)
			for i := 0; i < iface.NumMethod(); i++ {
				m := iface.Method(i)
				name := iface.Name() + "." + m.Name
				rec.reset(f)
				args := make([]reflect.Value, m.Type.NumIn())
				for j := range args {
					at := m.Type.In(j)
					if at.Implements(reflect.TypeOf((*context.Context)(nil)).Elem()) && at.Kind() == reflect.Interface {
						args[j] = reflect.ValueOf(context.Background())
					} else {
						args[j] = reflect.Zero(at)
					}
				}
				v.MethodByName(m.Name).Call(args)
				switch {
				case abandoned && rec.calls != 0:
					t.Errorf("%s: an abandoned flight ran the raw callback", name)
				case !abandoned && (rec.calls != 1 || !rec.insideCallback):
					t.Errorf("%s: calls=%d insideCallback=%v, want one call inside enterCallback/exitCallback", name, rec.calls, rec.insideCallback)
				}
			}
		}
	}
}

// capabilityOf calls providerCap for the interface type iface.
func capabilityOf(t *testing.T, iface reflect.Type, p OAuthClientProvider) any {
	t.Helper()
	switch iface {
	case reflect.TypeOf((*OAuthClientAuthenticator)(nil)).Elem():
		v, ok := providerCap[OAuthClientAuthenticator](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthCredentialInvalidator)(nil)).Elem():
		v, ok := providerCap[OAuthCredentialInvalidator](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthTokenInvalidator)(nil)).Elem():
		v, ok := providerCap[OAuthTokenInvalidator](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthDynamicRegistrationReporter)(nil)).Elem():
		v, ok := providerCap[OAuthDynamicRegistrationReporter](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthClientInformationSaver)(nil)).Elem():
		v, ok := providerCap[OAuthClientInformationSaver](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthAuthorizationServerInformationStore)(nil)).Elem():
		v, ok := providerCap[OAuthAuthorizationServerInformationStore](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthAuthorizationServerURLValidator)(nil)).Elem():
		v, ok := providerCap[OAuthAuthorizationServerURLValidator](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthStateProvider)(nil)).Elem():
		v, ok := providerCap[OAuthStateProvider](p)
		return mustCap(t, iface, v, ok)
	case reflect.TypeOf((*OAuthResourceURLValidator)(nil)).Elem():
		v, ok := providerCap[OAuthResourceURLValidator](p)
		return mustCap(t, iface, v, ok)
	}
	t.Fatalf("no capability case for %v", iface)
	return nil
}

func mustCap(t *testing.T, iface reflect.Type, v any, ok bool) any {
	t.Helper()
	if !ok {
		t.Fatalf("providerCap[%v] refused a provider that has the capability", iface)
	}
	if n := reflect.TypeOf(v).Elem().Name(); !strings.HasPrefix(n, "flight") {
		t.Fatalf("providerCap[%v] returned the raw provider %T, not a flight wrapper", iface, v)
	}
	return v
}

// recordingProvider implements every provider interface and records whether
// the flight was inside a callback when it was called.
type recordingProvider struct {
	*fakeOAuthProvider
	f              *authFlight
	calls          int
	insideCallback bool
}

func (r *recordingProvider) reset(f *authFlight) { r.f, r.calls, r.insideCallback = f, 0, false }

func (r *recordingProvider) note() {
	r.calls++
	r.f.smu.Lock()
	r.insideCallback = r.f.inCallback > 0
	r.f.smu.Unlock()
}

func (r *recordingProvider) Tokens(context.Context) (*OAuthTokens, error)  { r.note(); return nil, nil }
func (r *recordingProvider) SaveTokens(context.Context, OAuthTokens) error { r.note(); return nil }
func (r *recordingProvider) RedirectToAuthorization(context.Context, string) error {
	r.note()
	return nil
}
func (r *recordingProvider) SaveCodeVerifier(context.Context, string) error { r.note(); return nil }
func (r *recordingProvider) CodeVerifier(context.Context) (string, error)   { r.note(); return "", nil }
func (r *recordingProvider) RedirectURL() string                            { r.note(); return "" }
func (r *recordingProvider) ClientMetadata() OAuthClientMetadata {
	r.note()
	return OAuthClientMetadata{}
}
func (r *recordingProvider) ClientInformation(context.Context) (*OAuthClientInformation, error) {
	r.note()
	return nil, nil
}
func (r *recordingProvider) AddClientAuthentication(context.Context, http.Header, url.Values, string, *OAuthAuthorizationServerMetadata) error {
	r.note()
	return nil
}
func (r *recordingProvider) InvalidateCredentials(context.Context, OAuthCredentialInvalidationScope) error {
	r.note()
	return nil
}
func (r *recordingProvider) InvalidateCredentialsForTokens(context.Context, OAuthTokens) error {
	r.note()
	return nil
}
func (r *recordingProvider) IsClientInformationDynamicallyRegistered(context.Context) (bool, error) {
	r.note()
	return false, nil
}
func (r *recordingProvider) SaveClientInformation(context.Context, OAuthClientInformation) error {
	r.note()
	return nil
}
func (r *recordingProvider) AuthorizationServerInformation(context.Context) (*OAuthAuthorizationServerInformation, error) {
	r.note()
	return nil, nil
}
func (r *recordingProvider) SaveAuthorizationServerInformation(context.Context, OAuthAuthorizationServerInformation) error {
	r.note()
	return nil
}
func (r *recordingProvider) ValidateAuthorizationServerURL(context.Context, string, string) error {
	r.note()
	return nil
}
func (r *recordingProvider) State(context.Context) (string, error)   { r.note(); return "", nil }
func (r *recordingProvider) SaveState(context.Context, string) error { r.note(); return nil }
func (r *recordingProvider) StoredState(context.Context) (string, bool, error) {
	r.note()
	return "", false, nil
}
func (r *recordingProvider) ValidateResourceURL(context.Context, string, string) (string, error) {
	r.note()
	return "", nil
}

// A panic in a provider callback of a flight whose waiters were already
// released at the bound is reported through the transport's OnError (once): no
// request gets it any more.
func TestTransportAuthAbandonedFlightPanicIsReportedToOnError(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		e := newAuthFlightEnv()
		e.ignoreCtx = true
		close(e.gate)
		g := newGateEnv(e)
		g.blockSave = 1
		g.onSave = func(context.Context) error { panic("callback panic after the bound") }
		var mu sync.Mutex
		var reported []error
		e.ta.withOnError(func(err error) {
			mu.Lock()
			reported = append(reported, err)
			mu.Unlock()
		})
		first := make(chan authFlightOutcome, 1)
		e.join(t.Context(), first)
		synctest.Wait()
		<-g.entered
		time.Sleep(authFlightBound + time.Minute)
		synctest.Wait()
		<-first
		close(g.release) // the callback now panics
		synctest.Wait()
		mu.Lock()
		defer mu.Unlock()
		if len(reported) != 1 || !strings.Contains(reported[0].Error(), "callback panic after the bound") {
			t.Fatalf("OnError got %v, want the callback's panic once", reported)
		}
	})
}

type secretPanicError struct{}

func (secretPanicError) Error() string { panic("Error() panics SECRET-CALLER") }

// faultValues are the faults of a provider callback the report rule is tested
// with: panics of several values (one whose Error method panics too) and Goexit.
func faultValues() map[string]func() {
	return map[string]func(){
		"string": func() { panic("boom-string") },
		"error":  func() { panic(errors.New("boom-error")) },
		"nil":    func() { panic(nil) },
		"badErr": func() { panic(secretPanicError{}) },
		"goexit": func() { runtime.Goexit() },
		"struct": func() { panic(struct{ Token string }{"TOKEN-xyz"}) },
	}
}

// joinRecovering is e.join for a caller that may see the starter's re-panic.
func joinRecovering(e *authFlightEnv, ctx context.Context, out chan<- authFlightOutcome) {
	go func() {
		defer func() {
			if r := recover(); r != nil {
				out <- authFlightOutcome{"", errors.New("starter re-panicked")}
			}
		}()
		r, err := e.ta.authorizeOnce(ctx, nil, "")
		out <- authFlightOutcome{r, err}
	}()
}

// A flight that ends in a fault reports it to OnError exactly once IF AND ONLY
// IF no waiter received it: a waiter that left by ctx cancel (bound not passed)
// does not; a waiter that is still there gets it as its error and OnError is not
// called; two waiters, one cancelled and one present, give no report.
func TestTransportAuthFaultOfAFlightIsReportedIffNoWaiterReceivedIt(t *testing.T) {
	for name, fire := range faultValues() {
		for _, mode := range []string{"waiter cancelled", "waiter present", "two waiters one cancelled"} {
			t.Run(name+"/"+mode, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					e := newAuthFlightEnv()
					close(e.gate)
					g := newGateEnv(e)
					g.blockSave = 1
					g.onSave = func(context.Context) error { fire(); return nil }
					var mu sync.Mutex
					var reported []error
					e.ta.withOnError(func(err error) {
						mu.Lock()
						reported = append(reported, err)
						mu.Unlock()
					})
					ctxA, cancelA := context.WithCancel(t.Context())
					defer cancelA()
					a := make(chan authFlightOutcome, 1)
					joinRecovering(e, ctxA, a)
					synctest.Wait()
					<-g.entered
					var b chan authFlightOutcome
					if mode == "two waiters one cancelled" {
						b = make(chan authFlightOutcome, 1)
						joinRecovering(e, t.Context(), b)
						synctest.Wait()
					}
					if mode != "waiter present" {
						cancelA()
						synctest.Wait()
						if got := <-a; !errors.Is(got.err, context.Canceled) {
							t.Fatalf("the cancelled waiter = %q, %v", got.result, got.err)
						}
					}
					close(g.release) // the callback faults now
					synctest.Wait()
					want := 1
					switch mode {
					case "waiter present":
						want = 0
						if got := <-a; got.err == nil {
							t.Fatal("the waiter did not receive the fault")
						}
					case "two waiters one cancelled":
						want = 0
						if got := <-b; got.err == nil {
							t.Fatal("the remaining waiter did not receive the fault")
						}
					}
					mu.Lock()
					defer mu.Unlock()
					if len(reported) != want {
						t.Fatalf("OnError got %d reports (%v), want %d", len(reported), reported, want)
					}
					for _, r := range reported {
						// (the text of the caller's own panic value is part of the fault
						// text, as everywhere else in the SDK)
						if !strings.Contains(r.Error(), "OAuth") {
							t.Fatalf("report text = %q", r.Error())
						}
					}
				})
			})
		}
	}
}

// The waiter that leaves at the same instant the fault is published: exactly one
// of {the waiter got it, OnError got it}, in both orders.
func TestTransportAuthWaiterLeavingAtThePublishInstant(t *testing.T) {
	fault := &guard.Fault{What: "OAuth authorization", Kind: guard.Panic, Text: "x", Value: "x"}
	newFlight := func() (*transportAuth, *authFlight, *int) {
		reports := new(int)
		a := newTransportAuth(newFakeOAuthProvider(), "https://x.example/mcp", nil)
		f := &authFlight{a: a, done: make(chan struct{}), slotFree: make(chan struct{})}
		f.waiters = 1
		return a, f, reports
	}
	// the waiter leaves first, then the fault is published: reported once
	a, f, _ := newFlight()
	if a.leave(f) {
		t.Fatal("a waiter leaving before the publish was counted as having the result")
	}
	if unseen := a.finishFlight(f, "", errAuthFlowPanicked, fault); !unseen {
		t.Fatal("the fault reached nobody but was not reported")
	}
	// the fault is published first, then the waiter leaves: it has the result
	a, f, _ = newFlight()
	if unseen := a.finishFlight(f, "", errAuthFlowPanicked, fault); unseen {
		t.Fatal("a waiter was present at the publish but the fault was also reported")
	}
	if !a.leave(f) {
		t.Fatal("a waiter leaving after the publish was not given the result")
	}
}
