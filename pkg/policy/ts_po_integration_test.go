package policy

// Ports of TS opa-policy.integration.test.ts: the tool approval built by
// OPAPolicy drives GenerateText, StreamText and the tool loop agent end to
// end, with a mock model that emits tool calls. Go idiom: the mock model is
// testutil.MockLanguageModel; tool input is map[string]interface{} (JSON
// numbers are float64); the TS `toolApproval` option is ToolApproval; TS
// ToolLoopAgent is agent.NewToolLoopAgent.

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

type tsPoCall struct {
	toolName string
	input    map[string]interface{}
}

// tsPoModel emits one inner slice per model response, then a text response.
// With repeatIDs every response numbers its tool calls from zero ("call-0").
// Both DoGenerate and DoStream are served from the same script, as in TS.
func tsPoModel(responses [][]tsPoCall, repeatIDs bool) *testutil.MockLanguageModel {
	var mu sync.Mutex
	step := 0
	next := func() []types.ToolCall {
		mu.Lock()
		defer mu.Unlock()
		var calls []tsPoCall
		if step < len(responses) {
			calls = responses[step]
		}
		prefix := fmt.Sprintf("call-%d", step)
		if repeatIDs {
			prefix = "call"
		}
		step++
		out := make([]types.ToolCall, len(calls))
		for i, c := range calls {
			out[i] = types.ToolCall{ID: fmt.Sprintf("%s-%d", prefix, i), ToolName: c.toolName, Arguments: c.input}
		}
		return out
	}
	return &testutil.MockLanguageModel{
		ToolSupport: true,
		DoGenerateFunc: func(context.Context, *provider.GenerateOptions) (*types.GenerateResult, error) {
			if calls := next(); len(calls) > 0 {
				return &types.GenerateResult{ToolCalls: calls, FinishReason: types.FinishReasonToolCalls}, nil
			}
			return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
		},
		DoStreamFunc: func(context.Context, *provider.GenerateOptions) (provider.TextStream, error) {
			calls := next()
			if len(calls) == 0 {
				return &r119apStream{cs: []provider.StreamChunk{{Type: provider.ChunkTypeText, Text: "done"}, {Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop}}}, nil
			}
			var cs []provider.StreamChunk
			for i := range calls {
				cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &calls[i]})
			}
			cs = append(cs, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls})
			return &r119apStream{cs: cs}, nil
		},
	}
}

var tsPoAmountSchema = map[string]any{"type": "object", "properties": map[string]any{"amount": map[string]any{"type": "number"}}, "required": []any{"amount"}}
var tsPoEmptySchema = map[string]any{"type": "object", "properties": map[string]any{}}

// tsPoToolCalls lists the tool calls of the assistant messages in the input's
// history (TS toolCallsInHistory).
func tsPoToolCalls(in DefaultOPAInput) []types.ToolCallContent {
	var out []types.ToolCallContent
	for _, m := range in.Messages {
		if m.Role != types.RoleAssistant {
			continue
		}
		for _, p := range m.Content {
			if c, ok := p.(types.ToolCallContent); ok {
				out = append(out, c)
			}
		}
	}
	return out
}

func tsPoAmount(v any) float64 {
	m, _ := v.(map[string]interface{})
	f, _ := m["amount"].(float64)
	return f
}

// tsPoBudget is "Charges may total at most `ceiling` per conversation."
func tsPoBudget(in DefaultOPAInput, ceiling float64) map[string]any {
	charged := 0.0
	for _, c := range tsPoToolCalls(in) {
		if c.ToolName == "charge" {
			charged += tsPoAmount(c.Arguments)
		}
	}
	if charged+tsPoAmount(in.Args) <= ceiling {
		return map[string]any{"decision": "allow"}
	}
	return map[string]any{"decision": "deny", "reason": "conversation budget exceeded"}
}

// "A human approves every charge after the first one."
func tsPoApprovalPolicy(in DefaultOPAInput) map[string]any {
	if len(tsPoToolCalls(in)) == 0 {
		return map[string]any{"decision": "allow"}
	}
	return map[string]any{"decision": "requires-approval"}
}

