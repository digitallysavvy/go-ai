package registrylint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

const (
	clientDispatchTypesPath  = "github.com/digitallysavvy/go-ai/pkg/provider/types"
	clientDispatchBridgePath = "github.com/digitallysavvy/go-ai/pkg/internal/aibridge"
)

type clientDispatchSite struct{ file, fn, kind string }

type clientDispatchRule struct {
	count  int
	reason string
}

// Raw call flags are permitted only at the recorded reads and writes for
// model-supplied flags, persisted content, or invalid calls. Execution and
// continuation sites must call the shared predicate.
var clientDispatchRules = map[clientDispatchSite]clientDispatchRule{
	{"pkg/ai/generate.go", "GenerateText", "dispatch"}:                         {2, "deferred tracking and step continuation"},
	{"pkg/ai/generate.go", "hasUnresolvedLocalToolCalls", "dispatch"}:          {1, "unresolved client calls"},
	{"pkg/ai/generate.go", "executeTools", "dispatch"}:                         {1, "local execution"},
	{"pkg/ai/stream.go", "StreamTextResult.processStreamSteps", "dispatch"}:    {2, "deferred tracking and step continuation"},
	{"pkg/ai/stream.go", "enrichStreamedToolResultForModelOutput", "dispatch"}: {1, "adapter result classification"},
	{"pkg/ai/content_parts.go", "withApprovedUnexecutedCalls", "dispatch"}:     {1, "approved unexecuted client calls"},
	{"pkg/ai/internal_options.go", "missingProviderResultCalls", "dispatch"}:   {1, "missing provider results"},
	{"pkg/ai/stream_eager_approval.go", "eagerApprovalChunks", "dispatch"}:     {1, "eager approval classification"},
	{"pkg/ai/tool_approval_resume.go", "resumeToolApprovals", "dispatch"}:      {1, "resumed local execution"},
	{"pkg/agent/toolloop.go", "ToolLoopAgent.executeTools", "dispatch"}:        {1, "legacy local execution"},
	{"pkg/agent/toolloop.go", "agentApprovedUnexecutedCalls", "dispatch"}:      {1, "legacy approved unexecuted client calls"},
	{"pkg/agent/toolloop.go", "agentStepContinues", "dispatch"}:                {1, "legacy step continuation"},
	{"pkg/agent/toolloop.go", "hasUnresolvedLocalAgentToolCalls", "dispatch"}:  {1, "legacy unresolved client calls"},
	{"pkg/agent/toolloop.go", "agentLoopStoppedBy", "dispatch"}:                {1, "legacy unresolved calls at stop"},
	{"pkg/workflow/workflow_agent.go", "workflowPausedStep", "dispatch"}:       {1, "pause detection for client calls"},

	{"pkg/internal/aibridge/client_dispatch.go", "IsClientToolCall", "definition"}:       {1, "shared deferred fallback"},
	{"pkg/ai/generate.go", "GenerateText", "definition"}:                                 {1, "deferred eligibility after call classification"},
	{"pkg/ai/stream.go", "StreamTextResult.processStreamSteps", "definition"}:            {1, "deferred eligibility after call classification"},
	{"pkg/ai/internal_options.go", "missingProviderResultCalls", "definition"}:           {1, "missing-result deferred eligibility"},
	{"pkg/agent/toolloop.go", "agentStepContinues", "definition"}:                        {1, "legacy deferred eligibility"},
	{"pkg/ai/content_parts.go", "validateToolResultParts", "definition"}:                 {1, "validates an unmatched provider result"},
	{"pkg/ai/tool_approval_resume.go", "validateStepToolResults", "definition"}:          {1, "prompt history exemptions"},
	{"pkg/agent/toolloop.go", "validateStepToolResults", "definition"}:                   {1, "legacy prompt history exemptions"},
	{"pkg/workflow/workflow_agent.go", "validateWorkflowToolResults", "definition"}:      {1, "workflow prompt history exemptions"},
	{"pkg/workflow/serializable_schema.go", "SerializeToolSetWithOptions", "definition"}: {3, "serializes the definition and provider identity"},

	{"pkg/internal/aibridge/client_dispatch.go", "IsClientToolCall", "raw call flag"}:         {1, "authoritative provider call flag"},
	{"pkg/ai/generate.go", "withoutInvalidCallToolMetadata", "raw call flag"}:                 {1, "invalid call metadata"},
	{"pkg/ai/generate.go", "invalidClientToolCalls", "raw call flag"}:                         {1, "invalid call classification"},
	{"pkg/ai/generate.go", "invalidToolErrorsFirst", "raw call flag"}:                         {1, "invalid call ordering"},
	{"pkg/ai/generate.go", "executeTools", "raw call flag"}:                                   {3, "invalid and missing definitions, and raw result metadata"},
	{"pkg/ai/stream.go", "StreamTextResult.processStreamSteps", "raw call flag"}:              {1, "invalid stream call"},
	{"pkg/ai/stream.go", "enrichStreamedToolResultForModelOutput", "raw call flag"}:           {2, "fill result call metadata"},
	{"pkg/ai/stream.go", "StreamTextResult.readAllLegacy", "raw call flag"}:                   {1, "copies the model call flag into legacy stream content"},
	{"pkg/ai/ui_message_stream.go", "ToUIMessageStream", "raw call flag"}:                     {1, "filter recorded stream parts"},
	{"pkg/ai/ui_message_stream.go", "convertProviderChunkToUIMessageChunks", "raw call flag"}: {7, "render raw call flags and errors in UI chunks"},
	{"pkg/ai/internal_options.go", "workflowBlockedResponse", "raw call flag"}:                {1, "invalid call in blocked response"},
	{"pkg/ai/tool_call_pipeline.go", "parseToolCallWithRepair", "raw call flag"}:              {1, "raw dynamic call parsing"},
	{"pkg/ai/tool_call_pipeline.go", "doParseToolCall", "raw call flag"}:                      {1, "raw dynamic call lookup"},
	{"pkg/ai/tool_call_pipeline.go", "parseProviderExecutedDynamicToolCall", "raw call flag"}: {1, "records provider execution on parsed dynamic calls"},
	{"pkg/ai/content_parts.go", "contentPartFromToolCall", "raw call flag"}:                   {1, "copies raw flag into content"},
	{"pkg/ai/stream_transform_record.go", "toolCallContentOf", "raw call flag"}:               {1, "records raw flag in transform output"},
	{"pkg/ai/tool_approval_resume.go", "resumeToolApprovals", "raw call flag"}:                {3, "approval history and denial framing"},
	{"pkg/ai/tool_approval_resume.go", "messagesForModel", "raw call flag"}:                   {4, "persisted provider approval history"},
	{"pkg/agent/toolloop.go", "ToolLoopAgent.executeTools", "raw call flag"}:                  {3, "legacy invalid or missing tool and raw metadata"},
	{"pkg/agent/toolloop.go", "agentContentPartFromToolCall", "raw call flag"}:                {1, "legacy raw flag serialization"},
	{"pkg/agent/toolloop.go", "agentInvalidToolErrorsFirst", "raw call flag"}:                 {1, "legacy invalid call ordering"},
	{"pkg/agent/toolloop.go", "agentHasProviderApprovalRequest", "raw call flag"}:             {2, "persisted legacy approval history"},
	{"pkg/workflow/workflow_agent.go", "processWorkflowApprovalResume", "raw call flag"}:      {4, "persisted workflow approvals and denials"},
	{"pkg/workflow/workflow_agent.go", "workflowNoteApprovalRequest", "raw call flag"}:        {1, "records workflow approval requests"},
}

