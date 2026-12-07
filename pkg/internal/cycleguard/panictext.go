package cycleguard

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"
)

// MaxText is the longest text of a caller's value or error that the SDK keeps
// in an error message, a stream error part, a log line or a report, in bytes.
// guard.MaxErrorText is this constant; PanicText and BoundText cut to it.
const MaxText = 64 << 10

// markerReserve is the room BoundText keeps for the truncation marker: the
// marker is at most 60 bytes (the text around a 19-digit count).
const markerReserve = 64

const (
	truncMarkerHead = "\n[Output truncated: "
	truncMarkerTail = " characters omitted.]"
)

// BoundText returns s when it is at most MaxText bytes (byte for byte, as is).
// A longer s is cut at a character boundary and ends with the marker
// "[Output truncated: N characters omitted.]" (the spelling toolbash uses) after
// a newline; N is the number of characters of s that were left out (a byte that
// is not UTF-8 counts as one). The cut text is valid UTF-8 (a bad byte becomes
// U+FFFD), the marker is inside the bound (the result is at most MaxText bytes)
// and the result is a new string: it does not keep s alive.
func BoundText(s string) string {
	if len(s) <= MaxText {
		return s
	}
	keep := MaxText - markerReserve
	var b strings.Builder
	b.Grow(MaxText)
	i := 0
	for i < len(s) {
		r, size := utf8.DecodeRuneInString(s[i:])
		w := size
		if r == utf8.RuneError && size == 1 {
			w = len(string(utf8.RuneError))
		}
		if b.Len()+w > keep {
			break
		}
		if r == utf8.RuneError && size == 1 {
			b.WriteRune(utf8.RuneError)
		} else {
			b.WriteString(s[i : i+size])
		}
		i += size
	}
	return marked(&b, utf8.RuneCountInString(s[i:]))
}

func marked(b *strings.Builder, omitted int) string {
	b.WriteString(truncMarkerHead)
	b.WriteString(strconv.Itoa(omitted))
	b.WriteString(truncMarkerTail)
	return b.String()
}

// PanicText is Sprint for a recovered panic value, safe against a value whose
// String / Error / Format method itself panics or calls runtime.Goexit: fmt
// recovers a panic from such a method but not Goexit, which would end the
// goroutine that is recovering (an SDK goroutine, with its caller waiting on
// it). The text is made on a helper goroutine; a value that cannot be printed
// reads as the constant below, which repeats nothing of it.
//
// The text is bounded: it is BoundText of what Sprint gives (at most MaxText
// bytes, with a marker that says how much was left out), byte for byte the
// Sprint text when that is not longer than MaxText. A string, a []byte (printed
// as fmt prints it, as numbers) and a type with only an Error or String method
// are cut before the whole text is built: a 64 MiB string value costs about
// MaxText bytes, not 64 MiB. A value whose own Error / String / Format returns
// a huge text, or a composite whose printing is huge, is built by that code or
// by fmt once; only the bounded prefix is kept (as a copy).
func PanicText(r interface{}) string {
	var text string
	printed := false
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer func() { _ = recover() }()
		text = boundedSprint(r)
		printed = true
	}()
	<-done
	if !printed {
		return "[panic value could not be printed]"
	}
	return text
}

// boundedSprint is BoundText(Sprint(r)) without building the whole text for the
// shapes where that is avoidable.
func boundedSprint(r interface{}) string {
	switch v := r.(type) {
	case string:
		return BoundText(v)
	case []byte:
		return boundedBytes(v)
	case fmt.Formatter, nil:
		// fmt calls Format: caller code of any size
	case error:
		if s, ok := methodText(v.Error); ok {
			return BoundText(s)
		}
	case fmt.Stringer:
		if s, ok := methodText(v.String); ok {
			return BoundText(s)
		}
	default:
		// a named string type with no method prints as its string
		rv := reflect.ValueOf(r)
		if rv.Kind() == reflect.String {
			return BoundText(rv.String())
		}
	}
	return BoundText(Sprint(r))
}

// methodText calls an Error or String method; ok is false when it panicked (the
// caller then lets fmt print the panic, as Sprint does, inside the bound).
func methodText(f func() string) (s string, ok bool) {
	defer func() {
		if recover() != nil {
			s, ok = "", false
		}
	}()
	return f(), true
}

// boundedBytes is BoundText(fmt.Sprint(b)) for a []byte, which fmt prints as
// "[1 2 3]": the exact length of that text is counted first (no allocation); a
// text that fits is printed by fmt as is, a longer one is written only as far as
// the bound needs, and the rest is counted, not written.
func boundedBytes(b []byte) string {
	total := 2 // the brackets
	if len(b) > 0 {
		total += len(b) - 1 // the separators
	}
	for _, x := range b {
		switch {
		case x < 10:
			total++
		case x < 100:
			total += 2
		default:
			total += 3
		}
	}
	if total <= MaxText {
		return fmt.Sprint(b) //nolint:staticcheck // QF1010 is wrong here: fmt prints a []byte as numbers, string(b) would change the text
	}
	keep := MaxText - markerReserve
	var sb strings.Builder
	sb.Grow(MaxText)
	sb.WriteByte('[')
	var num [3]byte
	for i, x := range b {
		if sb.Len() >= keep {
			break
		}
		if i > 0 {
			sb.WriteByte(' ')
		}
		sb.Write(strconv.AppendUint(num[:0], uint64(x), 10))
	}
	s := sb.String()
	if len(s) > keep { // ASCII: cut anywhere
		s = s[:keep]
	}
	var out strings.Builder
	out.Grow(MaxText)
	out.WriteString(s)
	return marked(&out, total-len(s))
}
