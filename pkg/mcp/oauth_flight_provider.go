package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"sync"
)

// This file is the ONE place where a transport's shared OAuth flow (see
// transportAuth.startFlight) reaches the caller's provider. The flow gets a
// *flightProvider instead of the raw provider; every method of the provider
// interfaces is wrapped here, so no callback can run unseen, and a method added
// to an interface later has to be added here too (TestFlightProviderRoutesEveryMethod).
//
// A flight has a tiny state, under its own mutex that is never held while
// caller code runs:
//   - abandoned: the SDK's flight bound passed. enterCallback refuses, the
//     wrapper returns errFlightAbandoned, and the flow ends;
//   - inCallback: callbacks of the flow running now.
// When the bound passes the waiters are released at once; the in-flight slot of
// the transport is freed only when no callback is running. A newer flight of
// the transport can therefore only start when no callback of an older flight is
// running or can ever start: callbacks of two flights of one transport never
// interleave, for every provider method. The SDK cannot interrupt caller code:
// a callback that never returns keeps the slot (later refreshes time out).

// errFlightAbandoned is what a provider method returns once the flow's flight
// was abandoned at the bound: the callback is not run.
var errFlightAbandoned = errors.New("mcp: OAuth flow abandoned at the flight bound")

// enterCallback registers a callback of the flight; it refuses once the flight
// is abandoned.
func (f *authFlight) enterCallback(ctx context.Context) error {
	f.smu.Lock()
	defer f.smu.Unlock()
	if f.abandoned {
		return errFlightAbandoned
	}
	if ctx != nil && errors.Is(context.Cause(ctx), errAuthFlightBound) {
		// the bound passed but the watcher has not marked the flight yet
		return errFlightAbandoned
	}
	f.inCallback++
	return nil
}

// exitCallback ends a callback; the last one of an abandoned flight frees the
// slot.
func (f *authFlight) exitCallback() {
	f.smu.Lock()
	f.inCallback--
	f.smu.Unlock()
	f.settle()
}

// flightProvider is the provider as the flight's flow sees it.
type flightProvider struct {
	inner OAuthClientProvider
	f     *authFlight
}

var _ OAuthClientProvider = (*flightProvider)(nil)

func (p *flightProvider) Tokens(ctx context.Context) (*OAuthTokens, error) {
	if err := p.f.enterCallback(ctx); err != nil {
		return nil, err
	}
	defer p.f.exitCallback()
	return p.inner.Tokens(ctx)
}

func (p *flightProvider) SaveTokens(ctx context.Context, tokens OAuthTokens) error {
	if err := p.f.enterCallback(ctx); err != nil {
		return err
	}
	defer p.f.exitCallback()
	return p.inner.SaveTokens(ctx, tokens)
}

func (p *flightProvider) RedirectToAuthorization(ctx context.Context, authorizationURL string) error {
	if err := p.f.enterCallback(ctx); err != nil {
		return err
	}
	defer p.f.exitCallback()
	return p.inner.RedirectToAuthorization(ctx, authorizationURL)
}

func (p *flightProvider) SaveCodeVerifier(ctx context.Context, codeVerifier string) error {
	if err := p.f.enterCallback(ctx); err != nil {
		return err
	}
	defer p.f.exitCallback()
	return p.inner.SaveCodeVerifier(ctx, codeVerifier)
}

func (p *flightProvider) CodeVerifier(ctx context.Context) (string, error) {
	if err := p.f.enterCallback(ctx); err != nil {
		return "", err
	}
	defer p.f.exitCallback()
	return p.inner.CodeVerifier(ctx)
}

// RedirectURL and ClientMetadata return no error: an abandoned flight gets the
// zero value (the flow ends at its next callback that can fail).
func (p *flightProvider) RedirectURL() string {
	if err := p.f.enterCallback(context.TODO()); err != nil {
		return ""
	}
	defer p.f.exitCallback()
	return p.inner.RedirectURL()
}

