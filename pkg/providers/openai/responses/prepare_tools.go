package responses

import (
	"encoding/json"
	"fmt"
	providertool "github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
	"reflect"
	"strings"

	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	openaitool "github.com/digitallysavvy/go-ai/pkg/providers/openai/tool"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	jsonschema "github.com/digitallysavvy/go-ai/pkg/schema"
)

// PrepareTools converts SDK tools to the OpenAI Responses API tool format.
// It dispatches on the tool name to determine the correct API representation:
//
//   - "openai.custom"       → CustomToolDef (name/description/format from ProviderOptions)
//   - "openai.local_shell"  → LocalShellToolDef {type: "local_shell"}
//   - "openai.shell"        → ShellToolDef {type: "shell", environment: ...}
//   - "openai.apply_patch"  → ApplyPatchToolDef {type: "apply_patch"}
//   - anything else         → FunctionToolDef {type: "function", ...}
//
// The returned slice is ready to be marshaled as the "tools" field in an
// OpenAI Responses API request body.
func PrepareTools(tools []types.Tool) []interface{} {
	result, _ := PrepareToolsWithError(tools)
	return result
}

// PrepareToolsWithError converts SDK tools to OpenAI Responses API tool
// definitions and reports TS-parity unsupported functionality errors.
func PrepareToolsWithError(tools []types.Tool) ([]interface{}, error) {
	return PrepareToolsWithOptionsName(tools, "")
}

// PrepareToolsWithOptionsName is PrepareToolsWithError for providers whose
// provider-options key is not "openai" (TS prepareResponsesTools
// providerOptionsName, e.g. "azure"). Function tool options are read from
// providerOptions[providerOptionsName], falling back to providerOptions.openai.
func PrepareToolsWithOptionsName(tools []types.Tool, providerOptionsName string) ([]interface{}, error) {
	if len(tools) == 0 {
		return nil, nil
	}
	// A schema.Schema Parameters value is sent as its JSON Schema (and
	// normalized like one), as through tool.ToOpenAIFormat.
	tools = scopeFunctionToolOptions(providertool.ResolveToolSchemas(tools), providerOptionsName)

	result := make([]interface{}, 0, len(tools))
	namespaces := map[string]*NamespaceToolDef{}
	for _, t := range tools {
		if err := validateOpenAIToolArgsSchema(t); err != nil {
			return nil, err
		}
		if err := validateFunctionToolOptions(t); err != nil {
			return nil, err
		}
		if err := validateMCPToolArgs(t); err != nil {
			return nil, err
		}
		if _, err := tsShapedShellEnvironment(t); err != nil {
			return nil, err
		}
		def := convertTool(t)
		if def != nil {
			if functionDef, ok := def.(FunctionToolDef); ok {
				namespace, ok := functionToolNamespace(t.ProviderOptions)
				if ok {
					namespaceDef := namespaces[namespace.Name]
					if namespaceDef == nil {
						namespaceDef = &NamespaceToolDef{
							Type:        "namespace",
							Name:        namespace.Name,
							Description: namespace.Description,
							Tools:       []FunctionToolDef{},
						}
						namespaces[namespace.Name] = namespaceDef
						result = append(result, namespaceDef)
					} else if namespaceDef.Description != namespace.Description {
						functionality := fmt.Sprintf("conflicting descriptions for OpenAI tool namespace \"%s\"", namespace.Name)
						return nil, &providererrors.UnsupportedFunctionalityError{
							Functionality: functionality,
							Message:       fmt.Sprintf("'%s' functionality not supported.", functionality),
						}
					}
					namespaceDef.Tools = append(namespaceDef.Tools, functionDef)
					continue
				}
			}
			result = append(result, def)
		}
	}
	return result, nil
}

// validateMCPToolArgs mirrors the mcpArgsSchema refinement TS applies with
// validateTypes: an openai.mcp tool needs a serverUrl or a connectorId.
func validateMCPToolArgs(t types.Tool) error {
	toolID := providerutils.ProviderToolID(t) // "" unless Type is provider
	if toolID != "openai.mcp" {
		return nil
	}
	var cfg openaitool.MCPConfig
	if !toolConfig(t, &cfg) {
		return nil
	}
	// TS `v.serverUrl != null`: an empty string in TS-shaped args counts.
	a := tsShapedToolArgs(t, &openaitool.MCPConfig{})
	present := func(typed, key string) bool { return typed != "" || (a != nil && a[key] != nil) }
	if msg := mcpFilterShapeIssue(cfg); msg != "" {
		return openAIToolArgsError(cfg, "[\n  {\n    \"code\": \"custom\",\n    \"path\": [],\n    \"message\": \""+msg+"\"\n  }\n]", nil)
	}
	hasURL, hasConnector, hasTunnel := present(cfg.ServerURL, "serverUrl"), present(cfg.ConnectorID, "connectorId"), present(cfg.TunnelID, "tunnelId")
	var message string
	switch {
	case !hasURL && !hasConnector && !hasTunnel:
		message = "One of serverUrl, connectorId, or tunnelId must be provided."
	case hasTunnel && (hasURL || hasConnector):
		// TS 7a905226b6: the second refine.
		message = "tunnelId cannot be combined with serverUrl or connectorId."
	default:
		return nil
	}
	var args interface{} = t.ProviderArgs
	if t.ProviderArgs == nil {
		args = cfg // a hand-built tool: its config holds the TS arg names
	}
	// zod's custom issue for the mcpArgsSchema refine, as ZodError.message
	// renders it (JSON.stringify(issues, null, 2)).
	return openAIToolArgsError(args, "[\n  {\n    \"code\": \"custom\",\n    \"path\": [],\n    \"message\": \""+message+"\"\n  }\n]", nil)
}

