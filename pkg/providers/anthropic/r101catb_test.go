package anthropic

import "testing"

// zod `.optional()` rejects null at every nesting level: a declared key present
// with null (or a null array item) fails, a nullish key accepts it.
func TestR101catbNestedNullOptionsRejected(t *testing.T) {
	type M = map[string]interface{}
	type L = []interface{}
	cases := map[string]M{
		"thinking.budgetTokens": {"thinking": M{"type": "enabled", "budgetTokens": nil}},
		"thinking.display":      {"thinking": M{"type": "adaptive", "display": nil}},
		"thinking.blockBinding": {"thinking": M{"type": "adaptive", "blockBinding": nil}},
		"thinking.bb.prefix":    {"thinking": M{"type": "adaptive", "blockBinding": M{"prefixMismatchBehavior": nil}}},
		"cacheControl.ttl":      {"cacheControl": M{"type": "ephemeral", "ttl": nil}},
		"cacheControl.type":     {"cacheControl": M{"type": nil}},
		"metadata.userId":       {"metadata": M{"userId": nil}},
		"container.id":          {"container": M{"id": nil}},
		"container.skills":      {"container": M{"skills": nil}},
		"skill.version":         {"container": M{"skills": L{M{"type": "anthropic", "skillId": "a", "version": nil}}}},
		"skill.custom.version":  {"container": M{"skills": L{M{"type": "custom", "providerReference": M{"a": "b"}, "version": nil}}}},
		"taskBudget.remaining":  {"taskBudget": M{"type": "tokens", "total": 20000, "remaining": nil}},
		"taskBudget.total":      {"taskBudget": M{"type": "tokens", "total": nil}},
		"taskBudget.type":       {"taskBudget": M{"type": nil, "total": 20000}},
		"fallback.max_tokens":   {"fallbacks": L{M{"model": "x", "max_tokens": nil}}},
		"fallback.thinking":     {"fallbacks": L{M{"model": "x", "thinking": nil}}},
		"fallback.speed":        {"fallbacks": L{M{"model": "x", "speed": nil}}},
		"fallback.item nil":     {"fallbacks": L{nil}},
		"safeguards.ctx":        {"safeguards": L{M{"type": "dangerous_tool_use", "classifierContext": nil}}},
		"compaction.instr":      {"compaction": M{"type": "summarize", "instructions": nil}},
		"ctx.edit.trigger":      {"contextManagement": M{"edits": L{M{"type": "clear_tool_uses_20250919", "trigger": nil}}}},
		"ctx.edit.keep":         {"contextManagement": M{"edits": L{M{"type": "clear_tool_uses_20250919", "keep": nil}}}},
		"ctx.edit.clearToolIn":  {"contextManagement": M{"edits": L{M{"type": "clear_tool_uses_20250919", "clearToolInputs": nil}}}},
		"ctx.edit.exclude":      {"contextManagement": M{"edits": L{M{"type": "clear_tool_uses_20250919", "excludeTools": nil}}}},
		"ctx.edit.exclude[nil]": {"contextManagement": M{"edits": L{M{"type": "clear_tool_uses_20250919", "excludeTools": L{nil}}}}},
		"ctx.think.keep":        {"contextManagement": M{"edits": L{M{"type": "clear_thinking_20251015", "keep": nil}}}},
		"ctx.compact.trigger":   {"contextManagement": M{"edits": L{M{"type": "compact_20260112", "trigger": nil}}}},
		"ctx.compact.pause":     {"contextManagement": M{"edits": L{M{"type": "compact_20260112", "pauseAfterCompaction": nil}}}},
		"ctx.compact.instr":     {"contextManagement": M{"edits": L{M{"type": "compact_20260112", "instructions": nil}}}},
		"ctx.edits nil":         {"contextManagement": M{"edits": nil}},
		"ctx.edit nil item":     {"contextManagement": M{"edits": L{nil}}},
		"beta[nil]":             {"anthropicBeta": L{nil}},
		"mcp.item nil":          {"mcpServers": L{nil}},
		"mcp.name nil":          {"mcpServers": L{M{"type": "url", "name": nil, "url": "u"}}},
		"thread.prev nil":       {"thread": M{"type": "continue", "previousMessageId": nil}},
		"thread.type nil":       {"thread": M{"type": nil}},
		"safeguards item nil":   {"safeguards": L{nil}},
	}
	for name, raw := range cases {
		_, err := decodeAnthropicCallOptions(raw)
		if err == nil {
			t.Errorf("%s: null accepted", name)
		}
	}
	for name, raw := range map[string]M{
		"mcp nullish":      {"mcpServers": L{M{"type": "url", "name": "n", "url": "u", "authorizationToken": nil, "toolConfiguration": nil}}},
		"mcp tool config":  {"mcpServers": L{M{"type": "url", "name": "n", "url": "u", "toolConfiguration": M{"enabled": nil, "allowedTools": nil}}}},
		"stripped keys":    {"thinking": M{"type": "disabled", "budgetTokens": nil, "display": nil}},
		"stripped edit":    {"contextManagement": M{"edits": L{M{"type": "clear_thinking_20251015", "excludeTools": nil}}}},
		"absent":           {"thinking": M{"type": "enabled"}, "metadata": M{}, "container": M{}},
		"typeless binding": {"thinking": M{"blockBinding": M{"prefixMismatchBehavior": "error"}}},
	} {
		if _, err := decodeAnthropicCallOptions(raw); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
