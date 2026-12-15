//go:build tsportred

package bedrock

import (
	"strings"
	"testing"
)

// Failing ports kept under the tsportred tag (finding, see the report).
//
// TS createApiKeyFetchFunction builds combineHeaders(headersWithUserAgent,
// {Authorization: 'Bearer <key>'}) over headers normalised to lower case, so a
// caller-supplied authorization header stays in the request next to the
// API key (two keys, 'authorization' and 'Authorization'); fetch then sends
// them as one combined header value. Go sets the single Authorization header
// to the API key and drops the caller's value.

func tsfAuthorizationValues(h map[string][]string) string {
	return strings.Join(h["Authorization"], ", ")
}

// TS: packages/amazon-bedrock/src/amazon-bedrock-sigv4-fetch.test.ts :: createApiKeyFetchFunction > should override existing Authorization header
func TestTSPortRedAuthorizationOverride(t *testing.T) {
	c, _ := tsfCall(t, Config{Region: "us-east-1", APIKey: "test-api-key-override",
		Headers: map[string]string{"Authorization": "Bearer old-token"}})
	got := tsfAuthorizationValues(c.header)
	if !strings.Contains(got, "Bearer test-api-key-override") || !strings.Contains(got, "Bearer old-token") {
		t.Fatalf("TS keeps both the API key and the caller authorization; got %q", got)
	}
}

// TS: packages/amazon-bedrock/src/inject-fetch-headers.test.ts :: injectFetchHeaders > should inject custom headers into fetch request
func TestTSPortRedInjectCustomAuthorization(t *testing.T) {
	c, _ := tsfCall(t, Config{Region: "us-east-1", APIKey: "test-key",
		Headers: map[string]string{"x-custom-header": "custom-value", "authorization": "Bearer token"}})
	if got := tsfAuthorizationValues(c.header); !strings.Contains(got, "Bearer token") {
		t.Fatalf("TS passes the caller authorization 'Bearer token' through; got %q", got)
	}
}
