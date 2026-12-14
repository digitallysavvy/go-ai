package jsonstr

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"runtime"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsontag"
)

type marshalErrorJSON struct{ cause error }

func (m marshalErrorJSON) MarshalJSON() ([]byte, error) { return nil, m.cause }

type marshalErrorText struct{ cause error }

func (m *marshalErrorText) MarshalText() ([]byte, error) { return nil, m.cause }

// Only the v2 encoder asks whether a marshaler returned ErrUnsupported.
type errorOnEncoderInspection struct{ fault func() }

func (e errorOnEncoderInspection) Error() string { return "caller error" }

func (e errorOnEncoderInspection) Is(target error) bool {
	if target == errors.ErrUnsupported {
		e.fault()
	}
	return false
}

func TestR133MarshalerErrorsFaultInsideEncoder(t *testing.T) {
	if !jsontag.StdV2 {
		t.Skip("legacy encoding/json does not inspect ErrUnsupported")
	}
	for _, encode := range []struct {
		name string
		run  func(any) ([]byte, error)
	}{
		{"model", Marshal},
		{"standard", StdMarshalRecovering},
		{"omit", StdMarshalOmittingUnsupported},
	} {
		for _, input := range []struct {
			name string
			make func(error) any
		}{
			{"JSON", func(e error) any { return marshalErrorJSON{e} }},
			{"text", func(e error) any { return &marshalErrorText{e} }},
			{"nested JSON", func(e error) any { return map[string]any{"skip": func() {}, "value": []any{marshalErrorJSON{e}}} }},
			{"nested text", func(e error) any { return struct{ Text []marshalErrorText }{[]marshalErrorText{{e}}} }},
		} {
			for _, fault := range []struct {
				name string
				fire func()
				text string
			}{
				{"panic", func() { panic(strings.Repeat("a", 1000)) }, "aaa"},
				{"goexit", runtime.Goexit, "runtime.Goexit"},
			} {
				t.Run(encode.name+"/"+input.name+"/"+fault.name, func(t *testing.T) {
					// The omission case uses its own walker when an
					// unsupported member is present. Standard JSON would
					// fail on that member before reaching the marshaler.
					v := input.make(errorOnEncoderInspection{fault.fire})
					if input.name == "nested JSON" && encode.name != "omit" {
						delete(v.(map[string]any), "skip")
					}
					var got error
					if f := guard.CallIsolated(context.Background(), "test encoding caller", func() {
						_, got = encode.run(v)
					}, nil); f != nil {
						t.Fatalf("fault escaped the encoder: %v", f)
					}
					var pe *MarshalPanicError
					if !errors.As(got, &pe) || !strings.Contains(pe.Text, fault.text) || len(pe.Text) > maxPanicText+3 {
						t.Fatalf("got %T %v, want a bounded MarshalPanicError containing %q", got, got, fault.text)
					}
				})
			}
		}
	}
}

type errorOnSecondRead struct{ reads int }

func (e *errorOnSecondRead) Error() string {
	e.reads++
	if e.reads > 1 {
		runtime.Goexit()
	}
	return "stateful caller error"
}

func TestR133MarshalerErrorAfterReturn(t *testing.T) {
	for name, encode := range map[string]func(any) ([]byte, error){
		"model": Marshal, "standard": StdMarshalRecovering, "omit": StdMarshalOmittingUnsupported,
	} {
		t.Run(name, func(t *testing.T) {
			e := &errorOnSecondRead{}
			if f := guard.CallIsolated(context.Background(), "test encoding and follow-on inspection", func() {
				_, got := encode(marshalErrorJSON{e})
				var me *json.MarshalerError
				if !errors.As(got, &me) || !strings.Contains(got.Error(), "stateful caller error") || e.reads != 1 {
					t.Errorf("got %T %v; cause read %d times", got, got, e.reads)
				}
				_ = errors.Is(got, context.Canceled)
				_ = errors.Unwrap(got).Error()
			}, nil); f != nil {
				t.Fatalf("fault in follow-on inspection: %v", f)
			}

			want := errors.New("ordinary caller error")
			_, got := encode(marshalErrorJSON{want})
			var me *json.MarshalerError
			if !errors.As(got, &me) || !errors.Is(got, want) || !strings.Contains(got.Error(), want.Error()) {
				t.Fatalf("lost ordinary marshaler error %T %v", got, got)
			}
		})
	}
}

func TestR133MarshalerErrorAbortHandler(t *testing.T) {
	if !jsontag.StdV2 {
		t.Skip("legacy encoding/json does not inspect ErrUnsupported")
	}
	defer func() {
		if got := recover(); got != http.ErrAbortHandler { //nolint:errorlint // exact panic sentinel
			t.Errorf("panic = %v, want http.ErrAbortHandler", got)
		}
	}()
	_, _ = Marshal(marshalErrorJSON{errorOnEncoderInspection{func() { panic(http.ErrAbortHandler) }}})
}

func TestR133RecoveringEncodeBytesAndNonFinite(t *testing.T) {
	type record struct{ Value any }
	input := record{Value: []any{"<&>", 12, true}}
	want, err := json.Marshal(input)
	if err != nil {
		t.Fatal(err)
	}
	for _, encode := range []func(any) ([]byte, error){StdMarshalRecovering, StdMarshalOmittingUnsupported} {
		if got, err := encode(input); string(got) != string(want) || err != nil {
			t.Errorf("got %s, %v; want %s", got, err, want)
		}
	}
	if got, err := Marshal(record{Value: []any{"<&>", math.NaN()}}); string(got) != `{"Value":["<&>",null]}` || err != nil {
		t.Errorf("got %s, %v; want the nonfinite value replaced with null", got, err)
	}
}
