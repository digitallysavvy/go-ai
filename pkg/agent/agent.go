package agent

import (
	"context"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/schema"
)

// Agent represents an autonomous agent that can use tools to accomplish tasks
type Agent interface {
	// Version returns the agent interface specification version.
	Version() string

	// ID returns the optional agent identifier.
	ID() string

	// Tools returns the tools that the agent can use.
	Tools() []types.Tool

	// Generate runs the agent with per-call options and returns the core
	// GenerateText result, matching TypeScript ToolLoopAgent.generate.
	Generate(ctx context.Context, opts AgentGenerateOptions) (*ai.GenerateTextResult, error)

	// Stream streams the agent with per-call options.
	Stream(ctx context.Context, opts AgentStreamOptions) (*ai.StreamTextResult, error)

	// Execute runs the agent with the given prompt and returns the final result
	Execute(ctx context.Context, prompt string) (*AgentResult, error)

	// ExecuteWithMessages runs the agent with a message history
	ExecuteWithMessages(ctx context.Context, messages []types.Message) (*AgentResult, error)
}

// AgentResult contains the result of an agent execution
type AgentResult struct {
	// Final text output
	Text string

	// Output is the final output: the final text parsed with the configured
	// Output strategy, or the final text itself (a string) when none is
	// configured (TS `output ?? text()`). As in TS generateText it is set
	// only for a stop finish, or a finish other than tool-calls that
	// produced text; nil otherwise.
	Output interface{}

	// All steps taken by the agent
	Steps []types.StepResult

	// All tool results from agent execution
	ToolResults []types.ToolResult

	// Subagent delegations during execution
	Delegations []SubagentDelegation

	// Final finish reason
	FinishReason types.FinishReason

	// StoppedBy says why the loop stopped: the model, a stop condition, a
	// tool without an Execute function, or a tool approval (TS stoppedBy).
	StoppedBy ai.StoppedBy

	// StopReason is the reason string from the StopCondition that stopped the loop.
	// Empty if the agent ended naturally or was not using custom stop conditions.
	StopReason string

	// Total usage across all steps
	Usage types.Usage

	// Warnings from any step
	Warnings []types.Warning
}

