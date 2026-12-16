package responses

import (
	"encoding/json"

	"github.com/digitallysavvy/go-ai/pkg/internal/errwalk"
	"github.com/digitallysavvy/go-ai/pkg/internal/jsonexact"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
)

// ─────────────────────────────────────────────────────────────────────────────
// Responses API message item types
// ─────────────────────────────────────────────────────────────────────────────

// AssistantMessageItem represents an assistant message in the Responses API output.
// The Phase field indicates which phase of a multi-turn or agentic flow the message
// belongs to. It is present only when the model sets it.
type AssistantMessageItem struct {
	// Type is always "message".
	Type string `json:"type"`

	// Role is always "assistant".
	Role string `json:"role"`

	// ID is the unique identifier for this message item.
	ID string `json:"id,omitempty"`

	// Phase indicates the agentic flow phase, if set by the model.
	// Values: "commentary", "final_answer", or nil (not set).
	Phase *string `json:"phase,omitempty"`

	// Content holds the message text parts.
	Content []AssistantMessageContent `json:"content,omitempty"`
}

// AssistantMessageContent is a single content part in an assistant message.
type AssistantMessageContent struct {
	// Type is "output_text" or "refusal".
	Type string `json:"type"`

	// Text is the text content.
	Text string `json:"text"`

	// Refusal is the refusal text of a "refusal" part (TS 6b97088662).
	Refusal string `json:"refusal,omitempty"`

	// Annotations holds citations attached to this text part (url_citation,
	// file_citation, container_file_citation, file_path).
	Annotations []TextAnnotation `json:"annotations,omitempty"`

	// Logprobs is the raw per-token logprobs array, present when the request
	// asked for message.output_text.logprobs.
	Logprobs json.RawMessage `json:"logprobs,omitempty"`
}

// FunctionCallItem represents a function call output item.
type FunctionCallItem struct {
	// Type is "function_call".
	Type string `json:"type"`

	// ID is the unique identifier for this item.
	ID string `json:"id,omitempty"`

	// CallID links this call to its output.
	CallID string `json:"call_id"`

	// Status is set by providers whose input items carry one (xAI sends
	// "completed" on replayed function calls).
	Status string `json:"status,omitempty"`

	// Name is the function name.
	Name string `json:"name"`

	// Namespace identifies the deferred tool namespace when a function call
	// came from Responses API tool search.
	Namespace string `json:"namespace,omitempty"`

	// Async indicates the model continued generating without waiting for
	// this call's result (row 4a09793).
	Async *bool `json:"async,omitempty"`

	// Caller identifies whether this call was made directly by the model or
	// by generated code running inside a programmatic tool calling "program"
	// (row 1f6dd3a).
	Caller *ToolCaller `json:"caller,omitempty"`

	// Arguments is the JSON-encoded argument string.
	Arguments string `json:"arguments"`
}

// ToolCaller identifies who invoked a function/custom tool call: either the
// model directly ("direct"), or generated code running inside a hosted
// programmatic-tool-calling "program" ("program", carrying the generating
// program call's id). Mirrors TS OpenAIResponsesToolCaller (row 1f6dd3a).
type ToolCaller struct {
	// Type is "direct" or "program".
	Type string `json:"type"`

	// CallerID is the call_id of the generating "program" item. Only set
	// when Type is "program".
	CallerID string `json:"caller_id,omitempty"`
}

// ProgramItem represents a "program" output item: JavaScript code OpenAI's
// hosted programmatic tool calling generated and is executing, which may in
// turn invoke declared function tools with generated arguments (row
// 1f6dd3a).
type ProgramItem struct {
	// Type is always "program".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	// CallID links this program to its ProgramOutputItem.
	CallID string `json:"call_id"`

	// Code is the JavaScript source generated and executed by OpenAI.
	Code string `json:"code"`

	// Fingerprint is an opaque replay fingerprint that must be preserved
	// across requests.
	Fingerprint string `json:"fingerprint"`
}

// ProgramOutputItem represents the result of a ProgramItem's hosted
// execution (row 1f6dd3a).
type ProgramOutputItem struct {
	// Type is always "program_output".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	// CallID matches the originating ProgramItem.CallID.
	CallID string `json:"call_id"`

	// Result is the result emitted by the hosted JavaScript program.
	Result string `json:"result"`

	// Status is "completed" or "incomplete".
	Status string `json:"status"`
}

// CustomToolCallItem represents a custom tool call output item.
type CustomToolCallItem struct {
	// Type is "custom_tool_call".
	Type string `json:"type"`

	// ID is the unique identifier for this item.
	ID string `json:"id,omitempty"`

	// CallID links this call to its output.
	CallID string `json:"call_id"`

	// Name is the custom tool name.
	Name string `json:"name"`

	// Async indicates the model continued generating without waiting for
	// this call's result (row 4a09793).
	Async *bool `json:"async,omitempty"`

	// Caller identifies whether this call was made directly by the model or
	// by generated code running inside a programmatic tool calling "program"
	// (row 1f6dd3a).
	Caller *ToolCaller `json:"caller,omitempty"`

	// Input is the raw input string for the custom tool.
	Input string `json:"input"`
}

// CustomToolCallOutput is the response sent back to the API after handling a
// CustomToolCallItem. Set Output to a plain string for simple results, or to a
// []CustomToolCallOutputPart for rich multi-content responses.
type CustomToolCallOutput struct {
	// Type is always "custom_tool_call_output".
	Type string `json:"type"`

	// CallID matches the CustomToolCallItem.CallID this output is for.
	CallID string `json:"call_id"`

	// Output is the tool result: either a plain string or a slice of
	// CustomToolCallOutputPart for multi-part content (text, image, file).
	Output interface{} `json:"output"`
}

