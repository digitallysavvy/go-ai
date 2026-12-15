package harnessutil

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

// TS: packages/harness/src/utils/write-skills.test.ts :: writeSkills > rejects invalid skillsDir $skillsDir ($reason)
func TestTSWriteSkillsRejectsInvalidSkillsDir(t *testing.T) {
	for _, tc := range []struct{ skillsDir, reason string }{
		{"/skills", "absolute POSIX path"},
		{`C:\skills`, "Windows absolute path"},
		{`skills\sub`, "Windows separator"},
		{"../skills", "parent traversal"},
		{"foo/../../bar", "nested traversal"},
		{"", "empty path"},
		{"   ", "whitespace path"},
		{".", "dot path"},
		{"./", "dot-slash path"},
	} {
		t.Run(tc.skillsDir+" ("+tc.reason+")", func(t *testing.T) {
			_, err := writeSkills(t, newMemSandbox(), []harness.Skill{demoSkill}, func(o *WriteSkillsOptions) { o.SkillsDir = tc.skillsDir })
			if err == nil || !strings.Contains(err.Error(), "expected a relative POSIX path without traversal") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}
