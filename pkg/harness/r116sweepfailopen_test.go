package harness

import (
	"strings"
	"testing"
)

// Round 116 sweep (class: a guard answers "allow" for an input it does not
// recognise). A permission mode the SDK does not know ("deny", "ALLOW-READS",
// " allow-reads", a typo) must be refused when the agent is built: the
// adapters read the mode as "not allow-all" and then as "not allow-reads", so
// an unknown mode behaved as allow-edits (fx) or as no mapping at all (acp).
func TestR116sweepfailopenAgentRefusesUnknownPermissionMode(t *testing.T) {
	for _, bad := range []PermissionMode{"deny", "ALLOW-READS", " allow-reads", "allow-reads ", "allow_all", "allow-read", "none", "\x00"} {
		mock := newMockHarness(mockHarnessOptions{})
		a, err := NewAgent(AgentSettings{Harness: mock.harness, PermissionMode: bad})
		if err == nil {
			t.Errorf("NewAgent(PermissionMode %q) succeeded (agent %v), want an error", string(bad), a != nil)
			continue
		}
		if !strings.Contains(err.Error(), "permissionMode") {
			t.Errorf("error for %q does not name permissionMode: %v", string(bad), err)
		}
	}
	for _, good := range []PermissionMode{"", PermissionModeAllowReads, PermissionModeAllowEdits, PermissionModeAllowAll} {
		mock := newMockHarness(mockHarnessOptions{})
		if _, err := NewAgent(AgentSettings{Harness: mock.harness, PermissionMode: good}); err != nil {
			t.Errorf("NewAgent(PermissionMode %q): %v", string(good), err)
		}
	}
}
