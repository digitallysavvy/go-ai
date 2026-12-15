package telemetry

import (
	"reflect"
	"strings"
	"testing"
)

// TS packages/google/src/redact-google-tool-credentials.test.ts. redactGoogleToolArgs
// is redactProviderToolArgs with the tool id; withGoogleInteractionsRequestRedaction
// is redactBody (the telemetry view of a request body; the body itself, which is
// what the provider sends, is never modified).

func core17SameMap(a, b map[string]interface{}) bool {
	return reflect.ValueOf(a).Pointer() == reflect.ValueOf(b).Pointer()
}

// TS: packages/google/src/redact-google-tool-credentials.test.ts :: redactGoogleToolArgs > redacts every header value without mutating provider arguments
func TestTSPortCore17GoogleToolArgsRedactsEveryHeaderValue(t *testing.T) {
	args := map[string]interface{}{
		"name": "local-mcp",
		"url":  "https://example.com/mcp",
		"headers": map[string]interface{}{
			"Authorization": "Bearer mcp-private-token",
			"X-Custom-Key":  "mcp-private-key",
		},
		"allowedTools": []interface{}{"getWeather"},
	}
	original := r88carryJSON(t, args)
	want := map[string]interface{}{
		"name": "local-mcp",
		"url":  "https://example.com/mcp",
		"headers": map[string]interface{}{
			"Authorization": "[redacted]",
			"X-Custom-Key":  "[redacted]",
		},
		"allowedTools": []interface{}{"getWeather"},
	}
	got := redactProviderToolArgs("google.mcp_server", args)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %s\nwant %s", r88carryJSON(t, got), r88carryJSON(t, want))
	}
	if r88carryJSON(t, args) != original {
		t.Errorf("provider arguments mutated: %s", r88carryJSON(t, args))
	}
}

// TS: packages/google/src/redact-google-tool-credentials.test.ts :: redactGoogleToolArgs > preserves %s definitions without MCP server headers
func TestTSPortCore17GoogleToolArgsPreservesDefinitionsWithoutHeaders(t *testing.T) {
	// TS it.each rows, in order; `null` is a nil value.
	for _, tc := range []struct {
		id   string
		args map[string]interface{}
	}{
		{"google.mcp_server", map[string]interface{}{"url": "https://example.com/mcp"}},
		{"google.mcp_server", map[string]interface{}{"headers": nil}},
		{"google.google_search", map[string]interface{}{"headers": map[string]interface{}{"Authorization": "Bearer token"}}},
		{"other.tool", map[string]interface{}{"headers": map[string]interface{}{"Authorization": "Bearer token"}}},
	} {
		t.Run(tc.id+" "+r88carryJSON(t, tc.args), func(t *testing.T) {
			// TS toBe: the same object comes back.
			if got := redactProviderToolArgs(tc.id, tc.args); !core17SameMap(got, tc.args) {
				t.Errorf("not the same arguments: %s", r88carryJSON(t, got))
			}
		})
	}
}

// TS: packages/google/src/redact-google-tool-credentials.test.ts :: withGoogleInteractionsRequestRedaction > provides a redacted telemetry view of MCP server request headers
func TestTSPortCore17GoogleInteractionsRequestRedactedView(t *testing.T) {
	body := map[string]interface{}{
		"model": "gemini-2.5-flash",
		"input": []interface{}{map[string]interface{}{"type": "user_input", "content": []interface{}{}}},
		"tools": []interface{}{
			map[string]interface{}{
				"type": "mcp_server",
				"name": "local-mcp",
				"url":  "https://example.com/mcp",
				"headers": map[string]interface{}{
					"Authorization": "Bearer mcp-private-token",
					"X-Custom-Key":  "mcp-private-key",
				},
				"allowed_tools": []interface{}{"getWeather"},
			},
			map[string]interface{}{"type": "google_search"},
		},
	}
	original := r88carryJSON(t, body)
	// The request keeps the credentials; only the telemetry view is redacted.
	if !strings.Contains(original, "mcp-private-token") {
		t.Fatal("the request body lost the credential")
	}
	want := map[string]interface{}{
		"model": "gemini-2.5-flash",
		"input": []interface{}{map[string]interface{}{"type": "user_input", "content": []interface{}{}}},
		"tools": []interface{}{
			map[string]interface{}{
				"type": "mcp_server",
				"name": "local-mcp",
				"url":  "https://example.com/mcp",
				"headers": map[string]interface{}{
					"Authorization": "[redacted]",
					"X-Custom-Key":  "[redacted]",
				},
				"allowed_tools": []interface{}{"getWeather"},
			},
			map[string]interface{}{"type": "google_search"},
		},
	}
	got, changed := redactBody(body)
	if !changed || !reflect.DeepEqual(got, want) {
		t.Errorf("changed = %v\n got %s\nwant %s", changed, r88carryJSON(t, got), r88carryJSON(t, want))
	}
	if r88carryJSON(t, body) != original {
		t.Errorf("body mutated: %s", r88carryJSON(t, body))
	}
}

// TS: packages/google/src/redact-google-tool-credentials.test.ts :: withGoogleInteractionsRequestRedaction > preserves bodies without MCP server credentials: %j
func TestTSPortCore17GoogleInteractionsRequestPreservesBodiesWithoutCredentials(t *testing.T) {
	for _, body := range []map[string]interface{}{
		{},
		{"input": []interface{}{}},
		{"tools": []interface{}{map[string]interface{}{"type": "google_search"}}},
		{"tools": []interface{}{map[string]interface{}{"type": "mcp_server", "url": "https://example.com/mcp"}}},
	} {
		t.Run(r88carryJSON(t, body), func(t *testing.T) {
			// TS toBe: the same object comes back.
			got, changed := redactBody(body)
			gotMap, ok := got.(map[string]interface{})
			if changed || !ok || !core17SameMap(gotMap, body) {
				t.Errorf("changed = %v, same body = %v", changed, ok && core17SameMap(gotMap, body))
			}
		})
	}
}
