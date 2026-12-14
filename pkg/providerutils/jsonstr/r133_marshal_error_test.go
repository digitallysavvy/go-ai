package jsonstr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"reflect"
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

type malformedMarshalerErrorKey int

func (malformedMarshalerErrorKey) MarshalText() ([]byte, error) {
	return nil, &json.MarshalerError{Type: reflect.TypeFor[int]()}
}

func TestR133MalformedMarshalerErrorFromOmittedMapKey(t *testing.T) {
	fn := func() {}
	input := map[malformedMarshalerErrorKey]any{1: fn}
	if f := guard.CallIsolated(context.Background(), "test omission error inspection", func() {
		got, err := StdMarshalOmittingUnsupported(input)
		if err == nil {
			t.Errorf("got %s, want a marshaler error", got)
			return
		}
		message := err.Error()
		var panicErr *MarshalPanicError
		if !errors.As(err, &panicErr) || len(panicErr.Text) > maxPanicText+3 {
			t.Errorf("got %T %q, want a bounded MarshalPanicError", err, message)
		}
	}, nil); f != nil {
		t.Fatalf("fault escaped the omission encoder: %v", f)
	}
	if member, ok := input[1].(func()); len(input) != 1 || !ok || reflect.ValueOf(member).Pointer() != reflect.ValueOf(fn).Pointer() {
		t.Fatalf("input map changed: %#v", input)
	}
}

type wrapNonFiniteJSON struct{ F float64 }

func (m wrapNonFiniteJSON) MarshalJSON() ([]byte, error) {
	b, err := json.Marshal(m.F)
	if err != nil {
		return nil, fmt.Errorf("marshal F: %w", err)
	}
	return b, nil
}

func TestR133WrappedNonFiniteMarshalerErrorRetries(t *testing.T) {
	input := wrapNonFiniteJSON{F: math.NaN()}
	if got, err := Marshal(input); string(got) != "null" || err != nil {
		t.Fatalf("got %s, %v; want null", got, err)
	}
	if !math.IsNaN(input.F) {
		t.Fatalf("input changed: %v", input.F)
	}
}

func TestR133MarshalerErrorSnapshotPreservesTextAndCauses(t *testing.T) {
	original := &json.UnsupportedValueError{Value: reflect.ValueOf(math.Inf(1)), Str: "+Inf"}
	nested := &json.MarshalerError{
		Type: reflect.TypeFor[float64](),
		Err:  errors.Join(fmt.Errorf("marshal field: %w", original), context.Canceled),
	}
	input := marshalErrorJSON{nested}
	_, want := json.Marshal(input)
	wantText := want.Error()
	_, got := StdMarshalRecovering(input)
	original.Str = "changed after return"
	var snapshot *json.UnsupportedValueError
	if !errors.As(got, &snapshot) || snapshot == nil || snapshot.Str != "+Inf" || !math.IsInf(snapshot.Value.Float(), 1) {
		t.Fatalf("got %v, want the original unsupported float match", got)
	}
	if !errors.Is(got, context.Canceled) || got.Error() != wantText {
		t.Fatalf("got %q, want %q and context.Canceled", got, wantText)
	}
}
