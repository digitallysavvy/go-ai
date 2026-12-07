package telemetry

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

type r116v3PanicUnwrap struct{}

func (r116v3PanicUnwrap) Error() string { return "boom" }
func (r116v3PanicUnwrap) Unwrap() error { panic("unwrap") }

type r116v3Named []any

func TestR116v3TypedToolDefinitionListIsRedacted(t *testing.T) {
	const secret = "s3cr3t-r116v3"
	def := func() map[string]any {
		return map[string]any{"id": "openai.mcp", "args": map[string]any{"authorization": secret}}
	}
	for name, tools := range map[string]any{
		"[]map":     []map[string]any{def()},
		"named any": r116v3Named{def()},
		"[]any":     []any{def()},
	} {
		ev := struct{ Tools any }{Tools: tools}
		out := redactCredentials(ev)
		if strings.Contains(fmt.Sprintf("%v", out), secret) {
			t.Errorf("%s: credential left in the copy: %v", name, out)
		}
	}
}

func TestR116v3TypedNilErrorDoesNotPanic(t *testing.T) {
	type ev struct{ Err error }
	var typedNil *providererrors.DownloadError
	in := ev{Err: typedNil}
	out := redactCredentials(in)
	if out.Err != in.Err {
		t.Fatalf("a typed nil error must stay as it is: %#v", out.Err)
	}
}

func TestR116v3PanickingUnwrapIsReplaced(t *testing.T) {
	type ev struct{ Err error }
	out := redactCredentials(ev{Err: r116v3PanicUnwrap{}})
	if out.Err == nil || out.Err.Error() != filteredErrorText || errors.Is(out.Err, r116v3PanicUnwrap{}) {
		t.Fatalf("got %#v", out.Err)
	}
}