// "protectedAction is allowed only after an attest call."
func tsPoPrerequisitePolicy(in DefaultOPAInput) map[string]any {
	if in.Tool["name"] == "attest" {
		return map[string]any{"decision": "allow"}
	}
	for _, c := range tsPoToolCalls(in) {
		if c.ToolName == "attest" {
			return map[string]any{"decision": "allow"}
		}
	}
	return map[string]any{"decision": "deny", "reason": "attest first"}
}

type tsPoRunOptions struct {
	responses     [][]tsPoCall
	policy        func(DefaultOPAInput) map[string]any
	repeatIDs     bool
	history       []types.Message
	approvePend   bool
	approval      any
	prepareStep   func(context.Context, ai.PrepareStepOptions) ai.PrepareStepOptions
	api           string
	initialPrompt string
}

type tsPoOutcome struct {
	executed         []string
	pendingApprovals int
}

type tsPoGenerated struct {
	content          []types.ContentPart
	responseMessages []types.Message
}

func tsPoNewApproval(policy func(DefaultOPAInput) map[string]any) any {
	client := &portcarryClient{fn: func(_ string, input any) (any, error) {
		return policy(input.(DefaultOPAInput)), nil
	}}
	return OPAPolicy(client, OPAPolicyOptions{Path: "agent/call/decision"})
}

// tsPoRun mirrors the TS `run` helper of the describe.each block.
func tsPoRun(t *testing.T, o tsPoRunOptions) tsPoOutcome {
	t.Helper()
	var mu sync.Mutex
	var executed []string
	record := func(s string) {
		mu.Lock()
		executed = append(executed, s)
		mu.Unlock()
	}
	tools := []types.Tool{
		{Name: "charge", Parameters: tsPoAmountSchema, Execute: func(_ context.Context, in map[string]interface{}, _ types.ToolExecutionOptions) (interface{}, error) {
			record(fmt.Sprintf("charge(%v)", tsPoAmount(in)))
			return "ok", nil
		}},
		{Name: "attest", Parameters: tsPoEmptySchema, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			record("attest()")
			return "ok", nil
		}},
		{Name: "protectedAction", Parameters: tsPoEmptySchema, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			record("protectedAction()")
			return "ok", nil
		}},
	}
	approval := o.approval
	if approval == nil {
		approval = tsPoNewApproval(o.policy)
	}
	generate := func(model provider.LanguageModel, steps int, messages []types.Message) tsPoGenerated {
		t.Helper()
		ctx := context.Background()
		stop := []ai.StopCondition{ai.IsStepCount(steps)}
		switch o.api {
		case "generateText":
			res, err := ai.GenerateText(ctx, ai.GenerateTextOptions{Model: model, Messages: messages, Tools: tools, ToolApproval: approval, StopWhen: stop, PrepareStep: o.prepareStep})
			if err != nil {
				t.Fatal(err)
			}
			return tsPoGenerated{res.Content, res.ResponseMessages}
		case "streamText":
			res, err := ai.StreamText(ctx, ai.StreamTextOptions{Model: model, Messages: messages, Tools: tools, ToolApproval: approval, StopWhen: stop, PrepareStep: o.prepareStep})
			if err != nil {
				t.Fatal(err)
			}
			if err := res.ConsumeStream(); err != nil {
				t.Fatal(err)
			}
			return tsPoGenerated{res.Content(), res.ResponseMessages()}
		default:
			a := agent.NewToolLoopAgent(agent.AgentConfig{Model: model, Tools: tools, ToolApproval: approval, StopWhen: stop, PrepareStep: o.prepareStep})
			res, err := a.Generate(ctx, agent.AgentGenerateOptions{Messages: messages})
			if err != nil {
				t.Fatal(err)
			}
			return tsPoGenerated{res.Content, res.ResponseMessages}
		}
	}
	pendingIDs := func(content []types.ContentPart) []string {
		var ids []string
		for _, p := range content {
			switch r := p.(type) {
			case types.ToolApprovalRequestContent:
				if !r.IsAutomatic {
					ids = append(ids, r.ApprovalID)
				}
			case *types.ToolApprovalRequestContent:
				if !r.IsAutomatic {
					ids = append(ids, r.ApprovalID)
				}
			}
		}
		return ids
	}
	messages := append([]types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "perform the requested actions"}}}}, o.history...)
	got := generate(tsPoModel(o.responses, o.repeatIDs), len(o.responses), messages)
	if o.approvePend {
		var responses []types.ContentPart
		for _, id := range pendingIDs(got.content) {
			responses = append(responses, types.ToolApprovalResponseContent{ApprovalID: id, Approved: true})
		}
		next := append(append(append([]types.Message{}, messages...), got.responseMessages...), types.Message{Role: types.RoleTool, Content: responses})
		got = generate(tsPoModel(nil, false), 1, next)
	}
	mu.Lock()
	defer mu.Unlock()
	return tsPoOutcome{executed: append([]string{}, executed...), pendingApprovals: len(pendingIDs(got.content))}
}

