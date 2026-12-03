package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

// Contract (RFC 9207 section 2.4): the callback `iss` is compared to the
// expected issuer as a simple string; any other spelling of the same issuer
// is a mismatch, and no token request is made.
func TestR116verifyfailopenIssuerIsSimpleStringComparison(t *testing.T) {
	const issuer = "https://auth.example.com"
	variants := []string{
		issuer + "/", "HTTPS://auth.example.com", "https://AUTH.example.com", "https://auth.example.com:443",
		"https://auth.example.com%2F", "https://auth%2Eexample.com", " https://auth.example.com", "https://auth.example.com ",
		"https://auth.example.com\n", "https://auth.example.com.", "http://auth.example.com", "https://auth.example.com/.",
		"https://auth.example.com?", "https://auth.example.com#", "", "null",
	}
	for _, advertised := range []bool{false, true} {
		metadata := oauthFlowASMetadataJSON
		if advertised {
			metadata = strings.Replace(metadata, `"response_types_supported"`, `"authorization_response_iss_parameter_supported": true, "response_types_supported"`, 1)
		}
		for _, iss := range variants {
			provider := newFakeOAuthProvider()
			provider.clientInfo = &OAuthClientInformation{ClientID: "existing-client"}
			provider.codeVerifier = "verifier-xyz"
			provider.storedState = strPtr("expected-state")
			provider.asInfo = &OAuthAuthorizationServerInformation{Issuer: issuer, AuthorizationServerURL: "https://auth.example.com/", TokenEndpoint: "https://auth.example.com/token"}
			tokenRequested := false
			client := oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
				"/.well-known/oauth-protected-resource": func(*http.Request) (*http.Response, error) {
					return jsonResponse(http.StatusOK, `{"resource":"https://auth.example.com/mcp","authorization_servers":["https://auth.example.com"]}`), nil
				},
				"/.well-known/oauth-authorization-server": func(*http.Request) (*http.Response, error) { return jsonResponse(http.StatusOK, metadata), nil },
				"/token": func(*http.Request) (*http.Response, error) {
					tokenRequested = true
					return jsonResponse(http.StatusOK, `{"access_token":"AT","token_type":"Bearer"}`), nil
				},
			})
			_, err := Auth(context.Background(), provider, AuthOptions{ServerURL: "https://auth.example.com/mcp", HasAuthorizationCode: true, AuthorizationCode: "c", CallbackState: "expected-state", CallbackIssuer: iss, HasCallbackIssuer: true, HTTPClient: client})
			if err == nil || tokenRequested {
				t.Errorf("advertised=%v iss=%q: err=%v tokenRequested=%v, want refusal before the token request", advertised, iss, err, tokenRequested)
			}
		}
	}
}
