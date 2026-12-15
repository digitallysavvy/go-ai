package gateway

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	gatewayerrors "github.com/digitallysavvy/go-ai/pkg/providers/gateway/errors"
)

// Ported from packages/gateway/src/errors/parse-auth-method.test.ts. TS
// parseAuthMethod(headers) reads the ai-gateway-auth-method header of the
// resolved request headers (auth headers, then options.headers spread after
// them) and decides which contextual authentication message a failed request
// gets. Go has no such function; the same decision is observable as the text
// of the authentication error of a 401 authentication_error response from a
// call whose Config.Headers carries that header. Go difference: no
// undefined/null header values exist in Config.Headers (map[string]string);
// those inputs are the absent header. With no header in Config.Headers the
// provider itself sets ai-gateway-auth-method (the resolver's method), so the
// three "missing/undefined/empty/null" rows assert that the resolved method
// (api-key here) is the one reported, not TS's parseAuthMethod undefined of a
// bare header object, which has no Go path.

const (
	tsAuthMsgAPIKey = "AI Gateway authentication failed: Invalid API key or token."
	tsAuthMsgOIDC   = "AI Gateway authentication failed: Invalid OIDC token."
	tsAuthMsgNone   = "AI Gateway authentication failed: No authentication provided."
)

// tsAuthMessage sends one call that gets a 401 authentication_error and
// returns the message of the resulting gateway authentication error.
func tsAuthMessage(t *testing.T, cfg Config, ctx context.Context) string {
	t.Helper()
	rt := &tsgwTransport{status: 401, body: `{"error":{"message":"denied","type":"authentication_error"}}`}
	p := tsgwNew(t, cfg, rt)
	m, err := p.LanguageModel("test-model")
	if err != nil {
		t.Fatal(err)
	}
	_, err = m.DoGenerate(ctx, &provider.GenerateOptions{Prompt: types.Prompt{Text: "hi"}})
	var ae *gatewayerrors.GatewayAuthenticationError
	if !errors.As(err, &ae) {
		t.Fatalf("error = %T %v, want GatewayAuthenticationError", err, err)
	}
	return ae.Error()
}

func TestTSPortParseAuthMethodDecision(t *testing.T) {
	type tc struct {
		name    string
		headers map[string]string
		oidc    bool // resolver gives OIDC (no API key) instead of an API key
		want    string
	}
	cases := []tc{
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > valid authentication methods > should parse "api-key" auth method
		{name: "api-key header, OIDC resolver", headers: map[string]string{"ai-gateway-auth-method": "api-key"}, oidc: true, want: tsAuthMsgAPIKey},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > valid authentication methods > should parse "oidc" auth method
		{name: "oidc header, API key resolver", headers: map[string]string{"ai-gateway-auth-method": "oidc"}, want: tsAuthMsgOIDC},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > valid authentication methods > should handle headers with other fields present
		{name: "api-key header among other headers", headers: map[string]string{"content-type": "application/json", "ai-gateway-auth-method": "api-key", "x-extra": "test-agent"}, oidc: true, want: tsAuthMsgAPIKey},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > invalid authentication methods > should return undefined for invalid auth method string
		{name: "invalid-method", headers: map[string]string{"ai-gateway-auth-method": "invalid-method"}, want: tsAuthMsgNone},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > invalid authentication methods > should return undefined for numeric value
		{name: "numeric", headers: map[string]string{"ai-gateway-auth-method": "123"}, want: tsAuthMsgNone},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > invalid authentication methods > should return undefined for boolean-like strings
		{name: "boolean-like", headers: map[string]string{"ai-gateway-auth-method": "true"}, want: tsAuthMsgNone},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > invalid authentication methods > should return undefined for case-sensitive variations
		{name: "API-KEY", headers: map[string]string{"ai-gateway-auth-method": "API-KEY"}, want: tsAuthMsgNone},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > invalid authentication methods > should return undefined for OIDC case variations
		{name: "OIDC", headers: map[string]string{"ai-gateway-auth-method": "OIDC"}, oidc: true, want: tsAuthMsgNone},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > missing or undefined headers > should return undefined when header is missing
		{name: "header missing", headers: map[string]string{"x-other": "Bearer token"}, want: tsAuthMsgAPIKey},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > missing or undefined headers > should return undefined when header is undefined
		{name: "header undefined (absent in Go)", headers: map[string]string{}, want: tsAuthMsgAPIKey},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > missing or undefined headers > should return undefined when headers object is empty
		{name: "headers empty", headers: nil, want: tsAuthMsgAPIKey},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > edge cases > should return undefined for whitespace-only strings
		{name: "whitespace only", headers: map[string]string{"ai-gateway-auth-method": "   "}, want: tsAuthMsgNone},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > edge cases > should return undefined for auth methods with extra whitespace
		{name: "extra whitespace", headers: map[string]string{"ai-gateway-auth-method": " api-key "}, want: tsAuthMsgNone},
		// TS: packages/gateway/src/errors/parse-auth-method.test.ts :: parseAuthMethod > edge cases > should handle null values
		{name: "null (absent in Go)", headers: map[string]string{}, want: tsAuthMsgAPIKey},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cfg := Config{BaseURL: "https://api.example.com", Headers: c.headers}
			ctx := context.Background()
			if c.oidc {
				ctx = ContextWithVercelOIDCToken(ctx, "oidc-token")
			} else {
				cfg.APIKey = "vca_test-token"
			}
			got := tsAuthMessage(t, cfg, ctx)
			if !strings.HasPrefix(got, c.want) {
				t.Fatalf("message = %q, want prefix %q", got, c.want)
			}
		})
	}
}
