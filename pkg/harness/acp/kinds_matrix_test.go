package acp

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

var matrixGateway = gatewayValues{APIKey: "key-value", BaseURL: "https://gw.example/v1/", ClientAppName: "app", ClientAppVersion: "1"}

func init() {
	// resolveProfileValue keeps a cyclic value as it is and resolveLaunchEnvironment
	// rejects it: the resolver terminates, the launch step reports an error.
	adversarial.Register(adversarial.Entry{
		Name: "harness/acp.resolveProfileValue",
		Call: func(v any) (any, error) { return resolveProfileValue(v, matrixGateway), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name: "harness/acp.resolveProfileValuePath",
		Call: func(v any) (any, error) { return resolveProfileValuePath(v, matrixGateway, cycleguard.New()), nil },
	})
	// A value that cannot be read in full carries the credential (the safe answer).
	adversarial.Register(adversarial.Entry{
		Name:  "harness/acp.containsProviderCredential",
		Check: func(k adversarial.Kind, o adversarial.Outcome) error { return mustBeTrueOnCycle(k, o) },
		Call:  func(v any) (any, error) { return containsProviderCredential(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:  "harness/acp.containsProviderCredentialPath",
		Check: func(k adversarial.Kind, o adversarial.Outcome) error { return mustBeTrueOnCycle(k, o) },
		Call:  func(v any) (any, error) { return containsProviderCredentialPath(v, cycleguard.New()), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:  "harness/acp.resolveLaunchEnvironment",
		Check: kindsmatrix.ErrorOnCycle("reference cycle", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			return resolveLaunchEnvironment(map[string]any{"opt": v}, matrixGateway)
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:  "harness/acp.rejectCyclicSettings",
		Check: kindsmatrix.ErrorOnCycle("", adversarial.GroupMarshaler),
		Call: func(v any) (any, error) {
			return nil, rejectCyclicSettings(Settings{MCPServers: map[string]any{"s": v}})
		},
	})
}

func mustBeTrueOnCycle(k adversarial.Kind, o adversarial.Outcome) error {
	// only JSON-shaped containers are read; a pointer or struct is not walked
	if k.Cyclic && (k.Group == adversarial.GroupMap || k.Group == adversarial.GroupSlice) && o.Out != "true" {
		return &cycleErr{k.Name, o.Out}
	}
	return nil
}

type cycleErr struct{ kind, out string }

func (e *cycleErr) Error() string {
	return "cyclic kind " + e.kind + " answered " + e.out + ", want true (a value that cannot be read in full carries the credential)"
}

var references = map[string]string{
	"harness/acp.resolveProfileValue":            kindsmatrix.ReferenceCommit,
	"harness/acp.resolveProfileValuePath":        "none: stripDeep-style Path variant added in round 105",
	"harness/acp.containsProviderCredential":     kindsmatrix.ReferenceCommit,
	"harness/acp.containsProviderCredentialPath": "none: Path variant added in round 105",
	"harness/acp.resolveLaunchEnvironment":       kindsmatrix.ReferenceCommit,
	"harness/acp.rejectCyclicSettings":           "none: added in round 105",
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Run(t, references) }
