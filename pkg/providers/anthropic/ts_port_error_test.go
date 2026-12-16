package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// Ports of packages/anthropic/src/anthropic-error.test.ts. TS validates the
// error body with anthropicErrorDataSchema; Go has no standalone schema
// accessor, so the same body is returned by the API (HTTP 400) and the
// ProviderError built from it is asserted: its Message and parsed Data (the
// value TS puts in result.value). Go idiom: the zod "success" is an error
// whose Message and Data carry the parsed error.

func tsErrorCall(t *testing.T, body string) *providererrors.ProviderError {
	t.Helper()
	f := &tsFilesFake{respond: func(*http.Request) (int, http.Header, []byte) {
		return 400, http.Header{"Content-Type": {"application/json"}}, []byte(body)
	}}
	m := tsProviderModel(t, f, Config{APIKey: "test-api-key", BaseURL: tsFilesBase})
	_, err := m.DoGenerate(context.Background(), tsProviderPrompt())
	var pe *providererrors.ProviderError
	if !errors.As(err, &pe) {
		t.Fatalf("err = %v (%T), want ProviderError", err, err)
	}
	return pe
}

// TS: packages/anthropic/src/anthropic-error.test.ts :: anthropicError > anthropicErrorDataSchema > keeps the error message when details evolve: %j
func TestTSPortErrorKeepsMessageWhenDetailsEvolve(t *testing.T) {
	cases := []struct {
		name, details string
		wantCode      bool
	}{
		{"unsupported array", `{"error_code":"thread_not_found","unsupported":[{"future":true}]}`, true},
		{"unknown field", `{"error_code":"thread_not_found","unknown_field":"future"}`, true},
		{"future details shape", `"future details shape"`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pe := tsErrorCall(t, `{"type":"error","error":{"type":"not_found_error","message":"Thread not found","details":`+c.details+`}}`)
			if pe.Message != "Thread not found" {
				t.Errorf("message = %q", pe.Message)
			}
			if c.wantCode {
				b, _ := json.Marshal(pe.Data)
				var d struct {
					Error struct {
						Details struct {
							ErrorCode string `json:"error_code"`
						} `json:"details"`
					} `json:"error"`
				}
				if err := json.Unmarshal(b, &d); err != nil || d.Error.Details.ErrorCode != "thread_not_found" {
					t.Errorf("data = %s, want details.error_code thread_not_found", b)
				}
			}
		})
	}
}

// TS: packages/anthropic/src/anthropic-error.test.ts :: anthropicError > anthropicErrorDataSchema > should parse overloaded error
func TestTSPortErrorParsesOverloaded(t *testing.T) {
	pe := tsErrorCall(t, `{"type":"error","error":{"details":null,"type":"overloaded_error","message":"Overloaded"}}`)
	b, _ := json.Marshal(pe.Data)
	if string(b) != `{"error":{"details":null,"message":"Overloaded","type":"overloaded_error"},"type":"error"}` {
		t.Errorf("data = %s", b)
	}
	if pe.Message != "Overloaded" {
		t.Errorf("message = %q", pe.Message)
	}
}
