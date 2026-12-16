package registry

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Shared fixtures for the ports of the TS registry tests
// (packages/ai/src/registry/*.test.ts).

// tsProv is a provider whose factories record the model ID they receive and
// return one fixed model per model type (or no model when nilModels is set).
type tsProv struct {
	testutil.MockProvider
	ids       []string
	nilModels bool
	models    map[string]interface{}
}

func newTSProv(nilModels bool) *tsProv {
	p := &tsProv{nilModels: nilModels, models: map[string]interface{}{
		"languageModel":      &testutil.MockLanguageModel{ModelName: "lm"},
		"embeddingModel":     &testutil.MockEmbeddingModel{ModelName: "em"},
		"imageModel":         &testutil.MockImageModel{ModelName: "im"},
		"transcriptionModel": &testutil.MockTranscriptionModel{ModelName: "tm"},
		"speechModel":        &testutil.MockSpeechModel{ModelName: "sm"},
		"rerankingModel":     &testutil.MockRerankingModel{ModelName: "rm"},
		"videoModel":         registryVideoModel{},
	}}
	p.LanguageModelFunc = func(id string) (provider.LanguageModel, error) {
		p.ids = append(p.ids, id)
		if p.nilModels {
			return nil, nil
		}
		return p.models["languageModel"].(provider.LanguageModel), nil
	}
	p.EmbeddingModelFunc = func(id string) (provider.EmbeddingModel, error) {
		p.ids = append(p.ids, id)
		if p.nilModels {
			return nil, nil
		}
		return p.models["embeddingModel"].(provider.EmbeddingModel), nil
	}
	p.ImageModelFunc = func(id string) (provider.ImageModel, error) {
		p.ids = append(p.ids, id)
		if p.nilModels {
			return nil, nil
		}
		return p.models["imageModel"].(provider.ImageModel), nil
	}
	p.TranscriptionModelFunc = func(id string) (provider.TranscriptionModel, error) {
		p.ids = append(p.ids, id)
		if p.nilModels {
			return nil, nil
		}
		return p.models["transcriptionModel"].(provider.TranscriptionModel), nil
	}
	p.SpeechModelFunc = func(id string) (provider.SpeechModel, error) {
		p.ids = append(p.ids, id)
		if p.nilModels {
			return nil, nil
		}
		return p.models["speechModel"].(provider.SpeechModel), nil
	}
	p.RerankingModelFunc = func(id string) (provider.RerankingModel, error) {
		p.ids = append(p.ids, id)
		if p.nilModels {
			return nil, nil
		}
		return p.models["rerankingModel"].(provider.RerankingModel), nil
	}
	return p
}

func (p *tsProv) VideoModel(id string) (provider.VideoModelV3, error) {
	p.ids = append(p.ids, id)
	if p.nilModels {
		return nil, nil
	}
	return p.models["videoModel"].(provider.VideoModelV3), nil
}

type tsKind struct {
	resolve func(r *Registry, id string) (interface{}, error)
	// customOpts builds options that register model under "test-model".
	customOpts func(model interface{}) CustomProviderOptions
	// direct calls the custom provider's factory for the kind.
	direct func(p provider.Provider, id string) (interface{}, error)
}

