package ai

import (
	"context"
	"fmt"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestR108kindsAIWalkersAcceptEveryKind(t *testing.T) {
	r108kindsRun(t, "cloneSchemaMap", 500, func(v interface{}) interface{} {
		return cloneSchemaMap(map[string]interface{}{"a": v, "b": []interface{}{v, v}, "c": map[string]interface{}{"d": v}})
	})
	r108kindsRun(t, "cloneUIValue", 500, func(v interface{}) interface{} {
		return []interface{}{cloneUIValue(v), cloneUIMessageChunk(UIMessageChunk{"a": v, "b": []interface{}{v}, "c": []UIMessageChunk{{"d": v}}})}
	})
	r108kindsRun(t, "mergeUIMaps", 500, func(v interface{}) interface{} {
		return mergeUIMaps(map[string]interface{}{"o": map[string]interface{}{"k": v}, "p": v}, map[string]interface{}{"o": map[string]interface{}{"k": v, "n": v}, "q": v})
	})
	r108kindsRun(t, "cloneApprovalJSON", 500, func(v interface{}) interface{} {
		return []interface{}{cloneApprovalJSON(v), cloneApprovalJSON(map[string]interface{}{"a": v, "b": []interface{}{v, v}})}
	})
	r108kindsRun(t, "canonicalJSON", 500, func(v interface{}) interface{} {
		var out []string
		for _, in := range []interface{}{v, map[string]interface{}{"a": v, "b": []interface{}{v, v}}} {
			b, err := canonicalJSON(in)
			out = append(out, string(b), r108kindsRender(err))
		}
		return out
	})
	r108kindsRun(t, "hashFingerprintCanonical", 500, func(v interface{}) interface{} {
		var out []string
		for _, in := range []interface{}{v, map[string]interface{}{"a": v, "b": []interface{}{v, v}}} {
			h, err := hashFingerprintCanonical(in)
			out = append(out, h, r108kindsRender(err))
		}
		return out
	})
	r108kindsRun(t, "uiErrorMessage", 500, func(v interface{}) interface{} {
		return []string{uiErrorMessage(v), toolResultFromErrorContent(types.ToolErrorContent{Error: v}).Output.Value.(string)}
	})
	r108kindsRun(t, "SafeValidateUIMessages", 500, func(v interface{}) interface{} {
		var out []string
		for _, msgs := range []interface{}{
			[]UIMessage{{ID: "m", Role: "user", Metadata: v, Parts: []UIMessagePart{&TextUIPart{Text: "x"}}}},
			[]interface{}{map[string]interface{}{"id": "m", "role": "user", "metadata": v, "parts": []interface{}{map[string]interface{}{"type": "text", "text": "x"}}}},
		} {
			res := SafeValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: msgs})
			out = append(out, fmt.Sprint(res.Success, res.Error))
		}
		return out
	})
}