// CustomToolCallOutputPart is a single content item in a multi-part custom
// tool output. Set Type to "input_text", "input_image", or "input_file" and
// populate the corresponding fields.
type CustomToolCallOutputPart struct {
	// Type is "input_text", "input_image", or "input_file".
	Type string `json:"type"`

	// Text is the text content (input_text only).
	Text string `json:"text,omitempty"`

	// ImageURL is the image URL (input_image only).
	ImageURL string `json:"image_url,omitempty"`

	// Detail controls OpenAI image processing detail (input_image only). TS
	// forwards providerOptions.openai.imageDetail of any type, so the value is
	// not narrowed to a string.
	Detail interface{} `json:"detail,omitempty"`

	// Filename is the file name (input_file with inline data only).
	Filename string `json:"filename,omitempty"`

	// FileData is the base64-encoded file content (input_file with inline data only).
	FileData string `json:"file_data,omitempty"`

	// FileURL is a remote URL reference to a file (input_file with URL only).
	FileURL string `json:"file_url,omitempty"`

	// FileID is a provider file reference (input_file with uploaded file id).
	FileID string `json:"file_id,omitempty"`

	// PromptCacheBreakpoint is the per-part prompt cache breakpoint.
	PromptCacheBreakpoint interface{} `json:"prompt_cache_breakpoint,omitempty"`
}

// CompactionEvent is received in the Responses API SSE stream when the server
// has compacted the conversation context. Callers should forward the
// EncryptedContent in subsequent requests to maintain conversation continuity.
// Surface this to consumers as a CustomContent{Kind: "openai.compaction"} chunk.
type CompactionEvent struct {
	// Type is always "compaction".
	Type string `json:"type"`

	// ID is the item id as the API sends it on the wire ("id").
	ID string `json:"id,omitempty"`

	// ItemID is the unique identifier of the compacted item. Older callers
	// populate it directly; ID (the wire field) is used when it is empty.
	ItemID string `json:"item_id,omitempty"`

	// EncryptedContent is the opaque encrypted context blob.
	// Must be forwarded verbatim in subsequent Responses API requests.
	EncryptedContent string `json:"encrypted_content,omitempty"`
}

// ToolSearchCallItem is emitted by the Responses API when the model invokes a
// tool search. For client-executed mode, route it to the user's Execute function.
// For server-executed mode, it is informational (OpenAI resolved the search).
//
// Wire format matches the Responses API tool_search_call output item.
type ToolSearchCallItem struct {
	// Type is always "tool_search_call".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	// Status is "in_progress", "completed", or "incomplete".
	Status string `json:"status,omitempty"`

	// Execution is "server" or "client".
	Execution string `json:"execution,omitempty"`

	// CallID links this call to its output. Null for server-executed searches.
	CallID *string `json:"call_id"`

	// Arguments holds the search arguments as an arbitrary JSON value.
	// For server mode, often an object like {"paths": ["tool_name"]}.
	// For client mode, the object matches the Parameters schema you provided.
	Arguments json.RawMessage `json:"arguments,omitempty"`
}

// ToolSearchOutputItem is emitted by the Responses API after the server has
// resolved a tool_search_call. It pairs with ToolSearchCallItem via CallID.
// For server-executed searches, CallID is null and Tools contains the matched
// tool definitions. For client-executed searches, CallID links back to the
// original ToolSearchCallItem.
type ToolSearchOutputItem struct {
	// Type is always "tool_search_output".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	// Status is "in_progress", "completed", or "incomplete".
	Status string `json:"status,omitempty"`

	// Execution is "server" or "client".
	Execution string `json:"execution,omitempty"`

	// CallID links this output to its ToolSearchCallItem. Null for server-executed searches.
	CallID *string `json:"call_id"`

	// Tools is the list of matched tool definitions returned by the search.
	Tools []json.RawMessage `json:"tools"`
}

// ─────────────────────────────────────────────────────────────────────────────
// Responses API tool definition types (sent in requests)
// ─────────────────────────────────────────────────────────────────────────────

// FunctionToolDef represents a standard function tool in an API request.
type FunctionToolDef struct {
	// Type is always "function".
	Type string `json:"type"`

	// Name is the function name.
	Name string `json:"name"`

	// Description is an optional description.
	Description string `json:"description,omitempty"`

	// Parameters is the JSON Schema for the function parameters.
	Parameters interface{} `json:"parameters,omitempty"`

	// Strict enables strict schema validation.
	Strict *bool `json:"strict,omitempty"`

	// DeferLoading marks the function as deferred for OpenAI tool_search.
	DeferLoading *bool `json:"defer_loading,omitempty"`

	// Async, when true, lets the model continue generating after calling
	// this tool without waiting for its result (row 4a09793). Only
	// supported by GPT-6 and later models.
	Async *bool `json:"async,omitempty"`

	// AllowedCallers restricts which callers ("direct"/"programmatic") may
	// invoke this tool (programmatic tool calling).
	AllowedCallers []string `json:"allowed_callers,omitempty"`

	// OutputSchema, when set, tells OpenAI to parse the function's
	// function_call_output.output as JSON against this schema.
	OutputSchema interface{} `json:"output_schema,omitempty"`
}

// MarshalJSON sends an empty, non-nil AllowedCallers as "allowed_callers":
// [] (TS forwards `options.allowedCallers` whenever it is not null); nil is
// omitted.
func (d FunctionToolDef) MarshalJSON() ([]byte, error) {
	type plain FunctionToolDef
	if d.AllowedCallers == nil || len(d.AllowedCallers) > 0 {
		return jsonstr.Marshal(plain(d))
	}
	return jsonstr.Marshal(struct {
		plain
		AllowedCallers []string `json:"allowed_callers"`
	}{plain(d), d.AllowedCallers})
}

// NamespaceToolDef groups function tools under an OpenAI Responses namespace.
type NamespaceToolDef struct {
	Type        string            `json:"type"`
	Name        string            `json:"name"`
	Description string            `json:"description"`
	Tools       []FunctionToolDef `json:"tools"`
}

