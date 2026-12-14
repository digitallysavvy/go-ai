package mcp

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	"github.com/digitallysavvy/go-ai/pkg/internal/zodlite"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ProtocolVersion is the legacy MCP protocol version this client advertises
// during a classic `initialize` handshake. It is an alias of
// LatestLegacyProtocolVersion, kept for source compatibility.
//
// Deprecated: use LatestLegacyProtocolVersion. Prefer LatestProtocolVersion
// when probing the 2026 `server/discover` handshake (see
// MCPClientConfig.ProtocolVersionDiscovery).
const ProtocolVersion = LatestLegacyProtocolVersion

// LatestProtocolVersion is the newest ("modern era") MCP protocol version,
// negotiated via the `server/discover` method (hash e6a9927). Matches TS
// LATEST_PROTOCOL_VERSION (types.ts).
const LatestProtocolVersion = "2026-07-28"

// LatestLegacyProtocolVersion is the newest protocol version negotiated via
// the classic `initialize` handshake (the "legacy era", used by every MCP
// client before the 2026-07-28 `server/discover` addition). Matches TS
// LATEST_LEGACY_PROTOCOL_VERSION (types.ts).
const LatestLegacyProtocolVersion = "2025-11-25"

// SupportedProtocolVersions lists all MCP protocol versions this client
// understands, in order of preference (newest first). During capability
// negotiation the client advertises these versions so that the server can
// select the highest mutually-supported version.
var SupportedProtocolVersions = []string{
	LatestProtocolVersion,
	LatestLegacyProtocolVersion,
	"2025-06-18",
	"2025-03-26",
	"2024-11-05",
}

// DefaultProtocolDiscoveryTimeout bounds how long the client waits for a
// `server/discover` response before falling back to the legacy `initialize`
// handshake. Matches TS DEFAULT_PROTOCOL_DISCOVERY_TIMEOUT (mcp-client.ts).
const DefaultProtocolDiscoveryTimeoutMS = 1000

// ModernProtocolErrorCodes are JSON-RPC error codes a server uses to signal a
// hard failure during modern-era protocol negotiation (as opposed to simply
// not supporting `server/discover`, which the client treats as "fall back to
// legacy"). Matches TS MODERN_PROTOCOL_ERROR_CODES (mcp-client.ts).
var ModernProtocolErrorCodes = []int{-32020, -32021, -32022}

