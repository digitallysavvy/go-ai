package prompt

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// ToOpenAIMessagesOptions controls provider-specific variations in
// ToOpenAIMessages behavior. The zero value matches the behavior of every
// non-OpenAI TS consumer of this wire format (Groq, DeepSeek,
// @ai-sdk/openai-compatible's Together/Fireworks/Mistral/Ollama/..., Alibaba):
// they all just JSON.stringify(part.input) with no sanitization.
type ToOpenAIMessagesOptions struct {
	// ThoughtSignatureKey enables Gemini thought signatures on replayed
	// tool calls, as in TS openai-compatible: a tool call's
	// providerOptions[key].thoughtSignature (or providerOptions.google's) is
	// sent as extra_content.google.thought_signature. Empty disables it.
	ThoughtSignatureKey string

	// SanitizeReplayedToolCallArguments matches OpenAI's own
	// serializeToolCallArguments (packages/openai/src/chat/convert-to-openai-chat-messages.ts):
	// a replayed RawArguments string that doesn't parse to a JSON object is
	// sent as "{}" rather than forwarded verbatim. This sanitization is
	// unique to OpenAI's chat-completions conversion in the TS SDK -- every
	// other provider that shares this OpenAI-shaped wire format
	// (Groq/DeepSeek/openai-compatible/Alibaba) does not do this, so callers
	// other than OpenAI's and Azure's own chat-completions models (Azure's
	// `chat()` factory wraps OpenAIChatLanguageModel in TS) must leave this
	// false.
	SanitizeReplayedToolCallArguments bool

	// IncludePromptCacheBreakpoint forwards a per-part
	// providerOptions.openai.promptCacheBreakpoint value as a
	// "prompt_cache_breakpoint" field on the emitted wire part (b2b1bb9,
	// convert-to-openai-chat-messages.ts's getPromptCacheBreakpoint). This is
	// unique to OpenAI's own chat-completions conversion in the TS SDK (the
	// shared @ai-sdk/openai-compatible base used by Together/Fireworks/
	// Mistral/Ollama/etc. has no such option) -- callers other than OpenAI's
	// and Azure's chat-completions models must leave this false.
	IncludePromptCacheBreakpoint bool

	// SpreadCompatMetadata merges providerOptions.openaiCompatible of each
	// message, content part, tool call and tool result into the emitted wire
	// object, as @ai-sdk/openai-compatible's getOpenAIMetadata does. Only
	// OpenAI-compatible callers set it.
	SpreadCompatMetadata bool

	// ReasoningKey, when set, replays assistant reasoning parts as a
	// top-level string field of that name on the assistant message:
	// "reasoning_content" for @ai-sdk/openai-compatible (TS #12049) and
	// "reasoning" for Groq, so multi-turn tool-call conversations keep their
	// thinking. OpenAI's own chat converter ignores reasoning parts, so only
	// callers whose TS converter replays them set this.
	ReasoningKey string

	// WrapToolErrorOutputs sends error-text and error-json tool outputs as
	// JSON.stringify({error: value}) so the model can tell a failed tool
	// execution from a successful result (TS #22209,
	// convert-to-openai-chat-messages.ts). Unique to OpenAI's own
	// chat-completions conversion; the shared @ai-sdk/openai-compatible
	// converter keeps the verbatim behavior, so every other caller must leave
	// this false.
	WrapToolErrorOutputs bool

	// StringifyBigIntAndCycles encodes tool-call arguments and json,
	// error-json and content tool outputs with
	// providerutils.StringifyWithBigIntAndCycles: a big integer is its decimal
	// string and a value that is its own ancestor is "[Circular]", where every
	// other converter rejects the prompt. Only the converters whose TS
	// counterpart calls stringifyWithBigIntAndCycles set it: OpenAI's chat
	// conversion (convert-to-openai-chat-messages.ts) and the OpenAI-compatible
	// chat conversion (convert-to-openai-compatible-chat-messages.ts).
	StringifyBigIntAndCycles bool

	// AssistantToolCallContentMode selects what "content" an assistant
	// message with tool calls emits, matching each TS converter's own
	// ternary exactly -- they differ per provider:
	//   - AssistantToolCallContentNull (default, "") matches OpenAI's own
	//     chat converter, @ai-sdk/openai-compatible's converter (Together/
	//     Fireworks/gmicloud/zai/...), and Alibaba's: `text || null` -- an
	//     empty accumulated text becomes a literal JSON null; non-empty text
	//     is forwarded as-is.
	//   - AssistantToolCallContentText matches Groq's `content: text`
	//     (convert-to-groq-chat-messages.ts): always the accumulated text
	//     verbatim, including an empty string -- content is never null.
	//   - AssistantToolCallContentOmit matches Cohere's
	//     `toolCalls.length > 0 ? undefined : text`
	//     (convert-to-cohere-chat-prompt.ts): the "content" key is left out
	//     of the message entirely whenever any tool call is present, even if
	//     text was also emitted.
	AssistantToolCallContentMode AssistantToolCallContentMode

	// AllowVideo emits a "video_url" content part for a video/* FileContent
	// (7dd9ec320c, convert-to-openai-compatible-chat-messages.ts's `topLevel
	// === 'video'` branch), matching @ai-sdk/openai-compatible's converter --
	// used by providers that wrap OpenAICompatibleChatLanguageModel directly
	// (Together, Fireworks, and Go's gmicloud/zai/ollama). OpenAI's own
	// Chat Completions converter (convert-to-openai-chat-messages.ts) has no
	// video case at all (it throws UnsupportedFunctionalityError for any
	// media type besides image/audio/PDF), so OpenAI's and Azure's chat
	// models must leave this false. Providers with their own local TS
	// converter that only ever handles images (Groq, Cohere, Alibaba) must
	// also leave this false.
	AllowVideo bool

	// SupportsMultiPartToolContent enables structured (multi-part) content
	// for a tool-result message whose output is "content" (text/file
	// blocks), emitting an array of OpenAI-compatible content parts
	// (text/image_url/video_url/input_audio/file, via the same conversion
	// as user-message file parts) instead of JSON.stringify-ing the whole
	// block array into a single string (TS commit 04be48fbf3, #21857:
	// @ai-sdk/openai-compatible's `supportsMultiPartToolContent` provider
	// setting). Defaults to false (every ToOpenAIMessages caller's prior
	// behavior): enable only for an endpoint documented to accept
	// structured tool-result content in Chat Completions requests.
	//
	// Unlike TS's convertToolContentPart, which throws
	// UnsupportedFunctionalityError for a "custom" content block, this
	// shared converter has no error return; a block that cannot be
	// represented as a structured part instead falls back to the whole
	// output's JSON-stringified string, the same as SupportsMultiPartToolContent
	// being false.
	SupportsMultiPartToolContent bool

	// Provider is the provider name used to resolve file parts whose data is
	// a provider reference (types.FileDataTypeReference) to the provider's
	// own file ID, emitted as {"type":"file","file":{"file_id":...}} (TS
	// #22466: @ai-sdk/openai-compatible resolves references via
	// resolveProviderReference with the model's providerOptionsName, e.g.
	// "together"). An empty Provider keeps the legacy behavior (only the
	// single-string FileContent.Reference is honored). A reference with no ID
	// for Provider is reported as *errors.NoSuchProviderReferenceError by
	// ToOpenAIMessagesWithError; ToOpenAIMessages cannot return it and falls
	// back to the legacy shape.
	Provider string

	// CompatFileValidation applies @ai-sdk/openai-compatible's strict file
	// handling (convertToOpenAICompatibleContentPart) to user and tool-result
	// content; it is shorthand for FileParts = FilePartsOpenAICompatible when
	// FileParts is unset. A custom tool content block is also rejected.
	// Violations are reported by ToOpenAIMessagesWithError as
	// *errors.UnsupportedFunctionalityError; ToOpenAIMessages cannot return them
	// and keeps the lenient file shape.
	CompatFileValidation bool

	// FileParts selects the user file-part conversion rules (see
	// FilePartMode). Rejected files are reported by ToOpenAIMessagesWithError
	// as *errors.UnsupportedFunctionalityError; ToOpenAIMessages cannot return
	// the error and falls back to the legacy file part.
	FileParts FilePartMode

	// MessageNameKey, when set, reads each message's participant name from
	// providerOptions[MessageNameKey].name (TS OpenAIChatMessageProviderOptions,
	// 243bf221a8; OpenAI and Azure chat set "openai"). The name is sent on
	// system, developer, user and assistant messages and wins over the Go-only
	// types.Message.Name; a tool message with a name sends none and records
	// the warning "message name on tool messages" (ToOpenAIMessagesWithWarnings).
	// A non-string name is an InvalidArgumentError ("invalid <key> provider
	// options") from ToOpenAIMessagesWithError.
	MessageNameKey string
}

