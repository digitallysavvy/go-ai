package xai

import (
	"reflect"

	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// xaiResponsesOptionsSchema is xaiLanguageModelResponsesOptions
// (xai-responses-language-model-options.ts).
var xaiResponsesOptionsSchema = func() providerutils.OptionSchema {
	zero, eight := 0, 8
	return providerutils.OptionSchema{
		"reasoningEffort":    providerutils.OptEnum("none", "low", "medium", "high", "xhigh"),
		"reasoningSummary":   providerutils.OptEnum("auto", "concise", "detailed"),
		"logprobs":           providerutils.OptBool,
		"topLogprobs":        providerutils.OptInt(&zero, &eight),
		"minP":               providerutils.OptRange(0, 1),
		"maxTurns":           providerutils.OptInt(nil, nil),
		"parallelToolCalls":  providerutils.OptBool,
		"promptCacheKey":     providerutils.OptString,
		"safetyIdentifier":   providerutils.OptString,
		"serviceTier":        providerutils.OptEnum("default", "priority"),
		"store":              providerutils.OptBool,
		"previousResponseId": providerutils.OptString,
		"user":               providerutils.OptString,
		"include": providerutils.OptNullable(providerutils.OptArray(providerutils.OptEnum(
			"file_search_call.results", "web_search_call.action.sources", "code_interpreter_call.outputs",
			"reasoning.encrypted_content", "no_inline_citations"), 0, -1)),
	}
}()

// validateResponsesOptions is TS parseProviderOptions({provider: 'xai',
// schema: xaiLanguageModelResponsesOptions}). A typed XAIResponsesProviderOptions
// is read through its JSON form and checked like the equivalent map (a typed
// struct can hold an out-of-range topLogprobs or minP too).
func validateResponsesOptions(providerOptions map[string]interface{}) error {
	if xaiOptionIsNil(providerOptions["xai"]) {
		return nil // an untyped or typed nil (pointer, map, slice) is absent, like undefined
	}
	_, err := providerutils.ParseProviderOptions("xai", providerOptions, xaiResponsesOptionsSchema)
	return err
}

// xaiOptionIsNil reports whether a provider option value is nil, typed or not.
func xaiOptionIsNil(v interface{}) bool {
	if v == nil {
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Pointer, reflect.Map, reflect.Slice, reflect.Interface:
		return rv.IsNil()
	}
	return false
}
