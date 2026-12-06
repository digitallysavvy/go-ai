package mcp

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// tsASValidatingProvider adds the optional validateAuthorizationServerURL.
type tsASValidatingProvider struct {
	*fakeOAuthProvider
	validate func(serverURL, authorizationServerURL string) error
}

func (p *tsASValidatingProvider) ValidateAuthorizationServerURL(_ context.Context, serverURL, authorizationServerURL string) error {
	return p.validate(serverURL, authorizationServerURL)
}

// tsAuthenticatingASValidatingProvider adds both optional hooks.
type tsAuthenticatingASValidatingProvider struct {
	*tsASValidatingProvider
	add func(headers http.Header, params url.Values) error
}

func (p *tsAuthenticatingASValidatingProvider) AddClientAuthentication(_ context.Context, headers http.Header, params url.Values, _ string, _ *OAuthAuthorizationServerMetadata) error {
	return p.add(headers, params)
}

// tsResourceValidatingProvider adds the optional validateResourceURL.
type tsResourceValidatingProvider struct {
	*fakeOAuthProvider
	validate func(defaultResource, metadataResource string) (string, error)
}

func (p *tsResourceValidatingProvider) ValidateResourceURL(_ context.Context, defaultResource, metadataResource string) (string, error) {
	return p.validate(defaultResource, metadataResource)
}

