package bedrock

import (
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	"github.com/digitallysavvy/go-ai/pkg/providers/bedrock/internal/modelcatalog"
)

// TS da02251aa0 / ruling 13: the chat model asks the Anthropic provider for
// the model a Claude row extends instead of for the Bedrock ID, and "no
// behavior change" means the capabilities are the same either way, for every
// listed Claude ID.
func TestR100provaListedClaudeCapabilitiesMatchTheBedrockID(t *testing.T) {
	var ids []string
	for id := range modelcatalog.ListedLanguageModelIDs() {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	claudeRows := 0
	for _, id := range ids {
		cfg := modelcatalog.LanguageModel(id)
		if cfg.Claude != modelcatalog.ClaudeYes {
			continue
		}
		claudeRows++
		if got, want := anthropic.GetModelCapabilities(cfg.AnthropicModelID), anthropic.GetModelCapabilities(id); got != want {
			t.Errorf("%s: capabilities of %s = %+v, of the Bedrock ID %+v", id, cfg.AnthropicModelID, got, want)
		}
	}
	if claudeRows < 50 {
		t.Fatalf("checked %d Claude rows, want at least 50", claudeRows)
	}
}

// TS da02251aa0 reasoningEffortMaps: one cell picks both the request field and
// the effort map. An ID that merely contains 'openai.gpt-oss-' later is an
// OpenAI model that sends reasoning.effort, so its efforts are not capped at
// high (the earlier includes() check picked the gpt-oss map for it).
func TestR100provaReasoningEffortMapFollowsTheRowField(t *testing.T) {
	var w []types.Warning
	rc := resolveBedrockReasoningConfig(ptrLevel(types.ReasoningMax), nil, false, "openai.gpt-5-openai.gpt-oss-x", &w)
	if rc == nil || rc.MaxReasoningEffort != "max" || len(w) != 0 {
		t.Fatalf("rc = %#v w = %#v", rc, w)
	}
	if got := modelcatalog.LanguageModel("openai.gpt-5-openai.gpt-oss-x").ReasoningEffort; got != modelcatalog.EffortReasoningDotEffort {
		t.Fatalf("reasoningEffort = %s", got)
	}
}

// TS da02251aa0: a Claude row declares no Converse restriction, so an ID that
// names Claude and also contains 'mistral.' is not a Mistral model.
func TestR100provaClaudeRowIsNotMistral(t *testing.T) {
	if isMistralModel("anthropic.mistral.claude-opus-4-5-20251101-v1:0") {
		t.Error("a Claude ID with mistral. was treated as Mistral")
	}
	for _, id := range []string{"mistral.mistral-large-2402-v1:0", "us.mistral.pixtral-large-2502-v1:0", "custom.mistral.model"} {
		if !isMistralModel(id) {
			t.Errorf("isMistralModel(%q) = false", id)
		}
	}
}

// Ruling 13: the predicates answer for an unknown model ID like they did
// before the matrix.
func TestR100provaUnknownModelIDPredicates(t *testing.T) {
	budget := 1024
	for _, c := range []struct {
		id                   string
		family               string
		budget               *int
		anthropic            bool
		strict, nativeOutput bool
	}{
		{"acme.unknown-model-v1", "", nil, false, true, true},
		{"acme.unknown-model-v1", "anthropic", nil, true, true, true},
		{"arn:aws:bedrock:us-east-1:1:application-inference-profile/p", "", &budget, true, true, true},
		{"arn:aws:bedrock:us-east-1:1:application-inference-profile/p", "", nil, false, true, true},
		{"eu.anthropic.claude-opus-4-8-20260101-v1:0", "", nil, true, false, false},
		{"eu.anthropic.claude-sonnet-4-6-20260101-v1:0", "", nil, true, true, false},
		{"eu.anthropic.claude-sonnet-4-5-20260101-v1:0", "", nil, true, true, true},
		{"us.anthropic.claude-newmodel-9", "", nil, true, false, false},
	} {
		if got := isAnthropicModelID(c.id, c.family, c.budget); got != c.anthropic {
			t.Errorf("isAnthropicModelID(%q, %q, %v) = %v", c.id, c.family, c.budget, got)
		}
		if got := bedrockSupportsStrictTools(c.id); got != c.strict {
			t.Errorf("bedrockSupportsStrictTools(%q) = %v", c.id, got)
		}
		if got := bedrockSupportsNativeStructuredOutput(c.id); got != c.nativeOutput {
			t.Errorf("bedrockSupportsNativeStructuredOutput(%q) = %v", c.id, got)
		}
	}
}
