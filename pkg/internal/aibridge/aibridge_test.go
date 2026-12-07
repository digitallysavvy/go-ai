package aibridge_test

import (
	"context"
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"sort"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/aibridge"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// aibridge declares function variables only; pkg/ai fills them in its init
// (pkg/ai/aibridge.go). A nil hook would panic pkg/agent and pkg/workflow at
// run time, so the contract tested here is "importing pkg/ai wires every hook".

func hooks() map[string]interface{} {
	return map[string]interface{}{
		"ProviderToolResultsFromContent":    aibridge.ProviderToolResultsFromContent,
		"ProviderErrorResultsAsToolErrors":  aibridge.ProviderErrorResultsAsToolErrors,
		"SuccessfulToolResults":             aibridge.SuccessfulToolResults,
		"MessagesForModel":                  aibridge.MessagesForModel,
		"ValidateToolResultParts":           aibridge.ValidateToolResultParts,
		"ResolveContentFiles":               aibridge.ResolveContentFiles,
		"ResolveContentFilesWith":           aibridge.ResolveContentFilesWith,
		"CheckToolChoiceViolation":          aibridge.CheckToolChoiceViolation,
		"EmptyProviderResults":              aibridge.EmptyProviderResults,
		"WorkflowBlockedToolStep":           aibridge.WorkflowBlockedToolStep,
		"WorkflowBlockedResponse":           aibridge.WorkflowBlockedResponse,
		"InvokeToolInputCallbacks":          aibridge.InvokeToolInputCallbacks,
		"MarkDynamicToolResults":            aibridge.MarkDynamicToolResults,
		"InvalidToolCallInput":              aibridge.InvalidToolCallInput,
		"ParseToolCallWithInputSchemaInput": aibridge.ParseToolCallWithInputSchemaInput,
		"ValidateToolContext":               aibridge.ValidateToolContext,
		"ResolveToolApproval":               aibridge.ResolveToolApproval,
		"ResumeToolApprovals":               aibridge.ResumeToolApprovals,
		"WrapGatewayError":                  aibridge.WrapGatewayError,
		"SetWorkflowStreamHooks":            aibridge.SetWorkflowStreamHooks,
		"SetCallerRootStart":                aibridge.SetCallerRootStart,
		"CallerRootStart":                   aibridge.CallerRootStart,
		"StreamTextHasOutputSpec":           aibridge.StreamTextHasOutputSpec,
	}
}

func TestEveryHookIsWiredByPkgAI(t *testing.T) {
	for name, fn := range hooks() {
		t.Run(name, func(t *testing.T) {
			v := reflect.ValueOf(fn)
			if v.Kind() != reflect.Func || v.IsNil() {
				t.Fatalf("aibridge.%s is not set after importing pkg/ai", name)
			}
		})
	}
}

// The table above must list every variable the package declares, so a hook
// added later cannot go untested.
func TestHookTableListsEveryDeclaredVariable(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "aibridge.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var declared []string
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok || gd.Tok != token.VAR {
			continue
		}
		for _, s := range gd.Specs {
			for _, n := range s.(*ast.ValueSpec).Names {
				declared = append(declared, n.Name)
			}
		}
	}
	var listed []string
	for name := range hooks() {
		listed = append(listed, name)
	}
	sort.Strings(declared)
	sort.Strings(listed)
	if !reflect.DeepEqual(declared, listed) {
		t.Fatalf("declared hooks %v\nlisted hooks   %v", declared, listed)
	}
}

