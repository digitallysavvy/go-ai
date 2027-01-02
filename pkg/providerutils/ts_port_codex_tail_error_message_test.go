package providerutils

import (
	"errors"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type codexTailNamedError struct{ name, message string }

func (e codexTailNamedError) Error() string     { return e.message }
func (e codexTailNamedError) ErrorName() string { return e.name }

func TestTSPortCodexTailErrorMessage(t *testing.T) {
	cases := []struct {
		name  string
		input any
		want  string
	}{
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > null and undefined > should return "unknown error" for null
		{"null", nil, "unknown error"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > null and undefined > should return "unknown error" for undefined
		{"undefined", nil, "unknown error"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > string errors > should return the string as-is
		{"string", "something went wrong", "something went wrong"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > string errors > should return an empty string as-is
		{"empty_string", "", ""},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should include the Error type prefix for a basic Error
		{"error", errors.New("API crashed"), "Error: API crashed"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should include the TypeError prefix
		{"type_error", codexTailNamedError{"TypeError", "invalid argument"}, "TypeError: invalid argument"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should include the RangeError prefix
		{"range_error", codexTailNamedError{"RangeError", "out of bounds"}, "RangeError: out of bounds"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should handle custom error subclasses
		{"custom_error", codexTailNamedError{"CustomError", "custom failure"}, "CustomError: custom failure"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > other types > should JSON.stringify plain objects
		{"object", struct {
			Code   string `json:"code"`
			Detail string `json:"detail"`
		}{Code: "FAIL", Detail: "oops"}, `{"code":"FAIL","detail":"oops"}`},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > other types > should JSON.stringify numbers
		{"number", 42, "42"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > other types > should JSON.stringify booleans
		{"boolean", false, "false"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > other types > should JSON.stringify arrays
		{"array", []string{"a", "b"}, `["a","b"]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolErrorMessage(types.ToolErrorContent{Error: tc.input}); got != tc.want {
				t.Fatalf("error message = %q, want %q", got, tc.want)
			}
		})
	}
}

type codexTailAPIError struct {
	codexTailNamedError
	code int
}

// ToolErrorText overrides the default error-to-string conversion.
func (e codexTailAPIError) ToolErrorText() string {
	return fmt.Sprintf("API Error %d: %s", e.code, e.message)
}

// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should respect custom toString() overrides
func TestTSPortCodexTailErrorMessageOverride(t *testing.T) {
	input := codexTailAPIError{codexTailNamedError{"MyApiError", "rate limited"}, 429}
	if got := toolErrorMessage(types.ToolErrorContent{Error: input}); got != "API Error 429: rate limited" {
		t.Fatalf("error message = %q, want API Error 429: rate limited", got)
	}
}