func (p *flightProvider) ClientMetadata() OAuthClientMetadata {
	if err := p.f.enterCallback(context.TODO()); err != nil {
		return OAuthClientMetadata{}
	}
	defer p.f.exitCallback()
	return p.inner.ClientMetadata()
}

func (p *flightProvider) ClientInformation(ctx context.Context) (*OAuthClientInformation, error) {
	if err := p.f.enterCallback(ctx); err != nil {
		return nil, err
	}
	defer p.f.exitCallback()
	return p.inner.ClientInformation(ctx)
}

// providerCap is p.(T) for the capability interfaces of the provider: for the
// flight's provider it asks the raw provider and returns the wrapped capability
// (nil, false when the provider does not have it, as before). THE optional-
// capability skip lives here: a provider that lacks a capability (invalidation,
// state, validators, stores, client authentication) has no rule configured, the
// flow skips that step exactly as the former p.(T) assertions did (TS parity: an
// optional method); a capability that exists is wrapped and called and its
// errors are returned; an interface not listed below is refused, never handed
// raw to the flow. The security-relevant optional capability is the state
// provider: without it the callback's CSRF state is not validated (as in TS);
// the others gate storage, reporting or validation hooks. (The fail-open lint does not see generic assertions, so no
// failopen.tsv row can describe this site.)
func providerCap[T any](p OAuthClientProvider) (T, bool) {
	var zero T
	fp, ok := p.(*flightProvider)
	if !ok {
		t, ok := p.(T)
		return t, ok
	}
	inner, ok := fp.inner.(T)
	if !ok {
		return zero, false
	}
	var wrapped any
	switch any(&zero).(type) {
	case *OAuthClientAuthenticator:
		wrapped = &flightAuthenticator{inner: any(inner).(OAuthClientAuthenticator), f: fp.f}
	case *OAuthCredentialInvalidator:
		wrapped = &flightInvalidator{inner: any(inner).(OAuthCredentialInvalidator), f: fp.f}
	case *OAuthTokenInvalidator:
		wrapped = &flightTokenInvalidator{inner: any(inner).(OAuthTokenInvalidator), f: fp.f}
	case *OAuthDynamicRegistrationReporter:
		wrapped = &flightReporter{inner: any(inner).(OAuthDynamicRegistrationReporter), f: fp.f}
	case *OAuthClientInformationSaver:
		wrapped = &flightInfoSaver{inner: any(inner).(OAuthClientInformationSaver), f: fp.f}
	case *OAuthAuthorizationServerInformationStore:
		wrapped = &flightASStore{inner: any(inner).(OAuthAuthorizationServerInformationStore), f: fp.f}
	case *OAuthAuthorizationServerURLValidator:
		wrapped = &flightASValidator{inner: any(inner).(OAuthAuthorizationServerURLValidator), f: fp.f}
	case *OAuthStateProvider:
		wrapped = &flightState{inner: any(inner).(OAuthStateProvider), f: fp.f}
	case *OAuthResourceURLValidator:
		wrapped = &flightResourceValidator{inner: any(inner).(OAuthResourceURLValidator), f: fp.f}
	default:
		// a capability this file does not know: refuse rather than hand the
		// raw callback to the flow
		return zero, false
	}
	return wrapped.(T), true
}

type flightAuthenticator struct {
	inner OAuthClientAuthenticator
	f     *authFlight
}

func (w *flightAuthenticator) AddClientAuthentication(ctx context.Context, headers http.Header, params url.Values, authorizationServerURL string, metadata *OAuthAuthorizationServerMetadata) error {
	if err := w.f.enterCallback(ctx); err != nil {
		return err
	}
	defer w.f.exitCallback()
	return w.inner.AddClientAuthentication(ctx, headers, params, authorizationServerURL, metadata)
}

type flightInvalidator struct {
	inner OAuthCredentialInvalidator
	f     *authFlight
}

func (w *flightInvalidator) InvalidateCredentials(ctx context.Context, scope OAuthCredentialInvalidationScope) error {
	if err := w.f.enterCallback(ctx); err != nil {
		return err
	}
	defer w.f.exitCallback()
	return w.inner.InvalidateCredentials(ctx, scope)
}

