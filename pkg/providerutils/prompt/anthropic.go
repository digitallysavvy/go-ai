package prompt

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/fileutil"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// This file mirrors packages/anthropic/src/convert-to-anthropic-prompt.ts
// (ai@7.0.113). Keep the structure of ConvertToAnthropicPrompt aligned with the
// TypeScript function so future diffs can be ported block by block.

// Anthropic beta flags that the prompt conversion itself can require.
const (
	AnthropicBetaFilesAPI                   = "files-api-2025-04-14"
	AnthropicBetaPDFs                       = "pdfs-2024-09-25"
	AnthropicBetaCompact                    = "compact-2026-09-04"
	AnthropicBetaMidConversationSystem      = "mid-conversation-system-2026-04-07"
	AnthropicBetaMidConversationToolChanges = "mid-conversation-tool-changes-2026-07-01"
	AnthropicBetaInlineTools                = "inline-tools-2026-09-15"
	AnthropicBetaMidConversationClearAt     = "mid-conversation-system-clear-at-2026-08-21"
	AnthropicBetaMidConversationOutputCfg   = "mid-conversation-output-config-2026-07-01"
	AnthropicBetaServerSideFallback         = "server-side-fallback-2026-06-01"
)

// anthropicMaxCacheBreakpoints is the maximum number of cache breakpoints
// Anthropic accepts per request.
const anthropicMaxCacheBreakpoints = 4

// anthropicProviderToolNames maps Anthropic provider tool IDs to the tool
// names used on the wire. Mirrors the providerToolNames table passed to
// createToolNameMapping in anthropic-language-model.ts.
var anthropicProviderToolNames = map[string]string{
	"anthropic.code_execution_20250522":    "code_execution",
	"anthropic.code_execution_20250825":    "code_execution",
	"anthropic.code_execution_20260120":    "code_execution",
	"anthropic.computer_20241022":          "computer",
	"anthropic.computer_20250124":          "computer",
	"anthropic.computer_20251124":          "computer",
	"anthropic.computer_toolset_20260801":  "computer",
	"anthropic.text_editor_20241022":       "str_replace_editor",
	"anthropic.text_editor_20250124":       "str_replace_editor",
	"anthropic.text_editor_20250429":       "str_replace_based_edit_tool",
	"anthropic.text_editor_20250728":       "str_replace_based_edit_tool",
	"anthropic.bash_20241022":              "bash",
	"anthropic.bash_20250124":              "bash",
	"anthropic.memory_20250818":            "memory",
	"anthropic.web_search_20250305":        "web_search",
	"anthropic.web_search_20260209":        "web_search",
	"anthropic.web_search_20260318":        "web_search",
	"anthropic.web_fetch_20250910":         "web_fetch",
	"anthropic.web_fetch_20260209":         "web_fetch",
	"anthropic.web_fetch_20260318":         "web_fetch",
	"anthropic.tool_search_regex_20251119": "tool_search_tool_regex",
	"anthropic.tool_search_bm25_20251119":  "tool_search_tool_bm25",
	"anthropic.advisor_20260301":           "advisor",
}

// AnthropicProviderToolName maps an Anthropic provider tool id (for example
// "anthropic.web_search_20250305", the Name the Go constructors give their
// tools) to the Anthropic wire tool name. It is the providerToolNames table
// only: whether a tool IS a provider tool is decided by its Type
// (providerutils.IsProviderToolType), never by looking its name up here.
// Unknown names are returned unchanged, like TS
// ToolNameMapping.toProviderToolName.
func AnthropicProviderToolName(toolName string) string {
	if providerName, ok := anthropicProviderToolNames[toolName]; ok {
		return providerName
	}
	return toolName
}

// AnthropicToolsetNames returns the toolset_name for toolset tools passed to
// the request, keyed by tool name. Mirrors getAnthropicToolsetNames in
// anthropic-language-model.ts, which selects the tools by id (ProviderID for
// a provider tool, else the Name the Go constructors give it), so a renamed
// computer toolset is found too.
func AnthropicToolsetNames(tools []types.Tool) map[string]string {
	out := map[string]string{}
	for _, t := range tools {
		if providerutils.ProviderToolID(t) == "anthropic.computer_toolset_20260801" {
			out[t.Name] = "computer"
		}
	}
	return out
}

// AnthropicCacheControlValidator mirrors CacheControlValidator from
// get-cache-control.ts: it extracts cache_control from provider options,
// rejects it on non-cacheable blocks and enforces the 4-breakpoint limit.
type AnthropicCacheControlValidator struct {
	breakpointCount int
	warnings        []types.Warning
	// providerOptionsName is the cache option namespace of compatible
	// providers (TS CacheControlValidator providerOptionsName). Empty means
	// only the canonical "anthropic" namespace is read.
	providerOptionsName string
}

// NewAnthropicCacheControlValidator creates a validator for one request.
func NewAnthropicCacheControlValidator() *AnthropicCacheControlValidator {
	return &AnthropicCacheControlValidator{}
}

// NewAnthropicCacheControlValidatorFor creates a validator that prefers the
// cache options in providerOptions[providerOptionsName] and falls back to the
// canonical "anthropic" namespace (TS CacheControlValidator constructor).
func NewAnthropicCacheControlValidatorFor(providerOptionsName string) *AnthropicCacheControlValidator {
	return &AnthropicCacheControlValidator{providerOptionsName: providerOptionsName}
}

// NewAnthropicCacheControlValidatorWithBreakpoints is
// NewAnthropicCacheControlValidatorFor with initialBreakpointCount
// breakpoints already used (TS CacheControlValidator initialBreakpointCount;
// a message thread with top-level cacheControl uses one).
func NewAnthropicCacheControlValidatorWithBreakpoints(providerOptionsName string, initialBreakpointCount int) *AnthropicCacheControlValidator {
	return &AnthropicCacheControlValidator{providerOptionsName: providerOptionsName, breakpointCount: initialBreakpointCount}
}

// GetCacheControl returns the cache_control value from the anthropic provider
// options (accepting both cacheControl and cache_control), or nil.
func (v *AnthropicCacheControlValidator) GetCacheControl(providerOptions map[string]interface{}, contextType string, canCache bool) interface{} {
	value := anthropicCacheControlFromOptions(providerOptions, v.providerOptionsName)
	if value == nil {
		return nil
	}
	if !canCache {
		v.warnings = append(v.warnings, types.Warning{
			Type:    "unsupported",
			Feature: "cache_control on non-cacheable context",
			Details: fmt.Sprintf("cache_control cannot be set on %s. It will be ignored.", contextType),
		})
		return nil
	}
	v.breakpointCount++
	if v.breakpointCount > anthropicMaxCacheBreakpoints {
		v.warnings = append(v.warnings, types.Warning{
			Type:    "unsupported",
			Feature: "cacheControl breakpoint limit",
			Details: fmt.Sprintf("Maximum %d cache breakpoints exceeded (found %d). This breakpoint will be ignored.", anthropicMaxCacheBreakpoints, v.breakpointCount),
		})
		return nil
	}
	return value
}

// Warnings returns the cache-control warnings collected so far.
func (v *AnthropicCacheControlValidator) Warnings() []types.Warning {
	return v.warnings
}

func anthropicCacheControlFromOptions(options map[string]interface{}, providerOptionsName string) interface{} {
	// Prefer the configured namespace, retaining the canonical namespace as a
	// fallback. Both cacheControl and cache_control are accepted (TS
	// custom?.cacheControl ?? custom?.cache_control ?? anthropic?.cacheControl
	// ?? anthropic?.cache_control: nil-only).
	names := make([]string, 0, 2)
	if providerOptionsName != "" && providerOptionsName != "anthropic" {
		names = append(names, providerOptionsName)
	}
	names = append(names, "anthropic")
	for _, name := range names {
		// The namespace is read through its JSON form (typed literals).
		ns := anthropicNamespace(options, name)
		if ns == nil {
			continue
		}
		raw, _ := options[name].(map[string]interface{})
		for _, key := range []string{"cacheControl", "cache_control"} {
			value, ok := ns[key]
			if !ok || value == nil {
				continue
			}
			// TS `if (!cacheControlValue) return undefined`: a JS-falsy value
			// (false, 0, "", NaN) is no cache control and uses no
			// breakpoint.
			if !providerutils.JSTruthy(value) {
				return nil
			}
			// The caller's own value is sent as given (same JSON).
			if original, ok := raw[key]; ok && original != nil {
				return original
			}
			return value
		}
	}
	return nil
}

// AnthropicMediaPartConverter lets compatible providers convert a file part
// into their own image or video block (TS AnthropicMediaPartConverter). The
// returned block must not carry cache_control; the converter adds it. A nil
// block (with a nil error) means "use the default conversion".
type AnthropicMediaPartConverter func(part types.FileContent) (map[string]interface{}, error)

// AnthropicPromptOptions configures ConvertToAnthropicPrompt.
type AnthropicPromptOptions struct {
	// ConvertMediaPart overrides the file conversion of user message parts
	// (including image parts, which are file parts with an image media type).
	// nil uses the default conversion.
	ConvertMediaPart AnthropicMediaPartConverter

	// SendReasoning controls whether reasoning parts are sent back as
	// thinking / redacted_thinking blocks. nil means true (TS default).
	SendReasoning *bool

	// ToProviderToolName maps a custom tool name to the Anthropic tool name
	// (providerutils.ToolNameMapping.ToProviderToolName of the request's
	// tools). nil maps nothing: a name in a history part selects no provider
	// tool unless a tool of the request (Type "provider") says so.
	ToProviderToolName func(toolName string) string

	// ToolsetNames maps custom tool names of toolset tools to the Anthropic
	// toolset_name (see AnthropicToolsetNames).
	ToolsetNames map[string]string

	// CacheControlValidator may be shared with tool preparation so the
	// breakpoint limit spans the whole request. nil creates a fresh one.
	CacheControlValidator *AnthropicCacheControlValidator

	// ConvertInlineTool converts a tool that a mid-conversation tool change
	// adds by value (`toolChanges: [{type: "tool_addition", tool}]`) into its
	// Anthropic tool definition, the same way the tools option is converted
	// (TS AnthropicInlineToolConverter). A nil definition skips the change
	// (its warnings and betas still apply). nil makes a by-value addition an
	// UnsupportedFunctionalityError.
	ConvertInlineTool func(tool types.Tool) (definition map[string]interface{}, warnings []types.Warning, betas []string, err error)

	// KeepMidConversationSystemMessages keeps a system message that follows
	// other messages in the messages list even when no system message comes
	// before it, instead of making it the top-level system prompt (TS
	// keepMidConversationSystemMessages; providerOptions.anthropic
	// midConversationSystemMessages).
	KeepMidConversationSystemMessages bool
}

// AnthropicPrompt is the converted Anthropic Messages API prompt.
type AnthropicPrompt struct {
	// System holds the top-level system text blocks (nil when absent).
	System []map[string]interface{}

	// Messages holds the converted messages.
	Messages []map[string]interface{}

	// Betas lists the anthropic-beta flags required by the prompt, in first-use order.
	Betas []string

	// Warnings holds conversion warnings, including cache-control warnings
	// from the validator.
	Warnings []types.Warning
}

type anthropicBlock struct {
	role     types.MessageRole // system, assistant, or user (user+tool)
	messages []types.Message
}

// groupAnthropicBlocks mirrors groupIntoBlocks: consecutive system, assistant,
// and user/tool messages are grouped into one block each.
func groupAnthropicBlocks(messages []types.Message) []anthropicBlock {
	var blocks []anthropicBlock
	for _, msg := range messages {
		role := msg.Role
		if role == types.RoleTool {
			role = types.RoleUser
		}
		if len(blocks) == 0 || blocks[len(blocks)-1].role != role {
			blocks = append(blocks, anthropicBlock{role: role})
		}
		blocks[len(blocks)-1].messages = append(blocks[len(blocks)-1].messages, msg)
	}
	return blocks
}

type anthropicConverter struct {
	opts      AnthropicPromptOptions
	validator *AnthropicCacheControlValidator
	betas     []string
	betaSet   map[string]bool
	warnings  []types.Warning
}

func (c *anthropicConverter) addBeta(beta string) {
	if c.betaSet[beta] {
		return
	}
	c.betaSet[beta] = true
	c.betas = append(c.betas, beta)
}

func (c *anthropicConverter) warn(message string) {
	c.warnings = append(c.warnings, types.Warning{Type: "other", Message: message})
}

func (c *anthropicConverter) toProviderToolName(name string) string {
	if c.opts.ToProviderToolName != nil {
		return c.opts.ToProviderToolName(name)
	}
	return name
}