// mcpFilterShapeIssue returns the problem with an MCP tool's requireApproval
// or allowedTools value, or "" when both are shapes the SDK understands.
// Both are filters that restrict the tool: a value the converter does not
// recognise used to be dropped (requireApproval {always: ...} or
// {never: {tool_names: [...]}} became "never" or an unrestricted {never: {}};
// allowedTools {tool_names: [...]} became {}), so the tool ran with the wider
// permission. Round 116: an unrecognised filter is an error. (TS ignores
// unknown keys of these zod objects.)
func mcpFilterShapeIssue(cfg openaitool.MCPConfig) string {
	onlyKeys := func(m map[string]interface{}, allowed ...string) bool {
	keys:
		for k := range m {
			for _, a := range allowed {
				if k == a {
					continue keys
				}
			}
			return false
		}
		return true
	}
	switch v := cfg.RequireApproval.(type) {
	case nil, openaitool.MCPRequireApproval, *openaitool.MCPRequireApproval:
	case string:
		if v != "always" && v != "never" {
			return "requireApproval must be 'always', 'never' or {never: {toolNames}}"
		}
	case map[string]interface{}:
		if !onlyKeys(v, "never") {
			return "requireApproval accepts only the never key"
		}
		if never, present := v["never"]; present && never != nil {
			m, ok := never.(map[string]interface{})
			if !ok || !onlyKeys(m, "toolNames") {
				return "requireApproval.never accepts only the toolNames key"
			}
		}
	default:
		return "requireApproval must be 'always', 'never' or {never: {toolNames}}"
	}
	switch v := cfg.AllowedTools.(type) {
	case nil, []string, []interface{}, openaitool.MCPAllowedTools, *openaitool.MCPAllowedTools:
	case map[string]interface{}:
		if !onlyKeys(v, "readOnly", "toolNames") {
			return "allowedTools accepts only the readOnly and toolNames keys"
		}
	default:
		return "allowedTools must be a list of tool names or {readOnly, toolNames}"
	}
	return ""
}

// convertTool converts a single types.Tool to its Responses API representation.
func convertTool(t types.Tool) interface{} {
	// Custom tools are detected by ProviderOptions type since t.Name holds the
	// caller-assigned tool name (not the "openai.custom" sentinel).
	if _, ok := openAICustomToolConfig(t); ok {
		return convertCustomTool(t)
	}
	toolID := providerutils.ProviderToolID(t) // "" unless Type is provider
	switch toolID {
	case "openai.local_shell":
		return LocalShellToolDef{Type: "local_shell"}
	case "openai.shell":
		return convertShellTool(t)
	case "openai.apply_patch":
		return ApplyPatchToolDef{Type: "apply_patch"}
	case "openai.computer":
		return map[string]interface{}{"type": "computer"}
	case "openai.code_interpreter":
		return convertCodeInterpreterTool(t)
	case "openai.file_search":
		return convertFileSearchTool(t)
	case "openai.image_generation":
		return convertImageGenerationTool(t)
	case "openai.web_search":
		return convertWebSearchTool(t)
	case "openai.web_search_preview":
		return convertWebSearchPreviewTool(t)
	case "openai.mcp":
		return convertMCPTool(t)
	case "openai.tool_search":
		return convertToolSearchTool(t)
	case "openai.programmatic_tool_calling":
		return map[string]interface{}{"type": "programmatic_tool_calling"}
	default:
		if providerutils.IsProviderToolType(t) {
			return nil
		}
		// A function tool supplied in history through additionalTools stays
		// active in the SDK (validation and execution) but is left out of the
		// request's tools array (TS omitFromRequestTools).
		if functionToolOmitFromRequestTools(t.ProviderOptions) {
			return nil
		}
		return convertFunctionTool(t)
	}
}

// convertCustomTool builds a CustomToolDef from a tool whose ProviderOptions
// holds an openaitool.CustomTool value.
// The tool name is taken from t.Name (set by the caller via ToTool("name")).
func convertCustomTool(t types.Tool) CustomToolDef {
	def := CustomToolDef{Type: "custom", Name: t.Name}

	ct, ok := openAICustomToolConfig(t)
	if !ok {
		return def
	}

	def.Description = ct.Description

	if ct.Format != nil {
		f := &CustomToolDefFormat{Type: ct.Format.Type}
		if ct.Format.Syntax != nil {
			f.Syntax = ct.Format.Syntax
		}
		if ct.Format.Definition != nil {
			f.Definition = ct.Format.Definition
		}
		def.Format = f
	}
	if ct.Async != nil {
		def.Async = ct.Async
	}

	return def
}

func convertCodeInterpreterTool(t types.Tool) map[string]interface{} {
	def := map[string]interface{}{"type": "code_interpreter"}
	var cfg openaitool.CodeInterpreterConfig
	toolConfig(t, &cfg)
	switch container := cfg.Container.(type) {
	case string:
		// TS forwards any string container id as is, including "".
		def["container"] = container
	case nil:
		def["container"] = map[string]interface{}{"type": "auto"}
	case map[string]interface{}:
		def["container"] = codeInterpreterAutoContainer(container) // TS args form (ProviderArgs)
	case openaitool.CodeInterpreterContainer:
		def["container"] = codeInterpreterTypedContainer(&container)
	case *openaitool.CodeInterpreterContainer:
		def["container"] = codeInterpreterTypedContainer(container)
	default:
		def["container"] = map[string]interface{}{"type": "auto"}
	}
	return def
}

// codeInterpreterTypedContainer converts a typed container through its JSON
// args form, keeping the typed file ID list.
func codeInterpreterTypedContainer(c *openaitool.CodeInterpreterContainer) map[string]interface{} {
	if c == nil {
		return map[string]interface{}{"type": "auto"}
	}
	var args map[string]interface{}
	if raw, err := json.Marshal(c); err == nil {
		_ = json.Unmarshal(raw, &args)
	}
	out := codeInterpreterAutoContainer(args)
	delete(out, "file_ids")
	if c.FileIDs != nil {
		out["file_ids"] = c.FileIDs
	}
	return out
}

