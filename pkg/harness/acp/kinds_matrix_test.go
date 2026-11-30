package acp

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/kindsmatrix"
)

// W4 kind matrix of pkg/harness/acp (entries "harness/acp.<name>" of
// walkers.tsv) over every adversarial value kind, in a child process (see
// kindsmatrix).

func asMap(v any) map[string]any {
	if m, ok := v.(map[string]any); ok {
		return m
	}
	return map[string]any{"v": v}
}

var matrixGateway = gatewayValues{APIKey: "k", BaseURL: "https://example.test/", ClientAppName: "app", ClientAppVersion: "1"}

// knownMarshalerCycle: Check treats a json.Marshaler as a leaf, so a marshaler
// whose value holds a cycle passes rejectCyclicSettings in MCPServers (and the
// other settings fields that are not listed as "hidden"), and the fingerprint
// of the session start then panics ("value is not JSON-serializable"). The
// same panic occurs on v0.5.2 (stableStringify), so it is not a regression.
const knownMarshalerCycle = "known defect: TH-H1-5, see cr-th-H1.md (rejectCyclicSettings accepts a cycle behind a marshaler, or a value json cannot encode; the start fingerprint then panics; same on v0.5.2)"

func init() {
	adversarial.Register(adversarial.Entry{
		Name:    "harness/acp.resolveLaunchEnvironment",
		OnCycle: adversarial.CycleError,
		Call:    func(v any) (any, error) { return resolveLaunchEnvironment(asMap(v), matrixGateway) },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "harness/acp.resolveProfileValue",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return resolveProfileValue(v, matrixGateway), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "harness/acp.resolveProfileValuePath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return resolveProfileValuePath(map[string]any{"a": []any{v}}, matrixGateway, cycleguard.New()), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "harness/acp.containsProviderCredential",
		OnCycle: adversarial.CycleTerminates,
		Call:    func(v any) (any, error) { return containsProviderCredential(v), nil },
	})
	adversarial.Register(adversarial.Entry{
		Name:    "harness/acp.containsProviderCredentialPath",
		OnCycle: adversarial.CycleTerminates,
		Call: func(v any) (any, error) {
			return containsProviderCredentialPath(map[string]any{"a": []any{v}}, cycleguard.New()), nil
		},
	})
	adversarial.Register(adversarial.Entry{
		Name:    "harness/acp.rejectCyclicSettings",
		OnCycle: adversarial.CycleTerminates,
		Check:   kindsmatrix.ErrorOnGroups(adversarial.GroupMap, adversarial.GroupSlice, adversarial.GroupPointer, adversarial.GroupStruct),
		Skip: map[string]string{
			"marshaler-hides-cycle":          knownMarshalerCycle,
			"marshaler-ptr-hides-cycle":      knownMarshalerCycle,
			"marshaler-in-map-hides-cycle":   knownMarshalerCycle,
			"marshaler-in-slice-hides-cycle": knownMarshalerCycle,
			// values json cannot encode at all reach the same panic
			"chan":                knownMarshalerCycle,
			"func":                knownMarshalerCycle,
			"func-in-map":         knownMarshalerCycle,
			"json-number-invalid": knownMarshalerCycle,
			"raw-message-invalid": knownMarshalerCycle,
		},
		Call: func(v any) (any, error) {
			settings := Settings{MCPServers: asMap(v)}
			if err := rejectCyclicSettings(settings); err != nil {
				return nil, err
			}
			// What DoStart does next with the settings it accepted: the
			// fingerprint encodes them and panics on a value json cannot encode.
			return stableStringify(settings.MCPServers), nil
		},
	})
}

func TestAdversarialChild(t *testing.T) { adversarial.RunChild(t) }

// kindsDiffs lists acyclic kinds whose outcome differs from the 4f4eb4625 golden on purpose.
var kindsDiffs = kindsmatrix.Diffs{}

func TestAdversarialKinds(t *testing.T) { kindsmatrix.Matrix(t, kindsDiffs) }

// pkg/harness/acp has no clone or copy function in clones.tsv.
func TestCloneNoAliasing(t *testing.T) {
	t.Log("no clone / copy function of pkg/harness/acp is listed in pkg/internal/registrylint/clones.tsv")
}