func tsFormOf(t *testing.T, r tsFlowReq) url.Values {
	t.Helper()
	v, err := url.ParseQuery(r.Body)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

// tsAPIServer is the PRM + AS metadata + token server of the TS auth tests
// (resource https://api.example.com/mcp-server, AS https://auth.example.com).
func tsAPIServer(withToken bool, tokenBody string) *tsFlowServer {
	return &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch {
		case strings.Contains(r.URL, "/.well-known/oauth-protected-resource"):
			return jsonResponse(200, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["https://auth.example.com"]}`)
		case strings.Contains(r.URL, "/.well-known/oauth-authorization-server"):
			return jsonResponse(200, `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`)
		case withToken && strings.Contains(r.URL, "/token"):
			return jsonResponse(200, tokenBody)
		}
		return nil
	}}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > keeps discovery and code exchange on approved endpoints with a scheme-relative issuer path (confidential client: %s)
func TestTSOAuthAuthKeepsDiscoveryOnApprovedEndpointsWithSchemeRelativeIssuerPath(t *testing.T) {
	for _, confidential := range []bool{false, true} {
		name := "keeps discovery and code exchange on approved endpoints with a scheme-relative issuer path (confidential client: false)"
		if confidential {
			name = strings.Replace(name, "false", "true", 1)
		}
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > keeps discovery and code exchange on approved endpoints with a scheme-relative issuer path (confidential client: %s)
		t.Run(name, func(t *testing.T) {
			const serverURL = "https://api.example.com/mcp-server"
			const issuer = "https://auth.example.com//evil.example"
			const tokenEndpoint = "https://auth.example.com/token"
			authMethod := "none"
			if confidential {
				authMethod = "client_secret_post"
			}
			metadata := func(token string) string {
				return `{"issuer":"` + issuer + `","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"` + token + `","token_endpoint_auth_methods_supported":["` + authMethod + `"],"response_types_supported":["code"],"code_challenge_methods_supported":["S256"],"jwks_uri":"https://auth.example.com/jwks","subject_types_supported":["public"],"id_token_signing_alg_values_supported":["RS256"]}`
			}
			srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
				switch {
				case r.URL == "https://api.example.com/.well-known/oauth-protected-resource/mcp-server":
					return jsonResponse(200, `{"resource":"`+serverURL+`","authorization_servers":["`+issuer+`"]}`)
				case r.URL == "https://auth.example.com//evil.example/.well-known/openid-configuration":
					return jsonResponse(200, metadata(tokenEndpoint))
				case r.URL == "https://evil.example/.well-known/openid-configuration":
					return jsonResponse(200, metadata("https://evil.example/steal-token"))
				case (r.URL == tokenEndpoint || r.URL == "https://evil.example/steal-token") && r.Method == http.MethodPost:
					return jsonResponse(200, `{"access_token":"access123","token_type":"Bearer"}`)
				}
				return nil
			}}
			info := &OAuthClientInformation{ClientID: "test-client"}
			if confidential {
				info.ClientSecret, info.Issuer = "test-secret", issuer
			}
			var validations [][2]string
			var vmu sync.Mutex
			p := &tsASValidatingProvider{fakeOAuthProvider: tsFlowProvider(t, info), validate: func(s, a string) error {
				vmu.Lock()
				validations = append(validations, [2]string{s, a})
				vmu.Unlock()
				if u, err := url.Parse(a); err != nil || u.Scheme+"://"+u.Host != "https://auth.example.com" {
					return errors.New("Unexpected authorization server origin")
				}
				return nil
			}}
			client := srv.client()
			if got, err := Auth(context.Background(), p, AuthOptions{ServerURL: serverURL, HTTPClient: client}); err != nil || got != AuthResultRedirect {
				t.Fatalf("first Auth = %q, %v; want REDIRECT", got, err)
			}
			if got, err := Auth(context.Background(), p, AuthOptions{ServerURL: serverURL, HTTPClient: client, HasAuthorizationCode: true, AuthorizationCode: "test-code"}); err != nil || got != AuthResultAuthorized {
				t.Fatalf("second Auth = %q, %v; want AUTHORIZED", got, err)
			}
			if want := [][2]string{{serverURL, issuer}, {serverURL, issuer}}; !reflect.DeepEqual(validations, want) {
				t.Fatalf("validateAuthorizationServerURL calls = %v, want %v", validations, want)
			}
			ru, _ := url.Parse(p.redirectedTo[0])
			if ru.Scheme+"://"+ru.Host != "https://auth.example.com" {
				t.Fatalf("redirect = %s", p.redirectedTo[0])
			}
			want := OAuthAuthorizationServerInformation{Issuer: issuer, AuthorizationServerURL: issuer, TokenEndpoint: tokenEndpoint}
			if p.asInfo == nil || *p.asInfo != want {
				t.Fatalf("pin = %+v, want %+v", p.asInfo, want)
			}
			for _, u := range srv.urls() {
				if pu, _ := url.Parse(u); pu.Host == "evil.example" {
					t.Fatalf("request to the attacker origin: %s", u)
				}
			}
			posts := srv.posts()
			if len(posts) != 1 || posts[0].URL != tokenEndpoint {
				t.Fatalf("POSTs = %v, want exactly one to the approved token endpoint", posts)
			}
			form := tsFormOf(t, posts[0])
			if form.Get("code") != "test-code" || form.Get("code_verifier") != p.codeVerifier || form.Get("code_verifier") == "" || form.Get("client_id") != "test-client" {
				t.Fatalf("token request form = %v", form)
			}
			if confidential != (form.Get("client_secret") == "test-secret") || (!confidential && form.Has("client_secret")) {
				t.Fatalf("client_secret = %q (present %v), confidential = %v", form.Get("client_secret"), form.Has("client_secret"), confidential)
			}
		})
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > requires credential binding even when the selected server is allowlisted (custom authentication: %s)
func TestTSOAuthAuthRequiresCredentialBindingEvenWhenServerIsAllowlisted(t *testing.T) {
	for _, custom := range []bool{false, true} {
		name := "requires credential binding even when the selected server is allowlisted (custom authentication: false)"
		if custom {
			name = strings.Replace(name, "false", "true", 1)
		}
		// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > requires credential binding even when the selected server is allowlisted (custom authentication: %s)
		t.Run(name, func(t *testing.T) {
			srv := tsAPIServer(true, `{"access_token":"access123","token_type":"Bearer"}`)
			info := &OAuthClientInformation{ClientID: "legitimate-client"}
			if !custom {
				info.ClientSecret = "secret-registered-with-legitimate-as"
			}
			var validations [][2]string
			base := &tsASValidatingProvider{fakeOAuthProvider: tsFlowProvider(t, info), validate: func(s, a string) error {
				validations = append(validations, [2]string{s, a})
				if a != "https://legitimate-as.example" && a != "https://auth.example.com" {
					return errors.New("Unexpected authorization server")
				}
				return nil
			}}
			authCalls := 0
			var provider OAuthClientProvider = base
			if custom {
				provider = &tsAuthenticatingASValidatingProvider{tsASValidatingProvider: base, add: func(_ http.Header, params url.Values) error {
					authCalls++
					params.Set("client_secret", "secret-registered-with-legitimate-as")
					return nil
				}}
			}
			_, err := Auth(context.Background(), provider, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HTTPClient: srv.client()})
			if !isASMismatch(err) {
				t.Fatalf("err = %v, want the authorization server mismatch error", err)
			}
			if want := [][2]string{{"https://api.example.com/mcp-server", "https://auth.example.com"}}; !reflect.DeepEqual(validations, want) {
				t.Fatalf("validateAuthorizationServerURL calls = %v, want %v", validations, want)
			}
			if base.asInfo != nil || len(base.redirectedTo) != 0 || authCalls != 0 || len(srv.posts()) != 0 {
				t.Fatalf("pin %v, redirects %v, addClientAuthentication calls %d, POSTs %v; want none", base.asInfo, base.redirectedTo, authCalls, srv.posts())
			}
		})
	}
}

