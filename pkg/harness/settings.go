package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"github.com/digitallysavvy/go-ai/pkg/internal/guard"
	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	jsonschema "github.com/digitallysavvy/go-ai/pkg/schema"
	"github.com/digitallysavvy/go-ai/pkg/telemetry"
)

// AgentSandboxConfig is the sandbox working-directory and lifecycle-hook
// configuration for a HarnessAgent. Mirrors TS `HarnessAgentSandboxConfig`
// (alias of the WG2 SandboxConfig type; `OnSession` is honored here, unlike
// the WG2-only helpers PrepareSandboxForHarness/PrepareHarnessSandboxTemplate
// which ignore it).
type AgentSandboxConfig = SandboxConfig

// AgentToolApprovalConfiguration is the per-tool static approval
// configuration. Mirrors TS `HarnessAgentToolApprovalConfiguration`.
type AgentToolApprovalConfiguration = ToolApprovalConfiguration

// PrepareCallResult is what Settings.PrepareCall returns: the turn-scoped
// fields it may override, plus the (possibly rewritten) prompt. Mirrors the
// return type of TS `HarnessAgentSettings.prepareCall`.
type PrepareCallResult struct {
	Model  string
	Skills []Skill
	// Instructions is either a string or a *types.Message (a system message;
	// only its Content text is used), mirroring TS `HarnessAgentSettings`'s
	// `instructions?: string | SystemModelMessage` (TS 4d1bf28). Extracted to
	// a plain string via instructionsText before being handed to the harness
	// adapter.
	Instructions interface{}
	// HasInstructions distinguishes "clear the instructions" (Instructions
	// == "", HasInstructions == true) from "leave them as configured"
	// (HasInstructions == false). Go has no `undefined`, so this flag plays
	// its role for prepareCall's rest-spread removal pattern.
	HasInstructions bool
	Tools           map[string]types.Tool
	ToolsContext    map[string]interface{}
	// RuntimeContext replaces the turn's runtime context when
	// HasRuntimeContext is true (including clearing it, by leaving
	// RuntimeContext nil) — mirrors TS `prepareCall`'s result spreading its
	// own `runtimeContext` key (even `undefined`) over the configured
	// default. See HasInstructions for why Go needs this flag where TS uses
	// `undefined`.
	RuntimeContext    interface{}
	HasRuntimeContext bool
	Prompt            Prompt
}

// PrepareCallOptions is passed to Settings.PrepareCall.
type PrepareCallOptions struct {
	CallOptions interface{}
	Prompt      Prompt
	Model       string
	Skills      []Skill
	// Instructions is either a string or a *types.Message, exactly as
	// configured on AgentSettings.Instructions (or overridden by the
	// per-call Instructions option). See PrepareCallResult.Instructions.
	Instructions interface{}
	// Tools is the agent's user tools only (AgentSettings.UserTools), as TS
	// passes `this.settings.tools`; the harness builtins are merged back in
	// after PrepareCall returns. A returned set that names the reserved
	// askUserQuestions tool is rejected when the harness has that builtin.
	Tools        map[string]types.Tool
	ToolsContext map[string]interface{}
	// RuntimeContext is the turn's runtime context before PrepareCall runs:
	// AgentSettings.RuntimeContext, or a per-call
	// agent.AgentGenerateOptions.RuntimeContext override when the caller
	// supplied one. Mirrors TS `prepareCall`'s `runtimeContext` input field.
	RuntimeContext interface{}
}