// AgentGenerateOptions contains per-call options for ToolLoopAgent.Generate.
// It mirrors the TypeScript agent.generate call shape using Go option structs
// instead of overloaded positional arguments.
type AgentGenerateOptions struct {
	Prompt       string
	Messages     []types.Message
	System       string
	Instructions *string
	// AllowSystemInMessages controls whether system-role messages in Messages
	// are accepted instead of requiring Instructions/System.
	AllowSystemInMessages bool

	RuntimeContext interface{}
	ToolsContext   map[string]interface{}
	CallOptions    interface{}

	// ExperimentalSteering adds user messages to the run at the next step
	// boundary (see ai.Steering; Steering.Queue waits for the current task
	// to finish). Supported by ToolLoopAgent.Generate,
	// ToolLoopAgent.Stream and CreateAgentUIStream; the legacy
	// Execute/GenerateAgent loop ignores it. Create one per call with
	// ai.NewSteering. Experimental (TS experimental_steering, #23813).
	ExperimentalSteering *ai.Steering

	Model provider.LanguageModel

	Tools      []types.Tool
	ToolChoice types.ToolChoice
	ToolOrder  []string
	// ToolCallConcurrency is the maximum number of tool calls that may execute
	// concurrently within a step (1 = sequential). Must be >= 1 when set.
	// When unset, all tool calls of a step execute concurrently.
	ToolCallConcurrency *int
	ActiveTools         []string
	StopWhen            []ai.StopCondition
	MaxSteps            int

	// ExperimentalToolCallers configures which tools may call which other
	// tools, and which tools stay hidden until discovered via ai.ToolSearch.
	// Forwarded to the underlying GenerateText/StreamText call.
	ExperimentalToolCallers ai.ExperimentalToolCallers

	Temperature           *float64
	MaxTokens             *int
	TopP                  *float64
	TopK                  *int
	FrequencyPenalty      *float64
	PresencePenalty       *float64
	StopSequences         []string
	Seed                  *int
	Headers               map[string]string
	Reasoning             *types.ReasoningLevel
	SendReasoning         *bool
	ProviderOptions       map[string]interface{}
	Output                interface{}
	Telemetry             *ai.TelemetrySettings
	ExperimentalTelemetry *ai.TelemetrySettings
	// SensitiveRuntimeContext omits runtime context from telemetry payloads.
	SensitiveRuntimeContext bool
	Include                 *ai.IncludeOptions
	ToolApproval            types.ToolApprovalConfig
	Internal                *ai.InternalOptions

	// Timeout overrides AgentConfig.Timeout for this call (TS
	// `timeout ?? preparedCall.timeout` in ToolLoopAgent.generate/stream).
	Timeout *ai.TimeoutConfig

	ExperimentalSandbox         interface{}
	ExperimentalRefineToolInput map[string]ai.ToolInputRefiner
	ExperimentalDownload        ai.DownloadFunction

	// HarnessSession is the extension point a harness.HarnessAgent (see
	// pkg/harness) uses to receive the *harness.AgentSession its caller
	// created via HarnessAgent.CreateSession. Typed as interface{} (rather
	// than a pkg/harness type) to avoid an import cycle: pkg/harness imports
	// this package so HarnessAgent can satisfy the Agent interface. Other
	// Agent implementations ignore this field. Mirrors the way TS
	// `AgentCallParameters` carries a `session` for HarnessAgent's
	// generate/stream (state/parity/sep_23_2026/harness.md §1.3, "the
	// session is passed via options"). See harness.SessionFromCallOptions.
	HarnessSession interface{}

	// InstructionMessages supplies this call's instructions as system
	// messages. Takes precedence over Instructions/System/Prompt when
	// non-empty. See AgentConfig.InstructionMessages.
	InstructionMessages []types.Message

	// PrepareStep overrides AgentConfig.PrepareStep for this call.
	PrepareStep func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions

	// RepairToolCall overrides AgentConfig.RepairToolCall for this call.
	RepairToolCall ai.ToolCallRepairFunction
	// Deprecated: use RepairToolCall.
	ExperimentalRepairToolCall ai.ToolCallRepairFunction

	// OnLanguageModelCallStart overrides AgentConfig.OnLanguageModelCallStart
	// for this call.
	OnLanguageModelCallStart ai.OnLanguageModelCallStartCallback
	// Deprecated: use OnLanguageModelCallStart.
	ExperimentalOnLanguageModelCallStart ai.OnLanguageModelCallStartCallback

	// OnLanguageModelCallEnd overrides AgentConfig.OnLanguageModelCallEnd for
	// this call.
	OnLanguageModelCallEnd ai.OnLanguageModelCallEndCallback
	// Deprecated: use OnLanguageModelCallEnd.
	ExperimentalOnLanguageModelCallEnd ai.OnLanguageModelCallEndCallback

	OnStart              func(ctx context.Context, e ai.OnStartEvent)
	OnStepStart          func(ctx context.Context, e ai.OnStepStartEvent)
	OnToolExecutionStart func(ctx context.Context, e ai.OnToolCallStartEvent)
	OnToolExecutionEnd   func(ctx context.Context, e ai.OnToolCallFinishEvent)
	// Deprecated: use OnToolExecutionStart.
	OnToolCallStart func(ctx context.Context, e ai.OnToolCallStartEvent)
	// Deprecated: use OnToolExecutionEnd.
	OnToolCallFinish func(ctx context.Context, e ai.OnToolCallFinishEvent)
	OnStepEnd        func(ctx context.Context, e ai.OnStepFinishEvent)
	// Deprecated: use OnStepEnd.
	OnStepFinish func(ctx context.Context, e ai.OnStepFinishEvent)
	OnEnd        func(ctx context.Context, e ai.OnFinishEvent)
	// Deprecated: use OnEnd.
	OnFinish func(ctx context.Context, e ai.OnFinishEvent)
}