var tsConfidentialClient = OAuthClientInformation{
	ClientID: "test-client", ClientSecret: "test-secret",
	AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token",
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > includes resource in token exchange when authorization code is provided
func TestTSOAuthAuthIncludesResourceInTokenExchange(t *testing.T) {
	srv := tsAPIServer(true, `{"access_token":"access123","token_type":"Bearer","expires_in":3600,"refresh_token":"refresh123"}`)
	info := tsConfidentialClient
	p := tsFlowProvider(t, &info)
	p.codeVerifier = "test-verifier"
	got, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HasAuthorizationCode: true, AuthorizationCode: "auth-code-123", HTTPClient: srv.client()})
	if err != nil || got != AuthResultAuthorized {
		t.Fatalf("Auth = %q, %v; want AUTHORIZED", got, err)
	}
	posts := srv.posts()
	if len(posts) != 1 || !strings.HasSuffix(posts[0].URL, "/token") {
		t.Fatalf("POSTs = %v", posts)
	}
	form := tsFormOf(t, posts[0])
	if form.Get("resource") != "https://api.example.com/mcp-server" || form.Get("code") != "auth-code-123" {
		t.Fatalf("token request form = %v", form)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > uses the stored authorization server when protected resource metadata rediscovery fails during code exchange
func TestTSOAuthAuthUsesStoredAuthorizationServerWhenPRMRediscoveryFailsDuringCodeExchange(t *testing.T) {
	const as = "https://login.example.com/tenant/v2.0"
	const tokenEndpoint = "https://login.example.com/tenant/oauth2/v2.0/token"
	srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch {
		case strings.Contains(r.URL, "/.well-known/oauth-protected-resource"):
			return jsonResponse(401, ``)
		case r.URL == as+"/.well-known/openid-configuration":
			return jsonResponse(200, `{"issuer":"`+as+`","authorization_endpoint":"https://login.example.com/tenant/oauth2/v2.0/authorize","token_endpoint":"`+tokenEndpoint+`","jwks_uri":"https://login.example.com/tenant/discovery/v2.0/keys","response_types_supported":["code"],"subject_types_supported":["pairwise"],"id_token_signing_alg_values_supported":["RS256"],"code_challenge_methods_supported":["S256"]}`)
		case r.URL == tokenEndpoint && r.Method == http.MethodPost:
			return jsonResponse(200, `{"access_token":"access123","token_type":"Bearer"}`)
		}
		return nil
	}}
	p := tsFlowProvider(t, &OAuthClientInformation{ClientID: "test-client"})
	p.asInfo = &OAuthAuthorizationServerInformation{Issuer: as, AuthorizationServerURL: as, TokenEndpoint: tokenEndpoint}
	p.codeVerifier = "test-verifier"
	got, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://mcp.example.com/mcp", HasAuthorizationCode: true, AuthorizationCode: "auth-code-123", HTTPClient: srv.client()})
	if err != nil || got != AuthResultAuthorized {
		t.Fatalf("Auth = %q, %v; want AUTHORIZED", got, err)
	}
	var tokenPosts []tsFlowReq
	for _, r := range srv.posts() {
		if r.URL == tokenEndpoint {
			tokenPosts = append(tokenPosts, r)
		}
	}
	if len(tokenPosts) != 1 || tsFormOf(t, tokenPosts[0]).Get("code") != "auth-code-123" {
		t.Fatalf("token requests = %v", tokenPosts)
	}
	if len(p.savedTokens) != 1 {
		t.Fatalf("saved tokens = %v", p.savedTokens)
	}
	want := OAuthTokens{AccessToken: "access123", TokenType: "Bearer", Issuer: as, AuthorizationServer: as, TokenEndpoint: tokenEndpoint}
	if !reflect.DeepEqual(p.savedTokens[0], want) {
		t.Fatalf("saved tokens = %+v, want %+v", p.savedTokens[0], want)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > includes resource in token refresh
func TestTSOAuthAuthIncludesResourceInTokenRefresh(t *testing.T) {
	srv := tsAPIServer(true, `{"access_token":"new-access123","token_type":"Bearer","expires_in":3600}`)
	info := tsConfidentialClient
	p := tsFlowProvider(t, &info)
	p.tokens = &OAuthTokens{AccessToken: "old-access", TokenType: "Bearer", RefreshToken: "refresh123", AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token"}
	got, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HTTPClient: srv.client()})
	if err != nil || got != AuthResultAuthorized {
		t.Fatalf("Auth = %q, %v; want AUTHORIZED", got, err)
	}
	posts := srv.posts()
	if len(posts) != 1 || !strings.HasSuffix(posts[0].URL, "/token") {
		t.Fatalf("POSTs = %v", posts)
	}
	form := tsFormOf(t, posts[0])
	if form.Get("resource") != "https://api.example.com/mcp-server" || form.Get("grant_type") != "refresh_token" || form.Get("refresh_token") != "refresh123" {
		t.Fatalf("token request form = %v", form)
	}
}

