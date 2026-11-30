package workflow

// W11a (workflow): boundary x path tables.
//
// Boundary 1, "workflow-system-messages": a system-role message the caller puts
// in Messages never reaches the model unless the call opts in with
// AllowSystemInMessages (TS standardizePrompt). Paths: every exported entry point
// that takes messages (GenerateWithOptions, StreamWithOptions, Generate,
// Stream) x every way a message list is built (plain, after the user message,
// converted from UI messages, in an approval-continue state, after a tool
// result) x with and without a PrepareCall hook. Oracle: a rejected call fails
// with UnsupportedSystemMessageError before any model call or tool execution;
// an opted-in call runs and the model sees the text once; System / Instructions
// always work.
//
// Boundary 2, "workflow-paused-tool-list": a step that calls a client-side tool
// (or one that needs approval) pauses the loop, whichever way the tool list was
// given. Paths: the list as agent Tools, call Tools, call ToolSet, PrepareCall
// and PrepareStep, in generate and stream. Oracle: every channel gives the same
// steps / step ends / executions as the static agent list (twin-path parity).
//
// A failure names the boundary, path and cell. To run one cell:
//
//	go test ./pkg/workflow -run 'TestBoundaryPaths/<boundary>/<cell>' -v
//
// TestBoundaryPathsEntryRegistry fails when WorkflowAgent gains an exported
// method that takes messages and it is not in bpEntries.

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

// bpModel records the system texts of every model call and calls a client tool
// first when toolCalls is set.
type bpModel struct {
	testutil.MockLanguageModel
	mu        sync.Mutex
	toolCalls []types.ToolCall
	calls     int
	systems   []string
}

func newBPModel(toolCalls ...types.ToolCall) *bpModel {
	m := &bpModel{toolCalls: toolCalls}
	m.DoGenerateFunc = func(_ context.Context, o *provider.GenerateOptions) (*types.GenerateResult, error) {
		if m.record(o) && len(m.toolCalls) > 0 {
			return &types.GenerateResult{FinishReason: types.FinishReasonToolCalls, ToolCalls: m.toolCalls}, nil
		}
		return &types.GenerateResult{Text: "done", FinishReason: types.FinishReasonStop}, nil
	}
	m.DoStreamFunc = func(_ context.Context, o *provider.GenerateOptions) (provider.TextStream, error) {
		if m.record(o) && len(m.toolCalls) > 0 {
			chunks := make([]provider.StreamChunk, 0, len(m.toolCalls)+1)
			for i := range m.toolCalls {
				chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeToolCall, ToolCall: &m.toolCalls[i]})
			}
			chunks = append(chunks, provider.StreamChunk{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonToolCalls})
			return testutil.NewMockTextStream(chunks), nil
		}
		return testutil.NewMockTextStream([]provider.StreamChunk{
			{Type: provider.ChunkTypeText, Text: "done"},
			{Type: provider.ChunkTypeFinish, FinishReason: types.FinishReasonStop},
		}), nil
	}
	return m
}

// record stores the system texts of the call; it reports whether it is the first call.
func (m *bpModel) record(o *provider.GenerateOptions) bool {
	var parts []string
	if o.Prompt.System != "" {
		parts = append(parts, o.Prompt.System)
	}
	for _, msg := range o.Prompt.Messages {
		if msg.Role == types.RoleSystem {
			for _, c := range msg.Content {
				if tc, ok := c.(types.TextContent); ok {
					parts = append(parts, tc.Text)
				}
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls++
	m.systems = append(m.systems, strings.Join(parts, "|"))
	return m.calls == 1
}

func (m *bpModel) seen() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.systems...)
}

func bpSystem(text string) types.Message {
	return types.Message{Role: types.RoleSystem, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

func bpUser(text string) types.Message {
	return types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: text}}}
}

func bpApproval() []types.Message {
	return []types.Message{
		bpUser("Weather?"),
		{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ToolCallContent{ToolCallID: "w1", ToolName: "getWeather", Arguments: map[string]interface{}{"city": "London"}},
			types.ToolApprovalRequestContent{ApprovalID: "a1", ToolCallID: "w1"},
		}},
		{Role: types.RoleTool, Content: []types.ContentPart{types.ToolApprovalResponseContent{ApprovalID: "a1", Approved: true}}},
	}
}