// Callbacks are the lifecycle callbacks a HarnessAgent invokes for every
// turn, reusing pkg/ai's canonical event structs so a harness turn appears in
// callback-driven tooling the same way a ToolLoopAgent/StreamText call does.
// Mirrors TS `fe86f8f` (established ToolLoopAgent lifecycle callbacks ported
// to HarnessAgent).
type Callbacks struct {
	OnStart                  func(ctx context.Context, e ai.OnStartEvent)
	OnStepStart              func(ctx context.Context, e ai.OnStepStartEvent)
	OnLanguageModelCallStart ai.OnLanguageModelCallStartCallback
	OnLanguageModelCallEnd   ai.OnLanguageModelCallEndCallback
	OnToolExecutionStart     func(ctx context.Context, e ai.OnToolCallStartEvent)
	OnToolExecutionEnd       func(ctx context.Context, e ai.OnToolCallFinishEvent)
	OnStepEnd                func(ctx context.Context, e ai.OnStepFinishEvent)
	OnEnd                    func(ctx context.Context, e ai.OnFinishEvent)
}

// panicSafe wraps every set callback so a panicking callback is recovered
// and dropped instead of crashing the turn (TS awaits each callback inside
// `Promise.allSettled`, so a throwing callback never fails the turn).
func (c Callbacks) panicSafe(report func(recovered interface{})) Callbacks {
	return Callbacks{
		OnStart:                  safeCallback(c.OnStart, report),
		OnStepStart:              safeCallback(c.OnStepStart, report),
		OnLanguageModelCallStart: safeCallback(c.OnLanguageModelCallStart, report),
		OnLanguageModelCallEnd:   safeCallback(c.OnLanguageModelCallEnd, report),
		OnToolExecutionStart:     safeCallback(c.OnToolExecutionStart, report),
		OnToolExecutionEnd:       safeCallback(c.OnToolExecutionEnd, report),
		OnStepEnd:                safeCallback(c.OnStepEnd, report),
		OnEnd:                    safeCallback(c.OnEnd, report),
	}
}

func safeCallback[E any](fn func(context.Context, E), report func(recovered interface{})) func(context.Context, E) {
	if fn == nil {
		return nil
	}
	return func(ctx context.Context, e E) {
		// guard.CallIsolated: a callback that panics or ends its goroutine
		// (runtime.Goexit, t.Fatal) is logged and the turn goes on (TS
		// allSettled); run on the driver goroutine, a Goexit would end it and
		// leave the caller's stream open for good (round 118).
		// Once per lifecycle event (not per chunk); ctx never ends (the turn
		// goes on after the callback, it is never abandoned).
		if f := guard.CallIsolated(context.Background(), "the callback", func() { fn(ctx, e) }, nil); f != nil && report != nil {
			// Not silent: the turn goes on, the failure is logged.
			err := faultError("the callback", f)
			// A fault of the reporting hook itself is the only one dropped.
			_ = guard.Call("the callback fault report", func() { report(err) })
		}
	}
}

