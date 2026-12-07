// Package panicvals is test support: panic values whose own text methods
// misbehave (round 119). The SDK builds the text of a recovered panic from
// such a value on a goroutine that must survive it.
package panicvals

import (
	"runtime"
	"strings"
)

// Value is a named panic value.
type Value struct {
	Name string
	V    interface{}
}

type errPanics struct{}

func (errPanics) Error() string { panic("Error method panics") }

type errGoexit struct{}

func (errGoexit) Error() string { runtime.Goexit(); return "" }

type stringerGoexit struct{}

func (stringerGoexit) String() string { runtime.Goexit(); return "" }

// All is every kind: a normal string and error, a value whose Error / String
// panics or calls runtime.Goexit, a map that contains itself, a nil pointer
// with an Error method, a huge string.
func All() []Value {
	self := map[string]interface{}{}
	self["self"] = self
	var nilErr *nilPtrErr
	return []Value{
		{"string", "boom"},
		{"error", errString("boom")},
		{"error-panics", errPanics{}},
		{"error-goexit", errGoexit{}},
		{"stringer-goexit", stringerGoexit{}},
		{"self-map", self},
		{"nil-ptr-error", nilErr},
		{"huge", strings.Repeat("x", 1<<20)},
	}
}

type errString string

func (e errString) Error() string { return string(e) }

type nilPtrErr struct{ s string }

func (e *nilPtrErr) Error() string { return e.s }
