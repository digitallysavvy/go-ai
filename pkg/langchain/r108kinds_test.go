package langchain

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR108kindsAdapterHelpersAcceptEveryKind(t *testing.T) {
	r108kindsRun(t, "stableJSONString", 600, func(v interface{}) interface{} {
		return []string{stableJSONString(v), stableJSONString(map[string]interface{}{"a": v, "b": []interface{}{v, v}})}
	})
	r108kindsRun(t, "formatToolError", 600, func(v interface{}) interface{} { return formatToolError(v) })
	r108kindsRun(t, "toolResultContent", 600, func(v interface{}) interface{} {
		return toolResultContent(types.ToolResultContent{ToolCallID: "c", ToolName: "t", Result: v})
	})
}