// AgentSettings are the construction-time settings for a HarnessAgent.
// Mirrors TS `HarnessAgentSettings`.
//
// Prompt and per-call abort/cancellation belong on the options passed to
// Generate/Stream. Lifecycle callbacks are configured here for every call.
// PrepareCall can derive turn-scoped model, skills, instructions and tools
// from custom call options.
type AgentSettings struct {
	// Harness is the adapter driving the underlying agent runtime. Its
	// builtin tools are merged with UserTools and exposed via Agent.Tools().
	Harness Harness

	// ID is exposed via HarnessAgent.ID().
	ID string

	// Model is the model identifier used by the harness adapter.
	// PrepareCall can replace it between completed turns.
	Model string

	// UserTools are tools available to the runtime in addition to the
	// harness's own builtins. User tools take precedence over harness
	// builtins on key collision.
	UserTools map[string]types.Tool

	// ToolsContext is per-tool context passed to host-executed tools.
	ToolsContext map[string]interface{}

	// RuntimeContext is user-defined context passed to lifecycle callbacks
	// and telemetry (subject to Telemetry.IncludeRuntimeContext). A per-call
	// agent.AgentGenerateOptions.RuntimeContext takes precedence when set.
	// Mirrors TS `HarnessAgentSettings.runtimeContext`.
	RuntimeContext interface{}

	// Skills made available to the underlying runtime.
	Skills []Skill

	// Instructions for the underlying agent runtime. Adapters append these
	// to a native system/developer prompt when supported. Accepts either a
	// plain string or a *types.Message (a system message; only its Content
	// text is forwarded to the harness adapter) for parity with
	// ToolLoopAgent's Instructions field, mirroring TS
	// `HarnessAgentSettings.instructions: string | SystemModelMessage` (TS
	// 4d1bf28). PrepareCall can replace it (with the same two shapes)
	// between completed turns.
	Instructions interface{}

	// Headers are additional HTTP headers sent with every model request.
	// "authorization", "x-api-key", "user-agent" and "x-client-app" are
	// managed by the harness and must not be set here.
	Headers map[string]string

	// CallOptionsSchema validates the custom CallOptions of each prompt
	// turn (TS `HarnessAgentSettings.callOptionsSchema`): when it is set and
	// a call passes CallOptions, they are validated (schema defaults
	// applied) before PrepareCall, and the validated value replaces them. A
	// failure is a TypeValidationError (*ValidationError) with context field
	// "options", and the turn does not start. Continuations are not
	// validated (TS validates in _preparePromptTurnInput only).
	CallOptionsSchema jsonschema.Schema

	// PrepareCall derives the prompt and the settings that may vary between
	// completed turns. See PrepareCallOptions/PrepareCallResult.
	PrepareCall func(ctx context.Context, opts PrepareCallOptions) (PrepareCallResult, error)

	// Output is an optional specification for generating typed output (e.g.
	// ai.ObjectOutput/ai.ArrayOutput/ai.ChoiceOutput/ai.JSONOutput/
	// ai.TextOutput), active for every turn this agent runs. Mirrors TS
	// `HarnessAgentSettings.output`. The same value type StreamText's
	// StreamTextOptions.Output/GenerateTextOptions.Output accept — it is
	// resolved against pkg/ai's internal outputProcessor interface, so any
	// value that does not implement it is silently ignored, exactly like
	// those options. See Agent.HasOutput and startTurn's ResponseFormat
	// derivation.
	Output interface{}

	// StopWhen are the conditions that stop the current result after a
	// completed harness tool step that could continue into another model
	// step. The underlying turn remains unfinished and can be suspended and
	// continued. Nil means the harness runs until the turn naturally
	// finishes or pauses.
	StopWhen []ai.StopCondition

	Callbacks Callbacks

	// PermissionMode is the baseline permission mode for adapter-native
	// built-in tools. Defaults to PermissionModeAllowAll.
	PermissionMode PermissionMode

	// ToolApproval is the per-tool static approval configuration for
	// host-executed tools.
	ToolApproval AgentToolApprovalConfiguration

	// ToolApprovalReasons carries the optional `reason` of a ToolApproval
	// entry (TS `{ type: 'denied', reason }`). The reason of a denied tool is
	// sent to the model in the execution-denied result and recorded on the
	// automatic approval response. A key present with "" is a given empty
	// reason (`reason: ""` in the denial output); leave the key out for no
	// reason.
	ToolApprovalReasons map[string]string

	// ActiveTools / InactiveTools limit the tools available to the harness
	// without changing the tool call/result types in the result. Mutually
	// exclusive; leave both nil to allow every tool.
	ActiveTools   []string
	InactiveTools []string

	// Sandbox is the provider used to create or resume network sandbox
	// sessions. When nil, every CreateSession call must provide an existing
	// sandbox session. It is deprecated, as TS `sandbox` is: supply
	// CreateSessionOptions.SandboxSession (or SandboxCreator) instead.
	// NewAgent logs a deprecation warning when it is set.
	Sandbox SandboxProvider

	// SandboxConfig is the sandbox working-directory and lifecycle-hook
	// configuration.
	SandboxConfig AgentSandboxConfig

	// Telemetry configures OpenTelemetry span/attribute reporting for every
	// turn this agent runs, via pkg/telemetry's dispatch pattern (see
	// run_prompt.go's telemetry.go): a turn span nests step spans, which
	// nest model-call and tool-execution spans. Nil disables it. Mirrors TS
	// `HarnessAgentSettings.telemetry`.
	Telemetry *telemetry.Options

	// Debug configures diagnostics: bridge log forwarding (sandbox console
	// lines and structured debug events) and the HARNESS_DEBUG stderr
	// default. Set &DebugConfig{Enabled: &true} to turn it on in code; the
	// HARNESS_DEBUG, HARNESS_DEBUG_LEVEL and HARNESS_DEBUG_SUBSYSTEMS env vars
	// fill any unset field. Mirrors TS `HarnessAgentSettings.debug`.
	Debug *DebugConfig

	// OnLog is a programmatic sink for forwarded bridge diagnostics. It
	// receives every captured console line and structured event, normalized,
	// independent of the stderr default. Only called when diagnostics are
	// enabled via Debug or HARNESS_DEBUG. Mirrors TS `onLog`.
	OnLog func(Diagnostic)
}

