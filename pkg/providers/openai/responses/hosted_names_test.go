package responses

// hostedNames is the ProviderToolNames of a request that declares the typed
// provider tools under their default names: only such a mapping makes a history
// tool name a hosted item (TS toolNameMapping.toProviderToolName).
var hostedNames = map[string]string{
	"openai.local_shell":               "local_shell",
	"openai.shell":                     "shell",
	"openai.apply_patch":               "apply_patch",
	"openai.computer":                  "computer",
	"openai.web_search":                "web_search",
	"openai.web_search_preview":        "web_search_preview",
	"openai.programmatic_tool_calling": "programmatic_tool_calling",
}
