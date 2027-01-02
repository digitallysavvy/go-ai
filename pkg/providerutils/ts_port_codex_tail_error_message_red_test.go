//go:build tsportred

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
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should return just the error name when message is empty
		{"error", errors.New(""), "Error"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should return just the type name when TypeError message is empty
		{"type_error", codexTailNamedError{"TypeError", ""}, "TypeError"},
		// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should handle custom error subclass with empty message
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
