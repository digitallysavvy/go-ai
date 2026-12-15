package ai

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
)

// The bounded cause walk lives in pkg/internal/errwalk (shared with
// pkg/telemetry, which cannot import this package). These are the thin names
// the rest of pkg/ai uses.

// abortCauseDepth: TS isCausedByAbort reads the error and four causes below.
const abortCauseDepth = errwalk.AbortDepth

// typedCauseDepth: lookups of a typed error or a sentinel that is not an abort
// decision on an error that can come from caller code.
const typedCauseDepth = errwalk.TypedDepth

// walkCauses is errwalk.Walk without the completeness flag.
func walkCauses(err error, maxDepth int, visit func(error) bool) bool {
	found, _ := errwalk.Walk(err, maxDepth, visit)
	return found
}

// causeChainIs is errors.Is limited to the bounded walk (typedCauseDepth
// levels). target must be a comparable error value (a sentinel). Use
// abortCauseIs for an abort decision.
func causeChainIs(err, target error) bool { return errwalk.Is(err, target) }

// abortCauseIs is causeChainIs limited to the five levels TS isCausedByAbort
// reads.
func abortCauseIs(err, target error) bool { return errwalk.IsWithin(err, target, abortCauseDepth) }

// causeChainAs is errors.As limited to the bounded walk, for a target type T
// (a concrete error type or an interface).
func causeChainAs[T any](err error) (T, bool) { return errwalk.As[T](err) }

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
