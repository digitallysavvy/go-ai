package workflow

import (
	"context"
	"testing"
)

// Ports of packages/workflow/src/workflow-agent-tool-order.test.ts. The
// fixture, tool order helper and per-mode tool names of each model call are
// portcarryOrderRun's; the ToolLoopAgent side of each TS comparison is the
// literal order TS asserts.

// TS: packages/workflow/src/workflow-agent-tool-order.test.ts :: WorkflowAgent toolOrder > sends tools in the constructor toolOrder like ToolLoopAgent
func TestTSPortWf2ToolOrderConstructor(t *testing.T) {
	const want = "weather,beta,alpha,zeta"
	portcarryWantOrders(t, portcarryOrderRun(t, WorkflowAgent{ToolOrder: []string{"weather", "beta"}}, WorkflowGenerateOptions{}, WorkflowStreamOptions{}), want, want)
}

// TS: packages/workflow/src/workflow-agent-tool-order.test.ts :: WorkflowAgent toolOrder > keeps the order of the tools object when no toolOrder is set
func TestTSPortWf2ToolOrderKeepsToolsObjectOrder(t *testing.T) {
	const want = "zeta,alpha,weather,beta"
	portcarryWantOrders(t, portcarryOrderRun(t, WorkflowAgent{}, WorkflowGenerateOptions{}, WorkflowStreamOptions{}), want, want)
}

// TS: packages/workflow/src/workflow-agent-tool-order.test.ts :: WorkflowAgent toolOrder > lets the toolOrder of a call override the constructor value
func TestTSPortWf2ToolOrderCallOverridesConstructor(t *testing.T) {
	const want = "beta,alpha,weather,zeta"
	portcarryWantOrders(t, portcarryOrderRun(t, WorkflowAgent{ToolOrder: []string{"zeta", "alpha"}},
		WorkflowGenerateOptions{ToolOrder: []string{"beta"}}, WorkflowStreamOptions{ToolOrder: []string{"beta"}}), want, want)
}

// TS: packages/workflow/src/workflow-agent-tool-order.test.ts :: WorkflowAgent toolOrder > applies a toolOrder returned from prepareCall
//
// TS returns toolOrder undefined once one is set; Go PrepareCall sets it only
// when the received order is nil.
func TestTSPortWf2ToolOrderFromPrepareCall(t *testing.T) {
	const want = "alpha,beta,weather,zeta"
	portcarryWantOrders(t, portcarryOrderRun(t, WorkflowAgent{PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
		out := LanguageModelCallOptions{}
		if o.ToolOrder == nil {
			out.ToolOrder = []string{"alpha"}
		}
		return out, nil
	}}, WorkflowGenerateOptions{}, WorkflowStreamOptions{}), want, want)
}

// TS: packages/workflow/src/workflow-agent-tool-order.test.ts :: WorkflowAgent toolOrder > combines toolOrder with activeTools
func TestTSPortWf2ToolOrderWithActiveTools(t *testing.T) {
	const want = "weather,alpha,zeta"
	portcarryWantOrders(t, portcarryOrderRun(t, WorkflowAgent{ToolOrder: []string{"weather"}, ActiveTools: []string{"alpha", "weather", "zeta"}},
		WorkflowGenerateOptions{}, WorkflowStreamOptions{}), want, want)
}
