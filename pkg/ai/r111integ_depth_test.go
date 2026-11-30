package ai

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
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

func TestR111integToolContextAndUIMessagesTooDeepIsAnError(t *testing.T) {
	tool := &types.Tool{Name: "t", ContextSchema: r111integAcceptAll{}}
	_, err := validateToolContext(tool, "t", r111integDeep(10001))
	r111integWantTooDeep(t, "tool context", err)
	if got, err := validateToolContext(tool, "t", r111integDeep(9999)); err != nil || got.(map[string]interface{})["z"] != 1 {
		t.Fatalf("tool context 9,999 levels: err = %v; want the default applied", err)
	}

	// UI messages are normalized through their JSON form first, so a
	// 10,001-level metadata value fails there (encoding/json's own depth
	// limit) before the defaults step; the defaults helper the tool input /
	// output checks share is pinned directly.
	res := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{
		Messages:       []UIMessage{{ID: "m1", Role: "user", Metadata: r111integDeep(10001), Parts: []UIMessagePart{&TextUIPart{Text: "hi"}}}},
		MetadataSchema: r111integAcceptAll{},
	})
	if res.Success || strings.Contains(res.Error.Error(), "cycle") {
		t.Fatalf("UI message metadata nested 10,001 levels deep: success = %v, err = %v", res.Success, res.Error)
	}

	_, err = applyDefaultsForValidator(r111integDeep(10001), r111integAcceptAllV{})
	r111integWantTooDeep(t, "tool input / output defaults", err)
}
