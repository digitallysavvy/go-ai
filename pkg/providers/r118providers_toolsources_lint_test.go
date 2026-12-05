package providers_test

// Round 118 lint: the tool sources a provider's wire code reads must be the set the
// tool choice check reads. The only prompt-carried tool source in non-test code is
// the Anthropic inline tools (tool changes by value); a file that reads it must pass
// the same list to ValidateToolChoiceType, and no other provider file may read it
// (a new prompt-carried source needs an allow-list row with its check).

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestR118providersToolSourcesMatchTheCheck(t *testing.T) {
	sources := []string{"AnthropicInlineTools(", "FindAdditionalToolDefinition(", "toolChanges\""}
	allowed := map[string]string{
		"anthropic/request.go":                 "validates nameTools (inline + declared)",
		"openai/responses_language_model.go":   "additionalTools entries resolve to REGISTERED tools (opts.Tools), the list the check reads",
		"openai/responses/additional_tools.go": "definition; resolves against the registered tools",
		"openai/responses/convert.go":          "resolves against the registered tools",
	}
	err := filepath.Walk(".", func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "testdata") {
			return err
		}
		b, rerr := os.ReadFile(path)
		if rerr != nil {
			return rerr
		}
		for _, s := range sources {
			if strings.Contains(string(b), s) {
				if _, ok := allowed[filepath.ToSlash(path)]; !ok {
					t.Errorf("%s reads the prompt-carried tool source %q: add it to this lint with the reason its tool choice check reads the same set", path, s)
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile("anthropic/request.go")
	if !strings.Contains(string(b), "ValidateToolChoiceType(nameTools") {
		t.Error("anthropic/request.go must validate the tool choice against nameTools (inline + declared tools)")
	}
}