// LocalShellToolDef represents the local_shell tool in an API request.
// No additional fields are needed; its presence enables the tool.
type LocalShellToolDef struct {
	// Type is always "local_shell".
	Type string `json:"type"`
}

// ApplyPatchToolDef represents the apply_patch tool in an API request.
type ApplyPatchToolDef struct {
	// Type is always "apply_patch".
	Type string `json:"type"`
}

// WebSearchToolDef represents the stable web_search tool in a Responses request.
type WebSearchToolDef struct {
	Type              string                 `json:"type"`
	Filters           map[string]interface{} `json:"filters,omitempty"`
	ExternalWebAccess *bool                  `json:"external_web_access,omitempty"`
	SearchContextSize string                 `json:"search_context_size,omitempty"`
	UserLocation      interface{}            `json:"user_location,omitempty"`
}

// WebSearchPreviewToolDef represents the web_search_preview tool in a Responses request.
type WebSearchPreviewToolDef struct {
	Type              string      `json:"type"`
	SearchContextSize string      `json:"search_context_size,omitempty"`
	UserLocation      interface{} `json:"user_location,omitempty"`
}

// ShellToolDef represents the shell container tool in an API request.
type ShellToolDef struct {
	// Type is always "shell".
	Type string `json:"type"`

	// Environment specifies the container environment (optional).
	Environment *ShellToolDefEnvironment `json:"environment,omitempty"`
}

// ShellToolDefEnvironment is the environment field in a ShellToolDef request.
type ShellToolDefEnvironment struct {
	// Type is "container_auto", "container_reference", or "local".
	Type string `json:"type"`

	// FileIDs are files to mount (container_auto only).
	FileIDs []string `json:"file_ids,omitempty"`

	// MemoryLimit sets the memory limit (container_auto only).
	MemoryLimit *string `json:"memory_limit,omitempty"`

	// NetworkPolicy controls network access (container_auto only).
	NetworkPolicy *ShellNetworkPolicy `json:"network_policy,omitempty"`

	// Skills are executable skills in the container.
	Skills []ShellSkill `json:"skills,omitempty"`

	// ContainerID is an existing container reference (container_reference only).
	ContainerID *string `json:"container_id,omitempty"`
}

// MarshalJSON keeps an empty, non-nil FileIDs or Skills list as [] (TS
// mapShellEnvironment forwards file_ids and skills as given); nil is
// omitted.
func (e ShellToolDefEnvironment) MarshalJSON() ([]byte, error) {
	type plain ShellToolDefEnvironment
	return marshalKeepingEmpty(plain(e), map[string]bool{
		"file_ids": e.FileIDs != nil && len(e.FileIDs) == 0,
		"skills":   e.Skills != nil && len(e.Skills) == 0,
	})
}

// MarshalJSON keeps an empty, non-nil AllowedDomains or DomainSecrets list
// as [] (TS sends allowed_domains and domain_secrets as given); nil is
// omitted.
func (p ShellNetworkPolicy) MarshalJSON() ([]byte, error) {
	type plain ShellNetworkPolicy
	return marshalKeepingEmpty(plain(p), map[string]bool{
		"allowed_domains": p.AllowedDomains != nil && len(p.AllowedDomains) == 0,
		"domain_secrets":  p.DomainSecrets != nil && len(p.DomainSecrets) == 0,
	})
}

// marshalKeepingEmpty marshals v and, for each key marked true in keep,
// adds the empty list omitempty dropped (appended after v's own keys).
func marshalKeepingEmpty(v interface{}, keep map[string]bool) ([]byte, error) {
	b, err := jsonstr.Marshal(v)
	if err != nil {
		return nil, err
	}
	for _, k := range []string{"file_ids", "skills", "allowed_domains", "domain_secrets"} {
		if keep[k] && len(b) >= 2 && b[len(b)-1] == '}' {
			sep := ","
			if len(b) == 2 {
				sep = ""
			}
			b = append(b[:len(b)-1], []byte(sep+`"`+k+`":[]}`)...)
		}
	}
	return b, nil
}

// CustomToolDef represents a custom tool in an API request.
type CustomToolDef struct {
	// Type is always "custom".
	Type string `json:"type"`

	// Name is the custom tool name.
	Name string `json:"name"`

	// Description is an optional description.
	Description *string `json:"description,omitempty"`

	// Format specifies output format constraints.
	Format *CustomToolDefFormat `json:"format,omitempty"`

	// Async, when true, lets the model continue generating after calling
	// this tool without waiting for its result (row 4a09793). Only
	// supported by GPT-6 and later models.
	Async *bool `json:"async,omitempty"`
}

// CustomToolDefFormat specifies the output format constraints for a custom tool.
type CustomToolDefFormat struct {
	// Type is "grammar" or "text".
	Type string `json:"type"`

	// Syntax is "regex" or "lark" (grammar only).
	Syntax *string `json:"syntax,omitempty"`

	// Definition is the grammar or regex string (grammar only).
	Definition *string `json:"definition,omitempty"`
}

// ToolSearchToolDef represents a tool_search tool in an API request.
// Server mode (default): OpenAI resolves tool matches internally.
// Client mode: the model emits tool_search_call events for the client to handle.
type ToolSearchToolDef struct {
	// Type is always "tool_search".
	Type string `json:"type"`

	// Execution is "server" (default) or "client".
	// Omit to use the default server-side execution.
	Execution string `json:"execution,omitempty"`

	// Description describes the search behavior. Only used for client execution.
	Description string `json:"description,omitempty"`

	// Parameters is the JSON schema for client search arguments.
	// Only relevant for client execution mode.
	Parameters map[string]interface{} `json:"parameters,omitempty"`
}

