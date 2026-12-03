package responses

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
)

func r116vSpellings(camel string) []string {
	snake := ""
	for i, c := range camel {
		if c >= 'A' && c <= 'Z' && i > 0 {
			snake += "_"
		}
		snake += strings.ToLower(string(c))
	}
	return []string{camel, snake, strings.ToUpper(camel[:1]) + camel[1:], strings.ReplaceAll(snake, "_", "-"), camel + "s", strings.ToLower(camel)}
}

// Contract: a restriction in a TS-shaped OpenAI provider tool's args reaches
// the wire or the call fails: never silently dropped, at any nesting level.
func TestR116verifyfailopenOpenAIArgsRestrictionSpellings(t *testing.T) {
	type c struct {
		id    string
		build func(key string) map[string]interface{}
		must  string // a substring the wire JSON must contain when no error
	}
	list := []interface{}{"restrict.example"}
	cases := []c{
		{"openai.web_search", func(k string) map[string]interface{} {
			return map[string]interface{}{k: map[string]interface{}{"x": 1}}
		}, ""},
	}
	_ = cases
	type probe struct {
		id    string
		args  map[string]interface{}
		must  string
		label string
	}
	var probes []probe
	for _, k := range r116vSpellings("filters") {
		probes = append(probes, probe{"openai.web_search", map[string]interface{}{k: map[string]interface{}{"allowedDomains": list}}, "restrict.example", "web_search top " + k})
	}
	for _, k := range r116vSpellings("allowedDomains") {
		probes = append(probes, probe{"openai.web_search", map[string]interface{}{"filters": map[string]interface{}{k: list}}, "restrict.example", "web_search filters." + k})
	}
	for _, k := range r116vSpellings("blockedDomains") {
		probes = append(probes, probe{"openai.web_search", map[string]interface{}{"filters": map[string]interface{}{k: list}}, "restrict.example", "web_search filters." + k})
	}
	for _, k := range r116vSpellings("allowedDomains") {
		probes = append(probes, probe{"openai.web_search", map[string]interface{}{k: list}, "restrict.example", "web_search top " + k})
	}
	for _, k := range r116vSpellings("filters") {
		probes = append(probes, probe{"openai.file_search", map[string]interface{}{"vectorStoreIds": []interface{}{"v"}, k: map[string]interface{}{"key": "a", "type": "eq", "value": "restrict.example"}}, "restrict.example", "file_search " + k})
	}
	for _, k := range r116vSpellings("maxNumResults") {
		probes = append(probes, probe{"openai.file_search", map[string]interface{}{"vectorStoreIds": []interface{}{"v"}, k: float64(7)}, "7", "file_search " + k})
	}
	for _, k := range r116vSpellings("vectorStoreIds") {
		probes = append(probes, probe{"openai.file_search", map[string]interface{}{k: []interface{}{"vs_restrict"}}, "vs_restrict", "file_search " + k})
	}
	for _, k := range r116vSpellings("searchContextSize") {
		probes = append(probes, probe{"openai.web_search_preview", map[string]interface{}{k: "low"}, "low", "preview " + k})
	}
	for _, k := range r116vSpellings("networkPolicy") {
		probes = append(probes, probe{"openai.code_interpreter", map[string]interface{}{"container": map[string]interface{}{k: map[string]interface{}{"type": "allowlist", "allowedDomains": list}}}, "restrict.example", "code_interpreter " + k})
	}
	for _, k := range r116vSpellings("allowedDomains") {
		probes = append(probes, probe{"openai.code_interpreter", map[string]interface{}{"container": map[string]interface{}{"networkPolicy": map[string]interface{}{"type": "allowlist", k: list, "allowedDomains": nil}}}, "restrict.example", "code_interpreter np." + k})
	}
	for _, k := range r116vSpellings("environment") {
		probes = append(probes, probe{"openai.shell", map[string]interface{}{k: map[string]interface{}{"type": "containerAuto", "networkPolicy": map[string]interface{}{"type": "allowlist", "allowedDomains": list}}}, "restrict.example", "shell " + k})
	}
	for _, k := range r116vSpellings("networkPolicy") {
		probes = append(probes, probe{"openai.shell", map[string]interface{}{"environment": map[string]interface{}{"type": "containerAuto", k: map[string]interface{}{"type": "allowlist", "allowedDomains": list}}}, "restrict.example", "shell env " + k})
	}
	for _, k := range r116vSpellings("memoryLimit") {
		probes = append(probes, probe{"openai.shell", map[string]interface{}{"environment": map[string]interface{}{"type": "containerAuto", k: "1g"}}, "1g", "shell env " + k})
	}
	for _, k := range r116vSpellings("requireApproval") {
		probes = append(probes, probe{"openai.mcp", map[string]interface{}{"serverLabel": "x", "serverUrl": "https://m.example", k: "always"}, "always", "mcp " + k})
	}
	for _, k := range r116vSpellings("allowedTools") {
		probes = append(probes, probe{"openai.mcp", map[string]interface{}{"serverLabel": "x", "serverUrl": "https://m.example", k: []interface{}{"only_this"}}, "only_this", "mcp " + k})
	}
	for _, p := range probes {
		t.Run(fmt.Sprintf("%s", p.label), func(t *testing.T) {
			tool := types.Tool{Type: types.ToolTypeProviderDefined, ProviderID: p.id, Name: strings.TrimPrefix(p.id, "openai."), ProviderArgs: p.args}
			wire, err := PrepareToolsWithError([]types.Tool{tool})
			if err != nil {
				return
			}
			b, _ := json.Marshal(wire)
			if !strings.Contains(string(b), p.must) {
				t.Errorf("restriction dropped: %v -> %s", p.args, b)
			}
		})
	}
}