type flightTokenInvalidator struct {
	inner OAuthTokenInvalidator
	f     *authFlight
}

func (w *flightTokenInvalidator) InvalidateCredentialsForTokens(ctx context.Context, tokens OAuthTokens) error {
	if err := w.f.enterCallback(ctx); err != nil {
		return err
	}
	defer w.f.exitCallback()
	return w.inner.InvalidateCredentialsForTokens(ctx, tokens)
}

type flightReporter struct {
	inner OAuthDynamicRegistrationReporter
	f     *authFlight
}

func (w *flightReporter) IsClientInformationDynamicallyRegistered(ctx context.Context) (bool, error) {
	if err := w.f.enterCallback(ctx); err != nil {
		return false, err
	}
	defer w.f.exitCallback()
	return w.inner.IsClientInformationDynamicallyRegistered(ctx)
}

type flightInfoSaver struct {
	inner OAuthClientInformationSaver
	f     *authFlight
}

func (w *flightInfoSaver) SaveClientInformation(ctx context.Context, info OAuthClientInformation) error {
	if err := w.f.enterCallback(ctx); err != nil {
		return err
	}
	defer w.f.exitCallback()
	return w.inner.SaveClientInformation(ctx, info)
}

type flightASStore struct {
	inner OAuthAuthorizationServerInformationStore
	f     *authFlight
}

func (w *flightASStore) AuthorizationServerInformation(ctx context.Context) (*OAuthAuthorizationServerInformation, error) {
	if err := w.f.enterCallback(ctx); err != nil {
		return nil, err
	}
	defer w.f.exitCallback()
	return w.inner.AuthorizationServerInformation(ctx)
}

func (w *flightASStore) SaveAuthorizationServerInformation(ctx context.Context, info OAuthAuthorizationServerInformation) error {
	if err := w.f.enterCallback(ctx); err != nil {
		return err
	}
	defer w.f.exitCallback()
	return w.inner.SaveAuthorizationServerInformation(ctx, info)
}

type flightASValidator struct {
	inner OAuthAuthorizationServerURLValidator
	f     *authFlight
}

func (w *flightASValidator) ValidateAuthorizationServerURL(ctx context.Context, serverURL, authorizationServerURL string) error {
	if err := w.f.enterCallback(ctx); err != nil {
		return err
	}
	defer w.f.exitCallback()
	return w.inner.ValidateAuthorizationServerURL(ctx, serverURL, authorizationServerURL)
}

type flightState struct {
	inner OAuthStateProvider
	f     *authFlight
}

func (w *flightState) State(ctx context.Context) (string, error) {
	if err := w.f.enterCallback(ctx); err != nil {
		return "", err
	}
	defer w.f.exitCallback()
	return w.inner.State(ctx)
}

func (w *flightState) SaveState(ctx context.Context, state string) error {
	if err := w.f.enterCallback(ctx); err != nil {
		return err
	}
	defer w.f.exitCallback()
	return w.inner.SaveState(ctx, state)
}

func (w *flightState) StoredState(ctx context.Context) (string, bool, error) {
	if err := w.f.enterCallback(ctx); err != nil {
		return "", false, err
	}
	defer w.f.exitCallback()
	return w.inner.StoredState(ctx)
}

type flightResourceValidator struct {
	inner OAuthResourceURLValidator
	f     *authFlight
}

func (w *flightResourceValidator) ValidateResourceURL(ctx context.Context, defaultResource, resourceMetadataResource string) (string, error) {
	if err := w.f.enterCallback(ctx); err != nil {
		return "", err
	}
	defer w.f.exitCallback()
	return w.inner.ValidateResourceURL(ctx, defaultResource, resourceMetadataResource)
}

// authFlightState is the state of a flight (see the top of this file).
type authFlightState struct {
	smu        sync.Mutex
	abandoned  bool
	inCallback int
	flowEnded  bool
	slotFreed  bool
}
