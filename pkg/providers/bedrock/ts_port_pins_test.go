package bedrock

import (
	"strings"
	"testing"
)

// Pin tests for documented differences from TS (not ports, no TS directive).
//
// Documented difference: one Authorization header, the configured credential.
// TS createApiKeyFetchFunction keeps a caller-supplied authorization header
// next to its own bearer header; Go sends exactly one Authorization header,
// the configured SDK credential, and the caller's value is not sent anywhere.

func tsfAssertSingleAuthorization(t *testing.T, c *tsfCapture, want, dropped string) {
	t.Helper()
	if got := c.header.Values("Authorization"); len(got) != 1 || got[0] != want {
		t.Fatalf("Authorization values = %q, want exactly [%q]", got, want)
	}
	for name, vals := range c.header {
		for _, v := range vals {
			if strings.Contains(v, dropped) {
				t.Fatalf("caller value %q was sent in header %s: %q", dropped, name, v)
			}
		}
	}
}

// Pins the Go side of TS key 8ace56a85364 (amazon-bedrock-sigv4-fetch.test.ts,
// createApiKeyFetchFunction, "should override existing Authorization header").
func TestPinAPIKeyReplacesCallerAuthorization(t *testing.T) {
	c, _ := tsfCall(t, Config{Region: "us-east-1", APIKey: "test-api-key-override",
		Headers: map[string]string{"Authorization": "Bearer old-token"}})
	tsfAssertSingleAuthorization(t, c, "Bearer test-api-key-override", "old-token")
}

// Pins the Go side of TS key f1f2b3e9e60f (inject-fetch-headers.test.ts,
// injectFetchHeaders, "should inject custom headers into fetch request").
func TestPinAPIKeyReplacesCallerLowercaseAuthorization(t *testing.T) {
	c, _ := tsfCall(t, Config{Region: "us-east-1", APIKey: "test-key",
		Headers: map[string]string{"x-custom-header": "custom-value", "authorization": "Bearer token"}})
	if c.header.Get("X-Custom-Header") != "custom-value" {
		t.Fatalf("custom header lost: %v", c.header)
	}
	tsfAssertSingleAuthorization(t, c, "Bearer test-key", "Bearer token")
}