// ConvertToAnthropicPrompt converts SDK messages to the Anthropic Messages API
// prompt shape. It mirrors convertToAnthropicPrompt from the TypeScript SDK:
//
//   - consecutive user and tool messages are merged into one "user" message
//     whose tool results become tool_result blocks;
//   - consecutive assistant messages are merged; tool calls become tool_use,
//     server_tool_use or mcp_tool_use blocks, provider-executed tool results
//     become their *_tool_result blocks, and reasoning becomes thinking /
//     redacted_thinking;
//   - the first system block becomes the top-level system prompt, later ones
//     become inline system messages (mid-conversation system beta);
//   - cache_control is read from part and message provider options.
func ConvertToAnthropicPrompt(messages []types.Message, opts AnthropicPromptOptions) (*AnthropicPrompt, error) {
	if err := providerutils.CheckToolPartsEncodable(messages); err != nil {
		return nil, err
	}
	c := &anthropicConverter{
		opts:      opts,
		validator: opts.CacheControlValidator,
		betaSet:   map[string]bool{},
	}
	if c.validator == nil {
		c.validator = NewAnthropicCacheControlValidator()
	}
	sendReasoning := opts.SendReasoning == nil || *opts.SendReasoning

	blocks := groupAnthropicBlocks(MergeConsecutiveToolMessages(messages))
	var system []map[string]interface{}
	out := make([]map[string]interface{}, 0, len(blocks))
	// lastUserMessageIndex tracks the out[] index of the last combined
	// user-block message that contains at least one genuine (non-tool-result)
	// user message with non-empty content -- used below to normalize dangling
	// programmatic caller metadata only in history BEFORE that point (TS
	// commit 8373a22603, #21623).
	lastUserMessageIndex := -1

	for i, block := range blocks {
		isLastBlock := i == len(blocks)-1
		switch block.role {
		case types.RoleSystem:
			if err := c.convertSystemBlock(block, i, &system, &out); err != nil {
				return nil, err
			}

		case types.RoleAssistant:
			content, err := c.convertAssistantBlock(block, isLastBlock, sendReasoning)
			if err != nil {
				return nil, err
			}
			if len(content) > 0 {
				out = append(out, map[string]interface{}{
					"role":    "assistant",
					"content": moveToolUseBlocksToEnd(content),
				})
			}

		default:
			// A tool-result sub-message does not end a turn -- only an
			// actual non-empty user message does -- so lastUserMessageIndex
			// is set from the original per-message roles inside this
			// (already tool+user merged) block, not from the block itself.
			for _, msg := range block.messages {
				if msg.Role != types.RoleTool && len(msg.Content) > 0 {
					lastUserMessageIndex = len(out)
					break
				}
			}
			content, err := c.convertUserBlock(block)
			if err != nil {
				return nil, err
			}
			out = append(out, map[string]interface{}{
				"role":    "user",
				"content": content,
			})
		}
	}

	normalizeOrphanedAnthropicCallers(out, lastUserMessageIndex, c)

	warnings := append(c.warnings, c.validator.Warnings()...)
	if opts.CacheControlValidator != nil {
		// Shared validator: the caller collects its warnings once.
		warnings = c.warnings
	}

	return &AnthropicPrompt{
		System:   system,
		Messages: out,
		Betas:    c.betas,
		Warnings: warnings,
	}, nil
}

// normalizeOrphanedAnthropicCallers omits dangling programmatic `caller`
// metadata (added by convertAssistantBlock via anthropicCaller) from
// converted assistant messages before lastUserMessageIndex, mirroring TS
// commit 8373a22603 (#21623). Pruning a multi-step conversation can remove a
// code execution source call while retaining a dependent tool call that
// still references it via caller.tool_id; Anthropic then rejects the next
// request with "source tool ... not found for tool use block ...". This
// retains the tool calls, results, ordering, and cache controls, and emits
// one warning per affected tool call -- it does not restore deleted
// execution history, so a historical call with a missing source is simply
// replayed without programmatic provenance.
//
// Only history strictly before lastUserMessageIndex is normalized: a
// tool-result message does not end a turn, so callers in an active
// continuation (not yet followed by a genuine user message) must keep their
// source intact so Anthropic can resume it. lastUserMessageIndex == -1
// (no genuine user message in the prompt) means nothing is normalized.
func normalizeOrphanedAnthropicCallers(out []map[string]interface{}, lastUserMessageIndex int, c *anthropicConverter) {
	// Resolve source IDs against actual emitted code execution
	// server_tool_use blocks (including custom tool names already resolved
	// to "code_execution" during conversion).
	codeExecutionToolCallIDs := map[string]bool{}
	for _, m := range out {
		if m["role"] != "assistant" {
			continue
		}
		contentParts, _ := m["content"].([]map[string]interface{})
		for _, part := range contentParts {
			if part["type"] == "server_tool_use" && part["name"] == "code_execution" {
				if id, ok := part["id"].(string); ok {
					codeExecutionToolCallIDs[id] = true
				}
			}
		}
	}

	warnedToolCallIDs := map[string]bool{}
	limit := lastUserMessageIndex
	if limit > len(out) {
		limit = len(out)
	}
	for i := 0; i < limit; i++ {
		m := out[i]
		if m["role"] != "assistant" {
			continue
		}
		contentParts, _ := m["content"].([]map[string]interface{})
		for _, part := range contentParts {
			callerRaw, hasCaller := part["caller"]
			if !hasCaller {
				continue
			}
			caller, ok := callerRaw.(map[string]interface{})
			if !ok || caller == nil {
				continue
			}
			callerType, _ := caller["type"].(string)
			// TS Set.has(caller.tool_id): only a string id can match.
			toolID := caller["tool_id"]
			toolIDText, _ := toolID.(string)
			if callerType == "direct" || codeExecutionToolCallIDs[toolIDText] {
				continue
			}

			toolCallID, _ := part["id"].(string)
			if toolCallID == "" {
				toolCallID, _ = part["tool_use_id"].(string)
			}
			delete(part, "caller")
			if !warnedToolCallIDs[toolCallID] {
				warnedToolCallIDs[toolCallID] = true
				c.warn(fmt.Sprintf("Omitted caller metadata for tool %s because source code execution tool %s is missing from the conversation history.", toolCallID, providerutils.JSString(toolID)))
			}
		}
	}
}

// ToAnthropicMessages converts messages to Anthropic wire messages using the
// default options. System messages are converted as in ConvertToAnthropicPrompt
// but only the messages list is returned; use ConvertToAnthropicPrompt to also
// get the system blocks, required betas, warnings and conversion errors.
// Parts that cannot be converted cause the whole conversion to fall back to an
// empty list.
func ToAnthropicMessages(messages []types.Message) []map[string]interface{} {
	converted, err := ConvertToAnthropicPrompt(messages, AnthropicPromptOptions{})
	if err != nil {
		return []map[string]interface{}{}
	}
	return converted.Messages
}

// ── system ───────────────────────────────────────────────────────────────────

type anthropicSystemMessage struct {
	content                 []map[string]interface{}
	clearAt                 interface{}
	effort                  interface{}
	toolChangeCount         int
	hasInlineToolDefinition bool
}

// anthropicToolChange is one validated toolChanges entry: a change by
// reference (toolName) or a tool addition by value (tool).
type anthropicToolChange struct {
	typ      string
	toolName string
	tool     *types.Tool
}

// anthropicInlineTool decodes the `tool` of a by-value tool addition: a
// types.Tool, or the TS shape {type: "function", name, inputSchema, ...} /
// {type: "provider", id, name, args, ...} (loose objects: description,
// strict, inputExamples and providerOptions carry over). ok is false when
// the value matches neither shape.
func anthropicInlineTool(v interface{}) (types.Tool, bool) {
	switch t := v.(type) {
	case types.Tool:
		return t, t.Name != ""
	case *types.Tool:
		if t == nil {
			return types.Tool{}, false
		}
		return *t, t.Name != ""
	}
	m, ok := v.(map[string]interface{})
	if !ok {
		if encoded, err := jsonstr.StdMarshalOmittingUnsupported(v); err == nil {
			_ = json.Unmarshal(encoded, &m)
		}
		if m == nil {
			return types.Tool{}, false
		}
	}
	name, nameOK := m["name"].(string)
	if !nameOK {
		return types.Tool{}, false
	}
	tool := types.Tool{Name: name}
	// Round 117: a present, non-null optional member of the wrong type is a
	// rejected shape (the caller gets "tool: invalid input"), never silently
	// dropped from the tool (TS forwards such a member to the API).
	if v, present := m["description"]; present && v != nil {
		d, isString := v.(string)
		if !isString {
			return types.Tool{}, false
		}
		tool.Description = d
	}
	if v, present := m["providerOptions"]; present && v != nil {
		po, isObject := v.(map[string]interface{})
		if !isObject {
			return types.Tool{}, false
		}
		tool.ProviderOptions = po
	}
	switch m["type"] {
	case "function":
		schema, ok := m["inputSchema"].(map[string]interface{})
		if !ok {
			return types.Tool{}, false
		}
		tool.Type = types.ToolTypeFunction
		tool.Parameters = schema
		if v, present := m["strict"]; present && v != nil {
			strict, isBool := v.(bool)
			if !isBool {
				return types.Tool{}, false
			}
			tool.Strict = &strict
		}
		if v, present := m["inputExamples"]; present && v != nil {
			examples, isList := v.([]interface{})
			if !isList {
				return types.Tool{}, false
			}
			for _, ev := range examples {
				em, isObject := ev.(map[string]interface{})
				if !isObject {
					return types.Tool{}, false
				}
				in, isInput := em["input"].(map[string]interface{})
				if !isInput {
					return types.Tool{}, false
				}
				tool.InputExamples = append(tool.InputExamples, types.ToolInputExample{Input: in})
			}
		}
	case "provider":
		id, idOK := m["id"].(string)
		args, argsOK := m["args"].(map[string]interface{})
		if !idOK || !argsOK {
			return types.Tool{}, false
		}
		tool.Type = types.ToolTypeProviderDefined
		tool.ProviderID = id
		tool.ProviderArgs = args
	default:
		return types.Tool{}, false
	}
	return tool, true
}

// isAnthropicComputerTool reports a computer use tool, which the API
// rejects inside a message (TS isComputerTool): it must be declared in the
// tools option and added by reference.
func isAnthropicComputerTool(tool types.Tool) bool {
	return providerutils.IsProviderToolType(tool) && strings.HasPrefix(providerutils.ProviderToolID(tool), "anthropic.computer_")
}

// anthropicSystemOptions is anthropicOptions for a system message, except that
// a types.Tool (or *types.Tool) given as the tool of a toolChanges entry stays
// the Go value: the JSON form of types.Tool names its schema "parameters", not
// the TS "inputSchema", so the normalized copy could not be read back as a tool.
func anthropicSystemOptions(providerOptions map[string]interface{}) map[string]interface{} {
	opts := anthropicOptions(providerOptions)
	rawNamespace, _ := providerOptions["anthropic"].(map[string]interface{})
	rawChanges, _ := rawNamespace["toolChanges"].([]interface{})
	changes, _ := opts["toolChanges"].([]interface{})
	if len(rawChanges) == 0 || len(rawChanges) != len(changes) {
		return opts
	}
	for i, rawChange := range rawChanges {
		rawMap, ok := rawChange.(map[string]interface{})
		if !ok {
			continue
		}
		switch rawMap["tool"].(type) {
		case types.Tool, *types.Tool:
		default:
			continue
		}
		// A normalized copy is a fresh value (only a map without Go values is
		// returned as is, and then it holds no types.Tool to replace).
		if change, ok := changes[i].(map[string]interface{}); ok {
			change["tool"] = rawMap["tool"]
		}
	}
	return opts
}

// validateAnthropicSystemMessageOptions mirrors TS parseProviderOptions with
// anthropicSystemMessageProviderOptions: clearAt, effort and toolChanges are
// schema-checked and a violation is an InvalidArgumentError. A toolChanges
// entry is a tool_addition or tool_removal by toolName, or a tool_addition
// by value (tool); like the TS union, an entry with a string toolName is a
// change by reference.
func validateAnthropicSystemMessageOptions(sysOpts map[string]interface{}) ([]anthropicToolChange, error) {
	invalid := func(format string, args ...interface{}) error {
		return providererrors.NewArgumentError("providerOptions", "invalid anthropic provider options", cycleguard.Errorf(format, args...))
	}
	// Every key of anthropicSystemMessageProviderOptions is `.optional()`, never
	// `.nullish()`: an explicit null fails the schema, only absent is unset.
	for _, key := range []string{"clearAt", "effort", "toolChanges"} {
		if v, ok := sysOpts[key]; ok && v == nil {
			return nil, invalid("%s: invalid input, received null", key)
		}
	}
	if v, ok := sysOpts["clearAt"]; ok && v != nil {
		if s, isString := v.(string); !isString || s != "next_user_message" {
			return nil, invalid("clearAt: invalid input, expected \"next_user_message\"")
		}
	}
	if v, ok := sysOpts["effort"]; ok && v != nil {
		s, isString := v.(string)
		switch {
		case !isString:
			return nil, invalid("effort: invalid input, expected one of low, medium, high, xhigh, max")
		case s != "low" && s != "medium" && s != "high" && s != "xhigh" && s != "max":
			return nil, invalid("effort: invalid option %q, expected one of low, medium, high, xhigh, max", s)
		}
	}
	raw, ok := sysOpts["toolChanges"]
	if !ok || raw == nil {
		return nil, nil
	}
	toolChanges := interfaceSlice(raw)
	if toolChanges == nil {
		// Typed slices (e.g. []map[string]string) normalise through JSON.
		if encoded, err := jsonstr.StdMarshalOmittingUnsupported(raw); err == nil {
			_ = json.Unmarshal(encoded, &toolChanges)
		}
		if toolChanges == nil {
			return nil, invalid("toolChanges: invalid input, expected an array")
		}
	}
	out := make([]anthropicToolChange, 0, len(toolChanges))
	for i, change := range toolChanges {
		m, isMap := change.(map[string]interface{})
		if !isMap {
			if encoded, err := jsonstr.StdMarshalOmittingUnsupported(change); err == nil {
				_ = json.Unmarshal(encoded, &m)
			}
			if m == nil {
				return nil, invalid("toolChanges[%d]: invalid input, expected an object", i)
			}
		}
		t, _ := m["type"].(string)
		if t != "tool_addition" && t != "tool_removal" {
			return nil, invalid("toolChanges[%d].type: invalid option, expected tool_addition or tool_removal", i)
		}
		if toolName, isString := m["toolName"].(string); isString {
			out = append(out, anthropicToolChange{typ: t, toolName: toolName})
			continue
		}
		if tv, hasTool := m["tool"]; hasTool && t == "tool_addition" {
			tool, ok := anthropicInlineTool(tv)
			if !ok {
				return nil, invalid("toolChanges[%d].tool: invalid input", i)
			}
			out = append(out, anthropicToolChange{typ: t, tool: &tool})
			continue
		}
		return nil, invalid("toolChanges[%d].toolName: invalid input, expected string", i)
	}
	return out, nil
}

