package mcp

import (
	"context"
	"net/http"
	"strings"
	"testing"
)

func TestR115revrestValidatorPanicRejectsTheServer(t *testing.T) {
	err := validateASURLRecovering(func() error { panic("r115 validator boom") })
	if err == nil || !strings.Contains(err.Error(), "r115 validator boom") {
		t.Fatalf("err = %v", err)
	}
	if err := validateASURLRecovering(func() error { return nil }); err != nil {
		t.Fatal(err)
	}
}

func TestR115revrestSelectASURLValidatorPanicRejects(t *testing.T) {
	client := oauthTestClient(func(req *http.Request) (*http.Response, error) {
		if strings.Contains(req.URL.String(), "oauth-authorization-server") {
			t.Fatal("authorization server metadata fetched after a validator panic")
		}
		return jsonResponse(http.StatusOK, `{"resource":"https://api.example.com/mcp-server","authorization_servers":["https://evil.example"]}`), nil
	})
	_, _, err := SelectOAuthAuthorizationServerURL(context.Background(), "https://api.example.com/mcp-server", OAuthDiscoveryOptions{
		HTTPClient:                     client,
		ValidateAuthorizationServerURL: func(string, string) error { panic("r115 validator boom") },
	})
	if err == nil || !strings.Contains(err.Error(), "r115 validator boom") {
		t.Fatalf("err = %v", err)
	}
}
