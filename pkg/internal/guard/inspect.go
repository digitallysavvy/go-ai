package guard

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// MaxErrorText is the longest text ErrorText returns, in bytes (cut at a
// character boundary). It is cycleguard.MaxText, the bound of a recovered
// panic's text as well (cycleguard.PanicText, Fault.Text).
const MaxErrorText = cycleguard.MaxText

// Inspect runs read(err) on a helper goroutine and returns its result. read is
// where a site calls the methods of an error that came back from caller code
// (Error, Is, As, Unwrap, Format, String: errors.Is, errors.As, errors.Unwrap,
// err.Error(), an fmt verb): they are caller code and may panic, call
// runtime.Goexit or block.
//
//   - err == nil: read is not called; the result is the zero T and a nil fault.
//   - read returns: its result and a nil fault.
//   - read panics (any value, panic(nil) included) or calls runtime.Goexit: the
//     zero T and ONE fault of Kind Panic or Goexit. The caller's goroutine is
//     never ended.
//   - ctx is done before read returned (or before it started, in which case it
//     does not run): the zero T at once and a fault of Kind Abandoned whose Unwrap
//     is the context's cause. The helper is left to finish; what it produces
//     later is discarded inside the package and never observable by the caller
//     (it crosses under the package's own lock, only into a cell the caller no
//     longer reads). The fault's own methods never touch err.
//   - ctx nil or never ending: Inspect waits for read; the site says why an
//     unbounded wait is right (its row in the Inspect site table).
//
// read captures NOTHING function-local (the lint requires a function literal
// that references only its own parameters and locals and package-level
// identifiers): it may still be running after an Abandoned, and a shared variable
// would race with the caller's later accesses. It returns what it learned, and a
// read that needs several answers returns a struct; a local input goes through
// InspectWith. A decision that has to be made before a later, riskier read (a
// protection check, then a text) is its own call.
//
// Inspect holds no lock while read runs, and the site must hold none either
// (the lint fails an Inspect between a Lock and its Unlock).
//
// Cost: that of CallIsolated plus one allocation. Never per chunk, token or
// value.
//
// What a site does with a fault (the rule the sites follow): a decision that
// denies, cancels or protects FAILS CLOSED on any fault including Abandoned
// ("could not read it" means "not allowed"); a classification that only picks a
// message or a log line keeps the earlier value (or a fixed text); neither
// is Inspect's choice, so it returns the fault and does not decide.
func Inspect[T any](ctx context.Context, what string, err error, read func(error) T) (T, *Fault) {
	var zero T
	if err == nil {
		return zero, nil
	}
	c := &inspection[T]{err: err, read: read}
	if f := callIsolated(ctx, what, nil, c, nil); f != nil {
		return zero, abandonedOf(what, f)
	}
	// The helper delivered normally, so its value is complete; the lock orders
	// this read after its write.
	c.mu.Lock()
	v := c.val
	c.mu.Unlock()
	return v, nil
}

// InspectWith is Inspect for a read that needs a value from the caller's
// function: arg is passed by value at the call and handed to read, so read
// captures nothing (a captured variable the caller writes later is a data race
// with a helper that outlived an Abandoned). The lint requires read to be a
// function literal that captures no function-local variable, and the type of arg
// to be a basic type, a string, an error, or a struct or array of those:
// a pointer, map, slice, channel or function the caller can still write would
// bring the race back. Everything else is as Inspect.
func InspectWith[A, T any](ctx context.Context, what string, err error, arg A, read func(error, A) T) (T, *Fault) {
	var zero T
	if err == nil {
		return zero, nil
	}
	c := &inspectionWith[A, T]{err: err, arg: arg, read: read}
	if f := callIsolated(ctx, what, nil, c, nil); f != nil {
		return zero, abandonedOf(what, f)
	}
	c.mu.Lock()
	v := c.val
	c.mu.Unlock()
	return v, nil
}

type inspectionWith[A, T any] struct {
	err  error
	arg  A
	read func(error, A) T
	mu   sync.Mutex
	val  T
}

func (c *inspectionWith[A, T]) run() {
	v := c.read(c.err, c.arg)
	c.mu.Lock()
	c.val = v
	c.mu.Unlock()
}

// inspection is the hand-off between an Inspect and its helper. The helper writes
// val under mu; the caller reads it under mu only when the helper delivered
// normally, and never touches it after an Abandoned (the cell is then garbage
// once the helper ends).
type inspection[T any] struct {
	err  error
	read func(error) T
	mu   sync.Mutex
	val  T
}

func (c *inspection[T]) run() {
	v := c.read(c.err)
	c.mu.Lock()
	c.val = v
	c.mu.Unlock()
}

// ErrorText is err.Error(), read through Inspect, cut to MaxErrorText bytes at a
// character boundary and returned as valid UTF-8 (a bad byte becomes U+FFFD; the
// cut text is a copy, it does not keep the caller's text alive); the
// fallback when err is nil or the read faulted or was abandoned. A text of an
// error that is itself empty is returned as is (empty). It is for a site that
// only picks a message or a log line: a decision uses Inspect and fails closed.
func ErrorText(ctx context.Context, what string, err error, fallback string) string {
	if err == nil {
		return fallback
	}
	s, f := Inspect(ctx, what, err, errorString)
	if f != nil {
		return fallback
	}
	return cutText(s)
}

func errorString(e error) string { return e.Error() }

func cutText(s string) string {
	orig := len(s)
	s = cutAtRune(s, MaxErrorText)
	v := strings.ToValidUTF8(s, "\uFFFD") // a bad byte becomes 3 bytes: cut again below
	v = cutAtRune(v, MaxErrorText)
	if orig > MaxErrorText {
		return strings.Clone(v) // not the caller's (possibly huge) text
	}
	return v
}

// cutAtRune cuts s to at most n bytes without splitting a character (at most
// utf8.UTFMax-1 bytes of a trailing partial character are dropped).
func cutAtRune(s string, n int) string {
	if len(s) <= n {
		return s
	}
	s = s[:n]
	for i := 0; i < utf8.UTFMax && len(s) > 0; i++ {
		if r, size := utf8.DecodeLastRuneInString(s); r != utf8.RuneError || size != 1 {
			break
		}
		s = s[:len(s)-1]
	}
	return s
}

// ErrorIs is errors.Is(err, target), built on InspectWith (target is its arg).
// is is false when err is nil (even for a nil target) and when fault is not nil:
// a caller that decides on the answer looks at fault first and fails closed.
func ErrorIs(ctx context.Context, what string, err error, target error) (is bool, fault *Fault) {
	return InspectWith(ctx, what, err, target, errorsIs)
}

func errorsIs(e, target error) bool { return errors.Is(e, target) }

// abandonedOf turns the Canceled fault of an isolated call into the Abandoned one.
func abandonedOf(what string, f *Fault) *Fault {
	if f.Kind == Canceled {
		return &Fault{What: what, Kind: Abandoned, Err: f.Err, ctxErr: f.ctxErr}
	}
	return f
}