// bpEntry runs one entry point with a message list and options and returns the error.
type bpEntry struct {
	name string
	run  func(a *WorkflowAgent, msgs []types.Message, allow bool, system string) error
}

func bpEntries() []bpEntry {
	ctx := context.Background()
	drain := func(st *WorkflowStreamResult, err error) error {
		if err != nil {
			return err
		}
		_ = st.ConsumeStream()
		return st.Err()
	}
	return []bpEntry{
		{"GenerateWithOptions", func(a *WorkflowAgent, m []types.Message, allow bool, sys string) error {
			_, err := a.GenerateWithOptions(ctx, WorkflowGenerateOptions{Messages: m, AllowSystemInMessages: allow, System: sys})
			return err
		}},
		{"StreamWithOptions", func(a *WorkflowAgent, m []types.Message, allow bool, sys string) error {
			return drain(a.StreamWithOptions(ctx, WorkflowStreamOptions{Messages: m, AllowSystemInMessages: allow, System: sys}))
		}},
		{"Generate", func(a *WorkflowAgent, m []types.Message, allow bool, sys string) error {
			_, err := a.Generate(ctx, "", &agent.AgentGenerateOptions{Messages: m, AllowSystemInMessages: allow, System: sys})
			return err
		}},
		{"Stream", func(a *WorkflowAgent, m []types.Message, allow bool, sys string) error {
			return drain(a.Stream(ctx, "", &agent.AgentStreamOptions{AgentGenerateOptions: agent.AgentGenerateOptions{Messages: m, AllowSystemInMessages: allow, System: sys}}))
		}},
	}
}

