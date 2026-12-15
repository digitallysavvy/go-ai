package ai

import (
	"context"
)

// abortCauseDepth is how many levels of an error's cause chain are read when
// asking whether it was caused by an abort: TS isCausedByAbort reads the error
// itself and at most four `cause` links below it (depth < 5).
const abortCauseDepth = 5

// abortCauseNodes bounds the number of errors visited in one walk, so a
// Unwrap() []error tree that fans out at every level (a DAG, or a cycle
// through several branches) is not walked exponentially.
const abortCauseNodes = 256

// typedCauseDepth is the depth of the walks that look for a typed error or a
// sentinel that is not an abort (a TimeoutError, io.EOF, a gateway error) in an
// error that can come from caller code. It is far deeper than any real chain
// (errors.As has no limit) and only exists so that a cycle ends the walk.
const typedCauseDepth = 64

// walkCauses calls visit for err and the errors below it (Unwrap() error and
// Unwrap() []error, depth first) until visit reports true. It reads at most
// abortCauseDepth levels and abortCauseNodes errors, so it ends on an error
// whose Unwrap returns itself, on two errors that wrap each other, and on a
// joined tree with a cycle. It is the one walk behind every "was this caused
// by an abort" decision on an error that can come from caller code (a tool, a
// callback, a model or a middleware): errors.Is and errors.As have no depth
// limit and never end on such an error.
func walkCauses(err error, maxDepth int, visit func(error) bool) bool {
	budget := abortCauseNodes
	var walk func(e error, depth int) bool
	walk = func(e error, depth int) bool {
		if e == nil || depth >= maxDepth || budget <= 0 {
			return false
		}
		budget--
		if visit(e) {
			return true
		}
		switch u := e.(type) {
		case interface{ Unwrap() error }:
			return walk(u.Unwrap(), depth+1)
		case interface{ Unwrap() []error }:
			for _, child := range u.Unwrap() {
				if walk(child, depth+1) {
					return true
				}
			}
		}
		return false
	}
	return walk(err, 0)
}

// causeChainIs is errors.Is limited to walkCauses (typedCauseDepth levels): an
// error is target (==, or its own Is method says so, as errors.Is honours).
// target must be a comparable error value (a sentinel). Use abortCauseIs for an
// abort decision.
func causeChainIs(err, target error) bool {
	return causeChainIsDepth(err, target, typedCauseDepth)
}

// abortCauseIs is causeChainIs limited to the five levels TS isCausedByAbort
// reads.
func abortCauseIs(err, target error) bool {
	return causeChainIsDepth(err, target, abortCauseDepth)
}

func causeChainIsDepth(err, target error, maxDepth int) bool {
	return walkCauses(err, maxDepth, func(e error) bool {
		if e == target { //nolint:errorlint // the bounded walk compares each level itself
			return true
		}
		is, ok := e.(interface{ Is(error) bool })
		return ok && is.Is(target)
	})
}

// causeChainAs is errors.As limited to walkCauses (typedCauseDepth levels), for
// an error type T.
func causeChainAs[T error](err error) (T, bool) {
	var found T
	ok := walkCauses(err, typedCauseDepth, func(e error) bool {
		v, isT := e.(T) //nolint:errorlint // the bounded walk checks each level itself
		if isT {
			found = v
		}
		return isT
	})
	return found, ok
}

// IsCausedByAbort reports whether err is an abort or timeout error
// (context.Canceled or context.DeadlineExceeded), or is caused by one: a
// provider or a tool may wrap it. Like TS isCausedByAbort it reads the error
// and at most four causes below it, so an abort wrapped deeper is not seen,
// and it always ends, whatever shape Unwrap gives the error (a cycle, a joined
// tree with a cycle).
func IsCausedByAbort(err error) bool {
	return abortCauseIs(err, context.Canceled) || abortCauseIs(err, context.DeadlineExceeded)
}

// hasTimeoutError reports whether err already is, or is caused by, one of the
// SDK's timeout errors (bounded like IsCausedByAbort).
func hasTimeoutError(err error) bool {
	_, ok := causeChainAs[*TimeoutError](err)
	return ok
}