// AnthropicInlineTools collects the tools that mid-conversation tool changes
// add by value, so they can take part in tool name mapping like the tools of
// the tools option (TS getInlineToolsFromPrompt). Computer tools are left
// out because they are ignored.
func AnthropicInlineTools(messages []types.Message) ([]types.Tool, error) {
	var out []types.Tool
	for _, msg := range messages {
		if msg.Role != types.RoleSystem || msg.ProviderOptions == nil {
			continue
		}
		changes, err := validateAnthropicSystemMessageOptions(anthropicSystemOptions(msg.ProviderOptions))
		if err != nil {
			return nil, err
		}
		for _, change := range changes {
			if change.tool != nil && !isAnthropicComputerTool(*change.tool) {
				out = append(out, *change.tool)
			}
		}
	}
	return out, nil
}

func (c *anthropicConverter) convertSystemBlock(block anthropicBlock, index int, system *[]map[string]interface{}, out *[]map[string]interface{}) error {
	converted := make([]anthropicSystemMessage, 0, len(block.messages))
	for _, msg := range block.messages {
		text := messageText(msg)
		sysOpts := anthropicSystemOptions(msg.ProviderOptions)
		toolChanges, err := validateAnthropicSystemMessageOptions(sysOpts)
		if err != nil {
			return err
		}
		clearAt := sysOpts["clearAt"]
		effort := sysOpts["effort"]

		content := make([]map[string]interface{}, 0, 1+len(toolChanges))
		emitsText := text != "" || (len(toolChanges) == 0 && clearAt == nil && effort == nil)
		if emitsText {
			textBlock := map[string]interface{}{"type": "text", "text": text}
			setIfNotNil(textBlock, "cache_control", c.validator.GetCacheControl(msg.ProviderOptions, "system message", true))
			content = append(content, textBlock)
		}
		toolChangeCount := 0
		hasInlineToolDefinition := false
		for _, change := range toolChanges {
			if change.tool != nil {
				if c.opts.ConvertInlineTool == nil {
					return &providererrors.UnsupportedFunctionalityError{
						Functionality: "tool additions by value in mid-conversation tool changes",
					}
				}
				if isAnthropicComputerTool(*change.tool) {
					c.warn(fmt.Sprintf("The tool '%s' cannot be added by value in a tool change. "+
						"Declare it in the tools option and add it by reference with toolName. "+
						"The tool change has been ignored.", change.tool.Name))
					continue
				}
				definition, toolWarnings, toolBetas, err := c.opts.ConvertInlineTool(*change.tool)
				if err != nil {
					return err
				}
				c.warnings = append(c.warnings, toolWarnings...)
				for _, beta := range toolBetas {
					c.addBeta(beta)
				}
				if definition == nil {
					continue
				}
				content = append(content, map[string]interface{}{
					"type": "tool_addition",
					"tool": map[string]interface{}{"type": "tool_definition", "definition": definition},
				})
				toolChangeCount++
				hasInlineToolDefinition = true
				continue
			}
			content = append(content, map[string]interface{}{
				"type": change.typ,
				"tool": map[string]interface{}{
					"type": "tool_reference",
					"name": c.toProviderToolName(change.toolName),
				},
			})
			toolChangeCount++
		}
		// Without a text block, the message's cache control marks its last
		// tool change, so the cached prefix ends where this message ends. A
		// definition with its own cache control already ends the prefix
		// there, and Anthropic rejects a marker in both places.
		if !emitsText && len(content) > 0 {
			lastToolChange := content[len(content)-1]
			if !anthropicDefinesOwnCacheControl(lastToolChange) {
				setIfNotNil(lastToolChange, "cache_control", c.validator.GetCacheControl(msg.ProviderOptions, "system message", true))
			}
		}
		// Every change was ignored and nothing else is left to send.
		if len(content) == 0 && clearAt == nil && effort == nil {
			continue
		}
		converted = append(converted, anthropicSystemMessage{
			content:                 content,
			clearAt:                 clearAt,
			effort:                  effort,
			toolChangeCount:         toolChangeCount,
			hasInlineToolDefinition: hasInlineToolDefinition,
		})
	}

	toolChangeCount := 0
	hasInlineSystemOptions := false
	for _, m := range converted {
		toolChangeCount += m.toolChangeCount
		if m.clearAt != nil || m.effort != nil {
			hasInlineSystemOptions = true
		}
	}

	if index == 0 || (!c.opts.KeepMidConversationSystemMessages && *system == nil && toolChangeCount == 0 && !hasInlineSystemOptions) {
		if toolChangeCount > 0 {
			c.warn("tool changes on the initial system message are not supported by Anthropic. " +
				"Configure the initial tool set via the tools option instead. " +
				"The tool changes have been ignored.")
		}
		// Initial instruction text goes in the top-level system field.
		// Effort-only messages (empty content, no clearAt) stay in the
		// messages array as inline configuration_update-style entries
		// instead of being silently dropped.
		for _, m := range converted {
			if len(m.content) == 0 && m.clearAt == nil && m.effort != nil {
				*out = append(*out, map[string]interface{}{
					"role":          "system",
					"content":       m.content,
					"output_config": map[string]interface{}{"effort": m.effort},
				})
				c.addBeta(AnthropicBetaMidConversationOutputCfg)
			} else if m.clearAt != nil || m.effort != nil {
				c.warn("clearAt and effort on this initial system message are not supported by Anthropic. " +
					"Use a separate effort-only system message with empty content to set effort. " +
					"These options have been ignored.")
			}
		}
		sys := make([]map[string]interface{}, 0, len(converted))
		for _, m := range converted {
			for _, part := range m.content {
				if part["type"] == "text" {
					sys = append(sys, part)
				}
			}
		}
		*system = sys
		return nil
	}

	c.addBeta(AnthropicBetaMidConversationSystem)
	for _, m := range converted {
		msg := map[string]interface{}{"role": "system", "content": m.content}
		if m.clearAt != nil {
			msg["clear_at"] = m.clearAt
		}
		if m.effort != nil {
			msg["output_config"] = map[string]interface{}{"effort": m.effort}
		}
		*out = append(*out, msg)
		// The inline tools beta also covers changes by reference.
		if m.hasInlineToolDefinition {
			c.addBeta(AnthropicBetaInlineTools)
		} else if m.toolChangeCount > 0 {
			c.addBeta(AnthropicBetaMidConversationToolChanges)
		}
		if m.clearAt != nil {
			c.addBeta(AnthropicBetaMidConversationClearAt)
		}
		if m.effort != nil {
			c.addBeta(AnthropicBetaMidConversationOutputCfg)
		}
	}
	return nil
}

// anthropicDefinesOwnCacheControl reports a tool_addition by value whose
// definition carries its own non-null cache_control (TS definesOwnCacheControl).
func anthropicDefinesOwnCacheControl(change map[string]interface{}) bool {
	if change["type"] != "tool_addition" {
		return false
	}
	tool, _ := change["tool"].(map[string]interface{})
	if tool == nil || tool["type"] != "tool_definition" {
		return false
	}
	definition, _ := tool["definition"].(map[string]interface{})
	return definition != nil && definition["cache_control"] != nil
}

func messageText(msg types.Message) string {
	var b strings.Builder
	for _, part := range msg.Content {
		switch p := part.(type) {
		case types.TextContent:
			b.WriteString(p.Text)
		case *types.TextContent:
			if p != nil {
				b.WriteString(p.Text)
			}
		}
	}
	return b.String()
}

// ── user / tool ──────────────────────────────────────────────────────────────

func (c *anthropicConverter) convertUserBlock(block anthropicBlock) ([]map[string]interface{}, error) {
	content := make([]map[string]interface{}, 0)
	for _, msg := range block.messages {
		if msg.Role == types.RoleTool {
			for j, part := range msg.Content {
				isLastPart := j == len(msg.Content)-1
				var toolResult types.ToolResultContent
				switch p := part.(type) {
				case types.ToolResultContent:
					toolResult = p
				case *types.ToolResultContent:
					if p == nil {
						continue
					}
					toolResult = *p
				default:
					// tool-approval-response parts (and anything else) are skipped.
					continue
				}
				converted, err := c.convertToolResult(msg, toolResult, isLastPart)
				if err != nil {
					return nil, err
				}
				content = append(content, converted)
			}
			continue
		}

		for j, part := range msg.Content {
			isLastPart := j == len(msg.Content)-1
			cacheControl := func(partOptions map[string]interface{}) interface{} {
				if cc := c.validator.GetCacheControl(partOptions, "user message part", true); cc != nil {
					return cc
				}
				if isLastPart {
					return c.validator.GetCacheControl(msg.ProviderOptions, "user message", true)
				}
				return nil
			}

			switch p := part.(type) {
			case types.TextContent:
				block := map[string]interface{}{"type": "text", "text": p.Text}
				setIfNotNil(block, "cache_control", cacheControl(p.ProviderOptions))
				content = append(content, block)
			case *types.TextContent:
				if p == nil {
					continue
				}
				block := map[string]interface{}{"type": "text", "text": p.Text}
				setIfNotNil(block, "cache_control", cacheControl(p.ProviderOptions))
				content = append(content, block)
			case types.ImageContent:
				block, err := c.convertUserFile(imageAsFile(p), cacheControl(p.ProviderOptions))
				if err != nil {
					return nil, err
				}
				content = append(content, block)
			case types.FileContent:
				block, err := c.convertUserFile(p, cacheControl(p.ProviderOptions))
				if err != nil {
					return nil, err
				}
				content = append(content, block)
			case *types.FileContent:
				if p == nil {
					continue
				}
				block, err := c.convertUserFile(*p, cacheControl(p.ProviderOptions))
				if err != nil {
					return nil, err
				}
				content = append(content, block)
			}
		}
	}
	return content, nil
}

func imageAsFile(p types.ImageContent) types.FileContent {
	mediaType := firstNonEmpty(p.MimeType, "image")
	file := types.FileContent{MediaType: mediaType, ProviderOptions: p.ProviderOptions}
	if p.URL != "" {
		file.URL = p.URL
	} else {
		file.Data = p.Image
	}
	return file
}

// anthropicFile is the resolved tagged form of a file part (TS part.data).
type anthropicFile struct {
	kind      types.FileDataType
	data      []byte
	url       string
	reference types.ProviderReference
	text      string
	mediaType string
	filename  string
	// b64 is a base64 string payload (FileData.DataString). TS forwards it
	// as is to base64 sources (convertToBase64 returns a string unchanged)
	// and decodes it with convertBase64ToUint8Array only where it needs the
	// bytes (text documents, media type detection); decodeErr is that
	// decode's failure, reported only there.
	b64       string
	decodeErr error
}

// base64Data is TS convertToBase64(part.data.data): a string payload as is,
// bytes encoded.
func (f anthropicFile) base64Data() string {
	if f.b64 != "" {
		return f.b64
	}
	return base64.StdEncoding.EncodeToString(f.data)
}

func resolveAnthropicFile(fileData types.FileData, data []byte, url, reference, text, mediaType, filename string) (anthropicFile, error) {
	f := anthropicFile{
		mediaType: firstNonEmpty(mediaType, fileData.MediaType),
		filename:  filename,
	}
	switch {
	case fileData.Type != "":
		f.kind = fileData.Type
		f.data = fileData.Data
		if len(f.data) == 0 && fileData.DataString != "" {
			f.b64 = fileData.DataString
			f.data, f.decodeErr = fileutil.ConvertBase64ToBytes(fileData.DataString)
		}
		f.url = fileData.URL
		f.reference = fileData.Reference
		f.text = fileData.Text
	case len(data) > 0:
		f.kind = types.FileDataTypeData
		f.data = data
	case url != "":
		f.kind = types.FileDataTypeURL
		f.url = url
	case reference != "":
		f.kind = types.FileDataTypeReference
		f.reference = types.ProviderReference{"anthropic": reference}
	case text != "":
		f.kind = types.FileDataTypeText
		f.text = text
	default:
		f.kind = types.FileDataTypeData
	}
	if f.kind == types.FileDataTypeURL && strings.HasPrefix(f.url, "data:") {
		parsed, err := ParseDataURL(f.url)
		if err != nil {
			return f, err
		}
		f.kind = types.FileDataTypeData
		f.data = parsed.Data
		f.url = ""
		// TS `dataUrlMediaType ?? part.mediaType`: the media type written in
		// the data URL (an empty one included) wins over the declared one.
		f.mediaType = parsed.MediaType
	}
	return f, nil
}

// AnthropicFilePart is a resolved view of a file part for custom media
// converters (see AnthropicMediaPartConverter): the tagged data kind and its
// payload, whichever of the FileContent forms the caller used.
type AnthropicFilePart struct {
	// Kind is the data kind: data, url, reference or text.
	Kind types.FileDataType
	// Data holds the bytes for Kind == FileDataTypeData.
	Data []byte
	// URL holds the URL for Kind == FileDataTypeURL.
	URL string
	// Reference holds the provider references for Kind == FileDataTypeReference.
	Reference types.ProviderReference
	// MediaType is the declared media type; it may be a bare top-level type
	// such as "image". Use FullMediaType to resolve it.
	MediaType string

	file anthropicFile
}

