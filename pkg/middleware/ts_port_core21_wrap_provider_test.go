package middleware

import (
	"context"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/middleware/wrap-provider.test.ts :: wrapProvider > should wrap all language models in the provider
func TestTSPortCore21WrapProviderLanguageModels(t *testing.T) {
	p := &testutil.MockProvider{}
	var seen []string
	mw := &LanguageModelMiddleware{OverrideModelID: func(m provider.LanguageModel) string {
		seen = append(seen, m.ModelID())
		return "override-" + m.ModelID()
	}}
	w := WrapProvider(p, []*LanguageModelMiddleware{mw}, nil)
	for _, id := range []string{"model-1", "model-2", "model-3"} {
		m, err := w.LanguageModel(id)
		if err != nil {
			t.Fatalf("LanguageModel(%s): %v", id, err)
		}
		if got := m.ModelID(); got != "override-"+id {
			t.Fatalf("ModelID = %q, want %q", got, "override-"+id)
		}
	}
	if !reflect.DeepEqual(seen, []string{"model-1", "model-2", "model-3"}) {
		t.Fatalf("override calls (model seen) = %v, want model-1, model-2, model-3 once each in order", seen)
	}
}

// TS: packages/ai/src/middleware/wrap-provider.test.ts :: wrapProvider > should wrap all image models in the provider when image middleware is provided
func TestTSPortCore21WrapProviderImageModels(t *testing.T) {
	p := &testutil.MockProvider{}
	var seen []string
	imw := &ImageModelMiddleware{OverrideModelID: func(m provider.ImageModel) string {
		seen = append(seen, m.ModelID())
		return "override-" + m.ModelID()
	}}
	w := WrapProvider(p, []*LanguageModelMiddleware{{SpecificationVersion: "v4"}}, nil, WithImageModelMiddleware([]*ImageModelMiddleware{imw}))
	for _, id := range []string{"model-1", "model-2", "model-3"} {
		m, err := w.ImageModel(id)
		if err != nil {
			t.Fatalf("ImageModel(%s): %v", id, err)
		}
		if got := m.ModelID(); got != "override-"+id {
			t.Fatalf("ModelID = %q, want %q", got, "override-"+id)
		}
	}
	if !reflect.DeepEqual(seen, []string{"model-1", "model-2", "model-3"}) {
		t.Fatalf("override calls (model seen) = %v", seen)
	}
}

type core21FilesSkillsProvider struct {
	testutil.MockProvider
	files  provider.FilesAPI
	skills provider.SkillsAPI
}

func (p *core21FilesSkillsProvider) Files() provider.FilesAPI   { return p.files }
func (p *core21FilesSkillsProvider) Skills() provider.SkillsAPI { return p.skills }

type core21Files struct{ name string }

func (*core21Files) UploadFile(context.Context, types.UploadFileOptions) (*types.UploadFileResult, error) {
	return nil, nil
}

type core21Skills struct{ name string }

func (*core21Skills) UploadSkill(context.Context, types.UploadSkillOptions) (*types.UploadSkillResult, error) {
	return nil, nil
}

// TS: packages/ai/src/middleware/wrap-provider.test.ts :: wrapProvider > should preserve file and skill upload interfaces
func TestTSPortCore21WrapProviderPreservesFilesAndSkills(t *testing.T) {
	files, skills := &core21Files{"mock-provider"}, &core21Skills{"mock-provider"}
	w := WrapProvider(&core21FilesSkillsProvider{files: files, skills: skills}, []*LanguageModelMiddleware{{SpecificationVersion: "v4"}}, nil)
	fp, ok := w.(provider.FilesProvider)
	if !ok || fp.Files() != provider.FilesAPI(files) {
		t.Fatalf("Files() not preserved (is FilesProvider: %v)", ok)
	}
	sp, ok := w.(provider.SkillsProvider)
	if !ok || sp.Skills() != provider.SkillsAPI(skills) {
		t.Fatalf("Skills() not preserved (is SkillsProvider: %v)", ok)
	}
}

// TS: packages/ai/src/middleware/wrap-provider.test.ts :: wrapProvider > should not add file and skill upload interfaces when unsupported
func TestTSPortCore21WrapProviderNoFilesAndSkillsWhenUnsupported(t *testing.T) {
	w := WrapProvider(&testutil.MockProvider{}, []*LanguageModelMiddleware{{SpecificationVersion: "v4"}}, nil)
	if _, ok := w.(provider.FilesProvider); ok {
		t.Fatal("wrapped provider advertises Files")
	}
	if _, ok := w.(provider.SkillsProvider); ok {
		t.Fatal("wrapped provider advertises Skills")
	}
}
