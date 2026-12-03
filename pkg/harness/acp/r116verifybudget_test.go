package acp

import (
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/adversarial"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/vboracle"
)

func r116verifybudgetEnv() vboracle.Env {
	return vboracle.Env{SetLimit: cycleguard.SetWorkLimitForTest, SetStepBound: cycleguard.SetStepBoundForTest, IsStepBound: cycleguard.IsStepBound}
}

func r116verifybudgetRungs() []string {
	var out []string
	for k := range vboracle.Rungs {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// slots: the plant positions (found by reflection) of Settings.
func r116verifybudgetEntries() (rej, clone []vboracle.Entry) {
	for _, slot := range adversarial.Slots(reflect.TypeOf(Settings{})) {
		if strings.HasPrefix(slot.Name, "BuiltinTools[x].Tool.") && slot.Name != "BuiltinTools[x].Tool.Parameters" {
			continue
		}
		rej = append(rej, vboracle.Entry{Name: "acp.rejectCyclicSettings@" + slot.Name, NoEqual: true, Call: func(v any) vboracle.Outcome {
			var s Settings
			slot.Plant(reflect.ValueOf(&s).Elem(), v)
			err := rejectCyclicSettings(s)
			return vboracle.Outcome{Err: err, Rejected: err != nil && strings.Contains(err.Error(), "is too large")}
		}})
		clone = append(clone, vboracle.Entry{Name: "acp.cloneCallerSettings@" + slot.Name, NoEqual: true, Call: func(v any) vboracle.Outcome {
			var s Settings
			slot.Plant(reflect.ValueOf(&s).Elem(), v)
			c := s
			err := cloneCallerSettings(&c)
			return vboracle.Outcome{Err: err}
		}})
	}
	return
}

func TestR116verifybudgetAcceptance(t *testing.T) {
	rej, clone := r116verifybudgetEntries()
	for _, e := range append(rej, clone...) {
		vboracle.RunAcceptance(t, e, r116verifybudgetEnv(), 600, 1)
	}
}

func TestR116verifybudgetLadders(t *testing.T) {
	rej, clone := r116verifybudgetEntries()
	for _, e := range rej {
		vboracle.RunLadders(t, e, r116verifybudgetEnv(), r116verifybudgetRungs(), []int{8})
	}
	// the cloner has no budget: it must finish (steps bounded: it memoizes)
	for _, e := range clone[:min(3, len(clone))] {
		vboracle.RunClonerLadders(t, e, r116verifybudgetEnv(), r116verifybudgetRungs())
	}
}
