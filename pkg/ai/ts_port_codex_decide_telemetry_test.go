//nolint:staticcheck // exercises the deprecated telemetry aliases
package ai

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"testing/synctest"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
	"github.com/digitallysavvy/go-ai/pkg/version"
)

func codexDecideTelemetryFor(integration telemetry.TelemetryIntegration) *telemetry.Options {
	return &telemetry.Options{IsEnabled: telemetry.Bool(true), Integrations: []telemetry.TelemetryIntegration{integration}}
}

type codexDecideModelCallCounts struct {
	telemetry.NoopTelemetryIntegration
	starts atomic.Int32
	ends   atomic.Int32
}

func (c *codexDecideModelCallCounts) OnDecisionModelCallStart(context.Context, telemetry.DecisionModelCallStartEvent) {
	c.starts.Add(1)
}

func (c *codexDecideModelCallCounts) OnDecisionModelCallEnd(context.Context, telemetry.DecisionModelCallEndEvent) {
	c.ends.Add(1)
}

// TS: packages/ai/src/decide/decide.test.ts :: retries transient errors with the configured retry limit
func TestCodexDecideRetries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
		original := model.doDecide
		model.doDecide = func(ctx context.Context, options provider.DecisionCallOptions) (*provider.DecisionResult, error) {
			if len(model.calls) == 1 {
				return nil, &providererrors.ProviderError{Provider: "mock-provider", StatusCode: 429, Message: "Rate limited",
					ResponseHeaders: map[string]string{"retry-after-ms": "0"}}
			}
			return original(ctx, options)
		}
		maxRetries := 1
		trace := &codexDecideModelCallCounts{}
		result, err := ExperimentalDecide(t.Context(), DecideOptions{
			Model: model, State: "text", Questions: decisionQuestionsFixture(), MaxRetries: &maxRetries,
			Telemetry: codexDecideTelemetryFor(trace),
		})
		if err != nil || result == nil {
			t.Fatalf("expected a result, got %v, %v", result, err)
		}
		codexDecideEqual(t, "provider calls", len(model.calls), 2)
		codexDecideEqual(t, "model starts", trace.starts.Load(), int32(1))
		codexDecideEqual(t, "model ends", trace.ends.Load(), int32(1))
	})
}

// TS: packages/ai/src/decide/decide.test.ts :: honors maxRetries: 0
func TestCodexDecideNoRetries(t *testing.T) {
	reason := &providererrors.ProviderError{Provider: "mock-provider", StatusCode: 529, Message: "Overloaded"}
	model := codexDecideModel(nil)
	model.doDecide = func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
		return nil, reason
	}
	maxRetries := 0
	_, err := ExperimentalDecide(t.Context(), DecideOptions{Model: model, State: "text", Questions: decisionQuestionsFixture(), MaxRetries: &maxRetries})
	if err != reason || len(model.calls) != 1 {
		t.Errorf("err = %v, calls = %d, want the original error and one call", err, len(model.calls))
	}
}

// TS: packages/ai/src/decide/decide.test.ts :: telemetry > includes only selected runtime context fields
func TestCodexDecideTelemetryRuntimeContext(t *testing.T) {
	trace := &mockDecideDispatchIntegration{}
	settings := codexDecideTelemetryFor(trace)
	settings.IncludeRuntimeContext = map[string]bool{"requestId": true}
	model := codexDecideModel(codexDecideResult(decisionAnswersFixture()))
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: "text", Questions: decisionQuestionsFixture(), Telemetry: settings,
		RuntimeContext: map[string]any{"requestId": "request-1", "secret": "hidden"},
	})
	if err != nil {
		t.Fatal(err)
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if trace.decideStart == nil {
		t.Fatal("operation start event was not delivered")
	}
	codexDecideEqual(t, "runtime context", trace.decideStart.RuntimeContext, map[string]any{"requestId": "request-1"})
}

// TS: packages/ai/src/decide/decide.test.ts :: telemetry > emits an error event when decision fails
func TestCodexDecideTelemetryError(t *testing.T) {
	reason := errors.New("decision failed")
	model := codexDecideModel(nil)
	model.doDecide = func(context.Context, provider.DecisionCallOptions) (*provider.DecisionResult, error) {
		return nil, reason
	}
	trace := &mockDecideDispatchIntegration{}
	withoutRetries := 0
	_, err := ExperimentalDecide(t.Context(), DecideOptions{
		Model: model, State: "text", Questions: decisionQuestionsFixture(), MaxRetries: &withoutRetries,
		Telemetry: codexDecideTelemetryFor(trace),
	})
	if err != reason {
		t.Fatalf("expected original error, got %v", err)
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	if trace.decideStart == nil || trace.decideStart.CallID == "" || trace.errorEvent == nil {
		t.Fatal("expected operation start with a call ID and an error event")
	}
	codexDecideEqual(t, "AI version", trace.errorEvent.AIVersion, version.Version)
	codexDecideEqual(t, "call ID", trace.errorEvent.CallID, trace.decideStart.CallID)
	if trace.errorEvent.Error != reason {
		t.Errorf("error event holds %v, want the original error", trace.errorEvent.Error)
	}
}

// TS: packages/ai/src/decide/deprecated-aliases.test.ts :: dispatches deprecated telemetry callbacks once with decision operation names
func TestCodexDecideDeprecatedTelemetryCallbacks(t *testing.T) {
	trace := &deprecatedOnlyIntegration{}
	_, err := ExperimentalEvaluate(t.Context(), EvaluateOptions{
		Model: &legacyEvaluationModel{}, State: "message", Questions: legacyQuestions(),
		Telemetry: codexDecideTelemetryFor(trace),
	})
	if err != nil {
		t.Fatal(err)
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	codexDecideEqual(t, "operation names", trace.ops, []string{"ai.decide", "ai.decide.doDecide", "ai.decide.doDecide", "ai.decide"})
}

// TS: packages/ai/src/decide/deprecated-aliases.test.ts :: prefers each decision telemetry callback over its deprecated alias
func TestCodexDecidePrefersCurrentTelemetryCallbacks(t *testing.T) {
	trace := &bothIntegration{}
	_, err := ExperimentalEvaluate(t.Context(), EvaluateOptions{
		Model: &legacyEvaluationModel{}, State: "message", Questions: legacyQuestions(),
		Telemetry: codexDecideTelemetryFor(trace),
	})
	if err != nil {
		t.Fatal(err)
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	codexDecideEqual(t, "current callbacks", trace.current, 4)
	codexDecideEqual(t, "deprecated callbacks", len(trace.ops), 0)
}
