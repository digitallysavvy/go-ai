package google

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

func prepareInteractionsTools(tools []types.Tool, toolChoice types.ToolChoice) ([]map[string]interface{}, interface{}, []types.Warning) {
	// The API's tool_choice only controls function tools, so toolChoice none
	// omits every tool (provider-executed ones too), the tool_choice and the
	// tool warnings (TS a32df11498).
	if toolChoice.Type == types.ToolChoiceNone {
		return nil, nil, nil
	}
	if len(tools) == 0 {
		return nil, nil, nil
	}
	out := make([]map[string]interface{}, 0, len(tools))
	var warnings []types.Warning
	hasFunction := false
	for _, t := range tools {
		if t.Type == "" || t.Type == types.ToolTypeFunction || t.Type == types.ToolTypeDynamic {
			hasFunction = true
			// TS: description ?? '' (always on the wire), parameters as given.
			fn := map[string]interface{}{
				"type":        "function",
				"name":        t.Name,
				"description": t.Description,
			}
			if params := providerutils.ResponseFormatJSONSchemaOrdered(t.Parameters); params != nil {
				fn["parameters"] = params
			}
			out = append(out, fn)
			continue
		}
		if t.Type == types.ToolTypeProviderDefined || t.Type == "provider" {
			mapped, warning := mapInteractionsProviderTool(t)
			if warning != nil {
				warnings = append(warnings, *warning)
				continue
			}
			out = append(out, mapped)
			continue
		}
		msg := "Only function tools and google.* provider-defined tools are supported by google.interactions; tool dropped."
		warnings = append(warnings, types.Warning{Type: "unsupported", Feature: "tool of type " + t.Type, Details: msg, Message: msg})
	}
	var choice interface{}
	if hasFunction && toolChoice.Type != "" {
		switch toolChoice.Type {
		case types.ToolChoiceAuto:
			choice = "auto"
		case types.ToolChoiceRequired:
			choice = "any"
		case types.ToolChoiceTool:
			choice = map[string]interface{}{
				"allowed_tools": map[string]interface{}{
					"mode":  "validated",
					"tools": []string{toolChoice.ToolName},
				},
			}
		}
	}
	if len(out) == 0 {
		return nil, nil, warnings
	}
	return out, choice, warnings
}

func mapInteractionsProviderTool(t types.Tool) (map[string]interface{}, *types.Warning) {
	args := t.ProviderArgs
	if args == nil {
		args = map[string]interface{}{}
	}
	// A restriction spelt a way the args do not know (allowed_tools,
	// excluded_predefined_functions) would be dropped and leave the tool
	// unrestricted: drop the whole tool with a warning instead (round 116).
	// Every tool with arguments the request reads is checked, including
	// google_search's searchTypes and file_search's filters; google_search's
	// timeRangeFilter (TS-valid, but the Interactions API has no field for it)
	// is refused the same way.
	var knownArgs []string
	switch t.ProviderID {
	case "google.mcp_server":
		knownArgs = []string{"name", "url", "headers", "allowedTools"}
	case "google.computer_use":
		knownArgs = []string{"environment", "excludedPredefinedFunctions"}
	case "google.google_search":
		knownArgs = []string{"searchTypes"}
	case "google.file_search":
		knownArgs = []string{"fileSearchStoreNames", "topK", "metadataFilter"}
	case "google.google_maps":
		knownArgs = []string{"latitude", "longitude", "enableWidget"}
	case "google.retrieval":
		knownArgs = []string{"retrievalTypes", "vertexAiSearchConfig"}
	}
	if knownArgs != nil {
		for key := range args {
			known := false
			for _, k := range knownArgs {
				known = known || k == key
			}
			if !known {
				msg := fmt.Sprintf("provider-defined tool %s has the unrecognized argument %q, which could be a restriction that would be ignored; tool dropped.", t.ProviderID, key)
				return nil, &types.Warning{Type: "unsupported", Feature: "provider-defined tool " + t.ProviderID, Details: msg, Message: msg}
			}
		}
	}
	// searchTypes narrows the search to the listed kinds: a value that is not an
	// object, or a key other than webSearch / imageSearch (web_search), would
	// leave every kind enabled, so the tool is dropped instead.
	if t.ProviderID == "google.google_search" {
		if raw, present := args["searchTypes"]; present && raw != nil {
			bad := ""
			if st, ok := raw.(map[string]interface{}); !ok {
				bad = "searchTypes must be an object"
			} else {
				for key := range st {
					if key != "webSearch" && key != "imageSearch" {
						bad = fmt.Sprintf("searchTypes has the unrecognized key %q", key)
					}
				}
			}
			if bad != "" {
				msg := fmt.Sprintf("provider-defined tool google.google_search: %s, which could be a restriction that would be ignored; tool dropped.", bad)
				return nil, &types.Warning{Type: "unsupported", Feature: "provider-defined tool google.google_search", Details: msg, Message: msg}
			}
		}
	}
	switch t.ProviderID {
	case "google.google_search":
		tool := map[string]interface{}{"type": "google_search"}
		if st, ok := args["searchTypes"].(map[string]interface{}); ok {
			var searchTypes []string
			if st["webSearch"] != nil {
				searchTypes = append(searchTypes, "web_search")
			}
			if st["imageSearch"] != nil {
				searchTypes = append(searchTypes, "image_search")
			}
			if len(searchTypes) > 0 {
				tool["search_types"] = searchTypes
			}
		}
		return tool, nil
	case "google.code_execution":
		return map[string]interface{}{"type": "code_execution"}, nil
	case "google.url_context":
		return map[string]interface{}{"type": "url_context"}, nil
	case "google.file_search":
		return dropNilValues(map[string]interface{}{
			"type":                    "file_search",
			"file_search_store_names": args["fileSearchStoreNames"],
			"top_k":                   args["topK"],
			"metadata_filter":         args["metadataFilter"],
		}), nil
	case "google.google_maps":
		return dropNilValues(map[string]interface{}{
			"type":          "google_maps",
			"latitude":      args["latitude"],
			"longitude":     args["longitude"],
			"enable_widget": args["enableWidget"],
		}), nil
	case "google.computer_use":
		var environment interface{} = "browser"
		if e := args["environment"]; e != nil {
			environment = e
		}
		return dropNilValues(map[string]interface{}{
			"type":                        "computer_use",
			"environment":                 environment,
			"excludedPredefinedFunctions": args["excludedPredefinedFunctions"],
		}), nil
	case "google.mcp_server":
		return dropNilValues(map[string]interface{}{
			"type":          "mcp_server",
			"name":          args["name"],
			"url":           args["url"],
			"headers":       args["headers"],
			"allowed_tools": args["allowedTools"],
		}), nil
	case "google.retrieval":
		retrievalTypes := args["retrievalTypes"]
		if retrievalTypes == nil {
			retrievalTypes = []string{"vertex_ai_search"}
		}
		return dropNilValues(map[string]interface{}{
			"type":                    "retrieval",
			"retrieval_types":         retrievalTypes,
			"vertex_ai_search_config": args["vertexAiSearchConfig"],
		}), nil
	default:
		msg := fmt.Sprintf("provider-defined tool %s is not supported by google.interactions; tool dropped.", t.ProviderID)
		return nil, &types.Warning{Type: "unsupported", Feature: "provider-defined tool " + t.ProviderID, Details: msg, Message: msg}
	}
}