func TestBoundaryPaths(t *testing.T) {
	t.Run("workflow-system-messages", func(t *testing.T) {
		uiSystem, err := ai.ConvertToModelMessages(context.Background(), []ai.UIMessage{
			{ID: "s", Role: ai.UIMessageRoleSystem, Parts: []ai.UIMessagePart{ai.TextUIPart{Text: "injected"}}},
			{ID: "u", Role: ai.UIMessageRoleUser, Parts: []ai.UIMessagePart{ai.TextUIPart{Text: "hi"}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		forms := []struct {
			name string
			msgs []types.Message
		}{
			{"system first", []types.Message{bpSystem("injected"), bpUser("hi")}},
			{"system after the user message", []types.Message{bpUser("hi"), bpSystem("injected")}},
			{"UI message with the system role", uiSystem},
			{"approval-continue, system first", append([]types.Message{bpSystem("injected")}, bpApproval()...)},
			{"approval-continue, system last", append(bpApproval(), bpSystem("injected"))},
			{"after a tool result", []types.Message{
				bpUser("hi"),
				{Role: types.RoleAssistant, Content: []types.ContentPart{types.ToolCallContent{ToolCallID: "c0", ToolName: "lookup", Arguments: map[string]interface{}{}}}},
				{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{ToolCallID: "c0", ToolName: "lookup", Output: &types.ToolResultOutput{Type: types.ToolResultOutputText, Value: "ok"}}}},
				bpSystem("injected"),
			}},
		}
		for _, entry := range bpEntries() {
			for _, hook := range []bool{false, true} {
				for _, f := range forms {
					name := entry.name + "/" + f.name
					if hook {
						name += "/PrepareCall"
					}
					t.Run(name, func(t *testing.T) {
						model := newBPModel()
						executed := 0
						cfg := WorkflowAgent{Model: model, Tools: []types.Tool{
							{Name: "getWeather", ToolApproval: true, Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
								executed++
								return "sunny", nil
							}},
							{Name: "lookup", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
								executed++
								return "ok", nil
							}},
						}}
						if hook {
							// A hook that does not touch the opt-in must not loosen the check.
							cfg.PrepareCall = func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
								o.Temperature = new(float64)
								return o, nil
							}
						}
						a, err := NewWorkflowAgent(cfg)
						if err != nil {
							t.Fatal(err)
						}
						err = entry.run(a, f.msgs, false, "")
						var target *promptutils.UnsupportedSystemMessageError
						if !errors.As(err, &target) {
							t.Fatalf("boundary workflow-system-messages, entry %s, form %q: err = %v, want UnsupportedSystemMessageError (a caller system message must need the opt-in)", entry.name, f.name, err)
						}
						if got := model.seen(); len(got) != 0 {
							t.Fatalf("entry %s, form %q: the model was called with system text %q before the check", entry.name, f.name, got)
						}
						if executed != 0 {
							t.Fatalf("entry %s, form %q: %d tools ran before the check", entry.name, f.name, executed)
						}
					})
				}
			}
			// The keep side: the opt-in and System work on every entry point.
			for _, hook := range []bool{false, true} {
				name := entry.name + "/opted in"
				if hook {
					name += "/PrepareCall"
				}
				t.Run(name, func(t *testing.T) {
					bpOptedIn(t, entry, hook)
				})
			}
			t.Run(entry.name+"/System option", func(t *testing.T) {
				model := newBPModel()
				a, err := NewWorkflowAgent(WorkflowAgent{Model: model})
				if err != nil {
					t.Fatal(err)
				}
				if err := entry.run(a, []types.Message{bpUser("hi")}, false, "be brief"); err != nil {
					t.Fatalf("entry %s with System: %v", entry.name, err)
				}
				if got := model.seen(); len(got) != 1 || got[0] != "be brief" {
					t.Fatalf("entry %s: the model saw system text %q, want exactly [be brief]", entry.name, got)
				}
			})
		}
	})

	// The other half of the boundary: a system message the AGENT puts in a later
	// step (PrepareStep) is not caller input; every streamed and generated step
	// sends it (TS do-stream-step.ts sends each step with allowSystemInMessages true).
	t.Run("workflow-system-messages/agent-added in a later step", func(t *testing.T) {
		for _, stream := range []bool{false, true} {
			mode := "generate"
			if stream {
				mode = "stream"
			}
			t.Run(mode, func(t *testing.T) {
				model := newBPModel(types.ToolCall{ID: "c1", ToolName: "lookup", Arguments: map[string]interface{}{}})
				a, err := NewWorkflowAgent(WorkflowAgent{Model: model, Tools: []types.Tool{{Name: "lookup", Execute: func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
					return "ok", nil
				}}}})
				if err != nil {
					t.Fatal(err)
				}
				prep := func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
					if o.StepNumber == 1 {
						o.Messages = append([]types.Message{bpSystem("step system")}, o.Messages...)
					}
					return o, nil
				}
				if stream {
					st, err := a.StreamWithOptions(context.Background(), WorkflowStreamOptions{Prompt: "hi", PrepareStep: prep})
					if err != nil {
						t.Fatal(err)
					}
					_ = st.ConsumeStream()
					if err := st.Err(); err != nil {
						t.Fatalf("a PrepareStep system message was rejected on a streamed step: %v", err)
					}
				} else if _, err := a.GenerateWithOptions(context.Background(), WorkflowGenerateOptions{Prompt: "hi", PrepareStep: prep}); err != nil {
					t.Fatalf("a PrepareStep system message was rejected on a generated step: %v", err)
				}
				if got := model.seen(); len(got) != 2 || got[0] != "" || got[1] != "step system" {
					t.Fatalf("system text per model call = %q, want [\"\" \"step system\"]", got)
				}
			})
		}
	})

	t.Run("workflow-paused-tool-list", bpPausedToolList)
}

// bpOptedIn: the call opts in to system messages (with or without a PrepareCall
// hook that leaves the options alone) and the model sees the text exactly once.
func bpOptedIn(t *testing.T, entry bpEntry, hook bool) {
	t.Helper()
	model := newBPModel()
	cfg := WorkflowAgent{Model: model}
	if hook {
		cfg.PrepareCall = func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
			o.Temperature = new(float64)
			return o, nil
		}
	}
	a, err := NewWorkflowAgent(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := entry.run(a, []types.Message{bpSystem("allowed"), bpUser("hi")}, true, ""); err != nil {
		t.Fatalf("entry %s with AllowSystemInMessages (PrepareCall hook: %v): %v", entry.name, hook, err)
	}
	if got := model.seen(); len(got) != 1 || got[0] != "allowed" {
		t.Fatalf("entry %s: the model saw system text %q, want exactly [allowed]", entry.name, got)
	}
}

// ---- boundary 2: the tool list through every channel ----

type bpStepResult struct{ steps, ends, executed int }

type bpPausedCase struct {
	name     string
	tools    []types.Tool
	calls    []types.ToolCall
	approval types.ToolApprovalConfig
}

