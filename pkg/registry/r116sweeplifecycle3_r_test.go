package registry

import (
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// Round 116 sweep-lifecycle3, Registry.tools and the provider maps: a
// provider's own factory runs outside the registry lock. A factory that
// registers (a lazy provider that registers an alias or itself) must not
// deadlock the resolve that called it.

type r116sl3Provider struct {
	testutil.MockProvider
	hook func()
}

func (p *r116sl3Provider) LanguageModel(string) (provider.LanguageModel, error) {
	p.hook()
	return nil, nil
}
func (p *r116sl3Provider) EmbeddingModel(string) (provider.EmbeddingModel, error) {
	p.hook()
	return nil, nil
}
func (p *r116sl3Provider) VideoModel(string) (provider.VideoModelV3, error) {
	p.hook()
	return nil, nil
}
func (p *r116sl3Provider) DecisionModel(string) (provider.DecisionModel, error) {
	p.hook()
	return nil, nil
}
func (p *r116sl3Provider) ExtractionModel(string) (provider.ExtractionModel, error) {
	p.hook()
	return nil, nil
}
func (p *r116sl3Provider) Files() provider.FilesAPI {
	p.hook()
	return nil
}
func (p *r116sl3Provider) Skills() provider.SkillsAPI {
	p.hook()
	return nil
}

func TestR116SweepLifecycle3RegistryFactoryRunsOutsideTheLock(t *testing.T) {
	cells := map[string]func(r *Registry){
		"language":   func(r *Registry) { _, _ = r.ResolveLanguageModel("p:m") },
		"embedding":  func(r *Registry) { _, _ = r.ResolveEmbeddingModel("p:m") },
		"video":      func(r *Registry) { _, _ = r.ResolveVideoModel("p:m") },
		"decision":   func(r *Registry) { _, _ = r.ResolveDecisionModel("p:m") },
		"extraction": func(r *Registry) { _, _ = r.ResolveExtractionModel("p:m") },
		"files":      func(r *Registry) { _, _ = r.Files("p") },
		"skills":     func(r *Registry) { _, _ = r.Skills("p") },
	}
	for name, call := range cells {
		call := call
		t.Run(name, func(t *testing.T) {
			r := NewRegistry()
			p := &r116sl3Provider{}
			p.hook = func() {
				r.RegisterAlias("late", "p:other") // takes the write lock
				r.RegisterProvider("q", p)
				_ = r.ListProviders()
			}
			r.RegisterProvider("p", p)
			done := make(chan struct{})
			go func() { defer close(done); call(r) }()
			select {
			case <-done:
			case <-time.After(3 * time.Second):
				t.Fatal("resolve deadlocked: the provider factory ran under the registry's read lock and re-entered it with a write")
			}
		})
	}
}
