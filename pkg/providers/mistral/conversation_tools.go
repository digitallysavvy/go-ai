package mistral

import (
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/tool"
)

// Provider tool IDs for the Mistral Conversations API built-in tools,
// mirroring TS mistralProviderToolNames.
const (
	ToolIDWebSearch        = "mistral.web_search"
	ToolIDWebSearchPremium = "mistral.web_search_premium"
)

var mistralProviderToolNames = map[string]string{
	ToolIDWebSearch:        "web_search",
	ToolIDWebSearchPremium: "web_search_premium",
}

// WebSearch creates the Mistral provider-executed web search tool. It is only
// supported by the Conversations API model (Provider.ConversationModel).
func WebSearch() types.Tool {
	return mistralProviderTool(ToolIDWebSearch, "Search the web using Mistral's Conversations API.")
}

// WebSearchPremium creates the Mistral provider-executed web search tool that
// also searches verified news. It is only supported by the Conversations API
// model (Provider.ConversationModel).
func WebSearchPremium() types.Tool {
	return mistralProviderTool(ToolIDWebSearchPremium, "Search the web and verified news using Mistral's Conversations API.")
}

func mistralProviderTool(id, description string) types.Tool {
	return types.Tool{
		Name: id,
		// TS createProviderExecutedToolFactory: a provider tool. The chat
		// model drops it with an unsupported warning and the gateway sends it
		// as a provider tool (without Type it went out as a function tool).
		Type:             types.ToolTypeProviderDefined,
		ProviderID:       id,
		Description:      description,
		ProviderExecuted: true,
		// TS inputSchema z.object({ arguments: z.string() }): not strict.
		Parameters: map[string]interface{}{
			"type":       "object",
			"properties": map[string]interface{}{"arguments": map[string]interface{}{"type": "string"}},
			"required":   []string{"arguments"},
		},
		// TS outputSchema z.object({info: z.record(z.string(), z.json())
		// .optional()}) as zod's toJSONSchema renders it (ValidateUIMessages
		// checks outputs with it).
		OutputSchema: mistralWebSearchOutputSchema(),
	}
}

func mistralWebSearchOutputSchema() map[string]interface{} {
	jsonRecord := func() map[string]interface{} {
		return map[string]interface{}{
			"type":                 "object",
			"propertyNames":        map[string]interface{}{"type": "string"},
			"additionalProperties": map[string]interface{}{"$ref": "#/definitions/__schema0"},
		}
	}
	return map[string]interface{}{
		"type":       "object",
		"properties": map[string]interface{}{"info": jsonRecord()},
		"definitions": map[string]interface{}{
			"__schema0": map[string]interface{}{
				"anyOf": []interface{}{
					map[string]interface{}{"type": "string"},
					map[string]interface{}{"type": "number"},
					map[string]interface{}{"type": "boolean"},
					map[string]interface{}{"type": "null"},
					map[string]interface{}{"type": "array", "items": map[string]interface{}{"$ref": "#/definitions/__schema0"}},
					jsonRecord(),
				},
			},
		},
	}
}

// mistralToolID returns the provider tool ID of t ("mistral.web_search" or
// "mistral.web_search_premium"), or "" for any other tool.
func mistralToolID(t types.Tool) string {
	// Only a Type "provider" tool has an id (providerutils.IsProviderToolType);
	// a function tool is never selected by its name.
	id := providerutils.ProviderToolID(t)
	if _, ok := mistralProviderToolNames[id]; ok {
		return id
	}
	return ""
}

// conversationToolNames maps between Mistral's wire tool names ("web_search")
// and the caller's tool names, mirroring TS createToolNameMapping.
type conversationToolNames struct {
	toCustom   map[string]string
	toProvider map[string]string
}

func newConversationToolNames(tools []types.Tool) conversationToolNames {
	m := conversationToolNames{toCustom: map[string]string{}, toProvider: map[string]string{}}
	for _, t := range tools {
		id := mistralToolID(t)
		if id == "" {
			continue
		}
		wire := mistralProviderToolNames[id]
		// The custom name is the tool's Name (TS: the tool's key), the default
		// "mistral.web_search" included: a call must come back under the name
		// GenerateText knows the tool by, or it is an unavailable tool.
		custom := t.Name
		if custom == "" {
			custom = wire
		}
		m.toCustom[wire] = custom
		m.toProvider[custom] = wire
	}
	return m
}

func (m conversationToolNames) customName(wire string) string {
	if v, ok := m.toCustom[wire]; ok {
		return v
	}
	return wire
}

func (m conversationToolNames) providerName(custom string) string {
	if v, ok := m.toProvider[custom]; ok {
		return v
	}
	return custom
}

// prepareConversationTools converts tools and tool choice to the Conversations
// API shape, mirroring TS prepareConversationTools.
func prepareConversationTools(tools []types.Tool, choice types.ToolChoice) (wireTools []map[string]interface{}, toolChoice interface{}, warnings []types.Warning) {
	if len(tools) == 0 {
		return nil, nil, nil
	}
	wireTools = []map[string]interface{}{}
	for _, t := range tools {
		if id := mistralToolID(t); id != "" {
			wireTools = append(wireTools, map[string]interface{}{"type": mistralProviderToolNames[id]})
			continue
		}
		// TS: every tool.type === "provider" tool that is not a Mistral one.
		if providerutils.IsProviderToolType(t) {
			warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "provider-defined tool " + providerutils.ProviderToolID(t)})
			continue
		}
		wireTools = append(wireTools, tool.ToJSONSchema(t))
	}
	switch choice.Type {
	case "":
		return wireTools, nil, warnings
	case types.ToolChoiceAuto:
		return wireTools, "auto", warnings
	case types.ToolChoiceNone:
		return wireTools, "none", warnings
	case types.ToolChoiceRequired:
		return wireTools, "any", warnings
	case types.ToolChoiceTool:
		// Mistral has no direct tool mode: filter the tools and force the
		// choice through "any".
		name := newConversationToolNames(tools).providerName(choice.ToolName)
		filtered := []map[string]interface{}{}
		for _, w := range wireTools {
			switch w["type"] {
			case "function":
				if fn, ok := w["function"].(map[string]interface{}); ok && fn["name"] == name {
					filtered = append(filtered, w)
				}
			case name:
				filtered = append(filtered, w)
			}
		}
		return filtered, "any", warnings
	}
	return wireTools, nil, warnings
}