// codeInterpreterAutoContainer is TS {type: 'auto', file_ids, memory_limit,
// network_policy} for a container object (7bb309d132): a disabled policy
// sends only its type; an allowlist sends allowed_domains and, when given,
// domain_secrets.
func codeInterpreterAutoContainer(args map[string]interface{}) map[string]interface{} {
	out := map[string]interface{}{"type": "auto"}
	if fileIDs, ok := args["fileIds"]; ok && fileIDs != nil {
		out["file_ids"] = fileIDs
	}
	if limit, ok := args["memoryLimit"]; ok && limit != nil {
		out["memory_limit"] = limit
	}
	if policy, ok := args["networkPolicy"].(map[string]interface{}); ok {
		if policy["type"] == "disabled" {
			out["network_policy"] = map[string]interface{}{"type": "disabled"}
		} else {
			np := map[string]interface{}{"type": "allowlist", "allowed_domains": policy["allowedDomains"]}
			if secrets, ok := policy["domainSecrets"]; ok && secrets != nil {
				np["domain_secrets"] = secrets
			}
			out["network_policy"] = np
		}
	}
	return out
}

func convertFileSearchTool(t types.Tool) map[string]interface{} {
	def := map[string]interface{}{"type": "file_search"}
	var cfg openaitool.FileSearchConfig
	toolConfig(t, &cfg)
	def["vector_store_ids"] = cfg.VectorStoreIDs
	if cfg.MaxNumResults != nil {
		def["max_num_results"] = *cfg.MaxNumResults
	}
	if cfg.Ranking != nil {
		ranking := map[string]interface{}{}
		if cfg.Ranking.Ranker != "" {
			ranking["ranker"] = cfg.Ranking.Ranker
		}
		if cfg.Ranking.ScoreThreshold != nil {
			ranking["score_threshold"] = *cfg.Ranking.ScoreThreshold
		}
		if a := tsShapedToolArgs(t, &openaitool.FileSearchConfig{}); a != nil {
			r, _ := a["ranking"].(map[string]interface{})
			keepEmptyStrings(ranking, r, [2]string{"ranker", "ranker"})
		}
		def["ranking_options"] = ranking
	}
	if cfg.Filters != nil {
		def["filters"] = cfg.Filters
	}
	return def
}

func convertImageGenerationTool(t types.Tool) map[string]interface{} {
	def := map[string]interface{}{"type": "image_generation"}
	var cfg openaitool.ImageGenerationConfig
	toolConfig(t, &cfg)
	if cfg.Action != "" {
		def["action"] = cfg.Action
	}
	if cfg.Background != "" {
		def["background"] = cfg.Background
	}
	if cfg.InputFidelity != "" {
		def["input_fidelity"] = cfg.InputFidelity
	}
	if cfg.InputImageMask != nil {
		mask := map[string]interface{}{}
		if cfg.InputImageMask.FileID != "" {
			mask["file_id"] = cfg.InputImageMask.FileID
		}
		if cfg.InputImageMask.ImageURL != "" {
			mask["image_url"] = cfg.InputImageMask.ImageURL
		}
		if a := tsShapedToolArgs(t, &openaitool.ImageGenerationConfig{}); a != nil {
			m, _ := a["inputImageMask"].(map[string]interface{})
			keepEmptyStrings(mask, m, [2]string{"fileId", "file_id"}, [2]string{"imageUrl", "image_url"})
		}
		def["input_image_mask"] = mask
	}
	if cfg.Model != "" {
		def["model"] = cfg.Model
	}
	if cfg.Moderation != "" {
		def["moderation"] = cfg.Moderation
	}
	if cfg.OutputCompression != nil {
		def["output_compression"] = *cfg.OutputCompression
	}
	if cfg.OutputFormat != "" {
		def["output_format"] = cfg.OutputFormat
	}
	if cfg.PartialImages != nil {
		def["partial_images"] = *cfg.PartialImages
	}
	if cfg.Quality != "" {
		def["quality"] = cfg.Quality
	}
	if cfg.Size != "" {
		def["size"] = cfg.Size
	}
	keepEmptyStrings(def, tsShapedToolArgs(t, &openaitool.ImageGenerationConfig{}), [2]string{"model", "model"})
	return def
}

func convertWebSearchTool(t types.Tool) WebSearchToolDef {
	def := WebSearchToolDef{Type: "web_search"}
	var cfg openaitool.WebSearchConfig
	toolConfig(t, &cfg)
	// TS: `filters != null ? {allowed_domains, blocked_domains} : undefined`,
	// so a present filters object is sent (undefined members dropped).
	if cfg.Filters != nil {
		filters := map[string]interface{}{}
		if cfg.Filters.AllowedDomains != nil {
			filters["allowed_domains"] = cfg.Filters.AllowedDomains
		}
		if cfg.Filters.BlockedDomains != nil {
			filters["blocked_domains"] = cfg.Filters.BlockedDomains
		}
		def.Filters = filters
	}
	def.ExternalWebAccess = cfg.ExternalWebAccess
	def.SearchContextSize = cfg.SearchContextSize
	def.UserLocation = webSearchLocation(cfg.UserLocation, tsShapedToolArgs(t, &openaitool.WebSearchConfig{}))
	return def
}

func convertWebSearchPreviewTool(t types.Tool) WebSearchPreviewToolDef {
	def := WebSearchPreviewToolDef{Type: "web_search_preview"}
	var cfg openaitool.WebSearchPreviewConfig
	toolConfig(t, &cfg)
	def.SearchContextSize = cfg.SearchContextSize
	def.UserLocation = webSearchLocation(cfg.UserLocation, tsShapedToolArgs(t, &openaitool.WebSearchPreviewConfig{}))
	return def
}

func convertMCPTool(t types.Tool) map[string]interface{} {
	var cfg openaitool.MCPConfig
	toolConfig(t, &cfg)
	def := map[string]interface{}{
		"type":             "mcp",
		"server_label":     cfg.ServerLabel,
		"require_approval": "never",
	}
	if cfg.AllowedTools != nil {
		def["allowed_tools"] = mcpAllowedTools(cfg.AllowedTools)
	}
	if cfg.Authorization != "" {
		def["authorization"] = cfg.Authorization
	}
	if cfg.ConnectorID != "" {
		def["connector_id"] = cfg.ConnectorID
	}
	if cfg.Headers != nil {
		// TS forwards `headers: args.headers`, so an empty object stays.
		def["headers"] = cfg.Headers
	}
	if cfg.RequireApproval != nil {
		def["require_approval"] = mcpRequireApproval(cfg.RequireApproval)
	}
	if cfg.ServerDescription != "" {
		def["server_description"] = cfg.ServerDescription
	}
	if cfg.ServerURL != "" {
		def["server_url"] = cfg.ServerURL
	}
	if cfg.TunnelID != "" {
		def["tunnel_id"] = cfg.TunnelID // TS 7a905226b6
	}
	keepEmptyStrings(def, tsShapedToolArgs(t, &openaitool.MCPConfig{}),
		[2]string{"authorization", "authorization"}, [2]string{"connectorId", "connector_id"},
		[2]string{"serverDescription", "server_description"}, [2]string{"serverUrl", "server_url"},
		[2]string{"tunnelId", "tunnel_id"})
	return def
}

