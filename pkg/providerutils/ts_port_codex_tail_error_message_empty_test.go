package providerutils

import (
	"errors"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestTSPortCodexTailEmptyErrorMessage(t *testing.T) {
	cases := []struct {
		name  string
		input error
		want  string
	}{
		// Second port of the TS case packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should return just the error name when message is empty
		// (its directive is on TestV060platform2ToolErrorTextEmptyMessage, v060platform2_tool_error_text_test.go).
		{"error", errors.New(""), "Error"},
		// Second port of the TS case packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should return just the type name when TypeError message is empty
		// (its directive is on TestV060platform2ToolErrorTextEmptyTypeErrorMessage, v060platform2_tool_error_text_test.go).
		{"type_error", codexTailNamedError{"TypeError", ""}, "TypeError"},
		// Second port of the TS case packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should handle custom error subclass with empty message
		// (its directive is on TestV060platform2ToolErrorTextEmptyCustomErrorMessage, v060platform2_tool_error_text_test.go).
		{"custom_error", codexTailNamedError{"CustomError", ""}, "CustomError"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := toolErrorMessage(types.ToolErrorContent{Error: tc.input}); got != tc.want {
				t.Fatalf("error message = %q, want %q", got, tc.want)
			}
		})
	}
}