func bpPausedToolList(t *testing.T) {
	params := map[string]interface{}{"type": "object", "properties": map[string]interface{}{"q": map[string]interface{}{"type": "string"}}}
	call := func(name string) []types.ToolCall {
		return []types.ToolCall{{ID: "1", ToolName: name, Arguments: map[string]interface{}{"q": "x"}}}
	}
	var executed int
	exec := func(context.Context, map[string]interface{}, types.ToolExecutionOptions) (interface{}, error) {
		executed++
		return "ok", nil
	}
	cases := []bpPausedCase{
		{name: "tool with execute runs", tools: []types.Tool{{Name: "t", Parameters: params, Execute: exec}}, calls: call("t")},
		{name: "client-side tool pauses", tools: []types.Tool{{Name: "t", Parameters: params}}, calls: call("t")},
		{name: "needsApproval pauses", tools: []types.Tool{{Name: "t", Parameters: params, Execute: exec, ToolApproval: true}}, calls: call("t")},
		{name: "configuration: user approval pauses", tools: []types.Tool{{Name: "t", Parameters: params, Execute: exec}},
			approval: map[string]interface{}{"t": types.ToolApprovalStatusUserApproval}, calls: call("t")},
		{name: "configuration: denied does not pause", tools: []types.Tool{{Name: "t", Parameters: params}},
			approval: map[string]interface{}{"t": types.ToolApprovalStatusDenied}, calls: call("t")},
		{name: "client-side next to an executable call", tools: []types.Tool{{Name: "t", Parameters: params, Execute: exec}, {Name: "ask", Parameters: params}},
			calls: []types.ToolCall{call("t")[0], {ID: "2", ToolName: "ask", Arguments: map[string]interface{}{"q": "x"}}}},
	}
	channels := []struct {
		name string
		// apply puts the tools in the channel: it returns the agent and the call options mutators.
		apply func(c bpPausedCase) (WorkflowAgent, func(*WorkflowStreamOptions), func(*WorkflowGenerateOptions))
	}{
		{"agent Tools", func(c bpPausedCase) (WorkflowAgent, func(*WorkflowStreamOptions), func(*WorkflowGenerateOptions)) {
			return WorkflowAgent{Tools: c.tools, ToolApproval: c.approval}, func(*WorkflowStreamOptions) {}, func(*WorkflowGenerateOptions) {}
		}},
		{"call Tools", func(c bpPausedCase) (WorkflowAgent, func(*WorkflowStreamOptions), func(*WorkflowGenerateOptions)) {
			return WorkflowAgent{ToolApproval: c.approval},
				func(o *WorkflowStreamOptions) { o.Tools = c.tools }, func(o *WorkflowGenerateOptions) { o.Tools = c.tools }
		}},
		{"call ToolSet", func(c bpPausedCase) (WorkflowAgent, func(*WorkflowStreamOptions), func(*WorkflowGenerateOptions)) {
			set := map[string]types.Tool{}
			for _, tl := range c.tools {
				set[tl.Name] = tl
			}
			return WorkflowAgent{ToolApproval: c.approval},
				func(o *WorkflowStreamOptions) { o.ToolSet = set }, func(o *WorkflowGenerateOptions) { o.ToolSet = set }
		}},
		{"PrepareCall", func(c bpPausedCase) (WorkflowAgent, func(*WorkflowStreamOptions), func(*WorkflowGenerateOptions)) {
			return WorkflowAgent{ToolApproval: c.approval, PrepareCall: func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				o.Tools = c.tools
				return o, nil
			}}, func(*WorkflowStreamOptions) {}, func(*WorkflowGenerateOptions) {}
		}},
		{"PrepareStep", func(c bpPausedCase) (WorkflowAgent, func(*WorkflowStreamOptions), func(*WorkflowGenerateOptions)) {
			prep := func(_ context.Context, o LanguageModelCallOptions) (LanguageModelCallOptions, error) {
				o.Tools = c.tools
				return o, nil
			}
			return WorkflowAgent{ToolApproval: c.approval},
				func(o *WorkflowStreamOptions) { o.PrepareStep = prep }, func(o *WorkflowGenerateOptions) { o.PrepareStep = prep }
		}},
	}
	run := func(t *testing.T, c bpPausedCase, channel int, stream bool) bpStepResult {
		t.Helper()
		executed = 0
		cfg, mutStream, mutGen := channels[channel].apply(c)
		cfg.Model = newBPModel(c.calls...)
		a, err := NewWorkflowAgent(cfg)
		if err != nil {
			t.Fatal(err)
		}
		var mu sync.Mutex
		ends := 0
		onEnd := func(context.Context, ai.OnStepFinishEvent) {
			mu.Lock()
			ends++
			mu.Unlock()
		}
		var steps int
		if stream {
			o := WorkflowStreamOptions{Prompt: "hi", OnStepEnd: onEnd}
			mutStream(&o)
			st, err := a.StreamWithOptions(context.Background(), o)
			if err != nil {
				t.Fatalf("StreamWithOptions: %v", err)
			}
			_ = st.ConsumeStream()
			steps = len(st.Steps())
		} else {
			o := WorkflowGenerateOptions{Prompt: "hi", OnStepEnd: onEnd}
			mutGen(&o)
			res, err := a.GenerateWithOptions(context.Background(), o)
			if err != nil {
				t.Fatalf("GenerateWithOptions: %v", err)
			}
			steps = len(res.Steps)
		}
		mu.Lock()
		defer mu.Unlock()
		return bpStepResult{steps, ends, executed}
	}
	for _, c := range cases {
		for _, stream := range []bool{false, true} {
			mode := "generate"
			if stream {
				mode = "stream"
			}
			t.Run(c.name+"/"+mode, func(t *testing.T) {
				base := run(t, c, 0, stream)
				for i := 1; i < len(channels); i++ {
					got := run(t, c, i, stream)
					if got != base {
						t.Errorf("boundary workflow-paused-tool-list, case %q (%s): channel %q gives steps/ends/executions %+v, the static agent list gives %+v (the twin paths must agree)", c.name, mode, channels[i].name, got, base)
					}
				}
			})
		}
	}
}

