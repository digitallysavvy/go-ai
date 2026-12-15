package tsrec

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

// uiMessages decodes the `messages` option of a recorded call (TS UIMessage
// JSON, which pkg/ai decodes natively).
func uiMessages(v interface{}) ([]ai.UIMessage, error) {
	var ms []ai.UIMessage
	if err := into(v, &ms); err != nil {
		return nil, untranslatable("messages do not decode as UI messages: %v", err)
	}
	return ms, nil
}

func lastAssistantAdapter(f func([]ai.UIMessage) bool) PureFn {
	return func(args []interface{}) (interface{}, error) {
		o, ok := arg(args, 0).(map[string]interface{})
		if !ok {
			return nil, argErr("lastAssistantMessageIs", arg(args, 0))
		}
		if err := onlyKeys(o, "messages"); err != nil {
			return nil, err
		}
		ms, err := uiMessages(o["messages"])
		if err != nil {
			return nil, err
		}
		return f(ms), nil
	}
}

func validateAdapter(f func(context.Context, ai.ValidateUIMessagesOptions) ([]ai.UIMessage, error)) PureFn {
	return func(args []interface{}) (interface{}, error) {
		o, ok := arg(args, 0).(map[string]interface{})
		if !ok {
			return nil, argErr("validateUIMessages", arg(args, 0))
		}
		if err := onlyKeys(o, "messages"); err != nil {
			return nil, err
		}
		var msgs interface{}
		if m, ok := o["messages"]; ok && m != nil {
			msgs = jsonable(m)
		}
		return f(context.Background(), ai.ValidateUIMessagesOptions{Messages: msgs})
	}
}

func init() {
	pureFiles = append(pureFiles,
		pureFile{Pkg: "ai", TestFile: "src/ui/last-assistant-message-is-complete-with-tool-calls.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"lastAssistantMessageIsCompleteWithToolCalls": lastAssistantAdapter(ai.LastAssistantMessageIsCompleteWithToolCalls),
		}}},
		pureFile{Pkg: "ai", TestFile: "src/ui/validate-ui-messages.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
			"validateUIMessages":         validateAdapter(ai.ValidateUIMessages),
			"validateUIMessagesForAgent": validateAdapter(ai.ValidateUIMessagesForAgent),
			"safeValidateUIMessages": func(args []interface{}) (interface{}, error) {
				o, ok := arg(args, 0).(map[string]interface{})
				if !ok {
					return nil, argErr("safeValidateUIMessages", arg(args, 0))
				}
				if err := onlyKeys(o, "messages"); err != nil {
					return nil, err
				}
				var msgs interface{}
				if m, ok := o["messages"]; ok && m != nil {
					msgs = jsonable(m)
				}
				r := ai.SafeValidateUIMessages(context.Background(), ai.ValidateUIMessagesOptions{Messages: msgs})
				if r.Success {
					return map[string]interface{}{"success": true, "data": r.Data}, nil
				}
				return map[string]interface{}{"success": false, "error": tsErr(r.Error)}, nil
			},
		}}},
	)
}
