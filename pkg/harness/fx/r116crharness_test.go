package fx

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/harness"
)

func TestR116failopenFxUnknownPermissionModeAsks(t *testing.T) {
	for _, mode := range []harness.PermissionMode{"deny", "ALLOW-READS", " allow-reads", "allow-edit", "\x00"} {
		for _, kind := range []harness.BuiltinToolUseKind{harness.BuiltinToolUseKindBash, harness.BuiltinToolUseKindEdit} {
			if !toolRequiresApproval(mode, kind) {
				t.Errorf("mode %q kind %v: no approval required", mode, kind)
			}
		}
	}
}
