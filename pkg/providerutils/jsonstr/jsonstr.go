// Package jsonstr serializes values like JavaScript's JSON.stringify: HTML
// characters (<, > and &) stay literal instead of being escaped as < etc.
// Use it for JSON text the model sees (tool-call arguments, tool results).
package jsonstr

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// maxPanicText bounds the panic value quoted in a MarshalPanicError.
const maxPanicText = 200

// MarshalPanicError reports a fault in a marshaler method or in an
// inspection of the error it returned.
type MarshalPanicError struct {
	// Text is a bounded description of the panic or runtime.Goexit.
	Text string
}

func (e *MarshalPanicError) Error() string {
	return "a marshaler method panicked: " + e.Text
}

// Unwrap makes errors.Is(err, cycleguard.ErrMarshalPanic) true, the one
// sentinel every recovering encoder of the SDK reports.
func (e *MarshalPanicError) Unwrap() error { return cycleguard.ErrMarshalPanic }

// StdMarshalRecovering is json.Marshal with marshaler panics returned as
// *MarshalPanicError. On Go 1.27, when the encoder can invoke caller methods,
// it also turns runtime.Goexit into that error. It keeps standard JSON
// semantics (HTML escaping, a NaN is an error).
func StdMarshalRecovering(v interface{}) ([]byte, error) {
	mayCall, err := cycleguard.CheckRecoveringEncode(v)
	if err != nil {
		return nil, err
	}
	return recovering(json.Marshal, v, mayCall)
}

func recovering(marshal func(interface{}) ([]byte, error), v interface{}, mayCall bool) (b []byte, err error) {
	if mayCall {
		return recoveringIsolated(marshal, v)
	}
	defer func() {
		if r := recover(); r != nil {
			b, err = nil, panicError(r)
		}
	}()
	b, err = marshal(v)
	if err != nil && !safeMarshalCause(err) {
		safe, f := guard.Inspect(context.Background(), "error returned by a marshaler method", err, func(e error) error {
			return inspectMarshalError(e)
		})
		if f != nil {
			return nil, marshalFault(f)
		}
		err = safe
	}
	return b, err
}

func recoveringIsolated(marshal func(interface{}) ([]byte, error), v interface{}) (b []byte, err error) {
	// On Go 1.27, encoding/json may itself call Is or Unwrap on an
	// error returned by a marshaler. The encoder has no cancellation
	// contract, so the caller waits for the whole call to finish.
	f := guard.CallIsolated(context.Background(), "encode JSON", func() {
		b, err = marshal(v)
		if err != nil {
			err = inspectMarshalError(err)
		}
	}, nil)
	if f != nil {
		return nil, marshalFault(f)
	}
	return b, err
}

func marshalFault(f *guard.Fault) error {
	if f.ValueIs(http.ErrAbortHandler) {
		panic(http.ErrAbortHandler)
	}
	if f.Kind == guard.Panic {
		return &MarshalPanicError{Text: boundText(f.Text)}
	}
	return &MarshalPanicError{Text: boundText(f.Error())}
}

var (
	plainErrorType = reflect.TypeOf(errors.New(""))
	nativeType     = reflect.TypeOf(reflect.TypeFor[int]())
)

func safeMarshalCause(err error) bool {
	switch e := err.(type) {
	case *json.SyntaxError:
		return e != nil
	case *json.UnsupportedTypeError:
		return e != nil && reflect.TypeOf(e.Type) == nativeType
	case *json.UnsupportedValueError:
		return e != nil
	case *MarshalPanicError:
		return e != nil
	}
	return reflect.TypeOf(err) == plainErrorType && !reflect.ValueOf(err).IsNil() ||
		err == context.DeadlineExceeded
}

// inspectMarshalError runs only under a guard. Preserve the stdlib error
// wrapper, including its original method name, and immutable leaf causes.
// An arbitrary caller error cannot safely retain its methods after return:
// even a successful read says nothing about its next invocation.
func inspectMarshalError(err error) error {
	if m, ok := err.(*json.MarshalerError); ok && m != nil && m.Err != nil && reflect.TypeOf(m.Type) == nativeType {
		out := *m
		out.Err = inspectMarshalCause(m.Err)
		return &out
	}
	return inspectMarshalCause(err)
}

func inspectMarshalCause(err error) error {
	if err == nil || safeMarshalCause(err) {
		return err
	}
	// Keep detecting faults in the inspections callers of the recovering
	// encoders have historically performed. Retain the match needed by
	// the nonfinite retry without retaining the caller's wrapper.
	var unsupported *json.UnsupportedValueError
	var cause error
	if errwalk.AsTarget(err, &unsupported) && unsupported != nil {
		snapshot := *unsupported
		cause = &snapshot
	}
	if errwalk.Is(err, context.Canceled) {
		if cause == nil {
			cause = context.Canceled
		} else {
			cause = errors.Join(cause, context.Canceled)
		}
	}
	message := err.Error()
	if cause == nil {
		return errors.New(message)
	}
	return &inspectedMarshalCause{message: message, cause: cause}
}