// FilePartMode selects which TS converter's user file-part rules
// ToOpenAIMessages follows. The zero value keeps the lenient legacy shapes.
type FilePartMode int

const (
	// FilePartsLegacy emits a generic {"type":"file"} part for any file the
	// strict modes would reject (cohere, alibaba and other direct callers).
	FilePartsLegacy FilePartMode = iota
	// FilePartsOpenAIChat follows convert-to-openai-chat-messages.ts: images,
	// wav/mp3 audio and PDF data; everything else is an
	// UnsupportedFunctionalityError.
	FilePartsOpenAIChat
	// FilePartsOpenAICompatible follows
	// convert-to-openai-compatible-chat-messages.ts: images, video, wav/mp3
	// audio, PDF data and text/* files (sent as text parts).
	FilePartsOpenAICompatible
	// FilePartsGroq follows convert-to-groq-chat-messages.ts: images only.
	FilePartsGroq
)

// providerRefResolver resolves provider file references during conversion
// and records the first conversion error.
type providerRefResolver struct {
	provider string
	// strict is the openai-compatible mode: tool-result file parts follow
	// the same rules and custom tool content blocks are rejected.
	strict bool
	err    error
	// warnings are the conversion warnings (TS convertToOpenAIChatMessages
	// `warnings`).
	warnings []types.Warning
}

func (r *providerRefResolver) fail(err error) {
	if r != nil && r.err == nil {
		r.err = err
	}
}

// AssistantToolCallContentMode is documented on
// ToOpenAIMessagesOptions.AssistantToolCallContentMode.
type AssistantToolCallContentMode string

const (
	// AssistantToolCallContentNull is the zero value / default.
	AssistantToolCallContentNull AssistantToolCallContentMode = ""
	AssistantToolCallContentText AssistantToolCallContentMode = "text"
	AssistantToolCallContentOmit AssistantToolCallContentMode = "omit"
)

// ToOpenAIMessages converts unified messages to OpenAI Chat Completions format.
//
// Key invariants maintained:
//   - Assistant messages that contain tool calls emit a top-level "tool_calls"
//     array, which OpenAI requires to be present before any "tool" role messages.
//   - Tool role messages emit "tool_call_id" as a top-level field and their
//     result as a plain string in "content" — the format OpenAI expects.
//
// opts is variadic so existing call sites are unaffected; at most the first
// element is used.
func ToOpenAIMessages(messages []types.Message, opts ...ToOpenAIMessagesOptions) []map[string]interface{} {
	result, _ := ToOpenAIMessagesWithError(messages, opts...)
	return result
}

// ToOpenAIMessagesWithError is ToOpenAIMessages that also reports prompt
// conversion errors, currently a file part whose provider reference has no
// file ID for ToOpenAIMessagesOptions.Provider
// (*errors.NoSuchProviderReferenceError). The returned messages are still
// complete on error (the offending part is emitted in the legacy shape) so
// callers that ignore the error behave as with ToOpenAIMessages.
func ToOpenAIMessagesWithError(messages []types.Message, opts ...ToOpenAIMessagesOptions) ([]map[string]interface{}, error) {
	result, _, err := ToOpenAIMessagesWithWarnings(messages, opts...)
	return result, err
}

// ToOpenAIMessagesWithWarnings is ToOpenAIMessagesWithError that also returns
// the conversion warnings (for example a message name on a tool message, see
// ToOpenAIMessagesOptions.MessageNameKey).
func ToOpenAIMessagesWithWarnings(messages []types.Message, opts ...ToOpenAIMessagesOptions) ([]map[string]interface{}, []types.Warning, error) {
	var opt ToOpenAIMessagesOptions
	if len(opts) > 0 {
		opt = opts[0]
	}
	if opt.FileParts == FilePartsLegacy && opt.CompatFileValidation {
		opt.FileParts = FilePartsOpenAICompatible
	}
	check := providerutils.CheckToolPartsEncodable
	if opt.StringifyBigIntAndCycles {
		check = providerutils.CheckToolPartsEncodableWithBigIntAndCycles
	}
	if err := check(messages); err != nil {
		return nil, nil, err
	}
	refs := &providerRefResolver{provider: opt.Provider, strict: opt.FileParts == FilePartsOpenAICompatible}
	result := toOpenAIMessages(messages, opt, refs)
	if refs.err != nil {
		return result, refs.warnings, refs.err
	}
	return result, refs.warnings, nil
}

// openAIMessageName returns the participant name of msg: the
// providerOptions[MessageNameKey].name option when set (fromOption), else
// the Go-only msg.Name. A non-string option fails like TS
// parseProviderOptions (recorded on refs).
func openAIMessageName(msg types.Message, opt ToOpenAIMessagesOptions, refs *providerRefResolver) (name string, has, fromOption bool) {
	if opt.MessageNameKey != "" {
		obj, err := providerutils.ParseProviderOptions(opt.MessageNameKey, msg.ProviderOptions, providerutils.OptionSchema{"name": providerutils.OptString})
		if err != nil {
			refs.fail(err)
		} else if v, ok := obj["name"].(string); ok {
			return v, true, true
		}
	}
	return msg.Name, msg.Name != "", false
}