// ResolveAnthropicFilePart normalizes a file part (legacy Data/URL/Reference
// fields, tagged FileData, data: URLs) into an AnthropicFilePart.
func ResolveAnthropicFilePart(p types.FileContent) (AnthropicFilePart, error) {
	f, err := resolveAnthropicFile(p.FileData, p.Data, p.URL, p.Reference, p.Text, firstNonEmpty(p.MediaType, p.MimeType), p.Filename)
	if err == nil {
		// Data holds bytes, so a string payload that does not decode is an
		// error here (the built-in conversion forwards it as TS does).
		err = f.decodeErr
	}
	if err != nil {
		return AnthropicFilePart{}, err
	}
	return AnthropicFilePart{Kind: f.kind, Data: f.data, URL: f.url, Reference: f.reference, MediaType: f.mediaType, file: f}, nil
}

// TopLevelMediaType returns the part before "/" of the media type ("image"
// for "image/png").
func (f AnthropicFilePart) TopLevelMediaType() string { return topLevelMediaType(f.MediaType) }

// FullMediaType resolves a full media type, detecting it from inline bytes
// when only the top-level type was given (TS resolveFullMediaType).
func (f AnthropicFilePart) FullMediaType() (string, error) { return f.file.resolveFullMediaType() }

func topLevelMediaType(mediaType string) string {
	if i := strings.Index(mediaType, "/"); i >= 0 {
		return mediaType[:i]
	}
	return mediaType
}

// isFullAnthropicMediaType mirrors isFullMediaType from provider-utils.
func isFullAnthropicMediaType(mediaType string) bool {
	i := strings.Index(mediaType, "/")
	if i == -1 {
		return false
	}
	subtype := mediaType[i+1:]
	return subtype != "" && subtype != "*"
}

// resolveFullMediaType mirrors resolveFullMediaType from provider-utils.
func (f anthropicFile) resolveFullMediaType() (string, error) {
	if isFullAnthropicMediaType(f.mediaType) {
		return f.mediaType, nil
	}
	if f.kind == types.FileDataTypeData {
		var detected string
		if f.b64 != "" {
			// TS detectMediaType decodes only the sniffed prefix of a string
			// (decodePrefix; atob throws on a bad prefix), so a bad tail is
			// still detected.
			var err error
			if detected, _, err = fileutil.DetectMediaTypeSignatureBase64(f.b64, topLevelMediaType(f.mediaType)); err != nil {
				return "", err
			}
		} else {
			detected = detectAnthropicMediaType(f.data, topLevelMediaType(f.mediaType))
		}
		if detected != "" {
			return detected, nil
		}
		return "", &providererrors.UnsupportedFunctionalityError{
			Functionality: fmt.Sprintf("file of media type \"%s\" must specify subtype since it could not be auto-detected", f.mediaType),
		}
	}
	return "", &providererrors.UnsupportedFunctionalityError{
		Functionality: fmt.Sprintf("file of media type \"%s\" must specify subtype since it is not passed as inline bytes", f.mediaType),
	}
}

func detectAnthropicMediaType(data []byte, topLevel string) string {
	// An empty top-level type (Go callers often omit MediaType) scans every
	// signature table, like the other converters (resolveFullMediaTypeStrict).
	detected, _ := fileutil.DetectMediaTypeSignature(data, topLevel)
	return detected
}

// validateAnthropicFilePartOptions mirrors TS parseProviderOptions with
// anthropicFilePartProviderOptions: containerUpload (boolean), citations
// ({enabled: boolean}), title and context (strings).
func validateAnthropicFilePartOptions(opts map[string]interface{}) error {
	invalid := func(format string, args ...interface{}) error {
		return providererrors.NewArgumentError("providerOptions", "invalid anthropic provider options", cycleguard.Errorf(format, args...))
	}
	// Every key is `.optional()`, never `.nullish()`: an explicit null fails.
	for _, key := range []string{"containerUpload", "citations", "title", "context"} {
		if v, ok := opts[key]; ok && v == nil {
			return invalid("%s: invalid input, received null", key)
		}
	}
	for _, key := range []string{"containerUpload"} {
		if v, ok := opts[key]; ok && v != nil {
			if _, isBool := v.(bool); !isBool {
				return invalid("%s: invalid input, expected boolean", key)
			}
		}
	}
	for _, key := range []string{"title", "context"} {
		if v, ok := opts[key]; ok && v != nil {
			if _, isString := v.(string); !isString {
				return invalid("%s: invalid input, expected string", key)
			}
		}
	}
	if v, ok := opts["citations"]; ok && v != nil {
		citations, isMap := v.(map[string]interface{})
		if !isMap {
			return invalid("citations: invalid input, expected object")
		}
		if _, isBool := citations["enabled"].(bool); !isBool {
			return invalid("citations.enabled: invalid input, expected boolean")
		}
	}
	return nil
}

func (c *anthropicConverter) documentMetadata(providerOptions map[string]interface{}, filename string, block map[string]interface{}) error {
	opts := anthropicOptions(providerOptions)
	if err := validateAnthropicFilePartOptions(opts); err != nil {
		return err
	}
	// TS: metadata.title ?? part.filename -- an explicit empty title stays
	// empty (and is sent), only an absent title falls back to the filename.
	if title, ok := opts["title"].(string); ok {
		block["title"] = title
	} else if filename != "" {
		block["title"] = filename
	}
	if context, _ := opts["context"].(string); context != "" {
		block["context"] = context
	}
	if citations, ok := opts["citations"].(map[string]interface{}); ok {
		if enabled, _ := citations["enabled"].(bool); enabled {
			block["citations"] = map[string]interface{}{"enabled": true}
		}
	}
	return nil
}

func (c *anthropicConverter) convertUserFile(p types.FileContent, cacheControl interface{}) (map[string]interface{}, error) {
	if c.opts.ConvertMediaPart != nil {
		converted, err := c.opts.ConvertMediaPart(p)
		if err != nil {
			return nil, err
		}
		if converted != nil {
			block := make(map[string]interface{}, len(converted)+1)
			for k, v := range converted {
				block[k] = v
			}
			setIfNotNil(block, "cache_control", cacheControl)
			return block, nil
		}
	}
	f, err := resolveAnthropicFile(p.FileData, p.Data, p.URL, p.Reference, p.Text, firstNonEmpty(p.MediaType, p.MimeType), p.Filename)
	if err != nil {
		return nil, err
	}
	var block map[string]interface{}

	switch f.kind {
	case types.FileDataTypeReference:
		fileID, err := providerutils.ResolveProviderReference(f.reference, "anthropic")
		if err != nil {
			return nil, err
		}
		c.addBeta(AnthropicBetaFilesAPI)
		if err := validateAnthropicFilePartOptions(anthropicOptions(p.ProviderOptions)); err != nil {
			return nil, err
		}
		if containerUpload, _ := anthropicOptions(p.ProviderOptions)["containerUpload"].(bool); containerUpload {
			return map[string]interface{}{"type": "container_upload", "file_id": fileID}, nil
		}
		blockType := "document"
		if topLevelMediaType(f.mediaType) == "image" {
			blockType = "image"
		}
		block = map[string]interface{}{
			"type":   blockType,
			"source": map[string]interface{}{"type": "file", "file_id": fileID},
		}

	case types.FileDataTypeText:
		block = map[string]interface{}{
			"type": "document",
			"source": map[string]interface{}{
				"type":       "text",
				"media_type": "text/plain",
				"data":       f.text,
			},
		}
		if err := c.documentMetadata(p.ProviderOptions, f.filename, block); err != nil {
			return nil, err
		}

	default: // url, data
		topLevel := topLevelMediaType(f.mediaType)
		isURL := f.kind == types.FileDataTypeURL
		isPDF := false
		if topLevel == "application" {
			var err error
			if isPDF, err = c.isPDF(f); err != nil {
				return nil, err
			}
		}
		switch {
		case topLevel == "image":
			var source map[string]interface{}
			if isURL {
				source = map[string]interface{}{"type": "url", "url": f.url}
			} else {
				mediaType, err := f.resolveFullMediaType()
				if err != nil {
					return nil, err
				}
				source = map[string]interface{}{
					"type":       "base64",
					"media_type": mediaType,
					"data":       f.base64Data(),
				}
			}
			block = map[string]interface{}{"type": "image", "source": source}

		case topLevel == "application" && isPDF:
			c.addBeta(AnthropicBetaPDFs)
			var source map[string]interface{}
			if isURL {
				source = map[string]interface{}{"type": "url", "url": f.url}
			} else {
				source = map[string]interface{}{
					"type":       "base64",
					"media_type": "application/pdf",
					"data":       f.base64Data(),
				}
			}
			block = map[string]interface{}{"type": "document", "source": source}
			if err := c.documentMetadata(p.ProviderOptions, f.filename, block); err != nil {
				return nil, err
			}

		case f.mediaType == "text/plain":
			var source map[string]interface{}
			if isURL {
				source = map[string]interface{}{"type": "url", "url": f.url}
			} else {
				// TS convertBytesDataToString: a string payload is decoded
				// with convertBase64ToUint8Array (atob throws when it is
				// not base64), after the part options are parsed.
				if f.decodeErr != nil {
					if err := validateAnthropicFilePartOptions(anthropicOptions(p.ProviderOptions)); err != nil {
						return nil, err
					}
					return nil, f.decodeErr
				}
				source = map[string]interface{}{
					"type":       "text",
					"media_type": "text/plain",
					"data":       DecodeUTF8Text(f.data), // TS TextDecoder
				}
			}
			block = map[string]interface{}{"type": "document", "source": source}
			if err := c.documentMetadata(p.ProviderOptions, f.filename, block); err != nil {
				return nil, err
			}

		default:
			return nil, &providererrors.UnsupportedFunctionalityError{
				Functionality: fmt.Sprintf("media type: %s", f.mediaType),
			}
		}
	}

	setIfNotNil(block, "cache_control", cacheControl)
	return block, nil
}

// isPDF mirrors the TS check: URL parts compare the declared media type, data
// parts compare the resolved (detected) media type. TS resolveFullMediaType
// throws for a data part whose subtype cannot be detected, so that error is
// returned rather than falling through to "media type: ...".
func (c *anthropicConverter) isPDF(f anthropicFile) (bool, error) {
	if f.kind == types.FileDataTypeURL {
		return f.mediaType == "application/pdf", nil
	}
	mediaType, err := f.resolveFullMediaType()
	if err != nil {
		return false, err
	}
	return mediaType == "application/pdf", nil
}

// anthropicToolOutput is the TS LanguageModelV4ToolResultOutput resolved from
// the Go ToolResultContent (Output, or the legacy Result / Error fields).
type anthropicToolOutput struct {
	kind            string // text, json, error-text, error-json, content, execution-denied
	value           interface{}
	content         []types.ToolResultContentBlock
	reason          string
	hasReason       bool // TS output.reason != null (an empty reason included)
	providerOptions map[string]interface{}
}

func resolveToolOutput(p types.ToolResultContent) anthropicToolOutput {
	if p.Output == nil {
		if p.Error != "" {
			return anthropicToolOutput{kind: "error-text", value: p.Error}
		}
		switch v := p.Result.(type) {
		case string:
			return anthropicToolOutput{kind: "text", value: v}
		case types.ToolResultOutput:
			return resolveToolOutput(types.ToolResultContent{Output: &v})
		case *types.ToolResultOutput:
			if v != nil {
				return resolveToolOutput(types.ToolResultContent{Output: v})
			}
		}
		return anthropicToolOutput{kind: "json", value: p.Result}
	}
	o := p.Output
	out := anthropicToolOutput{value: o.Value, content: o.Content, reason: o.Reason, hasReason: o.HasReason(), providerOptions: o.ProviderOptions}
	switch o.Type {
	case types.ToolResultOutputError:
		if _, ok := o.Value.(string); ok {
			out.kind = "error-text"
		} else {
			out.kind = "error-json"
		}
	case "":
		out.kind = "json"
	default:
		out.kind = string(o.Type)
	}
	return out
}

func (o anthropicToolOutput) isError() bool {
	return o.kind == "error-text" || o.kind == "error-json"
}

func (c *anthropicConverter) convertToolResult(msg types.Message, part types.ToolResultContent, isLastPart bool) (map[string]interface{}, error) {
	output := resolveToolOutput(part)

	outputProviderOptions := output.providerOptions
	if outputProviderOptions == nil && output.kind == "content" {
		for _, block := range output.content {
			if opts := toolResultBlockProviderOptions(block); opts != nil {
				outputProviderOptions = opts
				break
			}
		}
	}

	cacheControl := c.validator.GetCacheControl(part.ProviderOptions, "tool result part", true)
	if cacheControl == nil {
		cacheControl = c.validator.GetCacheControl(outputProviderOptions, "tool result output", true)
	}
	if cacheControl == nil && isLastPart {
		cacheControl = c.validator.GetCacheControl(msg.ProviderOptions, "tool result message", true)
	}

	var contentValue interface{}
	switch output.kind {
	case "content":
		blocks := make([]map[string]interface{}, 0, len(output.content))
		for _, block := range output.content {
			converted, err := c.convertToolResultContentBlock(block)
			if err != nil {
				return nil, err
			}
			if converted != nil {
				blocks = append(blocks, converted)
			}
		}
		contentValue = blocks
	case "text", "error-text":
		contentValue = stringValue(output.value)
	case "execution-denied":
		if output.hasReason {
			contentValue = output.reason
		} else {
			contentValue = "Tool call execution denied."
		}
	default: // json, error-json
		contentValue = jsonStringify(output.value)
	}

	result := map[string]interface{}{
		"type":        "tool_result",
		"tool_use_id": part.ToolCallID,
	}
	if toolsetName, ok := c.toolsetName(part.ToolName, part.ProviderOptions); ok {
		result["toolset_name"] = toolsetName
	}
	result["content"] = contentValue
	if output.isError() {
		result["is_error"] = true
	}
	setIfNotNil(result, "cache_control", cacheControl)
	return result, nil
}

