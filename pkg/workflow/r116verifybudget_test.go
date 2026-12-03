package workflow

import (
	"sort"
	"strings"
	"testing"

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

func r116verifybudgetEntries() []vboracle.Entry {
	return []vboracle.Entry{{Name: "workflow.ValidateSerializableToolInput", Verdict: true, Call: func(v any) vboracle.Outcome {
		def := SerializableToolDef{Name: "t", Parameters: map[string]any{"type": "object"}}
		out, err := ValidateSerializableToolInput(def, map[string]any{"x": v})
		return vboracle.Outcome{Out: out, Err: err, Rejected: err != nil && strings.Contains(err.Error(), "too large to validate")}
	}}}
}

func TestR116verifybudgetAcceptance(t *testing.T) {
	for _, e := range r116verifybudgetEntries() {
		for seed := int64(1); seed <= 2; seed++ {
			vboracle.RunAcceptance(t, e, r116verifybudgetEnv(), 2500, seed)
		}
	}
}

func TestR116verifybudgetLadders(t *testing.T) {
	for _, e := range r116verifybudgetEntries() {
		vboracle.RunLadders(t, e, r116verifybudgetEnv(), r116verifybudgetRungs(), []int{8, 1000})
	}
}

func TestR116verifybudgetOddKinds(t *testing.T) {
	for _, e := range r116verifybudgetEntries() {
		vboracle.RunOdd(t, e, r116verifybudgetEnv(), cycleguard.WorkLimit)
	}
}
