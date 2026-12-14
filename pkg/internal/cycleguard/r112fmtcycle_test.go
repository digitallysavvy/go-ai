package cycleguard_test

import (
	"bytes"
	"errors"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial/fmtcheck"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

func r112fmtcycleSprintf(v any) string { return cycleguard.Sprintf("value %v", v) }
func r112fmtcycleErrorf(v any) string  { return cycleguard.Errorf("wrapped: %v", v).Error() }
func r112fmtcycleFprintf(v any) string {
	var b bytes.Buffer
	_, _ = cycleguard.Fprintf(&b, "<%s>", v)
	return b.String()
}

func init() {
	for name, fn := range map[string]func(any) string{
		"internal/cycleguard.r112fmtcycleSprintf": r112fmtcycleSprintf,
		"internal/cycleguard.r112fmtcycleErrorf":  r112fmtcycleErrorf,
		"internal/cycleguard.r112fmtcycleFprintf": r112fmtcycleFprintf,
	} {
		fmtcheck.Child(fmtcheck.Entry(name, fn))
		fmtcheck.Child(fmtcheck.ChainEntry(name+"Chain", fn))
	}
}

// cycleguard.Sprintf, cycleguard.Errorf and cycleguard.Fprintf print any value of every adversarial kind
// (cycles, pointers, marshalers, deep chains) without a fatal overflow, in a
// child process.
func TestR112fmtcycleFormattersSurviveEveryKind(t *testing.T) {
	for name, fn := range map[string]func(any) string{
		"internal/cycleguard.r112fmtcycleSprintf": r112fmtcycleSprintf,
		"internal/cycleguard.r112fmtcycleErrorf":  r112fmtcycleErrorf,
		"internal/cycleguard.r112fmtcycleFprintf": r112fmtcycleFprintf,
	} {
		t.Run(name, func(t *testing.T) {
			fmtcheck.Run(t, fmtcheck.Entry(name, fn))
			fmtcheck.Run(t, fmtcheck.ChainEntry(name+"Chain", fn))
		})
	}
}

type r112fmtcycleErr struct{ msg string }

func (e *r112fmtcycleErr) Error() string { return e.msg }

// For a value fmt can print, the result is byte-identical to fmt's, for every
// verb (the operand is passed through untouched), and %w still wraps.
func TestR112fmtcycleFormattersMatchFmtForOrdinaryValues(t *testing.T) {
	var nilMap map[string]any
	var nilPtr *int
	one := 1
	shared := map[string]any{"x": 1}
	cause := &r112fmtcycleErr{"cause"}
	cases := []struct {
		format string
		args   []any
	}{
		{"%v", []any{map[string]any{"a": 1, "b": []any{1, "x", nil}}}},
		{"%+v|%#v|%q|%T", []any{struct{ A any }{1}, []string{"a"}, "s", 1.5}},
		{"%v %v", []any{shared, shared}},
		{"%s", []any{[]byte("abc")}},
		{"%x %d %5.2f", []any{"hi", 42, 3.14159}},
		{"%v %v %v", []any{nilMap, nilPtr, nil}},
		{"%v", []any{&one}},
		{"%s|%v", []any{errors.New("e"), cause}},
		{"%v", []any{[]any{map[string]any{"n": []int{1, 2}}}}},
		{"no verbs", nil},
		{"%!", []any{1}},
		{"%v", []any{}},
	}
	for _, tc := range cases {
		want := fmt.Sprintf(tc.format, tc.args...)
		if got := cycleguard.Sprintf(tc.format, tc.args...); got != want {
			t.Errorf("Sprintf(%q): got %q, want %q", tc.format, got, want)
		}
		if got := cycleguard.Errorf(tc.format, tc.args...).Error(); got != want {
			t.Errorf("Errorf(%q): got %q, want %q", tc.format, got, want)
		}
		var b bytes.Buffer
		_, _ = cycleguard.Fprintf(&b, tc.format, tc.args...)
		if b.String() != want {
			t.Errorf("Fprintf(%q): got %q, want %q", tc.format, b.String(), want)
		}
	}
	wrapped := cycleguard.Errorf("outer: %w", cause)
	if !errors.Is(wrapped, cause) || wrapped.Error() != "outer: cause" {
		t.Errorf("Errorf lost the %%w wrap: %v", wrapped)
	}
}

func TestR112fmtcycleCyclicOperandReadsAsMarker(t *testing.T) {
	m := map[string]any{}
	m["self"] = m
	got := cycleguard.Sprintf("a=%v b=%d", m, 3)
	if want := "a=[circular map[string]interface {}] b=3"; got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	// only the cyclic operand is replaced
	if got := cycleguard.Sprintf("%v|%v", 1, m); got != "1|[circular map[string]interface {}]" {
		t.Fatalf("got %q", got)
	}
}

// %T prints the type name and never walks the value, so a cyclic operand of a
// %T verb keeps its own type name (it is not replaced by the marker's string
// type); an operand that is also printed in full is still guarded.
func TestR112fmtcycleTypeVerbKeepsTheType(t *testing.T) {
	m := map[string]any{}
	m["self"] = m
	if got, want := cycleguard.Sprintf("got %T", m), "got map[string]interface {}"; got != want {
		t.Errorf("got %q, want %q", got, want)
	}
	if got := cycleguard.Sprintf("%T %d %v", m, 3, m); got != "map[string]interface {} 3 [circular map[string]interface {}]" {
		t.Errorf("got %q", got)
	}
	if got := cycleguard.Sprintf("%[1]T %[1]v", m); got != "[circular map[string]interface {}] [circular map[string]interface {}]" && got != "string [circular map[string]interface {}]" {
		t.Errorf("explicit index form: %q", got)
	}
}