// ValidateProviderFileReferences reports the
// *errors.NoSuchProviderReferenceError ToOpenAIMessagesWithError would
// return for a file part whose provider reference has no file ID for
// providerName. Providers whose request builders cannot return an error call
// it before building the body.
func ValidateProviderFileReferences(messages []types.Message, providerName string) error {
	return ValidateOpenAIFileParts(messages, FilePartsOpenAICompatible, providerName)
}

// ValidateOpenAIFileParts reports the *errors.UnsupportedFunctionalityError (or
// NoSuchProviderReferenceError) the TS converter for mode raises for a user
// file part. Providers whose request builders cannot return an error call it
// before building the body.
//
// It validates file parts only: the conversion uses the lenient tool-value
// encoding (StringifyBigIntAndCycles), because every caller runs its own
// tool-part check first (CheckResponseFormatSchema or its
// WithBigIntAndCycles variant), which decides whether a cycle or a big
// integer in a tool value is an error for that provider.
func ValidateOpenAIFileParts(messages []types.Message, mode FilePartMode, providerName string) error {
	_, err := ToOpenAIMessagesWithError(messages, ToOpenAIMessagesOptions{Provider: providerName, FileParts: mode, StringifyBigIntAndCycles: true})
	return err
}

// RejectProviderReferenceFiles returns an *errors.UnsupportedFunctionalityError
// ("file parts with provider references") when any message holds a file part
// whose data is a provider reference. Providers with no file-ID API (Groq,
// Mistral chat, Alibaba chat, Cohere, ...) call it before building a request,
// matching their TS converters.
func RejectProviderReferenceFiles(messages []types.Message) error {
	for _, msg := range messages {
		for _, part := range msg.Content {
			var fc types.FileContent
			switch p := part.(type) {
			case types.FileContent:
				fc = p
			case *types.FileContent:
				if p == nil {
					continue
				}
				fc = *p
			default:
				continue
			}
			if fc.FileData.Type == types.FileDataTypeReference {
				return &providererrors.UnsupportedFunctionalityError{Functionality: "file parts with provider references"}
			}
		}
	}
	return nil
}

