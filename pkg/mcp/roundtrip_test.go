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
