package anthropic

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: rejectUnreadableToolOptions / toolOptionsOf, generated. Every key
// the function tool reader knows x a pool of values (wrong kinds, typed nil,
// typed strings, nested): an error, or the member is visible on the wire; a
// valid value reaches the wire; null is "not set". Also the key position: the
// value of "anthropic" and of the whole options.
func TestR118providersAnthropicToolOptionsGenerated(t *testing.T) {
	type S string
	var nilMap map[string]interface{}
	var nilPtr *bool
	pool := map[string]interface{}{
		"nil": nil, "typed-nil-map": nilMap, "typed-nil-ptr": nilPtr, "true": true, "false": false, "string": "x", "typed-string": S("x"),
		"int": 1, "float": 1.5, "list": []interface{}{"a"}, "strings": []string{"a"}, "typed-strings": []S{"a"}, "empty-list": []interface{}{},
		"list-mixed": []interface{}{"a", 1}, "list-nil": []interface{}{nil}, "object": map[string]interface{}{"type": "ephemeral"},
		"object-ttl": map[string]interface{}{"type": "ephemeral", "ttl": "1h"}, "object-bad": map[string]interface{}{"type": 1},
		"object-bad-ttl": map[string]interface{}{"type": "ephemeral", "ttl": 3}, "empty-object": map[string]interface{}{},
		"raw": json.RawMessage(`true`),
	}
	wire := map[string]string{"eagerInputStreaming": "eager_input_streaming", "deferLoading": "defer_loading", "allowedCallers": "allowed_callers", "cacheControl": "cache_control", "cache_control": "cache_control"}
	var dropped []string
	cells := 0
	for key, wk := range wire {
		for vn, v := range pool {
			tool := types.Tool{Name: "fn", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: map[string]interface{}{"anthropic": map[string]interface{}{key: v}}}
			var out preparedTools
			func() {
				defer func() {
					if r := recover(); r != nil {
						dropped = append(dropped, fmt.Sprintf("%s=%s PANIC %v", key, vn, r))
					}
				}()
				out = prepareTools(prepareToolsOptions{tools: []types.Tool{tool}})
			}()
			cells++
			if out.err != nil {
				continue
			}
			b, _ := json.Marshal(out.tools)
			if strings.Contains(string(b), `"`+wk+`"`) {
				continue
			}
			if vn == "nil" || vn == "typed-nil-map" || vn == "typed-nil-ptr" || (vn == "false" && key != "deferLoading") {
				continue // not set (TS truthiness: a false flag / cacheControl is absent)
			}
			dropped = append(dropped, fmt.Sprintf("%s=%s dropped: %s", key, vn, b))
		}
	}
	sort.Strings(dropped)
	for _, d := range dropped {
		t.Error(d)
	}
	t.Logf("%d cells", cells)
}

// Round 118: forcedToolWireName. A function tool whose name equals the
// unprefixed id of a provider tool in the same request keeps its own name when
// it is the tool chosen (the exact name wins); the provider tool is chosen by
// the id spelling only when no tool has that exact name.
func TestR118providersForcedToolWireNameExactNameWins(t *testing.T) {
	fn := types.Tool{Name: "bash_20250124", Description: "d", Parameters: map[string]interface{}{"type": "object"}}
	pd := types.Tool{Type: types.ToolTypeProviderDefined, Name: "anthropic.bash_20250124", ProviderID: "anthropic.bash_20250124"}
	for _, c := range []struct {
		name  string
		tools []types.Tool
		want  string
	}{
		{"bash_20250124", []types.Tool{fn, pd}, "bash_20250124"},
		{"bash_20250124", []types.Tool{pd, fn}, "bash_20250124"},
		{"bash_20250124", []types.Tool{pd}, "bash"},
		{"anthropic.bash_20250124", []types.Tool{fn, pd}, "bash"},
		{"bash", []types.Tool{pd}, "bash"},
		{"fnonly", []types.Tool{{Name: "fnonly"}}, "fnonly"},
	} {
		if got := forcedToolWireName(c.tools, c.name); got != c.want {
			t.Errorf("tools %d choice %q: got %q, want %q", len(c.tools), c.name, got, c.want)
		}
	}
}