func toOpenAIMessages(messages []types.Message, opt ToOpenAIMessagesOptions, refs *providerRefResolver) []map[string]interface{} {
	messages = MergeConsecutiveToolMessages(messages)
	result := make([]map[string]interface{}, 0, len(messages))

	for _, msg := range messages {
		name, hasName, nameFromOption := openAIMessageName(msg, opt, refs)

		// ── Tool role messages ────────────────────────────────────────────────
		// OpenAI requires: {"role":"tool","tool_call_id":"...","content":"..."}
		// tool_call_id and content are both top-level; there is no content array.
		if msg.Role == types.RoleTool {
			if nameFromOption {
				// TS 243bf221a8: tool messages carry no name.
				refs.warnings = append(refs.warnings, types.Warning{Type: "unsupported", Feature: "message name on tool messages"})
			}
			for _, part := range msg.Content {
				if p, ok := part.(types.ToolResultContent); ok {
					toolMsg := map[string]interface{}{
						"role":         "tool",
						"tool_call_id": p.ToolCallID,
					}
					if opt.SupportsMultiPartToolContent {
						if parts, ok := openAIToolResultContentParts(p, refs); ok {
							toolMsg["content"] = parts
							spreadCompatMetadata(toolMsg, p.ProviderOptions, opt.SpreadCompatMetadata)
							result = append(result, toolMsg)
							continue
						}
					}
					text := openAIToolResultTextWithErrors(p, opt.WrapToolErrorOutputs, opt.StringifyBigIntAndCycles)
					if opt.IncludePromptCacheBreakpoint {
						if bp, ok := openAIToolResultPromptCacheBreakpoint(p); ok {
							toolMsg["content"] = []map[string]interface{}{
								{"type": "text", "text": text, "prompt_cache_breakpoint": bp},
							}
							spreadCompatMetadata(toolMsg, p.ProviderOptions, opt.SpreadCompatMetadata)
							result = append(result, toolMsg)
							continue
						}
					}
					toolMsg["content"] = text
					spreadCompatMetadata(toolMsg, p.ProviderOptions, opt.SpreadCompatMetadata)
					result = append(result, toolMsg)
				}
			}
			continue
		}

		// ── System role messages ────────────────────────────────────────────────
		// TS convertToOpenAIChatMessages's system/developer case: system message
		// content is a plain string (no per-part providerOptions in TS's core
		// types), so the promptCacheBreakpoint carrier is the MESSAGE's own
		// providerOptions field (types.Message.ProviderOptions), not a content
		// part's -- unlike user/assistant/tool messages. Only forwarded when
		// IncludePromptCacheBreakpoint is set (OpenAI/Azure chat only); other
		// ToOpenAIMessages callers keep emitting a plain string via the generic
		// path below, matching @ai-sdk/openai-compatible's system case, which has
		// no such option.
		if opt.IncludePromptCacheBreakpoint && msg.Role == types.RoleSystem {
			text := assistantTextContent(msg.Content)
			systemMsg := map[string]interface{}{"role": string(msg.Role)}
			if bp, ok := openAIPromptCacheBreakpoint(msg.ProviderOptions); ok {
				systemMsg["content"] = []map[string]interface{}{
					{"type": "text", "text": text, "prompt_cache_breakpoint": bp},
				}
			} else {
				systemMsg["content"] = text
			}
			if hasName {
				systemMsg["name"] = name // TS 243bf221a8
			}
			result = append(result, systemMsg)
			continue
		}

		// TS system messages carry their content as one string (the core
		// prompt joins it), so the system text parts are joined here too
		// rather than sent as a content-part array.
		if msg.Role == types.RoleSystem {
			systemMsg := map[string]interface{}{"role": string(msg.Role), "content": assistantTextContent(msg.Content)}
			if hasName {
				systemMsg["name"] = name
			}
			spreadCompatMetadata(systemMsg, msg.ProviderOptions, opt.SpreadCompatMetadata)
			result = append(result, systemMsg)
			continue
		}

		// ── All other roles ───────────────────────────────────────────────────
		openAIMsg := map[string]interface{}{
			"role": string(msg.Role),
		}

		// Assistant messages that made tool calls must carry the tool_calls array
		// so that the subsequent tool role messages are considered valid by OpenAI.
		if msg.Role == types.RoleAssistant && len(msg.ToolCalls) == 0 {
			// TS-shaped assistant messages carry tool calls as content parts.
			for _, part := range msg.Content {
				var tc types.ToolCallContent
				switch p := part.(type) {
				case types.ToolCallContent:
					tc = p
				case *types.ToolCallContent:
					if p == nil {
						continue
					}
					tc = *p
				default:
					continue
				}
				msg.ToolCalls = append(msg.ToolCalls, types.ToolCall{ID: tc.ToolCallID, ToolName: tc.ToolName, Arguments: tc.Arguments, RawArguments: tc.Input})
			}
		}
		if msg.Role == types.RoleAssistant && len(msg.ToolCalls) > 0 {
			toolCalls := openAIToolCalls(msg.ToolCalls, opt.SanitizeReplayedToolCallArguments, opt.StringifyBigIntAndCycles)
			if opt.SpreadCompatMetadata {
				for _, part := range msg.Content {
					if tc, ok := part.(types.ToolCallContent); ok {
						for _, c := range toolCalls {
							if id, _ := c["id"].(string); id == tc.ToolCallID {
								spreadCompatMetadata(c, tc.ProviderOptions, true)
							}
						}
					}
				}
			}
			if opt.ThoughtSignatureKey != "" {
				applyThoughtSignatures(toolCalls, msg, opt.ThoughtSignatureKey)
			}
			openAIMsg["tool_calls"] = toolCalls
			if reasoning := assistantReasoningContent(msg.Content); opt.ReasoningKey != "" && reasoning != "" {
				openAIMsg[opt.ReasoningKey] = reasoning
			}
			if opt.IncludePromptCacheBreakpoint {
				if textParts, hasBreakpoint := assistantTextPartsWithBreakpoint(msg.Content); hasBreakpoint {
					openAIMsg["content"] = textParts
					if hasName {
						openAIMsg["name"] = name
					}
					spreadCompatMetadata(openAIMsg, msg.ProviderOptions, opt.SpreadCompatMetadata)
					result = append(result, openAIMsg)
					continue
				}
			}
			text := assistantTextContent(msg.Content)
			switch opt.AssistantToolCallContentMode {
			case AssistantToolCallContentOmit:
				// Leave "content" unset entirely (Cohere).
			case AssistantToolCallContentText:
				openAIMsg["content"] = text
			default:
				if text == "" {
					openAIMsg["content"] = nil
				} else {
					openAIMsg["content"] = text
				}
			}
			if hasName {
				openAIMsg["name"] = name
			}
			spreadCompatMetadata(openAIMsg, msg.ProviderOptions, opt.SpreadCompatMetadata)
			result = append(result, openAIMsg)
			continue
		}

		// Assistant messages without tool calls: TS concatenates every text
		// part into one content string (an array of text parts only when a
		// part carries a prompt cache breakpoint) and ignores every other part
		// type. Messages holding provider-specific custom blocks keep the
		// part-array form below.
		if msg.Role == types.RoleAssistant && !hasOpenAICustomBlock(msg.Content) {
			if opt.IncludePromptCacheBreakpoint {
				if textParts, hasBreakpoint := assistantTextPartsWithBreakpoint(msg.Content); hasBreakpoint {
					openAIMsg["content"] = textParts
				}
			}
			if _, set := openAIMsg["content"]; !set {
				openAIMsg["content"] = assistantTextContent(msg.Content)
			}
			if reasoning := assistantReasoningContent(msg.Content); opt.ReasoningKey != "" && reasoning != "" {
				openAIMsg[opt.ReasoningKey] = reasoning
			}
			if hasName {
				openAIMsg["name"] = name
			}
			spreadCompatMetadata(openAIMsg, msg.ProviderOptions, opt.SpreadCompatMetadata)
			result = append(result, openAIMsg)
			continue
		}

		// Handle content parts. The single-text fast path is skipped when
		// IncludePromptCacheBreakpoint is set and that lone part carries a
		// breakpoint -- TS convertToOpenAIChatMessages only takes the plain
		// string shortcut when getPromptCacheBreakpoint(content[0].providerOptions) == null.
		useSingleTextShortcut := len(msg.Content) == 1 && msg.Content[0].ContentType() == "text"
		if useSingleTextShortcut && opt.IncludePromptCacheBreakpoint {
			if textContent, ok := msg.Content[0].(types.TextContent); ok {
				if _, has := openAIPromptCacheBreakpoint(textContent.ProviderOptions); has {
					useSingleTextShortcut = false
				}
			}
		}
		singleTextMetadata := false
		if useSingleTextShortcut {
			if textContent, ok := msg.Content[0].(types.TextContent); ok {
				openAIMsg["content"] = textContent.Text
				// TS spreads the lone text part's metadata, not the message's.
				if msg.Role == types.RoleUser {
					spreadCompatMetadata(openAIMsg, textContent.ProviderOptions, opt.SpreadCompatMetadata)
					singleTextMetadata = true
				}
			}
		} else if len(msg.Content) > 0 {
			contentParts := make([]map[string]interface{}, 0, len(msg.Content))
			for partIndex, part := range msg.Content {
				switch p := part.(type) {
				case types.TextContent:
					textPart := map[string]interface{}{
						"type": "text",
						"text": p.Text,
					}
					spreadCompatMetadata(textPart, p.ProviderOptions, opt.SpreadCompatMetadata)
					if opt.IncludePromptCacheBreakpoint {
						if bp, ok := openAIPromptCacheBreakpoint(p.ProviderOptions); ok {
							textPart["prompt_cache_breakpoint"] = bp
						}
					}
					contentParts = append(contentParts, textPart)
				case types.ImageContent:
					var imageData string
					if p.URL != "" {
						imageData = p.URL
					} else {
						imageData = fmt.Sprintf("data:%s;base64,%s",
							p.MimeType, base64.StdEncoding.EncodeToString(p.Image))
					}
					imageURL := map[string]interface{}{
						"url": imageData,
					}
					if detail := openAIImageDetail(p.ProviderOptions); detail != nil {
						imageURL["detail"] = detail
					}
					imagePart := map[string]interface{}{
						"type":      "image_url",
						"image_url": imageURL,
					}
					spreadCompatMetadata(imagePart, p.ProviderOptions, opt.SpreadCompatMetadata)
					if opt.IncludePromptCacheBreakpoint {
						if bp, ok := openAIPromptCacheBreakpoint(p.ProviderOptions); ok {
							imagePart["prompt_cache_breakpoint"] = bp
						}
					}
					contentParts = append(contentParts, imagePart)
				case types.FileContent:
					var filePart map[string]interface{}
					if opt.FileParts != FilePartsLegacy {
						strict, err := openAIStrictFilePart(p, opt.FileParts, refs)
						if err != nil {
							if refs.err == nil {
								refs.err = err
							}
						} else if strict != nil {
							filePart = strict
						}
					}
					if filePart == nil {
						filePart = openAIFileContentPartResolving(p, opt.AllowVideo, refs)
					}
					if opt.SpreadCompatMetadata {
						withDefaultPDFFilename(filePart, "document.pdf")
					} else {
						withDefaultPDFFilename(filePart, fmt.Sprintf("part-%d.pdf", partIndex))
					}
					spreadCompatMetadata(filePart, p.ProviderOptions, opt.SpreadCompatMetadata)
					if opt.IncludePromptCacheBreakpoint {
						if bp, ok := openAIPromptCacheBreakpoint(p.ProviderOptions); ok {
							filePart["prompt_cache_breakpoint"] = bp
						}
					}
					contentParts = append(contentParts, filePart)
				case types.CustomContent:
					// CustomContent in assistant messages may carry OpenAI-specific
					// provider options. Forward the openai-keyed options verbatim if
					// present; otherwise skip.
					if openaiOpts, ok := providerutils.NormalizeProviderOptionsObject(p.ProviderOptions["openai"]); ok {
						block := map[string]interface{}{}
						for k, v := range openaiOpts {
							block[k] = v
						}
						contentParts = append(contentParts, block)
					}
				case types.ReasoningFileContent:
					// Reasoning files are not re-sent to OpenAI.
				}
			}
			// TS content.map(...) sends a user message whose parts were all
			// skipped as content: [] (convert-to-openai-compatible-chat-
			// messages.ts:255-262).
			if len(contentParts) > 0 || msg.Role == types.RoleUser {
				openAIMsg["content"] = contentParts
			}
		} else if msg.Role == types.RoleAssistant {
			openAIMsg["content"] = ""
		} else if msg.Role == types.RoleUser {
			// A user message with no parts (core drops empty text parts)
			// is content: [] in TS, not a message without content.
			openAIMsg["content"] = []map[string]interface{}{}
		}

		if hasName {
			openAIMsg["name"] = name
		}
		if !singleTextMetadata {
			spreadCompatMetadata(openAIMsg, msg.ProviderOptions, opt.SpreadCompatMetadata)
		}

		result = append(result, openAIMsg)
	}

	return result
}

