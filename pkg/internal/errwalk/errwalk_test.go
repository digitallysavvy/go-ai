package errwalk

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

type self struct{}

func (e *self) Error() string { return "self" }
func (e *self) Unwrap() error { return e }

type join struct{ kids []error }

func (e *join) Error() string   { return "join" }
func (e *join) Unwrap() []error { return e.kids }

type typed struct{ n int }

func (e *typed) Error() string { return "typed" }

type isMethod struct{}

func (isMethod) Error() string        { return "ism" }
func (isMethod) Is(target error) bool { return target == io.EOF }

type asMethod struct{}

func (asMethod) Error() string { return "asm" }
func (asMethod) As(target any) bool {
	if p, ok := target.(**typed); ok {
		*p = &typed{n: 7}
		return true
	}
	return false
}

type unComparable struct{ s []int }

func (u unComparable) Error() string { return "uncomparable" }

func wrap(err error, n int) error {
	for i := 0; i < n; i++ {
		err = fmt.Errorf("w%d: %w", i, err)
	}
	return err
}

func within(t *testing.T, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { fn(); close(done) }()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("did not return")
	}
}

// Differential: on ordinary (acyclic, shallow) chains Is and As agree with the
// errors package.
func TestDifferentialWithErrorsPackage(t *testing.T) {
	ty := &typed{n: 1}
	chains := []error{
		nil, io.EOF, errors.New("x"), wrap(io.EOF, 5), wrap(ty, 3), errors.Join(errors.New("a"), wrap(io.EOF, 2)),
		isMethod{}, wrap(isMethod{}, 2), asMethod{}, wrap(asMethod{}, 2), fmt.Errorf("m: %w, %w", io.EOF, ty),
	}
	for i, err := range chains {
		for _, target := range []error{io.EOF, context.Canceled} {
			if got, want := Is(err, target), errors.Is(err, target); got != want {
				t.Errorf("chain %d Is(%v) = %v, errors.Is = %v", i, target, got, want)
			}
		}
		var want *typed
		wantOK := errors.As(err, &want)
		got, gotOK := As[*typed](err)
		if gotOK != wantOK || (gotOK && got.n != want.n) {
			t.Errorf("chain %d As = %v %v, errors.As = %v %v", i, got, gotOK, want, wantOK)
		}
		var wantIface interface{ Is(error) bool }
		wantIfaceOK := errors.As(err, &wantIface)
		if _, ok := As[interface{ Is(error) bool }](err); ok != wantIfaceOK {
			t.Errorf("chain %d As[interface] = %v, errors.As = %v", i, ok, wantIfaceOK)
		}
	}
}

func TestCyclesEnd(t *testing.T) {
	a := &join{}
	a.kids = []error{a, a, a, a, a, a, a, a}
	two := &join{}
	two.kids = []error{&join{kids: []error{two}}}
	for name, err := range map[string]error{"self": &self{}, "joined fan-out": a, "joined loop": two} {
		t.Run(name, func(t *testing.T) {
			within(t, func() {
				if Is(err, io.EOF) {
					t.Error("Is found a sentinel that is not there")
				}
				if _, ok := As[*typed](err); ok {
					t.Error("As found a type that is not there")
				}
				if found, complete := Walk(err, TypedDepth, func(error) bool { return false }); found || complete {
					t.Errorf("Walk = %v, %v; want not found, incomplete", found, complete)
				}
			})
		})
	}
}

func TestDepthAndCompleteness(t *testing.T) {
	deep := wrap(io.EOF, 10)
	if !IsWithin(deep, io.EOF, 11) || IsWithin(deep, io.EOF, 10) {
		t.Error("IsWithin depth bound is not exact: 10 wraps put EOF at level 11")
	}
	if _, complete := Walk(wrap(io.EOF, 3), TypedDepth, func(error) bool { return false }); !complete {
		t.Error("a short acyclic chain reported as cut short")
	}
	if _, complete := Walk(wrap(io.EOF, 100), TypedDepth, func(error) bool { return false }); complete {
		t.Error("a chain past the depth reported as complete")
	}
	if _, _, complete := AsChecked[*typed](wrap(io.EOF, 100)); complete {
		t.Error("AsChecked: a chain past the depth reported as complete")
	}
}

func TestIsUncomparableTargetDoesNotPanic(t *testing.T) {
	target := unComparable{s: []int{1}}
	if Is(target, target) != errors.Is(target, target) {
		t.Error("differs from errors.Is for an uncomparable target")
	}
}

func TestAsTarget(t *testing.T) {
	var ty *typed
	if AsTarget(errors.New("x"), &ty) || ty != nil {
		t.Error("found a type that is not there")
	}
	want := &typed{n: 3}
	if !AsTarget(wrap(want, 4), &ty) || ty != want {
		t.Errorf("AsTarget = %v", ty)
	}
}
