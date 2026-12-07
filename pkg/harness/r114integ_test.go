package harness

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

type r114integPanicker struct{}

func (r114integPanicker) MarshalJSON() ([]byte, error) { panic("r114 marshal boom") }

// Round 114 integrator (revcore CR 3): a caller value whose MarshalJSON
// panics is an encode error at the harness marshal sites (spec.go
// Prompt.MarshalJSON, agent.go validateHarnessCallOptions, settings.go
// responseFormatSchemaMap), never a panic.
func TestR114integMarshalSitesRecover(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	p := Prompt{Message: &types.Message{Role: types.RoleUser, ProviderOptions: map[string]interface{}{"x": r114integPanicker{}}}}
	if _, err := p.MarshalJSON(); err == nil {
		t.Error("Prompt.MarshalJSON: want an error")
	}
	_, _ = validateHarnessCallOptions(r111integAcceptAll{}, map[string]interface{}{"x": r114integPanicker{}})
	if got := responseFormatSchemaMap(struct{ X r114integPanicker }{}); got != nil {
		t.Errorf("responseFormatSchemaMap = %v, want nil (no schema)", got)
	}
}
