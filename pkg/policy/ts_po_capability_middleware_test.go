package policy

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/testutil"
)

func capFunctionTool(name string) types.Tool { return types.Tool{Name: name, Description: name} }

// capProviderTool is TS providerTool(id, name): a provider-defined tool whose
// dotted id and bare name are both matchable.
func capProviderTool(id, name string) types.Tool {
	return types.Tool{Name: name, Type: types.ToolTypeProviderDefined, ProviderID: id}
}

func capTransform(t *testing.T, client PolicyClient, path string, params *provider.GenerateOptions) *provider.GenerateOptions {
	t.Helper()
	mw := OPACapabilityMiddleware(client, CapabilityMiddlewareOptions{Path: path})
	out, err := mw.TransformParams(context.Background(), "generate", params, &testutil.MockLanguageModel{ModelName: "mock"})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func capNames(tools []types.Tool) []string {
	names := []string{}
	for _, tool := range tools {
		if tool.Type == types.ToolTypeProviderDefined {
			names = append(names, tool.ProviderID)
		} else {
			names = append(names, tool.Name)
		}
	}
	return names
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > filters tools to the OPA allowlist when given a string[]
func TestTSPOCapabilityFiltersToStringListAllowlist(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capFunctionTool("search"), capFunctionTool("writeFile"), capFunctionTool("readDocs"), capFunctionTool("deleteRepo")}}
	out := capTransform(t, &stubClient{result: []any{"search", "readDocs"}}, "agent/tools/allowed", params)
	if got := capNames(out.Tools); !reflect.DeepEqual(got, []string{"search", "readDocs"}) {
		t.Fatalf("tools = %v", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > keeps a provider tool whose dotted id is allowlisted
func TestTSPOCapabilityKeepsProviderToolByDottedID(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capProviderTool("openai.web_search_preview", "web_search_preview"), capProviderTool("openai.file_search", "file_search")}}
	out := capTransform(t, &stubClient{result: []any{"openai.web_search_preview"}}, "agent/tools/allowed", params)
	if got := capNames(out.Tools); !reflect.DeepEqual(got, []string{"openai.web_search_preview"}) {
		t.Fatalf("tools = %v", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > keeps a provider tool whose bare name is allowlisted (not just the id)
func TestTSPOCapabilityKeepsProviderToolByBareName(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capProviderTool("openai.web_search_preview", "web_search_preview"), capProviderTool("openai.file_search", "file_search")}}
	out := capTransform(t, &stubClient{result: []any{"web_search_preview"}}, "agent/tools/allowed", params)
	if got := capNames(out.Tools); !reflect.DeepEqual(got, []string{"openai.web_search_preview"}) {
		t.Fatalf("tools = %v", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > accepts the { tools: [...] } object form
func TestTSPOCapabilityAcceptsToolsObjectForm(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capFunctionTool("search"), capFunctionTool("writeFile")}}
	out := capTransform(t, &stubClient{result: map[string]any{"tools": []any{"search"}}}, "agent/tools/allowed", params)
	if got := capNames(out.Tools); !reflect.DeepEqual(got, []string{"search"}) {
		t.Fatalf("tools = %v", got)
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > drops every tool when the result is malformed (fail closed)
func TestTSPOCapabilityDropsEveryToolWhenResultMalformed(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capFunctionTool("search"), capFunctionTool("readDocs")}}
	out := capTransform(t, &stubClient{result: map[string]any{"result": "oops"}}, "p", params)
	if out.Tools != nil {
		t.Fatalf("tools = %v, want none", out.Tools)
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > drops every tool when the OPA client throws (fail closed)
func TestTSPOCapabilityDropsEveryToolWhenClientThrows(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capFunctionTool("search")}}
	out := capTransform(t, &stubClient{err: errors.New("OPA unreachable")}, "p", params)
	if out.Tools != nil {
		t.Fatalf("tools = %v, want none", out.Tools)
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > passes params through unchanged when no tools are present
func TestTSPOCapabilityPassesParamsThroughWithoutTools(t *testing.T) {
	client := &stubClient{}
	params := &provider.GenerateOptions{}
	out := capTransform(t, client, "p", params)
	if out != params {
		t.Fatal("params were copied")
	}
	if len(client.calls) != 0 {
		t.Fatalf("evaluate called %d times", len(client.calls))
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > preserves object identity when nothing was dropped
func TestTSPOCapabilityPreservesIdentityWhenNothingDropped(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capFunctionTool("search"), capFunctionTool("readDocs")}}
	out := capTransform(t, &stubClient{result: []any{"search", "readDocs"}}, "p", params)
	if out != params {
		t.Fatal("params were copied although no tool was dropped")
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > honors a custom toInput transformer
func TestTSPOCapabilityHonorsCustomToInput(t *testing.T) {
	client := &stubClient{result: []any{"search"}}
	mw := OPACapabilityMiddleware(client, CapabilityMiddlewareOptions{
		Path: "p",
		ToInput: func(params *provider.GenerateOptions) any {
			return map[string]any{"identity": params.ProviderOptions["identity"]}
		},
	})
	params := &provider.GenerateOptions{
		Tools:           []types.Tool{capFunctionTool("search")},
		ProviderOptions: map[string]interface{}{"identity": map[string]any{"role": "oncall"}},
	}
	if _, err := mw.TransformParams(context.Background(), "generate", params, &testutil.MockLanguageModel{ModelName: "mock"}); err != nil {
		t.Fatal(err)
	}
	want := stubCall{path: "p", input: map[string]any{"identity": map[string]any{"role": "oncall"}}}
	if len(client.calls) != 1 || !reflect.DeepEqual(client.calls[0], want) {
		t.Fatalf("evaluate calls = %+v, want [%+v]", client.calls, want)
	}
}

// TS: packages/policy-opa/src/opa/opa-capability-middleware.test.ts :: opaCapabilityMiddleware > returns empty tools array when allowlist matches nothing
func TestTSPOCapabilityReturnsEmptyToolsWhenAllowlistMatchesNothing(t *testing.T) {
	params := &provider.GenerateOptions{Tools: []types.Tool{capFunctionTool("search"), capFunctionTool("readDocs")}}
	out := capTransform(t, &stubClient{result: []any{"somethingElse"}}, "p", params)
	if out.Tools == nil || len(out.Tools) != 0 {
		t.Fatalf("tools = %#v, want an empty non-nil slice", out.Tools)
	}
}
