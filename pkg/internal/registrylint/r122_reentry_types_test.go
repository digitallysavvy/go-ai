package registrylint

// Generated from the marshalers that carry caller values (r122_marshaler_reentry.tsv, column walk:*): one reflect.Type per exported type.
// Unexported marshaler types are reached through the exported types that hold them (see the table).

import (
	"reflect"

	r122ai "github.com/digitallysavvy/go-ai/pkg/ai"
	r122harness "github.com/digitallysavvy/go-ai/pkg/harness"
	r122harness_acp "github.com/digitallysavvy/go-ai/pkg/harness/acp"
	r122harness_claudecode "github.com/digitallysavvy/go-ai/pkg/harness/claudecode"
	r122harness_codex "github.com/digitallysavvy/go-ai/pkg/harness/codex"
	r122harness_deepagents "github.com/digitallysavvy/go-ai/pkg/harness/deepagents"
	r122harness_opencode "github.com/digitallysavvy/go-ai/pkg/harness/opencode"
	r122harness_sandbox_vercel "github.com/digitallysavvy/go-ai/pkg/harness/sandbox/vercel"
	r122internal_jsonorder "github.com/digitallysavvy/go-ai/pkg/internal/jsonorder"
	r122mcp "github.com/digitallysavvy/go-ai/pkg/mcp"
	r122provider "github.com/digitallysavvy/go-ai/pkg/provider"
	r122provider_types "github.com/digitallysavvy/go-ai/pkg/provider/types"
	r122providers_anthropic "github.com/digitallysavvy/go-ai/pkg/providers/anthropic"
	r122providers_bedrock "github.com/digitallysavvy/go-ai/pkg/providers/bedrock"
	r122providers_bytedance "github.com/digitallysavvy/go-ai/pkg/providers/bytedance"
	r122providers_gemini "github.com/digitallysavvy/go-ai/pkg/providers/gemini"
	r122providers_klingai "github.com/digitallysavvy/go-ai/pkg/providers/klingai"
	r122providers_luma "github.com/digitallysavvy/go-ai/pkg/providers/luma"
	r122providers_openai_responses "github.com/digitallysavvy/go-ai/pkg/providers/openai/responses"
	r122providers_openresponses "github.com/digitallysavvy/go-ai/pkg/providers/openresponses"
	r122providerutils "github.com/digitallysavvy/go-ai/pkg/providerutils"
	r122schema "github.com/digitallysavvy/go-ai/pkg/schema"
	r122telemetry "github.com/digitallysavvy/go-ai/pkg/telemetry"
	r122workflow "github.com/digitallysavvy/go-ai/pkg/workflow"
)

