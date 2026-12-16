package errors

import (
	stderrors "errors"
	"strings"
	"testing"
)

// Ported from packages/gateway/src/errors/gateway-error-types.test.ts.
// Go idiom differences, common to every case below: TS `error.name` has no Go
// counterpart (the Go type is asserted through errors.As and GetType), TS
// `isInstance` is errors.As to the concrete type (IsGatewayError for the
// GatewayError base), a TS constructor with no arguments is the Go
// constructor with zero values (empty message, status 0 select the defaults).

func tsErrIsA[T error](err error) bool {
	var target T
	return stderrors.As(err, &target)
}

func TestTSPortGatewayAuthenticationError(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > should create error with default values
	t.Run("default values", func(t *testing.T) {
		var err error = NewGatewayAuthenticationError("", 0, nil, "")
		if !IsGatewayError(err) || !tsErrIsA[*GatewayAuthenticationError](err) {
			t.Fatalf("not a gateway authentication error: %T", err)
		}
		e := err.(*GatewayAuthenticationError)
		if e.GetType() != "authentication_error" || e.Error() != "Authentication failed" || e.GetStatusCode() != 401 || e.Unwrap() != nil {
			t.Fatalf("got type=%q message=%q status=%d cause=%v", e.GetType(), e.Error(), e.GetStatusCode(), e.Unwrap())
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > should create error with custom values
	t.Run("custom values", func(t *testing.T) {
		cause := stderrors.New("Original error")
		e := NewGatewayAuthenticationError("Custom auth failed", 403, cause, "")
		if e.Error() != "Custom auth failed" || e.GetStatusCode() != 403 || e.Unwrap() != cause {
			t.Fatalf("got message=%q status=%d cause=%v", e.Error(), e.GetStatusCode(), e.Unwrap())
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > should be identifiable via instance check
	t.Run("instance check", func(t *testing.T) {
		var err error = NewGatewayAuthenticationError("", 0, nil, "")
		other := stderrors.New("Not a gateway error")
		if !tsErrIsA[*GatewayAuthenticationError](err) || tsErrIsA[*GatewayAuthenticationError](other) || !IsGatewayError(err) {
			t.Fatal("instance checks wrong")
		}
	})
	t.Run("contextual", func(t *testing.T) {
		cases := []struct {
			name         string
			apiKey, oidc bool
			contains     []string
		}{
			// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > createContextualError > should create error for invalid API key only
			{"invalid API key only", true, false, []string{"Invalid API key", "vercel.com/d?to="}},
			// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > createContextualError > should create error for invalid OIDC token only
			{"invalid OIDC token only", false, true, []string{"Invalid OIDC token", "npx vercel link"}},
			// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > createContextualError > should create error for no authentication provided
			{"no authentication provided", false, false, []string{"No authentication provided", "Option 1", "Option 2"}},
			// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > createContextualError > should prioritize API key error when both were provided
			{"both provided", true, true, []string{"Invalid API key", "vercel.com/d?to="}},
			// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAuthenticationError > createContextualError > should create error for neither provided (legacy test)
			{"neither provided (legacy)", false, false, []string{"No authentication provided", "Option 1", "Option 2"}},
		}
		for _, c := range cases {
			c := c
			t.Run(c.name, func(t *testing.T) {
				e := CreateContextualAuthenticationError(c.apiKey, c.oidc, 0, nil, "")
				for _, s := range c.contains {
					if !strings.Contains(e.Error(), s) {
						t.Errorf("message %q does not contain %q", e.Error(), s)
					}
				}
				if e.GetStatusCode() != 401 {
					t.Errorf("status = %d, want 401", e.GetStatusCode())
				}
			})
		}
	})
}
