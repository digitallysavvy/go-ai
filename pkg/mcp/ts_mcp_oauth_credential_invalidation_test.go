package mcp

import (
	"context"
	"io"
	"net/http"
	"net/url"
	"reflect"
	"sync"
	"testing"
)

const tsInvServerURL = "https://auth.example.com/mcp"

func tsInvOldTokens() OAuthTokens {
	return OAuthTokens{
		AccessToken: "old-access", RefreshToken: "old-refresh", TokenType: "Bearer",
		AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token",
	}
}

func tsInvNewTokens() OAuthTokens {
	t := tsInvOldTokens()
	t.AccessToken, t.RefreshToken = "new-access", "new-refresh"
	return t
}

// tsInvProvider wraps the shared-store provider of
// oauth_credential_invalidation_test.go and counts SaveTokens.
type tsInvProvider struct {
	*concurrentInvalidationOAuthProvider
	onSave func()
	saves  int
}

func (p *tsInvProvider) SaveTokens(ctx context.Context, tokens OAuthTokens) error {
	p.mu.Lock()
	p.saves++
	p.mu.Unlock()
	if err := p.concurrentInvalidationOAuthProvider.SaveTokens(ctx, tokens); err != nil {
		return err
	}
	if p.onSave != nil {
		p.onSave()
	}
	return nil
}

var tsInvAS = OAuthAuthorizationServerInformation{AuthorizationServerURL: "https://auth.example.com", TokenEndpoint: "https://auth.example.com/token"}

func (p *tsInvProvider) AuthorizationServerInformation(context.Context) (*OAuthAuthorizationServerInformation, error) {
	info := tsInvAS
	return &info, nil
}

func (p *tsInvProvider) SaveAuthorizationServerInformation(context.Context, OAuthAuthorizationServerInformation) error {
	return nil
}

func tsInvProviderFor(store *sharedOAuthTokenStore) *tsInvProvider {
	return &tsInvProvider{concurrentInvalidationOAuthProvider: &concurrentInvalidationOAuthProvider{store: store, clientInfo: &OAuthClientInformation{ClientID: "shared-client"}}}
}

func tsInvStore(tokens *OAuthTokens) *sharedOAuthTokenStore {
	return &sharedOAuthTokenStore{tokens: tokens}
}

func tsTokensPtr(t OAuthTokens) *OAuthTokens { return &t }

