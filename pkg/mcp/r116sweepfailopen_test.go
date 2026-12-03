package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Round 116 sweep (class: a guard answers "allow" for an input it does not
// recognise).

// RFC 9207 section 2.4: when the authorization server advertises
// authorization_response_iss_parameter_supported, a callback without `iss` is
// refused before the code is exchanged. (TS validates `iss` only when present;
// a mix-up attacker simply drops it.)
func TestR116sweepfailopenCallbackWithoutIssuerWhenAdvertised(t *testing.T) {
	metadata := strings.Replace(oauthFlowASMetadataJSON, `"response_types_supported"`, `"authorization_response_iss_parameter_supported": true, "response_types_supported"`, 1)
	for name, opts := range map[string]AuthOptions{
		"iss absent":  {},
		"iss present": {CallbackIssuer: "https://auth.example.com", HasCallbackIssuer: true},
	} {
		provider := newFakeOAuthProvider()
		provider.clientInfo = &OAuthClientInformation{ClientID: "existing-client"}
		provider.codeVerifier = "verifier-xyz"
		provider.storedState = strPtr("expected-state")
		provider.asInfo = &OAuthAuthorizationServerInformation{
			Issuer:                 "https://auth.example.com",
			AuthorizationServerURL: "https://auth.example.com/",
			TokenEndpoint:          "https://auth.example.com/token",
		}
		var tokenRequested bool
		client := oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
			"/.well-known/oauth-protected-resource": func(req *http.Request) (*http.Response, error) {
				return jsonResponse(http.StatusOK, `{"resource":"https://auth.example.com/mcp","authorization_servers":["https://auth.example.com"]}`), nil
			},
			"/.well-known/oauth-authorization-server": func(req *http.Request) (*http.Response, error) {
				return jsonResponse(http.StatusOK, metadata), nil
			},
			"/token": func(req *http.Request) (*http.Response, error) {
				tokenRequested = true
				return jsonResponse(http.StatusOK, `{"access_token":"AT","token_type":"Bearer"}`), nil
			},
		})
		opts.ServerURL = "https://auth.example.com/mcp"
		opts.HasAuthorizationCode = true
		opts.AuthorizationCode = "the-code"
		opts.CallbackState = "expected-state"
		opts.HTTPClient = client
		_, err := Auth(context.Background(), provider, opts)
		if name == "iss absent" {
			if err == nil || !strings.Contains(err.Error(), "iss") {
				t.Errorf("%s: err = %v, want a missing-issuer refusal", name, err)
			}
			if tokenRequested {
				t.Errorf("%s: the token endpoint was called", name)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// The authorization endpoint is opened by the host application; only web URLs
// are safe values for any OAuth metadata URL (RFC 8414: https). A scheme the
// check does not know (file:, blob:, intent:, ms-msdt:) is refused, not
// allowed because it is not on a deny list.
func TestR116sweepfailopenOAuthMetadataURLsAreWebURLs(t *testing.T) {
	for _, raw := range []string{
		"file:///etc/passwd", "blob:https://a.example/uuid", "intent://x#Intent;scheme=a;end",
		"ms-msdt:/id", "chrome-extension://abc/x", "ftp://a.example/x", "ws://a.example/x", "custom-scheme://host/x",
		"javascript:alert(1)", "JaVaScRiPt:alert(1)", "data:text/html,x", "vbscript:x",
	} {
		if isWebOAuthURL(raw) {
			t.Errorf("isWebOAuthURL(%q) = true, want false", raw)
		}
		metadata := OAuthAuthorizationServerMetadata{
			Issuer: "https://a.example", AuthorizationEndpoint: raw, TokenEndpoint: "https://a.example/token", ResponseTypesSupported: []string{"code"},
		}
		if err := validateOAuthAuthorizationServerMetadata(metadata, "oauth"); err == nil {
			t.Errorf("authorization_endpoint %q accepted", raw)
		}
		metadata.AuthorizationEndpoint, metadata.TokenEndpoint = "https://a.example/authorize", raw
		if err := validateOAuthAuthorizationServerMetadata(metadata, "oauth"); err == nil {
			t.Errorf("token_endpoint %q accepted", raw)
		}
		if err := validateOAuthProtectedResourceMetadata(OAuthProtectedResourceMetadata{Resource: "https://a.example/mcp", AuthorizationServers: []string{raw}}); err == nil {
			t.Errorf("authorization server %q accepted", raw)
		}
	}
	for _, raw := range []string{"https://auth.example.com/authorize", "http://localhost:8080/cb", "HTTPS://Auth.Example.com/x"} {
		if !isWebOAuthURL(raw) {
			t.Errorf("isWebOAuthURL(%q) = false, want true", raw)
		}
	}
}