// ---- registry ----

// TestBoundaryPathsEntryRegistry fails when WorkflowAgent has an exported method
// that takes a message list or prompt and bpEntries (pkg/workflow/boundary_paths_test.go) has no entry.
func TestBoundaryPathsEntryRegistry(t *testing.T) {
	files := bpParseFiles(t, ".")
	var found []string
	for range 1 {
		for _, file := range files {
			for _, decl := range file.Decls {
				fn, ok := decl.(*ast.FuncDecl)
				if !ok || fn.Recv == nil || !fn.Name.IsExported() || len(fn.Recv.List) != 1 {
					continue
				}
				rt := fn.Recv.List[0].Type
				if star, ok := rt.(*ast.StarExpr); ok {
					rt = star.X
				}
				if id, ok := rt.(*ast.Ident); !ok || id.Name != "WorkflowAgent" {
					continue
				}
				// an entry point runs the model: its results are a result type of a run
				if fn.Type.Results == nil {
					continue
				}
				for _, r := range fn.Type.Results.List {
					text := types2string(r.Type)
					if strings.Contains(text, "WorkflowResult") || strings.Contains(text, "WorkflowStreamResult") {
						found = append(found, fn.Name.Name)
					}
				}
			}
		}
	}
	sort.Strings(found)
	have := map[string]bool{}
	for _, e := range bpEntries() {
		have[e.name] = true
	}
	for _, name := range found {
		if !have[name] {
			t.Errorf("WorkflowAgent.%s runs the model but has no entry in bpEntries (pkg/workflow/boundary_paths_test.go): add a bpEntry{%q, func(a, msgs, allow, system) error {...}} so the system-message boundary is checked on it", name, name)
		}
	}
	for name := range have {
		ok := false
		for _, f := range found {
			ok = ok || f == name
		}
		if !ok {
			t.Errorf("bpEntries lists %s, which is not an exported WorkflowAgent method returning a run result: remove the entry", name)
		}
	}
}

func types2string(e ast.Expr) string {
	switch x := e.(type) {
	case *ast.Ident:
		return x.Name
	case *ast.StarExpr:
		return types2string(x.X)
	case *ast.SelectorExpr:
		return types2string(x.X) + "." + x.Sel.Name
	}
	return ""
}

// bpParseFiles parses the non-test Go files of dir.
func bpParseFiles(t *testing.T, dir string) map[string]*ast.File {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files[name] = f
	}
	return files
}
