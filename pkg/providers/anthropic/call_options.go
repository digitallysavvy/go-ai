package anthropic

import (
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// This file implements per-call provider options resolution, mirroring TS
// AnthropicLanguageModel.prepareRequest (anthropic-language-model.ts at
// ai@7.0.113): every call parses providerOptions[providerOptionsName] (and
// the canonical "anthropic" key) against the anthropicLanguageModelOptions
// schema, merges the two (custom key wins field-by-field over canonical),
// and validates the result.
//
// The Go SDK additionally supports construction-time ModelOptions (passed to
// NewLanguageModel/LanguageModelWithOptions) as defaults; TS has no
// construction-time concept since AnthropicLanguageModelConfig carries no
// model options at all. Here, construction-time ModelOptions are the
// defaults and the per-call merged result wins field-by-field, per the
// implementation instructions for this slice.

// providerOptionsName mirrors TS getProviderOptionsName(config.provider):
// the provider label up to (but not including) the first '.'. TS's
// config.provider strings look like "anthropic.messages",
// "minimax.messages", or "bedrock.anthropic.messages" (Bedrock-Anthropic).
// Go's Provider.Name() already omits the ".messages" suffix (e.g.
// "anthropic", "minimax", "bedrock.anthropic.messages" for Bedrock), so
// splitting on the first '.' here reproduces the same result:
// "anthropic" -> "anthropic", "minimax" -> "minimax",
// "bedrock.anthropic.messages" -> "bedrock".
func (m *LanguageModel) providerOptionsName() string {
	name := m.provider.Name()
	if idx := strings.IndexByte(name, '.'); idx != -1 {
		return name[:idx]
	}
	return name
}

// legacyProviderOptionsNames are legacy names of custom providerOptions keys,
// read when the current key is absent (TS LEGACY_PROVIDER_OPTIONS_NAMES): the
// Google Vertex Anthropic provider was renamed from `vertex` to
// `googleVertex`.
var legacyProviderOptionsNames = map[string][]string{
	"googleVertex": {"vertex"},
}

// resolveCallOptions computes the effective ModelOptions for a single call:
// construction-time m.options as defaults, overridden field-by-field by the
// merged (canonical "anthropic" + custom providerOptionsName, custom wins)
// per-call provider options. Returns a validation error shaped like TS's
// parseProviderOptions InvalidArgumentError when either raw options object
// fails to decode.
//
// There is deliberately no provider-specific narrowing hook here (e.g. for
// MiniMax's thinking.type): TS's AnthropicLanguageModel.prepareRequest always
// parses providerOptions.<name> against the single shared
// anthropicLanguageModelOptions schema, regardless of which wrapper
// constructed it. MiniMax exports a narrower MiniMaxLanguageModelOptions type
// (thinking.type: "adaptive" | "disabled") purely for compile-time
// TypeScript ergonomics — minimax-provider.ts never imports or validates
// against it at runtime, and minimax-reasoning.test.ts never asserts
// rejection of `thinking: { type: "enabled" }`. Matching that, Go accepts
// whatever the shared anthropicLanguageModelOptions-equivalent schema allows
// for every wrapper.
//
// The second return value mirrors TS's usedCustomProviderKey: true when
// providerOptions[providerOptionsName] was present (non-nil) for a
// providerOptionsName other than "anthropic" — i.e. the caller explicitly
// used the wrapper's own key (e.g. providerOptions.minimax), not just the
// canonical "anthropic" key. doGenerate/doStream use it to decide whether to
// duplicate the response providerMetadata under providerOptionsName.
func (m *LanguageModel) resolveCallOptions(opts *provider.GenerateOptions) (*ModelOptions, bool, error) {
	base := ModelOptions{}
	if m.options != nil {
		base = *m.options
	}

	if opts == nil || len(opts.ProviderOptions) == 0 {
		return &base, false, nil
	}

	providerOptionsName := m.providerOptionsName()

	// A cyclic member fails with the cycle error before any decode or request.
	optionKeys := []string{"anthropic"}
	if providerOptionsName != "anthropic" {
		optionKeys = append(optionKeys, providerOptionsName)
		optionKeys = append(optionKeys, legacyProviderOptionsNames[providerOptionsName]...)
	}
	for _, key := range optionKeys {
		if err := providerutils.CheckOptionCycle(key, opts.ProviderOptions[key]); err != nil {
			return nil, false, err
		}
	}

	canonicalOverlay, err := decodeAnthropicCallOptionsAt(opts.ProviderOptions, "anthropic")
	if err != nil {
		return nil, false, providererrors.NewArgumentError("providerOptions", "invalid anthropic provider options", err)
	}

	var customOverlay *ModelOptions
	usedCustomProviderKey := false
	if providerOptionsName != "anthropic" {
		// The custom key and its legacy aliases are alternatives: the first
		// present one is used (TS resolveProviderOptions resolution
		// 'first'); only the custom key itself counts as used.
		for _, key := range append([]string{providerOptionsName}, legacyProviderOptionsNames[providerOptionsName]...) {
			customOverlay, err = decodeAnthropicCallOptionsAt(opts.ProviderOptions, key)
			if err != nil {
				return nil, false, providererrors.NewArgumentError("providerOptions", fmt.Sprintf("invalid %s provider options", key), err)
			}
			if customOverlay != nil {
				usedCustomProviderKey = key == providerOptionsName
				break
			}
		}
	}

	applyModelOptionsOverlay(&base, canonicalOverlay)
	applyModelOptionsOverlay(&base, customOverlay)

	return &base, usedCustomProviderKey, nil
}

// decodeAnthropicCallOptionsAt reads providerOptions[key] and decodes it into
// a *ModelOptions overlay. Returns (nil, nil) when the key is absent, mirrors
// TS parseProviderOptions: `if (providerOptions?.[provider] == null) return
// undefined;`.
func decodeAnthropicCallOptionsAt(raw map[string]interface{}, key string) (*ModelOptions, error) {
	value, ok := raw[key]
	if !ok || value == nil {
		return nil, nil
	}
	asMap, ok := value.(map[string]interface{})
	if !ok {
		// Typed-option ruling: a Go-typed object (map[string]string,
		// map[string]bool, a typed struct) is read through its JSON form; a
		// value that is not an object in JSON either fails like zod.
		asMap, ok = providerutils.NormalizeOptionsJSON(map[string]interface{}{key: value})[key].(map[string]interface{})
		if !ok {
			return nil, fmt.Errorf("expected an object")
		}
	}
	return decodeAnthropicCallOptions(asMap)
}

// anthropicNonNullableOptionKeys are the top-level keys of the TS
// anthropicLanguageModelOptions schema (all `.optional()`, none nullish).
var anthropicNonNullableOptionKeys = []string{
	"thread", "sendReasoning", "structuredOutputMode", "includePings",
	"midConversationSystemMessages", "thinking", "disableParallelToolUse",
	"cacheControl", "metadata", "mcpServers", "container", "toolStreaming",
	"effort", "taskBudget", "speed", "serviceTier", "inferenceGeo",
	"fallbacks", "anthropicBeta", "safeguards", "compaction", "contextManagement",
}

// decodeAnthropicCallOptions decodes a raw providerOptions.<key> map into a
// *ModelOptions overlay, matching the anthropicLanguageModelOptions zod
// schema (anthropic-language-model-options.ts). Fields not present in raw
// are left at their zero value in the returned overlay, which
// applyModelOptionsOverlay treats as "not provided" (see its doc comment for
// the one exception, Fallbacks/FallbacksDefault, which needs raw's presence
// captured separately since "fallbacks" is a TS union type that doesn't
// round-trip through a single Go field).
func decodeAnthropicCallOptions(raw map[string]interface{}) (*ModelOptions, error) {
	if raw == nil {
		return nil, nil
	}
	// Typed-option ruling: read the options through their JSON form, so a Go
	// literal such as []map[string]interface{} (fallbacks, mcpServers,
	// container.skills, edits) has the JSON shape the zod schema parses and
	// the checks below see every list item, as they do for []interface{}.
	optsChecked1, optsErr1 := providerutils.NormalizeOptionsJSONChecked(raw)
	if optsErr1 != nil {
		return nil, optsErr1
	}
	raw = optsChecked1

	// Every key of anthropicLanguageModelOptions is `.optional()`, never
	// `.nullish()`: only absent is unset and an explicit null fails the schema
	// (enum options: cr-r88-tools-to-prova 1, TS 8291ccf237; the other keys
	// follow the same zod rule, r100 prova).
	for _, key := range anthropicNonNullableOptionKeys {
		if v, ok := raw[key]; ok && v == nil {
			return nil, fmt.Errorf("%s: invalid input, received null", key)
		}
	}

	if err := rejectNestedAnthropicNulls(raw); err != nil {
		return nil, err
	}

	// "fallbacks" is a TS union (the literal "default" or an array of
	// FallbackConfig); pull it out before the generic unmarshal, which
	// cannot decode a union into a single Go field.
	fallbacksRaw, hasFallbacks := raw["fallbacks"]
	working := raw
	if hasFallbacks {
		working = make(map[string]interface{}, len(raw))
		for k, v := range raw {
			working[k] = v
		}
		delete(working, "fallbacks")
	}

	data, err := jsonstr.StdMarshalOmittingUnsupported(working)
	if err != nil {
		return nil, err
	}

	var overlay ModelOptions
	if err := unmarshalOptionsExact(data, &overlay); err != nil {
		return nil, err
	}

	if hasFallbacks {
		switch v := fallbacksRaw.(type) {
		case string:
			if v != "default" {
				return nil, fmt.Errorf("fallbacks: invalid literal %q, expected \"default\" or an array", v)
			}
			overlay.FallbacksDefault = true
		case []interface{}:
			b, err := jsonstr.StdMarshalRecovering(v)
			if err != nil {
				return nil, err
			}
			var fbs []FallbackConfig
			if err := unmarshalOptionsExact(b, &fbs); err != nil {
				return nil, fmt.Errorf("fallbacks: %w", err)
			}
			overlay.Fallbacks = fbs
		case nil:
			// null is rejected above (z.union(...).optional()).
		default:
			return nil, fmt.Errorf(`fallbacks: must be "default" or an array`)
		}
	}

	if err := checkRequiredAnthropicStrings(raw); err != nil {
		return nil, err
	}
	if err := validateAnthropicCallOptions(&overlay); err != nil {
		return nil, err
	}

	return &overlay, nil
}

// checkRequiredAnthropicStrings checks the required z.string() keys of the
// list options in the raw provider options: the key must be present, and an
// empty string is valid (mcpServers[].name / url, container.skills[].skillId
// of an anthropic skill, fallbacks[].model).
func checkRequiredAnthropicStrings(raw map[string]interface{}) error {
	check := func(list interface{}, path string, keys []string, applies func(map[string]interface{}) bool) error {
		items, _ := list.([]interface{})
		for _, item := range items {
			m, ok := item.(map[string]interface{})
			if !ok || (applies != nil && !applies(m)) {
				continue
			}
			for _, key := range keys {
				if _, ok := m[key].(string); !ok {
					return fmt.Errorf("%s.%s: invalid input, expected string", path, key)
				}
			}
		}
		return nil
	}
	if err := check(raw["mcpServers"], "mcpServers[]", []string{"name", "url"}, nil); err != nil {
		return err
	}
	if container, ok := raw["container"].(map[string]interface{}); ok {
		if err := check(container["skills"], "container.skills[]", []string{"skillId"}, func(m map[string]interface{}) bool {
			return m["type"] == "anthropic"
		}); err != nil {
			return err
		}
	}
	return check(raw["fallbacks"], "fallbacks[]", []string{"model"}, nil)
}

// validateAnthropicCallOptions performs light structural validation of the
// decoded overlay, matching the zod enum/discriminator checks in
// anthropicLanguageModelOptions where practical in Go's weaker type system.
func validateAnthropicCallOptions(o *ModelOptions) error {
	if o.Thinking != nil {
		switch o.Thinking.Type {
		case "", ThinkingTypeAdaptive, ThinkingTypeEnabled, ThinkingTypeDisabled, ThinkingTypeBetweenTools:
		default:
			return fmt.Errorf("thinking.type: invalid value %q", o.Thinking.Type)
		}
	}
	if o.Thinking != nil {
		// zod: the second union branch (no type) requires blockBinding.
		if o.Thinking.Type == "" && o.Thinking.BlockBinding == nil {
			return fmt.Errorf("thinking: invalid input")
		}
		// zod strips the keys a thinking type does not declare: display
		// belongs to adaptive, blockBinding to adaptive and the typeless
		// binding-only form; other types drop them unchecked.
		if o.Thinking.Type == ThinkingTypeAdaptive {
			switch o.Thinking.Display {
			case "", ThinkingDisplayOmitted, ThinkingDisplaySummarized, ThinkingDisplayUpdates:
			default:
				return fmt.Errorf("thinking.display: invalid value %q", o.Thinking.Display)
			}
		}
		if thinkingTakesBlockBinding(o.Thinking.Type) {
			if bb := o.Thinking.BlockBinding; bb != nil && bb.PrefixMismatchBehavior != "error" && bb.PrefixMismatchBehavior != "drop_block" {
				return fmt.Errorf("thinking.blockBinding.prefixMismatchBehavior: invalid value %q", bb.PrefixMismatchBehavior)
			}
		}
	}
	if cc := o.CacheControl; cc != nil {
		if cc.Type != "ephemeral" {
			return fmt.Errorf("cacheControl.type: invalid value %q", cc.Type)
		}
		if cc.TTL != "" && cc.TTL != "5m" && cc.TTL != "1h" {
			return fmt.Errorf("cacheControl.ttl: invalid value %q", cc.TTL)
		}
	}
	if o.TaskBudget != nil && o.TaskBudget.Remaining != nil && *o.TaskBudget.Remaining < 0 {
		return fmt.Errorf("taskBudget.remaining: must be >= 0, got %d", *o.TaskBudget.Remaining)
	}
	if o.Effort != "" {
		switch o.Effort {
		case EffortLow, EffortMedium, EffortHigh, EffortXHigh, EffortMax:
		default:
			return fmt.Errorf("effort: invalid value %q", o.Effort)
		}
	}
	if o.Speed != "" {
		switch o.Speed {
		case SpeedFast, SpeedStandard:
		default:
			return fmt.Errorf("speed: invalid value %q", o.Speed)
		}
	}
	if o.ServiceTier != "" && o.ServiceTier != "auto" && o.ServiceTier != "standard_only" && o.ServiceTier != "standard" && o.ServiceTier != "priority" {
		return fmt.Errorf("serviceTier: invalid value %q", o.ServiceTier)
	}
	if th := o.Thread; th != nil {
		switch th.Type {
		case "create":
			// zod strips previousMessageId from the create shape.
			th.PreviousMessageID = ""
		case "continue":
			if th.PreviousMessageID == "" {
				return fmt.Errorf("thread.previousMessageId: too small: expected string to have >=1 characters")
			}
		default:
			return fmt.Errorf("thread.type: invalid value %q, expected \"create\" or \"continue\"", th.Type)
		}
	}
	if o.InferenceGeo != "" && o.InferenceGeo != "us" && o.InferenceGeo != "global" {
		return fmt.Errorf("inferenceGeo: invalid value %q", o.InferenceGeo)
	}
	if o.StructuredOutputMode != "" {
		switch o.StructuredOutputMode {
		case StructuredOutputAuto, StructuredOutputFormat, StructuredOutputJSONTool:
		default:
			return fmt.Errorf("structuredOutputMode: invalid value %q", o.StructuredOutputMode)
		}
	}
	if o.TaskBudget != nil {
		if o.TaskBudget.Type != "tokens" {
			return fmt.Errorf("taskBudget.type: invalid value %q", o.TaskBudget.Type)
		}
		if o.TaskBudget.Total < 20000 {
			return fmt.Errorf("taskBudget.total: must be >= 20000, got %d", o.TaskBudget.Total)
		}
	}
	for _, sg := range o.Safeguards {
		if sg.Type != "dangerous_tool_use" {
			return fmt.Errorf("safeguards[].type: invalid value %q", sg.Type)
		}
	}
	if o.Compaction != nil && o.Compaction.Type != "summarize" {
		return fmt.Errorf("compaction.type: invalid value %q", o.Compaction.Type)
	}
	for _, s := range o.MCPServers {
		if s.Type != "url" {
			return fmt.Errorf("mcpServers[].type: invalid value %q", s.Type)
		}
	}
	if o.Container != nil {
		for _, sk := range o.Container.Skills {
			if sk.Type != "anthropic" && sk.Type != "custom" {
				return fmt.Errorf("container.skills[].type: invalid value %q", sk.Type)
			}
			if sk.Type == "custom" && sk.ProviderReference == nil {
				return fmt.Errorf("container.skills[].providerReference: required")
			}
		}
	}
	for _, fb := range o.Fallbacks {
		if fb.Speed != "" && fb.Speed != SpeedFast && fb.Speed != SpeedStandard {
			return fmt.Errorf("fallbacks[].speed: invalid value %q", fb.Speed)
		}
	}
	return nil
}

// thinkingTakesBlockBinding reports a thinking type whose zod shape declares
// blockBinding (TS anthropicLanguageModelOptions: adaptive, and the typeless
// binding-only form); enabled, disabled and between_tools strip it.
func thinkingTakesBlockBinding(t ThinkingType) bool {
	return t == ThinkingTypeAdaptive || t == ""
}

// applyModelOptionsOverlay copies every field the caller actually provided in
// overlay onto dst, leaving fields dst already has untouched when overlay
// left them unset. This implements the "call wins field-by-field" merge:
// dst starts as either the construction-time defaults or the
// already-applied canonical overlay, and overlay is either the canonical or
// custom per-call parse result.
//
// "Provided" is detected via each field's own zero value (nil for pointers
// and slices, "" for strings), which works because ModelOptions already
// treats the zero value as "unset" throughout request.go — with one
// intentional exception: Fallbacks/FallbacksDefault, where an explicit empty
// per-call `fallbacks: []` is indistinguishable from "not provided" and
// therefore never clears a construction-time default (matches TS, which
// also only forwards fallbacks when non-empty or "default").
func applyModelOptionsOverlay(dst *ModelOptions, overlay *ModelOptions) {
	if overlay == nil {
		return
	}
	if overlay.ContextManagement != nil {
		dst.ContextManagement = overlay.ContextManagement
	}
	if overlay.Compaction != nil {
		dst.Compaction = overlay.Compaction
	}
	if overlay.Thinking != nil {
		dst.Thinking = overlay.Thinking
	}
	if overlay.Speed != "" {
		dst.Speed = overlay.Speed
	}
	if overlay.CacheControl != nil {
		dst.CacheControl = overlay.CacheControl
	}
	// AutomaticCaching is a plain bool (not *bool, unlike ToolStreaming /
	// DisableParallelToolUse / SendReasoning), so a per-call `false` cannot
	// be distinguished from "not provided" here; only a per-call `true` can
	// meaningfully override. This mirrors FallbacksDefault below, the
	// struct's other plain-bool shorthand.
	if overlay.AutomaticCaching {
		dst.AutomaticCaching = true
	}
	if overlay.ContainerID != "" {
		dst.ContainerID = overlay.ContainerID
	}
	if overlay.Effort != "" {
		dst.Effort = overlay.Effort
	}
	if overlay.TaskBudget != nil {
		dst.TaskBudget = overlay.TaskBudget
	}
	if overlay.InferenceGeo != "" {
		dst.InferenceGeo = overlay.InferenceGeo
	}
	if overlay.FallbacksDefault {
		dst.FallbacksDefault = true
		dst.Fallbacks = nil
	} else if len(overlay.Fallbacks) > 0 {
		dst.Fallbacks = overlay.Fallbacks
		dst.FallbacksDefault = false
	}
	if overlay.ServiceTier != "" {
		dst.ServiceTier = overlay.ServiceTier
	}
	if len(overlay.AnthropicBeta) > 0 {
		dst.AnthropicBeta = overlay.AnthropicBeta
	}
	if len(overlay.Safeguards) > 0 {
		dst.Safeguards = overlay.Safeguards
	}
	if overlay.ToolStreaming != nil {
		dst.ToolStreaming = overlay.ToolStreaming
	}
	if overlay.DisableParallelToolUse != nil {
		dst.DisableParallelToolUse = overlay.DisableParallelToolUse
	}
	if len(overlay.MCPServers) > 0 {
		dst.MCPServers = overlay.MCPServers
	}
	if overlay.Container != nil {
		dst.Container = overlay.Container
	}
	if overlay.StructuredOutputMode != "" {
		dst.StructuredOutputMode = overlay.StructuredOutputMode
	}
	if overlay.SendReasoning != nil {
		dst.SendReasoning = overlay.SendReasoning
	}
	if overlay.Thread != nil {
		dst.Thread = overlay.Thread
	}
	if overlay.IncludePings != nil {
		dst.IncludePings = overlay.IncludePings
	}
	if overlay.MidConversationSystemMessages != nil {
		dst.MidConversationSystemMessages = overlay.MidConversationSystemMessages
	}
	if overlay.Metadata != nil {
		dst.Metadata = overlay.Metadata
	}
}

// rejectNestedAnthropicNulls applies the zod `.optional()` rule to the nested
// objects of anthropicLanguageModelOptions: a declared optional key that is
// present with a null value fails (only absent is unset), and so does a null
// array element or item. Keys a union branch does not declare are stripped by
// zod and not checked. mcpServers[].authorizationToken and toolConfiguration
// are `.nullish()` and accept null.
func rejectNestedAnthropicNulls(raw map[string]interface{}) error {
	nullKey := func(path string, m map[string]interface{}, keys ...string) error {
		for _, k := range keys {
			if v, ok := m[k]; ok && v == nil {
				return fmt.Errorf("%s.%s: invalid input, received null", path, k)
			}
		}
		return nil
	}
	// items walks a present array: a null item fails, an object item is passed
	// to fn.
	items := func(path string, v interface{}, fn func(path string, m map[string]interface{}) error) error {
		list, ok := v.([]interface{})
		if !ok {
			return nil
		}
		for i, item := range list {
			p := fmt.Sprintf("%s[%d]", path, i)
			if item == nil {
				return fmt.Errorf("%s: invalid input, received null", p)
			}
			if m, ok := item.(map[string]interface{}); ok && fn != nil {
				if err := fn(p, m); err != nil {
					return err
				}
			}
		}
		return nil
	}
	// typedValue checks a present `{type: <literal>, value: z.number()}` object
	// of contextManagement: the type is required and one of the literals, and
	// value is required and not null. A non-object is left to the decoder.
	typedValue := func(path string, v interface{}, types ...string) error {
		m, ok := v.(map[string]interface{})
		if !ok {
			return nil
		}
		t, isString := m["type"].(string)
		if !isString {
			return fmt.Errorf("%s.type: invalid input, expected one of %v", path, types)
		}
		known := false
		for _, want := range types {
			known = known || t == want
		}
		if !known {
			return fmt.Errorf("%s.type: invalid value %q, expected one of %v", path, t, types)
		}
		if val, present := m["value"]; !present || val == nil {
			return fmt.Errorf("%s.value: invalid input, expected number", path)
		}
		return nil
	}
	if m, ok := raw["thinking"].(map[string]interface{}); ok {
		switch m["type"] {
		case "adaptive":
			if err := nullKey("thinking", m, "display", "blockBinding"); err != nil {
				return err
			}
		case "enabled":
			if err := nullKey("thinking", m, "budgetTokens"); err != nil {
				return err
			}
		case nil:
			// The binding-only branch declares `type: z.never().optional()`:
			// absent passes, an explicit null fails.
			if err := nullKey("thinking", m, "type", "blockBinding"); err != nil {
				return err
			}
		}
	}
	if m, ok := raw["cacheControl"].(map[string]interface{}); ok {
		if err := nullKey("cacheControl", m, "ttl"); err != nil {
			return err
		}
	}
	if m, ok := raw["metadata"].(map[string]interface{}); ok {
		if err := nullKey("metadata", m, "userId"); err != nil {
			return err
		}
	}
	if m, ok := raw["container"].(map[string]interface{}); ok {
		if err := nullKey("container", m, "id", "skills"); err != nil {
			return err
		}
		err := items("container.skills", m["skills"], func(p string, skill map[string]interface{}) error {
			if err := nullKey(p, skill, "version"); err != nil {
				return err
			}
			if ref, ok := skill["providerReference"].(map[string]interface{}); ok && skill["type"] == "custom" {
				for k, v := range ref {
					if v == nil {
						return fmt.Errorf("%s.providerReference.%s: invalid input, received null", p, k)
					}
				}
			}
			return nil
		})
		if err != nil {
			return err
		}
	}
	if m, ok := raw["taskBudget"].(map[string]interface{}); ok {
		if err := nullKey("taskBudget", m, "remaining"); err != nil {
			return err
		}
	}
	if err := items("fallbacks", raw["fallbacks"], func(p string, m map[string]interface{}) error {
		return nullKey(p, m, "max_tokens", "thinking", "output_config", "speed")
	}); err != nil {
		return err
	}
	if err := items("anthropicBeta", raw["anthropicBeta"], nil); err != nil {
		return err
	}
	if err := items("safeguards", raw["safeguards"], func(p string, m map[string]interface{}) error {
		return nullKey(p, m, "classifierContext")
	}); err != nil {
		return err
	}
	if m, ok := raw["compaction"].(map[string]interface{}); ok {
		if err := nullKey("compaction", m, "instructions"); err != nil {
			return err
		}
	}
	if err := items("mcpServers", raw["mcpServers"], func(p string, server map[string]interface{}) error {
		if tc, ok := server["toolConfiguration"].(map[string]interface{}); ok {
			// A key the option does not know (allowed_tools, disabledTools)
			// would be dropped, leaving the server unrestricted: refuse it
			// (round 116; the TS zod object strips unknown keys).
			for key := range tc {
				if key != "allowedTools" && key != "enabled" {
					return fmt.Errorf("%s.toolConfiguration.%s: unrecognized key (use allowedTools or enabled)", p, key)
				}
			}
			return items(p+".toolConfiguration.allowedTools", tc["allowedTools"], nil)
		}
		return nil
	}); err != nil {
		return err
	}
	if m, ok := raw["contextManagement"].(map[string]interface{}); ok {
		// edits is required (z.array(...), not optional): absent is as wrong as null
		if v, present := m["edits"]; !present || v == nil {
			return fmt.Errorf("contextManagement.edits: invalid input, received %s", map[bool]string{true: "null", false: "undefined"}[present])
		}
		return items("contextManagement.edits", m["edits"], func(p string, edit map[string]interface{}) error {
			switch edit["type"] {
			case "clear_tool_uses_20250919":
				if err := nullKey(p, edit, "trigger", "keep", "clearAtLeast", "clearToolInputs", "excludeTools"); err != nil {
					return err
				}
				if err := typedValue(p+".trigger", edit["trigger"], "input_tokens", "tool_uses"); err != nil {
					return err
				}
				if err := typedValue(p+".keep", edit["keep"], "tool_uses"); err != nil {
					return err
				}
				if err := typedValue(p+".clearAtLeast", edit["clearAtLeast"], "input_tokens"); err != nil {
					return err
				}
				return items(p+".excludeTools", edit["excludeTools"], nil)
			case "clear_thinking_20251015":
				if err := nullKey(p, edit, "keep"); err != nil {
					return err
				}
				if _, isString := edit["keep"].(string); isString {
					return nil
				}
				return typedValue(p+".keep", edit["keep"], "thinking_turns")
			case "compact_20260112":
				if err := nullKey(p, edit, "trigger", "pauseAfterCompaction", "instructions"); err != nil {
					return err
				}
				return typedValue(p+".trigger", edit["trigger"], "input_tokens")
			}
			return nil
		})
	}
	return nil
}