var tsKinds = map[string]tsKind{
	"languageModel": {
		resolve: func(r *Registry, id string) (interface{}, error) { return r.ResolveLanguageModel(id) },
		customOpts: func(m interface{}) CustomProviderOptions {
			return CustomProviderOptions{LanguageModels: map[string]provider.LanguageModel{"test-model": m.(provider.LanguageModel)}}
		},
		direct: func(p provider.Provider, id string) (interface{}, error) { return p.LanguageModel(id) },
	},
	"embeddingModel": {
		resolve: func(r *Registry, id string) (interface{}, error) { return r.ResolveEmbeddingModel(id) },
		customOpts: func(m interface{}) CustomProviderOptions {
			return CustomProviderOptions{EmbeddingModels: map[string]provider.EmbeddingModel{"test-model": m.(provider.EmbeddingModel)}}
		},
		direct: func(p provider.Provider, id string) (interface{}, error) { return p.EmbeddingModel(id) },
	},
	"imageModel": {
		resolve: func(r *Registry, id string) (interface{}, error) { return r.ResolveImageModel(id) },
		customOpts: func(m interface{}) CustomProviderOptions {
			return CustomProviderOptions{ImageModels: map[string]provider.ImageModel{"test-model": m.(provider.ImageModel)}}
		},
		direct: func(p provider.Provider, id string) (interface{}, error) { return p.ImageModel(id) },
	},
	"transcriptionModel": {
		resolve: func(r *Registry, id string) (interface{}, error) { return r.ResolveTranscriptionModel(id) },
		customOpts: func(m interface{}) CustomProviderOptions {
			return CustomProviderOptions{TranscriptionModels: map[string]provider.TranscriptionModel{"test-model": m.(provider.TranscriptionModel)}}
		},
		direct: func(p provider.Provider, id string) (interface{}, error) { return p.TranscriptionModel(id) },
	},
	"speechModel": {
		resolve: func(r *Registry, id string) (interface{}, error) { return r.ResolveSpeechModel(id) },
		customOpts: func(m interface{}) CustomProviderOptions {
			return CustomProviderOptions{SpeechModels: map[string]provider.SpeechModel{"test-model": m.(provider.SpeechModel)}}
		},
		direct: func(p provider.Provider, id string) (interface{}, error) { return p.SpeechModel(id) },
	},
	"rerankingModel": {
		resolve: func(r *Registry, id string) (interface{}, error) { return r.ResolveRerankingModel(id) },
		customOpts: func(m interface{}) CustomProviderOptions {
			return CustomProviderOptions{RerankingModels: map[string]provider.RerankingModel{"test-model": m.(provider.RerankingModel)}}
		},
		direct: func(p provider.Provider, id string) (interface{}, error) { return p.RerankingModel(id) },
	},
	"videoModel": {
		resolve: func(r *Registry, id string) (interface{}, error) { return r.ResolveVideoModel(id) },
		customOpts: func(m interface{}) CustomProviderOptions {
			return CustomProviderOptions{VideoModels: map[string]provider.VideoModelV3{"test-model": m.(provider.VideoModelV3)}}
		},
		direct: func(p provider.Provider, id string) (interface{}, error) {
			return p.(interface {
				VideoModel(string) (provider.VideoModelV3, error)
			}).VideoModel(id)
		},
	},
}

// tsRegistryReturns: the registry splits id at the first separator, hands the
// rest to the provider's factory and returns the factory's model unchanged.
func tsRegistryReturns(t *testing.T, kind, sep, id, wantModelID string) {
	t.Helper()
	p := newTSProv(false)
	r := NewRegistry(WithSeparator(sep))
	r.RegisterProvider("provider", p)
	got, err := tsKinds[kind].resolve(r, id)
	if err != nil {
		t.Fatalf("%s(%q): %v", kind, id, err)
	}
	if got != p.models[kind] {
		t.Fatalf("%s(%q) = %v, want the provider's model", kind, id, got)
	}
	if !reflect.DeepEqual(p.ids, []string{wantModelID}) {
		t.Fatalf("%s(%q): factory ids = %v, want [%s]", kind, id, p.ids, wantModelID)
	}
}

// tsRegistryNoProvider: an empty registry reports NoSuchProviderError.
func tsRegistryNoProvider(t *testing.T, kind, id string) {
	t.Helper()
	_, err := tsKinds[kind].resolve(NewRegistry(), id)
	var nsp *NoSuchProviderError
	if !errors.As(err, &nsp) {
		t.Fatalf("%s(%q): err = %v (%T), want *NoSuchProviderError", kind, id, err, err)
	}
	if nsp.ProviderID != "provider" {
		t.Fatalf("%s(%q): ProviderID = %q", kind, id, nsp.ProviderID)
	}
}