var forbiddenAgentHeaders = map[string]struct{}{
	"authorization": {},
	"x-api-key":     {},
	"user-agent":    {},
	"x-client-app":  {},
}

// normalizeAgentHeaders validates and lower-cases header names, mirroring
// TS's `normalizeHeaders` call in the HarnessAgent constructor.
func normalizeAgentHeaders(headers map[string]string) (map[string]string, error) {
	if len(headers) == 0 {
		return nil, nil
	}
	// TS picks the first forbidden name in the headers object's key order.
	// A Go map has no order, so the lower-cased names are visited sorted:
	// the error is deterministic for any combination of forbidden headers.
	names := make([]string, 0, len(headers))
	for name := range headers {
		names = append(names, providerutils.JSToLower(name))
	}
	sort.Strings(names)
	for _, lower := range names {
		if _, forbidden := forbiddenAgentHeaders[lower]; forbidden {
			return nil, fmt.Errorf("HarnessAgent: `headers` must not include the managed header `%s`.", lower) //nolint:staticcheck // matches TS SDK's exact error text
		}
	}
	out := make(map[string]string, len(headers))
	for name, value := range headers {
		out[providerutils.JSToLower(name)] = value
	}
	return out, nil
}

// instructionsText extracts a plain instructions string from a value that is
// either nil, a string, or a *types.Message/types.Message (a system
// message). Mirrors TS `_prepareTurnSettings`'s
// `typeof options.instructions === 'string' ? options.instructions :
// options.instructions?.content` (TS 4d1bf28): a SystemModelMessage's
// content is always a single string there, while Go's types.Message
// generalizes content to []ContentPart, so this concatenates the text parts.
// Every harness-v1 adapter only understands a plain string, so this
// extraction happens once, after PrepareCall has had a chance to replace
// Instructions, exactly like TS.
func instructionsText(v interface{}) (string, error) {
	switch t := v.(type) {
	case nil:
		return "", nil
	case string:
		return t, nil
	case types.Message:
		return harnessSystemMessageText(t), nil
	case *types.Message:
		if t == nil {
			return "", nil
		}
		return harnessSystemMessageText(*t), nil
	default:
		return "", cycleguard.Errorf("harness: Instructions must be a string or *types.Message, got %T", v)
	}
}

// harnessSystemMessageText concatenates a message's text content parts.
func harnessSystemMessageText(msg types.Message) string {
	var b strings.Builder
	for _, part := range msg.Content {
		if text, ok := part.(types.TextContent); ok {
			b.WriteString(text.Text)
		}
	}
	return b.String()
}

