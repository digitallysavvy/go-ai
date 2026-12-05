package guard

import (
	"errors"
	"regexp"
	"runtime"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// fk is a fault kind a guarded function can commit.
type fk int

const (
	fkNone fk = iota
	fkPanicErr
	fkPanicString
	fkPanicNil
	fkPanicErrorPanics  // a value whose Error method panics
	fkPanicStringGoexit // a value whose String method calls runtime.Goexit
	fkGoexit
	fkCount
)

var fkNames = [...]string{"none", "panic-error", "panic-string", "panic-nil", "panic-error-panics", "panic-string-goexit", "goexit"}

func (k fk) String() string { return fkNames[k] }

type errorPanics struct{}

func (errorPanics) Error() string { panic("Error method panicked") }

type stringGoexit struct{}

func (stringGoexit) String() string { runtime.Goexit(); return "unreachable" }

var errBoom = errors.New("boom")

// fire commits the fault k (returns for fkNone).
func fire(k fk) {
	switch k {
	case fkPanicErr:
		panic(errBoom)
	case fkPanicString:
		panic("a string")
	case fkPanicNil:
		panic(nil)
	case fkPanicErrorPanics:
		panic(errorPanics{})
	case fkPanicStringGoexit:
		panic(stringGoexit{})
	case fkGoexit:
		runtime.Goexit()
	}
}

// want is what the contract (C1) says a fault of kind k looks like.
type want struct {
	kind Kind
	// text is checked with check; "" for a Goexit.
	check func(string) bool
}

func (k fk) goexits() bool { return k == fkGoexit }

// expectFault is the contract's prediction for a body that commits k under the
// name what: nil for a normal return.
func expectFault(k fk) *want {
	switch k {
	case fkNone:
		return nil
	case fkGoexit:
		return &want{kind: Goexit, check: func(s string) bool { return s == "" }}
	case fkPanicErr:
		return &want{kind: Panic, check: func(s string) bool { return s == "boom" }}
	case fkPanicString:
		return &want{kind: Panic, check: func(s string) bool { return s == "a string" }}
	case fkPanicNil:
		return &want{kind: Panic, check: func(s string) bool { return strings.Contains(s, "nil") }}
	case fkPanicErrorPanics:
		return &want{kind: Panic, check: func(s string) bool { return s == cycleguard.PanicText(errorPanics{}) }}
	default: // a String method that ends the goroutine: the constant text of cycleguard
		return &want{kind: Panic, check: func(s string) bool { return s == "[panic value could not be printed]" }}
	}
}

var stackLike = regexp.MustCompile(`goroutine \d+ \[|\.go:\d+|runtime/debug|\n\t`)

func noStack(s string) bool { return !stackLike.MatchString(s) }

// matches reports whether f is the fault the contract predicts for k under
// what (nil f matches only a normal return).
func matches(f *Fault, k fk, what string) string {
	w := expectFault(k)
	if w == nil {
		if f != nil {
			return "unexpected fault " + f.Error()
		}
		return ""
	}
	switch {
	case f == nil:
		return "no fault, want " + k.String()
	case f.What != what:
		return "What=" + f.What + ", want " + what
	case f.Kind != w.kind:
		return "Kind=" + f.Kind.String() + ", want " + k.String()
	case !w.check(f.Text):
		return "Text=" + f.Text + " for " + k.String()
	case !noStack(f.Text) || !noStack(f.Error()):
		return "text holds a stack"
	}
	var asFault *Fault
	if !errors.As(error(f), &asFault) || asFault != f {
		return "errors.As does not find the fault"
	}
	return ""
}
