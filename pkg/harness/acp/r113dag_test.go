package acp

import (
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// containsProviderCredential searches a value that shares a container by many
// paths once per container (a Go caller can build one; the walk was one visit
// per path).
func TestR113dagContainsProviderCredentialVisitsASharedDAGOncePerNode(t *testing.T) {
	for _, l := range adversarial.Ladders {
		if l.Name != "map" && l.Name != "slice" {
			continue // profile values are generic JSON values
		}
		l := l
		t.Run(l.Name, func(t *testing.T) {
			adversarial.AssertLinearSteps(t, "containsProviderCredentialPath", l.Name, 12, 120, func(levels int) int {
				path := cycleguard.New()
				done := path.Done()
				if containsProviderCredentialPath(l.Build(levels), path) {
					t.Fatalf("a ladder without a credential reported one")
				}
				if done.Len() < levels {
					t.Fatalf("memo holds %d containers for %d levels", done.Len(), levels)
				}
				return done.Calls()
			})
		})
	}
}

// The answer is the one of the walk without the memo: a credential at the
// bottom of a shared ladder is found, and so is one below the second path.
func TestR113dagContainsProviderCredentialFindsTheCredentialInADAG(t *testing.T) {
	cred := map[string]any{"$source": "gateway-api-key"}
	for _, build := range []func(int) any{
		func(k int) any {
			m := any(cred)
			for i := 0; i < k; i++ {
				m = map[string]any{"a": m, "b": m}
			}
			return m
		},
		func(k int) any {
			m := any([]any{"x"})
			clean := m
			for i := 0; i < k; i++ {
				m = map[string]any{"a": clean, "b": []any{m, cred}}
			}
			return m
		},
	} {
		if !containsProviderCredential(build(30)) {
			t.Fatal("credential not found")
		}
	}
	if containsProviderCredential(adversarial.LadderMap(40)) {
		t.Fatal("false positive")
	}
}

func TestR113dagRejectCyclicSettingsFailsClosedOnASharedLadder(t *testing.T) {
	err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": adversarial.LadderMap(60)}})
	if err == nil || !strings.Contains(err.Error(), "too large") {
		t.Fatalf("err = %v", err)
	}
	if err := rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": adversarial.LadderMap(4)}}); err != nil {
		t.Fatalf("small value: %v", err)
	}
}
