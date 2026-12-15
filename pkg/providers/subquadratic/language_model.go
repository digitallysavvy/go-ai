package subquadratic

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// chatProviderName is the provider ID of SubQ chat models (TS 'subquadratic.chat').
const chatProviderName = "subquadratic.chat"

// LanguageModel is the SubQ chat model: the OpenAI-compatible Chat
// Completions model plus the SubQ request adapters and the encrypted
// reasoning handling. Mirrors TS SubquadraticChatLanguageModel.
type LanguageModel struct {
	base     provider.LanguageModel
	provider *Provider
	modelID  string
}

var _ provider.LanguageModel = (*LanguageModel)(nil)

// Format implements fmt.Formatter so that no verb prints the provider's
// credential through the model's unexported fields.
func (m LanguageModel) Format(f fmt.State, _ rune) {
	_, _ = fmt.Fprintf(f, "subquadratic.LanguageModel{ModelID:%q}", m.modelID)
}

// SpecificationVersion returns "v4".
func (m *LanguageModel) SpecificationVersion() string { return "v4" }

// Provider returns "subquadratic.chat".
func (m *LanguageModel) Provider() string { return chatProviderName }

// ModelID returns the model ID.
func (m *LanguageModel) ModelID() string { return m.modelID }

// SupportsTools reports that the model supports tool calling.
func (m *LanguageModel) SupportsTools() bool { return m.base.SupportsTools() }

// SupportsStructuredOutput reports JSON schema response formats (TS
// supportsStructuredOutputs: true).
func (m *LanguageModel) SupportsStructuredOutput() bool { return true }

// SupportsImageInput reports image input.
func (m *LanguageModel) SupportsImageInput() bool { return m.base.SupportsImageInput() }

// SupportedURLs is the base model's: none (TS supportedUrls: {}).
func (m *LanguageModel) SupportedURLs() map[string][]string {
	if s, ok := m.base.(interface{ SupportedURLs() map[string][]string }); ok {
		return s.SupportedURLs()
	}
	return map[string][]string{}
}

// DoGenerate generates one response. A reasoning part that is an encrypted
// trace is returned as empty text with the trace in
// ProviderMetadata["subquadratic"]["encryptedContent"].
func (m *LanguageModel) DoGenerate(ctx context.Context, opts *provider.GenerateOptions) (*types.GenerateResult, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	result, err := m.base.DoGenerate(ctx, withEncryptedReasoningAsText(opts))
	if err != nil || result == nil {
		return result, err
	}
	for i, part := range result.Content {
		var reasoning types.ReasoningContent
		switch r := part.(type) {
		case types.ReasoningContent:
			reasoning = r
		case *types.ReasoningContent:
			if r == nil {
				continue
			}
			reasoning = *r
		default:
			continue
		}
		if !encryptedReasoning.MatchString(reasoning.Text) {
			continue
		}
		metadata, merr := withEncryptedContent(reasoning.ProviderMetadata, reasoning.Text)
		if merr != nil {
			return nil, merr
		}
		reasoning.Text = ""
		reasoning.ProviderMetadata = metadata
		result.Content[i] = reasoning
	}
	return result, nil
}

// DoStream streams a response. Reasoning deltas that can still be an
// encrypted trace are held back, so a trace split across chunks is never
// emitted as text.
func (m *LanguageModel) DoStream(ctx context.Context, opts *provider.GenerateOptions) (provider.TextStream, error) {
	if opts == nil {
		opts = &provider.GenerateOptions{}
	}
	stream, err := m.base.DoStream(ctx, withEncryptedReasoningAsText(opts))
	if err != nil || stream == nil {
		return stream, err
	}
	return &encryptedReasoningStream{inner: stream, held: map[string]*traceMatcher{}}, nil
}

// encryptedReasoning matches an encrypted reasoning trace
// (TS encryptedReasoning). traceMatcher is its incremental, prefix-aware form.
var encryptedReasoning = regexp.MustCompile(`^rt1\.\d+\.[A-Za-z0-9+/=]+$`)

// withEncryptedContent is TS withEncryptedContent: the existing provider
// metadata with subquadratic.encryptedContent set (other subquadratic keys
// are kept).
func withEncryptedContent(existing json.RawMessage, encrypted string) (json.RawMessage, error) {
	metadata := map[string]interface{}{}
	if len(existing) > 0 {
		var parsed map[string]interface{}
		if err := json.Unmarshal(existing, &parsed); err == nil && parsed != nil {
			metadata = parsed
		}
	}
	inner, _ := metadata["subquadratic"].(map[string]interface{})
	merged := make(map[string]interface{}, len(inner)+1)
	for k, v := range inner {
		merged[k] = v
	}
	merged["encryptedContent"] = encrypted
	metadata["subquadratic"] = merged
	return jsonstr.StdMarshal(metadata)
}

// withEncryptedReasoningAsText is TS withEncryptedReasoningAsText: an
// assistant reasoning part whose providerOptions.subquadratic.encryptedContent
// is a string has its text replaced by that string, which the Chat
// Completions converter sends back as reasoning_content. The caller's options
// are not modified; a nil options value is an empty call.
func withEncryptedReasoningAsText(opts *provider.GenerateOptions) *provider.GenerateOptions {
	if opts == nil {
		return &provider.GenerateOptions{}
	}
	var messages []types.Message
	for i, msg := range opts.Prompt.Messages {
		if msg.Role != types.RoleAssistant {
			continue
		}
		var content []types.ContentPart
		for j, part := range msg.Content {
			var reasoning types.ReasoningContent
			switch r := part.(type) {
			case types.ReasoningContent:
				reasoning = r
			case *types.ReasoningContent:
				if r == nil {
					continue
				}
				reasoning = *r
			default:
				continue
			}
			encrypted, ok := encryptedContentOption(reasoning.ProviderOptions)
			if !ok {
				continue
			}
			if content == nil {
				content = append([]types.ContentPart(nil), msg.Content...)
			}
			reasoning.Text = encrypted
			content[j] = reasoning
		}
		if content == nil {
			continue
		}
		if messages == nil {
			messages = append([]types.Message(nil), opts.Prompt.Messages...)
		}
		msg.Content = content
		messages[i] = msg
	}
	if messages == nil {
		return opts
	}
	cp := *opts
	cp.Prompt.Messages = messages
	return &cp
}

