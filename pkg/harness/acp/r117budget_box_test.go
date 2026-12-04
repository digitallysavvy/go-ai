package acp

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"reflect"
	"testing"
)

type r117budgetIface interface{ M() }
type r117budgetW struct{ V any }

func (r117budgetW) M() {}

// Class sweep of the jsonorder.replaceNonFinite defect: a box (a struct value
// held by an interface) held through two interface types must be cloned for
// each type, not typed as the first holder.
func TestR117budgetSettingsCloneBoxHeldThroughTwoInterfaceTypes(t *testing.T) {
	var a any = r117budgetW{V: []any{"x"}}
	type S struct {
		A any
		I r117budgetIface
		J r117budgetIface
	}
	in := S{A: a, I: a.(r117budgetIface), J: a.(r117budgetIface)}
	out, err := cloneSettingsValue(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out, in) {
		t.Errorf("clone = %v, want %v", out, in)
	}
}

func TestR117budgetSettingsCloneModel(t *testing.T) {
	a := adversarial.CloneAdapter{
		Name:     "acp.cloneSettingsValue",
		Covers:   []string{"pkg/harness/acp.settingsCloner.clone"},
		Class:    adversarial.ClassTyped,
		MayAlias: true, // unexported members are shared
		Call:     func(v any) (any, error) { return cloneSettingsValue(v) },
	}
	cfg := adversarial.StandardCloneConfig(a.Class)
	cfg.SetAfter = cycleguard.SetCopiesAfterForTest
	adversarial.RunCloneModel(t, a, cfg).Report(t, a.Name)
}
