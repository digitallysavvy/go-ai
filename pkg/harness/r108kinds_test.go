package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR108kindsHarnessWalkersAcceptEveryKind(t *testing.T) {
	r108kindsRun(t, "FormatBridgeError", 600, func(v interface{}) interface{} {
		return []string{FormatBridgeError(v), FormatBridgeError(map[string]interface{}{"a": v, "b": v})}
	})
	r108kindsRun(t, "stripDeep", 600, func(v interface{}) interface{} {
		return []interface{}{stripDeep(v, "/work"), stripDeep(map[string]interface{}{"a": v, "b": []interface{}{v, "/work/x"}}, "/work")}
	})
	r108kindsRun(t, "ConvertToolModelOutput", 600, func(v interface{}) interface{} {
		var out []interface{}
		for _, typ := range []types.ToolResultOutputType{types.ToolResultOutputText, types.ToolResultOutputJSON, types.ToolResultOutputErrorText, types.ToolResultOutputErrorJSON, types.ToolResultOutputContent} {
			c, ok, err := ConvertToolModelOutput(types.ToolResultOutput{Type: typ, Value: v})
			out = append(out, c, ok, r108kindsRender(err))
		}
		return out
	})
}
