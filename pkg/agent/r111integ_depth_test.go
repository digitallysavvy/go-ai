package agent

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// r111integAcceptAll is a schema whose validator accepts every value and
// whose JSON schema declares a default, so the only thing that can refuse a
// value nested past cycleguard.MaxDepth is the defaults step itself.
type r111integAcceptAll struct{}

func (r111integAcceptAll) Validator() schema.Validator { return r111integAcceptAllV{} }

type r111integAcceptAllV struct{}

func (r111integAcceptAllV) Validate(interface{}) error { return nil }
func (r111integAcceptAllV) JSONSchema() map[string]interface{} {
	return map[string]interface{}{"type": "object", "properties": map[string]interface{}{
		"z": map[string]interface{}{"type": "number", "default": 1},
	}}
}

// r111integDeep is an acyclic map chain n levels deep.
func r111integDeep(n int) map[string]interface{} {
	v := map[string]interface{}{"leaf": true}
	for i := 1; i < n; i++ {
		v = map[string]interface{}{"a": v}
	}
	return v
}

// r111integWantTooDeep: the error says the value is nested too deeply and
// never calls it a cycle (cr-r111-tail 1: ApplyDefaultsErr, not the silent
// ApplyDefaults).
func r111integWantTooDeep(t *testing.T, what string, err error) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s: a value nested 10,001 levels deep was accepted without its defaults", what)
	}
	if !strings.Contains(err.Error(), "nested more than 10000 levels deep") || strings.Contains(err.Error(), "cycle") {
		t.Fatalf("%s: err = %v, want \"nested more than 10000 levels deep\" and no cycle", what, err)
	}
}

func TestR111integCallOptionsTooDeepIsAnError(t *testing.T) {
	_, err := validateAgentCallOptions(r111integAcceptAll{}, r111integDeep(10001))
	r111integWantTooDeep(t, "agent call options", err)
	got, err := validateAgentCallOptions(r111integAcceptAll{}, r111integDeep(9999))
	if err != nil || got.(map[string]interface{})["z"] != 1 {
		t.Fatalf("9,999 levels: err = %v, default z = %v; want the default applied", err, got.(map[string]interface{})["z"])
	}
}
