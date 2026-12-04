// Package jsonstr serializes values like JavaScript's JSON.stringify: HTML
// characters (<, > and &) stay literal instead of being escaped as < etc.
// Use it for JSON text the model sees (tool-call arguments, tool results).
package jsonstr

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"reflect"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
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

// recovering runs marshal on a goroutine of its own: a marshaler that ends
// its goroutine with runtime.Goexit (a t.Fatal in a MarshalJSON) would end the
// caller's goroutine here, which a recover cannot stop; run aside, the
// non-return is the encode's error (round 118). The caller waits for the
// result, so the work is not concurrent with anything.
func recovering(marshal func(interface{}) ([]byte, error), v interface{}) (b []byte, err error) {
	if plainTree(v, 0) {
		// no value of the tree has a method of the caller: nothing here can
		// end the goroutine but encoding/json itself (panics are still
		// recovered)
		defer func() {
			if r := recover(); r != nil {
				b, err = nil, panicError(r)
			}
		}()
		return marshal(v)
	}
	type result struct {
		b     []byte
		err   error
		abort interface{} // http.ErrAbortHandler: re-panicked on the caller's goroutine
	}
	ch := make(chan result, 1)
	go func() {
		var r result
		returned := false
		defer func() {
			if rec := recover(); rec != nil {
				if rec == http.ErrAbortHandler { //nolint:errorlint // the sentinel panic value itself
					r = result{abort: rec}
				} else {
					r = result{err: panicError(rec)}
				}
			} else if !returned {
				r = result{err: &MarshalPanicError{Text: "a marshaler method ended its goroutine (runtime.Goexit) without returning"}}
			}
			ch <- r
		}()
		r.b, r.err = marshal(v)
		returned = true
	}()
	r := <-ch
	if r.abort != nil {
		panic(r.abort)
	}
	return r.b, r.err
}

// plainTree reports whether v is built only of nil, bool, string, float64,
// int, int64, map[string]interface{} and []interface{} (at most 32 levels
// deep): such a tree holds no marshaler of the caller, so encoding it needs no
// goroutine of its own.
func plainTree(v interface{}, depth int) bool {
	if depth > 32 {
		return false
	}
	switch x := v.(type) {
	case nil, bool, string, float64, int, int64:
		return true
	case map[string]interface{}:
		for _, e := range x {
			if !plainTree(e, depth+1) {
				return false
			}
		}
		return true
	case []interface{}:
		for _, e := range x {
			if !plainTree(e, depth+1) {
				return false
			}
		}
		return true
	}
	return false
}

// panicError is the error for a panic r raised under an encoder call; it
// re-panics http.ErrAbortHandler, which is not a property of the value.
func panicError(r interface{}) error {
	if r == http.ErrAbortHandler { //nolint:errorlint // the sentinel panic value itself
		panic(r)
	}
	t := cycleguard.Sprint(r)
	if len(t) > maxPanicText {
		t = t[:maxPanicText]
		for !utf8.ValidString(t) {
			t = t[:len(t)-1]
		}
		t += "..."
	}
	return &MarshalPanicError{Text: t}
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
