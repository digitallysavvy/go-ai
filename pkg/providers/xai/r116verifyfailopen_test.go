package xai

import (
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Contract: a restriction of an xAI provider tool, in any spelling a caller
// might use in ProviderArgs, reaches the wire (as the wire key) or the call
// fails. Never silently dropped.
func TestR116verifyfailopenXAIRestrictionSpellings(t *testing.T) {
	type r struct {
		camel, wire string
		val         interface{}
	}
	tools := map[string][]r{
		"xai.web_search":  {{"allowedDomains", "allowed_domains", []interface{}{"a.example"}}, {"excludedDomains", "excluded_domains", []interface{}{"b.example"}}},
		"xai.x_search":    {{"allowedXHandles", "allowed_x_handles", []interface{}{"a"}}, {"excludedXHandles", "excluded_x_handles", []interface{}{"b"}}, {"fromDate", "from_date", "2024-01-01"}, {"toDate", "to_date", "2024-02-01"}},
		"xai.file_search": {{"maxNumResults", "max_num_results", float64(3)}},
		"xai.mcp":         {{"allowedTools", "allowed_tools", []interface{}{"a"}}},
	}
	for id, rs := range tools {
		for _, x := range rs {
			for _, key := range []string{x.camel, x.wire, strings.ToUpper(x.camel[:1]) + x.camel[1:], strings.ReplaceAll(x.wire, "_", "-"), x.camel + "s", strings.ToLower(x.camel)} {
				t.Run(fmt.Sprintf("%s/%s", id, key), func(t *testing.T) {
					args := map[string]interface{}{key: x.val}
					switch id {
					case "xai.mcp":
						args["serverUrl"] = "https://m.example"
					case "xai.file_search":
						args["vectorStoreIds"] = []interface{}{"v"}
					}
					tool := types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: id, Name: id, ProviderArgs: args}
					if err := validateXAIResponsesToolArgs([]types.Tool{tool}); err != nil {
						return
					}
					wire, _ := prepareXAIResponsesToolsWithWarnings([]types.Tool{tool})
					if len(wire) == 0 {
						return
					}
					m, _ := wire[0].(map[string]interface{})
					if _, ok := m[x.wire]; !ok {
						t.Errorf("restriction %s dropped: %#v", key, wire)
					}
				})
			}
		}
	}
}