// MCPMessage represents a generic MCP protocol message
type MCPMessage struct {
	JSONRpc string          `json:"jsonrpc"`
	ID      interface{}     `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *MCPError       `json:"error,omitempty"`
}

// MarshalJSON writes the TS key order (tools-04): a request or notification
// is {method, params, jsonrpc, id} ({...request, jsonrpc, id}), a response
// {jsonrpc, id, result | error}. Absent members are left out as before.
func (m MCPMessage) MarshalJSON() ([]byte, error) {
	obj := jsonorder.New()
	set := func(key string, value interface{}) { obj.Set(key, value) }
	if m.Method != "" {
		set("method", m.Method)
		if len(m.Params) > 0 {
			set("params", m.Params)
		}
		set("jsonrpc", m.JSONRpc)
		if m.ID != nil {
			set("id", m.ID)
		}
	} else {
		set("jsonrpc", m.JSONRpc)
		if m.ID != nil {
			set("id", m.ID)
		}
		if len(m.Params) > 0 {
			set("params", m.Params)
		}
		if len(m.Result) > 0 {
			set("result", m.Result)
		}
		if m.Error != nil {
			set("error", m.Error)
		}
	}
	return cycleguard.CatchMarshal("mcp: encoding MCPMessage", obj.MarshalJSON)
}

// MCPError represents an error in the MCP protocol
type MCPError struct {
	Code    int         `json:"code"`
	Message string      `json:"message"`
	Data    interface{} `json:"data,omitempty"`
}

// Error returns the error message, so a JSON-RPC error body can be the Cause
// of an MCPClientError (TS `cause: jsonRpcMessage.error`).
func (e *MCPError) Error() string { return e.Message }

// Standard JSON-RPC 2.0 error codes
const (
	ErrorCodeParseError     = -32700
	ErrorCodeInvalidRequest = -32600
	ErrorCodeMethodNotFound = -32601
	ErrorCodeInvalidParams  = -32602
	ErrorCodeInternalError  = -32603
)

// MCP-specific error codes
const (
	ErrorCodeToolNotFound      = -32000
	ErrorCodeToolExecutionFail = -32001
	ErrorCodeResourceNotFound  = -32002
	ErrorCodeUnauthorized      = -32003
)

// MCPTool represents a tool exposed via MCP
type MCPTool struct {
	Name         string                 `json:"name"`
	Title        string                 `json:"title,omitempty"`
	Description  string                 `json:"description,omitempty"`
	InputSchema  map[string]interface{} `json:"inputSchema"`
	OutputSchema map[string]interface{} `json:"outputSchema,omitempty"`
	Annotations  map[string]interface{} `json:"annotations,omitempty"`
	Meta         map[string]interface{} `json:"_meta,omitempty"`
	// Extra holds keys the schema does not name (TS looseObject passthrough),
	// e.g. icons or execution.
	Extra map[string]interface{} `json:"-"`

	titlePresent bool
	// inputSchemaHint is the inputSchema as the server sent it, with its key
	// order (a Go map has none). ToolFromMCP records it in
	// Tool.ParameterKeyOrder, so the schema reaches the model in the
	// server's key order, like TS (a JS object keeps insertion order).
	inputSchemaHint interface{}
}

func (t *MCPTool) UnmarshalJSON(data []byte) error {
	type mcpToolJSON struct {
		Name         string                 `json:"name"`
		Title        string                 `json:"title,omitempty"`
		Description  string                 `json:"description,omitempty"`
		InputSchema  map[string]interface{} `json:"inputSchema"`
		OutputSchema map[string]interface{} `json:"outputSchema,omitempty"`
		Annotations  map[string]interface{} `json:"annotations,omitempty"`
		Meta         map[string]interface{} `json:"_meta,omitempty"`
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var out mcpToolJSON
	if err := jsonexact.UnmarshalPlain(data, &out); err != nil {
		return err
	}
	*t = MCPTool{
		Name:         out.Name,
		Title:        out.Title,
		Description:  out.Description,
		InputSchema:  out.InputSchema,
		OutputSchema: out.OutputSchema,
		Annotations:  out.Annotations,
		Meta:         out.Meta,
		Extra:        decodeLooseExtra(data, out),
	}
	_, t.titlePresent = raw["title"]
	if rawSchema, ok := raw["inputSchema"]; ok {
		if hint, ok := jsonorder.Parse(rawSchema); ok {
			t.inputSchemaHint = hint
		}
	}
	return nil
}

type mcpToolEncoding MCPTool

// MarshalJSON encodes the tool followed by its Extra keys.
func (t MCPTool) MarshalJSON() ([]byte, error) {
	return marshalLoose(mcpToolEncoding(t), t.Extra)
}

// MCPResource represents a resource exposed via MCP
type MCPResource struct {
	URI         string                 `json:"uri"`
	Name        string                 `json:"name"`
	Title       string                 `json:"title,omitempty"`
	Description string                 `json:"description,omitempty"`
	MimeType    string                 `json:"mimeType,omitempty"`
	Size        *int64                 `json:"size,omitempty"`
	Metadata    interface{}            `json:"metadata,omitempty"`
	Meta        map[string]interface{} `json:"_meta,omitempty"`

	// Extra holds keys the schema does not name (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// MCPPrompt represents a prompt template exposed via MCP
type MCPPrompt struct {
	Name        string                 `json:"name"`
	Title       string                 `json:"title,omitempty"`
	Description string                 `json:"description,omitempty"`
	Arguments   []MCPPromptArgument    `json:"arguments,omitempty"`
	Template    string                 `json:"template,omitempty"`
	Metadata    map[string]interface{} `json:"metadata,omitempty"`

	// Extra holds keys the schema does not name (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// MCPPromptArgument represents an argument to a prompt template
type MCPPromptArgument struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Required    bool   `json:"required,omitempty"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// InitializeParams represents parameters for the initialize request
type InitializeParams struct {
	ProtocolVersion string             `json:"protocolVersion"`
	Capabilities    ClientCapabilities `json:"capabilities"`
	ClientInfo      ClientInfo         `json:"clientInfo"`
}

// InitializeResult represents the result of an initialize request
type InitializeResult struct {
	ProtocolVersion string             `json:"protocolVersion"`
	Capabilities    ServerCapabilities `json:"capabilities"`
	ServerInfo      ServerInfo         `json:"serverInfo"`
	Instructions    string             `json:"instructions,omitempty"`

	// Meta is the result's `_meta` (TS ResultSchema).
	Meta map[string]interface{} `json:"_meta,omitempty"`
	// ResultType is the result's `resultType` (TS ResultSchema).
	ResultType string `json:"resultType,omitempty"`
	// Extra holds keys the schema does not name (TS InitializeResultSchema is
	// a loose object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

type initializeResultAlias InitializeResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra.
func (r *InitializeResult) UnmarshalJSON(data []byte) error {
	var a initializeResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = InitializeResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r InitializeResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(initializeResultAlias(r), r.Extra)
}

// ClientCapabilities represents capabilities of the MCP client
type ClientCapabilities struct {
	Experimental map[string]interface{} `json:"experimental,omitempty"`
	Extensions   map[string]interface{} `json:"extensions,omitempty"`
	Roots        *RootsCapability       `json:"roots,omitempty"`
	Sampling     *SamplingCapability    `json:"sampling,omitempty"`
	Elicitation  map[string]interface{} `json:"elicitation,omitempty"`

	// Extra holds keys the schema does not name (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ServerCapabilities represents capabilities of the MCP server
type ServerCapabilities struct {
	// Events advertises support for the experimental events/* methods.
	Events *EventsCapability `json:"events,omitempty"`
	// Extensions holds the server's declared protocol extensions keyed by
	// extension identifier (TS ServerCapabilities.extensions). MCP Events
	// (SEP-3415) is declared under MCPEventsExtensionName.
	Extensions   map[string]interface{} `json:"extensions,omitempty"`
	Experimental map[string]interface{} `json:"experimental,omitempty"`
	Logging      *LoggingCapability     `json:"logging,omitempty"`
	// Completions advertises support for the completion/complete method
	// (hash 68a739a). See (*MCPClient).Complete.
	Completions *CompletionsCapability `json:"completions,omitempty"`
	Prompts     *PromptsCapability     `json:"prompts,omitempty"`
	Resources   *ResourcesCapability   `json:"resources,omitempty"`
	Tools       *ToolsCapability       `json:"tools,omitempty"`
	// Elicitation advertises support for elicitation requests (TS
	// ServerCapabilities.elicitation, e.g. applyDefaults).
	Elicitation map[string]interface{} `json:"elicitation,omitempty"`

	// Extra holds keys the schema does not name (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// EventsCapability represents the experimental events capability.
type EventsCapability struct {
	ListChanged *bool `json:"listChanged,omitempty"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// CompletionsCapability represents the completions capability.
type CompletionsCapability struct {
	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
}

// RootsCapability represents the roots capability
type RootsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// SamplingCapability represents the sampling capability
type SamplingCapability struct {
	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
}

// LoggingCapability represents the logging capability
type LoggingCapability struct {
	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
}

// PromptsCapability represents the prompts capability
type PromptsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ResourcesCapability represents the resources capability
type ResourcesCapability struct {
	Subscribe   bool `json:"subscribe,omitempty"`
	ListChanged bool `json:"listChanged,omitempty"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ToolsCapability represents the tools capability
type ToolsCapability struct {
	ListChanged bool `json:"listChanged,omitempty"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ClientInfo represents information about the MCP client
type ClientInfo struct {
	Name    string `json:"name"`
	Version string `json:"version"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ServerInfo represents information about the MCP server
type ServerInfo struct {
	Name    string `json:"name"`
	Title   string `json:"title,omitempty"`
	Version string `json:"version"`

	// extraJSON holds the JSON of keys the schema does not name (TS
	// looseObject passthrough); read it with Extra(). A string keeps the type comparable.
	extraJSON string
	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ListToolsParams represents parameters for listing tools
type ListToolsParams struct {
	Cursor string `json:"cursor,omitempty"`
}

// ListToolsResult represents the result of listing tools
type ListToolsResult struct {
	Tools      []MCPTool `json:"tools"`
	NextCursor string    `json:"nextCursor,omitempty"`
	// Meta is the result's `_meta` (TS ResultSchema).
	Meta map[string]interface{} `json:"_meta,omitempty"`
	// ResultType is the result's `resultType` (TS ResultSchema).
	ResultType string `json:"resultType,omitempty"`
	// Extra holds keys the schema does not name (TS ResultSchema is a loose
	// object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// CallToolParams represents parameters for calling a tool
type CallToolParams struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments,omitempty"`
}

func (p CallToolParams) MarshalJSON() ([]byte, error) {
	type callToolParamsJSON struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}
	args := p.Arguments
	if args == nil {
		args = map[string]interface{}{}
	}
	return jsonstr.Marshal(callToolParamsJSON{Name: p.Name, Arguments: args})
}

// CallToolResult represents the result of calling a tool
type CallToolResult struct {
	Content           []ToolResultContent    `json:"content,omitempty"`
	StructuredContent interface{}            `json:"structuredContent,omitempty"`
	ToolResult        interface{}            `json:"toolResult,omitempty"`
	IsError           bool                   `json:"isError,omitempty"`
	Metadata          map[string]interface{} `json:"_meta,omitempty"`

	rawFields                map[string]json.RawMessage
	rawFieldOrder            []string
	isErrorPresent           bool
	contentPresent           bool
	structuredContentPresent bool
	toolResultPresent        bool
	metadataPresent          bool
	// looseToolResult marks a result only the loose toolResult arm
	// accepts: content and isError are kept as sent (rawFields).
	looseToolResult bool
}

// isErrorResult also recognizes the boolean flag from the loose toolResult arm,
// which keeps the original fields when the typed content decoder rejects them.
func (r CallToolResult) isErrorResult() bool {
	return r.IsError || (r.looseToolResult && string(r.rawFields["isError"]) == "true")
}

func (r *CallToolResult) UnmarshalJSON(data []byte) error {
	type callToolResultJSON struct {
		Content           []ToolResultContent    `json:"content,omitempty"`
		StructuredContent interface{}            `json:"structuredContent,omitempty"`
		ToolResult        interface{}            `json:"toolResult,omitempty"`
		IsError           bool                   `json:"isError,omitempty"`
		Metadata          map[string]interface{} `json:"_meta,omitempty"`
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	var out callToolResultJSON
	looseArm := false
	err := jsonexact.UnmarshalPlain(data, &out)
	if err == nil && bytes.Equal(bytes.TrimSpace(raw["isError"]), []byte("null")) {
		// z.boolean().default(false).optional() accepts undefined, not null
		// (json.Unmarshal would read null into false): only the loose
		// toolResult arm takes such a result.
		err = errors.New("isError must be a boolean")
	}
	if err == nil {
		// CallToolResultWithStructuredContentSchema: without content,
		// structuredContent is z.json(), so a non-finite number in it
		// (JSON.parse of 1e400, ruling 4) fails that arm too.
		_, hasContent := raw["content"]
		_, hasStructured := raw["structuredContent"]
		if !hasContent && hasStructured {
			if bad := zodlite.JSON(out.StructuredContent, true, []interface{}{"structuredContent"}); bad != nil {
				err = bad
			}
		}
	}
	if err != nil {
		if _, hasToolResult := raw["toolResult"]; !hasToolResult {
			return err
		}
		// TS CallToolResultSchema's toolResult arm is a loose object: content
		// and isError of any type pass through unvalidated.
		var looseFields struct {
			ToolResult interface{}            `json:"toolResult"`
			Metadata   map[string]interface{} `json:"_meta,omitempty"`
		}
		if looseErr := jsonexact.UnmarshalPlain(data, &looseFields); looseErr != nil {
			return err
		}
		out = callToolResultJSON{ToolResult: looseFields.ToolResult, Metadata: looseFields.Metadata}
		looseArm = true
	}
	*r = CallToolResult{
		Content:           out.Content,
		StructuredContent: out.StructuredContent,
		ToolResult:        out.ToolResult,
		IsError:           out.IsError,
		Metadata:          out.Metadata,
		rawFields:         copyRawFields(raw),
		rawFieldOrder:     jsonObjectFieldOrder(data),
		looseToolResult:   looseArm,
	}
	_, r.isErrorPresent = raw["isError"]
	_, r.contentPresent = raw["content"]
	_, r.structuredContentPresent = raw["structuredContent"]
	_, r.toolResultPresent = raw["toolResult"]
	_, r.metadataPresent = raw["_meta"]

	// Mirror TS CallToolResultWithStructuredContentSchema (types.ts): when a
	// result carries structuredContent but no content field at all, synthesize
	// a single text content block from it (JSON.stringify equivalent) and
	// default isError to false, tolerating any JSON-serializable value
	// (object/array/string/number/boolean/null).
	if !r.contentPresent && r.structuredContentPresent && !looseArm {
		// JSON.stringify(result.structuredContent): the server's key order,
		// no HTML escaping.
		text := jsonStringifyRaw(raw["structuredContent"])
		r.Content = []ToolResultContent{{
			Type:              "text",
			Text:              text,
			textPresent:       true,
			textStringPresent: true,
		}}
		r.contentPresent = true
		if !r.isErrorPresent {
			r.IsError = false
		}
	}
	return nil
}

func (r CallToolResult) MarshalJSON() ([]byte, error) {
	if r.looseToolResult && r.Content == nil && !r.IsError {
		// The loose toolResult arm keeps content and isError as sent.
		r.contentPresent, r.isErrorPresent = false, false
	}
	contentPresent := r.contentPresent || r.Content != nil
	structuredContentPresent := r.structuredContentPresent || r.StructuredContent != nil
	toolResultPresent := r.toolResultPresent || r.ToolResult != nil
	metadataPresent := r.metadataPresent || r.Metadata != nil
	var w objectWriter
	if contentPresent {
		if err := w.value("content", r.Content); err != nil {
			return nil, err
		}
	}
	if structuredContentPresent {
		if err := w.value("structuredContent", r.StructuredContent); err != nil {
			return nil, err
		}
	}
	if toolResultPresent {
		if err := w.value("toolResult", r.ToolResult); err != nil {
			return nil, err
		}
	}
	if r.IsError || r.isErrorPresent || contentPresent {
		if err := w.value("isError", r.IsError); err != nil {
			return nil, err
		}
	}
	if metadataPresent {
		if err := w.value("_meta", r.Metadata); err != nil {
			return nil, err
		}
	}
	w.raw(r.rawFields)
	// zod emits the schema's keys first (ResultSchema's _meta and resultType,
	// then the variant's), then the loose extras in wire order.
	return w.bytes(callToolResultKeyOrder, r.rawFieldOrder), nil
}

var callToolResultKeyOrder = []string{"_meta", "resultType", "content", "structuredContent", "toolResult", "isError"}

// toolResultContentKeyOrder is the key order of the zod schema of a content
// block of the given type; the block's other keys follow in wire order.
func toolResultContentKeyOrder(contentType string) []string {
	switch contentType {
	case "text":
		return []string{"type", "text"}
	case "image":
		return []string{"type", "data", "mimeType"}
	case "resource":
		return []string{"type", "resource"}
	case "resource_link":
		return []string{"type", "uri", "name", "description", "mimeType"}
	}
	return []string{"type"}
}

// ToolResultContent represents content in a tool result
type ToolResultContent struct {
	Type        string                 `json:"type"` // "text", "image", "resource", "resource_link"
	Text        string                 `json:"text,omitempty"`
	Data        string                 `json:"data,omitempty"` // base64 for image
	MimeType    string                 `json:"mimeType,omitempty"`
	URI         string                 `json:"uri,omitempty"` // for resource/resource_link
	Name        string                 `json:"name,omitempty"`
	Title       string                 `json:"title,omitempty"`
	Description string                 `json:"description,omitempty"`
	Resource    *ResourceContent       `json:"resource,omitempty"`
	Metadata    interface{}            `json:"metadata,omitempty"`
	Meta        map[string]interface{} `json:"_meta,omitempty"`

	rawFields             map[string]json.RawMessage
	rawFieldOrder         []string
	textPresent           bool
	textStringPresent     bool
	dataPresent           bool
	dataStringPresent     bool
	mimeTypePresent       bool
	mimeTypeStringPresent bool
}

// UnmarshalJSON tracks presence for fields where the TypeScript MCP
// toModelOutput path uses property-existence checks rather than truthiness.
func (c *ToolResultContent) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}

	*c = ToolResultContent{
		rawFields:     copyRawFields(raw),
		rawFieldOrder: jsonObjectFieldOrder(data),
	}
	unmarshalStringField(raw, "type", &c.Type)
	c.textPresent, c.textStringPresent = unmarshalStringField(raw, "text", &c.Text)
	c.dataPresent, c.dataStringPresent = unmarshalStringField(raw, "data", &c.Data)
	c.mimeTypePresent, c.mimeTypeStringPresent = unmarshalStringField(raw, "mimeType", &c.MimeType)
	unmarshalStringField(raw, "uri", &c.URI)
	unmarshalStringField(raw, "name", &c.Name)
	unmarshalStringField(raw, "title", &c.Title)
	unmarshalStringField(raw, "description", &c.Description)
	// The content schemas are loose objects: a resource, metadata or _meta
	// member that does not fit the Go field (an unknown block type may carry
	// anything there) stays in the raw members and is written back as sent.
	// A "resource" block with a bad resource fails validateCallToolResult.
	if rawResource, ok := raw["resource"]; ok && string(rawResource) != "null" {
		if err := json.Unmarshal(rawResource, &c.Resource); err != nil {
			c.Resource = nil
		}
	}
	if rawMetadata, ok := raw["metadata"]; ok && string(rawMetadata) != "null" {
		if err := jsonexact.UnmarshalPlain(rawMetadata, &c.Metadata); err != nil {
			c.Metadata = nil
		}
	}
	if rawMeta, ok := raw["_meta"]; ok && string(rawMeta) != "null" {
		if err := jsonexact.UnmarshalPlain(rawMeta, &c.Meta); err != nil {
			c.Meta = nil
		}
	}
	return nil
}

func (c ToolResultContent) MarshalJSON() ([]byte, error) {
	var w objectWriter
	w.str("type", c.Type, c.Type != "")
	w.str("text", c.Text, c.Text != "" || c.textStringPresent)
	w.str("data", c.Data, c.Data != "" || c.dataStringPresent)
	w.str("mimeType", c.MimeType, c.MimeType != "" || c.mimeTypeStringPresent)
	w.str("uri", c.URI, c.URI != "")
	w.str("name", c.Name, c.Name != "")
	w.str("title", c.Title, c.Title != "")
	w.str("description", c.Description, c.Description != "")
	if c.Resource != nil {
		if err := w.value("resource", c.Resource); err != nil {
			return nil, err
		}
	}
	if c.Metadata != nil {
		if err := w.value("metadata", c.Metadata); err != nil {
			return nil, err
		}
	}
	if c.Meta != nil {
		if err := w.value("_meta", c.Meta); err != nil {
			return nil, err
		}
	}
	w.raw(c.rawFields)
	return w.bytes(toolResultContentKeyOrder(c.Type), c.rawFieldOrder), nil
}

func copyRawFields(raw map[string]json.RawMessage) map[string]json.RawMessage {
	if len(raw) == 0 {
		return nil
	}
	out := make(map[string]json.RawMessage, len(raw))
	for key, value := range raw {
		out[key] = append(json.RawMessage(nil), value...)
	}
	return out
}

func jsonObjectFieldOrder(data []byte) []string {
	decoder := json.NewDecoder(bytes.NewReader(data))
	token, err := decoder.Token()
	if err != nil {
		return nil
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil
	}
	var order []string
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return order
		}
		key, ok := token.(string)
		if !ok {
			return order
		}
		order = append(order, key)
		var skip json.RawMessage
		if err := decoder.Decode(&skip); err != nil {
			return order
		}
	}
	return order
}

func unmarshalStringField(raw map[string]json.RawMessage, key string, target *string) (present bool, stringPresent bool) {
	value, ok := raw[key]
	if !ok {
		return false, false
	}
	var decoded string
	if err := json.Unmarshal(value, &decoded); err == nil {
		*target = decoded
		return true, true
	}
	return true, false
}

// objectWriter builds a JSON object from known fields and the raw fields the
// wire message carried, the way a TS client holds it after zod parsed the
// message: the schema's keys first (in schema order), then the other keys in
// the sender's order; every value is written as JSON.stringify would.
type objectWriter struct {
	keys []string
	vals map[string]string
}

func (w *objectWriter) set(key, val string) {
	if w.vals == nil {
		w.vals = map[string]string{}
	}
	if _, ok := w.vals[key]; !ok {
		w.keys = append(w.keys, key)
	}
	w.vals[key] = val
}

func (w *objectWriter) str(key, value string, emit bool) {
	if !emit {
		return
	}
	b, _ := jsonstr.Marshal(value) //nolint:errcheck // strings always encode
	w.set(key, string(b))
}

func (w *objectWriter) value(key string, value interface{}) error {
	b, err := jsonstr.Marshal(value)
	if err != nil {
		return err
	}
	w.set(key, string(b))
	return nil
}

// raw adds the wire fields that no known field already wrote.
func (w *objectWriter) raw(fields map[string]json.RawMessage) {
	names := make([]string, 0, len(fields))
	for key := range fields {
		if _, ok := w.vals[key]; !ok {
			names = append(names, key)
		}
	}
	sort.Strings(names)
	for _, key := range names {
		w.set(key, jsonStringifyRaw(fields[key]))
	}
}

func (w *objectWriter) bytes(schemaOrder, wireOrder []string) []byte {
	ordered := make([]string, 0, len(w.keys))
	seen := make(map[string]bool, len(w.keys))
	for _, key := range schemaOrder {
		if _, ok := w.vals[key]; ok && !seen[key] {
			seen[key] = true
			ordered = append(ordered, key)
		}
	}
	for _, key := range wireOrder {
		if _, ok := w.vals[key]; ok && !seen[key] {
			seen[key] = true
			ordered = append(ordered, key)
		}
	}
	for _, key := range w.keys {
		if !seen[key] {
			ordered = append(ordered, key)
		}
	}
	var buf bytes.Buffer
	buf.WriteByte('{')
	for i, key := range ordered {
		if i > 0 {
			buf.WriteByte(',')
		}
		k, _ := jsonstr.Marshal(key) //nolint:errcheck // strings always encode
		buf.Write(k)
		buf.WriteByte(':')
		buf.WriteString(w.vals[key])
	}
	buf.WriteByte('}')
	return buf.Bytes()
}

// jsonStringifyRaw is JSON.stringify(JSON.parse(raw)): the text a TS client
// holds after parsing the wire message. Object key order is kept, strings are
// written without HTML escaping (and without the escapes the sender used) and
// numbers in JavaScript notation. Text that does not parse is returned as is.
func jsonStringifyRaw(raw json.RawMessage) string {
	if len(raw) == 0 {
		return "null"
	}
	tree, ok := jsonorder.Parse(raw)
	if !ok {
		return string(raw)
	}
	return jsonorder.Stringify(jsNumbers(tree))
}

// jsNumbers returns the ordered tree with its numbers as float64, the form
// JSON.parse gives them (a number outside the double range is Infinity, which
// JSON.stringify writes as null).
func jsNumbers(v interface{}) interface{} {
	switch x := v.(type) {
	case *jsonorder.Object:
		out := jsonorder.New()
		for _, k := range x.Keys() {
			val, _ := x.Get(k)
			out.Set(k, jsNumbers(val))
		}
		return out
	case []interface{}:
		out := make([]interface{}, len(x))
		for i, e := range x {
			out[i] = jsNumbers(e)
		}
		return out
	case json.Number:
		f, err := x.Float64()
		if err != nil || math.IsInf(f, 0) {
			return nil
		}
		return f
	}
	return v
}

func (c ToolResultContent) hasTextField() bool {
	return c.Text != "" || c.textPresent
}

func (c ToolResultContent) hasDataField() bool {
	return c.Data != "" || c.dataPresent
}

func (c ToolResultContent) hasMimeTypeField() bool {
	return c.MimeType != "" || c.mimeTypePresent
}

// ListResourcesParams represents parameters for listing resources
type ListResourcesParams struct {
	Cursor string `json:"cursor,omitempty"`
}

// ListResourcesResult represents the result of listing resources
type ListResourcesResult struct {
	Resources  []MCPResource `json:"resources"`
	NextCursor string        `json:"nextCursor,omitempty"`
	// Meta is the result's `_meta` (TS ResultSchema).
	Meta map[string]interface{} `json:"_meta,omitempty"`
	// ResultType is the result's `resultType` (TS ResultSchema).
	ResultType string `json:"resultType,omitempty"`
	// Extra holds keys the schema does not name (TS ResultSchema is a loose
	// object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ReadResourceParams represents parameters for reading a resource
type ReadResourceParams struct {
	URI string `json:"uri"`
}

// ReadResourceResult represents the result of reading a resource
type ReadResourceResult struct {
	Contents []ResourceContent `json:"contents"`
	// Meta is the result's `_meta` (TS ResultSchema).
	Meta map[string]interface{} `json:"_meta,omitempty"`
	// ResultType is the result's `resultType` (TS ResultSchema).
	ResultType string `json:"resultType,omitempty"`
	// Extra holds keys the schema does not name (TS ResultSchema is a loose
	// object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ResourceContent represents content of a resource
type ResourceContent struct {
	URI      string                 `json:"uri"`
	Name     string                 `json:"name,omitempty"`
	Title    string                 `json:"title,omitempty"`
	MimeType string                 `json:"mimeType,omitempty"`
	Text     string                 `json:"text,omitempty"`
	Blob     string                 `json:"blob,omitempty"` // base64 encoded
	Meta     map[string]interface{} `json:"_meta,omitempty"`
	// Extra holds keys the schema does not name (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string

	// textPresent / blobPresent record that the wire object carried the
	// field as a string, so an empty "text" still wins over a blob the way
	// the TS `typeof content.text === 'string'` check does.
	textPresent bool
	blobPresent bool
}

type resourceContentAlias ResourceContent

// UnmarshalJSON decodes the content and records which of text/blob were
// present as strings.
func (r *ResourceContent) UnmarshalJSON(data []byte) error {
	var alias resourceContentAlias
	moved, err := decodeTolerant(data, &alias)
	if err != nil {
		return err
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*r = ResourceContent(alias)
	r.Extra = mergeExtra(decodeLooseExtra(data, alias), moved)
	r.wirePresent = presentEmpty(data, alias)
	r.textPresent = isJSONString(raw["text"])
	r.blobPresent = isJSONString(raw["blob"])
	return nil
}

// MarshalJSON keeps an empty text/blob string that was present on the wire.
func (r ResourceContent) MarshalJSON() ([]byte, error) {
	out := struct {
		URI      string                 `json:"uri"`
		Name     string                 `json:"name,omitempty"`
		Title    string                 `json:"title,omitempty"`
		MimeType string                 `json:"mimeType,omitempty"`
		Text     *string                `json:"text,omitempty"`
		Blob     *string                `json:"blob,omitempty"`
		Meta     map[string]interface{} `json:"_meta,omitempty"`

		wirePresent string
	}{URI: r.URI, Name: r.Name, Title: r.Title, MimeType: r.MimeType, Meta: r.Meta, wirePresent: r.wirePresent}
	if r.Text != "" || r.textPresent {
		out.Text = &r.Text
	}
	if r.Blob != "" || r.blobPresent {
		out.Blob = &r.Blob
	}
	return marshalLooseKeep(out, r.Extra)
}

// MCPResourceTemplate represents a resource template exposed via MCP
// (`resources/templates/list`), matching TS ResourceTemplateSchema
// (types.ts, hash 5d12eaa).
type MCPResourceTemplate struct {
	URITemplate string                 `json:"uriTemplate"`
	Name        string                 `json:"name"`
	Title       string                 `json:"title,omitempty"`
	Description string                 `json:"description,omitempty"`
	MimeType    string                 `json:"mimeType,omitempty"`
	Meta        map[string]interface{} `json:"_meta,omitempty"`

	// Extra holds keys the schema does not name (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ListResourceTemplatesResult represents the result of listing resource
// templates via `resources/templates/list`, matching TS
// ListResourceTemplatesResultSchema (types.ts: ResultSchema.extend({
// resourceTemplates })). Unlike ListResourcesResult, this result is not
// paginated in the MCP spec (no nextCursor field).
type ListResourceTemplatesResult struct {
	ResourceTemplates []MCPResourceTemplate  `json:"resourceTemplates"`
	Meta              map[string]interface{} `json:"_meta,omitempty"`

	// ResultType is the result's `resultType` (TS ResultSchema).
	ResultType string `json:"resultType,omitempty"`
	// Extra holds keys the schema does not name (TS ResultSchema is a loose
	// object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// ListPromptsParams represents parameters for listing prompts
type ListPromptsParams struct {
	Cursor string `json:"cursor,omitempty"`
}

// ListPromptsResult represents the result of listing prompts
type ListPromptsResult struct {
	Prompts    []MCPPrompt `json:"prompts"`
	NextCursor string      `json:"nextCursor,omitempty"`
	// Meta is the result's `_meta` (TS ResultSchema).
	Meta map[string]interface{} `json:"_meta,omitempty"`
	// ResultType is the result's `resultType` (TS ResultSchema).
	ResultType string `json:"resultType,omitempty"`
	// Extra holds keys the schema does not name (TS ResultSchema is a loose
	// object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// GetPromptParams represents parameters for getting a prompt
type GetPromptParams struct {
	Name      string                 `json:"name"`
	Arguments map[string]interface{} `json:"arguments,omitempty"`
}

func (p GetPromptParams) MarshalJSON() ([]byte, error) {
	if p.Arguments == nil {
		return jsonstr.Marshal(struct {
			Name string `json:"name"`
		}{Name: p.Name})
	}
	return jsonstr.Marshal(struct {
		Name      string                 `json:"name"`
		Arguments map[string]interface{} `json:"arguments"`
	}{Name: p.Name, Arguments: p.Arguments})
}

// GetPromptResult represents the result of getting a prompt
type GetPromptResult struct {
	Description string                 `json:"description,omitempty"`
	Messages    []PromptMessage        `json:"messages"`
	Metadata    map[string]interface{} `json:"_meta,omitempty"`

	// ResultType is the result's `resultType` (TS ResultSchema).
	ResultType string `json:"resultType,omitempty"`
	// Extra holds keys the schema does not name (TS ResultSchema is a loose
	// object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

// PromptMessage represents a message in a prompt
type PromptMessage struct {
	Role    string        `json:"role"`
	Content PromptContent `json:"content"`

	// Extra holds keys the schema does not name (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`
}

type promptMessageAlias PromptMessage

// UnmarshalJSON keeps the keys PromptMessageSchema (a loose object) passes
// through.
func (m *PromptMessage) UnmarshalJSON(data []byte) error {
	var alias promptMessageAlias
	if err := jsonexact.UnmarshalPlain(data, &alias); err != nil {
		return err
	}
	*m = PromptMessage(alias)
	m.Extra = decodeLooseExtra(data, alias)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (m PromptMessage) MarshalJSON() ([]byte, error) {
	return marshalLoose(promptMessageAlias(m), m.Extra)
}

// PromptContent represents content in a prompt message
type PromptContent struct {
	Type        string           `json:"type"` // "text", "image", "resource", "resource_link"
	Text        string           `json:"text,omitempty"`
	Data        string           `json:"data,omitempty"` // base64 for image
	MimeType    string           `json:"mimeType,omitempty"`
	URI         string           `json:"uri,omitempty"` // for resource/resource_link
	Name        string           `json:"name,omitempty"`
	Title       string           `json:"title,omitempty"`
	Description string           `json:"description,omitempty"`
	Resource    *ResourceContent `json:"resource,omitempty"`

	// Extra holds keys the schema does not name, such as annotations and _meta
	// (TS looseObject passthrough).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

type promptContentAlias PromptContent

// UnmarshalJSON keeps the keys the content schemas (loose objects) pass
// through.
func (p *PromptContent) UnmarshalJSON(data []byte) error {
	var alias promptContentAlias
	moved, err := decodeTolerant(data, &alias)
	if err != nil {
		return err
	}
	*p = PromptContent(alias)
	p.Extra = mergeExtra(decodeLooseExtra(data, alias), moved)
	p.wirePresent = presentEmpty(data, alias)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (p PromptContent) MarshalJSON() ([]byte, error) {
	return marshalLooseKeep(promptContentAlias(p), p.Extra)
}

// McpProviderMetadata is attached to converted MCP tools and propagated through
// tool calls/results under the "mcp" provider metadata key.
type McpProviderMetadata struct {
	ClientName  string                 `json:"clientName,omitempty"`
	Title       string                 `json:"title,omitempty"`
	ToolName    string                 `json:"toolName,omitempty"`
	Annotations *McpToolAnnotations    `json:"annotations,omitempty"`
	App         map[string]interface{} `json:"app,omitempty"`
}

// McpToolAnnotations carries behavioral hints reported by an MCP server for a
// tool. These annotations are untrusted unless the server itself is trusted.
//
// See https://modelcontextprotocol.io/specification/2026-07-28/schema#toolannotations
type McpToolAnnotations struct {
	Title           *string `json:"title,omitempty"`
	ReadOnlyHint    *bool   `json:"readOnlyHint,omitempty"`
	DestructiveHint *bool   `json:"destructiveHint,omitempty"`
	IdempotentHint  *bool   `json:"idempotentHint,omitempty"`
	OpenWorldHint   *bool   `json:"openWorldHint,omitempty"`
}

// DiscoverResult is the result of the modern-era `server/discover` request,
// matching TS DiscoverResultSchema (types.ts, hash e6a9927). ServerInfo, when
// present, is extracted from Meta["io.modelcontextprotocol/serverInfo"].
type DiscoverResult struct {
	SupportedVersions []string               `json:"supportedVersions"`
	Capabilities      ServerCapabilities     `json:"capabilities"`
	Instructions      string                 `json:"instructions,omitempty"`
	TTLMs             *float64               `json:"ttlMs,omitempty"`
	CacheScope        string                 `json:"cacheScope,omitempty"`
	ResultType        string                 `json:"resultType,omitempty"`
	Meta              map[string]interface{} `json:"_meta,omitempty"`

	// Extra holds keys the schema does not name (TS DiscoverResultSchema is a
	// loose object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

type discoverResultAlias DiscoverResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra.
func (r *DiscoverResult) UnmarshalJSON(data []byte) error {
	var a discoverResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = DiscoverResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r DiscoverResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(discoverResultAlias(r), r.Extra)
}

// DiscoverResultServerInfo extracts the server's Implementation info from a
// DiscoverResult's `_meta["io.modelcontextprotocol/serverInfo"]`, matching TS
// applyDiscoverResult (mcp-client.ts).
func DiscoverResultServerInfo(result DiscoverResult) (ServerInfo, bool) {
	raw, ok := result.Meta["io.modelcontextprotocol/serverInfo"]
	if !ok {
		return ServerInfo{}, false
	}
	obj, ok := raw.(map[string]interface{})
	if !ok {
		return ServerInfo{}, false
	}
	name, nameOK := obj["name"].(string)
	version, versionOK := obj["version"].(string)
	if !nameOK || !versionOK {
		return ServerInfo{}, false
	}
	info := ServerInfo{Name: name, Version: version}
	// TS `serverInfo as Configuration` keeps the whole object: a title that
	// is not a string and every other key stay readable through Extra.
	extra := make(map[string]interface{}, len(obj))
	for k, v := range obj {
		switch k {
		case "name", "version":
		case "title":
			if title, ok := v.(string); ok {
				info.Title = title
				if title == "" {
					info.wirePresent = "title"
				}
				continue
			}
			extra[k] = v
		default:
			extra[k] = v
		}
	}
	if len(extra) > 0 {
		if encoded, err := marshalKeepingInfinity(extra); err == nil {
			info.extraJSON = string(encoded)
		}
	}
	return info, true
}

// PromptReference identifies a prompt argument being completed.
type PromptReference struct {
	Type string `json:"type"` // "ref/prompt"
	Name string `json:"name"`
}

// ResourceReference identifies a resource template argument being completed.
type ResourceReference struct {
	Type string `json:"type"` // "ref/resource"
	URI  string `json:"uri"`
}

// CompletionArgument is the argument being completed in a completion/complete
// request.
type CompletionArgument struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// CompletionContext carries previously-resolved argument values for a
// completion request.
type CompletionContext struct {
	Arguments map[string]string `json:"arguments"`
}

// CompleteRequestParams are the parameters of a completion/complete request.
// Exactly one of PromptRef/ResourceRef should be set.
type CompleteRequestParams struct {
	PromptRef   *PromptReference   `json:"-"`
	ResourceRef *ResourceReference `json:"-"`
	Argument    CompletionArgument `json:"argument"`
	Context     *CompletionContext `json:"context,omitempty"`
}

// MarshalJSON emits `ref` as whichever of PromptRef/ResourceRef is set.
func (p CompleteRequestParams) MarshalJSON() ([]byte, error) {
	var ref interface{}
	switch {
	case p.PromptRef != nil:
		ref = p.PromptRef
	case p.ResourceRef != nil:
		ref = p.ResourceRef
	}
	return jsonstr.Marshal(struct {
		Ref      interface{}        `json:"ref"`
		Argument CompletionArgument `json:"argument"`
		Context  *CompletionContext `json:"context,omitempty"`
	}{Ref: ref, Argument: p.Argument, Context: p.Context})
}

// CompleteResultCompletion is the completion payload of a CompleteResult.
type CompleteResultCompletion struct {
	Values  []string `json:"values"`
	Total   *int     `json:"total,omitempty"`
	HasMore bool     `json:"hasMore,omitempty"`

	// Extra holds keys the schema does not name (TS z.object().loose()).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

type completeResultCompletionAlias CompleteResultCompletion

// MarshalJSON writes the declared keys, then Extra's other keys.
func (c CompleteResultCompletion) MarshalJSON() ([]byte, error) {
	return marshalLoose(completeResultCompletionAlias(c), c.Extra)
}

// UnmarshalJSON decodes the payload. TS total is z.number().int(): JSON.parse
// reads 5.0 and 1e2 as the integers 5 and 100, which a plain decode into *int
// refuses.
func (c *CompleteResultCompletion) UnmarshalJSON(data []byte) error {
	var a struct {
		Values  []string        `json:"values"`
		Total   json.RawMessage `json:"total"`
		HasMore bool            `json:"hasMore"`
	}
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*c = CompleteResultCompletion{Values: a.Values, HasMore: a.HasMore, Extra: decodeLooseExtra(data, completeResultCompletionAlias{})}
	// z.optional(z.number().int()): null fails (ParseFloat rejects it), and
	// zod's int() is a safe integer (at most 2^53-1 in magnitude). Total is an
	// *int: a value beyond a 32-bit int fails there instead of wrapping.
	if t := bytes.TrimSpace(a.Total); len(t) > 0 {
		f, err := strconv.ParseFloat(string(t), 64)
		if err != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53-1 || float64(int(f)) != f {
			return fmt.Errorf("completion.total must be an integer")
		}
		n := int(f)
		c.Total = &n
	}
	c.wirePresent = presentEmpty(data, *c)
	return nil
}

// CompleteResult is the result of a completion/complete request.
type CompleteResult struct {
	Completion CompleteResultCompletion `json:"completion"`
	ResultType string                   `json:"resultType,omitempty"`
	// Meta is the result's `_meta` (TS ResultSchema).
	Meta map[string]interface{} `json:"_meta,omitempty"`
	// Extra holds keys the schema does not name (TS ResultSchema is a loose
	// object).
	Extra map[string]interface{} `json:"-"`

	// wirePresent records the members the wire object carried with a value
	// omitempty drops (see presentEmpty); json.Marshal writes them back.
	wirePresent string
}

type listToolsResultAlias ListToolsResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra (TS ResultSchema is a loose object).
func (r *ListToolsResult) UnmarshalJSON(data []byte) error {
	var a listToolsResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = ListToolsResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r ListToolsResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(listToolsResultAlias(r), r.Extra)
}

type listResourcesResultAlias ListResourcesResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra (TS ResultSchema is a loose object).
func (r *ListResourcesResult) UnmarshalJSON(data []byte) error {
	var a listResourcesResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = ListResourcesResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r ListResourcesResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(listResourcesResultAlias(r), r.Extra)
}

type readResourceResultAlias ReadResourceResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra (TS ResultSchema is a loose object).
func (r *ReadResourceResult) UnmarshalJSON(data []byte) error {
	var a readResourceResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = ReadResourceResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r ReadResourceResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(readResourceResultAlias(r), r.Extra)
}

type listResourceTemplatesResultAlias ListResourceTemplatesResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra (TS ResultSchema is a loose object).
func (r *ListResourceTemplatesResult) UnmarshalJSON(data []byte) error {
	var a listResourceTemplatesResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = ListResourceTemplatesResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r ListResourceTemplatesResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(listResourceTemplatesResultAlias(r), r.Extra)
}

type listPromptsResultAlias ListPromptsResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra (TS ResultSchema is a loose object).
func (r *ListPromptsResult) UnmarshalJSON(data []byte) error {
	var a listPromptsResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = ListPromptsResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r ListPromptsResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(listPromptsResultAlias(r), r.Extra)
}

type getPromptResultAlias GetPromptResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra (TS ResultSchema is a loose object).
func (r *GetPromptResult) UnmarshalJSON(data []byte) error {
	var a getPromptResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = GetPromptResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r GetPromptResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(getPromptResultAlias(r), r.Extra)
}

type completeResultAlias CompleteResult

// UnmarshalJSON decodes the result and keeps the keys it does not declare in
// Extra (TS ResultSchema is a loose object).
func (r *CompleteResult) UnmarshalJSON(data []byte) error {
	var a completeResultAlias
	if err := jsonexact.UnmarshalPlain(data, &a); err != nil {
		return err
	}
	*r = CompleteResult(a)
	r.Extra = decodeLooseExtra(data, a)
	r.wirePresent = presentEmpty(data, a)
	return nil
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r CompleteResult) MarshalJSON() ([]byte, error) {
	return marshalLoose(completeResultAlias(r), r.Extra)
}

// ElicitationRequest is the payload of a server-to-client `elicitation/create`
// request: an interactive request for additional user input, matching TS's
// ElicitationRequestSchema params shape (types.ts, hash 5d12eaa).
// RequestedSchema describes a JSON Schema the client should use to collect
// input; its shape is server-defined, so it is left as raw interface{}.
type ElicitationRequest struct {
	Message         string                 `json:"message"`
	RequestedSchema interface{}            `json:"requestedSchema"`
	Meta            map[string]interface{} `json:"_meta,omitempty"`
	// Extra holds the params keys the schema does not name, such as mode,
	// url or elicitationId (TS ElicitationRequestParamsSchema is a loose
	// object; tools-07).
	Extra map[string]interface{} `json:"-"`
}

// ElicitResult is the client's response to an ElicitationRequest, matching TS
// ElicitResultSchema (types.ts). Action must be "accept", "decline", or
// "cancel"; Content carries the collected input when Action is "accept".
type ElicitResult struct {
	Action  string                 `json:"action"`
	Content map[string]interface{} `json:"content,omitempty"`
	Meta    map[string]interface{} `json:"_meta,omitempty"`
	// Extra holds further result keys, sent as they are (TS ElicitResultSchema
	// is a loose object; tools-07). It cannot replace a declared key.
	Extra map[string]interface{} `json:"-"`
}

// MarshalJSON writes the declared keys, then Extra's other keys.
func (r ElicitResult) MarshalJSON() ([]byte, error) {
	// TS ElicitResultSchema.parse output: the declared keys in schema order
	// (_meta, resultType, action, content), then the other keys (sorted: a
	// Go map has no order).
	out := jsonorder.New()
	if r.Meta != nil {
		out.Set("_meta", r.Meta)
	}
	if v, ok := r.Extra["resultType"]; ok {
		out.Set("resultType", v)
	}
	out.Set("action", r.Action)
	if r.Content != nil {
		out.Set("content", r.Content)
	}
	rest := make([]string, 0, len(r.Extra))
	for k := range r.Extra {
		switch k {
		case "_meta", "resultType", "action", "content":
			continue
		}
		rest = append(rest, k)
	}
	sort.Strings(rest)
	for _, k := range rest {
		out.Set(k, r.Extra[k])
	}
	return out.MarshalJSON()
}

// LoggingLevel represents the level of logging
type LoggingLevel string

const (
	LoggingLevelDebug     LoggingLevel = "debug"
	LoggingLevelInfo      LoggingLevel = "info"
	LoggingLevelNotice    LoggingLevel = "notice"
	LoggingLevelWarning   LoggingLevel = "warning"
	LoggingLevelError     LoggingLevel = "error"
	LoggingLevelCritical  LoggingLevel = "critical"
	LoggingLevelAlert     LoggingLevel = "alert"
	LoggingLevelEmergency LoggingLevel = "emergency"
)

// SetLevelParams represents parameters for setting log level
type SetLevelParams struct {
	Level LoggingLevel `json:"level"`
}

// LoggingMessageNotification represents a logging message notification
type LoggingMessageNotification struct {
	Level  LoggingLevel `json:"level"`
	Logger string       `json:"logger,omitempty"`
	Data   interface{}  `json:"data"`
}

// validateCallToolResult applies the TS CallToolResultSchema union to a
// decoded result: it needs content (an array of valid blocks), structuredContent
// or a legacy toolResult, and the known content types (text, image, resource,
// resource_link) must match their schemas. Unknown block types pass.
func validateCallToolResult(r *CallToolResult) error {
	if !r.contentPresent && !r.structuredContentPresent && !r.toolResultPresent {
		return errors.New("tool result needs content, structuredContent or toolResult")
	}
	raw, ok := r.rawFields["content"]
	if !ok {
		return nil
	}
	var blocks []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &blocks); err != nil || blocks == nil {
		if r.toolResultPresent {
			// TS: the loose toolResult arm accepts any content.
			return nil
		}
		return errors.New("tool result content must be an array of objects")
	}
	for i, block := range blocks {
		if err := validateToolContentBlock(block); err != nil {
			if r.toolResultPresent {
				// TS falls through to the ResultSchema.extend({toolResult})
				// arm, a loose object that keeps content unvalidated.
				return nil
			}
			return fmt.Errorf("invalid content[%d]: %w", i, err)
		}
	}
	return nil
}

// optionalRawString reports whether key is absent or a JSON string
// (z.optional(z.string()) rejects null and other types).
func optionalRawString(block map[string]json.RawMessage, key string) bool {
	if _, present := block[key]; !present {
		return true
	}
	_, ok := rawString(block, key)
	return ok
}

func rawString(block map[string]json.RawMessage, key string) (string, bool) {
	raw, ok := block[key]
	// z.string() rejects null, which json.Unmarshal would decode as "".
	if !ok || !isJSONString(raw) {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// isBase64String mirrors zod's z.base64(): standard alphabet with padding.
// Go's decoder silently skips CR/LF, which zod rejects.
func isBase64String(s string) bool {
	if strings.ContainsAny(s, "\r\n") {
		return false
	}
	_, err := base64.StdEncoding.DecodeString(s)
	return err == nil
}

func validateToolContentBlock(block map[string]json.RawMessage) error {
	typ, ok := rawString(block, "type")
	if !ok {
		return errors.New("type must be a string")
	}
	switch typ {
	case "text":
		if _, ok := rawString(block, "text"); !ok {
			return errors.New("text content needs a text string")
		}
	case "image":
		if data, ok := rawString(block, "data"); !ok || !isBase64String(data) {
			return errors.New("image content needs base64 data")
		}
		if _, ok := rawString(block, "mimeType"); !ok {
			return errors.New("image content needs a mimeType string")
		}
	case "resource_link":
		if _, ok := rawString(block, "uri"); !ok {
			return errors.New("resource_link content needs a uri string")
		}
		if _, ok := rawString(block, "name"); !ok {
			return errors.New("resource_link content needs a name string")
		}
		if !optionalRawString(block, "description") || !optionalRawString(block, "mimeType") {
			return errors.New("resource_link description and mimeType must be strings")
		}
	case "resource":
		var resource map[string]json.RawMessage
		if err := json.Unmarshal(block["resource"], &resource); err != nil || resource == nil {
			return errors.New("resource content needs a resource object")
		}
		if _, ok := rawString(resource, "uri"); !ok {
			return errors.New("resource needs a uri string")
		}
		if !optionalRawString(resource, "name") || !optionalRawString(resource, "title") || !optionalRawString(resource, "mimeType") {
			return errors.New("resource name, title and mimeType must be strings")
		}
		_, hasText := rawString(resource, "text")
		blob, hasBlob := rawString(resource, "blob")
		if !hasText && (!hasBlob || !isBase64String(blob)) {
			return errors.New("resource needs text or base64 blob")
		}
	}
	return nil
}
