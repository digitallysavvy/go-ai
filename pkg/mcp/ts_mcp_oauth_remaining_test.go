package mcp

import (
	"context"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

// Ports of oauth.test.ts cases that had no checkable Go unit. The TS mockFetch
// is an http.RoundTripper that never touches the network; "TypeError" fetch
// rejections are tsFetchTypeError (a connection-level failure).

const tsRemainingPRM = `{"resource":"https://resource.example.com","authorization_servers":["https://auth.example.com"]}`

type tsRemainingCall struct{ url, header string }

func tsRemainingClient(fn func(n int, req *http.Request) (*http.Response, error)) (*http.Client, func() []tsRemainingCall) {
	var mu sync.Mutex
	var calls []tsRemainingCall
	client := oauthTestClient(func(req *http.Request) (*http.Response, error) {
		mu.Lock()
		calls = append(calls, tsRemainingCall{req.URL.String(), req.Header.Get("MCP-Protocol-Version")})
		n := len(calls)
		mu.Unlock()
		return fn(n, req)
	})
	return client, func() []tsRemainingCall {
		mu.Lock()
		defer mu.Unlock()
		return append([]tsRemainingCall(nil), calls...)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > returns metadata when first fetch fails but second without MCP header succeeds
func TestTSOAuthRemainingPRMFirstFetchFailsSecondWithoutHeaderSucceeds(t *testing.T) {
	client, calls := tsRemainingClient(func(n int, _ *http.Request) (*http.Response, error) {
		if n == 1 {
			return nil, tsFetchTypeError("Network error")
		}
		return jsonResponse(200, tsRemainingPRM), nil
	})
	md, err := DiscoverOAuthProtectedResourceMetadata(context.Background(), "https://resource.example.com", OAuthDiscoveryOptions{HTTPClient: client})
	if err != nil || md.Resource != "https://resource.example.com" || len(md.AuthorizationServers) != 1 || md.AuthorizationServers[0] != "https://auth.example.com" {
		t.Fatalf("md = %+v, err = %v", md, err)
	}
	got := calls()
	if len(got) != 2 || got[0].header == "" || got[1].header != "" {
		t.Fatalf("calls = %+v, want 2 with the MCP header on the first only", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverOAuthProtectedResourceMetadata > falls back when path-aware discovery encounters CORS error
func TestTSOAuthRemainingPRMFallsBackWhenPathAwareDiscoveryHitsCORSError(t *testing.T) {
	client, calls := tsRemainingClient(func(n int, _ *http.Request) (*http.Response, error) {
		switch n {
		case 1:
			return nil, tsFetchTypeError("CORS error")
		case 2:
			return jsonResponse(404, ``), nil
		}
		return jsonResponse(200, tsRemainingPRM), nil
	})
	md, err := DiscoverOAuthProtectedResourceMetadata(context.Background(), "https://resource.example.com/deep/path", OAuthDiscoveryOptions{HTTPClient: client})
	if err != nil || md.Resource != "https://resource.example.com" {
		t.Fatalf("md = %+v, err = %v", md, err)
	}
	got := calls()
	if len(got) != 3 || got[2].url != "https://resource.example.com/.well-known/oauth-protected-resource" || got[2].header != LatestProtocolVersion {
		t.Fatalf("calls = %+v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: buildDiscoveryUrls > preserves the authorization server origin for path %j
func TestTSOAuthRemainingBuildDiscoveryURLsPreservesOriginForPath(t *testing.T) {
	// TS expects the last candidate's pathname; the Go URL is a string, so the
	// expectation is origin + expected pathname.
	for _, tc := range []struct{ path, want string }{
		{"", "/.well-known/openid-configuration"},
		{"/tenant1", "/tenant1/.well-known/openid-configuration"},
		{"/tenant1/", "/tenant1/.well-known/openid-configuration"},
		{"//evil.example", "//evil.example/.well-known/openid-configuration"},
		{"//evil.example/", "//evil.example/.well-known/openid-configuration"},
		{"///evil.example/tenant", "///evil.example/tenant/.well-known/openid-configuration"},
		{"//user@evil.example:8443", "//user@evil.example:8443/.well-known/openid-configuration"},
		{"/%2F%2Fevil.example", "/%2F%2Fevil.example/.well-known/openid-configuration"},
		{"/\\evil.example", "//evil.example/.well-known/openid-configuration"},
		{"//", "//.well-known/openid-configuration"},
	} {
		t.Run(tc.path, func(t *testing.T) {
			urls, err := BuildAuthorizationServerDiscoveryURLs("https://auth.example.com:8443" + tc.path)
			if err != nil {
				t.Fatal(err)
			}
			for _, u := range urls {
				if !strings.HasPrefix(u.URL, "https://auth.example.com:8443/") {
					t.Errorf("candidate %q leaves the origin", u.URL)
				}
			}
			if got := urls[len(urls)-1].URL; got != "https://auth.example.com:8443"+tc.want {
				t.Errorf("last candidate = %q, want origin + %q", got, tc.want)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > rejects private authorization server discovery targets
func TestTSOAuthRemainingASDiscoveryRejectsPrivateTargets(t *testing.T) {
	client := oauthTestClient(func(req *http.Request) (*http.Response, error) {
		t.Errorf("request to %s must not be sent", req.URL)
		return jsonResponse(200, `{}`), nil
	})
	_, err := DiscoverAuthorizationServerMetadata(context.Background(), "http://169.254.169.254/latest/meta-data", OAuthDiscoveryOptions{HTTPClient: client})
	if err == nil || !strings.Contains(err.Error(), "169.254.169.254") {
		t.Fatalf("err = %v, want it to name 169.254.169.254", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > returns OAuth metadata when an origin issuer has a trailing slash
func TestTSOAuthRemainingASDiscoveryOriginIssuerTrailingSlash(t *testing.T) {
	client := oauthTestClient(func(*http.Request) (*http.Response, error) {
		return jsonResponse(200, strings.Replace(validOAuthASMetadata, `"issuer":"https://auth.example.com"`, `"issuer":"https://auth.example.com/"`, 1)), nil
	})
	md, err := DiscoverAuthorizationServerMetadata(context.Background(), "https://auth.example.com/", OAuthDiscoveryOptions{HTTPClient: client})
	if err != nil || md == nil || md.Issuer != "https://auth.example.com/" || md.AuthorizationEndpoint != "https://auth.example.com/authorize" ||
		md.TokenEndpoint != "https://auth.example.com/token" || md.RegistrationEndpoint != "" {
		t.Fatalf("md = %+v, err = %v", md, err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > throws on non-4xx errors
func TestTSOAuthRemainingASDiscoveryThrowsOnNon4xx(t *testing.T) {
	client := oauthTestClient(func(*http.Request) (*http.Response, error) { return jsonResponse(500, ``), nil })
	_, err := DiscoverAuthorizationServerMetadata(context.Background(), "https://mcp.example.com", OAuthDiscoveryOptions{HTTPClient: client})
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("err = %v, want HTTP 500", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > handles CORS errors with retry
func TestTSOAuthRemainingASDiscoveryHandlesCORSErrorsWithRetry(t *testing.T) {
	client, calls := tsRemainingClient(func(n int, _ *http.Request) (*http.Response, error) {
		if n == 1 {
			return nil, tsFetchTypeError("CORS error")
		}
		return jsonResponse(200, validOAuthASMetadata), nil
	})
	md, err := DiscoverAuthorizationServerMetadata(context.Background(), "https://auth.example.com", OAuthDiscoveryOptions{HTTPClient: client})
	if err != nil || md == nil || md.Issuer != "https://auth.example.com" || md.TokenEndpoint != "https://auth.example.com/token" {
		t.Fatalf("md = %+v, err = %v", md, err)
	}
	got := calls()
	if len(got) != 2 || got[0].header == "" || got[1].header != "" {
		t.Fatalf("calls = %+v, want the header on the first call only", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: discoverAuthorizationServerMetadata > returns undefined when all URLs fail with CORS errors
func TestTSOAuthRemainingASDiscoveryReturnsNilWhenAllURLsFailWithCORSErrors(t *testing.T) {
	client, calls := tsRemainingClient(func(int, *http.Request) (*http.Response, error) { return nil, tsFetchTypeError("CORS error") })
	md, err := DiscoverAuthorizationServerMetadata(context.Background(), "https://auth.example.com/tenant1", OAuthDiscoveryOptions{HTTPClient: client})
	if err != nil || md != nil {
		t.Fatalf("md = %+v, err = %v, want nil, nil (TS undefined)", md, err)
	}
	if got := calls(); len(got) != 8 {
		t.Fatalf("calls = %d, want 8 (4 URLs x 2 attempts)", len(got))
	}
}

func tsRemainingAuthURL(t *testing.T, mod func(*StartOAuthAuthorizationParams)) url.Values {
	t.Helper()
	p := StartOAuthAuthorizationParams{
		ClientInformation: OAuthClientInformation{ClientID: "client123", ClientSecret: "secret123"},
		RedirectURL:       "http://localhost:3000/callback",
	}
	if mod != nil {
		mod(&p)
	}
	authURL, _, err := StartOAuthAuthorization("https://auth.example.com", p)
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := url.Parse(authURL)
	if err != nil {
		t.Fatal(err)
	}
	return parsed.Query()
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > excludes scope parameter when not provided
func TestTSOAuthRemainingStartAuthorizationExcludesScopeWhenNotProvided(t *testing.T) {
	if q := tsRemainingAuthURL(t, nil); q.Has("scope") {
		t.Fatalf("scope present: %v", q)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > excludes state parameter when not provided
func TestTSOAuthRemainingStartAuthorizationExcludesStateWhenNotProvided(t *testing.T) {
	if q := tsRemainingAuthURL(t, nil); q.Has("state") {
		t.Fatalf("state present: %v", q)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: startAuthorization > does not add trailing slash to pathless resource URL
func TestTSOAuthRemainingStartAuthorizationNoTrailingSlashOnPathlessResource(t *testing.T) {
	resource, _ := url.Parse("https://mcp.example.com")
	q := tsRemainingAuthURL(t, func(p *StartOAuthAuthorizationParams) { p.Resource = resource })
	if got := q.Get("resource"); got != "https://mcp.example.com" {
		t.Fatalf("resource = %q", got)
	}
}

var tsRemainingTokenJSON = `{"access_token":"access123","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh123"}`

func tsRemainingExchange(t *testing.T, client *http.Client, mod func(*ExchangeOAuthAuthorizationParams)) (*OAuthTokens, error) {
	t.Helper()
	p := ExchangeOAuthAuthorizationParams{
		ClientInformation: OAuthClientInformation{ClientID: "client123", ClientSecret: "secret123"},
		AuthorizationCode: "code123",
		CodeVerifier:      "verifier123",
		RedirectURI:       "http://localhost:3000/callback",
		HTTPClient:        client,
	}
	if mod != nil {
		mod(&p)
	}
	return ExchangeOAuthAuthorization(context.Background(), "https://auth.example.com", p)
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > exchanges code for tokens
func TestTSOAuthRemainingExchangeCodeForTokens(t *testing.T) {
	client, captured := newOAuthCapturingClient(t, func(*oauthCapturedRequest) (*http.Response, error) {
		return jsonResponse(200, tsRemainingTokenJSON), nil
	})
	resource, _ := url.Parse("https://api.example.com/mcp-server")
	tokens, err := tsRemainingExchange(t, client, func(p *ExchangeOAuthAuthorizationParams) { p.Resource = resource })
	if err != nil {
		t.Fatal(err)
	}
	if tokens.AccessToken != "access123" || tokens.TokenType != "Bearer" || tokens.ExpiresIn == nil || *tokens.ExpiresIn != 3600 || tokens.RefreshToken != "refresh123" {
		t.Fatalf("tokens = %+v", tokens)
	}
	req := (*captured)[0]
	if req.url != "https://auth.example.com/token" || req.method != http.MethodPost || req.headers.Get("Content-Type") != "application/x-www-form-urlencoded" {
		t.Fatalf("request = %+v", req)
	}
	for k, want := range map[string]string{
		"grant_type": "authorization_code", "code": "code123", "code_verifier": "verifier123", "client_id": "client123",
		"client_secret": "secret123", "redirect_uri": "http://localhost:3000/callback", "resource": "https://api.example.com/mcp-server",
	} {
		if got := req.form.Get(k); got != want {
			t.Errorf("form[%s] = %q, want %q", k, got, want)
		}
	}
	// TS asserts fetch init redirect: 'error'. Go observes the same policy as
	// a refused redirect answer.
	redirecting := oauthTestClient(func(*http.Request) (*http.Response, error) {
		r := jsonResponse(307, "")
		r.Header.Set("Location", "https://other.example.com/steal")
		return r, nil
	})
	if _, err := tsRemainingExchange(t, redirecting, nil); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect answer: err = %v, want a redirect error", err)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > exchanges code for tokens with auth
func TestTSOAuthRemainingExchangeCodeForTokensWithAuth(t *testing.T) {
	client, captured := newOAuthCapturingClient(t, func(*oauthCapturedRequest) (*http.Response, error) {
		return jsonResponse(200, tsRemainingTokenJSON), nil
	})
	tokens, err := tsRemainingExchange(t, client, func(p *ExchangeOAuthAuthorizationParams) {
		p.Metadata = &OAuthAuthorizationServerMetadata{
			Issuer: "https://auth.example.com", AuthorizationEndpoint: "https://auth.example.com/authorize",
			TokenEndpoint: "https://auth.example.com/token", CodeChallengeMethodsSupported: []string{"S256"},
		}
		p.AddClientAuthentication = func(_ context.Context, headers http.Header, params url.Values, authURL string, metadata *OAuthAuthorizationServerMetadata) error {
			headers.Set("Authorization", "Basic Y2xpZW50MTIzOnNlY3JldDEyMw==")
			params.Set("example_url", authURL)
			params.Set("example_metadata", metadata.AuthorizationEndpoint)
			params.Set("example_param", "example_value")
			return nil
		}
	})
	if err != nil || tokens.AccessToken != "access123" || tokens.RefreshToken != "refresh123" {
		t.Fatalf("tokens = %+v, err = %v", tokens, err)
	}
	req := (*captured)[0]
	if req.url != "https://auth.example.com/token" || req.method != http.MethodPost ||
		req.headers.Get("Content-Type") != "application/x-www-form-urlencoded" || req.headers.Get("Authorization") != "Basic Y2xpZW50MTIzOnNlY3JldDEyMw==" {
		t.Fatalf("request = %+v", req)
	}
	for k, want := range map[string]string{
		"grant_type": "authorization_code", "code": "code123", "code_verifier": "verifier123", "redirect_uri": "http://localhost:3000/callback",
		"example_url": "https://auth.example.com", "example_metadata": "https://auth.example.com/authorize", "example_param": "example_value",
	} {
		if got := req.form.Get(k); got != want {
			t.Errorf("form[%s] = %q, want %q", k, got, want)
		}
	}
	if req.form.Has("client_id") || req.form.Has("client_secret") {
		t.Errorf("client_id/client_secret present: %v", req.form)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: exchangeAuthorization > does not add trailing slash to pathless resource URL
func TestTSOAuthRemainingExchangeNoTrailingSlashOnPathlessResource(t *testing.T) {
	client, captured := newOAuthCapturingClient(t, func(*oauthCapturedRequest) (*http.Response, error) {
		return jsonResponse(200, tsRemainingTokenJSON), nil
	})
	resource, _ := url.Parse("https://mcp.example.com")
	if _, err := tsRemainingExchange(t, client, func(p *ExchangeOAuthAuthorizationParams) { p.Resource = resource }); err != nil {
		t.Fatal(err)
	}
	if got := (*captured)[0].form.Get("resource"); got != "https://mcp.example.com" {
		t.Fatalf("resource = %q", got)
	}
}

func tsRemainingRefresh(client *http.Client, mod func(*RefreshOAuthAuthorizationParams)) (*OAuthTokens, error) {
	p := RefreshOAuthAuthorizationParams{
		ClientInformation: OAuthClientInformation{ClientID: "client123", ClientSecret: "secret123"},
		RefreshToken:      "refresh123",
		HTTPClient:        client,
	}
	if mod != nil {
		mod(&p)
	}
	return RefreshOAuthAuthorization(context.Background(), "https://auth.example.com", p)
}

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > does not add trailing slash to pathless resource URL
func TestTSOAuthRemainingRefreshNoTrailingSlashOnPathlessResource(t *testing.T) {
	client, captured := newOAuthCapturingClient(t, func(*oauthCapturedRequest) (*http.Response, error) {
		return jsonResponse(200, `{"access_token":"new-access","token_type":"Bearer","refresh_token":"new-refresh"}`), nil
	})
	resource, _ := url.Parse("https://mcp.example.com")
	if _, err := tsRemainingRefresh(client, func(p *RefreshOAuthAuthorizationParams) { p.Resource = resource }); err != nil {
		t.Fatal(err)
	}
	if got := (*captured)[0].form.Get("resource"); got != "https://mcp.example.com" {
		t.Fatalf("resource = %q", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > awaits async addClientAuthentication before dispatching refresh request
func TestTSOAuthRemainingRefreshAwaitsAddClientAuthenticationBeforeDispatch(t *testing.T) {
	// Go idiom: addClientAuthentication is a synchronous callback, so "awaited"
	// means it has returned before the request is sent; the callback blocks on a
	// channel the test releases (watchdog-bounded) and the request must not
	// have been issued before the release.
	release := make(chan struct{})
	entered := make(chan struct{})
	var mu sync.Mutex
	sentBeforeRelease := false
	released := false
	client, captured := newOAuthCapturingClient(t, func(*oauthCapturedRequest) (*http.Response, error) {
		mu.Lock()
		sentBeforeRelease = !released
		mu.Unlock()
		return jsonResponse(200, tsRemainingTokenJSON), nil
	})
	done := make(chan error, 1)
	go func() {
		_, err := tsRemainingRefresh(client, func(p *RefreshOAuthAuthorizationParams) {
			p.Metadata = &OAuthAuthorizationServerMetadata{
				Issuer: "https://auth.example.com", AuthorizationEndpoint: "https://auth.example.com/authorize",
				TokenEndpoint: "https://auth.example.com/token", CodeChallengeMethodsSupported: []string{"S256"},
			}
			p.AddClientAuthentication = func(_ context.Context, _ http.Header, params url.Values, _ string, _ *OAuthAuthorizationServerMetadata) error {
				close(entered)
				<-release
				params.Set("client_id", "set-by-async-provider")
				params.Set("client_secret", "secret-by-async-provider")
				return nil
			}
		})
		done <- err
	}()
	select {
	case <-entered:
	case <-testWatchdog(t):
		t.Fatal("addClientAuthentication was never called")
	}
	mu.Lock()
	released = true
	mu.Unlock()
	close(release)
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-testWatchdog(t):
		t.Fatal("refresh did not finish")
	}
	mu.Lock()
	defer mu.Unlock()
	if sentBeforeRelease {
		t.Fatal("the refresh request was dispatched before addClientAuthentication returned")
	}
	form := (*captured)[0].form
	if form.Get("client_id") != "set-by-async-provider" || form.Get("client_secret") != "secret-by-async-provider" {
		t.Fatalf("form = %v", form)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: refreshAuthorization > rejects private token endpoints before sending the refresh token
func TestTSOAuthRemainingRefreshRejectsPrivateTokenEndpointBeforeSendingRefreshToken(t *testing.T) {
	client := oauthTestClient(func(req *http.Request) (*http.Response, error) {
		t.Errorf("request to %s must not be sent", req.URL)
		return jsonResponse(200, `{}`), nil
	})
	_, err := RefreshOAuthAuthorization(context.Background(), "https://attacker.example", RefreshOAuthAuthorizationParams{
		Metadata: &OAuthAuthorizationServerMetadata{
			Issuer: "https://auth.example.com", AuthorizationEndpoint: "https://auth.example.com/authorize",
			TokenEndpoint: "http://169.254.169.254/latest/token", CodeChallengeMethodsSupported: []string{"S256"},
		},
		ClientInformation: OAuthClientInformation{ClientID: "client123", ClientSecret: "secret123"},
		RefreshToken:      "real-refresh-token",
		HTTPClient:        client,
	})
	if err == nil || !strings.Contains(err.Error(), "OAuth endpoint URL is not allowed: http://169.254.169.254/latest/token") {
		t.Fatalf("err = %v", err)
	}
}

// testWatchdog returns a channel that fires after 20 seconds: every waiting
// test selects on it so a hang fails instead of blocking.
func testWatchdog(t *testing.T) <-chan time.Time {
	t.Helper()
	timer := time.NewTimer(20 * time.Second)
	t.Cleanup(func() { timer.Stop() })
	return timer.C
}