// assertNoReservedQuestionTool mirrors TS `assertNoReservedQuestionTool`.
func assertNoReservedQuestionTool(harness Harness, userTools map[string]types.Tool) error {
	_, harnessHasIt := harness.BuiltinTools()[string(BuiltinToolAskUserQuestions)]
	_, userHasIt := userTools[string(BuiltinToolAskUserQuestions)]
	if harnessHasIt && userHasIt {
		return errors.New("HarnessAgent tool name 'askUserQuestions' is reserved for harness question requests.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	return nil
}

// outputResponseFormatter is a narrower, structural view of pkg/ai's
// internal (unexported) outputProcessor interface — just the exported
// `ResponseFormat` method every ai.TextOutput/ObjectOutput/ArrayOutput/
// ChoiceOutput/JSONOutput value implements. pkg/harness derives the
// harness-v1 ResponseFormat for a turn through this narrow interface instead
// of importing pkg/ai's private output-processing machinery; the parsed
// Output()/OutputErr()/PartialOutput() accessors on the resulting
// *ai.StreamTextResult are wired separately by handing AgentSettings.Output
// straight through to ai.ExternalStreamOptions.Output (run_prompt.go),
// which performs its own internal type assertion against outputProcessor.
type outputResponseFormatter interface {
	ResponseFormat(ctx context.Context) (*provider.ResponseFormat, error)
}

// hasOutputSpec reports whether output is configured with a value that can
// produce a harness-v1 ResponseFormat. Mirrors TS `HarnessAgent.hasOutput`'s
// `this.settings.output != null` (every ai.*Output constructor only ever
// returns an outputResponseFormatter-satisfying value, so the interface
// assertion is equivalent to a nil check here).
func hasOutputSpec(output interface{}) bool {
	if output == nil {
		return false
	}
	_, ok := output.(outputResponseFormatter)
	return ok
}

// resolveOutputResponseFormat derives the harness-v1 ResponseFormat for
// AgentSettings.Output, mirroring TS `HarnessAgent._resolveResponseFormat`.
// Returns (nil, nil) when output is unset or does not implement
// outputResponseFormatter.
func resolveOutputResponseFormat(ctx context.Context, output interface{}) (*ResponseFormat, error) {
	formatter, ok := output.(outputResponseFormatter)
	if !ok {
		return nil, nil
	}
	rf, err := formatter.ResponseFormat(ctx)
	if err != nil {
		return nil, err
	}
	return toHarnessResponseFormat(rf), nil
}

// toHarnessResponseFormat converts a pkg/provider ResponseFormat (the shape
// every ai.*Output.ResponseFormat method returns) to the harness-v1 wire
// shape. Mirrors TS `_resolveResponseFormat`'s object literal: a "text"
// format collapses to {type:"text"} with no schema/name/description, and
// every other type (json/json_object/json_schema) is carried as harness-v1's
// single "json" type.
func toHarnessResponseFormat(rf *provider.ResponseFormat) *ResponseFormat {
	if rf == nil {
		return nil
	}
	if rf.Type == "text" {
		return &ResponseFormat{Type: ResponseFormatText}
	}
	out := &ResponseFormat{Type: ResponseFormatJSON, Name: rf.Name, Description: rf.Description}
	out.Schema = responseFormatSchemaMap(rf.Schema)
	return out
}

// responseFormatSchemaMap gives a response format schema as a JSON object
// map. TS forwards `responseFormat.schema` whatever produced it; ai.Output
// values hand a map or, for a struct schema or an *schema.OrderedSchema, an
// *schema.OrderedSchema, which is read through its JSON form.
func responseFormatSchemaMap(s interface{}) map[string]any {
	// No schema (nil, a typed nil, a wrapper without a validator, a nil map)
	// is no schema, not the empty schema {}.
	if jsonschema.IsNoneValue(s) {
		return nil
	}
	switch v := s.(type) {
	case map[string]any:
		return v
	}
	raw, err := jsonstr.StdMarshalRecovering(s)
	if err != nil {
		return nil
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		return nil
	}
	return m
}
