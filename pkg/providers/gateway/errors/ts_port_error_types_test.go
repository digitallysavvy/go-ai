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

func contains(s, sub string) bool { return len(sub) == 0 || indexOf(s, sub) >= 0 }

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestTSPortGatewayInvalidRequestError(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayInvalidRequestError > should create error with default values
	t.Run("default values", func(t *testing.T) {
		e := NewGatewayInvalidRequestError("", 0, nil, "")
		if e.GetType() != "invalid_request_error" || e.Error() != "Invalid request" || e.GetStatusCode() != 400 {
			t.Fatalf("got %q %q %d", e.GetType(), e.Error(), e.GetStatusCode())
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayInvalidRequestError > should create error with custom values
	t.Run("custom values", func(t *testing.T) {
		e := NewGatewayInvalidRequestError("Missing required field", 422, nil, "")
		if e.Error() != "Missing required field" || e.GetStatusCode() != 422 {
			t.Fatalf("got %q %d", e.Error(), e.GetStatusCode())
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayInvalidRequestError > should be identifiable via instance check
	t.Run("instance check", func(t *testing.T) {
		var err error = NewGatewayInvalidRequestError("", 0, nil, "")
		if !tsErrIsA[*GatewayInvalidRequestError](err) || tsErrIsA[*GatewayAuthenticationError](err) || !IsGatewayError(err) {
			t.Fatal("instance checks wrong")
		}
	})
}

func TestTSPortGatewayRateLimitError(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayRateLimitError > should create error with default values
	t.Run("default values", func(t *testing.T) {
		e := NewGatewayRateLimitError("", 0, nil, "")
		if e.GetType() != "rate_limit_exceeded" || e.Error() != "Rate limit exceeded" || e.GetStatusCode() != 429 {
			t.Fatalf("got %q %q %d", e.GetType(), e.Error(), e.GetStatusCode())
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayRateLimitError > should be identifiable via instance check
	t.Run("instance check", func(t *testing.T) {
		var err error = NewGatewayRateLimitError("", 0, nil, "")
		if !tsErrIsA[*GatewayRateLimitError](err) || !IsGatewayError(err) {
			t.Fatal("instance checks wrong")
		}
	})
}

func TestTSPortGatewayAccessPolicyDeniedError(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAccessPolicyDeniedError > should create error with default values
	t.Run("default values", func(t *testing.T) {
		e := NewGatewayAccessPolicyDeniedError("", 0, nil, "", nil, nil, nil)
		if e.GetType() != "access_policy_denied" || e.Error() != "Access policy denied" || e.GetStatusCode() != 403 || e.IsRetryable() {
			t.Fatalf("got %q %q %d retryable=%v", e.GetType(), e.Error(), e.GetStatusCode(), e.IsRetryable())
		}
		if e.PolicyIDs != nil || e.RemovedModels != nil || e.RemovedProviders != nil {
			t.Fatalf("details set: %v %v %v", e.PolicyIDs, e.RemovedModels, e.RemovedProviders)
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayAccessPolicyDeniedError > should be distinguishable from GatewayForbiddenError
	t.Run("distinguishable from forbidden", func(t *testing.T) {
		var denied error = NewGatewayAccessPolicyDeniedError("", 0, nil, "", nil, nil, nil)
		var forbidden error = NewGatewayForbiddenError("", 0, nil, "")
		if !tsErrIsA[*GatewayAccessPolicyDeniedError](denied) || !IsGatewayError(denied) ||
			tsErrIsA[*GatewayForbiddenError](denied) || tsErrIsA[*GatewayAccessPolicyDeniedError](forbidden) {
			t.Fatal("instance checks wrong")
		}
	})
}

func TestTSPortGatewayModelNotFoundError(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayModelNotFoundError > should create error with default values
	t.Run("default values", func(t *testing.T) {
		e := NewGatewayModelNotFoundError("", 0, "", nil, "")
		if e.GetType() != "model_not_found" || e.Error() != "Model not found" || e.GetStatusCode() != 404 || e.ModelID != "" {
			t.Fatalf("got %q %q %d %q", e.GetType(), e.Error(), e.GetStatusCode(), e.ModelID)
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayModelNotFoundError > should create error with model ID
	t.Run("with model id", func(t *testing.T) {
		e := NewGatewayModelNotFoundError("Model gpt-4 not found", 0, "gpt-4", nil, "")
		if e.Error() != "Model gpt-4 not found" || e.ModelID != "gpt-4" {
			t.Fatalf("got %q %q", e.Error(), e.ModelID)
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayModelNotFoundError > should be identifiable via instance check
	t.Run("instance check", func(t *testing.T) {
		var err error = NewGatewayModelNotFoundError("", 0, "", nil, "")
		if !tsErrIsA[*GatewayModelNotFoundError](err) || !IsGatewayError(err) {
			t.Fatal("instance checks wrong")
		}
	})
}

func TestTSPortGatewayInternalServerError(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayInternalServerError > should create error with default values
	t.Run("default values", func(t *testing.T) {
		e := NewGatewayInternalServerError("", 0, nil, "")
		if e.GetType() != "internal_server_error" || e.Error() != "Internal server error" || e.GetStatusCode() != 500 {
			t.Fatalf("got %q %q %d", e.GetType(), e.Error(), e.GetStatusCode())
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayInternalServerError > should be identifiable via instance check
	t.Run("instance check", func(t *testing.T) {
		var err error = NewGatewayInternalServerError("", 0, nil, "")
		if !tsErrIsA[*GatewayInternalServerError](err) || !IsGatewayError(err) {
			t.Fatal("instance checks wrong")
		}
	})
}

func TestTSPortGatewayIsRetryable(t *testing.T) {
	cases := []struct {
		name string
		err  GatewayError
		want bool
	}{
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be true for GatewayInternalServerError (500)
		{"internal server error (500)", NewGatewayInternalServerError("", 0, nil, ""), true},
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be true for GatewayRateLimitError (429)
		{"rate limit error (429)", NewGatewayRateLimitError("", 0, nil, ""), true},
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be true for GatewayTimeoutError (408)
		{"timeout error (408)", NewGatewayTimeoutError(0, "", "", nil), true},
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be true for status codes >= 500
		{"internal server error with 503", NewGatewayInternalServerError("", 503, nil, ""), true},
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be false for GatewayAuthenticationError (401)
		{"authentication error (401)", NewGatewayAuthenticationError("", 0, nil, ""), false},
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be false for GatewayInvalidRequestError (400)
		{"invalid request error (400)", NewGatewayInvalidRequestError("", 0, nil, ""), false},
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be false for GatewayModelNotFoundError (404)
		{"model not found error (404)", NewGatewayModelNotFoundError("", 0, "", nil, ""), false},
		// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: isRetryable > should be true for GatewayResponseError (502)
		{"response error (502)", NewGatewayResponseError("", 0, nil, nil, nil, ""), true},
	}
	for _, c := range cases {
		c := c
		t.Run(c.name, func(t *testing.T) {
			if got := c.err.IsRetryable(); got != c.want {
				t.Fatalf("IsRetryable = %v, want %v (status %d)", got, c.want, c.err.GetStatusCode())
			}
		})
	}
}

func TestTSPortGatewayResponseError(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayResponseError > should create error with default values
	t.Run("default values", func(t *testing.T) {
		e := NewGatewayResponseError("", 0, nil, nil, nil, "")
		if e.GetType() != "response_error" || e.Error() != "Invalid response from Gateway" || e.GetStatusCode() != 502 || e.Response != nil || e.ValidationError != nil {
			t.Fatalf("got %q %q %d %v %v", e.GetType(), e.Error(), e.GetStatusCode(), e.Response, e.ValidationError)
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayResponseError > should create error with response and validation error details
	t.Run("response and validation error", func(t *testing.T) {
		response := map[string]interface{}{"invalidField": "value"}
		validation := stderrors.New("issues: error: Required")
		e := NewGatewayResponseError("Custom parsing error", 422, response, validation, nil, "")
		got, _ := e.Response.(map[string]interface{})
		if e.Error() != "Custom parsing error" || e.GetStatusCode() != 422 || len(got) != 1 || got["invalidField"] != "value" || e.ValidationError != validation {
			t.Fatalf("got %q %d %v %v", e.Error(), e.GetStatusCode(), e.Response, e.ValidationError)
		}
	})
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: GatewayResponseError > should be identifiable via instance check
	t.Run("instance check", func(t *testing.T) {
		var err error = NewGatewayResponseError("", 0, nil, nil, nil, "")
		if !tsErrIsA[*GatewayResponseError](err) || !IsGatewayError(err) {
			t.Fatal("instance checks wrong")
		}
	})
}

func TestTSPortGatewayErrorInheritance(t *testing.T) {
	// TS: packages/gateway/src/errors/gateway-error-types.test.ts :: Error inheritance chain > should maintain proper inheritance
	t.Run("inheritance chain", func(t *testing.T) {
		var err error = NewGatewayAuthenticationError("", 0, nil, "")
		var asGateway GatewayError
		if !stderrors.As(err, &asGateway) || !tsErrIsA[*GatewayAuthenticationError](err) {
			t.Fatal("inheritance chain wrong")
		}
	})
}
