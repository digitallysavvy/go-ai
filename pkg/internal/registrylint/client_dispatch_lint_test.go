package registrylint

import (
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"testing"
)

const clientDispatchTypesPath = "github.com/digitallysavvy/go-ai/pkg/provider/types"

type clientDispatchSite struct{ file, fn string }

// Inventory every read of the definition flag in the core loops. Keep these
// exact counts through staging. Migration deletes the provisional entries and
// re-evaluates the remaining definition-only gates against the shared rule.
var clientDispatchDefinitions = map[clientDispatchSite]string{
	{"pkg/internal/aibridge/client_dispatch.go", "IsClientToolCall"}: "shared classification",
	{"pkg/ai/generate.go", "isClientToolCall"}:                       "staged provisional core classification",
	{"pkg/agent/toolloop.go", "isClientAgentToolCall"}:               "staged provisional legacy classification",
	{"pkg/ai/generate.go", "GenerateText"}:                           "pending result also requires a deferred definition",
	{"pkg/ai/stream.go", "StreamTextResult.processStreamSteps"}:      "pending result also requires a deferred definition",
	{"pkg/ai/internal_options.go", "missingProviderResultCalls"}:     "missing-result continuation requires a deferred definition",
	{"pkg/agent/toolloop.go", "agentStepContinues"}:                  "pending result also requires a deferred definition",
	{"pkg/ai/content_parts.go", "validateToolResultParts"}:           "checks compatibility of an unmatched provider result",
	{"pkg/ai/tool_approval_resume.go", "validateStepToolResults"}:    "conversation validation exempts deferred definitions",
	{"pkg/agent/toolloop.go", "validateStepToolResults"}:             "legacy conversation validation exempts deferred definitions",
	{"pkg/ai/stream.go", "enrichStreamedToolResultForModelOutput"}:   "staged result attribution based on the definition",
	{"pkg/agent/toolloop.go", "ToolLoopAgent.runLoop"}:               "staged finish-reason executor suppression based on the definition",
}

// clientDispatchToolFlag uses the selections already resolved by the caller
// sweep. A result, call, or UI field with the same name is a different field.
func clientDispatchToolFlag(selection *types.Selection) bool {
	if selection == nil || selection.Obj().Name() != "ProviderExecuted" {
		return false
	}
	recv := types.Unalias(selection.Recv())
	if ptr, ok := recv.(*types.Pointer); ok {
		recv = types.Unalias(ptr.Elem())
	}
	named, ok := recv.(*types.Named)
	return ok && named.Obj().Name() == "Tool" && named.Obj().Pkg().Path() == clientDispatchTypesPath
}

func collectClientDispatchFlags(file string, parsed *ast.File, info *types.Info, got map[clientDispatchSite]int) {
	for _, decl := range parsed.Decls {
		fn := "<package-level>"
		if f, ok := decl.(*ast.FuncDecl); ok {
			fn = f.Name.Name
			if f.Recv != nil {
				fn = rlRecvName(f.Recv.List[0].Type) + "." + fn
			}
		}
		ast.Inspect(decl, func(node ast.Node) bool {
			if sel, ok := node.(*ast.SelectorExpr); ok && clientDispatchToolFlag(info.Selections[sel]) {
				got[clientDispatchSite{file, fn}]++
			}
			return true
		})
	}
}

func TestR128ClientDispatchInventory(t *testing.T) {
	r119hsHitsOnce(t)
	for site, n := range r119hsDispatchFlags {
		reason, registered := clientDispatchDefinitions[site]
		if !registered || n != 1 {
			t.Errorf("%s (%s): %d definition ProviderExecuted accesses, want one registered access (%s)", site.file, site.fn, n, reason)
		}
	}
	for site := range clientDispatchDefinitions {
		if r119hsDispatchFlags[site] == 0 {
			t.Errorf("%s (%s): stale definition ProviderExecuted access", site.file, site.fn)
		}
	}
}

func TestR128ClientDispatchDefinitionOnlyPlant(t *testing.T) {
	const src = `package types
type Tool struct { ProviderExecuted bool }
type ToolCall struct { ProviderExecuted bool }
type Alias = Tool
func dispatch(definition *Alias, call ToolCall) bool {
	return definition.ProviderExecuted || call.ProviderExecuted
}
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
	site := clientDispatchSite{file, "dispatch"}
	if len(got) != 1 || got[site] != 1 || clientDispatchDefinitions[site] != "" {
		t.Fatalf("definition-only dispatch was not detected as unregistered: %v", got)
	}
}