func clientDispatchFlag(selection *types.Selection) string {
	if selection == nil || selection.Obj().Name() != "ProviderExecuted" {
		return ""
	}
	recv := types.Unalias(selection.Recv())
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = types.Unalias(ptr.Elem())
	}
	named, ok := recv.(*types.Named)
	if !ok || named.Obj().Pkg() == nil || named.Obj().Pkg().Path() != clientDispatchTypesPath {
		return ""
	}
	switch named.Obj().Name() {
	case "Tool":
		return "definition"
	case "ToolCall":
		return "raw call flag"
	}
	return ""
}

// Reuse caller-sweep type information so aliases and unrelated fields with
// the same spelling are distinguished by their types.
func collectClientDispatchFlags(file string, parsed *ast.File, info *types.Info, got map[clientDispatchSite]int) {
	direct := map[*ast.Ident]bool{}
	for _, decl := range parsed.Decls {
		fn := "<package-level>"
		if f, ok := decl.(*ast.FuncDecl); ok {
			fn = f.Name.Name
			if f.Recv != nil {
				fn = rlRecvName(f.Recv.List[0].Type) + "." + fn
			}
		}
		ast.Inspect(decl, func(node ast.Node) bool {
			switch x := node.(type) {
			case *ast.CallExpr:
				switch callee := ast.Unparen(x.Fun).(type) {
				case *ast.Ident:
					direct[callee] = true
				case *ast.SelectorExpr:
					direct[callee.Sel] = true
				}
			case *ast.SelectorExpr:
				if kind := clientDispatchFlag(info.Selections[x]); kind != "" {
					got[clientDispatchSite{file, fn, kind}]++
				}
			case *ast.Ident:
				if x.Name == "IsClientToolCall" {
					if obj, ok := info.Uses[x].(*types.Func); ok && obj.Pkg().Path() == clientDispatchBridgePath {
						kind := "dispatch value"
						if direct[x] {
							kind = "dispatch"
						}
						got[clientDispatchSite{file, fn, kind}]++
					}
				}
			}
			return true
		})
	}
}