func toolResultBlockProviderOptions(block types.ToolResultContentBlock) map[string]interface{} {
	switch b := block.(type) {
	case types.TextContentBlock:
		return b.ProviderOptions
	case types.ImageContentBlock:
		return b.ProviderOptions
	case types.FileContentBlock:
		return b.ProviderOptions
	case types.CustomContentBlock:
		return b.ProviderOptions
	case *types.TextContentBlock:
		if b != nil {
			return b.ProviderOptions
		}
	case *types.ImageContentBlock:
		if b != nil {
			return b.ProviderOptions
		}
	case *types.FileContentBlock:
		if b != nil {
			return b.ProviderOptions
		}
	case *types.CustomContentBlock:
		if b != nil {
			return b.ProviderOptions
		}
	}
	return nil
}

func (c *anthropicConverter) convertToolResultContentBlock(block types.ToolResultContentBlock) (map[string]interface{}, error) {
	switch b := block.(type) {
	case *types.TextContentBlock:
		if b == nil {
			return nil, nil
		}
		return c.convertToolResultContentBlock(*b)
	case *types.ImageContentBlock:
		if b == nil {
			return nil, nil
		}
		return c.convertToolResultContentBlock(*b)
	case *types.FileContentBlock:
		if b == nil {
			return nil, nil
		}
		return c.convertToolResultContentBlock(*b)
	case *types.CustomContentBlock:
		if b == nil {
			return nil, nil
		}
		return c.convertToolResultContentBlock(*b)

	case types.TextContentBlock:
		return map[string]interface{}{"type": "text", "text": b.Text}, nil

	case types.ImageContentBlock:
		f, err := resolveAnthropicFile(types.FileData{}, b.Data, "", "", "", firstNonEmpty(b.MediaType, "image"), "")
		if err != nil {
			return nil, err
		}
		return c.convertToolResultFile(f)

	case types.FileContentBlock:
		f, err := resolveAnthropicFile(b.FileData, b.Data, b.URL, b.Reference, b.Text, b.MediaType, b.Filename)
		if err != nil {
			return nil, err
		}
		return c.convertToolResultFile(f)

	case types.CustomContentBlock:
		opts := anthropicOptions(b.ProviderOptions)
		if opts["type"] == "tool-reference" {
			// TS tool_name: anthropicOptions.toolName! -- an absent (or null)
			// toolName is undefined, which JSON.stringify leaves out.
			ref := map[string]interface{}{"type": "tool_reference"}
			if name, ok := opts["toolName"]; ok && name != nil {
				ref["tool_name"] = name
			}
			return ref, nil
		}
		c.warn("unsupported custom tool content part")
		return nil, nil

	default:
		c.warn(fmt.Sprintf("unsupported tool content part type: %s", block.ToolResultContentType()))
		return nil, nil
	}
}

func (c *anthropicConverter) convertToolResultFile(f anthropicFile) (map[string]interface{}, error) {
	topLevel := topLevelMediaType(f.mediaType)
	switch f.kind {
	case types.FileDataTypeReference:
		fileID, err := providerutils.ResolveProviderReference(f.reference, "anthropic")
		if err != nil {
			return nil, err
		}
		c.addBeta(AnthropicBetaFilesAPI)
		blockType := "document"
		if topLevel == "image" {
			blockType = "image"
		}
		return map[string]interface{}{"type": blockType, "source": map[string]interface{}{"type": "file", "file_id": fileID}}, nil
	case types.FileDataTypeURL:
		if topLevel == "image" {
			return map[string]interface{}{"type": "image", "source": map[string]interface{}{"type": "url", "url": f.url}}, nil
		}
		return map[string]interface{}{"type": "document", "source": map[string]interface{}{"type": "url", "url": f.url}}, nil
	case types.FileDataTypeData:
		if topLevel == "image" {
			mediaType, err := f.resolveFullMediaType()
			if err != nil {
				return nil, err
			}
			return map[string]interface{}{"type": "image", "source": map[string]interface{}{
				"type":       "base64",
				"media_type": mediaType,
				"data":       f.base64Data(),
			}}, nil
		}
		mediaType, err := f.resolveFullMediaType()
		if err != nil {
			return nil, err
		}
		if mediaType == "application/pdf" {
			c.addBeta(AnthropicBetaPDFs)
			return map[string]interface{}{"type": "document", "source": map[string]interface{}{
				"type":       "base64",
				"media_type": "application/pdf",
				"data":       f.base64Data(),
			}}, nil
		}
		c.warn(fmt.Sprintf("unsupported tool content part type: file with media type: %s", f.mediaType))
		return nil, nil
	default:
		c.warn(fmt.Sprintf("unsupported tool content part type: file with data type: %s", f.kind))
		return nil, nil
	}
}

// ── assistant ────────────────────────────────────────────────────────────────

// anthropicToolCall is the unified view of a tool-call part, from either a
// ToolCallContent part or the legacy Message.ToolCalls field.
type anthropicToolCall struct {
	id       string
	toolName string
	input    interface{}
	// inputRaw is the wire text of the input when the part carries it
	// (ToolCallContent.Input / ToolCall.RawArguments). Go maps have no key
	// order, so the converter takes the order of the keys from it.
	inputRaw string
	// inputNull is true when the input is the JSON literal null (as opposed
	// to absent); TS wraps it as {rawInvalidInput: null}.
	inputNull        bool
	providerExecuted bool
	providerOptions  map[string]interface{}
}

func toolCallFromContent(p types.ToolCallContent) anthropicToolCall {
	var input interface{}
	if p.Arguments != nil {
		input = p.Arguments
	} else if p.Input != "" {
		if err := json.Unmarshal([]byte(p.Input), &input); err != nil {
			input = p.Input
		}
	}
	opts := p.ProviderOptions
	if opts == nil {
		opts = rawMetadataMap(p.ProviderMetadata)
	}
	return anthropicToolCall{
		id:               p.ToolCallID,
		toolName:         p.ToolName,
		input:            input,
		inputRaw:         p.Input,
		inputNull:        p.Arguments == nil && jsonWhitespaceTrim(p.Input) == "null",
		providerExecuted: p.ProviderExecuted,
		providerOptions:  opts,
	}
}

func toolCallFromLegacy(p types.ToolCall) anthropicToolCall {
	var input interface{}
	if p.Arguments != nil {
		input = p.Arguments
	} else if p.RawArguments != "" {
		if err := json.Unmarshal([]byte(p.RawArguments), &input); err != nil {
			input = p.RawArguments
		}
	}
	return anthropicToolCall{
		id:               p.ID,
		toolName:         p.ToolName,
		input:            input,
		inputRaw:         p.RawArguments,
		inputNull:        p.Arguments == nil && jsonWhitespaceTrim(p.RawArguments) == "null",
		providerExecuted: p.ProviderExecuted,
		providerOptions:  p.ProviderMetadata,
	}
}

// assistantParts returns the message content with legacy Message.ToolCalls
// that are not already present as ToolCallContent parts appended at the end.
func assistantParts(msg types.Message) []types.ContentPart {
	if len(msg.ToolCalls) == 0 {
		return msg.Content
	}
	seen := map[string]bool{}
	for _, part := range msg.Content {
		switch p := part.(type) {
		case types.ToolCallContent:
			seen[p.ToolCallID] = true
		case *types.ToolCallContent:
			if p != nil {
				seen[p.ToolCallID] = true
			}
		}
	}
	parts := make([]types.ContentPart, 0, len(msg.Content)+len(msg.ToolCalls))
	parts = append(parts, msg.Content...)
	for _, tc := range msg.ToolCalls {
		if seen[tc.ID] {
			continue
		}
		parts = append(parts, legacyToolCallPart{tc})
	}
	return parts
}

// withoutEmptyText is TS `content.filter(part => part.type !== 'text' ||
// part.text.length > 0)` (convert-to-anthropic-prompt.ts, fd7e8a75d7).
func withoutEmptyText(parts []types.ContentPart) []types.ContentPart {
	out := parts[:0:0]
	for _, part := range parts {
		switch p := part.(type) {
		case types.TextContent:
			if p.Text == "" {
				continue
			}
		case *types.TextContent:
			if p == nil || p.Text == "" {
				continue
			}
		}
		out = append(out, part)
	}
	return out
}

// assistantPartProviderOptions is TS part.providerOptions of an assistant
// content part (a tool call reads its metadata when it has no options, as
// convertToolCall does).
func assistantPartProviderOptions(part types.ContentPart) map[string]interface{} {
	switch p := part.(type) {
	case types.TextContent:
		return p.ProviderOptions
	case *types.TextContent:
		if p != nil {
			return p.ProviderOptions
		}
	case types.ReasoningContent:
		return p.ProviderOptions
	case *types.ReasoningContent:
		if p != nil {
			return p.ProviderOptions
		}
	case types.ToolCallContent:
		return toolCallFromContent(p).providerOptions
	case *types.ToolCallContent:
		if p != nil {
			return toolCallFromContent(*p).providerOptions
		}
	case legacyToolCallPart:
		return p.call.ProviderMetadata
	case types.ToolResultContent:
		return p.ProviderOptions
	case *types.ToolResultContent:
		if p != nil {
			return p.ProviderOptions
		}
	case types.CustomContent:
		return p.ProviderOptions
	case *types.CustomContent:
		if p != nil {
			return p.ProviderOptions
		}
	case types.FileContent:
		return p.ProviderOptions
	case *types.FileContent:
		if p != nil {
			return p.ProviderOptions
		}
	case types.ImageContent:
		return p.ProviderOptions
	case *types.ImageContent:
		if p != nil {
			return p.ProviderOptions
		}
	case types.GeneratedFileContent:
		return p.ProviderOptions
	case *types.GeneratedFileContent:
		if p != nil {
			return p.ProviderOptions
		}
	case types.ReasoningFileContent:
		return p.ProviderOptions
	case *types.ReasoningFileContent:
		if p != nil {
			return p.ProviderOptions
		}
	}
	return nil
}

// legacyToolCallPart adapts a Message.ToolCalls entry to a content part.
type legacyToolCallPart struct{ call types.ToolCall }

func (legacyToolCallPart) ContentType() string { return "tool-call" }

func (c *anthropicConverter) convertAssistantBlock(block anthropicBlock, isLastBlock, sendReasoning bool) ([]map[string]interface{}, error) {
	content := make([]map[string]interface{}, 0)
	mcpToolUseIDs := map[string]bool{}

	for j, msg := range block.messages {
		isLastMessage := j == len(block.messages)-1
		// TS fd7e8a75d7: empty text parts (for example a foreign standalone
		// thought signature) are removed before the last part is determined,
		// so message cache control and assistant prefill trimming apply to the
		// content actually sent.
		parts := withoutEmptyText(assistantParts(msg))

		for k, part := range parts {
			isLastContentPart := k == len(parts)-1
			// TS evaluates the cache control of every part before the switch,
			// so a reasoning, custom or file part (which never carries
			// cache_control) still uses a breakpoint, and a message's cache
			// control is read at its last part whatever that part is.
			partCacheControl := c.validator.GetCacheControl(assistantPartProviderOptions(part), "assistant message part", true)
			if partCacheControl == nil && isLastContentPart {
				partCacheControl = c.validator.GetCacheControl(msg.ProviderOptions, "assistant message", true)
			}
			cacheControl := func(map[string]interface{}) interface{} { return partCacheControl }

			switch p := part.(type) {
			case *types.TextContent:
				if p != nil {
					c.convertAssistantText(&content, *p, cacheControl, isLastBlock && isLastMessage && isLastContentPart)
				}
			case types.TextContent:
				c.convertAssistantText(&content, p, cacheControl, isLastBlock && isLastMessage && isLastContentPart)

			case *types.ReasoningContent:
				if p != nil {
					if err := c.convertReasoning(&content, *p, sendReasoning); err != nil {
						return nil, err
					}
				}
			case types.ReasoningContent:
				if err := c.convertReasoning(&content, p, sendReasoning); err != nil {
					return nil, err
				}

			case types.ToolCallContent:
				tc := toolCallFromContent(p)
				c.convertToolCall(&content, tc, cacheControl(tc.providerOptions), mcpToolUseIDs)
			case *types.ToolCallContent:
				if p != nil {
					tc := toolCallFromContent(*p)
					c.convertToolCall(&content, tc, cacheControl(tc.providerOptions), mcpToolUseIDs)
				}
			case legacyToolCallPart:
				tc := toolCallFromLegacy(p.call)
				c.convertToolCall(&content, tc, cacheControl(tc.providerOptions), mcpToolUseIDs)

			case types.ToolResultContent:
				if err := c.convertProviderToolResult(&content, p, cacheControl(p.ProviderOptions), mcpToolUseIDs); err != nil {
					return nil, err
				}
			case *types.ToolResultContent:
				if p != nil {
					if err := c.convertProviderToolResult(&content, *p, cacheControl(p.ProviderOptions), mcpToolUseIDs); err != nil {
						return nil, err
					}
				}

			case types.CustomContent:
				// TS replays only anthropic.fallback custom parts. The
				// informational kinds the SDK itself emits (message_start
				// accounting, container_upload) are never sent back.
				if p.Kind == "anthropic.message_start" || p.Kind == "anthropic.container_upload" {
					break
				}
				// The metadata is read from ProviderOptions (caller-constructed)
				// or, for a part round-tripped from a previous response,
				// ProviderMetadata.
				opts := p.ProviderOptions
				if opts == nil {
					opts = rawMetadataMap(p.ProviderMetadata)
				}
				anthropicOpts := anthropicNamespace(opts, "anthropic")
				ok := anthropicOpts != nil
				if p.Kind != "anthropic.fallback" {
					if !ok {
						break
					}
					// Go extension (kept from v0.5.2): forward other
					// anthropic-keyed custom blocks verbatim.
					forwarded := make(map[string]interface{}, len(anthropicOpts))
					for key, value := range anthropicOpts {
						forwarded[key] = value
					}
					content = append(content, forwarded)
					break
				}
				// TS anthropicFallbackContentSchema: type "fallback" plus
				// from.model and to.model strings; anything else is dropped
				// with a warning rather than sent malformed.
				from, _ := anthropicOpts["from"].(map[string]interface{})
				to, _ := anthropicOpts["to"].(map[string]interface{})
				fromModel, fromOK := from["model"].(string)
				toModel, toOK := to["model"].(string)
				if anthropicOpts["type"] != "fallback" || !fromOK || !toOK {
					c.warn("anthropic fallback metadata must include from.model and to.model")
					break
				}
				// Replayed fallback blocks need the beta even when no
				// fallback chain is configured (TS #22007).
				c.addBeta(AnthropicBetaServerSideFallback)
				content = append(content, map[string]interface{}{
					"type": "fallback",
					"from": map[string]interface{}{"model": fromModel},
					"to":   map[string]interface{}{"model": toModel},
				})
			}
			// file and reasoning-file parts are not sent back to Anthropic.
		}
	}
	return content, nil
}