func openAIToolCalls(toolCalls []types.ToolCall, sanitizeReplayedArguments, bigIntCycles bool) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(toolCalls))
	for _, tc := range toolCalls {
		arguments := tc.RawArguments
		if arguments != "" {
			// 2523403 (OpenAI only -- see ToOpenAIMessagesOptions): a replayed
			// RawArguments string that doesn't parse to a JSON object (e.g. an
			// array, string, number, or invalid JSON) is sent as "{}" instead
			// of forwarded verbatim.
			//
			// TS 4ae6986cd8: an input that is a JSON string literal holding
			// JSON (a Go string Input) is the TS string input itself, so it
			// is sent as the JSON it holds instead of double-encoded. OpenAI
			// keeps it only when it is an object (convert-to-openai-chat-
			// messages.ts serializeToolCallArguments); the OpenAI-compatible
			// family, Groq and Cohere send any valid JSON as is and other
			// text as its JSON string (SerializeToolCallArguments).
			if sanitizeReplayedArguments {
				if text, value, ok := JSONStringToolInput(arguments); ok {
					if _, isObject := value.(map[string]interface{}); isObject {
						arguments = text
					} else {
						arguments = "{}"
					}
				} else {
					var probe interface{}
					if err := jsonexact.Unmarshal([]byte(arguments), &probe); err != nil {
						arguments = "{}"
					} else if _, isObject := probe.(map[string]interface{}); !isObject {
						arguments = "{}"
					} else {
						// TS stringifyWithBigIntAndCycles(input): the parsed
						// object re-stringified.
						arguments = providerutils.CompactJSON(json.RawMessage(arguments))
					}
				}
			} else {
				arguments = SerializeToolCallArguments(arguments)
			}
		} else {
			args := tc.Arguments
			if args == nil {
				args = map[string]interface{}{}
			}
			arguments = stringifyToolValue(args, bigIntCycles)
		}
		result = append(result, map[string]interface{}{
			"id":   tc.ID,
			"type": "function",
			"function": map[string]interface{}{
				"name":      tc.ToolName,
				"arguments": arguments,
			},
		})
	}
	return result
}

// spreadCompatMetadata merges providerOptions.openaiCompatible into dst (TS
// `...getOpenAIMetadata(x)`): metadata keys overwrite earlier wire keys.
func spreadCompatMetadata(dst map[string]interface{}, providerOptions map[string]interface{}, enabled bool) {
	if !enabled {
		return
	}
	meta, _ := providerutils.NormalizeProviderOptionsObject(providerOptions["openaiCompatible"])
	for k, v := range meta {
		dst[k] = v
	}
}

func assistantTextContent(content []types.ContentPart) string {
	var b strings.Builder
	for _, part := range content {
		switch text := part.(type) {
		case types.TextContent:
			b.WriteString(text.Text)
		case *types.TextContent:
			if text != nil {
				b.WriteString(text.Text)
			}
		}
	}
	return b.String()
}

// assistantReasoningContent concatenates an assistant message's reasoning
// parts (TS openai-compatible `reasoning += part.text`).
func assistantReasoningContent(content []types.ContentPart) string {
	var b strings.Builder
	for _, part := range content {
		switch r := part.(type) {
		case types.ReasoningContent:
			b.WriteString(r.Text)
		case *types.ReasoningContent:
			if r != nil {
				b.WriteString(r.Text)
			}
		}
	}
	return b.String()
}

// hasOpenAICustomBlock reports whether content holds a CustomContent part
// carrying openai-keyed provider options that must be forwarded verbatim.
func hasOpenAICustomBlock(content []types.ContentPart) bool {
	for _, part := range content {
		if c, ok := part.(types.CustomContent); ok {
			if _, ok := providerutils.NormalizeProviderOptionsObject(c.ProviderOptions["openai"]); ok {
				return true
			}
		}
	}
	return false
}

// assistantTextPartsWithBreakpoint builds the per-part "text" array TS emits
// for an assistant message's content when any text part carries a
// providerOptions.openai.promptCacheBreakpoint (convert-to-openai-chat-messages.ts's
// assistant case: `content: hasPromptCacheBreakpoint ? textParts : ...`).
// It always includes every text part -- not just the one(s) with a
// breakpoint -- once any single part triggers the array form. The second
// return value reports whether any part actually had a breakpoint.
func assistantTextPartsWithBreakpoint(content []types.ContentPart) ([]map[string]interface{}, bool) {
	textParts := make([]map[string]interface{}, 0, len(content))
	hasBreakpoint := false
	for _, part := range content {
		text, ok := part.(types.TextContent)
		if !ok {
			continue
		}
		textPart := map[string]interface{}{
			"type": "text",
			"text": text.Text,
		}
		if bp, ok := openAIPromptCacheBreakpoint(text.ProviderOptions); ok {
			textPart["prompt_cache_breakpoint"] = bp
			hasBreakpoint = true
		}
		textParts = append(textParts, textPart)
	}
	if !hasBreakpoint {
		return nil, false
	}
	return textParts, true
}

