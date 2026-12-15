//go:build tsportred

package ai

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Findings (low): Go's validation error names the part, not the failing leaf
// (text, citations[0].source) and lists one issue per message where TS lists
// every issue of the first invalid message. Run with -tags tsportred.
func TestTSPortCore12_ValidateIssuePathsRed(t *testing.T) {
	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid messages and parts > should only report the issues of the schema for the part type
	t.Run("should only report the issues of the schema for the part type", func(t *testing.T) {
		issues := r100stream3Issues(t, `[{"id":"1","role":"user","parts":[{"type":"text"}]}]`)
		// TS: one issue, path [0, 'parts', 0, 'text'].
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].text: "), issues)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1, issues)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid messages and parts > should stop at the first invalid message
	t.Run("should stop at the first invalid message", func(t *testing.T) {
		issues := r100stream3Issues(t, `[{"id":"1","role":"user","parts":[{"type":"text","text":"valid"}]},{},{}]`)
		// TS: the issues of the first invalid message only: [1,id], [1,role], [1,parts].
		for _, path := range []string{"[1].id: ", "[1].role: ", "[1].parts: "} {
			assert.Contains(t, issues, path)
		}
		assert.NotContains(t, issues, "[2]")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid messages and parts > should stop at the first invalid citation
	t.Run("should stop at the first invalid citation", func(t *testing.T) {
		issues := r100stream3Issues(t, `[{"id":"1","role":"assistant","parts":[{"type":"text","text":"valid","citations":[{},{}]}]}]`)
		// TS: one issue, path [0, 'parts', 0, 'citations', 0, 'source'].
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].citations[0].source: "), issues)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1, issues)
	})
}

// Findings (low): Go rejects a non-finite number (1e999) anywhere in the messages as
// one path-less issue, and fails on one inside an unknown property that TS
// ignores. TS reports the path of the invalid value.
// TS builds the non-finite number with JSON.parse('1e999') (Infinity); Go's
// nearest input is the JSON text 1e999 (json.Number) in the message values,
// which only becomes a float64 inside the product code. The TS inline
// snapshot of the Zod issue JSON ("code": "custom") is not asserted; the
// issue path and the message text are.
func TestTSPortCore12_ValidateInvalidJSONValuesInMetadata(t *testing.T) {
	inf := json.Number("1e999") // TS: JSON.parse('1e999') is Infinity
	nest := func(v interface{}, depth int) interface{} {
		for i := 0; i < depth; i++ {
			v = []interface{}{v}
		}
		return v
	}
	text := func(extra map[string]interface{}) map[string]interface{} {
		p := map[string]interface{}{"type": "text", "text": "Hello"}
		for k, v := range extra {
			p[k] = v
		}
		return p
	}
	obj := func(kv ...interface{}) map[string]interface{} {
		m := map[string]interface{}{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i].(string)] = kv[i+1]
		}
		return m
	}

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid JSON values in metadata > should report an invalid JSON value in provider metadata
	t.Run("should report an invalid JSON value in provider metadata", func(t *testing.T) {
		_, issues := tsPC12ValidateIssues(t, tsPC12ValidateMessages("user", text(obj("providerMetadata", obj("provider", obj("key", []interface{}{inf}))))))
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].providerMetadata.provider.key[0]: "), issues)
		assert.Contains(t, issues, "Invalid JSON value. Expected null, a string, a finite number, a boolean, an array, or an object.")
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid JSON values in metadata > should report a single issue for a deeply nested invalid JSON value
	t.Run("should report a single issue for a deeply nested invalid JSON value", func(t *testing.T) {
		result, issues := tsPC12ValidateIssues(t, tsPC12ValidateMessages("user", text(obj("providerMetadata", obj("provider", obj("key", nest(inf, 300)))))))
		want := "[0].parts[0].providerMetadata.provider.key" + strings.Repeat("[0]", 300) + ": "
		assert.True(t, strings.HasPrefix(issues, want), "issue path differs: %.120s", issues)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1)
		assert.Less(t, len(result.Error.Error()), 10_000)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid JSON values in metadata > should report a single issue for many invalid JSON values
	t.Run("should report a single issue for many invalid JSON values", func(t *testing.T) {
		many := make([]interface{}, 1000)
		for i := range many {
			many[i] = inf
		}
		messages := tsPC12ValidateMessages("assistant", obj("type", "tool-foo", "toolCallId", "1", "state", "input-available", "input", obj(),
			"callProviderMetadata", obj("provider", obj("key", nest(many, 100)))))
		result, issues := tsPC12ValidateIssues(t, messages)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1)
		// TS bounds the error by JSON.stringify(messages).length + 5000, where
		// the non-finite numbers print as null; the bound uses that text.
		nulls := make([]interface{}, 1000)
		encoded, err := json.Marshal(tsPC12ValidateMessages("assistant", obj("type", "tool-foo", "toolCallId", "1", "state", "input-available", "input", obj(),
			"callProviderMetadata", obj("provider", obj("key", nest(nulls, 100))))))
		require.NoError(t, err)
		assert.Less(t, len(result.Error.Error()), len(encoded)+5000)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid JSON values in metadata > should report an invalid JSON value in tool metadata
	t.Run("should report an invalid JSON value in tool metadata", func(t *testing.T) {
		_, issues := tsPC12ValidateIssues(t, tsPC12ValidateMessages("assistant", obj("type", "dynamic-tool", "toolName", "foo", "toolCallId", "1", "state", "input-available", "input", obj(),
			"toolMetadata", obj("key", []interface{}{[]interface{}{inf}}))))
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].toolMetadata.key[0][0]: "), issues)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid JSON values in metadata > should report an invalid JSON value in citation provider metadata
	t.Run("should report an invalid JSON value in citation provider metadata", func(t *testing.T) {
		source := obj("type", "source", "sourceType", "url", "id", "source-1", "url", "https://example.com",
			"providerMetadata", obj("provider", obj("key", []interface{}{inf})))
		_, issues := tsPC12ValidateIssues(t, tsPC12ValidateMessages("assistant", text(obj("citations", []interface{}{obj("source", source)}))))
		assert.True(t, strings.HasPrefix(issues, "[0].parts[0].citations[0].source.providerMetadata.provider.key[0]: "), issues)
		assert.Equal(t, 1, strings.Count(issues, "\n")+1)
	})

	// TS: packages/ai/src/ui/validate-ui-messages.test.ts :: validateUIMessages > invalid JSON values in metadata > should keep ignoring unknown properties with invalid JSON values
	t.Run("should keep ignoring unknown properties with invalid JSON values", func(t *testing.T) {
		source := obj("type", "source", "sourceType", "url", "id", "source-1", "url", "https://example.com")
		part := text(obj("unknown", inf, "citations", []interface{}{obj("source", source, "unknown", inf)}))
		msgs, err := ValidateUIMessages(context.Background(), ValidateUIMessagesOptions{Messages: tsPC12ValidateMessages("assistant", part)})
		require.NoError(t, err)
		require.Len(t, msgs, 1)
		raw, err := json.Marshal(msgs)
		require.NoError(t, err)
		assert.JSONEq(t, `[{"id":"1","role":"assistant","parts":[{"type":"text","text":"Hello","citations":[{"source":{"type":"source","sourceType":"url","id":"source-1","url":"https://example.com"}}]}]}]`, string(raw))
	})
}
