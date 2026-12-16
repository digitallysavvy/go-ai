//nolint:staticcheck // exercises the deprecated evaluation aliases on purpose
package registry

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/middleware"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Ports of packages/ai/src/registry/{decision-model,extraction-model,
// provider-registry,custom-provider}.test.ts cases that need more than the
// shared per-kind helpers.

// tsDecisionModel is a decision model whose version and behaviour a test sets.
type tsDecisionModel struct {
	version string
	qtypes  []string
	calls   int
	last    provider.DecisionCallOptions
	lastCtx context.Context
}

func (m *tsDecisionModel) SpecificationVersion() string {
	if m.version == "" {
		return "v4"
	}
	return m.version
}
func (m *tsDecisionModel) Provider() string { return "ts-decision" }
func (m *tsDecisionModel) ModelID() string  { return "ts-decision-model" }
func (m *tsDecisionModel) SupportedQuestionTypes() []string {
	if m.qtypes == nil {
		return []string{"choice", "score", "boolean", "box"}
	}
	return m.qtypes
}
func (m *tsDecisionModel) DoDecide(ctx context.Context, opts provider.DecisionCallOptions) (*provider.DecisionResult, error) {
	m.calls++
	m.last = opts
	m.lastCtx = ctx
	p, in, out := 0.9, 10, 2
	return &provider.DecisionResult{
		Answers: map[string]provider.DecisionAnswer{"flag": {Type: "boolean", Probability: &p}},
		Usage:   &provider.DecisionUsage{InputTokens: &in, OutputTokens: &out},
	}, nil
}

// tsDecisionProv is a provider with a decision factory that records the IDs.
type tsDecisionProv struct {
	*testutil.MockProvider
	model provider.DecisionModel
	err   error
	nilM  bool
	asked []string
}

func newTSDecisionProv(m provider.DecisionModel) *tsDecisionProv {
	return &tsDecisionProv{MockProvider: &testutil.MockProvider{ProviderName: "dp"}, model: m}
}

func (p *tsDecisionProv) DecisionModel(id string) (provider.DecisionModel, error) {
	p.asked = append(p.asked, id)
	if p.err != nil {
		return nil, p.err
	}
	if p.nilM {
		return nil, nil
	}
	return p.model, nil
}

// tsLegacyProv exposes only the deprecated evaluation factory plus video.
type tsLegacyProv struct {
	*testutil.MockProvider
	model provider.EvaluationModel
	video provider.VideoModelV3
	asked []string
}

func (p *tsLegacyProv) EvaluationModel(id string) (provider.EvaluationModel, error) {
	p.asked = append(p.asked, id)
	return p.model, nil
}

func (p *tsLegacyProv) VideoModel(string) (provider.VideoModelV3, error) { return p.video, nil }

// tsLangDecisionProv has a language model and a decision model (the TS
// DecisionTestProvider).
type tsLangDecisionProv struct {
	*tsDecisionProv
	language provider.LanguageModel
}

func (p *tsLangDecisionProv) LanguageModel(string) (provider.LanguageModel, error) {
	return p.language, nil
}

func decisionOf(t *testing.T, p provider.Provider) provider.DecisionModelProvider {
	t.Helper()
	dp, ok := p.(provider.DecisionModelProvider)
	if !ok {
		t.Fatalf("%T does not implement DecisionModelProvider", p)
	}
	return dp
}

func wantNoSuchModel(t *testing.T, err error, id, modelType string) {
	t.Helper()
	var target *providererrors.NoSuchModelError
	if !errors.As(err, &target) || target.ModelID != id || target.ModelType != modelType {
		t.Fatalf("err = %v (%T), want NoSuchModelError{%s, %s}", err, err, id, modelType)
	}
}

func decideOnce(opts ai.DecideOptions) (*ai.DecideResult, error) {
	if opts.State == nil {
		opts.State = "test"
	}
	if opts.Questions == nil {
		opts.Questions = map[string]provider.DecisionQuestion{"flag": {Type: "boolean", Instructions: "Yes?"}}
	}
	return ai.ExperimentalDecide(context.Background(), opts)
}

