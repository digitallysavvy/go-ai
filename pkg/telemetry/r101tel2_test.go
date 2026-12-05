package telemetry

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func r101tel2Body(secret string) map[string]interface{} {
	return r90carryOpenAIBody(secret)
}

func r101tel2JSON(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The new request / response metadata of the step-end and root end events go
// through the credential redaction (TS redactTelemetryCredentials visits
// request, response, steps and finalStep) and the caller's event is not
// modified.
func TestR101tel2StepResultFieldsAreRedacted(t *testing.T) {
	const secret = "test-secret-r101tel2"
	step := types.StepResult{
		Request:  types.StepRequest{Body: r101tel2Body(secret)},
		Response: types.StepResponse{Body: r101tel2Body(secret)},
	}
	stepEnd := TelemetryStepEndEvent{Request: step.Request, Response: step.Response}
	rootEnd := TelemetryFinishEvent{Request: step.Request, FinalResponse: step.Response, Steps: []types.StepResult{step}, FinalStep: &step}
	for name, ev := range map[string]interface{}{"step": stepEnd, "root": rootEnd} {
		before := r101tel2JSON(t, ev)
		var got string
		if name == "step" {
			got = r101tel2JSON(t, FilterEvent(stepEnd, nil))
		} else {
			got = r101tel2JSON(t, FilterEvent(rootEnd, nil))
		}
		if strings.Contains(got, secret) {
			t.Errorf("%s: secret leaked: %s", name, got)
		}
		if !strings.Contains(before, secret) {
			t.Fatalf("%s: setup has no secret", name)
		}
		if after := r101tel2JSON(t, ev); after != before {
			t.Errorf("%s: original mutated", name)
		}
	}
}

// Hidden inputs and outputs drop every body and empty the content fields.
func TestR101tel2StepResultFieldsFilteredByRecordFlags(t *testing.T) {
	no := false
	step := types.StepResult{
		Text:                         "out",
		ReasoningText:                "why",
		Content:                      []types.ContentPart{types.TextContent{Text: "out"}},
		StaticToolCalls:              []types.ToolCall{{ID: "c"}},
		Request:                      types.StepRequest{Body: "rb", Messages: []types.Message{{}}},
		Response:                     types.StepResponse{Body: "sb", Messages: []types.Message{{}}},
		ExperimentalSteeringMessages: []types.Message{{}},
	}
	se := FilterEvent(TelemetryStepEndEvent{
		ReasoningText: "why", Content: step.Content, Sources: []types.SourceContent{{ID: "s"}},
		StaticToolCalls: step.StaticToolCalls, StaticToolResults: []types.ToolResult{{ToolCallID: "c"}},
		Request: step.Request, Response: step.Response, ExperimentalSteeringMessages: step.ExperimentalSteeringMessages,
	}, &Options{RecordInputs: &no, RecordOutputs: &no})
	if se.ReasoningText != "" || len(se.Content) != 0 || len(se.Sources) != 0 || len(se.StaticToolCalls) != 0 || len(se.StaticToolResults) != 0 ||
		se.Request.Body != nil || len(se.Request.Messages) != 0 || se.Response.Body != nil || len(se.Response.Messages) != 0 || len(se.ExperimentalSteeringMessages) != 0 {
		t.Errorf("step end not filtered: %+v", se)
	}
	re := FilterEvent(TelemetryFinishEvent{
		ReasoningText: "why", ResponseMessages: []types.Message{{}}, StaticToolCalls: step.StaticToolCalls,
		DynamicToolResults: []types.ToolResult{{ToolCallID: "c"}},
		Request:            step.Request, FinalResponse: step.Response, Steps: []types.StepResult{step}, FinalStep: &step,
	}, &Options{RecordInputs: &no, RecordOutputs: &no})
	if re.ReasoningText != "" || len(re.ResponseMessages) != 0 || len(re.StaticToolCalls) != 0 || len(re.DynamicToolResults) != 0 ||
		re.Request.Body != nil || len(re.Request.Messages) != 0 || re.FinalResponse.Body != nil || len(re.FinalResponse.Messages) != 0 {
		t.Errorf("root end not filtered: %+v", re)
	}
	for _, s := range append([]types.StepResult{*re.FinalStep}, re.Steps...) {
		if s.Text != "" || s.ReasoningText != "" || len(s.Content) != 0 || s.Request.Body != nil || s.Response.Body != nil || len(s.ExperimentalSteeringMessages) != 0 {
			t.Errorf("step in root end not filtered: %+v", s)
		}
	}
	if step.Text != "out" || step.Request.Body != "rb" {
		t.Error("caller's step modified")
	}
}

func TestR101tel2SetEndFromSteps(t *testing.T) {
	steps := []types.StepResult{
		{StepNumber: 0, StaticToolCalls: []types.ToolCall{{ID: "a"}}, DynamicToolResults: []types.ToolResult{{ToolCallID: "a"}}, RawFinishReason: "x"},
		{StepNumber: 1, DynamicToolCalls: []types.ToolCall{{ID: "b"}}, StaticToolResults: []types.ToolResult{{ToolCallID: "b"}}, RawFinishReason: "y", ReasoningText: "r",
			Request: types.StepRequest{URL: "https://u"}, Response: types.StepResponse{ID: "resp"}},
	}
	msgs := []types.Message{{Role: types.RoleAssistant}}
	var e TelemetryFinishEvent
	e.SetEndFromSteps(steps, msgs, "model")
	if e.StepNumber != 1 || e.RawFinishReason != "y" || e.ReasoningText != "r" || e.StoppedBy != "model" || len(e.ResponseMessages) != 1 ||
		len(e.StaticToolCalls) != 1 || len(e.DynamicToolCalls) != 1 || len(e.StaticToolResults) != 1 || len(e.DynamicToolResults) != 1 ||
		e.Request.URL != "https://u" || e.FinalResponse.ID != "resp" || len(e.Steps) != 2 || e.FinalStep == nil || e.FinalStep.StepNumber != 1 {
		t.Errorf("event = %+v", e)
	}
	var none TelemetryFinishEvent
	none.SetEndFromSteps(nil, msgs, "model")
	if none.FinalStep != nil || none.Steps != nil || none.StoppedBy != "model" {
		t.Errorf("no steps: %+v", none)
	}
}
