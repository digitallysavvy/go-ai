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
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
)

// maxPanicText bounds the panic value quoted in a MarshalPanicError.
const maxPanicText = 200

// MarshalPanicError is the error of a value whose own MarshalJSON or
// MarshalText method panicked while it was being encoded.
type MarshalPanicError struct {
	// Text is the panic value, printed through cycleguard.Sprint and cut to
	// a bounded length.
	Text string
}

func (e *MarshalPanicError) Error() string {
	return "a marshaler method panicked: " + e.Text
}

// Unwrap makes errors.Is(err, cycleguard.ErrMarshalPanic) true, the one
// sentinel every recovering encoder of the SDK reports.
func (e *MarshalPanicError) Unwrap() error { return cycleguard.ErrMarshalPanic }

// StdMarshalRecovering is json.Marshal that returns a panic raised by a value's
// own MarshalJSON / MarshalText method as a *MarshalPanicError. encoding/json
// runs nothing but the encoded values' methods and its own code, so the
// recover covers exactly the caller's methods. It is the form of Marshal for
// the option walkers, which read typed option values through encoding/json
// (HTML escaping, a NaN is an error).
func StdMarshalRecovering(v interface{}) ([]byte, error) {
	return recovering(json.Marshal, v)
}

func recovering(marshal func(interface{}) ([]byte, error), v interface{}) (b []byte, err error) {
	defer func() {
		if r := recover(); r != nil {
			b, err = nil, panicError(r)
		}
	}()
	b, err = marshal(v)
	if err != nil {
		err = inspectable(err)
	}
	return b, err
}

// inspectable returns err when every inspection the SDK makes of it (its text
// and the errors.Is / errors.As walks over its chain) returns, and a
// *MarshalPanicError when one of them panics. encoding/json hands back the
// error a value's own MarshalJSON / MarshalText method returned (wrapped in a
// *json.MarshalerError), and that error type is the caller's: its Error, Is,
// As or Unwrap method is run by the first code that looks at the error, which
// is on an SDK goroutine for the writers and keep-alives that encode caller
// values. The probe runs those inspections inside the recover, so the error
// that leaves the encoder can be inspected without a fault.
func inspectable(err error) error {
	// Isolated: a runtime.Goexit of one of the methods is survived too (the
	// encoder can run on a goroutine of the SDK that nothing else guards). It is
	// the error path only, so the helper goroutine costs the encode nothing.
	f := guard.CallIsolated(context.Background(), "error returned by a marshaler method", func() {
		var unsupported *json.UnsupportedValueError
		_ = err.Error()
		_ = errors.As(err, &unsupported)
		_ = errors.Is(err, context.Canceled)
	}, nil)
	if f == nil {
		return err
	}
	return &MarshalPanicError{Text: boundText("the error a marshaler method returned panicked when inspected: " + f.Text)}
}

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
// A panic raised by a value's own MarshalJSON / MarshalText method is returned
// as a *MarshalPanicError, never raised to the caller, except
// http.ErrAbortHandler, which is re-panicked.
func Marshal(v interface{}) ([]byte, error) {
	return marshalNullable(v)
}

func marshalNullable(v interface{}) ([]byte, error) {
	b, err := marshal(v)
	if err == nil {
		return b, nil
	}
	var unsupported *json.UnsupportedValueError
	if !errors.As(err, &unsupported) || !unsupported.Value.IsValid() {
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
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if _, err := recovering(func(v interface{}) ([]byte, error) { return nil, enc.Encode(v) }, v); err != nil {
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