// tsShapedToolArgs returns the TS args of a TS-shaped provider tool (one
// whose ProviderOptions is not the typed config cfg points to, e.g. restored
// from a workflow), else nil.
func tsShapedToolArgs(t types.Tool, cfg interface{}) map[string]interface{} {
	if !providerutils.IsProviderToolType(t) || setTypedConfig(t.ProviderOptions, cfg) {
		return nil
	}
	return t.ProviderArgs
}

// keepEmptyStrings sets def[wire] = "" for each {arg, wire} pair whose arg
// is an empty string in args: TS copies the validated arg as given, while
// the typed config (omitempty) treats "" as unset.
func keepEmptyStrings(def, args map[string]interface{}, keys ...[2]string) {
	for _, k := range keys {
		if s, ok := args[k[0]].(string); ok && s == "" {
			def[k[1]] = ""
		}
	}
}

func mcpAllowedTools(value interface{}) interface{} {
	switch v := value.(type) {
	case []string:
		return v
	case openaitool.MCPAllowedTools:
		out := map[string]interface{}{}
		if v.ReadOnly != nil {
			out["read_only"] = *v.ReadOnly
		}
		if v.ToolNames != nil {
			out["tool_names"] = v.ToolNames
		}
		return out
	case *openaitool.MCPAllowedTools:
		if v == nil {
			return nil
		}
		return mcpAllowedTools(*v)
	case map[string]interface{}:
		// TS args form {readOnly?, toolNames?} (ProviderArgs).
		out := map[string]interface{}{}
		if readOnly, ok := v["readOnly"]; ok && readOnly != nil {
			out["read_only"] = readOnly
		}
		if toolNames, ok := v["toolNames"]; ok && toolNames != nil {
			out["tool_names"] = toolNames
		}
		return out
	default:
		return v
	}
}

func mcpRequireApproval(value interface{}) interface{} {
	switch v := value.(type) {
	case string:
		return v
	case openaitool.MCPRequireApproval:
		if v.Never == nil {
			return "never"
		}
		never := map[string]interface{}{}
		if v.Never.ToolNames != nil {
			never["tool_names"] = v.Never.ToolNames
		}
		out := map[string]interface{}{"never": never}
		return out
	case *openaitool.MCPRequireApproval:
		if v == nil {
			return "never"
		}
		return mcpRequireApproval(*v)
	case map[string]interface{}:
		// TS args form {never?: {toolNames?}} (ProviderArgs).
		never, _ := v["never"].(map[string]interface{})
		if never == nil {
			return "never"
		}
		neverOut := map[string]interface{}{}
		if toolNames, ok := never["toolNames"]; ok && toolNames != nil {
			neverOut["tool_names"] = toolNames
		}
		return map[string]interface{}{"never": neverOut}
	default:
		return v
	}
}

func webSearchLocation(loc *openaitool.WebSearchLocation, tsArgs map[string]interface{}) interface{} {
	if loc == nil {
		return nil
	}
	locationType := loc.Type
	if locationType == "" {
		locationType = "approximate"
	}
	out := map[string]interface{}{"type": locationType}
	if loc.Country != "" {
		out["country"] = loc.Country
	}
	if loc.City != "" {
		out["city"] = loc.City
	}
	if loc.Region != "" {
		out["region"] = loc.Region
	}
	if loc.Timezone != "" {
		out["timezone"] = loc.Timezone
	}
	tsLoc, _ := tsArgs["userLocation"].(map[string]interface{})
	keepEmptyStrings(out, tsLoc, [2]string{"country", "country"}, [2]string{"city", "city"},
		[2]string{"region", "region"}, [2]string{"timezone", "timezone"})
	return out
}

// convertToolSearchTool builds a ToolSearchToolDef from a tool_search tool.
func convertToolSearchTool(t types.Tool) ToolSearchToolDef {
	def := ToolSearchToolDef{Type: "tool_search"}

	opts, ok := t.ProviderOptions.(openaitool.ToolSearchOptions)
	// TS: `...(args.execution != null ? { execution: args.execution } : {})`,
	// so an explicit "server" is sent too.
	if ok && opts.Execution != "" && (opts.ExecutionSet || opts.Execution != "server") {
		def.Execution = opts.Execution
	}

	if t.Description != "" {
		def.Description = t.Description
	}

	// The search arguments schema: openaitool.ToolSearch keeps it in
	// ToolSearchOptions.Parameters (the tool's Parameters is the TS call
	// input schema); a TS-shaped tool carries it in ProviderArgs; a
	// hand-built tool in Parameters.
	var parameters interface{}
	switch {
	case ok:
		if opts.Parameters != nil {
			parameters = opts.Parameters
		}
	case providerutils.IsProviderToolType(t) && t.ProviderArgs != nil:
		if execution, isString := t.ProviderArgs["execution"].(string); isString {
			def.Execution = execution
		}
		if description, isString := t.ProviderArgs["description"].(string); isString && def.Description == "" {
			def.Description = description
		}
		if p, present := t.ProviderArgs["parameters"]; present && p != nil {
			parameters = p
		}
	default:
		if t.Parameters != nil {
			parameters = t.Parameters
		}
	}

	if parameters != nil {
		if ordered, ok := jsonschema.OrderedParameters(parameters); ok {
			parameters = ordered
		}
		if params, ok := parameters.(map[string]interface{}); ok {
			def.Parameters = params
		} else if raw, ok := providerutils.RawJSONObject(parameters); ok {
			def.Parameters = providerutils.DecodeRawJSONObject(raw)
		}
	}

	return def
}

