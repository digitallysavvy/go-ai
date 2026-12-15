package tsrec

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// goToolCallToTSParsed renders a parsed Go tool call as the TS tool-call
// content part: input is the object, or the raw text when it did not parse.
func goToolCallToTSParsed(c types.ToolCall) map[string]interface{} {
	m := map[string]interface{}{"type": "tool-call", "toolCallId": c.ID, "toolName": c.ToolName}
	switch {
	case c.Arguments != nil:
		m["input"] = FromGo(c.Arguments)
	case c.RawArguments != "":
		m["input"] = c.RawArguments
	default:
		m["input"] = map[string]interface{}{}
	}
	if c.ProviderExecuted {
		m["providerExecuted"] = true
	}
	if len(c.ProviderMetadata) > 0 {
		m["providerMetadata"] = FromGo(c.ProviderMetadata)
	}
	if c.Title != "" {
		m["title"] = c.Title
	}
	if len(c.ToolMetadata) > 0 {
		m["toolMetadata"] = FromGo(c.ToolMetadata)
	}
	if c.Dynamic {
		m["dynamic"] = true
	}
	if c.Invalid {
		m["invalid"] = true
	}
	if c.Error != nil {
		m["error"] = FromGo(c.Error)
	}
	return m
}

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/generate-text/parse-tool-call.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		"parseToolCall": func(args []interface{}) (interface{}, error) {
			o, ok := arg(args, 0).(map[string]interface{})
			if !ok {
				return nil, argErr("parseToolCall", arg(args, 0))
			}
			if err := onlyKeys(o, "toolCall", "tools", "messages", "instructions"); err != nil {
				return nil, err
			}
			tc, ok := o["toolCall"].(map[string]interface{})
			if !ok {
				return nil, argErr("parseToolCall toolCall", o["toolCall"])
			}
			if err := onlyKeys(tc, "type", "toolCallId", "toolName", "input", "providerExecuted", "dynamic", "providerMetadata"); err != nil {
				return nil, err
			}
			call := types.ToolCall{}
			call.ID, _ = tc["toolCallId"].(string)
			call.ToolName, _ = tc["toolName"].(string)
			call.RawArguments, _ = tc["input"].(string)
			call.ProviderExecuted, _ = tc["providerExecuted"].(bool)
			call.Dynamic, _ = tc["dynamic"].(bool)
			if pm, ok := tc["providerMetadata"].(map[string]interface{}); ok {
				call.ProviderMetadata = pm
			}
			tools, err := recordedToolsToGo(o["tools"])
			if err != nil {
				return nil, err
			}
			var msgs []types.Message
			if m, ok := o["messages"].([]interface{}); ok && len(m) > 0 {
				return nil, untranslatable("non-empty messages")
			}
			if s, ok := o["instructions"].(string); ok && s != "" {
				return nil, untranslatable("instructions are only observable through a repair callback")
			}
			got, err := ai.ParseToolCall(context.Background(), ai.ParseToolCallOptions{ToolCall: call, Tools: tools, Messages: msgs})
			if err != nil {
				return nil, err
			}
			return goToolCallToTSParsed(got), nil
		},
		"jsonSchema": func(args []interface{}) (interface{}, error) {
			return nil, untranslatable("test-setup helper call")
		},
	}}})
}
