package workflow

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS workflow-agent-telemetry.ts withFinalStepFields `sources:
// collect('sources')`: the root end event carries the sources of every step,
// in order.
func TestR100integRootEndEventCollectsSources(t *testing.T) {
	s1 := types.SourceContent{SourceType: "url", ID: "s1", URL: "https://a.test/"}
	s2 := types.SourceContent{SourceType: "url", ID: "s2", URL: "https://b.test/"}
	steps := []types.StepResult{{Sources: []types.SourceContent{s1}}, {}, {Sources: []types.SourceContent{s2}}}
	e := workflowRootEndEvent("c", nil, nil, "p", "m", types.FinishReasonStop, "", steps, types.Usage{})
	if want := []types.SourceContent{s1, s2}; !reflect.DeepEqual(e.Sources, want) {
		t.Fatalf("sources = %+v, want %+v", e.Sources, want)
	}
}
