package types

import (
	"encoding/json"
	"strings"
	"testing"
)

// StepResult.AttemptID (TS DoStreamStepResult attemptId) encodes as
// "attemptId" when set; an unset one leaves the step's JSON as before.
func TestStepResultAttemptIDJSON(t *testing.T) {
	set, err := json.Marshal(StepResult{StepNumber: 1, AttemptID: "a1b2c3d4"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(set), `"attemptId":"a1b2c3d4"`) {
		t.Fatalf("encoded = %s", set)
	}
	var back StepResult
	if err := json.Unmarshal(set, &back); err != nil || back.AttemptID != "a1b2c3d4" {
		t.Fatalf("decoded = %+v (%v)", back, err)
	}
	unset, err := json.Marshal(StepResult{StepNumber: 1})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(unset), "attemptId") {
		t.Fatalf("encoded = %s", unset)
	}
}
