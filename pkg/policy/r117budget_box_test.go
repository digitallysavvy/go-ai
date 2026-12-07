package policy

import (
	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"reflect"
	"testing"
)

type r117budgetIface interface{ M() }
type r117budgetW struct{ V any }

func (r117budgetW) M() {}

// Class sweep of the jsonorder.replaceNonFinite defect (see there).
func TestR117budgetPolicySnapshotBoxHeldThroughTwoInterfaceTypes(t *testing.T) {
	var a any = r117budgetW{V: []any{"x"}}
	type S struct {
		A any
		I r117budgetIface
		J r117budgetIface
	}
	in := S{A: a, I: a.(r117budgetIface), J: a.(r117budgetIface)}
	out, err := snapshotPolicyInput(in)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out, any(in)) && !reflect.DeepEqual(out, in) {
		t.Errorf("snapshot = %#v, want %#v", out, in)
	}
}

func TestR117budgetPolicyCloneModel(t *testing.T) {
	a := adversarial.CloneAdapter{
		Name:     "policy.snapshotPolicyInput",
		Covers:   []string{"pkg/policy.toolCloner.reflected"},
		Class:    adversarial.ClassTyped,
		MayAlias: true, // values the cloner cannot copy (unexported members, funcs) are shared
		Call:     func(v any) (any, error) { return snapshotPolicyInput(v) },
	}
	cfg := adversarial.StandardCloneConfig(a.Class)
	cfg.SetAfter = cycleguard.SetCopiesAfterForTest
	adversarial.RunCloneModel(t, a, cfg).Report(t, a.Name)
}