func TestR128ClientDispatchInventory(t *testing.T) {
	r119hsHitsOnce(t)
	for site, n := range r119hsDispatchFlags {
		if rule := clientDispatchRules[site]; n != rule.count {
			t.Errorf("%s (%s): %d %s accesses, want %d (%s)", site.file, site.fn, n, site.kind, rule.count, rule.reason)
		}
	}
	for site, rule := range clientDispatchRules {
		if r119hsDispatchFlags[site] == 0 {
			t.Errorf("%s (%s): missing %d %s accesses (%s)", site.file, site.fn, rule.count, site.kind, rule.reason)
		}
	}
}

func TestR128ClientDispatchBypassPlants(t *testing.T) {
	const src = `package types
type Tool struct { ProviderExecuted bool }
type ToolCall struct { ProviderExecuted bool }
type Result struct { ProviderExecuted bool }
type ToolAlias = Tool
type CallAlias = ToolCall
func definitionOnly(definition *ToolAlias) bool { return !definition.ProviderExecuted }
func callOnly(call CallAlias) bool { return !call.ProviderExecuted }
func render(result Result) bool { return result.ProviderExecuted }
`
	const file = "pkg/agent/dispatch_regression.go"
	fset := token.NewFileSet()
	parsed, err := parser.ParseFile(fset, file, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	info := &types.Info{Selections: map[*ast.SelectorExpr]*types.Selection{}}
	var config types.Config
	if _, err := config.Check(clientDispatchTypesPath, fset, []*ast.File{parsed}, info); err != nil {
		t.Fatal(err)
	}
	got := map[clientDispatchSite]int{}
	collectClientDispatchFlags(file, parsed, info, got)
	definition := clientDispatchSite{file, "definitionOnly", "definition"}
	call := clientDispatchSite{file, "callOnly", "raw call flag"}
	if len(got) != 2 || got[definition] != 1 || got[call] != 1 {
		t.Fatalf("unexpected bypass inventory: %v", got)
	}
	for site := range got {
		if clientDispatchRules[site].count != 0 {
			t.Errorf("bypass unexpectedly registered: %+v", site)
		}
	}
}
