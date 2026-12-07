package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

type r116revpolicyPanicValidatorProvider struct{ *fakeOAuthProvider }

func (r116revpolicyPanicValidatorProvider) ValidateAuthorizationServerURL(context.Context, string, string) error {
	panic("r116 validator boom")
}

// Auth with a provider whose validator panics rejects the server: the error
// names the panic, no token endpoint or registration is reached.
func TestR116revpolicyAuthValidatorPanicRejects(t *testing.T) {
	base := newFakeOAuthProvider()
	provider := r116revpolicyPanicValidatorProvider{base}
	client := oauthFlowTestServer(t, map[string]func(*http.Request) (*http.Response, error){
		"/.well-known/oauth-protected-resource": func(*http.Request) (*http.Response, error) {
			return jsonResponse(http.StatusOK, `{"resource":"https://auth.example.com/mcp","authorization_servers":["https://auth.example.com"]}`), nil
		},
		"/.well-known/oauth-authorization-server": func(*http.Request) (*http.Response, error) {
			t.Error("authorization server metadata fetched after a validator panic")
			return jsonResponse(http.StatusOK, oauthFlowASMetadataJSON), nil
		},
		"/token": func(*http.Request) (*http.Response, error) {
			t.Error("token endpoint reached after a validator panic")
			return jsonResponse(http.StatusBadRequest, `{}`), nil
		},
	})
	_, err := Auth(context.Background(), provider, AuthOptions{ServerURL: "https://auth.example.com/mcp", HTTPClient: client})
	if err == nil || !strings.Contains(err.Error(), "r116 validator boom") {
		t.Fatalf("err = %v, want the validator panic as a rejection", err)
	}
}
