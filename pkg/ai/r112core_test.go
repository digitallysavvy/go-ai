package ai

import (
	"context"
	"testing"
)

// A UI tool part whose input cannot be encoded is a conversion error, never a
// tool call with an empty input.
func TestR112coreUIToolInputUnencodable(t *testing.T) {
	cyc := map[string]interface{}{}
	cyc["self"] = cyc
	for name, input := range map[string]interface{}{
		"func":        func() {},
		"slice-func":  []interface{}{func() {}},
		"chan":        make(chan int),
		"map-func":    map[string]interface{}{"f": func() {}},
		"slice-cycle": []interface{}{cyc},
	} {
		msgs := []UIMessage{{ID: "1", Role: "assistant", Parts: []UIMessagePart{&ToolUIPart{
			Type: "tool-x", ToolCallID: "c1", State: ToolStateInputAvailable, Input: input,
		}}}}
		_, err := ConvertToModelMessages(context.Background(), msgs)
		if err == nil {
			t.Errorf("%s: no error: a tool call with an empty input was built", name)
		}
	}
}