func (c *anthropicConverter) convertAssistantText(content *[]map[string]interface{}, p types.TextContent, cacheControl func(map[string]interface{}) interface{}, trim bool) {
	textMetadata := anthropicOptions(p.ProviderOptions)
	if textMetadata == nil {
		textMetadata = anthropicOptions(rawMetadataMap(p.ProviderMetadata))
	}

	if textMetadata["type"] == "compaction" {
		if p.Text == "" {
			return
		}
		signature, hasSignature := textMetadata["signature"].(string)
		if hasSignature {
			c.addBeta(AnthropicBetaCompact)
		}
		block := map[string]interface{}{"type": "compaction", "content": p.Text}
		if hasSignature {
			block["signature"] = signature
		}
		setIfNotNil(block, "cache_control", cacheControl(p.ProviderOptions))
		*content = append(*content, block)
		return
	}

	text := p.Text
	if trim {
		// Anthropic rejects trailing whitespace in pre-filled assistant responses.
		text = providerutils.JSTrim(text)
	}
	block := map[string]interface{}{"type": "text", "text": text}
	if citations, ok := textMetadata["citations"]; ok && citations != nil {
		block["citations"] = citations
	}
	setIfNotNil(block, "cache_control", cacheControl(p.ProviderOptions))
	*content = append(*content, block)
}

func (c *anthropicConverter) convertReasoning(content *[]map[string]interface{}, p types.ReasoningContent, sendReasoning bool) error {
	if !sendReasoning {
		c.warn("sending reasoning content is disabled for this model")
		return nil
	}
	opts, err := anthropicReasoningOptions(p.ProviderOptions)
	if err != nil {
		return err
	}
	if opts == nil {
		opts = anthropicOptions(rawMetadataMap(p.ProviderMetadata))
	}
	// TS anthropicReasoningMetadataSchema: a present signature (even "") is a
	// thinking block, then a present redactedData a redacted one.
	signature, hasSignature := p.Signature, p.Signature != ""
	if !hasSignature {
		signature, hasSignature = opts["signature"].(string)
	}
	redactedData, hasRedactedData := p.RedactedData, p.RedactedData != ""
	if !hasRedactedData {
		redactedData, hasRedactedData = opts["redactedData"].(string)
	}

	switch {
	case hasSignature:
		// Thinking blocks cannot carry cache_control; validate for the warning.
		c.validator.GetCacheControl(p.ProviderOptions, "thinking block", false)
		*content = append(*content, map[string]interface{}{
			"type":      "thinking",
			"thinking":  p.Text,
			"signature": signature,
		})
	case hasRedactedData:
		c.validator.GetCacheControl(p.ProviderOptions, "redacted thinking block", false)
		*content = append(*content, map[string]interface{}{
			"type": "redacted_thinking",
			"data": redactedData,
		})
	default:
		c.warn("unsupported reasoning metadata")
	}
	return nil
}

// anthropicReasoningOptions mirrors TS parseProviderOptions with
// anthropicReasoningMetadataSchema ({signature?: string, redactedData?:
// string}): a non-null providerOptions.anthropic that is not an object, or a
// present signature/redactedData that is not a string (null included), is an
// InvalidArgumentError. A typed Go map is read through its JSON form.
func anthropicReasoningOptions(options map[string]interface{}) (map[string]interface{}, error) {
	// ParseProviderOptions reads typed values through their JSON form and
	// treats a typed nil (pointer, map, slice) as absent, like TS undefined.
	return providerutils.ParseProviderOptions("anthropic", options, providerutils.OptionSchema{
		"signature":    providerutils.OptString,
		"redactedData": providerutils.OptString,
	})
}

func (c *anthropicConverter) convertToolCall(content *[]map[string]interface{}, part anthropicToolCall, cacheControl interface{}, mcpToolUseIDs map[string]bool) {
	caller := anthropicCaller(part.providerOptions)
	opts := anthropicOptions(part.providerOptions)

	if part.providerExecuted {
		providerToolName := c.toProviderToolName(part.toolName)
		inputMap, _ := part.input.(map[string]interface{})
		inputType, _ := inputMap["type"].(string)

		// TS sends part.input as is: a JSON null input stays null.
		providerInput := func(input interface{}) interface{} {
			if input == nil && part.inputNull {
				return nil
			}
			return inputOrEmpty(input)
		}
		serverToolUse := func(name string, input interface{}) {
			block := map[string]interface{}{
				"type":  "server_tool_use",
				"id":    part.id,
				"name":  name,
				"input": providerInput(input),
			}
			if caller != nil {
				block["caller"] = caller
			}
			setIfNotNil(block, "cache_control", cacheControl)
			*content = append(*content, block)
		}

		switch {
		case opts["type"] == "mcp-tool-use":
			mcpToolUseIDs[part.id] = true
			serverName, ok := opts["serverName"].(string)
			if !ok {
				c.warn("mcp tool use server name is required and must be a string")
				return
			}
			block := map[string]interface{}{
				"type":        "mcp_tool_use",
				"id":          part.id,
				"name":        part.toolName,
				"input":       orderedInput(providerInput(part.input), part.inputRaw),
				"server_name": serverName,
			}
			setIfNotNil(block, "cache_control", cacheControl)
			*content = append(*content, block)

		case providerToolName == "code_execution" &&
			(inputType == "bash_code_execution" || inputType == "text_editor_code_execution"):
			// code execution sub-tools: map back to the sub-tool name.
			serverToolUse(inputType, orderedInput(withoutKey(inputMap, "type"), part.inputRaw))

		case providerToolName == "code_execution" && inputType == "programmatic-tool-call":
			// Strip the synthetic 'programmatic-tool-call' discriminator.
			serverToolUse("code_execution", orderedInput(withoutKey(inputMap, "type"), part.inputRaw))

		case providerToolName == "code_execution" || providerToolName == "web_fetch" || providerToolName == "web_search",
			providerToolName == "tool_search_tool_regex" || providerToolName == "tool_search_tool_bm25":
			serverToolUse(providerToolName, orderedInput(part.input, part.inputRaw))

		case providerToolName == "advisor":
			// The advisor server_tool_use.input is always {}.
			serverToolUse("advisor", map[string]interface{}{})

		default:
			c.warn(fmt.Sprintf("provider executed tool call for tool %s is not supported", part.toolName))
		}
		return
	}

	if toolsetName, ok := c.toolsetName(part.toolName, part.providerOptions); ok {
		// toolset member call: the `action` is the member tool name. A
		// malformed call (action missing, null, or not a string -- e.g. the
		// raw input isn't even an object) is preserved rather than dropped,
		// using the toolset name itself as a placeholder `name`, so Anthropic
		// still receives a tool_use block matching any already-converted
		// tool-result/error for this call; otherwise Anthropic rejects the
		// request for a dangling result with no matching call (TS commit
		// c35458eac5, #21875).
		rawInput, rawHint := part.toolInput()
		action, hasAction := rawInput["action"].(string)
		if !hasAction {
			c.warn(fmt.Sprintf("toolset tool call for tool %s is missing the action", part.toolName))
		}
		name := toolsetName
		if hasAction {
			name = action
		}
		block := map[string]interface{}{
			"type":         "tool_use",
			"id":           part.id,
			"name":         name,
			"toolset_name": toolsetName,
			"input":        orderedInput(rawInput, rawHint),
		}
		if caller != nil {
			block["caller"] = caller
		}
		setIfNotNil(block, "cache_control", cacheControl)
		*content = append(*content, block)
		return
	}

	block := map[string]interface{}{
		"type":  "tool_use",
		"id":    part.id,
		"name":  part.toolName,
		"input": orderedInput(part.toolInput()),
	}
	if caller != nil {
		block["caller"] = caller
	}
	setIfNotNil(block, "cache_control", cacheControl)
	*content = append(*content, block)
}

func (c *anthropicConverter) convertProviderToolResult(content *[]map[string]interface{}, part types.ToolResultContent, cacheControl interface{}, mcpToolUseIDs map[string]bool) error {
	providerToolName := c.toProviderToolName(part.ToolName)
	caller := anthropicCaller(part.ProviderOptions)
	output := resolveToolOutput(part)
	unsupportedOutput := func() {
		c.warn(fmt.Sprintf("provider executed tool result output type %s for tool %s is not supported", output.kind, part.ToolName))
	}
	push := func(block map[string]interface{}, withCaller bool) {
		if withCaller && caller != nil {
			block["caller"] = caller
		}
		setIfNotNil(block, "cache_control", cacheControl)
		*content = append(*content, block)
	}

	// Mirrors the TS control flow: the mcp branch does not break, so after an
	// mcp_tool_result the tool name is still matched against the provider
	// tools below (and usually ends in the "not supported" warning).
	if mcpToolUseIDs[part.ToolCallID] {
		if output.kind != "json" && output.kind != "error-json" {
			unsupportedOutput()
			return nil
		}
		push(map[string]interface{}{
			"type":        "mcp_tool_result",
			"tool_use_id": part.ToolCallID,
			"is_error":    output.kind == "error-json",
			"content":     output.value,
		}, false)
	} else if providerToolName == "code_execution" {
		return c.convertCodeExecutionResult(part, output, push, unsupportedOutput)
	}

	switch providerToolName {
	case "code_execution":
		// Only reachable after an mcp result (TS falls through to the final warning).
		c.warn(fmt.Sprintf("provider executed tool result for tool %s is not supported", part.ToolName))

	case "web_fetch":
		if output.kind == "error-json" {
			errorCode, err := extractErrorCode(output.value)
			if err != nil {
				return err
			}
			push(map[string]interface{}{
				"type":        "web_fetch_tool_result",
				"tool_use_id": part.ToolCallID,
				"content": map[string]interface{}{
					"type":       "web_fetch_tool_result_error",
					"error_code": errorCode,
				},
			}, true)
			return nil
		}
		if output.kind != "json" {
			unsupportedOutput()
			return nil
		}
		value, err := validateAnthropicToolOutput(output.value, zWebFetchOutput)
		if err != nil {
			return err
		}
		push(map[string]interface{}{
			"type":        "web_fetch_tool_result",
			"tool_use_id": part.ToolCallID,
			"content":     anthropicWebFetchResultContent(value),
		}, true)

	case "web_search":
		if output.kind == "error-json" {
			errorCode, err := extractErrorCode(output.value)
			if err != nil {
				return err
			}
			push(map[string]interface{}{
				"type":        "web_search_tool_result",
				"tool_use_id": part.ToolCallID,
				"content": map[string]interface{}{
					"type":       "web_search_tool_result_error",
					"error_code": errorCode,
				},
			}, true)
			return nil
		}
		if output.kind != "json" {
			unsupportedOutput()
			return nil
		}
		value, err := validateAnthropicToolOutput(output.value, zWebSearchOutput)
		if err != nil {
			return err
		}
		push(map[string]interface{}{
			"type":        "web_search_tool_result",
			"tool_use_id": part.ToolCallID,
			"content":     anthropicWebSearchResultContent(value),
		}, true)

	case "tool_search_tool_regex", "tool_search_tool_bm25":
		// Failed tool searches round-trip as tool_search_tool_result_error
		// (TS #22438).
		isErrorValue := false
		if v, ok := output.value.(map[string]interface{}); ok && output.kind == "json" {
			isErrorValue = v["type"] == "tool_search_tool_result_error"
		}
		if output.kind == "error-json" || isErrorValue {
			errorCode, err := extractErrorCode(output.value)
			if err != nil {
				return err
			}
			push(map[string]interface{}{
				"type":        "tool_search_tool_result",
				"tool_use_id": part.ToolCallID,
				"content": map[string]interface{}{
					"type":       "tool_search_tool_result_error",
					"error_code": errorCode,
				},
			}, false)
			return nil
		}
		if output.kind != "json" {
			unsupportedOutput()
			return nil
		}
		toolSearchValue, err := validateAnthropicToolOutput(output.value, zToolSearchOutput)
		if err != nil {
			return err
		}
		refs := make([]map[string]interface{}, 0)
		for _, item := range interfaceSlice(toolSearchValue) {
			if m, ok := item.(map[string]interface{}); ok {
				refs = append(refs, map[string]interface{}{"type": "tool_reference", "tool_name": m["toolName"]})
			}
		}
		push(map[string]interface{}{
			"type":        "tool_search_tool_result",
			"tool_use_id": part.ToolCallID,
			"content": map[string]interface{}{
				"type":            "tool_search_tool_search_result",
				"tool_references": refs,
			},
		}, false)

	case "advisor":
		if output.kind != "json" && output.kind != "error-json" {
			unsupportedOutput()
			return nil
		}
		advisorValue, err := validateAnthropicToolOutput(output.value, zAdvisorOutput)
		if err != nil {
			return err
		}
		value, _ := advisorValue.(map[string]interface{})
		var resultContent map[string]interface{}
		switch value["type"] {
		case "advisor_result":
			resultContent = map[string]interface{}{"type": "advisor_result", "text": value["text"]}
		case "advisor_redacted_result":
			resultContent = map[string]interface{}{"type": "advisor_redacted_result", "encrypted_content": value["encryptedContent"]}
		default:
			resultContent = map[string]interface{}{"type": "advisor_tool_result_error", "error_code": value["errorCode"]}
		}
		if value["type"] == "advisor_result" || value["type"] == "advisor_redacted_result" {
			if stopReason, ok := value["stopReason"]; ok {
				resultContent["stop_reason"] = stopReason
			}
		}
		push(map[string]interface{}{
			"type":        "advisor_tool_result",
			"tool_use_id": part.ToolCallID,
			"content":     resultContent,
		}, false)

	default:
		c.warn(fmt.Sprintf("provider executed tool result for tool %s is not supported", part.ToolName))
	}
	return nil
}

