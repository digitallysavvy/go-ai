package typesafeai

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
)

// Ported from packages/typesafe-ai/src/typesafe-ai-provider.test.ts.

// TS: packages/typesafe-ai/src/typesafe-ai-provider.test.ts :: TypeSafe provider > provides the experimental decision capability
func TestProvider_ProvidesDecisionCapability(t *testing.T) {
	p := New(Config{})
	model, err := p.DecisionModel("jev-latest")
	if err != nil {
		t.Fatalf("DecisionModel: %v", err)
	}
	if model.SpecificationVersion() != "v4" {
		t.Fatalf("SpecificationVersion = %q", model.SpecificationVersion())
	}
	if model.Provider() != "typesafe.decision" {
		t.Fatalf("Provider = %q", model.Provider())
	}
	if model.ModelID() != "jev-latest" {
		t.Fatalf("ModelID = %q", model.ModelID())
	}
	want := []string{"choice", "score", "boolean", "box"}
	got := model.SupportedQuestionTypes()
	if len(got) != len(want) {
		t.Fatalf("SupportedQuestionTypes = %v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SupportedQuestionTypes = %v", got)
		}
	}
}

func TestProvider_RejectsUnsupportedFactories(t *testing.T) {
	p := New(Config{})
	if _, err := p.LanguageModel("unknown"); err == nil {
		t.Fatal("LanguageModel should be unsupported")
	}
	if _, err := p.EmbeddingModel("unknown"); err == nil {
		t.Fatal("EmbeddingModel should be unsupported")
	}
	if _, err := p.ImageModel("unknown"); err == nil {
		t.Fatal("ImageModel should be unsupported")
	}
	if _, err := p.SpeechModel("unknown"); err == nil {
		t.Fatal("SpeechModel should be unsupported")
	}
	if _, err := p.TranscriptionModel("unknown"); err == nil {
		t.Fatal("TranscriptionModel should be unsupported")
	}
	if _, err := p.RerankingModel("unknown"); err == nil {
		t.Fatal("RerankingModel should be unsupported")
	}
}

func TestCreateTypeSafeAI(t *testing.T) {
	p := CreateTypeSafeAI(Config{APIKey: "k"})
	if p.Name() != "typesafe" {
		t.Fatalf("Name = %q", p.Name())
	}
}

func TestNew_TrailingSlashIsStripped(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(nativeResponseJSON))
	}))
	defer server.Close()

	p := New(Config{APIKey: "k", BaseURL: server.URL + "/"})
	model, _ := p.DecisionModel("jev-latest")
	_, err := model.DoDecide(t.Context(), provider.DecisionCallOptions{State: "test", Questions: nativeQuestions()})
	if err != nil {
		t.Fatalf("DoDecide: %v", err)
	}
	if gotPath != "/systemone" {
		t.Fatalf("path = %q, want /systemone (no double slash)", gotPath)
	}
}

// TS: packages/typesafe-ai/src/typesafe-ai-provider.test.ts :: TypeSafe provider > configures the default provider from TYPESAFE_AI_BASE_URL at import time
func TestNew_BaseURLFromEnvironment(t *testing.T) {
	var gotPath string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(nativeResponseJSON))
	}))
	defer server.Close()

	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("env URL used despite explicit BaseURL")
	}))
	defer other.Close()

	run := func(p *Provider) {
		t.Helper()
		model, _ := p.DecisionModel("jev-latest")
		if _, err := model.DoDecide(t.Context(), provider.DecisionCallOptions{State: "test", Questions: nativeQuestions()}); err != nil {
			t.Fatalf("DoDecide: %v", err)
		}
	}

	t.Setenv("TYPESAFE_AI_BASE_URL", server.URL+"/")
	run(New(Config{APIKey: "k"}))
	if gotPath != "/systemone" {
		t.Fatalf("env: path = %q", gotPath)
	}

	t.Setenv("TYPESAFE_AI_BASE_URL", other.URL)
	gotPath = ""
	run(New(Config{APIKey: "k", BaseURL: server.URL + "/"}))
	if gotPath != "/systemone" {
		t.Fatalf("explicit: path = %q", gotPath)
	}

	t.Setenv("TYPESAFE_AI_BASE_URL", "")
	if p := New(Config{APIKey: "k"}); p.client == nil {
		t.Fatal("expected client")
	}
}
