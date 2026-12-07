package schema

import (
	"strings"
	"testing"
	"time"
)

func r110corefixWithin(t *testing.T, f func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); f() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("did not return within 10 s (hang)")
	}
}

// A schema that reaches itself without consuming data ended in a hang or a
// fatal stack overflow (TH-H1-1, TH-H1-6); it is an error now.
func TestR110corefixSchemaHoldingItselfIsAnError(t *testing.T) {
	for _, kw := range []string{"anyOf", "oneOf", "allOf"} {
		m := map[string]any{"type": "object"}
		m[kw] = []any{m}
		r110corefixWithin(t, func() {
			if err := NewJSONSchema(m).Validate(map[string]any{"name": "n"}); err == nil {
				t.Errorf("%s: no error for a schema that holds itself", kw)
			}
		})
	}
	n := map[string]any{"type": "object"}
	n["not"] = n
	n2 := map[string]any{"type": "object"}
	n2["if"], n2["then"] = n2, n2
	for name, m := range map[string]map[string]any{"not": n, "if": n2} {
		r110corefixWithin(t, func() {
			if err := NewJSONSchema(m).Validate(map[string]any{"name": "n"}); err == nil {
				t.Errorf("%s: no error for a schema that holds itself", name)
			}
		})
	}
}

func TestR110corefixCyclicEnumAndConstMemberMessage(t *testing.T) {
	member := map[string]any{}
	member["self"] = member
	for _, kw := range []string{"enum", "const"} {
		s := map[string]any{"type": "string"}
		if kw == "enum" {
			s[kw] = []any{member}
		} else {
			s[kw] = member
		}
		r110corefixWithin(t, func() {
			err := NewJSONSchema(s).Validate("x")
			if err == nil || !strings.Contains(err.Error(), kw) {
				t.Errorf("%s: got %v, want a %s error", kw, err, kw)
			}
		})
	}
}

func TestR110corefixDeepCombinatorsStillValidate(t *testing.T) {
	var s any = map[string]any{"type": "string"}
	for i := 0; i < 100; i++ {
		s = map[string]any{"allOf": []any{s}, "anyOf": []any{map[string]any{"type": "string"}}}
	}
	v := NewJSONSchema(s.(map[string]any))
	if err := v.Validate("x"); err != nil {
		t.Errorf("valid value rejected: %v", err)
	}
	if err := v.Validate(1.5); err == nil {
		t.Error("invalid value accepted")
	}
	// the same schema reached by two sibling branches is not a cycle
	shared := map[string]any{"type": "string"}
	if err := NewJSONSchema(map[string]any{"anyOf": []any{shared, shared}, "allOf": []any{shared, shared}}).Validate("x"); err != nil {
		t.Errorf("shared sub-schema rejected: %v", err)
	}
}