// openAIPromptCacheBreakpoint extracts providerOptions.openai.promptCacheBreakpoint
// verbatim (TS getPromptCacheBreakpoint, convert-to-openai-chat-messages.ts).
// The value is forwarded as-is -- TS types it as `{ mode: 'explicit' }` but
// never inspects its shape, only whether it is present.
func openAIPromptCacheBreakpoint(providerOptions map[string]interface{}) (interface{}, bool) {
	if providerOptions == nil {
		return nil, false
	}
	openaiOpts, ok := providerutils.NormalizeProviderOptionsObject(providerOptions["openai"])
	if !ok {
		return nil, false
	}
	bp, ok := openaiOpts["promptCacheBreakpoint"]
	if !ok || bp == nil {
		return nil, false
	}
	return bp, true
}

// toolResultContentBlockProviderOptions extracts ProviderOptions from a tool
// result content block, if the concrete block type carries one.
func toolResultContentBlockProviderOptions(block types.ToolResultContentBlock) map[string]interface{} {
	switch b := block.(type) {
	case types.TextContentBlock:
		return b.ProviderOptions
	case types.ImageContentBlock:
		return b.ProviderOptions
	case types.FileContentBlock:
		return b.ProviderOptions
	case types.CustomContentBlock:
		return b.ProviderOptions
	default:
		return nil
	}
}

// openAIToolResultPromptCacheBreakpoint mirrors TS's tool-response
// promptCacheBreakpoint resolution (convert-to-openai-chat-messages.ts):
// for a "content" output, the first content-block breakpoint found wins;
// otherwise the output's own providerOptions; falling back to the tool
// response part's own providerOptions.
func openAIToolResultPromptCacheBreakpoint(p types.ToolResultContent) (interface{}, bool) {
	if p.Output != nil {
		if p.Output.Type == types.ToolResultOutputContent {
			for _, block := range p.Output.Content {
				if bp, ok := openAIPromptCacheBreakpoint(toolResultContentBlockProviderOptions(block)); ok {
					return bp, true
				}
			}
		} else if bp, ok := openAIPromptCacheBreakpoint(p.Output.ProviderOptions); ok {
			return bp, true
		}
	}
	return openAIPromptCacheBreakpoint(p.ProviderOptions)
}

// openAIToolResultText extracts a plain string from a ToolResultContent for
// use as the "content" field of an OpenAI tool role message. Mirrors TS's
// tool-response contentValue switch (convert-to-openai-chat-messages.ts, and
// identically @ai-sdk/openai-compatible's convert-to-openai-compatible-chat-
// messages.ts, so this applies to every ToOpenAIMessages caller): text and
// error-text forward the value verbatim, execution-denied uses the denial
// reason (or the default message), and content/json/error-json all
// JSON.stringify the output's value. "content" is JSON.stringify of the whole
// block array, not a first-text-block extraction (follow-up C, b2e53c3).
// resolveToolOutput (shared with the Anthropic converter) also handles the
// legacy Result/Error fields (P1-1 7259126).
func openAIToolResultText(p types.ToolResultContent) string {
	return openAIToolResultTextWithErrors(p, false, false)
}

// openAIToolResultTextWithErrors is openAIToolResultText with optional
// {"error": value} wrapping of error-text / error-json outputs (OpenAI's own
// chat converter only; see ToOpenAIMessagesOptions.WrapToolErrorOutputs).
func openAIToolResultTextWithErrors(p types.ToolResultContent, wrapErrors, bigIntCycles bool) string {
	out := resolveToolOutput(p)
	if wrapErrors && (out.kind == "error-text" || out.kind == "error-json") {
		return stringifyToolValue(map[string]interface{}{"error": out.value}, bigIntCycles)
	}
	switch out.kind {
	case "text", "error-text":
		return stringValue(out.value)
	case "execution-denied":
		if out.hasReason {
			return out.reason
		}
		return "Tool call execution denied."
	case "content":
		// Mirror ToolResultOutput.MarshalJSON's Value/Content precedence so a
		// round-tripped (Value set) and a natively built (Content set) output
		// produce the same wire text.
		var value interface{} = out.content
		if out.value != nil {
			value = out.value
		}
		if value == nil {
			value = []types.ToolResultContentBlock{}
		}
		return stringifyToolValue(value, bigIntCycles)
	default: // json, error-json
		return stringifyToolValue(out.value, bigIntCycles)
	}
}

// stringifyToolValue is JSON.stringify of a tool value, or TS
// stringifyWithBigIntAndCycles when bigIntCycles is set
// (ToOpenAIMessagesOptions.StringifyBigIntAndCycles). The prompt was checked
// before conversion, so the fallback is never reached in practice.
func stringifyToolValue(v interface{}, bigIntCycles bool) string {
	if bigIntCycles {
		if s, err := providerutils.StringifyWithBigIntAndCycles(v); err == nil {
			return s
		}
	}
	return jsonStringify(v)
}

// openAIToolResultContentParts converts a "content" kind tool-result
// output's blocks into structured OpenAI-compatible content parts, used
// only when ToOpenAIMessagesOptions.SupportsMultiPartToolContent is set.
// Mirrors TS's convertToolContentPart (packages/openai-compatible's
// convert-to-openai-compatible-chat-messages.ts, commit 04be48fbf3,
// #21857). ok is false when the output isn't "content" kind, or any block
// can't be represented as a structured part -- the caller then falls back
// to openAIToolResultText's JSON-stringified string, matching
// SupportsMultiPartToolContent being false (see its doc comment for why
// this differs from TS's throwing behavior).
func openAIToolResultContentParts(p types.ToolResultContent, refs *providerRefResolver) (parts []map[string]interface{}, ok bool) {
	out := resolveToolOutput(p)
	if out.kind != "content" {
		return nil, false
	}
	// Mirror openAIToolResultText's ToolResultOutput.MarshalJSON Value/
	// Content precedence: a round-tripped output carries blocks in Value,
	// a natively built one in Content.
	blocks, hasValueBlocks := out.value.([]types.ToolResultContentBlock)
	if !hasValueBlocks {
		blocks = out.content
	}
	parts = make([]map[string]interface{}, 0, len(blocks))
	for _, block := range blocks {
		part, ok := openAIToolResultContentBlockPart(block, refs)
		if !ok {
			return nil, false
		}
		parts = append(parts, part)
	}
	return parts, true
}