// AgentStreamOptions contains per-call options for ToolLoopAgent.Stream.
// It maps to TypeScript agent.stream while returning the SDK's idiomatic
// StreamTextResult.
type AgentStreamOptions struct {
	AgentGenerateOptions

	OnChunk             func(chunk provider.StreamChunk)
	InitialStreamChunks []provider.StreamChunk

	// ExperimentalTransform is an ordered list of transforms applied to
	// stream chunks before they reach OnChunk and the returned
	// StreamTextResult, forwarded to ai.StreamTextOptions.ExperimentalTransform.
	ExperimentalTransform []ai.StreamTransformFunc

	// OnError is called for error chunks received while streaming, forwarded
	// to ai.StreamTextOptions.OnError.
	OnError func(ctx context.Context, err error)

	// OnAbort is called when streaming is aborted by context cancellation,
	// forwarded to ai.StreamTextOptions.OnAbort.
	OnAbort func(ctx context.Context, steps []types.StepResult)
}

// AgentAction represents an action the agent has decided to take
// This is typically a tool call that the agent wants to execute
type AgentAction struct {
	// The tool being called
	ToolCall types.ToolCall

	// The step number when this action was decided
	StepNumber int

	// Optional: reasoning or thought process behind the action
	Reasoning string

	// Run tracking (v6.0.61+)
	// RunID is a unique identifier for this agent execution chain
	// Use this to correlate all actions and events from a single agent run
	RunID string

	// ParentRunID is the ID of the parent run if this is a subagent or nested execution
	// Empty for top-level agent runs
	ParentRunID string

	// Tags are user-defined labels for categorizing and filtering agent runs
	// Examples: ["production", "experiment", "debug"], ["user:123", "session:abc"]
	Tags []string
}

// AgentFinish represents the agent's final decision to complete execution
// This is called when the agent has a final answer and no more tools to call
type AgentFinish struct {
	// The final output text from the agent
	Output string

	// The step number when the agent finished
	StepNumber int

	// The finish reason
	FinishReason types.FinishReason

	// Optional: any additional metadata about the completion
	Metadata map[string]interface{}

	// Run tracking (v6.0.61+)
	// RunID is a unique identifier for this agent execution chain
	// Use this to correlate all actions and events from a single agent run
	RunID string

	// ParentRunID is the ID of the parent run if this is a subagent or nested execution
	// Empty for top-level agent runs
	ParentRunID string

	// Tags are user-defined labels for categorizing and filtering agent runs
	// Examples: ["production", "experiment", "debug"], ["user:123", "session:abc"]
	Tags []string
}

