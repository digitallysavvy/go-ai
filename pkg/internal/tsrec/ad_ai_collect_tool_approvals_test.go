package tsrec

import (
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// modelMessages decodes the recorded TS ModelMessage list (types.Message
// decodes the TS JSON natively).
func modelMessages(v interface{}) ([]types.Message, error) {
	var ms []types.Message
	if err := into(v, &ms); err != nil {
		return nil, untranslatable("messages do not decode as model messages: %v", err)
	}
	return ms, nil
}

// goToolCallToTS renders a Go tool call as the TS tool-call content part.
func goToolCallToTS(c types.ToolCall) map[string]interface{} {
	m := map[string]interface{}{"type": "tool-call", "toolCallId": c.ID, "toolName": c.ToolName}
	in := interface{}(c.Arguments)
	if c.Arguments == nil {
		in = map[string]interface{}{}
	}
	m["input"] = FromGo(in)
	if c.Title != "" {
		m["title"] = c.Title
	}
	return m
}

func collectedToTS(list []ai.CollectedToolApproval) []interface{} {
	out := []interface{}{}
	for _, c := range list {
		m := map[string]interface{}{
			"approvalRequest":  FromGo(c.ApprovalRequest),
			"approvalResponse": FromGo(c.ApprovalResponse),
			"toolCall":         goToolCallToTS(c.ToolCall),
		}
		if c.ExistingToolResult != nil {
			m["existingToolResult"] = FromGo(*c.ExistingToolResult)
		}
		out = append(out, m)
	}
	return out
}

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/generate-text/collect-tool-approvals.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		"collectToolApprovals": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("collectToolApprovals", arg(args, 0))
			}
			if err := onlyKeys(o, "messages"); err != nil {
				return nil, err
			}
			ms, err := modelMessages(o["messages"])
			if err != nil {
				return nil, err
			}
			r, err := ai.CollectToolApprovals(ms)
			if err != nil {
				return nil, tsNamedErr(err)
			}
			return map[string]interface{}{
				"approvedToolApprovals": collectedToTS(r.ApprovedToolApprovals),
				"deniedToolApprovals":   collectedToTS(r.DeniedToolApprovals),
			}, nil
		},
	}}})
}
