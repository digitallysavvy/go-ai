package providerutils

import (
	"errors"
	"testing"
)

// Ruling 57: TS getErrorMessage(error) is error.toString()
// (packages/provider/src/errors/get-error-message.ts); JS
// Error.prototype.toString gives the name alone for an empty message and
// the message alone for an empty name.

type v060p2NamedError struct{ name, msg string }

func (e v060p2NamedError) Error() string     { return e.msg }
func (e v060p2NamedError) ErrorName() string { return e.name }

// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should return just the error name when message is empty
func TestV060platform2ToolErrorTextEmptyMessage(t *testing.T) {
	if got := ToolErrorText(errors.New("")); got != "Error" {
		t.Fatalf("ToolErrorText = %q, want %q", got, "Error")
	}
}

// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should return just the type name when TypeError message is empty
func TestV060platform2ToolErrorTextEmptyTypeErrorMessage(t *testing.T) {
	if got := ToolErrorText(v060p2NamedError{"TypeError", ""}); got != "TypeError" {
		t.Fatalf("ToolErrorText = %q, want %q", got, "TypeError")
	}
}

// TS: packages/provider/src/errors/get-error-message.test.ts :: getErrorMessage > Error instances > should handle custom error subclass with empty message
func TestV060platform2ToolErrorTextEmptyCustomErrorMessage(t *testing.T) {
	if got := ToolErrorText(v060p2NamedError{"CustomError", ""}); got != "CustomError" {
		t.Fatalf("ToolErrorText = %q, want %q", got, "CustomError")
	}
}

// JS Error.prototype.toString with an empty name gives the message alone;
// both set keep "<name>: <message>".
func TestV060platform2ToolErrorTextEmptyName(t *testing.T) {
	if got := ToolErrorText(v060p2NamedError{"", "boom"}); got != "boom" {
		t.Fatalf("ToolErrorText = %q, want %q", got, "boom")
	}
	if got := ToolErrorText(v060p2NamedError{"CustomError", "custom failure"}); got != "CustomError: custom failure" {
		t.Fatalf("ToolErrorText = %q", got)
	}
}