// TS: packages/ai/src/registry/decision-model.test.ts :: custom decision models > resolves an alias before consulting the fallback
func TestTSPortDecisionCustomResolvesAliasBeforeFallback(t *testing.T) {
	model := &tsDecisionModel{}
	fallback := newTSDecisionProv(&tsDecisionModel{})
	p := NewCustomProvider(CustomProviderOptions{DecisionModels: map[string]provider.DecisionModel{"alias": model}, Fallback: fallback})
	got, err := decisionOf(t, p).DecisionModel("alias")
	if err != nil || got != provider.DecisionModel(model) {
		t.Fatalf("got = %v, err = %v", got, err)
	}
	if len(fallback.asked) != 0 {
		t.Fatalf("fallback consulted: %v", fallback.asked)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: custom decision models > preserves the fallback receiver
func TestTSPortDecisionCustomPreservesFallbackReceiver(t *testing.T) {
	model := &tsDecisionModel{}
	fallback := newTSDecisionProv(model)
	p := NewCustomProvider(CustomProviderOptions{Fallback: fallback})
	got, err := decisionOf(t, p).DecisionModel("model:version")
	if err != nil || got != provider.DecisionModel(model) {
		t.Fatalf("got = %v, err = %v", got, err)
	}
	if !reflect.DeepEqual(fallback.asked, []string{"model:version"}) {
		t.Fatalf("asked = %v", fallback.asked)
	}
}

// Go has no V2/V3 provider generations to adapt; the nearest input is a
// fallback that is not a customProvider and carries the decision capability.
// The TS assertion about adapting a V2/V3 provider is therefore not made.
// TS: packages/ai/src/registry/decision-model.test.ts :: custom decision models > preserves experimental capabilities when adapting a legacy fallback
func TestTSPortDecisionCustomPreservesCapabilitiesOfLegacyFallback(t *testing.T) {
	model := &tsDecisionModel{}
	fallback := newTSDecisionProv(model)
	p := NewCustomProvider(CustomProviderOptions{Fallback: fallback})
	got, err := decisionOf(t, p).DecisionModel("model")
	if err != nil || got != provider.DecisionModel(model) {
		t.Fatalf("got = %v, err = %v", got, err)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: custom decision models > reports missing alias %s without treating inherited properties as models
func TestTSPortDecisionCustomReportsMissingAlias(t *testing.T) {
	for _, id := range []string{"missing", "toString", "constructor", "__proto__"} {
		p := NewCustomProvider(CustomProviderOptions{DecisionModels: map[string]provider.DecisionModel{"known": &tsDecisionModel{}}})
		_, err := decisionOf(t, p).DecisionModel(id)
		wantNoSuchModel(t, err, id, "decisionModel")
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: custom decision models > reports an unavailable fallback model
func TestTSPortDecisionCustomReportsUnavailableFallbackModel(t *testing.T) {
	fallback := newTSDecisionProv(nil)
	fallback.nilM = true
	p := NewCustomProvider(CustomProviderOptions{Fallback: fallback})
	_, err := decisionOf(t, p).DecisionModel("missing")
	wantNoSuchModel(t, err, "missing", "decisionModel")
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision registry > preserves model identity, receiver, and colons inside model IDs
func TestTSPortDecisionRegistryPreservesIdentityAndColonsInModelIDs(t *testing.T) {
	model := &tsDecisionModel{}
	lm := &testutil.MockLanguageModel{ModelName: "lm"}
	p := &tsLangDecisionProv{tsDecisionProv: newTSDecisionProv(model), language: lm}
	r := NewRegistry()
	r.RegisterProvider("provider", p)
	got, err := r.ResolveDecisionModel("provider:model:version")
	if err != nil || got != provider.DecisionModel(model) {
		t.Fatalf("got = %v, err = %v", got, err)
	}
	if !reflect.DeepEqual(p.asked, []string{"model:version"}) {
		t.Fatalf("asked = %v", p.asked)
	}
	gotLM, err := r.ResolveLanguageModel("provider:language")
	if err != nil || gotLM != provider.LanguageModel(lm) {
		t.Fatalf("language model = %v, err = %v", gotLM, err)
	}
}

// The TS input is a V3 provider extended with decisionModel; the nearest Go
// input is a plain provider with the capability. The V3 adaptation is not
// asserted.
// TS: packages/ai/src/registry/decision-model.test.ts :: decision registry > preserves legacy provider extensions and custom separators
func TestTSPortDecisionRegistryPreservesLegacyExtensionsAndCustomSeparators(t *testing.T) {
	model := &tsDecisionModel{}
	p := newTSDecisionProv(model)
	r := NewRegistry(WithSeparator("::"))
	r.RegisterProvider("provider", p)
	got, err := r.ResolveDecisionModel("provider::model::version")
	if err != nil || got != provider.DecisionModel(model) {
		t.Fatalf("got = %v, err = %v", got, err)
	}
	if !reflect.DeepEqual(p.asked, []string{"model::version"}) {
		t.Fatalf("asked = %v", p.asked)
	}
}

// The model returned by the deprecated factory is adapted to the decision
// contract in Go, so the check is that both resolvers reach the model (same
// provider and model ID) and the factory got "model::version". The TS V3
// provider adaptation is not asserted.
// TS: packages/ai/src/registry/decision-model.test.ts :: decision registry > preserves deprecated factories when adapting a v3 provider
func TestTSPortDecisionRegistryPreservesDeprecatedFactoriesWhenAdaptingProvider(t *testing.T) {
	p := &tsLegacyProv{MockProvider: &testutil.MockProvider{ProviderName: "lp"}, model: onlyEvaluationModel{}}
	r := NewRegistry(WithSeparator("::"))
	r.RegisterProvider("provider", p)
	dm, err := r.ResolveDecisionModel("provider::model::version")
	if err != nil || dm.ModelID() != "legacy-model" {
		t.Fatalf("decision = %v, err = %v", dm, err)
	}
	em, err := r.ResolveEvaluationModel("provider::model::version")
	if err != nil || em.ModelID() != "legacy-model" {
		t.Fatalf("evaluation = %v, err = %v", em, err)
	}
	if !reflect.DeepEqual(p.asked, []string{"model::version", "model::version"}) {
		t.Fatalf("asked = %v", p.asked)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision registry > preserves deprecated factory receivers when adapting video models
func TestTSPortDecisionRegistryPreservesDeprecatedFactoryReceiversWhenAdaptingVideoModels(t *testing.T) {
	video := registryVideoModel{}
	p := &tsLegacyProv{MockProvider: &testutil.MockProvider{ProviderName: "lp"}, model: onlyEvaluationModel{}, video: video}
	r := NewRegistry()
	r.RegisterProvider("provider", p)
	dm, err := r.ResolveDecisionModel("provider:model")
	if err != nil || dm.ModelID() != "legacy-model" {
		t.Fatalf("decision = %v, err = %v", dm, err)
	}
	em, err := r.ResolveEvaluationModel("provider:model")
	if err != nil || em.ModelID() != "legacy-model" {
		t.Fatalf("evaluation = %v, err = %v", em, err)
	}
	vm, err := r.ResolveVideoModel("provider:video")
	if err != nil || vm != provider.VideoModelV3(video) {
		t.Fatalf("video = %v, err = %v", vm, err)
	}
	if !reflect.DeepEqual(p.asked, []string{"model", "model"}) {
		t.Fatalf("asked = %v", p.asked)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision registry > identifies unknown providers with the existing marker-based error
func TestTSPortDecisionRegistryIdentifiesUnknownProvidersWithTheExistingMarkerBasedError(t *testing.T) {
	r := NewRegistry()
	r.RegisterProvider("known", &testutil.MockProvider{ProviderName: "known"})
	_, err := r.ResolveDecisionModel("missing:model")
	var nsp *NoSuchProviderError
	if !errors.As(err, &nsp) || nsp.ProviderID != "missing" || nsp.ModelType != "decisionModel" ||
		!reflect.DeepEqual(nsp.AvailableProviders, []string{"known"}) {
		t.Fatalf("err = %v (%T)", err, err)
	}
	var nsm *providererrors.NoSuchModelError
	if !errors.As(err, &nsm) {
		t.Fatalf("errors.As(*NoSuchModelError) = false for %v", err)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision registry > reports malformed IDs
func TestTSPortDecisionRegistryReportsMalformedIDs(t *testing.T) {
	_, err := NewRegistry().ResolveDecisionModel("model")
	if err == nil || !strings.Contains(err.Error(), `must be in the format "providerId:modelId"`) {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision registry > reports missing decision capabilities or models
func TestTSPortDecisionRegistryReportsMissingCapabilitiesOrModels(t *testing.T) {
	nilModel := newTSDecisionProv(nil)
	nilModel.nilM = true
	for name, p := range map[string]provider.Provider{
		"no capability": &testutil.MockProvider{ProviderName: "plain"},
		"nil model":     nilModel,
	} {
		r := NewRegistry()
		r.RegisterProvider("provider", p)
		_, err := r.ResolveDecisionModel("provider:model")
		if err == nil {
			t.Fatalf("%s: want an error", name)
		}
		wantNoSuchModel(t, err, "provider:model", "decisionModel")
	}
}

// ExperimentalDecide is the public path that resolves a decision model; the
// observable for "unchanged" is that the instance itself is called once.
// TS: packages/ai/src/registry/decision-model.test.ts :: decision model resolution > returns model instances unchanged
func TestTSPortDecisionResolutionReturnsModelInstancesUnchanged(t *testing.T) {
	model := &tsDecisionModel{}
	if _, err := decideOnce(ai.DecideOptions{Model: model}); err != nil {
		t.Fatal(err)
	}
	if model.calls != 1 {
		t.Fatalf("instance called %d times, want 1", model.calls)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision model resolution > requires an explicitly configured default provider to support decision
func TestTSPortDecisionResolutionRequiresDefaultProviderSupport(t *testing.T) {
	ai.SetDefaultProvider(&testutil.MockProvider{ProviderName: "plain"})
	t.Cleanup(func() { ai.SetDefaultProvider(nil) })
	_, err := decideOnce(ai.DecideOptions{Model: "typesafe-ai/jev"})
	if err == nil || !strings.Contains(err.Error(), "The default provider does not support decision models.") {
		t.Fatalf("err = %v", err)
	}
}

// Instances, aliases (custom provider), registries and string IDs through the
// default provider must all reject a model that is not specification v4. The
// TS default is the registry; Go's SetDefaultProvider takes a provider, so
// the custom provider is the default for the string case.
// TS: packages/ai/src/registry/decision-model.test.ts :: decision model resolution > validates versions returned by model instances, aliases, registries, and defaults
func TestTSPortDecisionResolutionValidatesVersions(t *testing.T) {
	invalid := &tsDecisionModel{version: "v3"}
	p := NewCustomProvider(CustomProviderOptions{DecisionModels: map[string]provider.DecisionModel{"invalid": invalid}})
	r := NewRegistry()
	r.RegisterProvider("provider", p)
	ai.SetDefaultProvider(p)
	t.Cleanup(func() { ai.SetDefaultProvider(nil) })
	for name, resolve := range map[string]func() error{
		"instance": func() error { _, err := decideOnce(ai.DecideOptions{Model: invalid}); return err },
		"alias":    func() error { _, err := decisionOf(t, p).DecisionModel("invalid"); return err },
		"registry": func() error { _, err := r.ResolveDecisionModel("provider:invalid"); return err },
		"default":  func() error { _, err := decideOnce(ai.DecideOptions{Model: "invalid"}); return err },
	} {
		var target *ai.UnsupportedModelVersionError
		if err := resolve(); !errors.As(err, &target) || target.Version != "v3" {
			t.Fatalf("%s: err = %v", name, err)
		}
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision model resolution > preserves errors thrown by provider factories
func TestTSPortDecisionResolutionPreservesErrorsThrownByProviderFactories(t *testing.T) {
	boom := providererrors.NewNoSuchModelError("missing", "decisionModel")
	prov := newTSDecisionProv(nil)
	prov.err = boom
	ai.SetDefaultProvider(prov)
	t.Cleanup(func() { ai.SetDefaultProvider(nil) })
	if _, err := decideOnce(ai.DecideOptions{Model: "missing"}); !errors.Is(err, error(boom)) && err != boom {
		t.Fatalf("err = %v, want the factory's error", err)
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision model resolution > reports missing models returned by the default provider
func TestTSPortDecisionResolutionReportsMissingModelsReturnedByDefaultProvider(t *testing.T) {
	prov := newTSDecisionProv(nil)
	prov.nilM = true
	ai.SetDefaultProvider(prov)
	t.Cleanup(func() { ai.SetDefaultProvider(nil) })
	_, err := decideOnce(ai.DecideOptions{Model: "missing"})
	wantNoSuchModel(t, err, "missing", "decisionModel")
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision model resolution > decides with %s model resolution and forwards options in one call
func TestTSPortDecisionResolutionDecidesAndForwardsOptionsInOneCall(t *testing.T) {
	type ctxKey struct{}
	for _, resolution := range []string{"instance", "string"} {
		model := &tsDecisionModel{}
		p := NewCustomProvider(CustomProviderOptions{DecisionModels: map[string]provider.DecisionModel{"route": model}})
		ai.SetDefaultProvider(p)
		var resolved interface{} = "route"
		if resolution == "instance" {
			r := NewRegistry()
			r.RegisterProvider("provider", p)
			m, err := r.ResolveDecisionModel("provider:route")
			if err != nil {
				t.Fatal(err)
			}
			resolved = m
		}
		ctx := context.WithValue(context.Background(), ctxKey{}, "v")
		res, err := ai.ExperimentalDecide(ctx, ai.DecideOptions{
			Model: resolved, State: map[string]interface{}{"message": "Charged twice"},
			Questions:       map[string]provider.DecisionQuestion{"flag": {Type: "boolean", Instructions: "Yes?"}},
			Headers:         map[string]string{"x-test": "header"},
			ProviderOptions: map[string]interface{}{"test": map[string]interface{}{"flag": true}},
		})
		ai.SetDefaultProvider(nil)
		if err != nil {
			t.Fatalf("%s: %v", resolution, err)
		}
		if res.Answers["flag"].Probability == nil || *res.Usage.TotalTokens != 12 {
			t.Fatalf("%s: result = %+v", resolution, res)
		}
		if model.calls != 1 || model.last.Headers["x-test"] != "header" ||
			!reflect.DeepEqual(model.last.ProviderOptions, map[string]interface{}{"test": map[string]interface{}{"flag": true}}) ||
			!reflect.DeepEqual(model.last.Questions["flag"].Type, "boolean") || model.lastCtx.Value(ctxKey{}) != "v" {
			t.Fatalf("%s: calls = %d, options = %+v", resolution, model.calls, model.last)
		}
	}
}

// TS: packages/ai/src/registry/decision-model.test.ts :: decision model resolution > rejects unsupported questions before I/O after resolving a string
func TestTSPortDecisionResolutionRejectsUnsupportedQuestionsBeforeIOAfterResolvingAString(t *testing.T) {
	model := &tsDecisionModel{qtypes: []string{"choice"}}
	ai.SetDefaultProvider(NewCustomProvider(CustomProviderOptions{DecisionModels: map[string]provider.DecisionModel{"choice": model}}))
	t.Cleanup(func() { ai.SetDefaultProvider(nil) })
	_, err := decideOnce(ai.DecideOptions{Model: "choice"})
	if !providererrors.IsDecisionUnsupportedQuestionTypeError(err) {
		t.Fatalf("err = %v (%T), want DecisionUnsupportedQuestionTypeError", err, err)
	}
	if model.calls != 0 {
		t.Fatalf("DoDecide called %d times", model.calls)
	}
}

// Extraction ports.

// TS: packages/ai/src/registry/extraction-model.test.ts :: custom extraction models > preserves extraction when adapting a legacy fallback
func TestTSPortExtractionCustomPreservesExtractionWhenAdaptingLegacyFallback(t *testing.T) {
	// Go has no V2/V3 provider generations; the nearest input is a fallback
	// carrying the extraction capability. The adaptation is not asserted.
	model := &testutil.MockExtractionModel{}
	fallback := &port2genExtractionProvider{MockProvider: &testutil.MockProvider{ProviderName: "fb"}, model: model}
	p := NewCustomProvider(CustomProviderOptions{Fallback: fallback})
	got, err := port2genExtractionOf(t, p).ExtractionModel("model")
	if err != nil || got != provider.ExtractionModel(model) {
		t.Fatalf("got = %v, err = %v", got, err)
	}
}

// TS: packages/ai/src/registry/extraction-model.test.ts :: extraction registry > preserves the receiver when adapting video models
func TestTSPortExtractionRegistryPreservesReceiverWhenAdaptingVideoModels(t *testing.T) {
	video := registryVideoModel{}
	model := &testutil.MockExtractionModel{}
	p := &extractionVideoProvider{port2genExtractionProvider: &port2genExtractionProvider{MockProvider: &testutil.MockProvider{ProviderName: "vp"}, model: model}, video: video}
	r := NewRegistry()
	r.RegisterProvider("provider", p)
	got, err := r.ResolveExtractionModel("provider:model")
	if err != nil || got != provider.ExtractionModel(model) {
		t.Fatalf("extraction = %v, err = %v", got, err)
	}
	vm, err := r.ResolveVideoModel("provider:video")
	if err != nil || vm != provider.VideoModelV3(video) {
		t.Fatalf("video = %v, err = %v", vm, err)
	}
}

type extractionVideoProvider struct {
	*port2genExtractionProvider
	video provider.VideoModelV3
}

func (p *extractionVideoProvider) VideoModel(string) (provider.VideoModelV3, error) {
	return p.video, nil
}

// provider-registry: provider names that are JS Object.prototype members.

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > does not resolve unregistered inherited provider %s
func TestTSPortRegistryDoesNotResolveUnregisteredProviderNames(t *testing.T) {
	for _, name := range []string{"__proto__", "constructor", "toString"} {
		_, err := NewRegistry().ResolveLanguageModel(name + ":model")
		var nsp *NoSuchProviderError
		if !errors.As(err, &nsp) || nsp.ProviderID != name {
			t.Fatalf("%s: err = %v (%T)", name, err, err)
		}
	}
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: languageModel > registers provider %s without exposing its members as providers
func TestTSPortRegistryRegistersProviderNamesWithoutExposingMembersAsProviders(t *testing.T) {
	for _, name := range []string{"__proto__", "constructor", "toString"} {
		p := newTSProv(false)
		r := NewRegistry()
		r.RegisterProvider(name, p)
		got, err := r.ResolveLanguageModel(name + ":model")
		if err != nil || got != p.models["languageModel"] {
			t.Fatalf("%s: got = %v, err = %v", name, got, err)
		}
		var nsp *NoSuchProviderError
		if _, err := r.ResolveLanguageModel("languageModel:model"); !errors.As(err, &nsp) {
			t.Fatalf("%s: languageModel:model err = %v", name, err)
		}
		_, err = r.ResolveLanguageModel("missing:model")
		if !errors.As(err, &nsp) || !reflect.DeepEqual(nsp.AvailableProviders, []string{name}) {
			t.Fatalf("%s: missing:model err = %v", name, err)
		}
	}
}

// files and skills.

// TS: packages/ai/src/registry/provider-registry.test.ts :: files and skills > should return files interface from provider
func TestTSPortRegistryReturnsFilesInterfaceFromProvider(t *testing.T) {
	files := &tsFilesAPI{}
	calls := 0
	r := NewRegistry()
	r.RegisterProvider("provider", NewCustomProvider(CustomProviderOptions{FilesFactory: func() provider.FilesAPI { calls++; return files }}))
	got, err := r.Files("provider")
	if err != nil || got != provider.FilesAPI(files) || calls == 0 {
		t.Fatalf("got = %v, err = %v, factory calls = %d", got, err, calls)
	}
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: files and skills > should return skills interface from provider
func TestTSPortRegistryReturnsSkillsInterfaceFromProvider(t *testing.T) {
	skills := &tsSkillsAPI{}
	calls := 0
	r := NewRegistry()
	r.RegisterProvider("provider", NewCustomProvider(CustomProviderOptions{SkillsFactory: func() provider.SkillsAPI { calls++; return skills }}))
	got, err := r.Skills("provider")
	if err != nil || got != provider.SkillsAPI(skills) || calls == 0 {
		t.Fatalf("got = %v, err = %v, factory calls = %d", got, err, calls)
	}
}

// The Go message names the Go method (Files()) where TS names files().
// TS: packages/ai/src/registry/provider-registry.test.ts :: files and skills > should throw when provider does not expose files
func TestTSPortRegistryThrowsWhenProviderDoesNotExposeFiles(t *testing.T) {
	r := NewRegistry()
	r.RegisterProvider("provider", &testutil.MockProvider{ProviderName: "provider"})
	_, err := r.Files("provider")
	if want := `The provider "provider" does not support file uploads. Make sure it exposes a Files() method.`; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// The Go message names the Go method (Skills()) where TS names skills().
// TS: packages/ai/src/registry/provider-registry.test.ts :: files and skills > should throw when provider does not expose skills
func TestTSPortRegistryThrowsWhenProviderDoesNotExposeSkills(t *testing.T) {
	r := NewRegistry()
	r.RegisterProvider("provider", &testutil.MockProvider{ProviderName: "provider"})
	_, err := r.Skills("provider")
	if want := `The provider "provider" does not support skills. Make sure it exposes a Skills() method.`; err == nil || err.Error() != want {
		t.Fatalf("err = %v, want %q", err, want)
	}
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: files > should return the files interface if it exists
func TestTSPortCustomFilesReturnsTheFilesInterfaceIfItExists(t *testing.T) {
	files := &tsFilesAPI{}
	p := NewCustomProvider(CustomProviderOptions{FilesFactory: func() provider.FilesAPI { return files }})
	if got := p.(provider.FilesProvider).Files(); got != provider.FilesAPI(files) {
		t.Fatalf("Files() = %v", got)
	}
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: files > should use fallback provider files if files is not configured and fallback exists
func TestTSPortCustomFilesUsesFallbackProviderFilesWhenNotConfigured(t *testing.T) {
	files := &tsFilesAPI{}
	calls := 0
	fallback := NewCustomProvider(CustomProviderOptions{FilesFactory: func() provider.FilesAPI { calls++; return files }})
	p := NewCustomProvider(CustomProviderOptions{Fallback: fallback})
	fp, ok := p.(provider.FilesProvider)
	if !ok {
		t.Fatal("custom provider with a files-capable fallback must expose Files()")
	}
	if got := fp.Files(); got != provider.FilesAPI(files) || calls != 1 {
		t.Fatalf("Files() = %v, fallback factory calls = %d", got, calls)
	}
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: files > should not expose files if files is not configured and fallback does not support files
func TestTSPortCustomFilesNotExposedWhenNeitherConfiguredNorInFallback(t *testing.T) {
	for name, p := range map[string]provider.Provider{
		"no fallback":    NewCustomProvider(CustomProviderOptions{}),
		"plain fallback": NewCustomProvider(CustomProviderOptions{Fallback: &testutil.MockProvider{}}),
	} {
		if _, ok := p.(provider.FilesProvider); ok {
			t.Fatalf("%s: Files() must not be exposed", name)
		}
	}
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: skills > should return the skills interface if it exists
func TestTSPortCustomSkillsReturnsTheSkillsInterfaceIfItExists(t *testing.T) {
	skills := &tsSkillsAPI{}
	p := NewCustomProvider(CustomProviderOptions{SkillsFactory: func() provider.SkillsAPI { return skills }})
	if got := p.(provider.SkillsProvider).Skills(); got != provider.SkillsAPI(skills) {
		t.Fatalf("Skills() = %v", got)
	}
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: skills > should use fallback provider skills if skills is not configured and fallback exists
func TestTSPortCustomSkillsUsesFallbackProviderSkillsWhenNotConfigured(t *testing.T) {
	skills := &tsSkillsAPI{}
	calls := 0
	fallback := NewCustomProvider(CustomProviderOptions{SkillsFactory: func() provider.SkillsAPI { calls++; return skills }})
	p := NewCustomProvider(CustomProviderOptions{Fallback: fallback})
	sp, ok := p.(provider.SkillsProvider)
	if !ok {
		t.Fatal("custom provider with a skills-capable fallback must expose Skills()")
	}
	if got := sp.Skills(); got != provider.SkillsAPI(skills) || calls != 1 {
		t.Fatalf("Skills() = %v, fallback factory calls = %d", got, calls)
	}
}

// TS: packages/ai/src/registry/custom-provider.test.ts :: skills > should not expose skills if skills is not configured and fallback does not support skills
func TestTSPortCustomSkillsNotExposedWhenNeitherConfiguredNorInFallback(t *testing.T) {
	for name, p := range map[string]provider.Provider{
		"no fallback":    NewCustomProvider(CustomProviderOptions{}),
		"plain fallback": NewCustomProvider(CustomProviderOptions{Fallback: &testutil.MockProvider{}}),
	} {
		if _, ok := p.(provider.SkillsProvider); ok {
			t.Fatalf("%s: Skills() must not be exposed", name)
		}
	}
}

// middleware: the registry wraps every model resolved through it.

// TS: packages/ai/src/registry/provider-registry.test.ts :: middleware functionality > should wrap all language models accessed through the provider registry
func TestTSPortRegistryMiddlewareWrapsAllLanguageModels(t *testing.T) {
	model1 := &testutil.MockLanguageModel{ModelName: "model-1"}
	model2 := &testutil.MockLanguageModel{ModelName: "model-2"}
	model3 := &testutil.MockLanguageModel{ModelName: "model-3"}
	var seen []provider.LanguageModel
	r := NewRegistry(WithLanguageModelMiddleware(&middleware.LanguageModelMiddleware{OverrideModelID: func(m provider.LanguageModel) string {
		seen = append(seen, m)
		return "override-" + m.ModelID()
	}}))
	r.RegisterProvider("provider1", NewCustomProvider(CustomProviderOptions{LanguageModels: map[string]provider.LanguageModel{"model-1": model1, "model-2": model2}}))
	r.RegisterProvider("provider2", NewCustomProvider(CustomProviderOptions{LanguageModels: map[string]provider.LanguageModel{"model-3": model3}}))
	for id, want := range map[string]string{"provider1:model-1": "override-model-1", "provider1:model-2": "override-model-2", "provider2:model-3": "override-model-3"} {
		m, err := r.ResolveLanguageModel(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.ModelID(); got != want {
			t.Fatalf("%s: ModelID = %q, want %q", id, got, want)
		}
	}
	// TS computes the override once when it wraps; Go computes it on each
	// ModelID() call, and this test reads each ID once.
	if len(seen) != 3 {
		t.Fatalf("override called %d times, want 3", len(seen))
	}
	want := map[provider.LanguageModel]bool{model1: true, model2: true, model3: true}
	for _, m := range seen {
		if !want[m] {
			t.Fatalf("override called with unexpected model %v", m)
		}
		delete(want, m)
	}
}

// TS: packages/ai/src/registry/provider-registry.test.ts :: middleware functionality > should wrap all image models accessed through the provider registry
func TestTSPortRegistryMiddlewareWrapsAllImageModels(t *testing.T) {
	model1 := &testutil.MockImageModel{ModelName: "model-1"}
	model2 := &testutil.MockImageModel{ModelName: "model-2"}
	model3 := &testutil.MockImageModel{ModelName: "model-3"}
	var seen []provider.ImageModel
	r := NewRegistry(WithImageModelMiddleware(&middleware.ImageModelMiddleware{OverrideModelID: func(m provider.ImageModel) string {
		seen = append(seen, m)
		return "override-" + m.ModelID()
	}}))
	r.RegisterProvider("provider1", NewCustomProvider(CustomProviderOptions{ImageModels: map[string]provider.ImageModel{"model-1": model1, "model-2": model2}}))
	r.RegisterProvider("provider2", NewCustomProvider(CustomProviderOptions{ImageModels: map[string]provider.ImageModel{"model-3": model3}}))
	for id, want := range map[string]string{"provider1:model-1": "override-model-1", "provider1:model-2": "override-model-2", "provider2:model-3": "override-model-3"} {
		m, err := r.ResolveImageModel(id)
		if err != nil {
			t.Fatal(err)
		}
		if got := m.ModelID(); got != want {
			t.Fatalf("%s: ModelID = %q, want %q", id, got, want)
		}
	}
	if len(seen) != 3 {
		t.Fatalf("override called %d times, want 3", len(seen))
	}
	want := map[provider.ImageModel]bool{model1: true, model2: true, model3: true}
	for _, m := range seen {
		if !want[m] {
			t.Fatalf("override called with unexpected model %v", m)
		}
		delete(want, m)
	}
}
