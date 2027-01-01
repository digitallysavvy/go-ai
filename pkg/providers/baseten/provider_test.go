package baseten

import (
	"errors"
	"testing"

	providerrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

func TestInvalidModelURLChatFactory(t *testing.T) {
	for _, endpoint := range []string{"https:///v1", "https:///sync/v1"} {
		t.Run(endpoint, func(t *testing.T) {
			p := New(Config{ModelURL: endpoint})
			model, err := p.LanguageModel("")
			var argumentError *providerrors.InvalidArgumentError
			if model != nil || !errors.As(err, &argumentError) || argumentError.Field != "modelURL" {
				t.Fatalf("LanguageModel() = (%v, %v), want nil model and InvalidArgumentError on modelURL", model, err)
			}
		})
	}
}

func TestInvalidModelURLEmbeddingFactory(t *testing.T) {
	p := New(Config{ModelURL: "https:///sync/v1"})
	model, err := p.EmbeddingModel("")
	var argumentError *providerrors.InvalidArgumentError
	if model != nil || !errors.As(err, &argumentError) || argumentError.Field != "modelURL" {
		t.Fatalf("EmbeddingModel() = (%v, %v), want nil model and InvalidArgumentError on modelURL", model, err)
	}
}

func TestNew_DefaultsAndName(t *testing.T) {
	p := New(Config{APIKey: "k"})
	if p == nil || p.Provider == nil {
		t.Fatal("provider should be initialized")
	}
	if p.Name() != "baseten" {
		t.Fatalf("Name = %q, want baseten", p.Name())
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > should construct a chat model with correct configuration for default Model APIs
func TestLanguageModelFactory(t *testing.T) {
	p := New(Config{APIKey: "k"})
	m, err := p.LanguageModel("gpt-4o")
	if err != nil {
		t.Fatalf("LanguageModel: %v", err)
	}
	if m.Provider() != "baseten.chat" {
		t.Fatalf("Provider = %q, want baseten.chat", m.Provider())
	}
	if m.ModelID() != "gpt-4o" {
		t.Fatalf("ModelID = %q, want gpt-4o", m.ModelID())
	}
}

func TestNew_DefaultBaseURL(t *testing.T) {
	// c8cc95f: the default Model APIs base URL is inference.baseten.co, not
	// the old bridge.baseten.co.
	if DefaultBaseURL != "https://inference.baseten.co/v1" {
		t.Fatalf("DefaultBaseURL = %q", DefaultBaseURL)
	}
}

func TestEmbeddingModel_RequiresModelURL(t *testing.T) {
	p := New(Config{APIKey: "k"})
	if _, err := p.EmbeddingModel(""); err == nil {
		t.Fatal("expected an error when no ModelURL is configured")
	}
}

func TestEmbeddingModel_RejectsNonSyncModelURL(t *testing.T) {
	p := New(Config{APIKey: "k", ModelURL: "https://model-abc.api.baseten.co/predict"})
	if _, err := p.EmbeddingModel(""); err == nil {
		t.Fatal("expected an error for a non-/sync ModelURL")
	}
}

// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > textEmbeddingModel > default (plain HTTP) path > should cap embeddings per call at 128 so embedMany splits larger inputs
func TestEmbeddingModel_AcceptsSyncModelURL(t *testing.T) {
	p := New(Config{APIKey: "k", ModelURL: "https://model-abc.api.baseten.co/sync"})
	m, err := p.EmbeddingModel("")
	if err != nil {
		t.Fatalf("EmbeddingModel() error = %v", err)
	}
	if m.MaxEmbeddingsPerCall() != 128 {
		t.Fatalf("MaxEmbeddingsPerCall() = %d, want 128", m.MaxEmbeddingsPerCall())
	}
}

func TestLanguageModel_RejectsPredictModelURL(t *testing.T) {
	p := New(Config{APIKey: "k", ModelURL: "https://model-abc.api.baseten.co/predict"})
	if _, err := p.LanguageModel(""); err == nil {
		t.Fatal("expected an error for a /predict ModelURL on chat models")
	}
}

func TestLanguageModel_AcceptsSyncV1ModelURL(t *testing.T) {
	p := New(Config{APIKey: "k", ModelURL: "https://model-abc.api.baseten.co/sync/v1"})
	m, err := p.LanguageModel("")
	if err != nil {
		t.Fatalf("LanguageModel() error = %v", err)
	}
	if m.Provider() != "baseten.chat" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
}

// Ports TS baseten-provider.ts createChatModel: `modelId ?? 'placeholder'`
// for a custom /sync/v1 deployment, `modelId ?? 'chat'` otherwise.
// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > languageModel > should support optional modelId parameter
func TestLanguageModel_DefaultModelID(t *testing.T) {
	tests := []struct {
		name     string
		modelURL string
		want     string
	}{
		// TS: packages/baseten/src/baseten-provider.unit.test.ts :: BasetenProvider > chatModel > should construct a chat model with optional modelId
		{"default Model APIs", "", "chat"},
		{"custom /sync/v1 deployment", "https://model-abc.api.baseten.co/environments/production/sync/v1", "placeholder"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := New(Config{APIKey: "k", ModelURL: tt.modelURL})
			model, err := p.LanguageModel("")
			if err != nil {
				t.Fatalf("LanguageModel error = %v", err)
			}
			if got := model.ModelID(); got != tt.want {
				t.Fatalf("ModelID() = %q, want %q", got, tt.want)
			}
		})
	}

	// An explicit model ID always wins.
	p := New(Config{APIKey: "k", ModelURL: "https://model-abc.api.baseten.co/environments/production/sync/v1"})
	model, err := p.LanguageModel("my-model")
	if err != nil {
		t.Fatalf("LanguageModel error = %v", err)
	}
	if got := model.ModelID(); got != "my-model" {
		t.Fatalf("ModelID() = %q, want %q", got, "my-model")
	}
}
