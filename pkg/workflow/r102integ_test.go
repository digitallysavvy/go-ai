package workflow

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TestR102integAbortStepKeepsFilesAndMatchesStepResult pins the OnAbort step
// converter to ai.OnStepFinishEvent.StepResult (TS onAbort gets the full
// StepResult, files included).
func TestR102integAbortStepKeepsFilesAndMatchesStepResult(t *testing.T) {
	e := ai.OnStepFinishEvent{
		StepNumber: 2,
		Text:       "done",
		Files: []types.GeneratedFileContent{{
			MediaType: "image/png",
			Data:      []byte{0x89, 0x50, 0x4E, 0x47},
		}},
		Sources:        []types.SourceContent{{ID: "s1"}},
		RuntimeContext: map[string]interface{}{"k": "v"},
	}
	e.Response.ID = "resp-1"
	e.Response.Messages = []types.Message{{Role: types.RoleAssistant}}

	got := stepResultFromFinishEvent(e)
	if len(got.Files) != 1 || got.Files[0].MediaType != "image/png" {
		t.Fatalf("Files = %#v, want the step's generated file", got.Files)
	}
	if !reflect.DeepEqual(got, e.StepResult()) {
		t.Fatalf("converter differs from OnStepFinishEvent.StepResult():\n got %#v\nwant %#v", got, e.StepResult())
	}
	if len(got.ResponseMessages) != 1 {
		t.Fatalf("ResponseMessages = %#v, want Response.Messages", got.ResponseMessages)
	}
}
