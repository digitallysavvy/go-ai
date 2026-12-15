// Package errwalk is the one bounded, cycle-safe walk of an error's cause
// chain. errors.Is, errors.As and a hand-written errors.Unwrap loop have no
// limit, so an error value from caller code (a tool, a callback, a model, a
// middleware) whose Unwrap chain is cyclic never ends in them, and a joined
// tree (Unwrap() []error) with a cycle overflows the goroutine stack, which
// kills the process. Every step the SDK applies to every error of a generate,
// stream or agent call uses this package instead.
package errwalk

import "reflect"

const (
	// AbortDepth is how many levels are read when asking whether an error was
	// caused by an abort: TS isCausedByAbort reads the error itself and at most
	// four `cause` links below it.
	AbortDepth = 5
	// TypedDepth is the depth of lookups of a typed error or a sentinel. It is
	// far deeper than any real chain and only exists so that a cycle ends the
	// walk.
	TypedDepth = 64
	// MaxNodes bounds the number of errors visited in one walk, so a joined
	// tree that fans out at every level (a DAG, or a cycle through several
	// branches) is not walked exponentially.
	MaxNodes = 256
)

// Walk calls visit for err and the errors below it (Unwrap() error and
// Unwrap() []error, depth first) until visit reports true (found). It reads at
// most maxDepth levels and MaxNodes errors, so it ends on an error whose Unwrap
// returns itself, on two errors that wrap each other and on a joined tree with
// a cycle. complete is false when the walk was cut short (by the depth, the
// node budget, or a cycle) while errors below were still unread; a caller that
// must not miss anything (redaction) treats that as "unknown" and fails
// closed. complete is meaningful when found is false.
func Walk(err error, maxDepth int, visit func(error) bool) (found, complete bool) {
	budget := MaxNodes
	complete = true
	var walk func(e error, depth int) bool
	walk = func(e error, depth int) bool {
		if e == nil {
			return false
		}
		if depth >= maxDepth || budget <= 0 {
			complete = false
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
	found = walk(err, 0)
	return found, complete
}

// Is is errors.Is limited to Walk(TypedDepth): an error is target (==, or its
// own Is method says so, as errors.Is honours).
func Is(err, target error) bool { return IsWithin(err, target, TypedDepth) }

// IsWithin is Is limited to maxDepth levels (AbortDepth for an abort decision).
func IsWithin(err, target error, maxDepth int) bool {
	if err == nil || target == nil {
		return err == target //nolint:errorlint // errors.Is does the same
	}
	comparable := reflect.TypeOf(target).Comparable()
	found, _ := Walk(err, maxDepth, func(e error) bool {
		if comparable && e == target { //nolint:errorlint // the bounded walk compares each level itself
			return true
		}
		is, ok := e.(interface{ Is(error) bool })
		return ok && is.Is(target)
	})
	return found
}

// As is errors.As limited to Walk(TypedDepth) for a target of type T (a
// concrete error type or an interface): the first error on the chain that is a
// T, or whose own As method accepts a *T, as errors.As honours.
func As[T any](err error) (T, bool) {
	v, found, _ := AsChecked[T](err)
	return v, found
}

// AsChecked is As that also reports whether the walk read every error of the
// chain (complete). When found is false and complete is false there may be a T
// that was not reached.
func AsChecked[T any](err error) (v T, found, complete bool) {
	found, complete = Walk(err, TypedDepth, func(e error) bool {
		if t, ok := any(e).(T); ok {
			v = t
			return true
		}
		if as, ok := e.(interface{ As(any) bool }); ok {
			var t T
			if as.As(&t) {
				v = t
				return true
			}
		}
		return false
	})
	return v, found, complete
}

// AsTarget is the drop-in for errors.As(err, &target): it stores the first T
// found by As into *target and reports whether there was one.
func AsTarget[T any](err error, target *T) bool {
	v, ok := As[T](err)
	if ok {
		*target = v
	}
	return ok
}
