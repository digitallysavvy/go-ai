package telemetry

import (
	"reflect"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// A struct-valued error (not a pointer) and a typed-nil pointer error whose
// Unwrap dereferences its receiver are errors with nothing to redact: they come
// back as they were, not as the placeholder. Kills redact_credentials.go
// redactErrorValueInner `rv.Kind() == reflect.Pointer` -> `!=`.
type redactShapeValueErr struct{ msg string }

func (e redactShapeValueErr) Error() string { return e.msg }

type redactShapeNilUnwrapErr struct{ inner error }

func (e *redactShapeNilUnwrapErr) Error() string { return "nil unwrap" }
func (e *redactShapeNilUnwrapErr) Unwrap() error { return e.inner }

type redactShapeHolder struct{ Err error }

func TestRedactErrorValueLeavesAStructValuedAndATypedNilErrorAlone(t *testing.T) {
	var typedNil *redactShapeNilUnwrapErr
	for name, e := range map[string]error{
		"struct value":                 redactShapeValueErr{msg: "plain"},
		"typed nil with a bad Unwrap":  typedNil,
		"non-nil pointer, no download": &redactShapeNilUnwrapErr{},
	} {
		h := redactShapeHolder{Err: e}
		f := reflect.ValueOf(&h).Elem().Field(0)
		got, replaced := redactErrorValue(f)
		if replaced {
			t.Errorf("%s: the error was replaced by %v", name, got)
			continue
		}
		if got.Interface() != e {
			t.Errorf("%s: got %v, want the error itself", name, got)
		}
	}
}

// A wrapper whose Unwrap yields a typed nil *DownloadError.
type redactShapeWrapsNilDownload struct{}

func (redactShapeWrapsNilDownload) Error() string { return "wraps a nil download error" }
func (redactShapeWrapsNilDownload) Unwrap() error {
	var d *providererrors.DownloadError
	return d
}

func TestRedactErrorValueTypedNilDownloadErrorInTheChain(t *testing.T) {
	h := redactShapeHolder{Err: redactShapeWrapsNilDownload{}}
	f := reflect.ValueOf(&h).Elem().Field(0)
	got, replaced := redactErrorValue(f)
	if replaced || got.Interface() != h.Err {
		t.Errorf("replaced=%v got=%v, want the error itself: a typed nil download error holds no URL", replaced, got)
	}
}