// tsRegistryNilModel: a provider whose factory returns no model is a
// NoSuchModelError for the whole registry ID.
func tsRegistryNilModel(t *testing.T, kind string) {
	t.Helper()
	r := NewRegistry()
	r.RegisterProvider("provider", newTSProv(true))
	_, err := tsKinds[kind].resolve(r, "provider:model")
	var nsm *providererrors.NoSuchModelError
	if !errors.As(err, &nsm) || nsm.ModelID != "provider:model" || nsm.ModelType != kind {
		t.Fatalf("%s: err = %v (%T), want NoSuchModelError{provider:model, %s}", kind, err, err, kind)
	}
	var nsp *NoSuchProviderError
	if errors.As(err, &nsp) {
		t.Fatalf("%s: a missing model must not be a NoSuchProviderError", kind)
	}
}

// tsRegistryNoColon: an ID without the separator is a NoSuchModelError.
func tsRegistryNoColon(t *testing.T, kind string) {
	t.Helper()
	_, err := tsKinds[kind].resolve(NewRegistry(), "model")
	var nsm *providererrors.NoSuchModelError
	if !errors.As(err, &nsm) || nsm.ModelID != "model" || nsm.ModelType != kind {
		t.Fatalf("%s: err = %v (%T), want NoSuchModelError{model, %s}", kind, err, err, kind)
	}
	var nsp *NoSuchProviderError
	if errors.As(err, &nsp) {
		t.Fatalf("%s: a malformed ID must not be a NoSuchProviderError", kind)
	}
}

// tsCustomReturns: customProvider returns a registered model unchanged.
func tsCustomReturns(t *testing.T, kind string) {
	t.Helper()
	model := newTSProv(false).models[kind]
	p := NewCustomProvider(tsKinds[kind].customOpts(model))
	got, err := tsKinds[kind].direct(p, "test-model")
	if err != nil || got != model {
		t.Fatalf("%s: got %v, err %v; want the registered model", kind, got, err)
	}
}

// tsCustomFallback: a model that is not registered comes from the fallback
// provider, which is asked for the same ID.
func tsCustomFallback(t *testing.T, kind string) {
	t.Helper()
	fb := newTSProv(false)
	p := NewCustomProvider(CustomProviderOptions{Fallback: fb})
	got, err := tsKinds[kind].direct(p, "test-model")
	if err != nil || got != fb.models[kind] {
		t.Fatalf("%s: got %v, err %v; want the fallback's model", kind, got, err)
	}
	if !reflect.DeepEqual(fb.ids, []string{"test-model"}) {
		t.Fatalf("%s: fallback asked for %v, want [test-model]", kind, fb.ids)
	}
}

// tsCustomNoFallback: no registered model and no fallback is a
// NoSuchModelError.
func tsCustomNoFallback(t *testing.T, kind string) {
	t.Helper()
	_, err := tsKinds[kind].direct(NewCustomProvider(CustomProviderOptions{}), "test-model")
	var nsm *providererrors.NoSuchModelError
	if !errors.As(err, &nsm) || nsm.ModelID != "test-model" || nsm.ModelType != kind {
		t.Fatalf("%s: err = %v (%T), want NoSuchModelError{test-model, %s}", kind, err, err, kind)
	}
}

type tsFilesAPI struct{ name string }

func (*tsFilesAPI) UploadFile(context.Context, types.UploadFileOptions) (*types.UploadFileResult, error) {
	return &types.UploadFileResult{}, nil
}

type tsSkillsAPI struct{ name string }

func (*tsSkillsAPI) UploadSkill(context.Context, types.UploadSkillOptions) (*types.UploadSkillResult, error) {
	return &types.UploadSkillResult{}, nil
}