type inspectedMarshalCause struct {
	message string
	cause   error
}

func (e *inspectedMarshalCause) Error() string { return e.message }

func (e *inspectedMarshalCause) Unwrap() error { return e.cause }

// panicError is the error for a panic r raised under an encoder call; it
// re-panics http.ErrAbortHandler, which is not a property of the value.
func panicError(r interface{}) error {
	if r == http.ErrAbortHandler { //nolint:errorlint // the sentinel panic value itself
		panic(r)
	}
	return &MarshalPanicError{Text: boundText(cycleguard.PanicText(r))}
}

// boundText cuts t to maxPanicText bytes (at a character boundary).
func boundText(t string) string {
	if len(t) > maxPanicText {
		t = t[:maxPanicText]
		for !utf8.ValidString(t) {
			t = t[:len(t)-1]
		}
		t += "..."
	}
	return t
}

// Marshal is json.Marshal without HTML escaping and without a trailing
// newline. U+2028 and U+2029 are written as is, like JSON.stringify (Go's
// encoder always escapes them). A NaN or +-Inf float anywhere encoding/json
// reaches (an interface{} or map value, a struct field, a slice element) is
// written as null, as JSON.stringify writes it, where json.Marshal fails the
// whole value with an UnsupportedValueError. A negative-zero float is
// written as 0, as JSON.stringify writes -0.
//
// A fault in a marshaler or its error inspection is reported in the same
// way as StdMarshalRecovering. A panic of http.ErrAbortHandler is re-raised.
func Marshal(v interface{}) ([]byte, error) {
	return marshalNullable(v)
}

func marshalNullable(v interface{}) ([]byte, error) {
	b, err := marshal(v)
	if err == nil {
		return b, nil
	}
	var unsupported *json.UnsupportedValueError
	if !errwalk.AsTarget(err, &unsupported) || unsupported == nil || !unsupported.Value.IsValid() {
		return nil, err
	}
	switch unsupported.Value.Kind() {
	case reflect.Float32, reflect.Float64:
	default:
		return nil, err
	}
	out, ok, perr := marshalNullNonFinite(v)
	if perr != nil {
		return nil, perr
	}
	if ok {
		return out, nil
	}
	return nil, err
}

func marshal(v interface{}) ([]byte, error) {
	// A value that reaches itself through pointers alone is an error from
	// encoding/json up to Go 1.26; on Go 1.27 it would not stop (see cycleguard.CheckEncode).
	mayCall, err := cycleguard.CheckRecoveringEncode(v)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if _, err := recovering(func(v interface{}) ([]byte, error) { return nil, enc.Encode(v) }, v, mayCall); err != nil {
		return nil, err
	}
	return positiveZero(unescapeLineSeparators(bytes.TrimRight(buf.Bytes(), "\n"))), nil
}

// positiveZero rewrites each number token `-0` (a negative-zero float, which
// encoding/json writes with its sign) as `0`, as JSON.stringify writes -0.
func positiveZero(b []byte) []byte {
	if !bytes.Contains(b, []byte("-0")) {
		return b
	}
	out, _ := rewriteNumberTokens(b, func(tok []byte) ([]byte, bool) {
		if string(tok) == "-0" {
			return []byte("0"), true
		}
		return nil, false
	})
	return out
}

var (
	escapedLineSeparator      = []byte(`\u2028`)
	escapedParagraphSeparator = []byte(`\u2029`)
)

// unescapeLineSeparators replaces the escapes \u2028 and \u2029 the Go
// encoder writes with the characters themselves. An escape is only a real one
// when an even number of backslashes precedes its own backslash; `\\u2028` is
// a backslash followed by the text "u2028".
func unescapeLineSeparators(b []byte) []byte {
	if !bytes.Contains(b, escapedLineSeparator) && !bytes.Contains(b, escapedParagraphSeparator) {
		return b
	}
	out := make([]byte, 0, len(b))
	for i := 0; i < len(b); {
		if b[i] != '\\' {
			out = append(out, b[i])
			i++
			continue
		}
		// b[i] starts an escape sequence (the encoder escapes every
		// backslash it writes), so look at the pair.
		if i+6 <= len(b) && b[i+1] == 'u' && b[i+2] == '2' && b[i+3] == '0' && b[i+4] == '2' && (b[i+5] == '8' || b[i+5] == '9') {
			if b[i+5] == '8' {
				out = append(out, "\u2028"...)
			} else {
				out = append(out, "\u2029"...)
			}
			i += 6
			continue
		}
		if i+1 >= len(b) {
			out = append(out, b[i])
			break
		}
		out = append(out, b[i], b[i+1])
		i += 2
	}
	return out
}
