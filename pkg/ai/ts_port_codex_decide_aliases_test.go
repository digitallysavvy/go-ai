//nolint:staticcheck // exercises the deprecated model and provider aliases
package ai_test

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/registry"
)

func codexDecideLegacyQuestions() map[string]provider.DecisionQuestion {
	return map[string]provider.DecisionQuestion{
		"route": {Type: "choice", Instructions: "Team?", Criteria: map[string]any{"billing": nil, "support": nil}},
	}
}

func codexDecideLegacyAnswer() *provider.DecisionResult {
	return &provider.DecisionResult{Answers: map[string]provider.DecisionAnswer{"route": {Type: "choice", Choice: "billing"}}, Warnings: []types.Warning{}}
}

type codexDecideLegacyModel struct{}

func (codexDecideLegacyModel) SpecificationVersion() string     { return "v4" }
func (codexDecideLegacyModel) Provider() string                 { return "legacy" }
func (codexDecideLegacyModel) ModelID() string                  { return "legacy-model" }
func (codexDecideLegacyModel) SupportedQuestionTypes() []string { return []string{"choice"} }
func (codexDecideLegacyModel) DoEvaluate(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	return codexDecideLegacyAnswer(), nil
}

type codexDecideLegacyProvider struct {
	provider.Provider
	t *testing.T
}

func (p codexDecideLegacyProvider) EvaluationModel(modelID string) (provider.EvaluationModel, error) {
	p.t.Helper()
	if modelID != "model" {
		p.t.Errorf("resolved ID = %q, want model", modelID)
	}
	return codexDecideLegacyModel{}, nil
}

// TS: packages/ai/src/decide/deprecated-aliases.test.ts :: resolves deprecated provider factories through default, custom, and registry access
func TestCodexDecideResolvesDeprecatedFactories(t *testing.T) {
	legacy := codexDecideLegacyProvider{t: t}
	ai.SetDefaultProvider(legacy)
	t.Cleanup(func() { ai.SetDefaultProvider(nil) })
	reg := registry.NewRegistry(registry.WithSeparator("|"))
	reg.RegisterProvider("legacy", legacy)
	custom := registry.NewCustomProvider(registry.CustomProviderOptions{Fallback: legacy})
	aliases := registry.NewCustomProvider(registry.CustomProviderOptions{
		EvaluationModels: map[string]provider.EvaluationModel{"alias": codexDecideLegacyModel{}},
	})
	resolved := func(model any, err error) any {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return model
	}
	legacyModel, err := reg.ResolveEvaluationModel("legacy|model")
	if err != nil {
		t.Fatal(err)
	}
	for _, model := range []any{
		"model",
		legacyModel,
		resolved(reg.ResolveDecisionModel("legacy|model")),
		resolved(custom.(provider.EvaluationModelProvider).EvaluationModel("model")),
		resolved(custom.(provider.DecisionModelProvider).DecisionModel("model")),
		resolved(aliases.(provider.EvaluationModelProvider).EvaluationModel("alias")),
		resolved(aliases.(provider.DecisionModelProvider).DecisionModel("alias")),
	} {
		output, err := ai.ExperimentalDecide(t.Context(), ai.DecideOptions{Model: model, State: "message", Questions: codexDecideLegacyQuestions()})
		if err != nil || !reflect.DeepEqual(output.Answers, codexDecideLegacyAnswer().Answers) {
			t.Errorf("%T: expected billing choice, got %#v, %v", model, output, err)
		}
	}
	direct, err := legacyModel.DoEvaluate(t.Context(), provider.DecisionCallOptions{
		State: []provider.DecisionStatePart{provider.DecisionTextPart("message")}, Questions: codexDecideLegacyQuestions(),
	})
	if err != nil || !reflect.DeepEqual(direct.Answers, codexDecideLegacyAnswer().Answers) {
		t.Errorf("direct evaluation: expected billing choice, got %#v, %v", direct, err)
	}
}

type codexDecideCurrentModel struct{ codexDecideLegacyModel }

func (*codexDecideCurrentModel) DoDecide(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	return codexDecideLegacyAnswer(), nil
}

type codexDecideDualProvider struct {
	model      provider.DecisionModel
	deprecated int
}

func (p *codexDecideDualProvider) DecisionModel(string) (provider.DecisionModel, error) {
	return p.model, nil
}

func (p *codexDecideDualProvider) EvaluationModel(string) (provider.EvaluationModel, error) {
	p.deprecated++
	return codexDecideLegacyModel{}, nil
}

// TS: packages/ai/src/decide/deprecated-aliases.test.ts :: prefers new model maps and factories and supports direct deprecated model calls
func TestCodexDecidePrefersCurrentFactories(t *testing.T) {
	model := &codexDecideCurrentModel{}
	custom := registry.NewCustomProvider(registry.CustomProviderOptions{
		DecisionModels:   map[string]provider.DecisionModel{"alias": model},
		EvaluationModels: map[string]provider.EvaluationModel{"alias": codexDecideLegacyModel{}},
	})
	current, err := custom.(provider.DecisionModelProvider).DecisionModel("alias")
	if err != nil || current != model {
		t.Fatalf("expected exact registered decision model, got %#v, %v", current, err)
	}
	deprecated, err := custom.(provider.EvaluationModelProvider).EvaluationModel("alias")
	if err != nil {
		t.Fatal(err)
	}
	direct, err := deprecated.DoEvaluate(t.Context(), provider.DecisionCallOptions{
		State: []provider.DecisionStatePart{provider.DecisionTextPart("message")}, Questions: codexDecideLegacyQuestions(),
	})
	if err != nil || !reflect.DeepEqual(direct.Answers, codexDecideLegacyAnswer().Answers) {
		t.Errorf("direct evaluation: expected billing choice, got %#v, %v", direct, err)
	}
	p := &codexDecideDualProvider{model: model}
	ai.SetDefaultProvider(p)
	t.Cleanup(func() { ai.SetDefaultProvider(nil) })
	if _, err := ai.ExperimentalEvaluate(t.Context(), ai.EvaluateOptions{Model: "model", State: "message", Questions: codexDecideLegacyQuestions()}); err != nil {
		t.Fatal(err)
	}
	if p.deprecated != 0 {
		t.Errorf("deprecated factory called %d times", p.deprecated)
	}
}