// AllowedToolsToolChoice restricts callable tools while preserving the full
// tools list in the request for prompt caching parity with the TS SDK.
type AllowedToolsToolChoice struct {
	Type  string                  `json:"type"`
	Mode  string                  `json:"mode"`
	Tools []AllowedToolsToolEntry `json:"tools"`
}

type AllowedToolsToolEntry struct {
	Type string `json:"type"`
	Name string `json:"name,omitempty"`
	// ServerLabel identifies an "mcp" entry (mutually exclusive with Name).
	ServerLabel string `json:"server_label,omitempty"`
}

// ─────────────────────────────────────────────────────────────────────────────
// Responses API input types (sent in requests to /v1/responses)
// ─────────────────────────────────────────────────────────────────────────────

// SystemMessage is sent as the first input item for system/developer prompts.
type SystemMessage struct {
	// Type is set to "message" only for Azure AI Foundry projects
	// (ExplicitMessageItemType); otherwise omitted.
	Type    string `json:"type,omitempty"`
	Role    string `json:"role"` // "system" or "developer"
	Content string `json:"content"`
}

// UserMessage represents a user turn in the Responses API input.
// Content is either a plain string (for text-only messages) or a slice of
// UserTextPart / UserImageURLPart / UserFilePart for multi-modal input.
type UserMessage struct {
	// Type is set to "message" only for Azure AI Foundry projects
	// (ExplicitMessageItemType); otherwise omitted.
	Type    string      `json:"type,omitempty"`
	Role    string      `json:"role"` // "user"
	Content interface{} `json:"content"`
}

// UserTextPart is a plain-text content part in a user message.
type UserTextPart struct {
	Type string `json:"type"` // "input_text"
	Text string `json:"text"`

	// PromptCacheBreakpoint is the per-part providerOptions.<name>.
	// promptCacheBreakpoint value ({mode: "explicit"}), forwarded verbatim.
	PromptCacheBreakpoint interface{} `json:"prompt_cache_breakpoint,omitempty"`
}

// UserImageURLPart is an image content part in a user message.
type UserImageURLPart struct {
	Type     string      `json:"type"` // "input_image"
	ImageURL string      `json:"image_url"`
	Detail   interface{} `json:"detail,omitempty"`

	// PromptCacheBreakpoint is the per-part prompt cache breakpoint.
	PromptCacheBreakpoint interface{} `json:"prompt_cache_breakpoint,omitempty"`
}

// UserFilePart references a file by URL in a user message.
type UserFilePart struct {
	Type    string `json:"type"` // "input_file"
	FileURL string `json:"file_url"`

	// PromptCacheBreakpoint is the per-part prompt cache breakpoint.
	PromptCacheBreakpoint interface{} `json:"prompt_cache_breakpoint,omitempty"`
}

// FunctionCallOutputItem sends a function tool result back to the Responses API.
// It pairs with a FunctionCallItem via CallID.
type FunctionCallOutputItem struct {
	Type   string      `json:"type"` // "function_call_output"
	CallID string      `json:"call_id"`
	Output interface{} `json:"output"` // string or []CustomToolCallOutputPart
	// Caller echoes the result's caller (providerOptions.<name>.caller) so a
	// programmatic-tool-calling result stays attributed to its program.
	Caller *ToolCaller `json:"caller,omitempty"`
}

// AdditionalToolsItem loads tool definitions at a position in the history
// (TS `additional_tools` input item): right after an ordinary function tool
// result, or at an empty system message. Tools holds AdditionalToolDef,
// AdditionalCustomToolDef and AdditionalNamespaceToolDef values derived from
// the tools registered for the request, never from the replayed history.
type AdditionalToolsItem struct {
	Type  string        `json:"type"` // "additional_tools"
	Role  string        `json:"role"` // "developer"
	Tools []interface{} `json:"tools"`
}

// AdditionalToolDef is one function definition inside an AdditionalToolsItem.
type AdditionalToolDef struct {
	Type         string      `json:"type"` // "function"
	Name         string      `json:"name"`
	Description  *string     `json:"description,omitempty"`
	Parameters   interface{} `json:"parameters"`
	Strict       *bool       `json:"strict,omitempty"`
	DeferLoading *bool       `json:"defer_loading,omitempty"`
}

// AdditionalCustomToolDef is one custom tool definition inside an
// AdditionalToolsItem.
type AdditionalCustomToolDef struct {
	Type        string               `json:"type"` // "custom"
	Name        string               `json:"name"`
	Description *string              `json:"description,omitempty"`
	Format      *CustomToolDefFormat `json:"format,omitempty"`
}

// AdditionalNamespaceToolDef is one namespace definition inside an
// AdditionalToolsItem.
type AdditionalNamespaceToolDef struct {
	Type        string              `json:"type"` // "namespace"
	Name        string              `json:"name"`
	Description string              `json:"description"`
	Tools       []AdditionalToolDef `json:"tools"`
}

// ImageGenerationCallItem represents a hosted image_generation tool call
// output item. Result (the base64-encoded generated image) is only present
// on the output_item.done / non-streaming shape.
type ImageGenerationCallItem struct {
	// Type is always "image_generation_call".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	// Result is the base64-encoded generated image. Absent at
	// output_item.added time.
	Result string `json:"result,omitempty"`
}

// FileSearchResult is a single matched document from a file_search_call.
type FileSearchResult struct {
	Attributes map[string]interface{} `json:"attributes,omitempty"`
	FileID     string                 `json:"file_id"`
	Filename   string                 `json:"filename"`
	Score      float64                `json:"score"`
	Text       string                 `json:"text"`
}

// FileSearchCallItem represents a hosted file_search tool call output item.
// Queries/Results are only present on the output_item.done / non-streaming
// shape.
type FileSearchCallItem struct {
	// Type is always "file_search_call".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	Queries []string           `json:"queries,omitempty"`
	Results []FileSearchResult `json:"results,omitempty"`
}