// convertShellTool builds a ShellToolDef, including the environment config
// from ProviderOptions if present.
func convertShellTool(t types.Tool) ShellToolDef {
	def := ShellToolDef{Type: "shell"}

	var env *ShellEnvironment
	switch v := t.ProviderOptions.(type) {
	case *ShellEnvironment:
		env = v
	case ShellEnvironment:
		env = &v
	}
	if env == nil && providerutils.IsProviderToolType(t) {
		// PrepareToolsWithOptionsName already reported a mapping error.
		env, _ = shellEnvironmentFromArgs(t.ProviderArgs)
	}
	if env == nil {
		return def
	}

	// TS mapShellEnvironment: anything that is not containerAuto or
	// containerReference is the local environment, sent as type "local".
	envType := env.Type
	if envType == "" {
		envType = "local"
	}
	toolEnv := &ShellToolDefEnvironment{Type: envType}

	// TS forwards file_ids and skills as given, an empty list included.
	if env.FileIDs != nil {
		toolEnv.FileIDs = env.FileIDs
	}
	if env.MemoryLimit != nil {
		toolEnv.MemoryLimit = env.MemoryLimit
	}
	if env.NetworkPolicy != nil {
		toolEnv.NetworkPolicy = env.NetworkPolicy
	}
	if env.Skills != nil {
		// TS mapShellSkills: a skill reference without a version is sent
		// as version "latest".
		skills := make([]ShellSkill, len(env.Skills))
		copy(skills, env.Skills)
		for i := range skills {
			if skills[i].Type != nil && *skills[i].Type == "skill_reference" && skills[i].Version == nil {
				latest := "latest"
				skills[i].Version = &latest
			}
		}
		toolEnv.Skills = skills
	}
	if env.ContainerID != nil {
		toolEnv.ContainerID = env.ContainerID
	}

	def.Environment = toolEnv
	return def
}

// convertFunctionTool builds a FunctionToolDef for a standard function tool.
func convertFunctionTool(t types.Tool) FunctionToolDef {
	def := FunctionToolDef{
		Type:        "function",
		Name:        t.Name,
		Description: t.Description,
		Parameters:  defaultFunctionParameters(t.Parameters),
	}

	// TS openai-responses-prepare-tools.ts: `strict: tool.strict ?? false` —
	// always sent, defaulting the wire value to false when the caller left
	// it unset (row 2abd503e95; previously omitted entirely).
	strict := false
	if t.Strict != nil {
		strict = *t.Strict
	}
	def.Strict = &strict
	if deferLoading, ok := functionToolDeferLoading(t.ProviderOptions); ok {
		def.DeferLoading = &deferLoading
	}
	// Row 4a09793: async is read here without model-capability gating --
	// the caller (responses_language_model.go, which knows the model id)
	// is responsible for warning and stripping it when unsupported, since
	// this package has no model ID to check against.
	if async, ok := functionToolAsync(t.ProviderOptions); ok {
		def.Async = &async
	}
	if allowedCallers, ok := functionToolAllowedCallers(t.ProviderOptions); ok {
		def.AllowedCallers = allowedCallers
	}
	if outputSchema, ok := functionToolOutputSchema(t.ProviderOptions); ok {
		def.OutputSchema = outputSchema
	}

	return def
}

func functionToolDeferLoading(providerOptions interface{}) (bool, bool) {
	openaiOptions, ok := functionToolOpenAIOptions(providerOptions)
	if !ok {
		return false, false
	}
	deferLoading, ok := openaiOptions["deferLoading"].(bool)
	return deferLoading, ok
}

// functionToolOmitFromRequestTools reports providerOptions.openai
// .omitFromRequestTools === true.
func functionToolOmitFromRequestTools(providerOptions interface{}) bool {
	openaiOptions, ok := functionToolOpenAIOptions(providerOptions)
	if !ok {
		return false
	}
	omit, _ := openaiOptions["omitFromRequestTools"].(bool)
	return omit
}

// CheckOmittedToolChoice rejects forcing (toolChoice type "tool") a function
// tool that is omitted from the request tools array: the API never receives
// its definition, so only automatic tool choice works for history-loaded
// tools (TS prepareResponsesTools UnsupportedFunctionalityError).
func CheckOmittedToolChoice(tools []types.Tool, toolChoice types.ToolChoice) error {
	if toolChoice.Type != types.ToolChoiceTool {
		return nil
	}
	for _, t := range tools {
		if t.Name != toolChoice.ToolName || providerutils.IsProviderToolType(t) {
			continue
		}
		if isOpenAICustomTool(t) {
			continue
		}
		if functionToolOmitFromRequestTools(t.ProviderOptions) {
			functionality := fmt.Sprintf("forcing tool \"%s\" omitted from the request tools array; use automatic tool choice for history-loaded tools", t.Name)
			return &providererrors.UnsupportedFunctionalityError{
				Functionality: functionality,
				Message:       fmt.Sprintf("'%s' functionality not supported.", functionality),
			}
		}
	}
	return nil
}

func functionToolAsync(providerOptions interface{}) (bool, bool) {
	openaiOptions, ok := functionToolOpenAIOptions(providerOptions)
	if !ok {
		return false, false
	}
	async, ok := openaiOptions["async"].(bool)
	return async, ok
}

func functionToolAllowedCallers(providerOptions interface{}) ([]string, bool) {
	openaiOptions, ok := functionToolOpenAIOptions(providerOptions)
	if !ok {
		return nil, false
	}
	raw, ok := openaiOptions["allowedCallers"]
	if !ok {
		return nil, false
	}
	// TS: `options?.allowedCallers != null ? {allowed_callers} : {}`, so an
	// empty list is sent too.
	switch v := raw.(type) {
	case []string:
		if v == nil {
			return nil, false
		}
		return v, true
	case []interface{}:
		out := make([]string, 0, len(v))
		for _, item := range v {
			if s, ok := item.(string); ok {
				out = append(out, s)
			}
		}
		return out, true
	default:
		return nil, false
	}
}

