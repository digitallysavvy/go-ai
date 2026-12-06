package guard

import (
	"context"
	"errors"
	"strings"
	"sync"
	"unicode/utf8"
)

// MaxErrorText is the longest text ErrorText returns, in bytes (cut at a
// character boundary).
const MaxErrorText = 64 << 10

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
// read must not write to a variable it captures: it may still be running after
// an Abandoned, and the write would race with the caller's later reads. It
// returns what it learned, and a read that needs several answers returns a
// struct. A decision that has to be made before a later, riskier read (a
// protection check, then a text) is its own Inspect.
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
	if len(s) <= MaxErrorText {
		return strings.ToValidUTF8(s, "\uFFFD")
	}
	s = s[:MaxErrorText]
	// Drop a character the cut split (at most utf8.UTFMax-1 bytes).
	for i := 0; i < utf8.UTFMax && len(s) > 0; i++ {
		if r, n := utf8.DecodeLastRuneInString(s); r != utf8.RuneError || n != 1 {
			break
		}
		s = s[:len(s)-1]
	}
	// A copy: the cut string shares the caller's text, which can be megabytes
	// and would stay alive as long as the result does.
	return strings.ToValidUTF8(strings.Clone(s), "\uFFFD")
}

// ErrorIs is errors.Is(err, target), read through the same hand-off as Inspect.
// is is false when err is nil (even for a nil target) and when fault is not nil:
// a caller that decides on the answer looks at fault first and fails closed.
func ErrorIs(ctx context.Context, what string, err error, target error) (is bool, fault *Fault) {
	if err == nil {
		return false, nil
	}
	c := &isCell{err: err, target: target}
	if f := callIsolated(ctx, what, nil, c, nil); f != nil {
		return false, abandonedOf(what, f)
	}
	c.mu.Lock()
	is = c.val
	c.mu.Unlock()
	return is, nil
}

// isCell is Inspect's cell for ErrorIs, without the closure that capturing
// target would allocate.
type isCell struct {
	err, target error
	mu          sync.Mutex
	val         bool
}

func (c *isCell) run() {
	v := errors.Is(c.err, c.target)
	c.mu.Lock()
	c.val = v
	c.mu.Unlock()
}

// abandonedOf turns the Canceled fault of an isolated call into the Abandoned one.
func abandonedOf(what string, f *Fault) *Fault {
	if f.Kind == Canceled {
		return &Fault{What: what, Kind: Abandoned, Err: f.Err, ctxErr: f.ctxErr}
	}
	return f
}
