package voyage

import (
	"errors"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
)

// TS: packages/voyage/src/voyage-provider.test.ts :: VoyageProvider > should create embedding model with correct provider and modelId
func TestTSPortVoyageEmbeddingModelInfo(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).EmbeddingModel("voyage-3.5")
	if err != nil {
		t.Fatal(err)
	}
	if m.ModelID() != "voyage-3.5" || m.Provider() != "voyage.embedding" {
		t.Fatalf("%q %q", m.ModelID(), m.Provider())
	}
}

// TS: packages/voyage/src/voyage-provider.test.ts :: VoyageProvider > should create reranking model with correct provider and modelId
func TestTSPortVoyageRerankingModelInfo(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).RerankingModel("rerank-2.5")
	if err != nil {
		t.Fatal(err)
	}
	if m.ModelID() != "rerank-2.5" || m.Provider() != "voyage.reranking" {
		t.Fatalf("%q %q", m.ModelID(), m.Provider())
	}
}

// TS: packages/voyage/src/voyage-provider.test.ts :: VoyageProvider > should throw NoSuchModelError for languageModel
func TestTSPortVoyageLanguageModelNoSuchModel(t *testing.T) {
	var nsm *providererrors.NoSuchModelError
	if _, err := New(Config{APIKey: "test-api-key"}).LanguageModel("some-model"); !errors.As(err, &nsm) {
		t.Fatalf("err = %v", err)
	}
}

// TS: packages/voyage/src/voyage-provider.test.ts :: VoyageProvider > should throw NoSuchModelError for imageModel
func TestTSPortVoyageImageModelNoSuchModel(t *testing.T) {
	var nsm *providererrors.NoSuchModelError
	if _, err := New(Config{APIKey: "test-api-key"}).ImageModel("some-model"); !errors.As(err, &nsm) {
		t.Fatalf("err = %v", err)
	}
}