func functionToolOutputSchema(providerOptions interface{}) (interface{}, bool) {
	openaiOptions, ok := functionToolOpenAIOptions(providerOptions)
	if !ok {
		return nil, false
	}
	// The schema as given keeps its key order (an ordered schema value);
	// the JSON form is the fallback for a typed options literal.
	if options, isMap := providerOptions.(map[string]interface{}); isMap {
		if raw, isMap := options["openai"].(map[string]interface{}); isMap {
			if schema, present := raw["outputSchema"]; present && schema != nil {
				return schema, true
			}
		}
	}
	schema, ok := openaiOptions["outputSchema"]
	return schema, ok && schema != nil
}

type functionToolNamespaceOption struct {
	Name        string
	Description string
}

func functionToolNamespace(providerOptions interface{}) (functionToolNamespaceOption, bool) {
	openaiOptions, ok := functionToolOpenAIOptions(providerOptions)
	if !ok {
		return functionToolNamespaceOption{}, false
	}
	rawNamespace, ok := openaiOptions["namespace"]
	if !ok || rawNamespace == nil {
		return functionToolNamespaceOption{}, false
	}
	namespace, ok := rawNamespace.(map[string]interface{})
	if !ok {
		return functionToolNamespaceOption{}, false
	}
	name, _ := namespace["name"].(string)
	description, _ := namespace["description"].(string)
	if name == "" {
		return functionToolNamespaceOption{}, false
	}
	return functionToolNamespaceOption{Name: name, Description: description}, true
}

// ScopeFunctionToolOptions returns tools whose map-valued ProviderOptions
// expose the options under providerOptionsName (when set and non-nil) as the
// "openai" entry, matching TS `tool.providerOptions?.[name] ?? tool.providerOptions?.openai`.
// The input tools and their option maps are never mutated.
func ScopeFunctionToolOptions(tools []types.Tool, providerOptionsName string) []types.Tool {
	return scopeFunctionToolOptions(tools, providerOptionsName)
}

func scopeFunctionToolOptions(tools []types.Tool, name string) []types.Tool {
	if name == "" || name == "openai" {
		return tools
	}
	var out []types.Tool
	for i, t := range tools {
		options, ok := t.ProviderOptions.(map[string]interface{})
		if !ok {
			// A Go-typed options map is read through its JSON form.
			options, ok = toolOptionsMap(t.ProviderOptions)
		}
		if !ok || options[name] == nil {
			continue
		}
		if out == nil {
			out = append([]types.Tool(nil), tools...)
		}
		scoped := make(map[string]interface{}, len(options))
		for k, v := range options {
			scoped[k] = v
		}
		scoped["openai"] = options[name]
		out[i].ProviderOptions = scoped
	}
	if out == nil {
		return tools
	}
	return out
}

func functionToolOpenAIOptions(providerOptions interface{}) (map[string]interface{}, bool) {
	options, ok := toolOptionsMap(providerOptions)
	if !ok {
		return nil, false
	}
	openaiRaw, ok := options["openai"]
	if !ok {
		return nil, false
	}
	openaiOptions, ok := providerutils.NormalizeProviderOptionsObject(openaiRaw)
	if !ok {
		return nil, false
	}
	return openaiOptions, true
}

// toolOptionsMap reads a function tool's map-valued ProviderOptions through
// its JSON form (TS options are JSON objects), so a Go-typed literal such as
// map[string]map[string]interface{} or map[string]map[string]bool is read like
// map[string]interface{}. Typed provider tool configs (structs) are not maps
// and are left to their own readers.
func toolOptionsMap(providerOptions interface{}) (map[string]interface{}, bool) {
	if providerOptions == nil || reflect.ValueOf(providerOptions).Kind() != reflect.Map {
		return nil, false
	}
	return providerutils.NormalizeProviderOptionsObject(providerOptions)
}

// allowedToolResolution mirrors TS AllowedToolResolution: a requested
// allowedTools name either resolves to a concrete tool_choice.allowed_tools
// entry, or is unsupported (with a reason) and gets dropped with a warning.
type allowedToolResolution struct {
	supported bool
	entry     AllowedToolsToolEntry
	reason    string
}

// resolveAllowedToolForTool determines the tool_choice.allowed_tools entry
// shape for a single SDK tool, mirroring TS `toAllowedToolResolution` plus
// the "custom" and "function" cases from `openai-responses-prepare-tools.ts`.
func resolveAllowedToolForTool(t types.Tool) allowedToolResolution {
	if isOpenAICustomTool(t) {
		return allowedToolResolution{supported: true, entry: AllowedToolsToolEntry{Type: "custom", Name: t.Name}}
	}
	toolID := providerutils.ProviderToolID(t) // "" unless Type is provider
	switch toolID {
	case "openai.mcp":
		var cfg openaitool.MCPConfig
		toolConfig(t, &cfg)
		return allowedToolResolution{supported: true, entry: AllowedToolsToolEntry{Type: "mcp", ServerLabel: cfg.ServerLabel}}
	case "openai.file_search", "openai.web_search", "openai.web_search_preview",
		"openai.image_generation", "openai.code_interpreter", "openai.computer",
		"openai.apply_patch", "openai.shell", "openai.local_shell",
		"openai.programmatic_tool_calling":
		return allowedToolResolution{supported: true, entry: AllowedToolsToolEntry{Type: normalizeOpenAIToolName(toolID)}}
	}
	if providerutils.IsProviderToolType(t) {
		return allowedToolResolution{
			supported: false,
			// TS uses the wire tool type (tool_search), not the provider id.
			reason: fmt.Sprintf("OpenAI does not support %s tools in tool_choice.allowed_tools", normalizeOpenAIToolName(toolID)),
		}
	}
	if functionToolOmitFromRequestTools(t.ProviderOptions) {
		return allowedToolResolution{
			supported: false,
			reason:    "tools omitted from the request tools array cannot be allow-listed",
		}
	}
	if _, ok := functionToolNamespace(t.ProviderOptions); ok {
		return allowedToolResolution{
			supported: false,
			reason:    "tools inside an OpenAI tool namespace are not visible to tool_choice.allowed_tools",
		}
	}
	if deferLoading, ok := functionToolDeferLoading(t.ProviderOptions); ok && deferLoading {
		return allowedToolResolution{
			supported: false,
			reason:    "deferred tools are not visible to tool_choice.allowed_tools",
		}
	}
	return allowedToolResolution{supported: true, entry: AllowedToolsToolEntry{Type: "function", Name: t.Name}}
}