// encryptedContentOption reads providerOptions.subquadratic.encryptedContent
// when it is a string.
func encryptedContentOption(options map[string]interface{}) (string, bool) {
	raw, present := options["subquadratic"]
	if !present || raw == nil {
		return "", false
	}
	switch v := raw.(type) {
	case map[string]interface{}:
		s, ok := v["encryptedContent"].(string)
		return s, ok
	case map[string]string:
		s, ok := v["encryptedContent"]
		return s, ok
	}
	normalized, _ := providerutils.NormalizeOptionsJSON(map[string]interface{}{"subquadratic": raw})["subquadratic"].(map[string]interface{})
	s, ok := normalized["encryptedContent"].(string)
	return s, ok
}

// subquadraticEffortMap is TS reasoningEffortMap: SubQ runs minimal, medium
// and xhigh as low, high and max, and rejects "none".
var subquadraticEffortMap = map[types.ReasoningLevel]string{
	types.ReasoningMinimal: "low",
	types.ReasoningLow:     "low",
	types.ReasoningMedium:  "high",
	types.ReasoningHigh:    "high",
	types.ReasoningXHigh:   "max",
	types.ReasoningMax:     "max",
}

// mapReasoning is the TS mapReasoning hook (mapReasoningToProviderEffort with
// the SubQ effort map).
func mapReasoning(reasoning types.ReasoningLevel, warnings *[]types.Warning) (string, bool) {
	return providerutils.MapReasoningToProviderEffort(&reasoning, subquadraticEffortMap, nil, warnings)
}

// transformRequestBody is TS transformSubquadraticRequestBody. SubQ rejects any
// temperature other than 1, and forced tool choice returns tool calls as text
// instead of tool_calls: "required" is sent as "auto", and a named tool leaves
// only that tool in tools with "auto".
func transformRequestBody(body map[string]interface{}) (map[string]interface{}, []types.Warning) {
	var warnings []types.Warning
	out := make(map[string]interface{}, len(body))
	for k, v := range body {
		out[k] = v
	}

	if temperature, present := body["temperature"]; present {
		if isNumberOne(temperature) {
			out["temperature"] = temperature
		} else {
			delete(out, "temperature")
			if temperature != nil {
				warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "temperature", Details: "SubQ only supports a temperature of 1. temperature is omitted."})
			}
		}
	}

	toolChoice, hasChoice := body["tool_choice"]
	if choice, ok := toolChoice.(string); ok && choice == "required" {
		warnings = append(warnings, types.Warning{
			Type: "unsupported", Feature: "toolChoice",
			Details: "toolChoice 'required' is not supported by this model because it does not return forced tool calls as tool calls. " +
				"Using 'auto' instead. Instruct the model to use a tool in the prompt and verify that a tool call was made.",
		})
		out["tool_choice"] = "auto"
		return out, warnings
	}
	if !hasChoice {
		return out, warnings
	}
	choice, ok := toolChoice.(map[string]interface{})
	if !ok {
		return out, warnings
	}
	function, _ := choice["function"].(map[string]interface{})
	name, ok := function["name"].(string)
	if !ok {
		return out, warnings
	}
	warnings = append(warnings, types.Warning{
		Type: "unsupported", Feature: "toolChoice",
		Details: "toolChoice 'tool' is not supported by this model because it does not return forced tool calls as tool calls. " +
			"Only the '" + name + "' tool is sent with 'auto' tool choice. " +
			"Instruct the model to use the tool in the prompt and verify that a tool call was made.",
	})
	out["tool_choice"] = "auto"
	switch tools := body["tools"].(type) {
	case []map[string]interface{}:
		kept := make([]map[string]interface{}, 0, len(tools))
		for _, tool := range tools {
			if toolName(tool) == name {
				kept = append(kept, tool)
			}
		}
		out["tools"] = kept
	case []interface{}:
		kept := make([]interface{}, 0, len(tools))
		for _, tool := range tools {
			if t, ok := tool.(map[string]interface{}); ok && toolName(t) == name {
				kept = append(kept, tool)
			}
		}
		out["tools"] = kept
	}
	return out, warnings
}

func toolName(tool map[string]interface{}) string {
	function, _ := tool["function"].(map[string]interface{})
	name, _ := function["name"].(string)
	return name
}

// isNumberOne is JS `value === 1` for the numeric forms a Go body can hold.
func isNumberOne(v interface{}) bool {
	switch n := v.(type) {
	case float64:
		return n == 1
	case float32:
		return n == 1
	case int:
		return n == 1
	case int8:
		return n == 1
	case int16:
		return n == 1
	case int32:
		return n == 1
	case int64:
		return n == 1
	case uint:
		return n == 1
	case uint8:
		return n == 1
	case uint16:
		return n == 1
	case uint32:
		return n == 1
	case uint64:
		return n == 1
	case json.Number:
		f, err := n.Float64()
		return err == nil && f == 1
	}
	return false
}
