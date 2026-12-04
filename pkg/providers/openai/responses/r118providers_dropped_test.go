package responses

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Round 118: neighbour of validateFunctionToolOptions: every other function-tool
// option the Go code reads from providerOptions.openai (deferLoading,
// omitFromRequestTools, async, allowedCallers, outputSchema) with a present,
// non-null value of each wrong kind: error, or visible on the wire.
func TestR118providersFunctionToolOptionsWrongKindNotDropped(t *testing.T) {
	wrong := map[string]interface{}{
		"string": "yes", "number": 1, "float": 1.5, "list": []interface{}{"a"}, "empty-object": map[string]interface{}{},
		"list-nonstring": []interface{}{1}, "bool": true, "object": map[string]interface{}{"a": 1},
	}
	wireKey := map[string]string{"deferLoading": "defer_loading", "async": "async", "allowedCallers": "allowed_callers", "outputSchema": "output_schema"}
	var rows []string
	for _, key := range []string{"deferLoading", "omitFromRequestTools", "async", "allowedCallers", "outputSchema"} {
		for vn, v := range wrong {
			tool := types.Tool{Name: "fn", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{key: v}}}
			out, err := PrepareToolsWithOptionsName([]types.Tool{tool}, "")
			if err != nil {
				continue
			}
			b, _ := json.Marshal(out)
			s := string(b)
			visible := false
			if wk := wireKey[key]; wk != "" && strings.Contains(s, `"`+wk+`"`) {
				visible = true
			}
			if key == "omitFromRequestTools" && len(out) == 0 {
				visible = true
			}
			if !visible {
				rows = append(rows, fmt.Sprintf("%s=%s dropped: %s", key, vn, s))
			}
		}
	}
	sort.Strings(rows)
	for _, r := range rows {
		t.Error(r)
	}
	// Valid values are unchanged: nothing that worked stopped working.
	for key, v := range map[string]interface{}{"deferLoading": true, "async": false, "allowedCallers": []interface{}{"direct"}, "omitFromRequestTools": false} {
		tool := types.Tool{Name: "fn", Description: "d", Parameters: map[string]interface{}{"type": "object"}, ProviderOptions: map[string]interface{}{"openai": map[string]interface{}{key: v, "deferLoading": nil}}}
		if _, err := PrepareToolsWithOptionsName([]types.Tool{tool}, ""); err != nil {
			t.Errorf("valid %s=%v: %v", key, v, err)
		}
	}
}
