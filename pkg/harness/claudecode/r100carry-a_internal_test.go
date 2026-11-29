package claudecode

import (
	"encoding/json"
	"strings"
	"testing"
)

// TS writes sandboxCredentialEnvironment whenever it is not null, so a
// brokered-but-empty environment is `{}`; nil stays absent.
func TestR100carryaEmptySandboxCredentialEnvironmentIsKept(t *testing.T) {
	data, err := json.Marshal(resumeStateData{SandboxCredentialEnvironment: map[string]string{}})
	if err != nil || !strings.Contains(string(data), `"sandboxCredentialEnvironment":{}`) {
		t.Fatalf("data = %s, err = %v", data, err)
	}
	data, _ = json.Marshal(resumeStateData{})
	if strings.Contains(string(data), "sandboxCredentialEnvironment") {
		t.Fatalf("nil environment written: %s", data)
	}
}
