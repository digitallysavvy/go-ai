package mcp

import (
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/internal/jsonrt"
)

// TestJSONRoundTripAllTypes is the W11c round trip for the marshaler types of
// this package (see pkg/internal/jsonrt for what is asserted).
func TestJSONRoundTripAllTypes(t *testing.T) {
	jsonrt.Run(t, "pkg/mcp", []jsonrt.Case{
		{Key: "pkg/mcp.ClientCapabilities", Type: reflect.TypeFor[ClientCapabilities]()},
		{Key: "pkg/mcp.ClientInfo", Type: reflect.TypeFor[ClientInfo]()},
		{Key: "pkg/mcp.CompleteResultCompletion", Type: reflect.TypeFor[CompleteResultCompletion]()},
		{Key: "pkg/mcp.CompletionsCapability", Type: reflect.TypeFor[CompletionsCapability]()},
		{Key: "pkg/mcp.EventsCapability", Type: reflect.TypeFor[EventsCapability]()},
		{Key: "pkg/mcp.LoggingCapability", Type: reflect.TypeFor[LoggingCapability]()},
		{Key: "pkg/mcp.MCPAppToolMeta", Type: reflect.TypeFor[MCPAppToolMeta](), OneWay: "marshal-only (sig M): wire shape is emitted, the default decoder does not read it back"},
		{Key: "pkg/mcp.MCPEvent", Type: reflect.TypeFor[MCPEvent](), NoZero: "the decoder requires a non-empty id (MCP events spec)", Required: []string{"EventID", "Name", "Timestamp"}, Normalised: map[string]string{"Data": "a nil Data is written as {} (data is a required object)", "HasCursor": "HasCursor marks a decoded cursor member; a Cursor set without it is written and reads back marked"}, Fix: func(v any) {
			if e := v.(*MCPEvent); e.Timestamp != "" {
				e.Timestamp = "2026-01-02T03:04:05Z"
			}
		}},
		{Key: "pkg/mcp.MCPEventDefinition", Type: reflect.TypeFor[MCPEventDefinition]()},
		{Key: "pkg/mcp.MCPEventGap", Type: reflect.TypeFor[MCPEventGap]()},
		{Key: "pkg/mcp.MCPEventTermination", Type: reflect.TypeFor[MCPEventTermination]()},
		{Key: "pkg/mcp.MCPEventTerminationError", Type: reflect.TypeFor[MCPEventTerminationError]()},
		{Key: "pkg/mcp.MCPPromptArgument", Type: reflect.TypeFor[MCPPromptArgument]()},
		{Key: "pkg/mcp.MCPResourceTemplate", Type: reflect.TypeFor[MCPResourceTemplate]()},
		{Key: "pkg/mcp.Nullable", Type: reflect.TypeFor[Nullable[string]](), Normalised: map[string]string{"Set": "Set marks a decoded value; the zero value is unset"}},
		{Key: "pkg/mcp.PromptContent", Type: reflect.TypeFor[PromptContent](), Fix: fixPrompt},
		{Key: "pkg/mcp.PromptMessage", Type: reflect.TypeFor[PromptMessage](), Fix: fixPrompt},
		{Key: "pkg/mcp.PromptsCapability", Type: reflect.TypeFor[PromptsCapability]()},
		{Key: "pkg/mcp.ResourcesCapability", Type: reflect.TypeFor[ResourcesCapability]()},
		{Key: "pkg/mcp.RootsCapability", Type: reflect.TypeFor[RootsCapability]()},
		{Key: "pkg/mcp.SamplingCapability", Type: reflect.TypeFor[SamplingCapability]()},
		{Key: "pkg/mcp.SubscribeEventResult", Type: reflect.TypeFor[SubscribeEventResult](), NoZero: "the decoder requires a non-empty id (MCP events spec)", Required: []string{"ID"}, Fix: func(v any) {
			if r := v.(*SubscribeEventResult); r.RefreshBefore != nil {
				s := "2026-01-02T03:04:05Z"
				r.RefreshBefore = &s
			}
		}},
		{Key: "pkg/mcp.inputRequiredRetryParams", Type: reflect.TypeFor[inputRequiredRetryParams]()},
		{Key: "pkg/mcp.listToolsPageResult", Type: reflect.TypeFor[listToolsPageResult](), OneWay: "decode-only wire type (sig U): the default encoder emits Go field names, so the wire documents in WireIn pin the decoder", WireIn: []string{`{"tools":[{"name":"t","inputSchema":{"type":"object"}}],"nextCursor":"c"}`}},
		{Key: "pkg/mcp.CallToolParams", Type: reflect.TypeFor[CallToolParams](), Normalised: map[string]string{"Arguments": "a nil Arguments is written as {} (TS arguments is an object)"}},
		{Key: "pkg/mcp.CallToolResult", Type: reflect.TypeFor[CallToolResult](), Required: []string{"Content"}, Normalised: map[string]string{"Content": "the elements are loose objects: the decoder keeps their raw members and presence flags (unexported)"}},
		{Key: "pkg/mcp.CompleteRequestParams", Type: reflect.TypeFor[CompleteRequestParams](), OneWay: "outbound request params: ref is written from PromptRef / ResourceRef (json:\"-\") and nothing decodes it back", NotSerialized: map[string]string{"ResourceRef": "exclusive with PromptRef, which wins when both are set"}},
		{Key: "pkg/mcp.CompleteResult", Type: reflect.TypeFor[CompleteResult]()},
		{Key: "pkg/mcp.DiscoverResult", Type: reflect.TypeFor[DiscoverResult]()},
		{Key: "pkg/mcp.ElicitResult", Type: reflect.TypeFor[ElicitResult](), OneWay: "client response: Extra members are written at the top level and the default decoder (no UnmarshalJSON) reads them as unknown members"},
		{Key: "pkg/mcp.GetPromptParams", Type: reflect.TypeFor[GetPromptParams]()},
		{Key: "pkg/mcp.GetPromptResult", Type: reflect.TypeFor[GetPromptResult](), Normalised: map[string]string{"Messages": "the elements are loose objects: the decoder keeps their raw members and presence flags (unexported)"}},
		{Key: "pkg/mcp.InitializeResult", Type: reflect.TypeFor[InitializeResult]()},
		{Key: "pkg/mcp.ListEventsResult", Type: reflect.TypeFor[ListEventsResult](), Fix: fixEvents, Known: map[string]string{"zero": "CR-4", "field Events absent": "CR-4"}},
		{Key: "pkg/mcp.ListPromptsResult", Type: reflect.TypeFor[ListPromptsResult]()},
		{Key: "pkg/mcp.ListResourceTemplatesResult", Type: reflect.TypeFor[ListResourceTemplatesResult]()},
		{Key: "pkg/mcp.ListResourcesResult", Type: reflect.TypeFor[ListResourcesResult]()},
		{Key: "pkg/mcp.ListToolsResult", Type: reflect.TypeFor[ListToolsResult](), Normalised: map[string]string{"Tools": "the elements are loose objects: the decoder keeps their raw members and presence flags (unexported)"}},
		{Key: "pkg/mcp.MCPAppResource", Type: reflect.TypeFor[MCPAppResource]()},
		{Key: "pkg/mcp.MCPMessage", Type: reflect.TypeFor[MCPMessage](), Discriminators: map[string][]string{"Method": {"", "tools/list"}}, Fix: func(v any) {
			// a response (no method) carries a result or an error, the error wins when both
			// are set; a request / notification has a method and no result or error
			m := v.(*MCPMessage)
			m.ID = "id1" // a mixed-leaf map would be marked in map order (cr-th-L2.md CR-1)
			if m.Error != nil {
				m.Error.Data = "d"
				m.Result, m.Method = nil, ""
			} else if m.Method == "" && m.Result == nil {
				m.Method = "tools/list"
			}
		}},
		{Key: "pkg/mcp.MCPPrompt", Type: reflect.TypeFor[MCPPrompt]()},
		{Key: "pkg/mcp.MCPResource", Type: reflect.TypeFor[MCPResource]()},
		{Key: "pkg/mcp.MCPTool", Type: reflect.TypeFor[MCPTool](), Normalised: map[string]string{"(unexported state)": "titlePresent / inputSchemaHint are derived by the decoder"}},
		{Key: "pkg/mcp.ReadResourceResult", Type: reflect.TypeFor[ReadResourceResult](), Normalised: map[string]string{"Contents": "the elements are loose objects: the decoder keeps their raw members and presence flags (unexported)"}},
		{Key: "pkg/mcp.ResourceContent", Type: reflect.TypeFor[ResourceContent](), Normalised: map[string]string{"(unexported state)": "presence flags and raw members are derived by the decoder"}},
		{Key: "pkg/mcp.ServerCapabilities", Type: reflect.TypeFor[ServerCapabilities]()},
		{Key: "pkg/mcp.ServerInfo", Type: reflect.TypeFor[ServerInfo]()},
		{Key: "pkg/mcp.ToolResultContent", Type: reflect.TypeFor[ToolResultContent](), Normalised: map[string]string{"(unexported state)": "presence flags and raw members are derived by the decoder", "Resource": "the elements are loose objects: the decoder keeps their raw members and presence flags (unexported)"}},
		{Key: "pkg/mcp.ToolsCapability", Type: reflect.TypeFor[ToolsCapability]()},
	})
}

// fixPrompt sets the presence state a decode of the written document derives
// (the filler leaves unexported fields zero): wirePresent names the members the
// wire carried with an empty value, textPresent / blobPresent the string fields.
func fixPrompt(v any) {
	var c *PromptContent
	switch x := v.(type) {
	case *PromptContent:
		c = x
	case *PromptMessage:
		c = &x.Content
	}
	if r := c.Resource; r != nil {
		r.textPresent, r.blobPresent = r.Text != "", r.Blob != ""
	}
}

// fixEvents gives every event definition valid delivery modes (the decoder
// rejects others).
func fixEvents(v any) {
	for i := range v.(*ListEventsResult).Events {
		v.(*ListEventsResult).Events[i].Delivery = []string{"webhook", "poll"}
	}
}