// CodeInterpreterOutput is a single output artifact from a code_interpreter
// tool call: either a text log or a generated image URL.
type CodeInterpreterOutput struct {
	// Type is "logs" or "image".
	Type string `json:"type"`
	Logs string `json:"logs,omitempty"`
	URL  string `json:"url,omitempty"`
}

// CodeInterpreterCallItem represents a hosted code_interpreter tool call
// output item.
type CodeInterpreterCallItem struct {
	// Type is always "code_interpreter_call".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	// ContainerID identifies the sandbox container running the code.
	ContainerID string `json:"container_id,omitempty"`

	// Code is the code executed, or nil if not yet available.
	Code *string `json:"code,omitempty"`

	// Outputs holds the logs/images produced by execution. Only present at
	// output_item.done / non-streaming time.
	Outputs []CodeInterpreterOutput `json:"outputs,omitempty"`

	// Status is "in_progress", "completed", or "incomplete".
	Status string `json:"status,omitempty"`
}

// McpErrorValue is either a plain string or a structured error object,
// mirroring the Responses API's loose mcp_call/mcp_list_tools error shape.
type McpErrorValue struct {
	// Message holds the error when it was a plain string.
	Message string
	// Raw holds the full structured error object when the API returned one.
	Raw json.RawMessage
}

// UnmarshalJSON accepts either a JSON string or an arbitrary JSON object for
// the mcp error field.
func (e *McpErrorValue) UnmarshalJSON(data []byte) error {
	var s string
	if err := json.Unmarshal(data, &s); err == nil {
		e.Message = s
		e.Raw = nil
		return nil
	}
	e.Raw = append(json.RawMessage(nil), data...)
	return nil
}

// MarshalJSON re-emits the original string or object form.
func (e McpErrorValue) MarshalJSON() ([]byte, error) {
	if e.Raw != nil {
		return e.Raw, nil
	}
	return jsonstr.Marshal(e.Message)
}

// AsJSONValue returns the error as a value suitable for a tool-result JSON
// payload: the raw structured object when present, otherwise the string.
func (e McpErrorValue) AsJSONValue() interface{} {
	if e.Raw != nil {
		var v interface{}
		if err := jsonexact.Unmarshal(e.Raw, &v); err == nil {
			return v
		}
		return string(e.Raw)
	}
	return e.Message
}

// McpCallItem represents an MCP tool invocation resolved by the Responses
// API's hosted MCP integration.
type McpCallItem struct {
	// Type is always "mcp_call".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	Status            string         `json:"status,omitempty"`
	Arguments         string         `json:"arguments,omitempty"`
	Name              string         `json:"name,omitempty"`
	ServerLabel       string         `json:"server_label,omitempty"`
	Output            *string        `json:"output,omitempty"`
	Error             *McpErrorValue `json:"error,omitempty"`
	ApprovalRequestID *string        `json:"approval_request_id,omitempty"`
}

// McpApprovalRequestItem is emitted when a hosted MCP tool call requires
// user approval before execution.
type McpApprovalRequestItem struct {
	// Type is always "mcp_approval_request".
	Type string `json:"type"`

	// ID is the unique identifier for this output item.
	ID string `json:"id,omitempty"`

	ServerLabel       string  `json:"server_label,omitempty"`
	Name              string  `json:"name,omitempty"`
	Arguments         string  `json:"arguments,omitempty"`
	ApprovalRequestID *string `json:"approval_request_id,omitempty"`
}

// ─────────────────────────────────────────────────────────────────────────────
// Responses API response types (non-streaming POST /responses body)
// ─────────────────────────────────────────────────────────────────────────────

// ResponsesAPIResponse is the body returned by a non-streaming POST /responses.
type ResponsesAPIResponse struct {
	ID                     string          `json:"id"`
	CreatedAt              int64           `json:"created_at"`
	Model                  string          `json:"model"`
	ServiceTier            string          `json:"service_tier,omitempty"`
	PromptCacheDiagnostics json.RawMessage `json:"prompt_cache_diagnostics,omitempty"` // TS 5a645e92d2
	// InputTransformations lists the input items the API changed before
	// running the request (TS 1a7440bcde): [{id?, type, action, reason}].
	InputTransformations json.RawMessage `json:"input_transformations,omitempty"`

	// PromptCacheKey and SafetyIdentifier are echoed back verbatim when the
	// request set them (xAI Responses API; row 0a5dd0f9c3).
	PromptCacheKey   string `json:"prompt_cache_key,omitempty"`
	SafetyIdentifier string `json:"safety_identifier,omitempty"`
	// Status is the terminal state: "completed", "incomplete", "failed".
	// Primary signal for finish reason; use IncompleteDetails for truncation details.
	Status string            `json:"status,omitempty"`
	Output []json.RawMessage `json:"output"`
	// Usage is a pointer so a JSON `null`/absent usage field can be
	// distinguished from an explicit all-zero usage object (row f6fac50).
	Usage             *ResponsesAPIUsage `json:"usage,omitempty"`
	IncompleteDetails *IncompleteDetails `json:"incomplete_details,omitempty"`

	// Reasoning carries the effective reasoning configuration echoed back by
	// the API (row b2b1bb9, Responses half: GPT-5.6 reasoningContext).
	Reasoning *ResponsesReasoningInfo `json:"reasoning,omitempty"`

	// Error is populated for a 200 response that failed at the API level
	// (row 75f86f4): non-nil means the request must fail with the embedded
	// message, mapped to HTTP status 400.
	Error *ResponsesAPIError `json:"error,omitempty"`
}

// ResponsesReasoningInfo is the `reasoning` object echoed back on a
// Responses API response, carrying the effective reasoning context
// (row b2b1bb9: GPT-5.6 `reasoningContext`).
type ResponsesReasoningInfo struct {
	Context string `json:"context,omitempty"`
}

