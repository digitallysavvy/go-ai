package responses

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

// Ports of cases of packages/openai/src/responses/openai-responses-prepare-tools.test.ts.
// Go idiom: `rejects.toThrow(msg)` is an error whose text contains msg.

func tsportPTProviderTool(id, name string, args map[string]interface{}) types.Tool {
	return types.Tool{Name: name, Type: types.ToolTypeProviderDefined, ProviderID: id, ProviderArgs: args}
}

// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > MCP tools > should reject missing MCP targets: %j
func TestTSPortPrepareToolsRejectsMissingMCPTargets(t *testing.T) {
	// Go idiom: a JS `undefined` property is an absent key / unset typed field
	// (a nil map value would be JSON null, which TS rejects as a type error).
	for name, tool := range map[string]types.Tool{
		"missing-target":    tsportPTProviderTool("openai.mcp", "mcp", map[string]interface{}{"serverLabel": "missing-target"}),
		"undefined-targets": openaitool.MCP(openaitool.MCPConfig{ServerLabel: "undefined-targets"}),
	} {
		t.Run(name, func(t *testing.T) {
			_, err := PrepareToolsWithError([]types.Tool{tool})
			if err == nil || !strings.Contains(err.Error(), "One of serverUrl, connectorId, or tunnelId must be provided.") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > MCP tools > should reject a tunnel combined with another target: %j
func TestTSPortPrepareToolsRejectsTunnelWithAnotherTarget(t *testing.T) {
	for name, targets := range map[string]map[string]interface{}{
		"serverUrl":             {"serverUrl": "https://example.com/mcp"},
		"connectorId":           {"connectorId": "connector_example"},
		"serverUrl+connectorId": {"serverUrl": "https://example.com/mcp", "connectorId": "connector_example"},
	} {
		t.Run(name, func(t *testing.T) {
			args := map[string]interface{}{"serverLabel": "ambiguous-target", "tunnelId": "tunnel_0123456789abcdef0123456789abcdef"}
			for k, v := range targets {
				args[k] = v
			}
			_, err := PrepareToolsWithError([]types.Tool{tsportPTProviderTool("openai.mcp", "mcp", args)})
			if err == nil || !strings.Contains(err.Error(), "tunnelId cannot be combined with serverUrl or connectorId.") {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > image generation > %s quality > should pass %s quality
func TestTSPortPrepareToolsImageGenerationQuality(t *testing.T) {
	for _, model := range []string{"gpt-image-2.5-flare", "gpt-image-2.5-sunburst"} {
		for _, quality := range []string{"xhigh", "max"} {
			t.Run(model+"/"+quality, func(t *testing.T) {
				defs, err := PrepareToolsWithError([]types.Tool{openaitool.ImageGeneration(openaitool.ImageGenerationConfig{Model: model, Quality: quality})})
				if err != nil {
					t.Fatal(err)
				}
				raw, _ := json.Marshal(defs)
				var got []map[string]interface{}
				if err := json.Unmarshal(raw, &got); err != nil || len(got) != 1 {
					t.Fatalf("defs = %s", raw)
				}
				if got[0]["type"] != "image_generation" || got[0]["model"] != model || got[0]["quality"] != quality {
					t.Fatalf("defs = %s", raw)
				}
			})
		}
	}
}

// TS: packages/openai/src/responses/openai-responses-prepare-tools.test.ts :: prepareResponsesTools > shell > should throw when a providerReference cannot be resolved for openai
func TestTSPortPrepareToolsShellProviderReferenceUnresolved(t *testing.T) {
	_, err := PrepareToolsWithError([]types.Tool{tsportPTProviderTool("openai.shell", "shell", map[string]interface{}{"environment": map[string]interface{}{
		"type":   "containerAuto",
		"skills": []interface{}{map[string]interface{}{"type": "skillReference", "providerReference": map[string]interface{}{"anthropic": "skill_abc"}}},
	}})})
	var nsr *providererrors.NoSuchProviderReferenceError
	if !errors.As(err, &nsr) {
		t.Fatalf("err = %v, want NoSuchProviderReferenceError", err)
	}
	if nsr.Provider != "openai" || !reflect.DeepEqual(map[string]string(nsr.Reference), map[string]string{"anthropic": "skill_abc"}) {
		t.Fatalf("provider = %q, reference = %#v", nsr.Provider, nsr.Reference)
	}
}