// tsInvClient serves the discovery documents and hands token requests to handle.
func tsInvClient(t *testing.T, handle func(form url.Values) *http.Response) *http.Client {
	t.Helper()
	return oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
		"/.well-known/oauth-protected-resource": func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"resource":"`+tsInvServerURL+`","authorization_servers":["https://auth.example.com"]}`), nil
		},
		"/.well-known/oauth-authorization-server": func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, oauthFlowASMetadataJSON), nil
		},
		"/token": func(req *http.Request) (*http.Response, error) {
			b, _ := io.ReadAll(req.Body)
			form, _ := url.ParseQuery(string(b))
			return handle(form), nil
		},
	})
}

func tsInvInvalidGrant() *http.Response { return jsonResponse(400, `{"error":"invalid_grant"}`) }

// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > preserves a concurrent refresh winner in shared storage and retries its tokens
func TestTSOAuthInvalidationPreservesConcurrentRefreshWinner(t *testing.T) {
	store := tsInvStore(tsTokensPtr(tsInvOldTokens()))
	first, second := tsInvProviderFor(store), tsInvProviderFor(store)
	bothRefreshing := make(chan struct{})
	winnerSaved := make(chan struct{})
	var savedOnce sync.Once
	for _, p := range []*tsInvProvider{first, second} {
		p.onSave = func() { savedOnce.Do(func() { close(winnerSaved) }) }
	}
	var mu sync.Mutex
	oldRefreshes := 0
	var refreshTokens []string
	client := tsInvClient(t, func(form url.Values) *http.Response {
		rt := form.Get("refresh_token")
		mu.Lock()
		refreshTokens = append(refreshTokens, rt)
		attempt := 0
		if rt == "old-refresh" {
			oldRefreshes++
			attempt = oldRefreshes
		}
		mu.Unlock()
		if rt == "old-refresh" {
			if attempt == 2 {
				close(bothRefreshing)
			}
			<-bothRefreshing
			if attempt == 2 {
				<-winnerSaved
				return tsInvInvalidGrant()
			}
		}
		return jsonResponse(200, `{"access_token":"new-access","refresh_token":"new-refresh","token_type":"Bearer"}`)
	})
	results := make([]AuthResult, 2)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i, p := range []*tsInvProvider{first, second} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], errs[i] = Auth(t.Context(), p, AuthOptions{ServerURL: tsInvServerURL, HTTPClient: client})
		}()
	}
	wg.Wait()
	if errs[0] != nil || errs[1] != nil || results[0] != AuthResultAuthorized || results[1] != AuthResultAuthorized {
		t.Fatalf("results = %v, errs = %v", results, errs)
	}
	if store.tokens == nil || store.tokens.AccessToken != "new-access" || store.tokens.RefreshToken != "new-refresh" {
		t.Fatalf("store = %#v", store.tokens)
	}
	mu.Lock()
	sorted := append([]string(nil), refreshTokens...)
	mu.Unlock()
	if !reflect.DeepEqual(sorted, []string{"old-refresh", "old-refresh", "new-refresh"}) {
		t.Fatalf("refresh tokens = %v", sorted)
	}
	var invalidated []OAuthTokens
	for _, p := range []*tsInvProvider{first, second} {
		invalidated = append(invalidated, p.invalidateForTokens...)
		if len(p.redirectedTo) != 0 {
			t.Fatal("a provider was sent to authorization")
		}
	}
	if len(invalidated) != 1 || invalidated[0].AccessToken != "old-access" || invalidated[0].RefreshToken != "old-refresh" {
		t.Fatalf("invalidations = %#v", invalidated)
	}
}

// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > deletes a rejected generation that is still stored and starts authorization
func TestTSOAuthInvalidationDeletesRejectedGenerationAndStartsAuthorization(t *testing.T) {
	store := tsInvStore(tsTokensPtr(tsInvOldTokens()))
	p := tsInvProviderFor(store)
	calls := 0
	client := tsInvClient(t, func(url.Values) *http.Response { calls++; return tsInvInvalidGrant() })
	// A dynamic client registration endpoint is needed to start authorization.
	res, err := Auth(t.Context(), p, AuthOptions{ServerURL: tsInvServerURL, HTTPClient: client})
	if err != nil || res != AuthResultRedirect {
		t.Fatalf("Auth = %v, %v; want REDIRECT", res, err)
	}
	if store.tokens != nil || calls != 1 {
		t.Fatalf("store = %#v, token requests = %d", store.tokens, calls)
	}
	if len(p.invalidateForTokens) != 1 || p.invalidateForTokens[0].AccessToken != "old-access" || p.invalidateForTokens[0].RefreshToken != "old-refresh" {
		t.Fatalf("invalidations = %#v", p.invalidateForTokens)
	}
	if len(p.invalidateCalls) != 0 {
		t.Fatalf("unconditional invalidations = %v", p.invalidateCalls)
	}
	if len(p.redirectedTo) != 1 {
		t.Fatalf("redirects = %v", p.redirectedTo)
	}
}

// tsLegacyInvalidationProvider hides InvalidateCredentialsForTokens: only the
// scope-only InvalidateCredentials is visible (a provider written before the
// invalidation context existed).
type tsLegacyInvalidationProvider struct {
	OAuthClientProvider
	inner *concurrentInvalidationOAuthProvider
}

func (p tsLegacyInvalidationProvider) AuthorizationServerInformation(context.Context) (*OAuthAuthorizationServerInformation, error) {
	info := tsInvAS
	return &info, nil
}

func (p tsLegacyInvalidationProvider) SaveAuthorizationServerInformation(context.Context, OAuthAuthorizationServerInformation) error {
	return nil
}

func (p tsLegacyInvalidationProvider) InvalidateCredentials(ctx context.Context, scope OAuthCredentialInvalidationScope) error {
	return p.inner.InvalidateCredentials(ctx, scope)
}

// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > supports legacy providers that ignore the invalidation context
func TestTSOAuthInvalidationSupportsLegacyProviders(t *testing.T) {
	store := tsInvStore(tsTokensPtr(tsInvOldTokens()))
	inner := tsInvProviderFor(store).concurrentInvalidationOAuthProvider
	p := tsLegacyInvalidationProvider{OAuthClientProvider: inner, inner: inner}
	client := tsInvClient(t, func(url.Values) *http.Response { return tsInvInvalidGrant() })
	res, err := Auth(t.Context(), p, AuthOptions{ServerURL: tsInvServerURL, HTTPClient: client})
	if err != nil || res != AuthResultRedirect {
		t.Fatalf("Auth = %v, %v; want REDIRECT", res, err)
	}
	if store.tokens != nil {
		t.Fatalf("store = %#v, want the tokens deleted", store.tokens)
	}
	if !reflect.DeepEqual(inner.invalidateCalls, []OAuthCredentialInvalidationScope{OAuthInvalidateTokens}) {
		t.Fatalf("invalidate calls = %v", inner.invalidateCalls)
	}
}

// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > preserves $name credentials when an authorization code is rejected
func TestTSOAuthInvalidationPreservesCredentialsWhenAuthorizationCodeRejected(t *testing.T) {
	for _, tc := range []struct {
		name   string
		tokens *OAuthTokens
	}{
		{"existing", tsTokensPtr(tsInvOldTokens())},
		{"newer", tsTokensPtr(tsInvNewTokens())},
		{"absent", nil},
	} {
		// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > preserves existing credentials when an authorization code is rejected
		// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > preserves newer credentials when an authorization code is rejected
		// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > preserves absent credentials when an authorization code is rejected
		t.Run("preserves "+tc.name+" credentials when an authorization code is rejected", func(t *testing.T) {
			store := tsInvStore(tc.tokens)
			p := tsInvProviderFor(store)
			var forms []url.Values
			client := tsInvClient(t, func(form url.Values) *http.Response { forms = append(forms, form); return tsInvInvalidGrant() })
			_, err := Auth(t.Context(), p, AuthOptions{ServerURL: tsInvServerURL, HasAuthorizationCode: true, AuthorizationCode: "rejected-code", HTTPClient: client})
			if !IsInvalidGrantError(err) {
				t.Fatalf("err = %v (%T), want an invalid_grant error", err, err)
			}
			if store.tokens != tc.tokens {
				t.Fatalf("store = %#v, want the stored tokens untouched (%#v)", store.tokens, tc.tokens)
			}
			if len(p.invalidateForTokens)+len(p.invalidateCalls) != 0 || p.saves != 0 || len(p.redirectedTo) != 0 {
				t.Fatalf("invalidations %v/%v, saves %d, redirects %v", p.invalidateForTokens, p.invalidateCalls, p.saves, p.redirectedTo)
			}
			if len(forms) != 1 || forms[0].Get("grant_type") != "authorization_code" {
				t.Fatalf("token requests = %v", forms)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth-credential-invalidation.test.ts :: OAuth credential invalidation > preserves tokens saved while an authorization-code exchange is in flight
func TestTSOAuthInvalidationPreservesTokensSavedDuringCodeExchange(t *testing.T) {
	store := tsInvStore(tsTokensPtr(tsInvOldTokens()))
	p := tsInvProviderFor(store)
	calls := 0
	client := tsInvClient(t, func(url.Values) *http.Response {
		calls++
		store.mu.Lock()
		store.tokens = tsTokensPtr(tsInvNewTokens())
		store.mu.Unlock()
		return tsInvInvalidGrant()
	})
	_, err := Auth(t.Context(), p, AuthOptions{ServerURL: tsInvServerURL, HasAuthorizationCode: true, AuthorizationCode: "rejected-code", HTTPClient: client})
	if !IsInvalidGrantError(err) {
		t.Fatalf("err = %v", err)
	}
	if store.tokens == nil || *store.tokens != tsInvNewTokens() {
		t.Fatalf("store = %#v, want the tokens saved during the exchange", store.tokens)
	}
	if len(p.invalidateForTokens)+len(p.invalidateCalls) != 0 || calls != 1 {
		t.Fatalf("invalidations %v/%v, token requests %d", p.invalidateForTokens, p.invalidateCalls, calls)
	}
}