// ResponsesAPIError is the `error` object embedded in an otherwise-200
// Responses API response body.
type ResponsesAPIError struct {
	Message string `json:"message"`
	Type    string `json:"type,omitempty"`
	Param   string `json:"param,omitempty"`
	Code    string `json:"code,omitempty"`
}

// ResponsesAPIUsage holds token counts from a Responses API response.
type ResponsesAPIUsage struct {
	InputTokens        int      `json:"input_tokens"`
	OutputTokens       int      `json:"output_tokens"`
	CostInUsdTicks     *int64   `json:"cost_in_usd_ticks,omitempty"`
	InputTokensCost    *float64 `json:"input_tokens_cost,omitempty"`
	OutputTokensCost   *float64 `json:"output_tokens_cost,omitempty"`
	InputTokensDetails *struct {
		CachedTokens     int  `json:"cached_tokens,omitempty"`
		CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
	} `json:"input_tokens_details,omitempty"`
	OutputTokensDetails *struct {
		ReasoningTokens int `json:"reasoning_tokens,omitempty"`
	} `json:"output_tokens_details,omitempty"`

	// Raw holds the complete usage JSON object as a generic map, capturing
	// any provider-specific fields not modeled by the typed fields above
	// (e.g. xAI's total_tokens/num_sources_used/num_server_side_tools_used,
	// OpenAI's orchestration_* fields). Populated by UnmarshalJSON below.
	// Row 41e7760 (xAI) / 7243530 (OpenAI): consumers should assign this to
	// types.Usage.Raw instead of hand-picking individual fields.
	Raw map[string]interface{} `json:"-"`
}

// UnmarshalJSON decodes the typed fields as usual, then separately decodes
// the same bytes into Raw so no field present in the response is lost, even
// ones not modeled above.
func (u *ResponsesAPIUsage) UnmarshalJSON(data []byte) error {
	type responsesAPIUsageAlias ResponsesAPIUsage
	var alias responsesAPIUsageAlias
	if err := jsonexact.Unmarshal(data, &alias); err != nil {
		var typeErr *json.UnmarshalTypeError
		if !errwalk.AsTarget(err, &typeErr) {
			return err
		}
		// TS z.number() accepts a fractional count; read it truncated (as
		// the DoJSON decoder does for non-streaming bodies).
		fractional, ferr := decodeFractionalUsage(data)
		if ferr != nil {
			return err
		}
		alias = responsesAPIUsageAlias(fractional)
	}
	*u = ResponsesAPIUsage(alias)
	var raw map[string]interface{}
	if err := jsonexact.Unmarshal(data, &raw); err == nil {
		u.Raw = raw
	}
	return nil
}

// IncompleteDetails explains why a Responses API response was cut short.
type IncompleteDetails struct {
	Reason string `json:"reason,omitempty"`
}

// ─────────────────────────────────────────────────────────────────────────────
// Responses API streaming event types (SSE from POST /responses with stream=true)
// ─────────────────────────────────────────────────────────────────────────────

// ResponsesStreamEvent is used to peek at the "type" field of an SSE data payload
// before full parsing.
type ResponsesStreamEvent struct {
	Type string `json:"type"`

	// Choices is only ever populated for a Chat Completions-shaped chunk
	// (row 1ead90c): a Responses API event always has a "type" discriminator
	// and never a top-level "choices" array. Used to detect a caller
	// pointing this model at a Chat Completions-compatible endpoint.
	Choices json.RawMessage `json:"choices,omitempty"`
}

// ResponseCreatedEvent is emitted at the start of a streaming response.
type ResponseCreatedEvent struct {
	Type     string `json:"type"` // "response.created"
	Response struct {
		ID        string `json:"id"`
		CreatedAt int64  `json:"created_at"`
		Model     string `json:"model"`
	} `json:"response"`
}

// OutputItemAddedEvent is emitted when the model begins a new output item.
type OutputItemAddedEvent struct {
	Type        string `json:"type"` // "response.output_item.added"
	OutputIndex int    `json:"output_index"`
	Item        struct {
		Type   string `json:"type"`
		ID     string `json:"id,omitempty"`
		CallID string `json:"call_id,omitempty"` // function_call
		Name   string `json:"name,omitempty"`    // function_call
		// Namespace is present for function_call items produced by tool search.
		Namespace string `json:"namespace,omitempty"`
		// EncryptedContent is present on "reasoning" items.
		EncryptedContent string `json:"encrypted_content,omitempty"`
		// Phase is present on "message" items.
		Phase *string `json:"phase,omitempty"`
		// Execution is present on "tool_search_call" items ("server"/"client").
		Execution string `json:"execution,omitempty"`
		// ContainerID is present on "code_interpreter_call" items.
		ContainerID string `json:"container_id,omitempty"`
		// Async is present on "function_call" and "custom_tool_call" items.
		Async *bool `json:"async,omitempty"`
		// Operation is present on "apply_patch_call" items. Diff is omitted
		// here: at output_item.added it may be empty/partial and the
		// operation type/path are all that's needed to build the opening
		// JSON prefix for progressive tool-input-delta streaming.
		Operation *struct {
			Type string `json:"type"`
			Path string `json:"path,omitempty"`
		} `json:"operation,omitempty"`
	} `json:"item"`
}

// OutputTextDeltaEvent carries an incremental text chunk.
type OutputTextDeltaEvent struct {
	Type        string `json:"type"` // "response.output_text.delta"
	ItemID      string `json:"item_id,omitempty"`
	OutputIndex int    `json:"output_index"`
	Delta       string `json:"delta"`

	// Logprobs is the raw per-token logprobs array for this delta.
	Logprobs json.RawMessage `json:"logprobs,omitempty"`
}

