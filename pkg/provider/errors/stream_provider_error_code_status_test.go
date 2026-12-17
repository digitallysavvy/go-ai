package errors

import (
	"encoding/json"
	"testing"
)

// TS normalizeStreamProviderError reads a provider stream error's own
// details.code as the HTTP status when no statusCode is given, and derives
// retryability from it (ruling 4).
func TestNewStreamProviderErrorDerivesStatusFromCode(t *testing.T) {
	status := func(n int) *int { return &n }
	cases := []struct {
		name      string
		code      interface{}
		message   string
		explicit  *int
		wantSt    *int
		wantRetry bool
	}{
		{"numeric 429", float64(429), "slow down", nil, status(429), true},
		{"string 503", "503", "x", nil, status(503), true},
		{"json.Number 400", json.Number("400"), "x", nil, status(400), false},
		{"int 500", 500, "x", nil, status(500), true},
		{"code outside 400-599", float64(200), "x", nil, nil, false},
		{"non-numeric code", "RESOURCE_EXHAUSTED", "x", nil, nil, false},
		{"explicit status wins", float64(429), "x", status(400), status(400), false},
		{"message inference when no code status", "bad", "overloaded", nil, status(503), true},
		{"code status beats message inference", float64(400), "overloaded", nil, status(400), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := NewStreamProviderError(tc.message, "p", "error", tc.code, tc.explicit, nil, nil)
			if (e.StatusCode == nil) != (tc.wantSt == nil) || (e.StatusCode != nil && *e.StatusCode != *tc.wantSt) {
				t.Fatalf("StatusCode = %v, want %v", e.StatusCode, tc.wantSt)
			}
			if e.IsRetryable != tc.wantRetry {
				t.Fatalf("IsRetryable = %v, want %v", e.IsRetryable, tc.wantRetry)
			}
		})
	}
}
