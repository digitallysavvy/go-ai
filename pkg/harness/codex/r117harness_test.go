package codex_test

import (
	"context"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/codex"
)

// Round 117 harness: DoStart refuses a permission mode that is not one of the
// three (a wrong-case or padded spelling would otherwise reach the bridge,
// which reads anything but "allow-all" as restricted). The cross-adapter
// matrix is pkg/harness r117harness_perm_test.go.
func TestR117harnessDoStartRefusesAnUnknownPermissionMode(t *testing.T) {
	h := codex.New(codex.Settings{})
	var err error
	if err != nil {
		t.Fatal(err)
	}
	for _, mode := range []harness.PermissionMode{"Allow-All", "allow-all ", "deny", "allow_reads"} {
		if _, err := h.DoStart(context.Background(), harness.StartOptions{PermissionMode: mode}); err == nil || !strings.Contains(err.Error(), "invalid permissionMode") && !strings.Contains(err.Error(), "does not support built-in tool approval") {
			t.Errorf("mode %q: %v", mode, err)
		}
	}
}