// Differential: a constructor tool carrying only its ProviderArgs (the form a
// workflow restores) must prepare to the same wire as the tool with its typed
// config: strict args objects must not reject the SDK's own spelling.
func TestR116verifyfailopenOpenAIConstructorArgsOnlyMatchesTyped(t *testing.T) {
	var ws openaitool.WebSearchConfig
	var fs openaitool.FileSearchConfig
	var ci openaitool.CodeInterpreterConfig
	var mcp openaitool.MCPConfig
	var ig openaitool.ImageGenerationConfig
	for _, p := range []struct {
		raw string
		to  interface{}
	}{
		{`{"externalWebAccess":true,"filters":{"allowedDomains":["a.example"],"blockedDomains":["b.example"]},"searchContextSize":"low","userLocation":{"type":"approximate","country":"US","city":"c","region":"r","timezone":"UTC"}}`, &ws},
		{`{"vectorStoreIds":["v"],"maxNumResults":3,"ranking":{"ranker":"auto","scoreThreshold":0.5},"filters":{"type":"and","filters":[{"key":"a","type":"eq","value":"x"},{"type":"or","filters":[{"key":"b","type":"in","value":["1","2"]}]}]}}`, &fs},
		{`{"container":{"fileIds":["f"],"memoryLimit":"1g","networkPolicy":{"type":"allowlist","allowedDomains":["a.example"],"domainSecrets":[{"domain":"a.example","name":"n","value":"v"}]}}}`, &ci},
		{`{"serverLabel":"x","serverUrl":"https://m.example","allowedTools":{"readOnly":true,"toolNames":["a"]},"requireApproval":{"never":{"toolNames":["a"]}},"headers":{"h":"v"},"authorization":"t","serverDescription":"d"}`, &mcp},
		{`{"action":"auto","background":"auto","inputFidelity":"low","moderation":"auto","outputCompression":50,"outputFormat":"png","partialImages":1,"quality":"high","size":"1024x1024","model":"m"}`, &ig},
	} {
		if err := json.Unmarshal([]byte(p.raw), p.to); err != nil {
			t.Fatal(err)
		}
	}
	tools := []types.Tool{openaitool.WebSearch(ws), openaitool.FileSearch(fs), openaitool.CodeInterpreter(ci), openaitool.MCP(mcp), openaitool.ImageGeneration(ig)}
	for _, tool := range tools {
		typed, err := PrepareToolsWithError([]types.Tool{tool})
		if err != nil {
			t.Errorf("%s typed: %v", tool.ProviderID, err)
			continue
		}
		if len(tool.ProviderArgs) == 0 {
			t.Errorf("%s: constructor left no ProviderArgs", tool.ProviderID)
			continue
		}
		argsOnly := types.Tool{Type: tool.Type, ProviderID: tool.ProviderID, Name: tool.Name, ProviderArgs: tool.ProviderArgs, ProviderExecuted: tool.ProviderExecuted}
		got, err := PrepareToolsWithError([]types.Tool{argsOnly})
		if err != nil {
			t.Errorf("%s args-only rejected: %v", tool.ProviderID, err)
			continue
		}
		a, _ := json.Marshal(typed)
		b, _ := json.Marshal(got)
		if string(a) != string(b) {
			t.Errorf("%s: args-only wire differs\n typed %s\n args  %s", tool.ProviderID, a, b)
		}
	}
}
