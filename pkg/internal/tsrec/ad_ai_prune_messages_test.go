package tsrec

import (
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// tsModelMessages decodes a recorded TS ModelMessage list (types.Message
// reads the TS content-part shapes).
func tsModelMessages(v interface{}) ([]types.Message, error) {
	var ms []types.Message
	if err := into(v, &ms); err != nil {
		return nil, untranslatable("messages do not decode as model messages: %v", err)
	}
	return ms, nil
}

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/generate-text/prune-messages.test.ts", Spec: PureSpec{
		Adapters: map[string]PureFn{
			// pruneMessages({messages, reasoning, toolCalls, emptyMessages})
			"pruneMessages": func(args []interface{}) (interface{}, error) {
				o, ok := arg(args, 0).(map[string]interface{})
				if !ok {
					return nil, argErr("pruneMessages", arg(args, 0))
				}
				ms, err := tsModelMessages(o["messages"])
				if err != nil {
					return nil, err
				}
				var opts ai.PruneModelMessagesOptions
				if s, ok := o["reasoning"].(string); ok {
					opts.Reasoning = s
				}
				if s, ok := o["emptyMessages"].(string); ok {
					opts.EmptyMessages = s
				}
				switch tc := o["toolCalls"].(type) {
				case string:
					opts.ToolCalls = []ai.PruneToolCallsRule{{Type: tc}}
				case []interface{}:
					for _, r := range tc {
						rm, _ := r.(map[string]interface{})
						rule := ai.PruneToolCallsRule{}
						rule.Type, _ = rm["type"].(string)
						for _, t := range asList(rm["tools"]) {
							s, _ := t.(string)
							rule.Tools = append(rule.Tools, s)
						}
						opts.ToolCalls = append(opts.ToolCalls, rule)
					}
				}
				out, err := ai.PruneModelMessages(ms, opts)
				if err != nil {
					return nil, err
				}
				return goModelMessagesToTS(out), nil
			},
			"convertToModelMessages": convertToModelMessagesAdapter,
		},
	}})
}

func asList(v interface{}) []interface{} {
	l, _ := v.([]interface{})
	return l
}