// openAIToolResultContentBlockPart converts one tool-result content block
// into the structured OpenAI-compatible content-part shape, reusing
// openAIFileContentPart's (lenient) file/image conversion. ok is false for a
// block type with no representable shape here (e.g. a provider-specific
// custom block), signaling the caller to fall back to the stringified form.
func openAIToolResultContentBlockPart(block types.ToolResultContentBlock, refs *providerRefResolver) (map[string]interface{}, bool) {
	switch b := block.(type) {
	case types.TextContentBlock:
		// TS convertToOpenAICompatibleContentPart spreads each part's
		// providerOptions.openaiCompatible metadata.
		part := map[string]interface{}{"type": "text", "text": b.Text}
		spreadCompatMetadata(part, b.ProviderOptions, true)
		return part, true
	case types.FileContentBlock:
		fc := types.FileContent{
			MediaType:       firstNonEmpty(b.MediaType, b.FileData.MediaType),
			Filename:        b.Filename,
			URL:             b.URL,
			Reference:       b.Reference,
			Text:            b.Text,
			Data:            b.Data,
			ProviderOptions: b.ProviderOptions,
		}
		if !b.FileData.IsZero() {
			fc.FileData = b.FileData
		}
		part := strictToolFilePart(fc, refs)
		if part == nil {
			part = openAIFileContentPartResolving(fc, true, refs)
		}
		withDefaultPDFFilename(part, "document.pdf")
		spreadCompatMetadata(part, b.ProviderOptions, true)
		return part, true
	case types.ImageContentBlock:
		img := types.FileContent{
			MediaType:       b.MediaType,
			Data:            b.Data,
			ProviderOptions: b.ProviderOptions,
		}
		part := strictToolFilePart(img, refs)
		if part == nil {
			part = openAIFileContentPartResolving(img, true, refs)
		}
		spreadCompatMetadata(part, b.ProviderOptions, true)
		return part, true
	default:
		if refs != nil && refs.strict && block != nil && block.ToolResultContentType() == "custom" {
			refs.fail(&providererrors.UnsupportedFunctionalityError{Functionality: "custom tool content parts"})
		}
		return nil, false
	}
}

// strictToolFilePart converts a tool-result file part with the
// openai-compatible rules (TS convertToolContentPart uses
// convertToOpenAICompatibleContentPart). It returns nil when the lenient path
// should handle the part (not compat mode, a provider reference, or an error
// already recorded on refs).
func strictToolFilePart(file types.FileContent, refs *providerRefResolver) map[string]interface{} {
	if refs == nil || !refs.strict {
		return nil
	}
	part, err := openAIStrictFilePart(file, FilePartsOpenAICompatible, refs)
	if err != nil {
		refs.fail(err)
		return nil
	}
	return part
}

// ExtractSystemMessage extracts the system message from a list of messages
// Used for providers that handle system messages separately (like Anthropic)
func ExtractSystemMessage(messages []types.Message) string {
	for _, msg := range messages {
		if msg.Role == types.RoleSystem && len(msg.Content) > 0 {
			if textContent, ok := msg.Content[0].(types.TextContent); ok {
				return textContent.Text
			}
		}
	}
	return ""
}

func openAIFileContentPart(file types.FileContent, allowVideo bool) map[string]interface{} {
	return openAIFileContentPartResolving(file, allowVideo, nil)
}

func openAIFileContentPartResolving(file types.FileContent, allowVideo bool, refs *providerRefResolver) map[string]interface{} {
	// The core builds file parts with the tagged FileData only (for example
	// from UI messages); sync the legacy Data/URL/Reference/Text fields this
	// converter reads.
	if !file.FileData.IsZero() {
		if normalized, err := NormalizeFileContent(file); err == nil {
			file = normalized
		}
	}
	// A provider-reference file resolves to the provider's own file ID for
	// any media type (TS #22466), keeping the part-level
	// providerOptions.openaiCompatible metadata.
	if refs != nil && file.FileData.Type == types.FileDataTypeReference {
		id, err := providerutils.ResolveProviderReference(file.FileData.Reference, refs.provider)
		if err == nil {
			part := map[string]interface{}{
				"type": "file",
				"file": map[string]interface{}{"file_id": id},
			}
			if meta, ok := providerutils.NormalizeProviderOptionsObject(file.ProviderOptions["openaiCompatible"]); ok {
				for k, v := range meta {
					part[k] = v
				}
			}
			return part
		}
		if refs.err == nil {
			refs.err = err
		}
	}
	mediaType := firstNonEmpty(file.MediaType, file.MimeType, file.FileData.MediaType)
	if strings.HasPrefix(mediaType, "image/") || mediaType == "image" {
		imageURL := file.URL
		if imageURL == "" && len(file.Data) > 0 {
			imageURL = fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString(file.Data))
		}
		image := map[string]interface{}{
			"url": imageURL,
		}
		if detail := openAIImageDetail(file.ProviderOptions); detail != nil {
			image["detail"] = detail
		}
		return map[string]interface{}{
			"type":      "image_url",
			"image_url": image,
		}
	}

	// Video content parts (7dd9ec320c, openai-compatible's video_url branch):
	// only for callers that opt in via AllowVideo (see
	// ToOpenAIMessagesOptions.AllowVideo doc comment) -- OpenAI's own chat
	// converter has no video support at all.
	if allowVideo && (strings.HasPrefix(mediaType, "video/") || mediaType == "video") {
		videoURL := file.URL
		if videoURL == "" && len(file.Data) > 0 {
			videoURL = fmt.Sprintf("data:%s;base64,%s", mediaType, base64.StdEncoding.EncodeToString(file.Data))
		}
		return map[string]interface{}{
			"type": "video_url",
			"video_url": map[string]interface{}{
				"url": videoURL,
			},
		}
	}

	// Audio content parts use OpenAI's dedicated input_audio wire shape
	// rather than the generic "file" shape (TS convert-to-openai-chat-messages.ts):
	// only inline data is supported (audio URLs aren't), and only wav/mp3.
	if len(file.Data) > 0 {
		var format string
		switch mediaType {
		case "audio/wav":
			format = "wav"
		case "audio/mp3", "audio/mpeg":
			format = "mp3"
		}
		if format != "" {
			return map[string]interface{}{
				"type": "input_audio",
				"input_audio": map[string]interface{}{
					"data":   base64.StdEncoding.EncodeToString(file.Data),
					"format": format,
				},
			}
		}
	}

	// PDFs use the Chat Completions shape of both TS converters: a filename
	// and file_data as a data URI. The filename default (part-<index>.pdf for
	// OpenAI, document.pdf for OpenAI-compatible) is applied by the caller.
	if len(file.Data) > 0 && file.Reference == "" && file.URL == "" && file.Text == "" && mediaType == "application/pdf" {
		fileObject := map[string]interface{}{
			"file_data": "data:application/pdf;base64," + base64.StdEncoding.EncodeToString(file.Data),
		}
		if file.Filename != "" {
			fileObject["filename"] = file.Filename
		}
		return map[string]interface{}{"type": "file", "file": fileObject}
	}

	fileObject := map[string]interface{}{}
	if file.Filename != "" {
		fileObject["filename"] = file.Filename
	}
	switch {
	case file.Reference != "":
		fileObject["file_id"] = file.Reference
	case file.URL != "":
		fileObject["file_url"] = file.URL
	case file.Text != "":
		fileObject["file_data"] = file.Text
	case len(file.Data) > 0:
		fileObject["file_data"] = base64.StdEncoding.EncodeToString(file.Data)
	}
	if mediaType != "" {
		fileObject["media_type"] = mediaType
	}
	return map[string]interface{}{
		"type": "file",
		"file": fileObject,
	}
}