// AgentConfig contains configuration for an agent
type AgentConfig struct {
	// ========================================================================
	// Identity (v6.0.41 - NEW)
	// ========================================================================

	// ID is a unique identifier for the agent
	// Useful for tracking and logging which agent performed actions
	ID string

	// Version is the version of the agent (e.g., "agent-v1", "1.0.0")
	// Useful for versioning agent behavior and configurations
	Version string

	// ========================================================================
	// Core Configuration
	// ========================================================================

	// Model to use for the agent
	Model provider.LanguageModel

	// System prompt for the agent
	System string

	// Prompt is a TypeScript-compatible alias for System/instructions.
	// When System is empty, Prompt is used as the system prompt for each step.
	Prompt string

	// Instructions is the canonical TypeScript-compatible name for System.
	// When set, Instructions takes precedence over System.
	Instructions *string

	// AllowSystemInMessages mirrors TypeScript
	// ToolLoopAgentSettings.allowSystemInMessages.
	AllowSystemInMessages bool

	// Tools available to the agent
	Tools []types.Tool

	// ActiveTools restricts the available tools by name before model calls.
	ActiveTools []string

	// ToolOrder controls the order tools are sent to providers.
	ToolOrder []string

	// ToolCallConcurrency is the maximum number of tool calls that may execute
	// concurrently within a step. Set to 1 to execute tool calls sequentially
	// in the order they were generated. Must be >= 1 when set. When unset,
	// all tool calls of a step execute concurrently. Applies to Generate,
	// Stream and the legacy Execute/GenerateAgent loop. Mirrors TS ToolLoopAgentSettings.toolCallConcurrency.
	ToolCallConcurrency *int

	// ExperimentalToolCallers configures which tools may call which other
	// tools, and which tools stay hidden until discovered via ai.ToolSearch.
	// Forwarded to the underlying GenerateText/StreamText call. Mirrors the
	// TypeScript SDK's ToolLoopAgentSettings.experimental_toolCallers.
	ExperimentalToolCallers ai.ExperimentalToolCallers

	// Skills are reusable agent behaviors
	// Skills can be registered and executed by the agent
	Skills *SkillRegistry

	// Subagents are specialized agents that can be delegated to
	// The main agent can delegate tasks to subagents for specialized processing
	Subagents *SubagentRegistry

	// Maximum number of steps (iterations) the agent can take.
	// If both MaxSteps and StopWhen are set, StopWhen takes precedence.
	//
	// Deprecated: use StopWhen with ai.IsStepCount instead.
	MaxSteps int

	// StopWhen defines conditions that terminate the agent's tool-calling loop.
	// Conditions are evaluated OR -- first non-empty string stops the loop.
	// If neither StopWhen nor MaxSteps is set, defaults to []ai.StopCondition{ai.IsStepCount(20)}.
	StopWhen []ai.StopCondition

	// Temperature for generation
	Temperature *float64

	// MaxTokens per generation
	MaxTokens *int

	// TopP controls nucleus sampling.
	TopP *float64

	// TopK controls top-k sampling for providers that support it.
	TopK *int

	// FrequencyPenalty reduces repetition.
	FrequencyPenalty *float64

	// PresencePenalty encourages topic diversity.
	PresencePenalty *float64

	// StopSequences halt generation when encountered.
	StopSequences []string

	// ToolChoice controls how the model may call tools.
	ToolChoice types.ToolChoice

	// Seed enables deterministic generation when supported by the provider.
	Seed *int

	// Headers are custom request headers forwarded to the provider.
	Headers map[string]string

	// Reasoning configures provider reasoning effort.
	Reasoning *types.ReasoningLevel

	// SendReasoning controls whether reasoning stream/content parts are exposed.
	SendReasoning *bool

	// ProviderOptions are provider-specific options keyed by provider name.
	ProviderOptions map[string]interface{}

	// Output specifies how to handle and parse model output during streaming.
	Output interface{}

	// Telemetry configures observability for this agent.
	Telemetry *ai.TelemetrySettings

	// ExperimentalTelemetry is a deprecated alias for Telemetry, included for
	// parity with TypeScript prepareCall.
	ExperimentalTelemetry *ai.TelemetrySettings

	// SensitiveRuntimeContext omits runtime context from telemetry payloads.
	SensitiveRuntimeContext bool

	// Include forwards stable include options to core stream/generate behavior.
	Include *ai.IncludeOptions

	// Internal contains test-only ID generators matching TypeScript _internal.
	Internal *ai.InternalOptions

	// Timeout provides granular timeout controls
	// Supports total timeout, per-step timeout, and per-chunk timeout
	Timeout *ai.TimeoutConfig

	// MaxRetries controls transient provider call retries, forwarded to
	// ai.GenerateTextOptions.MaxRetries / ai.StreamTextOptions.MaxRetries.
	// nil uses the default retry count (2), matching TS WorkflowAgent's
	// `mergedGenerationSettings.maxRetries ?? 2`.
	MaxRetries *int

	// ========================================================================
	// Dynamic Configuration (v6.0.41 - NEW)
	// ========================================================================

	// PrepareCall is called before each generation step
	// Allows dynamic modification of the agent's configuration per step
	// This is useful for:
	// - Adjusting system prompts based on context
	// - Changing temperature/parameters dynamically
	// - Modifying available tools based on state
	// - Adding contextual information
	//
	// Example:
	//   PrepareCall: func(ctx context.Context, config PrepareCallConfig) PrepareCallConfig {
	//       // Adjust system prompt based on step number
	//       if config.StepNumber > 5 {
	//           config.System = "Be more concise."
	//       }
	//       return config
	//   }
	PrepareCall func(ctx context.Context, config PrepareCallConfig) PrepareCallConfig

	// ========================================================================
	// Experimental Features (v6.0.41 - NEW)
	// ========================================================================

	// ExperimentalContext is user-defined context that flows through all
	// structured callback events (OnStartEvent, OnStepStartEvent, etc.).
	// It is passed as-is to every event — useful for correlating events with
	// application-level state (e.g. request IDs, session objects).
	ExperimentalContext interface{}

	// RuntimeContext is user-defined context that flows through callbacks,
	// approval hooks, and tool execution. ExperimentalContext is a deprecated
	// alias and is used only when RuntimeContext is nil.
	RuntimeContext interface{}

	// ToolsContext contains per-tool context keyed by tool name. Each value is
	// validated against the matching tool's ContextSchema before approval
	// callbacks and execution.
	ToolsContext map[string]interface{}

	// ExperimentalSandbox is passed to tool execution and prepare-step hooks.
	ExperimentalSandbox interface{}

	// ExperimentalRefineToolInput refines parsed tool input before execution.
	ExperimentalRefineToolInput map[string]ai.ToolInputRefiner

	// CallOptions contains agent-level call options passed through PrepareCall.
	// When CallOptionsSchema is set, this value is validated before model calls.
	CallOptions interface{}

	// CallOptionsSchema validates CallOptions before any generate/stream call.
	CallOptionsSchema schema.Schema

	// FilterActiveTools can restrict the available tools for each step.
	// It mirrors the TypeScript filterActiveTools/activeTools behavior.
	FilterActiveTools func(ctx context.Context, stepNumber int, tools []types.Tool) []types.Tool

	// ExperimentalDownload customizes remote file URL downloads before model
	// calls. When nil, the core default downloader is used for unsupported URLs.
	ExperimentalDownload ai.DownloadFunction

	// InstructionMessages supplies the agent's instructions as system messages
	// (ai.GenerateTextOptions.InstructionMessages / StreamTextOptions
	// equivalent), preserving per-message ProviderOptions. Takes precedence
	// over Instructions/System/Prompt when non-empty.
	InstructionMessages []types.Message

	// PrepareStep lets you provide different settings for a step. Forwarded
	// to ai.GenerateText/StreamText for Generate/Stream (TS
	// ToolLoopAgentSettings.prepareStep).
	PrepareStep func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions

	// RepairToolCall attempts to repair tool calls that fail to parse because
	// the tool does not exist or its input is invalid. Forwarded to
	// ai.GenerateText/StreamText for Generate/Stream.
	RepairToolCall ai.ToolCallRepairFunction

	// ExperimentalRepairToolCall is a deprecated alias for RepairToolCall.
	//
	// Deprecated: use RepairToolCall.
	ExperimentalRepairToolCall ai.ToolCallRepairFunction

	// OnLanguageModelCallStart is called immediately before each provider
	// model call begins.
	OnLanguageModelCallStart ai.OnLanguageModelCallStartCallback

	// ExperimentalOnLanguageModelCallStart is a deprecated alias for
	// OnLanguageModelCallStart.
	//
	// Deprecated: use OnLanguageModelCallStart.
	ExperimentalOnLanguageModelCallStart ai.OnLanguageModelCallStartCallback

	// OnLanguageModelCallEnd is called after each provider model response is
	// normalized and parsed, before client-side tool execution.
	OnLanguageModelCallEnd ai.OnLanguageModelCallEndCallback

	// ExperimentalOnLanguageModelCallEnd is a deprecated alias for
	// OnLanguageModelCallEnd.
	//
	// Deprecated: use OnLanguageModelCallEnd.
	ExperimentalOnLanguageModelCallEnd ai.OnLanguageModelCallEndCallback

	// ========================================================================
	// Callbacks
	// ========================================================================

	// Legacy/Basic Callbacks
	OnStepStart func(stepNum int)
	// Deprecated: use OnStepEndEvent.
	OnStepEnd func(step types.StepResult)
	// Deprecated: use OnStepEndEvent.
	OnStepFinish func(step types.StepResult)
	OnToolCall   func(toolCall types.ToolCall)
	OnToolResult func(toolResult types.ToolResult)
	OnFinish     func(result *AgentResult)

	// ========================================================================
	// Structured Event Callbacks (v6.1)
	// These callbacks receive typed event structs and are panic-safe.
	// They fire in addition to (not instead of) the legacy callbacks above.
	// They are merged with per-call callbacks via mergeCallbacks.
	// ========================================================================

	// OnStart is called once when agent execution begins.
	OnStart func(ctx context.Context, e ai.OnStartEvent)

	// OnStepStart is called at the beginning of each LLM step.
	OnStepStartEvent func(ctx context.Context, e ai.OnStepStartEvent)

	// OnWarning receives the warnings of the agent calls, for example
	// unsupported settings, deprecated prompt parts, or reaching the default
	// step limit, instead of the global warning logger (TS onWarning,
	// d834c5bb35). Like OnStepError it is set here, not per call.
	OnWarning ai.LogWarningsFunction

	// OnStepError is called when a step that started fails before it produces
	// a step result (the provider call fails or, in Stream, the model stream
	// ends without output). OnStepEnd is not called for such a step. In
	// Generate an abort or timeout also ends the step here; in Stream it ends
	// with OnAbort. Config-only: it has no per-call counterpart (TS #23758).
	OnStepError func(ctx context.Context, e ai.OnStepErrorEvent)

	// ErrorHandler is called when an error occurs. For Stream it receives the
	// errors of the stream, for Generate it receives the error before it is
	// returned. Aborts and timeouts are not reported. A per-call
	// AgentStreamOptions.OnError fires after it. Config-only (TS onError).
	ErrorHandler func(ctx context.Context, err error)

	// AbortHandler is called when Stream is aborted or times out. Generate
	// does not call it: an aborted Generate call returns an error and its step
	// ends with OnStepError. A per-call AgentStreamOptions.OnAbort fires after
	// it. Config-only (TS onAbort).
	AbortHandler func(ctx context.Context, steps []types.StepResult)

	// OnToolExecutionStart is called just before each tool's Execute function runs.
	OnToolExecutionStart func(ctx context.Context, e ai.OnToolCallStartEvent)

	// OnToolExecutionEnd is called after each tool's Execute function returns.
	OnToolExecutionEnd func(ctx context.Context, e ai.OnToolCallFinishEvent)

	// OnToolCallStart is the previous Go name for OnToolExecutionStart.
	//
	// Deprecated: use OnToolExecutionStart.
	OnToolCallStart func(ctx context.Context, e ai.OnToolCallStartEvent)

	// OnToolCallFinish is the previous Go name for OnToolExecutionEnd.
	//
	// Deprecated: use OnToolExecutionEnd.
	OnToolCallFinish func(ctx context.Context, e ai.OnToolCallFinishEvent)

	// OnStepEndEvent is called at the end of each LLM step.
	OnStepEndEvent func(ctx context.Context, e ai.OnStepFinishEvent)

	// OnStepFinishEvent is called at the end of each LLM step.
	//
	// Deprecated: use OnStepEndEvent.
	OnStepFinishEvent func(ctx context.Context, e ai.OnStepFinishEvent)

	// OnEndEvent is called once when agent execution completes.
	OnEndEvent func(ctx context.Context, e ai.OnFinishEvent)

	// OnFinishEvent is a deprecated alias for OnEndEvent.
	//
	// Deprecated: use OnEndEvent.
	OnFinishEvent func(ctx context.Context, e ai.OnFinishEvent)

	// LangChain/LangGraph-Style Callbacks (v6.0.60+)
	// These callbacks provide more granular control over agent execution
	// and align with LangChain's callback system for better interoperability

	// OnChainStart is called when the agent begins execution
	// Use this to initialize resources, start timers, or log the beginning of a chain
	OnChainStart func(input string, messages []types.Message)

	// OnChainEnd is called when the agent completes successfully
	// Use this to clean up resources, log completion, or process final results
	OnChainEnd func(result *AgentResult)

	// OnChainError is called when the agent encounters an error during execution
	// Use this for error logging, cleanup, or triggering fallback mechanisms
	OnChainError func(err error)

	// OnAgentAction is called when the agent decides to take an action (e.g., call a tool)
	// This is invoked before tool execution begins
	// Use this to log agent decisions or implement custom action approval logic
	OnAgentAction func(action AgentAction)

	// OnAgentFinish is called when the agent reaches a final answer (no more tool calls)
	// This differs from OnChainEnd as it's called when the agent decides it's done,
	// even if more processing remains
	OnAgentFinish func(finish AgentFinish)

	// OnToolStart is called immediately before a tool begins execution
	// Use this to log tool invocations or start performance timers
	OnToolStart func(toolCall types.ToolCall)

	// OnToolEnd is called after a tool successfully completes execution
	// Use this to log successful tool completions or process tool outputs
	OnToolEnd func(toolResult types.ToolResult)

	// OnToolError is called when a tool execution fails
	// Use this for error logging, retry logic, or fallback mechanisms
	OnToolError func(toolCall types.ToolCall, err error)

	// ========================================================================
	// Tool Approval
	// ========================================================================

	// ToolApprovalRequired determines if tools require approval before execution
	ToolApprovalRequired bool

	// ToolApprover is called when a tool needs approval (if ToolApprovalRequired is true)
	// Should return true to approve, false to reject
	ToolApprover func(toolCall types.ToolCall) bool

	// ToolApproval configures automatic approval handling. Supported values are
	// types.ToolApprovalFunc and maps keyed by tool name. Nil or zero-valued
	// results are treated as not-applicable.
	ToolApproval types.ToolApprovalConfig

	// ExperimentalToolApprovalSecret signs issued tool approval requests and
	// verifies resumed approval responses before tools execute (TS
	// experimental_toolApprovalSecret). Nil disables signing/verification.
	// Approval requests of automatically denied tool calls are not signed.
	ExperimentalToolApprovalSecret []byte
}