func tsPoCharge(amount float64) tsPoCall {
	return tsPoCall{toolName: "charge", input: map[string]interface{}{"amount": amount}}
}

func tsPoExpect(t *testing.T, got tsPoOutcome, executed []string, pending int) {
	t.Helper()
	if executed == nil {
		executed = []string{}
	}
	if got.executed == nil {
		got.executed = []string{}
	}
	if !reflect.DeepEqual(got.executed, executed) || got.pendingApprovals != pending {
		t.Errorf("outcome = executed %v pendingApprovals %d, want executed %v pendingApprovals %d", got.executed, got.pendingApprovals, executed, pending)
	}
}

var tsPoAPIs = []string{"generateText", "streamText", "ToolLoopAgent"}

// ---- describe 'opaPolicy end-to-end with generateText' ----

// The single-call model of the TS helper modelEmittingOneToolCallThenText.
func tsPoGitModel() *testutil.MockLanguageModel {
	return tsPoModel([][]tsPoCall{{{toolName: "git", input: map[string]interface{}{"args": []interface{}{"push"}}}}}, true)
}

type tsPoGit struct {
	executed *int
	tool     types.Tool
}

func tsPoGitTool() tsPoGit {
	n := new(int)
	return tsPoGit{executed: n, tool: types.Tool{
		Name:       "git",
		Parameters: map[string]any{"type": "object", "properties": map[string]any{"args": map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}, "required": []any{"args"}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			*n++
			return "ok", nil
		},
	}}
}

func tsPoToolMessage(t *testing.T, msgs []types.Message) types.Message {
	t.Helper()
	for _, m := range msgs {
		if m.Role == types.RoleTool {
			return m
		}
	}
	t.Fatalf("no tool message in %+v", msgs)
	return types.Message{}
}

func tsPoToolResult(m types.Message) (types.ToolResultContent, bool) {
	for _, p := range m.Content {
		switch r := p.(type) {
		case types.ToolResultContent:
			return r, true
		case *types.ToolResultContent:
			return *r, true
		}
	}
	return types.ToolResultContent{}, false
}

func tsPoGenerateGit(t *testing.T, tool tsPoGit, approval any) *ai.GenerateTextResult {
	t.Helper()
	res, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: tsPoGitModel(), Prompt: "do something", StopWhen: []ai.StopCondition{ai.IsStepCount(3)},
		Tools: []types.Tool{tool.tool}, ToolApproval: approval,
	})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with generateText > executes the tool when the policy says allow