var r122ReentrantTypes = []reflect.Type{
	reflect.TypeFor[r122ai.CustomContentUIPart](),
	reflect.TypeFor[r122ai.DataUIPart](),
	reflect.TypeFor[r122ai.FileUIPart](),
	reflect.TypeFor[r122ai.GeneratedVideoFile](),
	reflect.TypeFor[r122ai.ReasoningFileUIPart](),
	reflect.TypeFor[r122ai.ReasoningUIPart](),
	reflect.TypeFor[r122ai.SourceDocumentUIPart](),
	reflect.TypeFor[r122ai.SourceURLUIPart](),
	reflect.TypeFor[r122ai.SteeringMessageUIPart](),
	reflect.TypeFor[r122ai.TextUIPart](),
	reflect.TypeFor[r122ai.ToolUIPart](),
	reflect.TypeFor[r122ai.ToolUIPartApproval](),
	reflect.TypeFor[r122ai.UIMessage](),
	reflect.TypeFor[r122harness.ContinueTurnState](),
	reflect.TypeFor[r122harness.Prompt](),
	reflect.TypeFor[r122harness.ResumeSessionState](),
	reflect.TypeFor[r122harness.TurnSettings](),
	reflect.TypeFor[r122harness_acp.Authentication](),
	reflect.TypeFor[r122harness_acp.ColdSessionState](),
	reflect.TypeFor[r122harness_acp.PermissionModeMapping](),
	reflect.TypeFor[r122harness_acp.PermissionModeTarget](),
	reflect.TypeFor[r122harness_acp.StartMessage](),
	reflect.TypeFor[r122harness_acp.TurnStartConfig](),
	reflect.TypeFor[r122harness_claudecode.StartFrame](),
	reflect.TypeFor[r122harness_codex.StartFrame](),
	reflect.TypeFor[r122harness_deepagents.StartMessage](),
	reflect.TypeFor[r122harness_opencode.StartMessage](),
	reflect.TypeFor[r122harness_sandbox_vercel.NetworkPolicy](),
	reflect.TypeFor[r122internal_jsonorder.Hinted](),
	reflect.TypeFor[r122internal_jsonorder.Object](),
	reflect.TypeFor[r122mcp.CallToolParams](),
	reflect.TypeFor[r122mcp.CallToolResult](),
	reflect.TypeFor[r122mcp.ClientCapabilities](),
	reflect.TypeFor[r122mcp.CompleteResult](),
	reflect.TypeFor[r122mcp.CompleteResultCompletion](),
	reflect.TypeFor[r122mcp.DiscoverResult](),
	reflect.TypeFor[r122mcp.ElicitResult](),
	reflect.TypeFor[r122mcp.GetPromptParams](),
	reflect.TypeFor[r122mcp.GetPromptResult](),
	reflect.TypeFor[r122mcp.InitializeResult](),
	reflect.TypeFor[r122mcp.ListEventsResult](),
	reflect.TypeFor[r122mcp.ListPromptsResult](),
	reflect.TypeFor[r122mcp.ListResourceTemplatesResult](),
	reflect.TypeFor[r122mcp.ListResourcesResult](),
	reflect.TypeFor[r122mcp.ListToolsResult](),
	reflect.TypeFor[r122mcp.MCPAppResource](),
	reflect.TypeFor[r122mcp.MCPAppToolMeta](),
	reflect.TypeFor[r122mcp.MCPEvent](),
	reflect.TypeFor[r122mcp.MCPEventDefinition](),
	reflect.TypeFor[r122mcp.MCPEventTermination](),
	reflect.TypeFor[r122mcp.MCPEventTerminationError](),
	reflect.TypeFor[r122mcp.MCPMessage](),
	reflect.TypeFor[r122mcp.MCPPrompt](),
	reflect.TypeFor[r122mcp.MCPResource](),
	reflect.TypeFor[r122mcp.MCPResourceTemplate](),
	reflect.TypeFor[r122mcp.MCPTool](),
	reflect.TypeFor[r122mcp.PromptContent](),
	reflect.TypeFor[r122mcp.PromptMessage](),
	reflect.TypeFor[r122mcp.ReadResourceResult](),
	reflect.TypeFor[r122mcp.ResourceContent](),
	reflect.TypeFor[r122mcp.ServerCapabilities](),
	reflect.TypeFor[r122mcp.SubscribeEventResult](),
	reflect.TypeFor[r122mcp.ToolResultContent](),
	reflect.TypeFor[r122provider.DecisionStatePart](),
	reflect.TypeFor[r122provider.ExtractionAnswer](),
	reflect.TypeFor[r122provider_types.CustomContent](),
	reflect.TypeFor[r122provider_types.CustomContentBlock](),
	reflect.TypeFor[r122provider_types.FileContent](),
	reflect.TypeFor[r122provider_types.FileContentBlock](),
	reflect.TypeFor[r122provider_types.FileData](),
	reflect.TypeFor[r122provider_types.GeneratedFileContent](),
	reflect.TypeFor[r122provider_types.ImageContent](),
	reflect.TypeFor[r122provider_types.ImageContentBlock](),
	reflect.TypeFor[r122provider_types.ReasoningContent](),
	reflect.TypeFor[r122provider_types.ReasoningFileContent](),
	reflect.TypeFor[r122provider_types.SpeechResult](),
	reflect.TypeFor[r122provider_types.TextContent](),
	reflect.TypeFor[r122provider_types.TextContentBlock](),
	reflect.TypeFor[r122provider_types.ToolApprovalRequestContent](),
	reflect.TypeFor[r122provider_types.ToolApprovalResponseContent](),
	reflect.TypeFor[r122provider_types.ToolCallContent](),
	reflect.TypeFor[r122provider_types.ToolErrorContent](),
	reflect.TypeFor[r122provider_types.ToolResultContent](),
	reflect.TypeFor[r122provider_types.ToolResultOutput](),
	reflect.TypeFor[r122providers_anthropic.ClearThinkingEdit](),
	reflect.TypeFor[r122providers_anthropic.ContextManagement](),
	reflect.TypeFor[r122providers_bedrock.RerankingOptions](),
	reflect.TypeFor[r122providers_bytedance.ImageModelOptions](),
	reflect.TypeFor[r122providers_bytedance.ProviderOptions](),
	reflect.TypeFor[r122providers_gemini.UsageMetadata](),
	reflect.TypeFor[r122providers_klingai.ProviderOptions](),
	reflect.TypeFor[r122providers_luma.ImageModelOptions](),
	reflect.TypeFor[r122providers_openai_responses.FunctionToolDef](),
	reflect.TypeFor[r122providers_openresponses.FunctionTool](),
	reflect.TypeFor[r122providers_openresponses.MessageItem](),
	reflect.TypeFor[r122providers_openresponses.OpenResponsesProviderOptions](),
	reflect.TypeFor[r122providers_openresponses.OutputTextContent](),
	reflect.TypeFor[r122providerutils.OrderedMap](),
	reflect.TypeFor[r122schema.JSONSchemaValidator](),
	reflect.TypeFor[r122schema.OrderedSchema](),
	reflect.TypeFor[r122schema.SimpleJSONSchema](),
	reflect.TypeFor[r122schema.SimpleStructSchema](),
	reflect.TypeFor[r122schema.StructValidator](),
	reflect.TypeFor[r122telemetry.SemConvPart](),
	reflect.TypeFor[r122telemetry.SemConvSystemInstruction](),
	reflect.TypeFor[r122workflow.SerializableToolDef](),
}
