package mcp

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"testing"
)

// tsClientErrorFlow serves the discovery documents and answers every token
// request with a 401 of the given OAuth error code; registrations are counted.
func tsClientErrorFlow(t *testing.T, errorCode string) (*http.Client, func() (tokenRequests, registrations int)) {
	t.Helper()
	var mu sync.Mutex
	tokens, regs := 0, 0
	client := oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
		"/.well-known/oauth-protected-resource": func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["https://auth.example.com"]}`), nil
		},
		"/.well-known/oauth-authorization-server": func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, oauthFlowASMetadataJSON), nil
		},
		"/token": func(*http.Request) (*http.Response, error) {
			mu.Lock()
			tokens++
			mu.Unlock()
			return jsonResponse(401, `{"error":"`+errorCode+`","error_description":"Client authentication failed"}`), nil
		},
		"/register": func(*http.Request) (*http.Response, error) {
			mu.Lock()
			regs++
			mu.Unlock()
			return jsonResponse(200, `{"client_id":"new-client","redirect_uris":["https://app.example.com/callback"]}`), nil
		},
	})
	return client, func() (int, int) { mu.Lock(); defer mu.Unlock(); return tokens, regs }
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > preserves a pre-registered client when code exchange returns $errorCode
func TestTSOAuthAuthPreservesPreRegisteredClientWhenCodeExchangeReturnsClientError(t *testing.T) {
	for _, tc := range []struct {
		code string
		is   func(error) bool
	}{
		{"invalid_client", IsInvalidClientError},
		{"unauthorized_client", IsUnauthorizedClientError},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > preserves a pre-registered client when code exchange returns invalid_client
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > preserves a pre-registered client when code exchange returns unauthorized_client
		t.Run("preserves a pre-registered client when code exchange returns "+tc.code, func(t *testing.T) {
			client, counts := tsClientErrorFlow(t, tc.code)
			provider := newFakeOAuthProvider()
			info := &OAuthClientInformation{ClientID: "pre-registered-client", ClientSecret: "invalid-secret"}
			provider.clientInfo = info
			provider.asInfo = &OAuthAuthorizationServerInformation{AuthorizationServerURL: "https://auth.example.com", TokenEndpoint: "https://auth.example.com/token"}
			provider.codeVerifier = "test-verifier"
			_, err := Auth(context.Background(), provider, AuthOptions{
				ServerURL: "https://api.example.com/mcp-server", HasAuthorizationCode: true, AuthorizationCode: "auth-code", HTTPClient: client,
			})
			if !tc.is(err) {
				t.Fatalf("err = %v, want the %s error", err, tc.code)
			}
			if len(provider.invalidatedLog) != 0 {
				t.Fatalf("credentials were invalidated: %v", provider.invalidatedLog)
			}
			if provider.clientInfo != info {
				t.Fatalf("client information replaced: %#v", provider.clientInfo)
			}
			if tokens, _ := counts(); tokens != 1 {
				t.Fatalf("token requests = %d, want 1", tokens)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > preserves a full-shaped pre-registered client when token refresh returns $errorCode
func TestTSOAuthAuthPreservesFullShapedPreRegisteredClientWhenRefreshReturnsClientError(t *testing.T) {
	for _, tc := range []struct {
		code string
		is   func(error) bool
	}{
		{"invalid_client", IsInvalidClientError},
		{"unauthorized_client", IsUnauthorizedClientError},
	} {
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > preserves a full-shaped pre-registered client when token refresh returns invalid_client
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > preserves a full-shaped pre-registered client when token refresh returns unauthorized_client
		t.Run("preserves a full-shaped pre-registered client when token refresh returns "+tc.code, func(t *testing.T) {
			client, counts := tsClientErrorFlow(t, tc.code)
			provider := newFakeOAuthProvider()
			info := &OAuthClientInformation{ClientID: "pre-registered-client", ClientSecret: "invalid-secret"}
			provider.clientInfo = info
			provider.asInfo = &OAuthAuthorizationServerInformation{AuthorizationServerURL: "https://auth.example.com", TokenEndpoint: "https://auth.example.com/token"}
			provider.tokens = &OAuthTokens{
				AccessToken: "expired-token", TokenType: "Bearer", RefreshToken: "refresh-token",
				AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token",
			}
			_, err := Auth(context.Background(), provider, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HTTPClient: client})
			if !tc.is(err) {
				t.Fatalf("err = %v, want the %s error", err, tc.code)
			}
			if len(provider.invalidatedLog) != 0 || provider.clientInfo != info {
				t.Fatalf("invalidated %v, client information %#v", provider.invalidatedLog, provider.clientInfo)
			}
			if _, regs := counts(); regs != 0 {
				t.Fatalf("registration attempted %d times", regs)
			}
		})
	}
}

// tsStateFlow is the TS mockMetadataAndTokenFetch / mockMetadataWithRegistration
// server: no protected-resource metadata (404), authorization-server metadata
// on https://resource.example.com, the token endpoint and a registration endpoint.
func tsStateFlow(t *testing.T) *http.Client {
	t.Helper()
	return oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
		"/.well-known/oauth-protected-resource": func(*http.Request) (*http.Response, error) { return jsonResponse(404, ""), nil },
		"/.well-known/oauth-authorization-server": func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"issuer":"https://resource.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","registration_endpoint":"https://auth.example.com/register","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`), nil
		},
		"/token": func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"access_token":"access123","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh123"}`), nil
		},
		"/register": func(*http.Request) (*http.Response, error) {
			return jsonResponse(200, `{"client_id":"new-client","client_secret":"new-secret","client_id_issued_at":1612137600,"client_secret_expires_at":1612224000,"redirect_uris":["https://app.example.com/callback"],"client_name":"Test Client"}`), nil
		},
	})
}

func tsStateProvider(storedState, state string) *fakeOAuthProvider {
	p := newFakeOAuthProvider()
	p.clientInfo = &OAuthClientInformation{ClientID: "test-client", ClientSecret: "test-secret", AuthorizationServer: "https://resource.example.com/", TokenEndpoint: "https://auth.example.com/token"}
	p.codeVerifier = "test-verifier"
	p.state = state
	if storedState != "" {
		p.storedState = &storedState
	}
	return p
}

// TS: packages/mcp/src/tool/oauth.test.ts :: OAuth state validation > should reject token exchange when callback state does not match stored state
func TestTSOAuthStateRejectsTokenExchangeWhenCallbackStateDoesNotMatch(t *testing.T) {
	p := tsStateProvider("LEGITIMATE_STATE", "LEGITIMATE_STATE")
	_, err := Auth(context.Background(), p, AuthOptions{
		ServerURL: "https://resource.example.com", HasAuthorizationCode: true, AuthorizationCode: "auth-code-from-attacker-flow",
		CallbackState: "ATTACKER_STATE", HTTPClient: tsStateFlow(t),
	})
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "state") {
		t.Fatalf("err = %v, want a state mismatch error", err)
	}
	if len(p.savedTokens) != 0 {
		t.Fatalf("tokens were saved: %#v", p.savedTokens)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: OAuth state validation > should allow token exchange when callback state matches stored state
func TestTSOAuthStateAllowsTokenExchangeWhenCallbackStateMatches(t *testing.T) {
	p := tsStateProvider("CORRECT_STATE", "CORRECT_STATE")
	res, err := Auth(context.Background(), p, AuthOptions{
		ServerURL: "https://resource.example.com", HasAuthorizationCode: true, AuthorizationCode: "valid-auth-code",
		CallbackState: "CORRECT_STATE", HTTPClient: tsStateFlow(t),
	})
	if err != nil || res != AuthResultAuthorized {
		t.Fatalf("Auth = %v, %v", res, err)
	}
	if len(p.savedTokens) != 1 {
		t.Fatalf("saved tokens = %#v", p.savedTokens)
	}
	got := p.savedTokens[0]
	if got.AccessToken != "access123" || got.TokenType != "Bearer" || got.RefreshToken != "refresh123" || got.ExpiresIn == nil || *got.ExpiresIn != 3600 ||
		got.Issuer != "https://resource.example.com" || got.AuthorizationServer != "https://resource.example.com/" || got.TokenEndpoint != "https://auth.example.com/token" {
		t.Fatalf("saved tokens = %#v", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: OAuth state validation > should save state when starting a new authorization flow
func TestTSOAuthStateSavesStateWhenStartingANewAuthorizationFlow(t *testing.T) {
	p := newFakeOAuthProvider()
	p.state = "MY_STATE_VALUE"
	res, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://resource.example.com", HTTPClient: tsStateFlow(t)})
	if err != nil || res != AuthResultRedirect {
		t.Fatalf("Auth = %v, %v", res, err)
	}
	if p.storedState == nil || *p.storedState != "MY_STATE_VALUE" {
		t.Fatalf("saved state = %v, want MY_STATE_VALUE", p.storedState)
	}
}