func TestTSPOIntegrationExecutesToolWhenPolicyAllows(t *testing.T) {
	tool := tsPoGitTool()
	client := &stubClient{result: map[string]any{"decision": "allow"}}
	res := tsPoGenerateGit(t, tool, OPAPolicy(client, OPAPolicyOptions{Path: "agent/call/decision"}))
	if *tool.executed != 1 {
		t.Fatalf("executions = %d, want 1", *tool.executed)
	}
	if len(res.ToolResults) != 1 || res.ToolResults[0].Result != "ok" {
		t.Fatalf("toolResults = %+v", res.ToolResults)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with generateText > skips execution and surfaces the deny reason when the policy says deny
func TestTSPOIntegrationSkipsExecutionAndSurfacesDenyReason(t *testing.T) {
	tool := tsPoGitTool()
	client := &stubClient{result: map[string]any{"decision": "deny", "reason": "pushes require human review"}}
	res := tsPoGenerateGit(t, tool, OPAPolicy(client, OPAPolicyOptions{Path: "agent/call/decision"}))
	if *tool.executed != 0 {
		t.Fatalf("executions = %d, want 0", *tool.executed)
	}
	msg := tsPoToolMessage(t, res.ResponseMessages)
	var response *types.ToolApprovalResponseContent
	for _, p := range msg.Content {
		switch r := p.(type) {
		case types.ToolApprovalResponseContent:
			response = &r
		case *types.ToolApprovalResponseContent:
			response = r
		}
	}
	if response == nil || response.Approved || response.Reason != "pushes require human review" {
		t.Errorf("approval response = %+v, want approved false with the deny reason", response)
	}
	result, ok := tsPoToolResult(msg)
	if !ok || result.Output == nil || result.Output.Type != types.ToolResultOutputExecutionDenied || result.Output.Reason != "pushes require human review" {
		t.Errorf("tool result = %+v", result)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with generateText > skips execution when the policy returns an unrecognized decision
func TestTSPOIntegrationSkipsExecutionOnUnrecognizedDecision(t *testing.T) {
	tool := tsPoGitTool()
	client := &stubClient{result: map[string]any{"decision": "blocked"}}
	res := tsPoGenerateGit(t, tool, OPAPolicy(client, OPAPolicyOptions{Path: "agent/call/decision"}))
	if *tool.executed != 0 {
		t.Fatalf("executions = %d, want 0", *tool.executed)
	}
	result, ok := tsPoToolResult(tsPoToolMessage(t, res.ResponseMessages))
	want := types.ToolResultOutput{Type: types.ToolResultOutputExecutionDenied, Reason: "unrecognized OPA policy decision"}
	if !ok || result.Output == nil || result.Output.Type != want.Type || result.Output.Reason != want.Reason {
		t.Errorf("tool result output = %+v, want %+v", result.Output, want)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with generateText > routes a dispatcher call through the same Rego rule via toInput
func TestTSPOIntegrationRoutesDispatcherCallViaToInput(t *testing.T) {
	var mu sync.Mutex
	type evalCall struct {
		path  string
		input any
	}
	var evals []evalCall
	client := &portcarryClient{fn: func(path string, input any) (any, error) {
		mu.Lock()
		evals = append(evals, evalCall{path, input})
		mu.Unlock()
		i := input.(map[string]any)
		if args, _ := i["args"].([]string); i["kind"] == "git" && len(args) > 0 && args[0] == "push" {
			return map[string]any{"decision": "deny", "reason": "pushes denied"}, nil
		}
		return map[string]any{"decision": "allow"}, nil
	}}
	bashRan := 0
	bash := types.Tool{Name: "bash", Parameters: map[string]any{"type": "object", "properties": map[string]any{"cmd": map[string]any{"type": "string"}}, "required": []any{"cmd"}},
		Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
			bashRan++
			return "never runs", nil
		}}
	model := tsPoModel([][]tsPoCall{{{toolName: "bash", input: map[string]interface{}{"cmd": "git push origin main"}}}}, true)
	res, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: model, Prompt: "do something", StopWhen: []ai.StopCondition{ai.IsStepCount(3)}, Tools: []types.Tool{bash},
		ToolApproval: OPAPolicy(client, OPAPolicyOptions{Path: "agent/action/decision", ToInput: func(a types.ToolApprovalOptions) any {
			fields := strings.Fields(a.ToolCall.Arguments["cmd"].(string))
			return map[string]any{"kind": fields[0], "args": fields[1:]}
		}}),
	})
	if err != nil {
		t.Fatal(err)
	}
	// TS: toHaveBeenCalledWith('agent/action/decision', {kind: 'git', args: ['push','origin','main']}).
	found := false
	for _, e := range evals {
		if e.path == "agent/action/decision" && reflect.DeepEqual(e.input, map[string]any{"kind": "git", "args": []string{"push", "origin", "main"}}) {
			found = true
		}
	}
	if !found {
		t.Errorf("evaluations = %+v", evals)
	}
	if bashRan != 0 {
		t.Errorf("bash executed %d times", bashRan)
	}
	result, ok := tsPoToolResult(tsPoToolMessage(t, res.ResponseMessages))
	if !ok || result.Output == nil || result.Output.Type != types.ToolResultOutputExecutionDenied || result.Output.Reason != "pushes denied" {
		t.Errorf("tool result = %+v", result)
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with generateText > fails closed when the backend errors: generation completes, tool is denied
func TestTSPOIntegrationFailsClosedWhenBackendErrors(t *testing.T) {
	tool := tsPoGitTool()
	client := &stubClient{err: errors.New("OPA unreachable")}
	// The run completes (no abort): tsPoGenerateGit fails the test on an error.
	res := tsPoGenerateGit(t, tool, OPAPolicy(client, OPAPolicyOptions{Path: "agent/call/decision"}))
	if *tool.executed != 0 {
		t.Fatalf("executions = %d, want 0", *tool.executed)
	}
	result, ok := tsPoToolResult(tsPoToolMessage(t, res.ResponseMessages))
	if !ok || result.Output == nil || result.Output.Type != types.ToolResultOutputExecutionDenied {
		t.Errorf("tool result = %+v, want execution-denied", result)
	}
}

// ---- describe.each 'opaPolicy end-to-end with several tool calls in one response (%s)' ----

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > enforces a running total across the tool calls of one response
func TestTSPOIntegrationRunningTotalAcrossOneResponse(t *testing.T) {
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			budget := func(in DefaultOPAInput) map[string]any { return tsPoBudget(in, 100) }
			got := tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{tsPoCharge(60), tsPoCharge(60)}}, policy: budget})
			tsPoExpect(t, got, []string{"charge(60)"}, 0)
			got = tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{tsPoCharge(40), tsPoCharge(40), tsPoCharge(30)}}, policy: budget})
			tsPoExpect(t, got, []string{"charge(40)", "charge(40)"}, 0)
		})
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > enforces a running total when tool call IDs repeat in every response
func TestTSPOIntegrationRunningTotalWhenToolCallIDsRepeat(t *testing.T) {
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			got := tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{tsPoCharge(60)}, {tsPoCharge(30), tsPoCharge(30)}},
				policy: func(in DefaultOPAInput) map[string]any { return tsPoBudget(in, 100) }, repeatIDs: true})
			tsPoExpect(t, got, []string{"charge(60)", "charge(30)"}, 0)
		})
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > enforces a running total when a tool call reuses the ID of an approved tool call
func TestTSPOIntegrationRunningTotalWhenCallReusesApprovedID(t *testing.T) {
	// The conversation ends with the approval of a tool call that the provider
	// runs, so the SDK adds no result for it. The new response numbers its tool
	// calls from zero again.
	history := []types.Message{
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "call-0", ToolName: "providerAction", Input: "{}", Arguments: map[string]interface{}{}, ProviderExecuted: true},
			types.ToolApprovalRequestContent{ApprovalID: "approval-0", ToolCallID: "call-0"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolApprovalResponseContent{ApprovalID: "approval-0", Approved: true, ProviderExecuted: true},
		}},
	}
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			got := tsPoRun(t, tsPoRunOptions{api: api, history: history, responses: [][]tsPoCall{{tsPoCharge(60), tsPoCharge(60)}}, repeatIDs: true,
				policy: func(in DefaultOPAInput) map[string]any {
					if in.Tool["name"] == "charge" {
						return tsPoBudget(in, 100)
					}
					return map[string]any{"decision": "allow"}
				}})
			tsPoExpect(t, got, []string{"charge(60)"}, 0)
		})
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > keeps the tool calls of separate runs apart when prepareStep returns the same messages array
func TestTSPOIntegrationSeparateRunsWithSharedPreparedMessages(t *testing.T) {
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			// One policy and one prepared messages array serve every run.
			prepared := []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "perform the requested actions"}}}}
			approval := tsPoNewApproval(func(in DefaultOPAInput) map[string]any { return tsPoBudget(in, 100) })
			runOnce := func() tsPoOutcome {
				return tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{tsPoCharge(60)}, {tsPoCharge(30)}}, approval: approval,
					prepareStep: func(_ context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions {
						step.Messages = prepared
						return step
					}})
			}
			// The second run must not be charged for the tool calls of the first.
			tsPoExpect(t, runOnce(), []string{"charge(60)", "charge(30)"}, 0)
			tsPoExpect(t, runOnce(), []string{"charge(60)", "charge(30)"}, 0)
		})
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > enforces a running total across successive responses
func TestTSPOIntegrationRunningTotalAcrossSuccessiveResponses(t *testing.T) {
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			got := tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{tsPoCharge(60)}, {tsPoCharge(60)}},
				policy: func(in DefaultOPAInput) map[string]any { return tsPoBudget(in, 100) }})
			tsPoExpect(t, got, []string{"charge(60)"}, 0)
		})
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > asks for user approval for a later tool call of one response
func TestTSPOIntegrationAsksApprovalForLaterCallOfOneResponse(t *testing.T) {
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			got := tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{tsPoCharge(60), tsPoCharge(60)}}, policy: tsPoApprovalPolicy})
			tsPoExpect(t, got, []string{"charge(60)"}, 1)
		})
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > runs the tool calls of one response that a user approved
func TestTSPOIntegrationRunsToolCallsAUserApproved(t *testing.T) {
	// "Charges above 50 need a human. Charges may total at most 200."
	policy := func(in DefaultOPAInput) map[string]any {
		if d := tsPoBudget(in, 200); d["decision"] == "deny" {
			return d
		}
		if tsPoAmount(in.Args) > 50 {
			return map[string]any{"decision": "requires-approval"}
		}
		return map[string]any{"decision": "allow"}
	}
	responses := [][]tsPoCall{{tsPoCharge(60), tsPoCharge(70)}}
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			tsPoExpect(t, tsPoRun(t, tsPoRunOptions{api: api, responses: responses, policy: policy}), nil, 2)
			// The SDK evaluates the approved tool calls again before it runs
			// them. The messages then contain both tool calls, which must not be
			// counted a second time: 60 + 70 + 70 fits the budget, 60 + 70 + 60
			// + 70 would not.
			got := tsPoRun(t, tsPoRunOptions{api: api, responses: responses, policy: policy, approvePend: true})
			tsPoExpect(t, got, []string{"charge(60)", "charge(70)"}, 0)
		})
	}
}

// TS: packages/policy-opa/src/opa/opa-policy.integration.test.ts :: opaPolicy end-to-end with several tool calls in one response (%s) > does not let a tool call that has not run satisfy a prerequisite
func TestTSPOIntegrationUnrunCallDoesNotSatisfyPrerequisite(t *testing.T) {
	attest := tsPoCall{toolName: "attest", input: map[string]interface{}{}}
	protected := tsPoCall{toolName: "protectedAction", input: map[string]interface{}{}}
	for _, api := range tsPoAPIs {
		t.Run(api, func(t *testing.T) {
			got := tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{attest, protected}}, policy: tsPoPrerequisitePolicy})
			tsPoExpect(t, got, []string{"attest()"}, 0)
			got = tsPoRun(t, tsPoRunOptions{api: api, responses: [][]tsPoCall{{attest}, {protected}}, policy: tsPoPrerequisitePolicy})
			tsPoExpect(t, got, []string{"attest()", "protectedAction()"}, 0)
		})
	}
}