// allowedToolKey returns a comparison key for an AllowedToolsToolEntry,
// mirroring TS `allowedToolKey`: two entries are "the same allowed tool" iff
// their keys match.
func allowedToolKey(entry AllowedToolsToolEntry) string {
	switch entry.Type {
	case "mcp":
		return "mcp:" + entry.ServerLabel
	case "function", "custom":
		return entry.Type + ":" + entry.Name
	default:
		return entry.Type
	}
}

// isSameAllowedTool mirrors TS `isSameAllowedTool`.
func isSameAllowedTool(a, b allowedToolResolution) bool {
	if a.supported && b.supported {
		return allowedToolKey(a.entry) == allowedToolKey(b.entry)
	}
	if !a.supported && !b.supported {
		return a.reason == b.reason
	}
	return false
}

// openAIAllowedToolProviderName returns the provider tool name TS records as
// a tool's allowedTools alias (toolNameMapping.toProviderToolName, from the
// providerToolNames table: "openai.tool_search" -> "tool_search", every
// "openai.mcp" tool -> "mcp"), for supported and unsupported resolutions
// alike; "" for function and custom tools (no alias). known is false for a
// provider tool whose id prepareResponsesTools does not send.
func openAIAllowedToolProviderName(t types.Tool) (name string, known bool) {
	if isOpenAICustomTool(t) {
		return "", true
	}
	toolID := providerutils.ProviderToolID(t) // "" unless Type is provider
	switch toolID {
	case "openai.code_interpreter", "openai.computer", "openai.file_search",
		"openai.image_generation", "openai.local_shell", "openai.shell",
		"openai.web_search", "openai.web_search_preview", "openai.mcp",
		"openai.apply_patch", "openai.tool_search", "openai.programmatic_tool_calling":
		return normalizeOpenAIToolName(toolID), true
	}
	if providerutils.IsProviderToolType(t) {
		return "", false
	}
	return "", true
}

// allowedToolAlias is either a resolved allowedToolResolution or the
// "ambiguous" marker (aliasAmbiguous == true), mirroring TS's
// `AllowedToolResolution | 'ambiguous'` union.
type allowedToolAlias struct {
	resolution     allowedToolResolution
	aliasAmbiguous bool
}

// ResolveAllowedTools implements the TS openai-responses-prepare-tools.ts
// `allowedTools` handling (row a062795): each requested tool name is
// resolved against the actual tool list by exact name match to determine
// whether it needs a "function", "custom", "mcp" (by server_label), or
// built-in provider tool_choice.allowed_tools entry — sending the wrong
// shape (e.g. `{type:"function"}` for an actual built-in web_search tool) is
// rejected by the API. Unknown names are sent through as a function tool
// with a warning; unsupported tools (namespaced/deferred/provider-defined
// without an allow-list entry) are dropped with a warning. If every
// requested name is dropped, this returns an error (TS throws
// UnsupportedFunctionalityError).
//
// A requested name that doesn't match any tool's own SDK Name is also
// checked against each provider-defined tool's canonical wire identity (row
// a062795 alias layer): e.g. "file_search" resolves to a tool registered
// under a custom Name whose ProviderID is "openai.file_search". If two
// different tools in the request share the same canonical identity, the
// alias is "ambiguous" and dropped with a warning directing the caller to
// use the tool's own Name instead. If a name matches BOTH a tool's own Name
// and another tool's canonical alias, the direct match wins with a warning.
//
// This is reachable in Go the same way it is in TS: two different MCP tools
// (distinct ProviderOptions.ServerLabel, and therefore distinct SDK Names)
// both canonicalize to the fixed alias "mcp" (see openAIAllowedToolProviderName),
// so an allowedTools entry of "mcp" is genuinely ambiguous between them and
// is dropped with a warning -- the caller must use each tool's own Name
// instead.
func ResolveAllowedTools(tools []types.Tool, toolNames []string, mode string) (*AllowedToolsToolChoice, []types.Warning, error) {
	return ResolveAllowedToolsWithOptionsName(tools, toolNames, mode, "")
}

