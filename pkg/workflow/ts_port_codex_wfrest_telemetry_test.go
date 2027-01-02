package workflow

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// TS: packages/workflow/src/do-generate-step.test.ts :: doGenerateStep > retains body redaction after the model-step return is serialized
func TestTSPortWfRestBody(t *testing.T) {
	secret := wfRestFakeSecret("test-", "secret")
	body := map[string]any{"tools": []any{map[string]any{"type": "mcp", "authorization": secret}}}
	response := wf3Resp(types.FinishReasonStop, types.TextContent{Text: "Answer"})
	response.RawRequest, response.RawResponse = body, body
	response.Usage = *dsUsage(3, 2)
	res, err := wf3Gen(t, WorkflowAgent{Model: wf3Seq(response)}, WorkflowGenerateOptions{Messages: r69UserMessages("test"), Include: &ai.IncludeOptions{RequestBody: true, ResponseBody: true}})
	if err != nil {
		t.Fatal(err)
	}
	// Go's step bodies travel as JSON values. Dispatch after the round trip,
	// so any redaction dependent on in-process object identity would fail.
	var step struct {
		Request  types.StepRequest
		Response types.StepResponse
	}
	if err := json.Unmarshal([]byte(wfRestJSON(t, res.Steps[0])), &step); err != nil {
		t.Fatal(err)
	}
	for _, v := range []any{step.Request.Body, step.Response.Body} {
		if !strings.Contains(wfRestJSON(t, v), secret) {
			t.Fatal("step body lost original authorization")
		}
	}
	rec := &wf2LifeRec{}
	telemetry.FireOnStepEnd(context.Background(), telemetry.TelemetryStepEndEvent{Settings: wf2LifeOptions(rec), Request: step.Request, Response: step.Response})
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.stepEn) != 1 {
		t.Fatalf("step ends=%d", len(rec.stepEn))
	}
	for _, v := range []any{rec.stepEn[0].Request.Body, rec.stepEn[0].Response.Body} {
		raw := wfRestJSON(t, v)
		if strings.Contains(raw, secret) || !strings.Contains(raw, "[redacted]") {
			t.Fatal("telemetry body did not redact authorization")
		}
	}
}

// These pins cover only the in-process results. Go has no durable step log
// carrying the initial event and subsequent captured contexts.
func wfRestLoop(t *testing.T) *WorkflowStreamResult {
	t.Helper()
	m := wfRestSum(2, 3, "The sum is 5")
	st := wf2MustRun(t, WorkflowAgent{Model: m, Tools: []types.Tool{wfRestAdd()}, Telemetry: &telemetry.Options{FunctionID: "issue-23618"}}, WorkflowStreamOptions{Messages: r69UserMessages("Add 2 and 3")})
	wfRestLast(t, st, 2, "The sum is 5")
	if len(m.callOpts()) != 2 {
		t.Fatalf("model calls=%d", len(m.callOpts()))
	}
	return st
}
func TestTSPortWfRestNoIntegration(t *testing.T) {
	if telemetry.HasIntegrations() {
		t.Fatal("unexpected global telemetry integration")
	}
	wfRestLoop(t)
}
func TestTSPortWfRestOneIntegration(t *testing.T) {
	rec := &wf2LifeRec{}
	telemetry.RegisterTelemetryIntegration(rec)
	t.Cleanup(telemetry.ClearTelemetryIntegrations)
	wfRestLoop(t)
	rec.mu.Lock()
	defer rec.mu.Unlock()
	if len(rec.ends) != 1 {
		t.Fatalf("end events=%d", len(rec.ends))
	}
}