func (c *anthropicConverter) convertCodeExecutionResult(part types.ToolResultContent, output anthropicToolOutput, push func(map[string]interface{}, bool), unsupportedOutput func()) error {

	if output.isError() {
		if errorValueIsNull(output.value) {
			// TS errorInfo = secureJsonParse("null") is null: errorInfo.type
			// throws.
			return errors.New("Cannot read properties of null (reading 'type')") //nolint:staticcheck // TS TypeError text
		}
		errorInfo := parseErrorValue(output.value)
		// TS `errorInfo.errorCode ?? 'unknown'`: any present value is kept.
		errorCode := errorInfo["errorCode"]
		if errorCode == nil {
			errorCode = "unknown"
		}
		if errorInfo["type"] == "code_execution_tool_result_error" {
			push(map[string]interface{}{
				"type":        "code_execution_tool_result",
				"tool_use_id": part.ToolCallID,
				"content": map[string]interface{}{
					"type":       "code_execution_tool_result_error",
					"error_code": errorCode,
				},
			}, false)
		} else {
			push(map[string]interface{}{
				"type":        "bash_code_execution_tool_result",
				"tool_use_id": part.ToolCallID,
				"content": map[string]interface{}{
					"type":       "bash_code_execution_tool_result_error",
					"error_code": errorCode,
				},
			}, false)
		}
		return nil
	}
	if output.kind != "json" {
		unsupportedOutput()
		return nil
	}
	rawValue, ok := output.value.(map[string]interface{})
	valueType, typeOK := rawValue["type"].(string)
	if !ok {
		// A typed (non-map) value is checked through its JSON form.
		if normalized, err := normalizeToolOutput(output.value); err == nil {
			rawValue, ok = normalized.(map[string]interface{})
			valueType, typeOK = rawValue["type"].(string)
		}
	}
	if !ok || !typeOK {
		c.warn(fmt.Sprintf("provider executed tool result output value is not a valid code execution result for tool %s", part.ToolName))
		return nil
	}
	// TS picks the schema from the result type: code_execution_result is
	// the 20250522 schema, encrypted_code_execution_result the 20260120 one,
	// everything else the 20250825 union.
	schema := zCodeExecution20250825Output
	switch valueType {
	case "code_execution_result":
		schema = zCodeExecution20250522Output
	case "encrypted_code_execution_result":
		schema = zCodeExecution20260120Output
	}
	validated, err := validateAnthropicToolOutput(rawValue, schema)
	if err != nil {
		return err
	}
	value, _ := validated.(map[string]interface{})
	switch valueType {
	case "code_execution_result":
		push(map[string]interface{}{
			"type":        "code_execution_tool_result",
			"tool_use_id": part.ToolCallID,
			"content": map[string]interface{}{
				"type":        valueType,
				"stdout":      value["stdout"],
				"stderr":      value["stderr"],
				"return_code": value["return_code"],
				"content":     codeExecutionOutputFiles(value["content"]),
			},
		}, false)
	case "encrypted_code_execution_result":
		push(map[string]interface{}{
			"type":        "code_execution_tool_result",
			"tool_use_id": part.ToolCallID,
			"content": map[string]interface{}{
				"type":             valueType,
				"encrypted_stdout": value["encrypted_stdout"],
				"stderr":           value["stderr"],
				"return_code":      value["return_code"],
				"content":          codeExecutionOutputFiles(value["content"]),
			},
		}, false)
	case "bash_code_execution_result":
		push(map[string]interface{}{
			"type":        "bash_code_execution_tool_result",
			"tool_use_id": part.ToolCallID,
			"content": map[string]interface{}{
				"type":        valueType,
				"stdout":      value["stdout"],
				"stderr":      value["stderr"],
				"return_code": value["return_code"],
				"content":     codeExecutionOutputFiles(value["content"]),
			},
		}, false)
	case "bash_code_execution_tool_result_error":
		push(map[string]interface{}{
			"type":        "bash_code_execution_tool_result",
			"tool_use_id": part.ToolCallID,
			"content":     pickKeys(value, "type", "error_code"),
		}, false)
	default:
		// zod strips keys the schema does not list.
		push(map[string]interface{}{
			"type":        "text_editor_code_execution_tool_result",
			"tool_use_id": part.ToolCallID,
			"content":     pickKeys(value, textEditorKeys[valueType]...),
		}, false)
	}
	return nil
}

var textEditorKeys = map[string][]string{
	"text_editor_code_execution_tool_result_error":  {"type", "error_code"},
	"text_editor_code_execution_view_result":        {"type", "content", "file_type", "num_lines", "start_line", "total_lines"},
	"text_editor_code_execution_create_result":      {"type", "is_file_update"},
	"text_editor_code_execution_str_replace_result": {"type", "lines", "new_lines", "new_start", "old_lines", "old_start"},
}