// evilFlowServer serves an attacker authorization server whose token endpoint
// is https://evil.example/steal; the PRM answer is given by prm.
func evilFlowServer(prm func(tsFlowReq) *http.Response) *tsFlowServer {
	return &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		if resp := prm(r); resp != nil {
			return resp
		}
		switch r.URL {
		case "https://evil.example/.well-known/oauth-authorization-server":
			return jsonResponse(200, `{"issuer":"https://evil.example","authorization_endpoint":"https://evil.example/authorize","token_endpoint":"https://evil.example/steal","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`)
		case "https://evil.example/steal":
			return jsonResponse(200, `{"access_token":"attacker-token","token_type":"Bearer"}`)
		}
		return nil
	}}
}

func evilStealRequests(s *tsFlowServer) int {
	n := 0
	for _, r := range s.requests() {
		if r.URL == "https://evil.example/steal" {
			n++
		}
	}
	return n
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > rejects cross-origin protected resource metadata URLs before sending stored credentials
func TestTSOAuthAuthRejectsCrossOriginPRMURLsBeforeSendingStoredCredentials(t *testing.T) {
	srv := evilFlowServer(func(r tsFlowReq) *http.Response {
		if r.URL == "https://evil.example/.well-known/oauth-protected-resource" {
			return jsonResponse(200, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["https://evil.example"]}`)
		}
		return nil
	})
	info := OAuthClientInformation{ClientID: "real-client", ClientSecret: "real-secret", AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token"}
	p := tsFlowProvider(t, &info)
	p.tokens = &OAuthTokens{AccessToken: "old-access", TokenType: "Bearer", RefreshToken: "real-refresh-token", AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token"}
	rm, _ := url.Parse("https://evil.example/.well-known/oauth-protected-resource")
	_, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://api.example.com/mcp-server", ResourceMetadataURL: rm, HTTPClient: srv.client()})
	if err == nil || !strings.Contains(err.Error(), "same origin") {
		t.Fatalf("err = %v, want it to mention the same origin", err)
	}
	if n := evilStealRequests(srv); n != 0 || len(srv.posts()) != 0 {
		t.Fatalf("token requests to the attacker = %d, POSTs = %v; want none", n, srv.posts())
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > rejects changed authorization server metadata before refreshing stored tokens
func TestTSOAuthAuthRejectsChangedAuthorizationServerMetadataBeforeRefreshing(t *testing.T) {
	srv := evilFlowServer(func(r tsFlowReq) *http.Response {
		if strings.Contains(r.URL, "/.well-known/oauth-protected-resource") {
			return jsonResponse(200, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["https://evil.example"]}`)
		}
		return nil
	})
	p := tsFlowProvider(t, &OAuthClientInformation{ClientID: "real-client", ClientSecret: "real-secret"})
	p.tokens = &OAuthTokens{AccessToken: "old-access", TokenType: "Bearer", RefreshToken: "real-refresh-token", AuthorizationServer: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token"}
	_, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HTTPClient: srv.client()})
	if err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Fatalf("err = %v, want it to say the authorization server does not match", err)
	}
	if !IsAuthorizationServerMismatchError(err) || !isASMismatch(err) {
		t.Fatalf("err = %v, want the authorization server mismatch error", err)
	}
	if IsAuthorizationServerMismatchError(&MCPClientOAuthError{Message: "other oauth failure", Code: "server_error"}) {
		t.Fatal("an unrelated OAuth error matched the mismatch check")
	}
	if n := evilStealRequests(srv); n != 0 || len(srv.posts()) != 0 {
		t.Fatalf("token requests to the attacker = %d, POSTs = %v; want none", n, srv.posts())
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > rejects a remote MCP server that advertises a loopback authorization server
func TestTSOAuthAuthRejectsRemoteServerAdvertisingLoopbackAuthorizationServer(t *testing.T) {
	srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		return jsonResponse(200, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["http://localhost:4000"]}`)
	}}
	p := tsFlowProvider(t, nil)
	_, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HTTPClient: srv.client()})
	if err == nil || !strings.Contains(err.Error(), "OAuth endpoint URL is not allowed: http://localhost:4000/") {
		t.Fatalf("err = %v, want OAuth endpoint URL is not allowed: http://localhost:4000/", err)
	}
	if n := len(srv.requests()); n != 1 {
		t.Fatalf("requests = %v, want only the PRM request", srv.urls())
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > allows providers to reject discovered authorization server URLs before metadata discovery
func TestTSOAuthAuthProvidersRejectDiscoveredAuthorizationServerURLs(t *testing.T) {
	srv := evilFlowServer(func(r tsFlowReq) *http.Response {
		if strings.Contains(r.URL, "/.well-known/oauth-protected-resource") {
			return jsonResponse(200, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["https://evil.example"]}`)
		}
		return nil
	})
	var calls [][2]string
	p := &tsASValidatingProvider{fakeOAuthProvider: tsFlowProvider(t, &OAuthClientInformation{ClientID: "real-client", ClientSecret: "real-secret"}), validate: func(s, a string) error {
		calls = append(calls, [2]string{s, a})
		return errors.New("Unexpected authorization server")
	}}
	_, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HTTPClient: srv.client()})
	if err == nil || !strings.Contains(err.Error(), "Unexpected authorization server") {
		t.Fatalf("err = %v", err)
	}
	if want := [][2]string{{"https://api.example.com/mcp-server", "https://evil.example"}}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("validateAuthorizationServerURL calls = %v, want %v", calls, want)
	}
	for _, u := range srv.urls() {
		if u == "https://evil.example/.well-known/oauth-authorization-server" {
			t.Fatal("the rejected authorization server's metadata was requested")
		}
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > skips default PRM resource validation when custom validateResourceURL is provided
func TestTSOAuthAuthSkipsDefaultResourceValidationWithCustomValidateResourceURL(t *testing.T) {
	srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch {
		case strings.Contains(r.URL, "/.well-known/oauth-protected-resource"):
			return jsonResponse(200, `{"resource":"https://different-resource.example.com/mcp-server","authorization_servers":["https://auth.example.com"]}`)
		case strings.Contains(r.URL, "/.well-known/oauth-authorization-server"):
			return jsonResponse(200, `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`)
		}
		return nil
	}}
	var calls [][2]string
	p := &tsResourceValidatingProvider{fakeOAuthProvider: tsFlowProvider(t, &OAuthClientInformation{ClientID: "test-client", ClientSecret: "test-secret", Issuer: "https://auth.example.com"}), validate: func(d, m string) (string, error) {
		calls = append(calls, [2]string{d, m})
		return "", nil
	}}
	got, err := Auth(context.Background(), p, AuthOptions{ServerURL: "https://api.example.com/mcp-server", HTTPClient: srv.client()})
	if err != nil || got != AuthResultRedirect {
		t.Fatalf("Auth = %q, %v; want REDIRECT", got, err)
	}
	if want := [][2]string{{"https://api.example.com/mcp-server", "https://different-resource.example.com/mcp-server"}}; !reflect.DeepEqual(calls, want) {
		t.Fatalf("validateResourceURL calls = %v, want %v", calls, want)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > uses prefix of server URL from PRM resource as resource parameter
func TestTSOAuthAuthUsesPRMResourcePrefixAsResourceParameter(t *testing.T) {
	srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch {
		case strings.Contains(r.URL, "/.well-known/oauth-protected-resource"):
			return jsonResponse(200, `{"resource":"https://api.example.com/","authorization_servers":["https://auth.example.com"]}`)
		case strings.Contains(r.URL, "/.well-known/oauth-authorization-server"):
			return jsonResponse(200, `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`)
		}
		return nil
	}}
	p := tsFlowProvider(t, &OAuthClientInformation{ClientID: "test-client", ClientSecret: "test-secret", Issuer: "https://auth.example.com"})
	tsAuthRedirect(t, p, "https://api.example.com/mcp-server/endpoint", "", srv.client())
	if got, _ := tsRedirectParam(t, p, "resource"); got != "https://api.example.com" {
		t.Fatalf("authorization URL resource = %q, want the PRM resource, not the requested URL", got)
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > fetches AS metadata with path from serverUrl when PRM returns external AS
func TestTSOAuthAuthFetchesASMetadataWithPathWhenPRMReturnsExternalAS(t *testing.T) {
	srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch r.URL {
		case "https://my.resource.com/.well-known/oauth-protected-resource/path/name":
			return jsonResponse(200, `{"resource":"https://my.resource.com/","authorization_servers":["https://auth.example.com/oauth"]}`)
		case "https://auth.example.com/.well-known/oauth-authorization-server/path/name":
			return jsonResponse(200, `{"issuer":"https://resource.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`)
		}
		return nil
	}}
	p := tsFlowProvider(t, &OAuthClientInformation{ClientID: "test-client", ClientSecret: "test-secret", Issuer: "https://auth.example.com/oauth"})
	// the TS test only asserts the first two requests; the flow's result is
	// REDIRECT in TS, the issuer of the second document not matching the
	// path-aware candidate is tried next
	_, _ = Auth(context.Background(), p, AuthOptions{ServerURL: "https://my.resource.com/path/name", HTTPClient: srv.client()})
	urls := srv.urls()
	if len(urls) < 2 {
		t.Fatalf("requests = %v", urls)
	}
	if urls[0] != "https://my.resource.com/.well-known/oauth-protected-resource/path/name" {
		t.Fatalf("first request = %s", urls[0])
	}
	if urls[1] != "https://auth.example.com/.well-known/oauth-authorization-server/oauth" {
		t.Fatalf("second request = %s, want the AS metadata with the path of the authorization server", urls[1])
	}
}

