package providerutils

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// Class: inspection of an error a caller's code returned, outside the guard.
// A caller's MarshalJSON / credential function returns an error value of its
// own type; its Error, Is, As or Unwrap method then runs in whatever code
// first looks at the error (errors.As, errors.Is, err.Error()), which is a bare
// SDK goroutine for the stream writers and keep-alives. Each site below must
// hand back an error that can be inspected, for every method and for a panic and
// a runtime.Goexit of it.

// r121badErr is an error whose one method (method) faults with fault.
type r121badErr struct {
	method string
	fault  func()
}

func (e r121badErr) Error() string {
	if e.method == "Error" {
		e.fault()
	}
	return "r121 caller error"
}

func (e r121badErr) Is(error) bool {
	if e.method == "Is" {
		e.fault()
	}
	return false
}

func (e r121badErr) As(any) bool {
	if e.method == "As" {
		e.fault()
	}
	return false
}

func (e r121badErr) Unwrap() error {
	if e.method == "Unwrap" {
		e.fault()
	}
	return nil
}

// r121marshaler returns the faulting error from MarshalJSON.
type r121marshaler struct{ err error }

func (m r121marshaler) MarshalJSON() ([]byte, error) { return nil, m.err }

// r121textMarshaler returns it from MarshalText.
type r121textMarshaler struct{ err error }

func (m r121textMarshaler) MarshalText() ([]byte, error) { return nil, m.err }

var r121faults = []struct {
	name string
	fire func()
}{
	{"panic", func() { panic("r121 boom") }},
	{"goexit", func() { runtime.Goexit() }},
}

var r121methods = []string{"As", "Is", "Unwrap", "Error"}

// r121sites run one call over a value whose marshaler returns err. Each must
// return (never panic); the error, when it returns one, must be inspectable.
var r121sites = []struct {
	name string
	call func(err error) error
}{
	{"jsonstr.Marshal/MarshalJSON", func(err error) error {
		_, e := jsonstr.Marshal(r121marshaler{err})
		return e
	}},
	{"jsonstr.Marshal/MarshalText", func(err error) error {
		_, e := jsonstr.Marshal(r121textMarshaler{err})
		return e
	}},
	{"jsonstr.Marshal/nested", func(err error) error {
		_, e := jsonstr.Marshal(map[string]interface{}{"a": []interface{}{r121marshaler{err}}})
		return e
	}},
	{"jsonstr.StdMarshalRecovering", func(err error) error {
		_, e := jsonstr.StdMarshalRecovering(map[string]interface{}{"a": r121marshaler{err}})
		return e
	}},
	{"jsonstr.StdMarshalOmittingUnsupported", func(err error) error {
		_, e := jsonstr.StdMarshalOmittingUnsupported(map[string]interface{}{"a": r121marshaler{err}, "f": func() {}})
		return e
	}},
	{"NormalizeOptionsJSON", func(err error) error {
		_ = NormalizeOptionsJSON(map[string]interface{}{"opt": map[string]interface{}{"m": r121marshaler{err}}})
		return nil
	}},
	{"NormalizeOptionsJSONChecked", func(err error) error {
		_, e := NormalizeOptionsJSONChecked(map[string]interface{}{"opt": map[string]interface{}{"m": r121marshaler{err}}})
		return e
	}},
	{"CheckOptionCycle", func(err error) error {
		return CheckOptionCycle("p", map[string]interface{}{"m": r121marshaler{err}})
	}},
	{"callCredentialFunc", func(err error) error {
		_, e := callCredentialFunc(context.Background(), "r121", func(context.Context) (string, error) { return "", err })
		return e
	}},
}

// inspect is every look the SDK takes at an error it got back.
func r121inspect(err error) {
	var m *jsonstr.MarshalPanicError
	_ = err.Error()
	_ = errors.As(err, &m)
	_ = errors.Is(err, context.Canceled)
}

// TestR121provCallerErrorInspectionMatrix: site x method x fault (panic and
// runtime.Goexit alike): the call returns on the goroutine it runs on, and the
// error it returns can be inspected without a fault.
func TestR121provCallerErrorInspectionMatrix(t *testing.T) {
	for _, site := range r121sites {
		for _, method := range r121methods {
			for _, ft := range r121faults {
				site, method, ft := site, method, ft
				t.Run(site.name+"/"+method+"/"+ft.name, func(t *testing.T) {
					bad := r121badErr{method: method, fault: ft.fire}
					var (
						mu       sync.Mutex
						returned bool
						got      error
						inspectF *guard.Fault
					)
					done := make(chan *guard.Fault, 1)
					guard.Go("r121 site", func() {
						e := site.call(bad)
						mu.Lock()
						returned, got = true, e
						mu.Unlock()
					}, func(f *guard.Fault) { done <- f })
					var f *guard.Fault
					select {
					case f = <-done:
					case <-time.After(20 * time.Second):
						t.Fatal("HANG: the call did not end")
					}
					mu.Lock()
					defer mu.Unlock()
					if f != nil {
						t.Fatalf("the fault escaped the site (a %s of the error's %s): %v", ft.name, method, f)
					}
					if !returned {
						t.Fatal("the call did not return")
					}
					if got != nil {
						inspectF = guard.Call("inspect", func() { r121inspect(got) })
						if inspectF != nil {
							t.Fatalf("the returned error faults when inspected: %v", inspectF)
						}
					}
				})
			}
		}
	}
}

// Both reported shapes: the marshaler error is a returned error with text.
func TestR121provMarshalerErrorFaultIsAnError(t *testing.T) {
	bad := r121badErr{method: "As", fault: func() { panic("r121 boom") }}
	_, err := jsonstr.Marshal(r121marshaler{bad})
	if err == nil || !errors.Is(err, cycleguard.ErrMarshalPanic) || !strings.Contains(err.Error(), "panicked") {
		t.Fatalf("err = %v", err)
	}
	if _, err := NormalizeOptionsJSONChecked(map[string]interface{}{"o": r121marshaler{bad}}); err == nil {
		t.Fatal("NormalizeOptionsJSONChecked: want an error")
	}
}