// FunctionCallArgumentsDeltaEvent carries an incremental tool input chunk.
type FunctionCallArgumentsDeltaEvent struct {
	Type        string `json:"type"` // "response.function_call_arguments.delta"
	OutputIndex int    `json:"output_index"`
	Delta       string `json:"delta"`
}

// ReasoningSummaryPartAddedEvent is emitted when a new reasoning summary part begins.
// Signals that a reasoning block has started for the given item.
type ReasoningSummaryPartAddedEvent struct {
	Type         string `json:"type"` // "response.reasoning_summary_part.added"
	ItemID       string `json:"item_id"`
	OutputIndex  int    `json:"output_index"`
	SummaryIndex int    `json:"summary_index"`
}

// ReasoningSummaryTextDeltaEvent carries an incremental reasoning text chunk.
type ReasoningSummaryTextDeltaEvent struct {
	Type         string `json:"type"` // "response.reasoning_summary_text.delta"
	ItemID       string `json:"item_id"`
	OutputIndex  int    `json:"output_index"`
	SummaryIndex int    `json:"summary_index"`
	Delta        string `json:"delta"`
}

// ReasoningSummaryPartDoneEvent is emitted when a reasoning summary part
// finishes. Whether it immediately closes the reasoning block or waits for
// output_item.done depends on whether the request used store=false (so the
// encrypted_content on the final item can still be attached).
type ReasoningSummaryPartDoneEvent struct {
	Type         string `json:"type"` // "response.reasoning_summary_part.done"
	ItemID       string `json:"item_id"`
	OutputIndex  int    `json:"output_index"`
	SummaryIndex int    `json:"summary_index"`
}

// ImageGenerationPartialImageEvent carries a partial (in-progress) base64
// image while a hosted image_generation tool call streams progressive
// previews.
type ImageGenerationPartialImageEvent struct {
	Type            string `json:"type"` // "response.image_generation_call.partial_image"
	ItemID          string `json:"item_id"`
	OutputIndex     int    `json:"output_index"`
	PartialImageB64 string `json:"partial_image_b64"`
}

// CodeInterpreterCallCodeDeltaEvent carries an incremental chunk of code
// being written by a hosted code_interpreter tool call.
type CodeInterpreterCallCodeDeltaEvent struct {
	Type        string `json:"type"` // "response.code_interpreter_call_code.delta"
	ItemID      string `json:"item_id"`
	OutputIndex int    `json:"output_index"`
	Delta       string `json:"delta"`
}

// CodeInterpreterCallCodeDoneEvent carries the fully assembled code for a
// hosted code_interpreter tool call.
type CodeInterpreterCallCodeDoneEvent struct {
	Type        string `json:"type"` // "response.code_interpreter_call_code.done"
	ItemID      string `json:"item_id"`
	OutputIndex int    `json:"output_index"`
	Code        string `json:"code"`
}

// CustomToolCallInputDeltaEvent carries an incremental chunk of a custom
// tool call's raw input string.
type CustomToolCallInputDeltaEvent struct {
	Type        string `json:"type"` // "response.custom_tool_call_input.delta"
	ItemID      string `json:"item_id"`
	OutputIndex int    `json:"output_index"`
	Delta       string `json:"delta"`
}

// ApplyPatchCallOperationDiffDeltaEvent carries an incremental chunk of an
// apply_patch call's diff text.
type ApplyPatchCallOperationDiffDeltaEvent struct {
	Type        string `json:"type"` // "response.apply_patch_call_operation_diff.delta"
	ItemID      string `json:"item_id"`
	OutputIndex int    `json:"output_index"`
	Delta       string `json:"delta"`
}

// ApplyPatchCallOperationDiffDoneEvent carries the fully assembled diff for
// an apply_patch call.
type ApplyPatchCallOperationDiffDoneEvent struct {
	Type        string `json:"type"` // "response.apply_patch_call_operation_diff.done"
	ItemID      string `json:"item_id"`
	OutputIndex int    `json:"output_index"`
	Diff        string `json:"diff"`
}

// OutputTextAnnotationAddedEvent carries one citation/annotation as it is
// attached to the currently streaming text part.
type OutputTextAnnotationAddedEvent struct {
	Type       string         `json:"type"` // "response.output_text.annotation.added"
	Annotation TextAnnotation `json:"annotation"`
}

// TextAnnotation is a single citation attached to assistant message text:
// url_citation, file_citation, container_file_citation, or file_path.
type TextAnnotation struct {
	Type string `json:"type"`

	// url_citation
	StartIndex int    `json:"start_index,omitempty"`
	EndIndex   int    `json:"end_index,omitempty"`
	URL        string `json:"url,omitempty"`
	Title      string `json:"title,omitempty"`

	// file_citation / container_file_citation / file_path
	FileID      string `json:"file_id,omitempty"`
	Filename    string `json:"filename,omitempty"`
	Index       int    `json:"index,omitempty"`
	ContainerID string `json:"container_id,omitempty"`
}

// MarshalJSON emits exactly the fields the TS schema declares for each
// annotation type, keeping zero-valued indexes (start_index 0, index 0) that
// the omitempty struct tags would otherwise drop from providerMetadata.
func (a TextAnnotation) MarshalJSON() ([]byte, error) {
	switch a.Type {
	case "url_citation":
		return jsonstr.Marshal(struct {
			Type       string `json:"type"`
			StartIndex int    `json:"start_index"`
			EndIndex   int    `json:"end_index"`
			URL        string `json:"url"`
			Title      string `json:"title"`
		}{a.Type, a.StartIndex, a.EndIndex, a.URL, a.Title})
	case "file_citation":
		return jsonstr.Marshal(struct {
			Type     string `json:"type"`
			FileID   string `json:"file_id"`
			Filename string `json:"filename"`
			Index    int    `json:"index"`
		}{a.Type, a.FileID, a.Filename, a.Index})
	case "container_file_citation":
		return jsonstr.Marshal(struct {
			Type        string `json:"type"`
			ContainerID string `json:"container_id"`
			FileID      string `json:"file_id"`
			Filename    string `json:"filename"`
			StartIndex  int    `json:"start_index"`
			EndIndex    int    `json:"end_index"`
		}{a.Type, a.ContainerID, a.FileID, a.Filename, a.StartIndex, a.EndIndex})
	case "file_path":
		return jsonstr.Marshal(struct {
			Type   string `json:"type"`
			FileID string `json:"file_id"`
			Index  int    `json:"index"`
		}{a.Type, a.FileID, a.Index})
	}
	type plain TextAnnotation
	return jsonstr.Marshal(plain(a))
}

