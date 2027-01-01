package workflow

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/workflow/src/workflow-agent-warnings.test.ts. TS compares
// WorkflowAgent with ToolLoopAgent through the default logger's process
// warning; the Go ports run WorkflowAgent generate and stream and read what a
// custom logger (ai.SetLogWarnings) receives. The default logger's line is
// ai.FormatWarning of the same warning.

const wf2WarningLine = `AI SDK Warning (mock-provider / mock-model-id): The feature "temperature" is not supported.`

// wf2RunWarnings runs both modes with the scripted steps and checks the
// logger batches with check.
func wf2RunWarnings(t *testing.T, steps func() [][]provider.StreamChunk, setup func(*testing.T), check func(t *testing.T, mode string, got []ai.LogWarningsOptions)) {
	t.Helper()
	logged := portcarrywfCaptureWarnings(t)
	if setup != nil {
		setup(t)
	}
	portcarrywfRunBoth(t, func() WorkflowAgent {
		return WorkflowAgent{Model: portcarrywfModel(steps()...), Tools: []types.Tool{portcarrywfWeatherTool(nil)}}
	}, func(t *testing.T, mode string, _ []types.StepResult) {
		check(t, mode, logged())
	})
}

var wf2Temperature = types.Warning{Type: "unsupported", Feature: "temperature"}

// TS: packages/workflow/src/workflow-agent-warnings.test.ts :: WorkflowAgent provider warnings > logs the warning of a model call once, like ToolLoopAgent
func TestTSPortWf2WarningsLoggedOncePerModelCall(t *testing.T) {
	wf2RunWarnings(t, func() [][]provider.StreamChunk {
		return [][]provider.StreamChunk{portcarrywfWarnStep(portcarrywfTextStep("Done."))}
	}, nil, func(t *testing.T, mode string, got []ai.LogWarningsOptions) {
		if len(got) != 1 || len(got[0].Warnings) != 1 {
			t.Fatalf("%s logged %+v, want one batch with one warning", mode, got)
		}
		if line := ai.FormatWarning(got[0].Warnings[0], got[0].Provider, got[0].Model); line != wf2WarningLine {
			t.Fatalf("%s warning line = %q, want %q", mode, line, wf2WarningLine)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-warnings.test.ts :: WorkflowAgent provider warnings > logs the warning of every model call in a two-step run
func TestTSPortWf2WarningsLoggedForEveryModelCall(t *testing.T) {
	wf2RunWarnings(t, func() [][]provider.StreamChunk {
		return [][]provider.StreamChunk{
			portcarrywfWarnStep(portcarrywfToolStep(portcarrywfCall("weather-call", "weather", map[string]interface{}{"city": "London"}))),
			portcarrywfWarnStep(portcarrywfTextStep("It is 18C.")),
		}
	}, nil, func(t *testing.T, mode string, got []ai.LogWarningsOptions) {
		if len(got) != 2 {
			t.Fatalf("%s logged %d batches, want 2", mode, len(got))
		}
		for _, b := range got {
			if len(b.Warnings) != 1 || ai.FormatWarning(b.Warnings[0], b.Provider, b.Model) != wf2WarningLine {
				t.Fatalf("%s batch = %+v, want the temperature warning line", mode, b)
			}
		}
	})
}

// TS: packages/workflow/src/workflow-agent-warnings.test.ts :: WorkflowAgent provider warnings > logs nothing when AI_SDK_LOG_WARNINGS is false
//
// Go's switch is the AI_SDK_LOG_WARNINGS environment variable (or
// ai.DisableLogWarnings); with it false even an installed logger is not called.
func TestTSPortWf2WarningsDisabledLogsNothing(t *testing.T) {
	wf2RunWarnings(t, func() [][]provider.StreamChunk {
		return [][]provider.StreamChunk{portcarrywfWarnStep(portcarrywfTextStep("Done."))}
	}, func(t *testing.T) { t.Setenv("AI_SDK_LOG_WARNINGS", "false") }, func(t *testing.T, mode string, got []ai.LogWarningsOptions) {
		if len(got) != 0 {
			t.Fatalf("%s logged %+v, want nothing while warnings are disabled", mode, got)
		}
	})
}

// TS: packages/workflow/src/workflow-agent-warnings.test.ts :: WorkflowAgent provider warnings > passes the same warnings, provider, and model to a custom logger
func TestTSPortWf2WarningsCustomLoggerGetsWarningsProviderAndModel(t *testing.T) {
	wf2RunWarnings(t, func() [][]provider.StreamChunk {
		return [][]provider.StreamChunk{portcarrywfWarnStep(portcarrywfTextStep("Done."))}
	}, nil, func(t *testing.T, mode string, got []ai.LogWarningsOptions) {
		want := []ai.LogWarningsOptions{{Warnings: []types.Warning{wf2Temperature}, Provider: "mock-provider", Model: "mock-model-id"}}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("%s logger calls = %+v, want %+v", mode, got, want)
		}
	})
}