// withDefaultPDFFilename names a data-URI PDF file part that carries no
// filename (TS `part.filename ?? name`).
func withDefaultPDFFilename(part map[string]interface{}, name string) {
	file, ok := part["file"].(map[string]interface{})
	if !ok {
		return
	}
	if data, _ := file["file_data"].(string); !strings.HasPrefix(data, "data:application/pdf;base64,") {
		return
	}
	if _, has := file["filename"]; !has {
		file["filename"] = name
	}
}

// openAIImageDetail is TS `part.providerOptions?.openai?.imageDetail`: the
// value is forwarded as given, of any type (the API rejects a bad one; TS
// forwards it too). The Go alias `detail` is read when imageDetail is absent.
// nil means absent or null.
func openAIImageDetail(providerOptions map[string]interface{}) interface{} {
	if providerOptions == nil {
		return nil
	}
	openaiOpts, ok := providerutils.NormalizeProviderOptionsObject(providerOptions["openai"])
	if !ok {
		return nil
	}
	if detail, ok := openaiOpts["imageDetail"]; ok && detail != nil {
		return detail
	}
	if detail, ok := openaiOpts["detail"]; ok && detail != nil {
		return detail
	}
	return nil
}

// SimpleTextToMessages converts a simple text prompt to a message list
func SimpleTextToMessages(text string) []types.Message {
	return []types.Message{
		{
			Role: types.RoleUser,
			Content: []types.ContentPart{
				types.TextContent{Text: text},
			},
		},
	}
}

// MessagesToSimpleText converts a message list to simple text
// This is a lossy conversion and only works for simple text-only conversations
func MessagesToSimpleText(messages []types.Message) string {
	var result string
	for _, msg := range messages {
		for _, part := range msg.Content {
			if textContent, ok := part.(types.TextContent); ok {
				if result != "" {
					result += "\n"
				}
				result += textContent.Text
			}
		}
	}
	return result
}

// AddToolResultsToMessages adds tool results to a message list
func AddToolResultsToMessages(messages []types.Message, toolResults []types.ToolResult) []types.Message {
	if len(toolResults) == 0 {
		return messages
	}

	// Create content parts for tool results
	contentParts := make([]types.ContentPart, len(toolResults))
	for i, result := range toolResults {
		contentParts[i] = types.ToolResultContent{
			ToolCallID: result.ToolCallID,
			ToolName:   result.ToolName,
			Result:     result.Result,
		}
	}

	// Add as a tool message
	return append(messages, types.Message{
		Role:    types.RoleTool,
		Content: contentParts,
	})
}

// ValidateMessages validates that messages are well-formed
func ValidateMessages(messages []types.Message) error {
	if len(messages) == 0 {
		return fmt.Errorf("messages cannot be empty")
	}

	for i, msg := range messages {
		if msg.Role == "" {
			return fmt.Errorf("message %d has empty role", i)
		}
		if len(msg.Content) == 0 {
			return fmt.Errorf("message %d has empty content", i)
		}
	}

	return nil
}

// applyThoughtSignatures adds extra_content.google.thought_signature to the
// converted tool calls whose source carries a thought signature.
func applyThoughtSignatures(toolCalls []map[string]interface{}, msg types.Message, key string) {
	sigs := map[string]string{}
	// TS `providerOptions?.[key]?.thoughtSignature ??
	// providerOptions?.google?.thoughtSignature`, sent when truthy: a
	// non-null value under key wins even when it is "" (then nothing is
	// sent).
	fromOptions := func(po map[string]interface{}) (string, bool) {
		for _, k := range []string{key, "google"} {
			if m, ok := providerutils.NormalizeProviderOptionsObject(po[k]); ok {
				if v, ok := m["thoughtSignature"]; ok && v != nil {
					// TS `thoughtSignature ? String(thoughtSignature) : none`:
					// a falsy value (false, 0, "") sends nothing.
					if !providerutils.JSTruthy(v) {
						return "", true
					}
					return providerutils.JSString(v), true
				}
			}
		}
		return "", false
	}
	decided := map[string]bool{}
	for _, part := range msg.Content {
		if tc, ok := part.(types.ToolCallContent); ok {
			if sig, ok := fromOptions(tc.ProviderOptions); ok {
				sigs[tc.ToolCallID] = sig
				decided[tc.ToolCallID] = true
			}
		}
	}
	for _, tc := range msg.ToolCalls {
		if decided[tc.ID] {
			continue
		}
		if tc.ThoughtSignature != "" {
			sigs[tc.ID] = tc.ThoughtSignature
		} else if sig, ok := fromOptions(tc.ProviderMetadata); ok {
			sigs[tc.ID] = sig
		}
	}
	for _, c := range toolCalls {
		if id, _ := c["id"].(string); sigs[id] != "" {
			c["extra_content"] = map[string]interface{}{"google": map[string]interface{}{"thought_signature": sigs[id]}}
		}
	}
}

// ToolResultText returns the text a provider that sends tool results as plain
// strings uses for a tool-result part: text and error-text verbatim, the
// execution-denied reason (or "Tool call execution denied."), and
// JSON.stringify of the value (the block array for content outputs) otherwise.
func ToolResultText(p types.ToolResultContent) string {
	return openAIToolResultText(p)
}

// StringifyToolCallInput mirrors TS `JSON.stringify(part.input)` (the xAI
// Responses, Moonshot and Alibaba converters) for a Go tool call input given
// as its JSON text raw (ToolCallContent.Input, ToolCall.RawArguments): valid
// JSON is the TS parsed input and is sent re-stringified (JSON.stringify of
// the parsed value: compact, JS number spelling, JS key order); text that is
// not JSON (an invalid tool call, whose TS input is the raw string) is sent as
// its JSON string literal. raw must not be empty; callers serialize Arguments
// then.
func StringifyToolCallInput(raw string) string {
	if json.Valid([]byte(raw)) {
		return providerutils.CompactJSON(json.RawMessage(raw))
	}
	b, err := jsonstr.Marshal(raw)
	if err != nil {
		return raw
	}
	return string(b)
}

// StringToolCallInput mirrors TS `typeof part.input === 'string' ? part.input
// : JSON.stringify(part.input)` (the Open Responses converter) for a Go tool
// call input given as its JSON text raw: a JSON string literal is the TS
// string input and is sent as the text it holds, text that is not JSON (an
// invalid tool call's raw string) as is, and other JSON compacted.
func StringToolCallInput(raw string) string {
	var s string
	if strings.HasPrefix(strings.TrimSpace(raw), `"`) && json.Unmarshal([]byte(raw), &s) == nil {
		return s
	}
	if !json.Valid([]byte(raw)) {
		return raw
	}
	return providerutils.CompactJSON(json.RawMessage(raw))
}