// TS StepResult.toolResults is content.filter(part => part.type ===
// 'tool-result') (packages/ai/src/generate-text/step-result.ts:419-421): a
// failed call is a tool-error part and is not in it.
func TestSuccessfulToolResultsDropsFailures(t *testing.T) {
	yes := true
	no := false
	ok1 := types.ToolResult{ToolCallID: "1"}
	ok2 := types.ToolResult{ToolCallID: "2", IsError: &no}
	failed := types.ToolResult{ToolCallID: "3", Error: errors.New("boom")}
	flagged := types.ToolResult{ToolCallID: "4", IsError: &yes}
	tests := []struct {
		name string
		in   []types.ToolResult
		want []string
	}{
		{"nil", nil, nil},
		{"all ok", []types.ToolResult{ok1, ok2}, []string{"1", "2"}},
		{"error dropped", []types.ToolResult{ok1, failed, ok2}, []string{"1", "2"}},
		{"provider IsError dropped", []types.ToolResult{flagged, ok1}, []string{"1"}},
		{"all failed", []types.ToolResult{failed, flagged}, []string{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := aibridge.SuccessfulToolResults(tt.in)
			var ids []string
			for _, r := range got {
				ids = append(ids, r.ToolCallID)
			}
			if len(ids) != len(tt.want) || (len(ids) > 0 && !reflect.DeepEqual(ids, tt.want)) {
				t.Fatalf("ids = %v, want %v", ids, tt.want)
			}
		})
	}
}

func TestMarkDynamicToolResults(t *testing.T) {
	results := []types.ToolResult{{ToolCallID: "a"}, {ToolCallID: "b"}, {ToolCallID: "c", Dynamic: true}, {ToolCallID: "orphan"}}
	calls := []types.ToolCall{{ID: "a", Dynamic: true}, {ID: "b"}, {ID: "c"}}
	aibridge.MarkDynamicToolResults(results, calls)
	want := []bool{true, false, true, false}
	for i, r := range results {
		if r.Dynamic != want[i] {
			t.Errorf("result %q Dynamic = %v, want %v", r.ToolCallID, r.Dynamic, want[i])
		}
	}
}

func TestCallerRootStartRoundTrip(t *testing.T) {
	type key struct{}
	internal := &ai.InternalOptions{}
	if aibridge.CallerRootStart(internal) != nil {
		t.Fatal("a fresh InternalOptions has a caller root start")
	}
	aibridge.SetCallerRootStart(internal, func(ctx context.Context) context.Context {
		return context.WithValue(ctx, key{}, "root")
	})
	fn := aibridge.CallerRootStart(internal)
	if fn == nil {
		t.Fatal("CallerRootStart = nil after SetCallerRootStart")
	}
	if got := fn(context.Background()).Value(key{}); got != "root" {
		t.Fatalf("ctx value = %v", got)
	}
	// Values of the wrong type are ignored instead of panicking.
	for _, bad := range []interface{}{nil, "x", 3, (*ai.InternalOptions)(nil), ai.InternalOptions{}} {
		aibridge.SetCallerRootStart(bad, func(ctx context.Context) context.Context { return ctx })
		if aibridge.CallerRootStart(bad) != nil {
			t.Fatalf("CallerRootStart(%#v) != nil", bad)
		}
	}
}

func TestStreamTextHasOutputSpecRejectsForeignValues(t *testing.T) {
	for _, in := range []interface{}{nil, "x", 1, (*ai.StreamTextResult)(nil), &ai.StreamTextResult{}} {
		if aibridge.StreamTextHasOutputSpec(in) {
			t.Fatalf("StreamTextHasOutputSpec(%#v) = true", in)
		}
	}
}

func TestWrapGatewayErrorKeepsOtherErrors(t *testing.T) {
	in := errors.New("plain failure")
	if got := aibridge.WrapGatewayError(in); got != in {
		t.Fatalf("got %v, want the same error", got)
	}
	if got := aibridge.WrapGatewayError(nil); got != nil {
		t.Fatalf("WrapGatewayError(nil) = %v", got)
	}
}

func TestStreamDoneInfoZeroValue(t *testing.T) {
	var info aibridge.StreamDoneInfo
	if info.Err != nil || info.Steps != nil || info.Text != "" || info.FinishReason != "" || !reflect.DeepEqual(info.Usage, types.Usage{}) {
		t.Fatalf("zero StreamDoneInfo not empty: %+v", info)
	}
}
