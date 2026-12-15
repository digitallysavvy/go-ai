//go:build tsportred

package ai

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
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