// PrepareCallConfig contains configuration that can be modified before each call
type PrepareCallConfig struct {
	// StepNumber is the current step number
	StepNumber int

	// Model is the language model for this call.
	Model provider.LanguageModel

	// System prompt for this call
	System string

	// AllowSystemInMessages controls whether system-role messages are accepted
	// in this call's message list.
	AllowSystemInMessages bool

	// Prompt is the per-call user prompt when the caller used Prompt instead
	// of Messages.
	Prompt string

	// Messages for this call
	Messages []types.Message

	// Tools available for this call
	Tools []types.Tool

	// ActiveTools restricts Tools by name before calling the model.
	ActiveTools []string

	// ToolChoice controls how the model may call tools for this call.
	ToolChoice types.ToolChoice

	// ToolOrder controls the order tools are sent to providers for this call.
	ToolOrder []string

	// ToolCallConcurrency is the maximum number of tool calls that may execute
	// concurrently within a step for this call.
	ToolCallConcurrency *int

	// ExperimentalToolCallers configures which tools may call which other
	// tools for this call.
	ExperimentalToolCallers ai.ExperimentalToolCallers

	// ToolApproval configures automatic approval handling for this call.
	ToolApproval types.ToolApprovalConfig

	// ExperimentalToolApprovalSecret overrides the approval signing secret for
	// this call.
	ExperimentalToolApprovalSecret []byte

	// SensitiveRuntimeContext omits runtime context from telemetry payloads.
	SensitiveRuntimeContext bool

	// CallOptions are validated and passed through from AgentConfig.
	CallOptions interface{}

	// Temperature for this call
	Temperature *float64

	// MaxTokens for this call
	MaxTokens *int

	// TopP controls nucleus sampling.
	TopP *float64

	// TopK controls top-k sampling for providers that support it.
	TopK *int

	// FrequencyPenalty reduces repetition.
	FrequencyPenalty *float64

	// PresencePenalty encourages topic diversity.
	PresencePenalty *float64

	// StopSequences halt generation when encountered.
	StopSequences []string

	// Seed enables deterministic generation when supported by the provider.
	Seed *int

	// Headers are custom request headers forwarded to the provider.
	Headers map[string]string

	// Reasoning configures provider reasoning effort.
	Reasoning *types.ReasoningLevel

	// SendReasoning controls whether reasoning stream/content parts are exposed.
	SendReasoning *bool

	// ProviderOptions are provider-specific options keyed by provider name.
	ProviderOptions map[string]interface{}

	// StopWhen defines conditions that can terminate the tool loop.
	StopWhen []ai.StopCondition

	// Output specifies how to handle and parse model output.
	Output interface{}

	// Telemetry configures observability for this call.
	Telemetry *ai.TelemetrySettings

	// ExperimentalTelemetry is a deprecated alias for Telemetry.
	ExperimentalTelemetry *ai.TelemetrySettings

	// Include controls retained request/response details.
	Include *ai.IncludeOptions

	// Internal contains test-only ID generators matching TypeScript _internal.
	Internal *ai.InternalOptions

	// ExperimentalSandbox is the sandbox environment for this step.
	ExperimentalSandbox interface{}

	// ExperimentalRefineToolInput refines parsed tool input before execution.
	ExperimentalRefineToolInput map[string]ai.ToolInputRefiner

	// ExperimentalDownload customizes prompt URL download handling.
	ExperimentalDownload ai.DownloadFunction

	// InstructionMessages supplies this step's instructions as system
	// messages. See AgentConfig.InstructionMessages.
	InstructionMessages []types.Message

	// PrepareStep lets you provide different settings for a step. See
	// AgentConfig.PrepareStep.
	PrepareStep func(ctx context.Context, step ai.PrepareStepOptions) ai.PrepareStepOptions

	// RepairToolCall attempts to repair tool calls that fail to parse for
	// this step.
	RepairToolCall ai.ToolCallRepairFunction

	// OnLanguageModelCallStart is called immediately before this step's
	// provider model call begins.
	OnLanguageModelCallStart ai.OnLanguageModelCallStartCallback

	// OnLanguageModelCallEnd is called after this step's provider model
	// response is normalized and parsed, before client-side tool execution.
	OnLanguageModelCallEnd ai.OnLanguageModelCallEndCallback

	// RuntimeContext is user-defined runtime data for this call.
	RuntimeContext interface{}

	// ToolsContext contains per-tool execution context keyed by tool name.
	ToolsContext map[string]interface{}

	// PreviousSteps contains completed step results before this call.
	PreviousSteps []types.StepResult

	// AccumulatedUsage is the total usage so far
	AccumulatedUsage types.Usage

	// CustomData allows passing custom data between PrepareCall invocations
	CustomData interface{}

	// MaxRetries controls transient provider call retries for this call.
	MaxRetries *int

	// Timeout provides granular timeout controls for this call, the Go
	// stand-in for TS's per-call abortSignal.
	Timeout *ai.TimeoutConfig
}

// DefaultAgentConfig returns a config with sensible defaults
func DefaultAgentConfig() AgentConfig {
	maxSteps := 10
	return AgentConfig{
		MaxSteps:             maxSteps,
		ToolApprovalRequired: false,
	}
}
