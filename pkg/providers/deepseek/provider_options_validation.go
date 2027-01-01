package deepseek

import (
	"fmt"
	"reflect"
	"unicode/utf16"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// deepseekUserIDMax is .max(512, 'userId must be at most 512 characters long'):
// the length counts UTF-16 code units like JS and carries TS's message.
func deepseekUserIDMax(path string, v interface{}) error {
	if err := providerutils.OptString(path, v); err != nil {
		return err
	}
	if len(utf16.Encode([]rune(reflect.ValueOf(v).String()))) > 512 {
		return fmt.Errorf("userId must be at most 512 characters long (at %s)", path)
	}
	return nil
}

var zero, twenty = 0, 20

// deepseekChatOptionsSchema mirrors deepseekLanguageModelChatOptions (TS
// chat/deepseek-chat-language-model-options.ts).
var deepseekChatOptionsSchema = providerutils.OptionSchema{
	"logprobs":    providerutils.OptBool,
	"topLogprobs": providerutils.OptInt(&zero, &twenty),
	"userId": providerutils.OptAnd(
		providerutils.OptMatch(deepseekUserIDPattern, "userId must match /^[a-zA-Z0-9_-]+$/"),
		deepseekUserIDMax,
	),
	"thinking": providerutils.OptObject(providerutils.OptionSchema{
		"type": providerutils.OptEnum("adaptive", "enabled", "disabled"),
	}),
	"reasoningEffort":  providerutils.OptEnum("low", "medium", "high", "xhigh", "max"),
	"strictJsonSchema": providerutils.OptBool,
}

func (m *LanguageModel) validateChatProviderOptions(providerOptions map[string]interface{}) error {
	_, err := providerutils.ParseProviderOptions(m.provider.providerOptionsName(), providerOptions, deepseekChatOptionsSchema)
	return err
}

// deepseekMessageOptionsSchema mirrors deepseekAssistantMessageProviderOptions
// (name for every role; prefix only true), which TS parses for each message.
var deepseekMessageOptionsSchema = providerutils.OptionSchema{
	"name":   providerutils.OptString,
	"prefix": providerutils.OptTrue,
}

// deepseekFilePartOptionsSchema mirrors deepseekFilePartProviderOptions.
var deepseekFilePartOptionsSchema = providerutils.OptionSchema{
	"imageDetail": providerutils.OptEnum("low", "high", "original", "auto"),
	"fileData":    providerutils.OptTrue,
}