// OutputItemDoneEvent is emitted when an output item is fully assembled.
// Item holds the complete item as raw JSON for type-specific parsing.
type OutputItemDoneEvent struct {
	Type        string          `json:"type"` // "response.output_item.done"
	OutputIndex int             `json:"output_index"`
	Item        json.RawMessage `json:"item"`
}

// ResponseCompletedEvent is the terminal streaming event carrying final usage.
type ResponseCompletedEvent struct {
	Type     string `json:"type"` // "response.completed"
	Response struct {
		ID string `json:"id"`
		// Status is "completed", "incomplete", or "failed". Primary finish-reason signal.
		Status                 string                  `json:"status,omitempty"`
		Usage                  *ResponsesAPIUsage      `json:"usage,omitempty"`
		IncompleteDetails      *IncompleteDetails      `json:"incomplete_details,omitempty"`
		ServiceTier            string                  `json:"service_tier,omitempty"`
		PromptCacheDiagnostics json.RawMessage         `json:"prompt_cache_diagnostics,omitempty"` // TS 5a645e92d2
		InputTransformations   json.RawMessage         `json:"input_transformations,omitempty"`    // TS 1a7440bcde
		PromptCacheKey         string                  `json:"prompt_cache_key,omitempty"`
		SafetyIdentifier       string                  `json:"safety_identifier,omitempty"`
		Reasoning              *ResponsesReasoningInfo `json:"reasoning,omitempty"`
	} `json:"response"`
}

// ResponseFailedEvent is emitted when the response fails (e.g. max tokens exceeded).
type ResponseFailedEvent struct {
	Type     string `json:"type"` // "response.failed"
	Response struct {
		ID                     string             `json:"id"`
		ServiceTier            string             `json:"service_tier,omitempty"`
		PromptCacheDiagnostics json.RawMessage    `json:"prompt_cache_diagnostics,omitempty"` // TS 5a645e92d2
		InputTransformations   json.RawMessage    `json:"input_transformations,omitempty"`    // TS 1a7440bcde
		Usage                  *ResponsesAPIUsage `json:"usage,omitempty"`
		Error                  *struct {
			Code    string `json:"code,omitempty"`
			Message string `json:"message,omitempty"`
		} `json:"error,omitempty"`
		IncompleteDetails *IncompleteDetails      `json:"incomplete_details,omitempty"`
		Reasoning         *ResponsesReasoningInfo `json:"reasoning,omitempty"`
	} `json:"response"`
}

// ResponsesStreamErrorEvent carries an API error during streaming.
type ResponsesStreamErrorEvent struct {
	Type    string `json:"type"` // "error"
	Message string `json:"message"`
	Code    string `json:"code,omitempty"`
}

// decodeFractionalUsage decodes a usage object whose token counts may be
// fractional numbers, truncating them into the int fields.
func decodeFractionalUsage(data []byte) (ResponsesAPIUsage, error) {
	var w struct {
		InputTokens        float64  `json:"input_tokens"`
		OutputTokens       float64  `json:"output_tokens"`
		CostInUsdTicks     *float64 `json:"cost_in_usd_ticks"`
		InputTokensCost    *float64 `json:"input_tokens_cost"`
		OutputTokensCost   *float64 `json:"output_tokens_cost"`
		InputTokensDetails *struct {
			CachedTokens     float64  `json:"cached_tokens"`
			CacheWriteTokens *float64 `json:"cache_write_tokens"`
		} `json:"input_tokens_details"`
		OutputTokensDetails *struct {
			ReasoningTokens float64 `json:"reasoning_tokens"`
		} `json:"output_tokens_details"`
	}
	if err := jsonexact.Unmarshal(data, &w); err != nil {
		return ResponsesAPIUsage{}, err
	}
	u := ResponsesAPIUsage{
		// Clamped to the platform int (a Go conversion beyond it is
		// implementation-defined).
		InputTokens:      providerutils.WireInt(w.InputTokens),
		OutputTokens:     providerutils.WireInt(w.OutputTokens),
		InputTokensCost:  w.InputTokensCost,
		OutputTokensCost: w.OutputTokensCost,
	}
	if w.CostInUsdTicks != nil {
		v := providerutils.WireInt64(*w.CostInUsdTicks)
		u.CostInUsdTicks = &v
	}
	if d := w.InputTokensDetails; d != nil {
		u.InputTokensDetails = &struct {
			CachedTokens     int  `json:"cached_tokens,omitempty"`
			CacheWriteTokens *int `json:"cache_write_tokens,omitempty"`
		}{CachedTokens: providerutils.WireInt(d.CachedTokens)}
		if d.CacheWriteTokens != nil {
			v := providerutils.WireInt(*d.CacheWriteTokens)
			u.InputTokensDetails.CacheWriteTokens = &v
		}
	}
	if d := w.OutputTokensDetails; d != nil {
		u.OutputTokensDetails = &struct {
			ReasoningTokens int `json:"reasoning_tokens,omitempty"`
		}{ReasoningTokens: providerutils.WireInt(d.ReasoningTokens)}
	}
	return u, nil
}
