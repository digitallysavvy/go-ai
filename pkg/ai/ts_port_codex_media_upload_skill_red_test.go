//go:build tsportred

package ai

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// TS: packages/ai/src/upload-skill/upload-skill.test.ts :: uploadSkill > should throw when ProviderV4 has no skills() method
func TestTSPortCodexMedia2UploadSkillREDUnsupportedProvider(t *testing.T) {
	_, err := UploadSkill(t.Context(), UploadSkillOptions{API: &testutil.MockProvider{}, Files: codexUploadSkillFiles()})
	if err == nil || err.Error() != "The provider does not support skills. Make sure it exposes a skills() method." {
		t.Fatalf("error = %v, want original unsupported-provider message", err)
	}
}
