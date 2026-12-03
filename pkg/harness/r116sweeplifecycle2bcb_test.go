package harness

import (
	"context"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/internal/cbcell"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// Round 116 sweep-lifecycle2b: every func-typed exported field of the harness
// option structs made to panic (cbcell). Callbacks that are outputs of the
// library (handed to adapters or providers) are exempt in the lint with the
// reason; the rest run in a child process.

func r116hcbCatch(fn func() string) (out string) {
	defer func() {
		if r := recover(); r != nil {
			out = fmt.Sprint("recovered in the caller: ", r)
		}
	}()
	return fn()
}

func r116hcbTurn(cb Callbacks) string {
	tool := types.Tool{Name: "a", Parameters: map[string]any{"type": "object"},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			return "done", nil
		}}
	tools := map[string]types.Tool{"a": tool}
	session := &slowToolTurnSession{toolName: "a"}
	out := runPrompt(context.Background(), runPromptInput{
		Harness: &mockHarnessAdapter{id: "mock", session: session}, Session: session,
		Prompt: TextPrompt("go"), Tools: tools, ActiveTools: tools,
		SandboxSession: testSandbox(), Model: "harness-model", Callbacks: cb,
	})
	stream := out.Result.Stream()
	for {
		if _, err := stream.Next(); err != nil {
			break
		}
	}
	select {
	case <-out.Done:
		return "completed (the turn went on)"
	case <-time.After(10 * time.Second):
		return "HUNG"
	}
}

var r116hcbTable = cbcell.Table{
	"Callbacks": {Zero: Callbacks{}, Run: func(_ *testing.T, plug func(interface{})) string {
		var cb Callbacks
		plug(&cb)
		return r116hcbTurn(cb)
	}},
	"AgentSettings": {Zero: AgentSettings{}, Run: func(t *testing.T, plug func(interface{})) string {
		return r116hcbCatch(func() string {
			res := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return r116finishParts() }})
			enabled := true
			s := AgentSettings{Harness: res.harness, Debug: &DebugConfig{Enabled: &enabled}}
			plug(&s)
			a, err := NewAgent(s)
			if err != nil {
				return "error: " + err.Error()
			}
			// OnLog: a diagnostic reaches it through the Observability handed to the adapter
			if obs := buildObservability(s); obs != nil {
				obs.Report(Diagnostic{})
			}
			session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
			if err != nil {
				return "error: " + err.Error()
			}
			_, err = a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session})
			return fmt.Sprint("returned, err=", err)
		})
	}},
	"SandboxConfig": {Zero: SandboxConfig{}, Run: func(t *testing.T, plug func(interface{})) string {
		return r116hcbCatch(func() string {
			res := newMockHarness(mockHarnessOptions{script: func(func(string, interface{})) []StreamPart { return r116finishParts() }})
			cfg := SandboxConfig{BootstrapHash: "h", OnBootstrap: func(context.Context, SandboxBootstrapContext) error { return nil }, OnSession: func(context.Context, SandboxSessionContext) error { return nil }}
			plug(&cfg)
			a, err := NewAgent(AgentSettings{Harness: res.harness, SandboxConfig: cfg})
			if err != nil {
				return "error: " + err.Error()
			}
			session, err := a.CreateSession(context.Background(), CreateSessionOptions{SandboxSession: testSandbox()})
			if err != nil {
				return "error: " + err.Error()
			}
			_, err = a.Generate(context.Background(), agent.AgentGenerateOptions{Prompt: "go", HarnessSession: session})
			tpl, terr := CreateHarnessSandboxTemplate(context.Background(), CreateHarnessSandboxTemplateOptions{Harnesses: []Harness{res.harness}, SandboxConfig: &cfg})
			if terr == nil && tpl != nil {
				terr = tpl.Prepare(context.Background(), testSandbox())
			}
			return fmt.Sprint("returned, err=", err, " / template: ", terr)
		})
	}},
	"RunSandboxBootstrapOptions": {Zero: RunSandboxBootstrapOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116hcbCatch(func() string {
			o := RunSandboxBootstrapOptions{Session: testSandbox(), OnBootstrap: func(context.Context, SandboxBootstrapContext) error { return nil }, BootstrapHash: "h", DefaultWorkingDirectory: "/work"}
			plug(&o)
			return fmt.Sprint("returned, err=", RunSandboxBootstrap(context.Background(), o))
		})
	}},
	"LogBridgeErrorOptions": {Zero: LogBridgeErrorOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116hcbCatch(func() string {
			o := LogBridgeErrorOptions{HarnessID: "h", SessionID: "s", Context: "c", Error: "e"}
			plug(&o)
			LogBridgeError(o)
			return "returned"
		})
	}},
	"TraceTreeReporterOptions": {Zero: TraceTreeReporterOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116hcbCatch(func() string {
			o := TraceTreeReporterOptions{}
			plug(&o)
			r := NewTraceTreeReporter(o)
			ctx := context.Background()
			r.OnStart(ctx, telemetry.TelemetryStartEvent{CallID: "a"})
			r.OnEnd(ctx, telemetry.TelemetryFinishEvent{CallID: "a"})
			return "returned"
		})
	}},
	"TranslateOptions": {Zero: TranslateOptions{}, Run: func(_ *testing.T, plug func(interface{})) string {
		return r116hcbCatch(func() string {
			o := TranslateOptions{}
			plug(&o)
			chunks := TranslatePart(&ToolResultPart{ToolCallID: "c1", Result: "x"}, o)
			chunks2 := TranslatePart(&ToolResultPart{ToolCallID: "c1", IsError: true, Result: "x"}, o)
			return fmt.Sprint("returned ", len(chunks)+len(chunks2), " chunks")
		})
	}},
	"SandboxCreator": {Zero: SandboxCreator{}, Run: func(_ *testing.T, plug func(interface{})) string {
		// the gate runs the creator on its own goroutine (part 1 D7)
		var c SandboxCreator
		plug(&c)
		g := &sandboxSetupGate{setup: func(ctx context.Context) error { _, err := c.CreateSandboxSession(ctx); return err }}
		return fmt.Sprint("ensure returned, err=", g.ensure(context.Background()))
	}},
}

func TestR116Sweep2bHarnessCallbackCellChild(t *testing.T) { cbcell.Child(t, r116hcbTable) }

func TestR116Sweep2bHarnessCallbackCells(t *testing.T) {
	cbcell.Parent(t, r116hcbTable, "TestR116Sweep2bHarnessCallbackCellChild")
}

func TestR116Sweep2bHarnessCallbackLint(t *testing.T) {
	cbcell.Lint(t, ".", r116hcbTable, map[string]string{
		"PromptTurnOptions":           "Emit is created by the library and handed to the adapter; the adapter's use is covered by the adapter cells",
		"ContinueTurnOptions":         "same as PromptTurnOptions",
		"Observability":               "Report is created by the library (buildObservability) and handed to adapters; its fan-out is covered through AgentSettings.OnLog",
		"CreateSandboxSessionOptions": "OnFirstCreate is derived by the library from SandboxConfig.OnBootstrap and run by the provider; covered through SandboxConfig and RunSandboxBootstrapOptions",
		"SandboxBootstrapPlan":        "output of the library (OnFirstCreate derived from SandboxConfig)",
		"HarnessSandboxTemplate":      "output of CreateHarnessSandboxTemplate; Prepare is exercised by the SandboxConfig cell",
		"FileReporterOptions":         "no func field",
	})
}

var _ = io.EOF