// ResolveAllowedToolsWithOptionsName is ResolveAllowedTools reading function
// tool options from providerOptions[providerOptionsName] (fallback "openai").
func ResolveAllowedToolsWithOptionsName(tools []types.Tool, toolNames []string, mode string, providerOptionsName string) (*AllowedToolsToolChoice, []types.Warning, error) {
	if len(toolNames) == 0 {
		return nil, nil, nil
	}
	tools = scopeFunctionToolOptions(tools, providerOptionsName)
	if mode == "" {
		mode = "auto"
	}

	resolutions := make(map[string]allowedToolResolution, len(tools))
	aliases := make(map[string]allowedToolAlias)
	for _, t := range tools {
		canonical, known := openAIAllowedToolProviderName(t)
		if !known {
			// TS records only tools prepareResponsesTools sends: a provider
			// tool with an unknown id is dropped from the request, so its
			// name is "not part of the tools for this request".
			continue
		}
		resolution := resolveAllowedToolForTool(t)
		resolutions[t.Name] = resolution

		if canonical == "" || canonical == t.Name {
			continue
		}
		if existing, ok := aliases[canonical]; !ok {
			aliases[canonical] = allowedToolAlias{resolution: resolution}
		} else if !existing.aliasAmbiguous && !isSameAllowedTool(existing.resolution, resolution) {
			aliases[canonical] = allowedToolAlias{aliasAmbiguous: true}
		}
	}

	var warnings []types.Warning
	var entries []AllowedToolsToolEntry
	var dropped []string
	for _, name := range toolNames {
		directResolution, hasDirect := resolutions[name]
		alias, hasAlias := aliases[name]

		if hasDirect && hasAlias {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: fmt.Sprintf("allowedTools entry \"%s\"", name),
				Details: "this name is both a tool name and the provider tool name of another tool in this request; the tool with this name is allowed",
			})
		}

		if !hasDirect && hasAlias && alias.aliasAmbiguous {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: fmt.Sprintf("allowedTools entry \"%s\"", name),
				Details: "several tools in this request share this provider tool name; use the tool name from the tools for this request instead",
			})
			dropped = append(dropped, name)
			continue
		}

		resolution, ok := directResolution, hasDirect
		if !ok && hasAlias {
			resolution, ok = alias.resolution, true
		}

		if !ok {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: fmt.Sprintf("allowedTools entry \"%s\"", name),
				Details: "the tool is not part of the tools for this request and is sent as a function tool",
			})
			entries = append(entries, AllowedToolsToolEntry{Type: "function", Name: name})
			continue
		}
		if !resolution.supported {
			warnings = append(warnings, types.Warning{
				Type:    "unsupported",
				Feature: fmt.Sprintf("allowedTools entry \"%s\"", name),
				Details: resolution.reason + "; the tool is removed from the allowed tools",
			})
			dropped = append(dropped, name)
			continue
		}
		entries = append(entries, resolution.entry)
	}

	if len(entries) == 0 {
		functionality := fmt.Sprintf("allowedTools with only tools that cannot be allow-listed (%s)", strings.Join(dropped, ", "))
		return nil, warnings, &providererrors.UnsupportedFunctionalityError{
			Functionality: functionality,
			Message:       fmt.Sprintf("'%s' functionality not supported.", functionality),
		}
	}

	return &AllowedToolsToolChoice{Type: "allowed_tools", Mode: mode, Tools: entries}, warnings, nil
}

func defaultFunctionParameters(parameters interface{}) interface{} {
	if parameters == nil {
		return map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{},
		}
	}
	if ordered, ok := parameters.(*jsonschema.OrderedSchema); ok {
		// Keeps the source key order on the wire; a schema without a type
		// gets the default object type like a map does.
		if _, hasType := ordered.JSONSchema()["type"]; hasType {
			return ordered
		}
		parameters = ordered.JSONSchema()
	}
	if schema, ok := parameters.(map[string]interface{}); ok {
		if _, hasType := schema["type"]; !hasType {
			copied := make(map[string]interface{}, len(schema)+1)
			for key, value := range schema {
				copied[key] = value
			}
			copied["type"] = "object"
			return copied
		}
	}
	return parameters
}

// optionValueIsScalarOrList: a value that cannot hold provider options.
func optionValueIsScalarOrList(v interface{}) bool {
	switch reflect.ValueOf(v).Kind() {
	case reflect.String, reflect.Bool, reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Float32, reflect.Float64,
		reflect.Slice, reflect.Array:
		return true
	}
	return false
}

// validateFunctionToolOptions refuses a function tool's openai options that
// functionToolNamespace would silently drop: options that are not an object, an
// openai member that is not an object, and a namespace without a string name
// (TS sends the junk and the API rejects it; the tool used to go out without
// its namespace, round 117).
func validateFunctionToolOptions(t types.Tool) error {
	if providerutils.IsProviderToolType(t) || t.ProviderOptions == nil {
		return nil
	}
	if optionValueIsScalarOrList(t.ProviderOptions) {
		return &providererrors.TypeValidationError{Field: "providerOptions", Message: fmt.Sprintf("tool %s: provider options must be an object", t.Name)}
	}
	options, ok := toolOptionsMap(t.ProviderOptions)
	if !ok {
		return nil
	}
	raw, present := options["openai"]
	if !present || raw == nil {
		return nil
	}
	if optionValueIsScalarOrList(raw) {
		return &providererrors.TypeValidationError{Field: "providerOptions.openai", Message: fmt.Sprintf("tool %s: openai options must be an object", t.Name)}
	}
	openaiOptions, ok := providerutils.NormalizeProviderOptionsObject(raw)
	if !ok {
		return nil
	}
	// The other options the function tool readers take (a bool each, and the
	// allowedCallers list): a present, non-null value of another kind was
	// dropped, which sent the tool without its restriction (round 118; TS
	// forwards the junk and the API rejects it).
	for _, key := range []string{"deferLoading", "omitFromRequestTools", "async"} {
		switch openaiOptions[key].(type) {
		case nil, bool:
		default:
			return &providererrors.TypeValidationError{Field: "providerOptions.openai." + key, Message: fmt.Sprintf("tool %s: %s must be a boolean", t.Name, key)}
		}
	}
	switch callers := openaiOptions["allowedCallers"].(type) {
	case nil:
	case []interface{}:
		for _, c := range callers {
			if _, isStr := c.(string); !isStr {
				return &providererrors.TypeValidationError{Field: "providerOptions.openai.allowedCallers", Message: fmt.Sprintf("tool %s: allowedCallers must be a list of strings", t.Name)}
			}
		}
	default:
		return &providererrors.TypeValidationError{Field: "providerOptions.openai.allowedCallers", Message: fmt.Sprintf("tool %s: allowedCallers must be a list of strings", t.Name)}
	}
	ns, present := openaiOptions["namespace"]
	if !present || ns == nil {
		return nil
	}
	nsMap, ok := ns.(map[string]interface{})
	if !ok {
		return &providererrors.TypeValidationError{Field: "providerOptions.openai.namespace", Message: fmt.Sprintf("tool %s: namespace must be an object with a name", t.Name)}
	}
	if name, isStr := nsMap["name"].(string); !isStr || name == "" {
		return &providererrors.TypeValidationError{Field: "providerOptions.openai.namespace.name", Message: fmt.Sprintf("tool %s: namespace.name must be a non-empty string", t.Name)}
	}
	if d, present := nsMap["description"]; present && d != nil {
		if _, isStr := d.(string); !isStr {
			return &providererrors.TypeValidationError{Field: "providerOptions.openai.namespace.description", Message: fmt.Sprintf("tool %s: namespace.description must be a string", t.Name)}
		}
	}
	return nil
}
