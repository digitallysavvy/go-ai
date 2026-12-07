// Package aibridge exposes unexported pkg/ai helpers to other packages of this
// module (the legacy agent loop in pkg/agent and pkg/workflow) without adding
// them to the public pkg/ai API. pkg/ai sets each function in its init; any
// package that imports pkg/ai can call them.
package aibridge

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	promptutils "github.com/digitallysavvy/go-ai/pkg/providerutils/prompt"
)

var (
	// ProviderToolResultsFromContent returns the provider-executed results a
	// model response carries (its tool-result and tool-error parts) as
	// ToolResults, in content order, skipping calls executed already has a
	// result for (TS StepResult.toolResults lists them next to the locally
	// executed results).
	ProviderToolResultsFromContent func(content []types.ContentPart, executed []types.ToolResult) []types.ToolResult
	// ProviderErrorResultsAsToolErrors turns provider tool-result parts that
	// report an error (IsError) into tool-error parts (TS
	// convertLanguageModelContent `part.isError`).
	ProviderErrorResultsAsToolErrors func(parts []types.ContentPart) []types.ContentPart
	// SuccessfulToolResults drops failed calls (Error or provider IsError)
	// from a ToolResults list: TS toolResults holds only tool-result parts.
	SuccessfulToolResults func(results []types.ToolResult) []types.ToolResult

	// MessagesForModel removes the approval parts TS
	// convertToLanguageModelPrompt keeps out of a model call's prompt (a
	// provider-executed call's approval response is kept).
	MessagesForModel func(messages []types.Message) []types.Message

	// ValidateToolResultParts runs the "Tool call <id> not found." check of TS
	// convertLanguageModelContent; tools is the step's tool set.
	ValidateToolResultParts func(content []types.ContentPart, calls []types.ToolCall, tools []types.Tool) error

	// ResolveContentFiles downloads every URL-backed file and reasoning-file
	// part of a model response (TS convertLanguageModelContent
	// resolveGeneratedFileData). The input slice is not modified.
	ResolveContentFiles func(ctx context.Context, content []types.ContentPart) ([]types.ContentPart, error)

	// ResolveContentFilesWith is ResolveContentFiles with the call's
	// experimental download function (nil: the default validated
	// downloader). TS 2ebc78b654 passes the call's download to
	// resolveGeneratedFileData.
	ResolveContentFilesWith func(ctx context.Context, content []types.ContentPart, download promptutils.DownloadFunction) ([]types.ContentPart, error)

	// CheckToolChoiceViolation returns a *ai.ToolChoiceViolationError when
	// choice requires a tool call that toolCalls lacks.
	CheckToolChoiceViolation func(choice types.ToolChoice, toolCalls []types.ToolCall, finishReason types.FinishReason, provider, modelID string, content []types.ContentPart) error

	// EmptyProviderResults answers the provider-executed calls of a step that
	// got no result in content with the empty text result TS WorkflowAgent
	// sends (InternalOptions.ContinueOnMissingProviderResult).
	EmptyProviderResults func(calls []types.ToolCall, tools []types.Tool, content []types.ContentPart, finishReason types.FinishReason, provider, model string) []types.ToolResult

	// WorkflowBlockedToolStep reports whether TS WorkflowAgent leaves a step's
	// tool calls untouched; continueOnMissingProviderResult is the call's
	// InternalOptions.ContinueOnMissingProviderResult.
	WorkflowBlockedToolStep func(continueOnMissingProviderResult bool, reason types.FinishReason, content []types.ContentPart) bool

	// WorkflowBlockedResponse returns the tool calls and content of a blocked
	// workflow step as TS puts them in the assistant message.
	WorkflowBlockedResponse func(calls []types.ToolCall, content []types.ContentPart) ([]types.ToolCall, []types.ContentPart)

	// InvokeToolInputCallbacks runs OnInputStart and then OnInputAvailable
	// for every valid call, in order.
	InvokeToolInputCallbacks func(ctx context.Context, calls []types.ToolCall, tools []types.Tool, messages []types.Message, toolsContext map[string]interface{}) error

	// MarkDynamicToolResults sets Dynamic on every result whose call was a
	// dynamic tool call.
	MarkDynamicToolResults func(results []types.ToolResult, calls []types.ToolCall)

	// InvalidToolCallInput is the input of an invalid tool call as TS reports
	// it in a tool-input-error chunk.
	InvalidToolCallInput func(call types.ToolCall) interface{}

	// ParseToolCallWithInputSchemaInput is ai.ParseToolCall (opts is an
	// ai.ParseToolCallOptions) that also returns the approval
	// inputSchemaInput: the input the call's schema received (TS
	// parseResult.rawValue), or nil when it equals the call's final input.
	ParseToolCallWithInputSchemaInput func(ctx context.Context, opts interface{}) (types.ToolCall, interface{}, error)

	// ValidateToolContext is TS resolveToolContext for one tool.
	ValidateToolContext func(tool *types.Tool, toolName string, ctxValue interface{}) (interface{}, error)

	// ResolveToolApproval is TS resolveToolApproval for the legacy agent
	// loop. It fails closed: an unknown approval status or an unsupported
	// configuration value is an error instead of letting the tool run.
	// ResumeToolApprovals is ai.ResumeToolApprovals for a ctx the loop derived
	// from others: parents are the contexts it was derived from, the caller's
	// first (an approval function that waited on one of them must not let a
	// tool run). opts is an ai.ResumeToolApprovalsOptions, the result an
	// ai.ResumeToolApprovalsResult.
	ResumeToolApprovals func(ctx context.Context, opts interface{}, parents []context.Context) (interface{}, error)

	ResolveToolApproval func(ctx context.Context, call types.ToolCall, tools []types.Tool, messages []types.Message, runtimeCtx interface{}, toolsCtx map[string]interface{}, toolApproval interface{}, parents ...context.Context) (types.ToolApprovalResult, error)

	// WrapGatewayError is TS wrapGatewayError (an unauthenticated AI Gateway
	// error becomes one that says how to authenticate).
	WrapGatewayError func(err error) error

	// SetWorkflowStreamHooks makes a StreamText run with internal (an
	// *ai.InternalOptions) report TS WorkflowAgent's stream-mode total usage
	// (aggregateUsage) and call onDone once when the run ends (completed,
	// failed or aborted), after its end callbacks and before ReadAll, Err and
	// the full stream return. Used by WorkflowAgent's stream path.
	SetWorkflowStreamHooks func(internal interface{}, onDone func(StreamDoneInfo))

	// SetCallerRootStart makes a StreamText run or a ToolLoopAgent loop
	// with internal (an *ai.InternalOptions) whose caller owns the
	// telemetry root call start(ctx) right after the user OnStart, and
	// continue with the context it returns. WorkflowAgent opens its root
	// there (TS WorkflowAgent: onStart, then telemetryDispatcher.onStart).
	SetCallerRootStart func(internal interface{}, start func(context.Context) context.Context)

	// CallerRootStart returns the function SetCallerRootStart set, or nil.
	CallerRootStart func(internal interface{}) func(context.Context) context.Context

	// StreamTextHasOutputSpec reports whether result (an
	// *ai.StreamTextResult) was started with an Output option. Its Output()
	// is the final text otherwise; WorkflowAgent's stream mode leaves the
	// output unset then (TS parses only an effective output spec).
	StreamTextHasOutputSpec func(result interface{}) bool
)

// StreamDoneInfo describes a finished StreamText run for
// SetWorkflowStreamHooks.
type StreamDoneInfo struct {
	// Err is the error that ended the run (nil when it completed).
	Err error
	// Steps are the completed steps.
	Steps []types.StepResult
	// Usage is the run's total usage (TS aggregateUsage).
	Usage types.Usage
	// FinishReason and Text are the call's finish reason and the final
	// step's text.
	FinishReason types.FinishReason
	Text         string
}
