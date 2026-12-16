package providers_test

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/tsfixture"
)

// runRecordedWire replays ONE recorded TS test (testdata/tswire/<pkg>.jsonl.gz,
// the requests and the full result the TS model produced, recorded from the
// real TS test run) through the Go provider of the same name, with the same
// suite TestTSWire uses. It exists for TS cases whose snapshot the extracted
// case replays cannot compare (long strings, helper-built providers): the
// recording carries the TS result as data, so nothing is elided.
func runRecordedWire(t *testing.T, pkg, test string) {
	t.Helper()
	suite, ok := wireSuites[pkg]
	if !ok {
		t.Fatalf("no wire suite for %s", pkg)
	}
	file := "testdata/tswire/" + pkg + ".jsonl.gz"
	found := false
	skip := map[string]string{}
	for k, v := range suite.Skip {
		skip[k] = v
	}
	for _, w := range tsfixture.LoadWire(t, file) {
		if w.Test == test {
			found = true
			continue
		}
		skip[w.Test] = "another recorded test"
	}
	if !found {
		t.Fatalf("%s has no recorded test %q", file, test)
	}
	// The target must not be skipped by the suite's own skip rules.
	for k, why := range suite.Skip {
		if k == test || (strings.HasSuffix(k, "*") && strings.HasPrefix(test, strings.TrimSuffix(k, "*"))) || (strings.HasPrefix(k, "~") && strings.Contains(test, k[1:])) {
			t.Fatalf("the wire suite skips %q: %s", test, why)
		}
	}
	suite.Skip = skip
	tsfixture.RunWire(t, file, suite)
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doGenerate > should pass sanitized zod output schema as output_config.format
func TestTSPortAnthropicRecordedSanitizedZodOutputSchema(t *testing.T) {
	runRecordedWire(t, "anthropic", "AnthropicLanguageModel > doGenerate > should pass sanitized zod output schema as output_config.format")
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doStream > code execution 20250825 tool > should include file id list in code execution tool call result.
func TestTSPortAnthropicRecordedFileIDList(t *testing.T) {
	runRecordedWire(t, "anthropic", "AnthropicLanguageModel > doStream > code execution 20250825 tool > should include file id list in code execution tool call result.")
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doStream > code execution 20260120 tool > should stream code execution tool results without beta header
func TestTSPortAnthropicRecordedCodeExecution20260120(t *testing.T) {
	runRecordedWire(t, "anthropic", "AnthropicLanguageModel > doStream > code execution 20260120 tool > should stream code execution tool results without beta header")
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doStream > json schema response format with output format (supported model) > should stream the text output
func TestTSPortAnthropicRecordedStreamTextOutput(t *testing.T) {
	runRecordedWire(t, "anthropic", "AnthropicLanguageModel > doStream > json schema response format with output format (supported model) > should stream the text output")
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > doStream > should merge custom anthropic-beta headers without legacy fine-grained-tool-streaming beta
func TestTSPortAnthropicRecordedMergeBetaHeaders(t *testing.T) {
	runRecordedWire(t, "anthropic", "AnthropicLanguageModel > doStream > should merge custom anthropic-beta headers without legacy fine-grained-tool-streaming beta")
}

// TS: packages/anthropic/src/anthropic-language-model.test.ts :: AnthropicLanguageModel > legacy custom provider options names > reads the legacy "vertex" key when "googleVertex" is absent
func TestTSPortAnthropicRecordedLegacyVertexKeyAbsent(t *testing.T) {
	runRecordedWire(t, "anthropic", `AnthropicLanguageModel > legacy custom provider options names > reads the legacy "vertex" key when "googleVertex" is absent`)
}
