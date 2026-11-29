package deepagents

import (
	"encoding/json"
	"strings"
	"testing"
)

// TS doDetach / doSuspendTurn include `sandboxCredentialEnvironment` whenever
// it is not null, so a brokered-but-empty environment is written as `{}`.
func TestR100toolsaEmptySandboxCredentialEnvironmentIsKept(t *testing.T) {
	empty, err := json.Marshal(resumeStateData{SandboxCredentialEnvironment: map[string]string{}})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(empty), `"sandboxCredentialEnvironment":{}`) {
		t.Fatalf("empty environment dropped: %s", empty)
	}
	absent, err := json.Marshal(resumeStateData{})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(absent), "sandboxCredentialEnvironment") {
		t.Fatalf("nil environment written: %s", absent)
	}
}
