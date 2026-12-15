package tsrec

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/ai"
)

func init() {
	pureFiles = append(pureFiles, pureFile{Pkg: "ai", TestFile: "src/ui/convert-to-model-messages.test.ts", Spec: PureSpec{Adapters: map[string]PureFn{
		"convertToModelMessages": convertToModelMessagesAdapter,
	}}})
}

func convertToModelMessagesAdapter(args []interface{}) (interface{}, error) {
	ms, opts, err := convertArgs(args)
	if err != nil {
		return nil, err
	}
	out, err := ai.ConvertToModelMessages(context.Background(), ms, opts)
	if err != nil {
		return nil, err
	}
	return goModelMessagesToTS(out), nil
}

func convertArgs(args []interface{}) ([]ai.UIMessage, ai.ConvertToModelMessagesOptions, error) {
	var opts ai.ConvertToModelMessagesOptions
	ms, ok := arg(args, 0).([]interface{})
	if !ok {
		return nil, opts, untranslatable("first argument is %T, not a message list", arg(args, 0))
	}
	if o, ok := arg(args, 1).(map[string]interface{}); ok {
		if err := onlyKeys(o, "ignoreIncompleteToolCalls"); err != nil {
			return nil, opts, err
		}
		opts.IgnoreIncompleteToolCalls, _ = o["ignoreIncompleteToolCalls"].(bool)
	} else if _, u := arg(args, 1).(Undefined); !u {
		return nil, opts, untranslatable("second argument is %T", arg(args, 1))
	}
	out, err := uiMessages(ms)
	return out, opts, err
}