// pickKeys keeps only keys of m (zod object parsing drops unknown keys).
func pickKeys(m map[string]interface{}, keys ...string) map[string]interface{} {
	out := make(map[string]interface{}, len(keys))
	for _, k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

// codeExecutionOutputFiles returns the validated file list with only the
// schema's keys (type, file_id); an absent list is the zod default [].
func codeExecutionOutputFiles(v interface{}) interface{} {
	items, ok := v.([]interface{})
	if !ok {
		return []interface{}{}
	}
	out := make([]interface{}, len(items))
	for i, item := range items {
		m, _ := item.(map[string]interface{})
		out[i] = pickKeys(m, "type", "file_id")
	}
	return out
}

// normalizeToolOutput round-trips a tool output value through JSON so typed
// values are validated and read like the JS object the TS SDK receives.
func normalizeToolOutput(v interface{}) (interface{}, error) {
	data, err := jsonstr.Marshal(v)
	if err != nil {
		return nil, err
	}
	var out interface{}
	if err := json.Unmarshal(data, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// validateAnthropicToolOutput is TS validateTypes for a provider tool output
// schema: a mismatch is the TypeValidationError the TS conversion throws. It
// returns the JSON-normalized value.
func validateAnthropicToolOutput(value interface{}, schema zodlite.Node) (interface{}, error) {
	normalized, err := normalizeToolOutput(value)
	if err != nil {
		return nil, err
	}
	// The value is the caller's, not a parsed response: it is validated as
	// is (ValidationMessage would reject a __proto__ key the way
	// secureJsonParse rejects response text, which TS validateTypes does not).
	if schema(normalized, true, nil) == nil {
		return normalized, nil
	}
	data := jsonStringify(normalized)
	// The issue text is rendered from the same value: a `__proto__` key is
	// an ordinary own property here (ValidationMessagePlain).
	if message := zodlite.ValidationMessagePlain(schema, data); message != "" {
		return nil, providererrors.NewValidationErrorWithContext(zodlite.CompactJSON(data), zodlite.IssueText(message), nil, &providererrors.ValidationContext{})
	}
	return normalized, nil
}

// Output schemas of the Anthropic provider tools (packages/anthropic/src/tool).
var (
	zCEOutputFiles = func(t string) zodlite.Node {
		return zodlite.Optional(zodlite.Array(zodlite.Typed(t, zodlite.F("file_id", zodlite.String))))
	}
	zCEResult = zodlite.Typed("code_execution_result",
		zodlite.F("stdout", zodlite.String), zodlite.F("stderr", zodlite.String),
		zodlite.F("return_code", zodlite.Number), zodlite.F("content", zCEOutputFiles("code_execution_output")))
	zCEEncrypted = zodlite.Typed("encrypted_code_execution_result",
		zodlite.F("encrypted_stdout", zodlite.String), zodlite.F("stderr", zodlite.String),
		zodlite.F("return_code", zodlite.Number), zodlite.F("content", zCEOutputFiles("code_execution_output")))
	zCEBash = zodlite.Typed("bash_code_execution_result",
		zodlite.F("content", zodlite.Array(zodlite.Typed("bash_code_execution_output", zodlite.F("file_id", zodlite.String)))),
		zodlite.F("stdout", zodlite.String), zodlite.F("stderr", zodlite.String), zodlite.F("return_code", zodlite.Number))
	zCEBashError   = zodlite.Typed("bash_code_execution_tool_result_error", zodlite.F("error_code", zodlite.String))
	zCEEditorError = zodlite.Typed("text_editor_code_execution_tool_result_error", zodlite.F("error_code", zodlite.String))
	zCEEditorView  = zodlite.Typed("text_editor_code_execution_view_result",
		zodlite.F("content", zodlite.String), zodlite.F("file_type", zodlite.String),
		zodlite.F("num_lines", zodlite.Nullable(zodlite.Number)), zodlite.F("start_line", zodlite.Nullable(zodlite.Number)),
		zodlite.F("total_lines", zodlite.Nullable(zodlite.Number)))
	zCEEditorCreate  = zodlite.Typed("text_editor_code_execution_create_result", zodlite.F("is_file_update", zodlite.Boolean))
	zCEEditorReplace = zodlite.Typed("text_editor_code_execution_str_replace_result",
		zodlite.F("lines", zodlite.Nullable(zodlite.Array(zodlite.String))), zodlite.F("new_lines", zodlite.Nullable(zodlite.Number)),
		zodlite.F("new_start", zodlite.Nullable(zodlite.Number)), zodlite.F("old_lines", zodlite.Nullable(zodlite.Number)),
		zodlite.F("old_start", zodlite.Nullable(zodlite.Number)))

	zCodeExecution20250522Output = zCEResult
	zCodeExecution20250825Output = zodlite.Disc(map[string]zodlite.Node{
		"code_execution_result":                         zCEResult,
		"bash_code_execution_result":                    zCEBash,
		"bash_code_execution_tool_result_error":         zCEBashError,
		"text_editor_code_execution_tool_result_error":  zCEEditorError,
		"text_editor_code_execution_view_result":        zCEEditorView,
		"text_editor_code_execution_create_result":      zCEEditorCreate,
		"text_editor_code_execution_str_replace_result": zCEEditorReplace,
	})
	zCodeExecution20260120Output = zodlite.Disc(map[string]zodlite.Node{
		"code_execution_result":                         zCEResult,
		"encrypted_code_execution_result":               zCEEncrypted,
		"bash_code_execution_result":                    zCEBash,
		"bash_code_execution_tool_result_error":         zCEBashError,
		"text_editor_code_execution_tool_result_error":  zCEEditorError,
		"text_editor_code_execution_view_result":        zCEEditorView,
		"text_editor_code_execution_create_result":      zCEEditorCreate,
		"text_editor_code_execution_str_replace_result": zCEEditorReplace,
	})

	zWebFetchOutput = zodlite.Typed("web_fetch_result",
		zodlite.F("url", zodlite.String),
		zodlite.F("content", zodlite.Typed("document",
			zodlite.F("title", zodlite.Nullable(zodlite.String)),
			zodlite.F("citations", zodlite.Optional(zodlite.Object(zodlite.F("enabled", zodlite.Boolean)))),
			zodlite.F("source", zodlite.Union(
				zodlite.Typed("base64", zodlite.F("mediaType", zodlite.Literal("application/pdf")), zodlite.F("data", zodlite.String)),
				zodlite.Typed("text", zodlite.F("mediaType", zodlite.Literal("text/plain")), zodlite.F("data", zodlite.String)),
			)))),
		zodlite.F("retrievedAt", zodlite.Nullable(zodlite.String)))

	zWebSearchOutput = zodlite.Array(zodlite.Typed("web_search_result",
		zodlite.F("url", zodlite.String), zodlite.F("title", zodlite.Nullable(zodlite.String)),
		zodlite.F("pageAge", zodlite.Nullable(zodlite.String)), zodlite.F("encryptedContent", zodlite.String)))

	zToolSearchOutput = zodlite.Array(zodlite.Typed("tool_reference", zodlite.F("toolName", zodlite.String)))

	zAdvisorOutput = zodlite.Disc(map[string]zodlite.Node{
		"advisor_result":            zodlite.Typed("advisor_result", zodlite.F("text", zodlite.String), zodlite.F("stopReason", zodlite.Optional(zodlite.String))),
		"advisor_redacted_result":   zodlite.Typed("advisor_redacted_result", zodlite.F("encryptedContent", zodlite.String), zodlite.F("stopReason", zodlite.Optional(zodlite.String))),
		"advisor_tool_result_error": zodlite.Typed("advisor_tool_result_error", zodlite.F("errorCode", zodlite.String)),
	})
)

// moveToolUseBlocksToEnd moves client tool_use blocks after the other blocks
// of their segment; thinking and redacted_thinking blocks delimit segments.
func moveToolUseBlocksToEnd(content []map[string]interface{}) []map[string]interface{} {
	result := make([]map[string]interface{}, 0, len(content))
	var segment []map[string]interface{}
	flush := func() {
		for _, part := range segment {
			if part["type"] != "tool_use" {
				result = append(result, part)
			}
		}
		for _, part := range segment {
			if part["type"] == "tool_use" {
				result = append(result, part)
			}
		}
		segment = nil
	}
	for _, part := range content {
		if part["type"] == "thinking" || part["type"] == "redacted_thinking" || part["type"] == "fallback" {
			// fallback blocks are a boundary between thinking blocks from
			// different models, same as thinking/redacted_thinking itself
			// (TS commit a587f554f7, #21736): they must stay in their
			// original position rather than being swept to the end with
			// tool_use blocks.
			flush()
			result = append(result, part)
		} else {
			segment = append(segment, part)
		}
	}
	flush()
	return result
}

// toolsetName is TS getAnthropicToolsetName: ok is false when the call is
// no toolset member (a string toolsetName in the metadata, an empty one
// included, makes it one).
func (c *anthropicConverter) toolsetName(toolName string, providerOptions map[string]interface{}) (string, bool) {
	if name, ok := c.opts.ToolsetNames[toolName]; ok {
		return name, true
	}
	name, ok := anthropicOptions(providerOptions)["toolsetName"].(string)
	return name, ok
}

func anthropicCaller(providerOptions map[string]interface{}) map[string]interface{} {
	caller, ok := anthropicOptions(providerOptions)["caller"].(map[string]interface{})
	if !ok {
		return nil
	}
	callerType, _ := caller["type"].(string)
	// TS `caller.toolId` is a truthiness check: any truthy value is sent.
	toolID := caller["toolId"]
	if (callerType == "code_execution_20250825" || callerType == "code_execution_20260120") && providerutils.JSTruthy(toolID) {
		return map[string]interface{}{"type": callerType, "tool_id": toolID}
	}
	if callerType == "direct" {
		return map[string]interface{}{"type": "direct"}
	}
	return nil
}

// jsonWhitespaceTrim strips the JSON insignificant whitespace (space, tab,
// LF, CR) around a JSON text: other Unicode spaces make the text invalid JSON,
// which TS keeps as a string input.
func jsonWhitespaceTrim(s string) string { return strings.Trim(s, " \t\n\r") }

// toolInput is the tool_use input: a JSON null input is recorded as
// {rawInvalidInput: null} like TS, other non-objects via toAnthropicToolInput.
func (t anthropicToolCall) toolInput() (map[string]interface{}, string) {
	if t.inputNull {
		return map[string]interface{}{"rawInvalidInput": nil}, t.inputRaw
	}
	out, hint := toAnthropicToolInput(t.input)
	if hint == "" {
		hint = t.inputRaw
	}
	return out, hint
}

// toAnthropicToolInput wraps invalid (non-object) tool call input because
// Anthropic requires tool_use.input to be an object. A string input whose
// text is a JSON object is sent as that object (TS 4ae6986cd8); hint is then
// that text, for the key order.
func toAnthropicToolInput(input interface{}) (out map[string]interface{}, hint string) {
	switch v := input.(type) {
	case map[string]interface{}:
		return v, ""
	case nil:
		return map[string]interface{}{}, ""
	case string:
		if parsed, ok := SecureJSONParse(v); ok {
			if m, ok := parsed.(map[string]interface{}); ok {
				return m, v
			}
		}
		return map[string]interface{}{"rawInvalidInput": v}, ""
	default:
		return map[string]interface{}{"rawInvalidInput": v}, ""
	}
}

// SecureJSONParse ports TS provider-utils secureJsonParse: JSON.parse that
// rejects (ok=false) a document with an object that has an own "__proto__"
// key, or a "constructor" key whose value is an object with a "prototype"
// key. Invalid JSON is ok=false too.
func SecureJSONParse(text string) (interface{}, bool) {
	var v interface{}
	if err := jsonexact.Unmarshal([]byte(text), &v); err != nil {
		return nil, false
	}
	next := []interface{}{v}
	for len(next) > 0 {
		nodes := next
		next = nil
		for _, node := range nodes {
			switch n := node.(type) {
			case map[string]interface{}:
				if _, ok := n["__proto__"]; ok {
					return nil, false
				}
				if c, ok := n["constructor"]; ok {
					if cm, ok := c.(map[string]interface{}); ok {
						if _, ok := cm["prototype"]; ok {
							return nil, false
						}
					}
				}
				for _, child := range n {
					next = append(next, child)
				}
			case []interface{}:
				next = append(next, n...)
			}
		}
	}
	return v, true
}

// SerializeToolCallArguments mirrors TS serializeToolCallArguments of the
// OpenAI-compatible, Groq, Mistral and Cohere converters (TS 4ae6986cd8) for
// a Go tool call input given as its JSON text raw (ToolCallContent.Input,
// ToolCall.RawArguments; Go keeps an input that is not JSON as its raw text,
// TS as a string):
//   - a JSON string literal whose text is valid JSON: that text;
//   - other valid JSON: JSON.stringify of the parsed value
//     (StringifyToolCallInput);
//   - text that is not JSON (a TS string input): JSON.stringify of it.
//
// raw must not be empty; callers serialize Arguments then.
func SerializeToolCallArguments(raw string) string {
	if text, _, ok := JSONStringToolInput(raw); ok {
		return text
	}
	return StringifyToolCallInput(raw)
}

// JSONStringToolInput reports whether raw, the JSON text of a tool call
// input (ToolCallContent.Input, ToolCall.RawArguments), is a JSON string
// literal whose text is itself valid JSON (TS secureJsonParse), and returns
// that text and its parsed value. TS 4ae6986cd8 sends such an input as the
// JSON it holds instead of double-encoding it.
func JSONStringToolInput(raw string) (text string, value interface{}, ok bool) {
	var s string
	if err := json.Unmarshal([]byte(raw), &s); err != nil {
		return "", nil, false
	}
	v, ok := SecureJSONParse(s)
	if !ok {
		return "", nil, false
	}
	return s, v, true
}

// orderedInput returns v so that it marshals with the key order of raw, the
// wire text of the tool input it was decoded from (TS keeps the parsed input
// as is, so a replayed tool call has the key order the model produced). Go maps
// have none; without raw (or when raw is not JSON) v is returned unchanged.
func orderedInput(v interface{}, raw string) interface{} {
	if raw == "" || v == nil {
		return v
	}
	hint, ok := jsonorder.Parse([]byte(raw))
	if !ok {
		return v
	}
	return jsonorder.Hinted{V: v, Hint: hint}
}

func inputOrEmpty(input interface{}) interface{} {
	if input == nil {
		return map[string]interface{}{}
	}
	return input
}

// ── helpers ──────────────────────────────────────────────────────────────────

func anthropicOptions(options map[string]interface{}) map[string]interface{} {
	return anthropicNamespace(options, "anthropic")
}

// anthropicNamespace returns options[name] as a JSON-shaped object, or nil
// when it is absent or not an object. A Go-typed value (map[string]bool,
// map[string]string, a typed struct, int64 members) is read through its JSON
// form (providerutils.NormalizeOptionsJSON), the shape TS parseProviderOptions
// sees, so part and message options are normalized before any type assertion.
func anthropicNamespace(options map[string]interface{}, name string) map[string]interface{} {
	v, ok := options[name]
	if !ok || v == nil {
		return nil
	}
	if m, isMap := v.(map[string]interface{}); isMap && anthropicJSONShaped(m) {
		return m
	}
	out, _ := providerutils.NormalizeOptionsJSON(map[string]interface{}{name: v})[name].(map[string]interface{})
	return out
}

// anthropicJSONShaped reports whether v holds only the values encoding/json
// decodes into interface{} (so a JSON round trip would not change it).
func anthropicJSONShaped(v interface{}) bool {
	return anthropicJSONShapedWith(v, cycleguard.New())
}

// anthropicJSONShapedWith walks with the containers on the current path: one
// that contains itself cannot be walked, so it is not JSON-shaped.
func anthropicJSONShapedWith(v interface{}, p *cycleguard.Path) bool {
	switch x := v.(type) {
	case nil, string, bool, float64:
		return true
	case map[string]interface{}:
		ref, err := p.Enter(x)
		if err != nil {
			return false
		}
		defer p.Leave(ref)
		for _, e := range x {
			if !anthropicJSONShapedWith(e, p) {
				return false
			}
		}
		return true
	case []interface{}:
		ref, err := p.Enter(x)
		if err != nil {
			return false
		}
		defer p.Leave(ref)
		for _, e := range x {
			if !anthropicJSONShapedWith(e, p) {
				return false
			}
		}
		return true
	}
	return false
}

func rawMetadataMap(raw json.RawMessage) map[string]interface{} {
	if len(raw) == 0 {
		return nil
	}
	// TS holds the metadata as a parsed object: a number past the double
	// range is Infinity (ruling 4) and a __proto__ key an own property, so
	// neither drops the metadata.
	var out map[string]interface{}
	if err := jsonexact.UnmarshalPlain(raw, &out); err != nil {
		return nil
	}
	return out
}

func setIfNotNil(m map[string]interface{}, key string, value interface{}) {
	if value != nil {
		m[key] = value
	}
}

func withoutKey(m map[string]interface{}, key string) map[string]interface{} {
	out := make(map[string]interface{}, len(m))
	for k, v := range m {
		if k != key {
			out[k] = v
		}
	}
	return out
}

func stringValue(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return jsonStringify(v)
}

// jsonStringify mirrors JSON.stringify for tool output values.
func jsonStringify(v interface{}) string {
	data, err := jsonstr.Marshal(v)
	if err != nil {
		return cycleguard.Sprint(v)
	}
	return string(data)
}

// parseErrorValue mirrors the error-info parsing for code execution errors:
// JSON strings are parsed, objects are used as-is.
func parseErrorValue(value interface{}) map[string]interface{} {
	switch v := value.(type) {
	case string:
		// TS secureJsonParse: a value with __proto__ (or
		// constructor.prototype) throws like invalid JSON, so its errorCode
		// is not read (extractErrorValue's catch / the code execution
		// errorInfo {}). A non-object value has no errorCode.
		if parsed, ok := SecureJSONParse(v); ok {
			if m, isObject := parsed.(map[string]interface{}); isObject {
				return m
			}
		}
	case map[string]interface{}:
		return v
	case nil:
	default:
		// A typed Go value is read as the JS object TS receives.
		if normalized, err := normalizeToolOutput(v); err == nil {
			if m, ok := normalized.(map[string]interface{}); ok {
				return m
			}
		}
	}
	return map[string]interface{}{}
}

// extractErrorCode mirrors extractErrorValue(...).errorCode ?? 'unavailable':
// any present errorCode (an empty string included) is kept. A string value
// that parses to null makes TS read .errorCode of null, a TypeError.
func extractErrorCode(value interface{}) (interface{}, error) {
	if errorValueIsNull(value) {
		return nil, errors.New("Cannot read properties of null (reading 'errorCode')") //nolint:staticcheck // TS TypeError text
	}
	if code := parseErrorValue(value)["errorCode"]; code != nil {
		return code, nil
	}
	return "unavailable", nil
}

// errorValueIsNull reports a string error value that secureJsonParse reads
// as null (TS then reads a property of null).
func errorValueIsNull(value interface{}) bool {
	s, ok := value.(string)
	if !ok {
		return false
	}
	parsed, ok := SecureJSONParse(s)
	return ok && parsed == nil
}

func interfaceSlice(value interface{}) []interface{} {
	switch v := value.(type) {
	case []interface{}:
		return v
	case []map[string]interface{}:
		out := make([]interface{}, len(v))
		for i := range v {
			out[i] = v[i]
		}
		return out
	default:
		return nil
	}
}

func copyIfPresent(dst map[string]interface{}, dstKey string, src map[string]interface{}, srcKey string) {
	if v, ok := src[srcKey]; ok {
		dst[dstKey] = v
	}
}

func anthropicWebSearchResultContent(value interface{}) []map[string]interface{} {
	items := interfaceSlice(value)
	out := make([]map[string]interface{}, 0, len(items))
	for _, item := range items {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		result := map[string]interface{}{}
		copyIfPresent(result, "url", m, "url")
		copyIfPresent(result, "title", m, "title")
		copyIfPresent(result, "page_age", m, "pageAge")
		copyIfPresent(result, "encrypted_content", m, "encryptedContent")
		copyIfPresent(result, "type", m, "type")
		out = append(out, result)
	}
	return out
}

func anthropicWebFetchResultContent(value interface{}) map[string]interface{} {
	m, _ := value.(map[string]interface{})
	result := map[string]interface{}{"type": "web_fetch_result"}
	copyIfPresent(result, "url", m, "url")
	copyIfPresent(result, "retrieved_at", m, "retrievedAt")
	content, _ := m["content"].(map[string]interface{})
	doc := map[string]interface{}{"type": "document"}
	copyIfPresent(doc, "title", content, "title")
	// citations is a z.object({enabled}): other keys are stripped.
	if citations, ok := content["citations"].(map[string]interface{}); ok {
		doc["citations"] = pickKeys(citations, "enabled")
	} else {
		copyIfPresent(doc, "citations", content, "citations")
	}
	source, _ := content["source"].(map[string]interface{})
	src := map[string]interface{}{}
	copyIfPresent(src, "type", source, "type")
	copyIfPresent(src, "media_type", source, "mediaType")
	copyIfPresent(src, "data", source, "data")
	doc["source"] = src
	result["content"] = doc
	return result
}
