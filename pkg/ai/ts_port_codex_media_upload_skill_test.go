package ai

import (
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type codexSkillsProvider struct {
	*testutil.MockProvider
	skills func() provider.SkillsAPI
}

func (p codexSkillsProvider) Skills() provider.SkillsAPI { return p.skills() }

func codexUploadSkillFiles() []UploadSkillFile {
	return []UploadSkillFile{{Path: "test.ts", Data: types.FileData{Type: "data", DataString: "hello"}}}
}

// TS: packages/ai/src/upload-skill/upload-skill.test.ts :: uploadSkill > should throw when ProviderV4 has no skills() method
func TestTSPortCodexMedia2UploadSkillUnsupportedProvider(t *testing.T) {
	result, err := UploadSkill(t.Context(), UploadSkillOptions{API: &testutil.MockProvider{}, Files: codexUploadSkillFiles()})
	const message = "the provider does not support skills. Make sure it exposes a Skills() method"
	if result != nil || !errors.Is(err, ErrSkillsAPINotSupported) || err.Error() != message {
		t.Fatalf("result = %#v, error = %v, want ErrSkillsAPINotSupported with text %q", result, err, message)
	}
}

func TestTSPortCodexMedia2UploadSkillOptions(t *testing.T) {
	for _, tc := range []struct {
		name, title string
		options     map[string]interface{}
	}{
		// TS: packages/ai/src/upload-skill/upload-skill.test.ts :: uploadSkill > should delegate to api.uploadSkill
		{"Delegate", "My Skill", nil},
		// TS: packages/ai/src/upload-skill/upload-skill.test.ts :: uploadSkill > should pass providerOptions to the skills
		{"ProviderOptions", "", map[string]interface{}{"openai": map[string]interface{}{"custom": "value"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			api := &mockUploadSkillsAPI{res: &types.UploadSkillResult{ProviderReference: map[string]string{"mock-provider": "skill_123"}, Warnings: []types.Warning{}}}
			_, err := UploadSkill(t.Context(), UploadSkillOptions{API: api, Files: codexUploadSkillFiles(), DisplayTitle: tc.title, ProviderOptions: tc.options})
			want := types.UploadSkillOptions{
				Files:        []types.UploadSkillFile{{Path: "test.ts", Data: types.FileData{Type: "data", DataString: "hello"}}},
				DisplayTitle: tc.title, ProviderOptions: tc.options,
			}
			if err != nil || !reflect.DeepEqual(api.last, want) {
				t.Fatalf("options = %#v, want %#v, error = %v", api.last, want, err)
			}
		})
	}
}

// TS: packages/ai/src/upload-skill/upload-skill.test.ts :: uploadSkill > should return providerReference and warnings from the skills
func TestTSPortCodexMedia2UploadSkillResult(t *testing.T) {
	want := &types.UploadSkillResult{
		ProviderReference: map[string]string{"mock-provider": "skill_123"},
		Warnings:          []types.Warning{{Type: "unsupported", Feature: "displayTitle"}},
		ProviderMetadata:  map[string]interface{}{"foo": "bar"},
	}
	api := &mockUploadSkillsAPI{res: want}
	got, err := UploadSkill(t.Context(), UploadSkillOptions{API: api, Files: codexUploadSkillFiles()})
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("result = %#v, want %#v, error = %v", got, want, err)
	}
}

// TS: packages/ai/src/upload-skill/upload-skill.test.ts :: uploadSkill > should resolve SkillsV4 from ProviderV4 with skills() method
func TestTSPortCodexMedia2UploadSkillProvider(t *testing.T) {
	skills := &mockUploadSkillsAPI{res: &types.UploadSkillResult{ProviderReference: map[string]string{"mock-provider": "skill_123"}, Warnings: []types.Warning{}}}
	calls := 0
	api := codexSkillsProvider{MockProvider: &testutil.MockProvider{}, skills: func() provider.SkillsAPI { calls++; return skills }}
	_, err := UploadSkill(t.Context(), UploadSkillOptions{API: api, Files: codexUploadSkillFiles()})
	if err != nil || calls != 1 || len(skills.last.Files) != 1 {
		t.Fatalf("resolver calls = %d, upload = %#v, error = %v", calls, skills.last, err)
	}
}
