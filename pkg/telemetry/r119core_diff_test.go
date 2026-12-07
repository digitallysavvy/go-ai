package telemetry

// Round 119 core: byte differential of redaction between two trees. The file
// runs unchanged in the round-118 tip and in an export of a774400df; with
// R119_REDACT_OUT set it writes the redacted output (exact text) of every
// generated case of the r115 generator (templates x encodings x marker
// positions) plus typed values with error fields. The two files must be
// identical.

import (
	"errors"
	"fmt"
	"os"
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

type r119diffEvent struct {
	Name  string
	Error error
	Body  any
}

type r119diffWrapErr struct{ inner error }

func (e r119diffWrapErr) Error() string { return "wrap: " + e.inner.Error() }
func (e r119diffWrapErr) Unwrap() error { return e.inner }

func TestR119coreRedactionDifferentialDump(t *testing.T) {
	out := os.Getenv("R119_REDACT_OUT")
	if out == "" {
		t.Skip("R119_REDACT_OUT not set")
	}
	f, err := os.Create(out)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	cases := 0
	for _, tpl := range r115redactTemplates() {
		clean := r115redactClone(tpl.tree).(map[string]interface{})
		for _, enc := range r115redactEncodings() {
			for _, pos := range r115redactPositions(tpl) {
				variant := pos.mutate().(map[string]interface{})
				body, _ := enc.build(variant, clean)
				res, changed := redactBody(body)
				_, _ = fmt.Fprintf(f, "%s|%s|%s|%v|%s\n", tpl.name, enc.name, pos.desc, changed, r115redactText(res))
				cases++
				// the same body inside an event next to error fields of every shape
				for ei, e := range []error{
					nil,
					errors.New("plain"),
					r119diffWrapErr{errors.New("inner")},
					errors.Join(errors.New("a"), errors.New("b")),
					fmt.Errorf("ctx: %w", &providererrors.ProviderError{Message: "m", ResponseHeaders: map[string]string{"Authorization": "Bearer sk-r119"}}),
					fmt.Errorf("dl: %w", &providererrors.DownloadError{URL: "https://u:pw@example.com/x?token=abc", Message: "bad"}),
				} {
					ev := &r119diffEvent{Name: "e", Error: e, Body: body}
					rv, ch := redactAnyValue(reflect.ValueOf(ev))
					text := "unchanged"
					if ch {
						r := rv.Interface().(*r119diffEvent)
						es := "<nil>"
						if r.Error != nil {
							es = fmt.Sprintf("%T:%v", r.Error, r.Error)
						}
						text = es + "|" + r115redactText(r.Body)
					}
					_, _ = fmt.Fprintf(f, "ev%d|%v|%s\n", ei, ch, text)
					cases++
				}
			}
		}
	}
	t.Logf("%d cases", cases)
}
