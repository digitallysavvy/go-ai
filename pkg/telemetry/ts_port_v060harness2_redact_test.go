package telemetry

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func jsonText(t *testing.T, v interface{}) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// redactDef redacts a provider tool definition and checks the input is not
// mutated; it returns the redacted definition and whether it changed.
func redactDef(t *testing.T, tool types.Tool) (types.Tool, bool) {
	t.Helper()
	before := jsonText(t, tool)
	out, changed := redactTool(tool)
	if jsonText(t, tool) != before {
		t.Errorf("redaction mutated the provider arguments:\nbefore %s\nafter  %s", before, jsonText(t, tool))
	}
	return out, changed
}

func providerTool(id, name string, args map[string]interface{}) types.Tool {
	return types.Tool{Type: types.ToolTypeProviderDefined, Name: name, ProviderID: id, ProviderArgs: args}
}

func secrets(domain string, kv ...string) []interface{} {
	var out []interface{}
	for i := 0; i+1 < len(kv); i += 2 {
		out = append(out, anyMap{"domain": domain, "name": kv[i], "value": kv[i+1]})
	}
	return out
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > preserves definitions without domain secrets: %j
func TestTSPortRedactToolPreservesWithoutDomainSecrets(t *testing.T) {
	for name, args := range map[string]map[string]interface{}{
		"nil":                   nil,
		"empty":                 {},
		"container id":          {"container": "cntr_existing"},
		"empty container":       {"container": anyMap{}},
		"disabled policy":       {"container": anyMap{"networkPolicy": anyMap{"type": "disabled"}}},
		"allowlist, no secrets": {"container": anyMap{"networkPolicy": anyMap{"type": "allowlist", "domainSecrets": []interface{}{}}}},
	} {
		t.Run(name, func(t *testing.T) {
			tool := providerTool("openai.code_interpreter", "", args)
			out, changed := redactDef(t, tool)
			if changed || !reflect.DeepEqual(out, tool) {
				t.Errorf("changed=%v out=%s", changed, jsonText(t, out))
			}
		})
	}
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > redacts shell environment domain secrets without mutating provider arguments
func TestTSPortRedactToolShellDomainSecrets(t *testing.T) {
	tool := providerTool("openai.shell", "terminal", anyMap{"environment": anyMap{
		"type": "containerAuto", "memoryLimit": "4g",
		"networkPolicy": anyMap{"type": "allowlist", "allowedDomains": []interface{}{"example.com"},
			"domainSecrets": secrets("example.com", "KEY", "shell-private-key")},
	}})
	out, changed := redactDef(t, tool)
	want := `{"environment":{"memoryLimit":"4g","networkPolicy":{"allowedDomains":["example.com"],"domainSecrets":[{"domain":"example.com","name":"KEY","value":"[redacted]"}],"type":"allowlist"},"type":"containerAuto"}}`
	if !changed || out.Name != "terminal" || out.ProviderID != "openai.shell" || jsonText(t, out.ProviderArgs) != want {
		t.Errorf("changed=%v name=%q args=%s", changed, out.Name, jsonText(t, out.ProviderArgs))
	}
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > redacts MCP authorization and all header values without mutating provider arguments
func TestTSPortRedactToolMCPCredentials(t *testing.T) {
	tool := providerTool("openai.mcp", "remote_tools", anyMap{
		"serverLabel": "example", "serverUrl": "https://example.com/mcp", "allowedTools": []interface{}{"search"},
		"requireApproval": "always", "authorization": "mcp-private-token",
		"headers": anyMap{"Authorization": "Bearer mcp-private-token", "X-Custom-Key": "mcp-private-key"},
	})
	out, changed := redactDef(t, tool)
	want := `{"allowedTools":["search"],"authorization":"[redacted]","headers":{"Authorization":"[redacted]","X-Custom-Key":"[redacted]"},"requireApproval":"always","serverLabel":"example","serverUrl":"https://example.com/mcp"}`
	if !changed || out.Name != "remote_tools" || jsonText(t, out.ProviderArgs) != want {
		t.Errorf("changed=%v args=%s", changed, jsonText(t, out.ProviderArgs))
	}
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > preserves MCP definitions without credentials
func TestTSPortRedactToolMCPWithoutCredentials(t *testing.T) {
	tool := providerTool("openai.mcp", "", anyMap{"serverLabel": "example", "serverUrl": "https://example.com/mcp"})
	out, changed := redactDef(t, tool)
	if changed || !reflect.DeepEqual(out, tool) {
		t.Errorf("changed=%v out=%s", changed, jsonText(t, out))
	}
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > redacts Google MCP server header values without mutating provider arguments
func TestTSPortRedactToolGoogleMCPHeaders(t *testing.T) {
	tool := providerTool("google.mcp_server", "connector", anyMap{
		"name": "local-mcp", "url": "https://example.com/mcp", "allowedTools": []interface{}{"search"},
		"headers": anyMap{"Authorization": "Bearer mcp-private-token", "X-Custom-Key": "mcp-private-key"},
	})
	out, changed := redactDef(t, tool)
	want := `{"allowedTools":["search"],"headers":{"Authorization":"[redacted]","X-Custom-Key":"[redacted]"},"name":"local-mcp","url":"https://example.com/mcp"}`
	if !changed || out.Name != "connector" || jsonText(t, out.ProviderArgs) != want {
		t.Errorf("changed=%v args=%s", changed, jsonText(t, out.ProviderArgs))
	}
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > preserves Google MCP definitions without credentials
func TestTSPortRedactToolGoogleMCPWithoutCredentials(t *testing.T) {
	tool := providerTool("google.mcp_server", "", anyMap{"url": "https://example.com/mcp"})
	out, changed := redactDef(t, tool)
	if changed || !reflect.DeepEqual(out, tool) {
		t.Errorf("changed=%v out=%s", changed, jsonText(t, out))
	}
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > preserves unrelated tool definitions
func TestTSPortRedactToolPreservesUnrelated(t *testing.T) {
	args := func() anyMap {
		return anyMap{"container": anyMap{"networkPolicy": anyMap{"domainSecrets": []interface{}{anyMap{"value": "ordinary-input"}}}}}
	}
	for name, tool := range map[string]types.Tool{
		"function tool":     {Type: types.ToolTypeFunction, Name: "code_interpreter", ProviderArgs: args()},
		"other provider id": providerTool("other.tool", "", args()),
	} {
		t.Run(name, func(t *testing.T) {
			out, changed := redactDef(t, tool)
			if changed || !reflect.DeepEqual(out, tool) {
				t.Errorf("changed=%v out=%s", changed, jsonText(t, out))
			}
		})
	}
}

// TS: packages/otel/src/redact-tool-definition.test.ts :: redactToolDefinition > redacts multiple credentials without mutating provider arguments
func TestTSPortRedactToolMultipleCredentials(t *testing.T) {
	tool := providerTool("openai.code_interpreter", "renamed_python", anyMap{"container": anyMap{
		"fileIds": []interface{}{"file-123"}, "memoryLimit": "4g",
		"networkPolicy": anyMap{"type": "allowlist", "allowedDomains": []interface{}{"example.com"},
			"domainSecrets": secrets("example.com", "API_KEY", "private-key", "TOKEN", "private-token")},
	}})
	out, changed := redactDef(t, tool)
	want := `{"container":{"fileIds":["file-123"],"memoryLimit":"4g","networkPolicy":{"allowedDomains":["example.com"],"domainSecrets":[{"domain":"example.com","name":"API_KEY","value":"[redacted]"},{"domain":"example.com","name":"TOKEN","value":"[redacted]"}],"type":"allowlist"}}}`
	if !changed || out.Name != "renamed_python" || out.ProviderID != "openai.code_interpreter" || jsonText(t, out.ProviderArgs) != want {
		t.Errorf("changed=%v args=%s", changed, jsonText(t, out.ProviderArgs))
	}
}