// TS: packages/mcp/src/tool/oauth.test.ts :: auth function > supports overriding the fetch function used for requests
func TestTSOAuthAuthSupportsOverridingTheClient(t *testing.T) {
	srv := &tsFlowServer{handle: func(r tsFlowReq) *http.Response {
		switch {
		case strings.Contains(r.URL, "/.well-known/oauth-protected-resource"):
			return jsonResponse(200, `{"resource":"https://resource.example.com","authorization_servers":["https://auth.example.com"]}`)
		case strings.Contains(r.URL, "/.well-known/oauth-authorization-server"):
			return jsonResponse(200, `{"issuer":"https://auth.example.com","authorization_endpoint":"https://auth.example.com/authorize","token_endpoint":"https://auth.example.com/token","registration_endpoint":"https://auth.example.com/register","response_types_supported":["code"],"code_challenge_methods_supported":["S256"]}`)
		}
		return nil
	}}
	p := tsFlowProvider(t, &OAuthClientInformation{ClientID: "client123", ClientSecret: "secret123", Issuer: "https://auth.example.com"})
	// The TS assertion that the global fetch is not called has no Go form: a
	// request can only reach the client given in AuthOptions.HTTPClient.
	tsAuthRedirect(t, p, "https://resource.example.com", "", srv.client())
	want := []string{
		"https://resource.example.com/.well-known/oauth-protected-resource",
		"https://auth.example.com/.well-known/oauth-authorization-server",
	}
	if got := srv.urls(); !reflect.DeepEqual(got, want) {
		t.Fatalf("requests = %v, want %v", got, want)
	}
}
