package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"log"
	"maps"
	"reflect"
	"sort"

	"github.com/digitallysavvy/go-ai/pkg/agent"
	"github.com/digitallysavvy/go-ai/pkg/ai"
	providererrors "github.com/digitallysavvy/go-ai/pkg/provider/errors"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	jsonschema "github.com/digitallysavvy/go-ai/pkg/schema"
)

// AgentVersion is the agent-interface specification version HarnessAgent
// implements (TS `HarnessAgent.version`).
const AgentVersion = "agent-v1"

// Agent satisfies agent.Agent, so a harness.Agent can be used anywhere an
// agent.Agent is expected (e.g. pkg/tui's AgentTUIRunner), once a session has
// been threaded through AgentGenerateOptions.HarnessSession.
var _ agent.Agent = (*Agent)(nil)

// Agent is the consumer-facing runtime that drives a Harness adapter as an
// agent.Agent: it merges the harness's builtin tools with user tools,
// resolves a per-session sandbox, and runs prompt turns via runPrompt built
// on ai.NewStreamTextResultFromParts. Mirrors TS `HarnessAgent`
// (@ai-sdk/harness/agent).
//
// Adapter interface (WG7-WG12 plug in here): an adapter package (e.g.
// pkg/harness/claudecode) exposes a constructor returning a Harness — the
// only interface Agent depends on. A Harness implementation typically:
//  1. Declares BuiltinTools() and optionally GetBootstrap() (the recipe Agent
//     applies via WG2's ApplyBootstrapRecipe/PrepareSandboxForHarness before
//     DoStart).
//  2. Implements DoStart(ctx, StartOptions) (Session, error): for a
//     bridge-backed adapter, this spawns `node bridge.mjs` in the sandbox
//     (WG6's embedded assets), waits for readiness (pkg/harness/bridge:
//     WaitForBridgeReady), opens a SandboxChannel, and wraps it in a Session
//     whose DoPromptTurn/DoContinueTurn translate the harness-v1 bridge wire
//     protocol (pkg/harness/bridge: protocol.go) into StreamPart Emit calls
//     and return a PromptControl that forwards SubmitToolResult/
//     SubmitToolApproval as bridge frames.
//  3. Session/PromptControl never touch Agent, run_prompt.go or translate.go
//     directly — those only see the harness.Harness/Session/PromptControl
//     interfaces in spec.go, so a fake/test harness (see run_prompt_test.go)
//     is a first-class substitute for a real bridge adapter.
//
// Out of scope for WG4 (left for WG7-WG12/WG13): the bridge-backed Harness
// implementations themselves, the ACP meta-adapter, and
// pkg/workflow/harness.go's suspend/continue slicing helpers.
type Agent struct {
	settings AgentSettings

	tools                map[string]types.Tool
	userTools            map[string]types.Tool
	stopConditions       []ai.StopCondition
	sandboxConfig        AgentSandboxConfig
	builtinToolFiltering *BuiltinToolFiltering
	permissionMode       PermissionMode
	headers              map[string]string
}

// NewAgent validates settings and constructs a HarnessAgent. Mirrors the TS
// `HarnessAgent` constructor.
func NewAgent(settings AgentSettings) (*Agent, error) {
	if settings.Harness == nil {
		return nil, errors.New("HarnessAgent: `harness` is required.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if settings.Sandbox != nil {
		// TS HarnessAgent constructor: console.warn for the deprecated
		// `sandbox` setting.
		log.Println("HarnessAgent: `Sandbox` is deprecated. Supply `SandboxSession` to CreateSession() instead.")
	}
	if err := ValidateSandboxBootstrapSettings(settings.SandboxConfig); err != nil {
		return nil, err
	}
	headers, err := normalizeAgentHeaders(settings.Headers)
	if err != nil {
		return nil, err
	}
	userTools := settings.UserTools
	if userTools == nil {
		userTools = map[string]types.Tool{}
	}
	if err := assertNoReservedQuestionTool(settings.Harness, userTools); err != nil {
		return nil, err
	}
	permissionMode := ResolvePermissionMode(settings.PermissionMode)
	// An unknown mode is refused, never passed on: adapters read the mode as
	// "not allow-all" and then "not allow-reads", so an unrecognised value
	// behaved as allow-edits (round 116). TS types the mode; Go takes a string.
	if !permissionMode.Valid() {
		return nil, NewHarnessError(fmt.Sprintf("HarnessAgent: invalid permissionMode %q; use 'allow-reads', 'allow-edits' or 'allow-all'.", string(permissionMode)), nil)
	}

	tools := make(map[string]types.Tool, len(settings.Harness.BuiltinTools())+len(userTools))
	// The map key is the tool name (TS `tools` is keyed by name); tool-call
	// parsing and spec building look tools up by Tool.Name, so keep the two in
	// step for a tool registered without (or under a different) Name.
	for name, bt := range settings.Harness.BuiltinTools() {
		t := bt.Tool
		t.Name = name
		tools[name] = t
	}
	for name, t := range userTools {
		t.Name = name
		tools[name] = t
	}

	filtering, err := ResolveToolFiltering(ResolveToolFilteringOptions{
		Harness: settings.Harness, UserTools: userTools, AllTools: tools,
		ActiveTools: settings.ActiveTools, InactiveTools: settings.InactiveTools,
	})
	if err != nil {
		return nil, err
	}

	if len(settings.Harness.BuiltinTools()) > 0 &&
		PermissionModeNeedsBuiltinSupport(permissionMode) &&
		!SupportsBuiltinToolApprovals(settings.Harness) {
		return nil, NewCapabilityUnsupportedError(
			fmt.Sprintf("Harness '%s' does not support built-in tool approval requests; use permissionMode: 'allow-all'.", settings.Harness.HarnessID()),
			settings.Harness.HarnessID(), nil,
		)
	}

	var stopConditions []ai.StopCondition
	stopConditions = append(stopConditions, settings.StopWhen...)

	return &Agent{
		settings:             settings,
		tools:                tools,
		userTools:            withToolNames(userTools),
		stopConditions:       stopConditions,
		sandboxConfig:        settings.SandboxConfig,
		builtinToolFiltering: filtering.BuiltinToolFiltering,
		permissionMode:       permissionMode,
		headers:              headers,
	}, nil
}

// preparedTurnTools is the turn's tool set after PrepareCall returned
// prepared: the harness builtins overlaid with prepared (TS
// `{...harness.builtinTools, ...userTools}`), each named by its key.
func preparedTurnTools(h Harness, prepared map[string]types.Tool) map[string]types.Tool {
	merged := make(map[string]types.Tool, len(prepared))
	for name, bt := range h.BuiltinTools() {
		merged[name] = bt.Tool
	}
	for name, t := range prepared {
		merged[name] = t
	}
	return withToolNames(merged)
}

// withToolNames returns tools with each entry's Name set to its map key (TS
// `tools` is keyed by name).
func withToolNames(tools map[string]types.Tool) map[string]types.Tool {
	out := make(map[string]types.Tool, len(tools))
	for name, t := range tools {
		t.Name = name
		out[name] = t
	}
	return out
}

// Version returns "agent-v1".
func (a *Agent) Version() string { return AgentVersion }

// ID returns the configured agent id, or "".
func (a *Agent) ID() string { return a.settings.ID }

// HarnessID returns the identifier of the harness backing this agent.
func (a *Agent) HarnessID() string { return a.settings.Harness.HarnessID() }

// HasOutput reports whether this agent parses completed turns with a
// configured output specification. Mirrors TS `HarnessAgent.hasOutput`.
func (a *Agent) HasOutput() bool { return hasOutputSpec(a.settings.Output) }

// Tools returns the merged harness-builtin + user tool set.
func (a *Agent) Tools() []types.Tool {
	out := make([]types.Tool, 0, len(a.tools))
	for _, t := range a.tools {
		out = append(out, t)
	}
	return out
}

// CreateSessionOptions is the input of Agent.CreateSession. Mirrors TS
// `HarnessAgent.createSession`'s options.
type CreateSessionOptions struct {
	// SessionID is the stable identifier for the underlying sandbox/session.
	// Generated when empty.
	SessionID string
	// ResumeFrom is the payload from a prior Detach/Stop. Mutually exclusive
	// with ContinueFrom.
	ResumeFrom *ResumeSessionState
	// ContinueFrom is the payload from a prior SuspendTurn. Mutually
	// exclusive with ResumeFrom.
	ContinueFrom *ContinueTurnState
	// ToolsContext rebinds host-only tool context for an unfinished turn
	// resumed with ContinueFrom (directly or nested in ResumeFrom). Only
	// valid together with one of those.
	ToolsContext map[string]interface{}
	// RuntimeContext rebinds host-only runtime context for an unfinished
	// turn resumed with ContinueFrom (directly or nested in ResumeFrom).
	// Runtime context is not serialized into lifecycle state. Mirrors TS
	// `HarnessAgent.createSession`'s `options.runtimeContext`.
	RuntimeContext interface{}
	// SandboxSession is a caller-owned sandbox session. When set, the caller
	// retains ownership of its lifecycle; Agent.Sandbox is not consulted.
	SandboxSession providerutils.SandboxSession
	// SandboxCreator creates a caller-owned sandbox session when it is
	// needed: for a harness without a bootstrap recipe, on the first file,
	// exec or spawn operation; otherwise in CreateSession. Mutually exclusive
	// with SandboxSession. Mirrors TS `sandboxSession:
	// HarnessAgentSandboxCreator` (TS 8a20b57d41).
	SandboxCreator *SandboxCreator
}

// CreateSession starts a fresh session, or resumes one from state previously
// returned by AgentSession.Detach/.Stop or .SuspendTurn. The returned
// AgentSession must be passed as AgentGenerateOptions.HarnessSession to
// subsequent Generate/Stream/ContinueGenerate/ContinueStream calls, and ended
// with Detach, Stop, or Destroy. Mirrors TS `HarnessAgent.createSession`.
func (a *Agent) CreateSession(ctx context.Context, opts CreateSessionOptions) (*AgentSession, error) {
	if opts.ResumeFrom != nil && opts.ContinueFrom != nil {
		return nil, errors.New("HarnessAgent.CreateSession: pass either ResumeFrom or ContinueFrom, not both.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	sessionID := opts.SessionID
	if sessionID == "" {
		sessionID = newID()
	}
	// The sandbox and the session work dir are named after the session, so
	// they must see the generated id too (TS passes the same `sessionId`).
	opts.SessionID = sessionID

	var validatedResumeFrom *ResumeSessionState
	if opts.ResumeFrom != nil {
		if err := validateLifecycleStateData(a.settings.Harness, opts.ResumeFrom); err != nil {
			return nil, err
		}
		validatedResumeFrom = opts.ResumeFrom
	}
	var validatedContinueFrom *ContinueTurnState
	if opts.ContinueFrom != nil {
		if err := validateLifecycleStateData(a.settings.Harness, opts.ContinueFrom); err != nil {
			return nil, err
		}
		validatedContinueFrom = opts.ContinueFrom
	}
	effectiveContinueFrom := validatedContinueFrom
	if effectiveContinueFrom == nil && validatedResumeFrom != nil {
		effectiveContinueFrom = validatedResumeFrom.ContinueFrom
	}
	if opts.ToolsContext != nil && effectiveContinueFrom == nil {
		return nil, errors.New("HarnessAgent.CreateSession: `ToolsContext` can only rebind an unfinished turn from ContinueFrom or ResumeFrom.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	isResumedSession := validatedResumeFrom != nil || effectiveContinueFrom != nil
	if opts.SandboxSession != nil && opts.SandboxCreator != nil {
		return nil, errors.New("HarnessAgent.CreateSession: pass either SandboxSession or SandboxCreator, not both.") //nolint:staticcheck // Go-only option conflict, phrased like the TS option errors
	}
	if opts.SandboxCreator != nil && opts.SandboxCreator.CreateSandboxSession == nil {
		return nil, errors.New("HarnessAgent.CreateSession: SandboxCreator.CreateSandboxSession is required.") //nolint:staticcheck // Go-only option check, phrased like the TS option errors
	}

	ownsSandboxLifecycle := opts.SandboxSession == nil && opts.SandboxCreator == nil
	sandboxSession, sessionWorkDir, recipe, err := a.acquireSandboxSession(ctx, opts, isResumedSession)
	if err != nil {
		return nil, err
	}
	// setupSandboxSession runs sandboxConfig.OnBootstrap (skipped when its
	// marker exists), creates the session work directory and runs
	// sandboxConfig.OnSession. Mirrors TS `setupSandboxSession`.
	setupSandboxSession := func(ctx context.Context, session providerutils.SandboxSession) error {
		restricted := GetRestrictedSandboxSession(session)
		if err := RunSandboxBootstrap(ctx, RunSandboxBootstrapOptions{
			Session: restricted, WorkDir: a.sandboxConfig.WorkDir,
			OnBootstrap: a.sandboxConfig.OnBootstrap, BootstrapHash: a.sandboxConfig.BootstrapHash,
			SkipOnBootstrapIfMarked: true,
		}); err != nil {
			return err
		}
		if err := EnsureSandboxDirectory(ctx, session, sessionWorkDir); err != nil {
			return err
		}
		if a.sandboxConfig.OnSession != nil {
			return a.sandboxConfig.OnSession(ctx, SandboxSessionContext{Session: restricted, SessionWorkDir: sessionWorkDir})
		}
		return nil
	}
	// The session handed to the adapter and the host tools. A harness with a
	// bootstrap recipe gets the sandbox set up before it starts. Without a
	// recipe the setup (and, for a SandboxCreator, the sandbox creation)
	// waits for the first file, exec or spawn operation (TS 8a20b57d41).
	var adapterSandboxSession providerutils.SandboxSession
	switch {
	case opts.SandboxCreator != nil && recipe == nil:
		adapterSandboxSession = deferSandboxSession(opts.SandboxCreator.DefaultWorkingDirectory, opts.SandboxCreator.CreateSandboxSession, setupSandboxSession)
		sandboxSession = adapterSandboxSession
	case recipe != nil:
		if err := setupSandboxSession(ctx, sandboxSession); err != nil {
			a.cleanupAfterStartFailure(ctx, sandboxSession, ownsSandboxLifecycle)
			return nil, err
		}
		adapterSandboxSession = sandboxSession
	default:
		original := sandboxSession
		adapterSandboxSession = deferSandboxSetup(original, func(ctx context.Context) error { return setupSandboxSession(ctx, original) })
	}

	startOpts := StartOptions{
		Headers: a.headers, SessionID: sessionID, ResumeFrom: validatedResumeFrom, ContinueFrom: effectiveContinueFrom,
		PermissionMode: a.permissionMode, BuiltinToolFiltering: a.builtinToolFiltering,
		SandboxSession: adapterSandboxSession, SessionWorkDir: sessionWorkDir,
		Observability: buildObservability(a.settings),
	}
	underlying, err := a.settings.Harness.DoStart(ctx, startOpts)
	if err != nil {
		a.cleanupAfterStartFailure(ctx, sandboxSession, ownsSandboxLifecycle)
		return nil, err
	}

	var pendingApprovals []PendingToolApproval
	var pendingResults []PendingToolResult
	var turnSettings *TurnSettings
	turnState := TurnStateIdle
	if effectiveContinueFrom != nil {
		pendingApprovals = effectiveContinueFrom.PendingToolApprovals
		pendingResults = effectiveContinueFrom.PendingToolResults
		turnSettings = effectiveContinueFrom.TurnSettings
		switch {
		case len(pendingApprovals) > 0:
			turnState = TurnStateAwaitingApproval
		case len(pendingResults) > 0:
			turnState = TurnStateAwaitingResult
		default:
			turnState = TurnStateSuspended
		}
	}

	return newAgentSession(AgentSessionOptions{
		SessionID: sessionID, Harness: a.settings.Harness, Underlying: underlying,
		SandboxSession: adapterSandboxSession, OwnsSandboxLifecycle: ownsSandboxLifecycle,
		SessionWorkDir: sessionWorkDir, ToolApproval: a.settings.ToolApproval,
		PendingToolApprovals: pendingApprovals, PendingToolResults: pendingResults,
		TurnSettings: turnSettings, ResumedToolsContext: opts.ToolsContext, ResumedRuntimeContext: opts.RuntimeContext, TurnState: turnState,
	}), nil
}

// acquireSandboxSession resolves the concrete sandbox session (caller-owned,
// created by a SandboxCreator, resumed, or freshly created), applies the
// harness's own bootstrap recipe and returns that recipe. It does not run
// the session setup (sandboxConfig.OnBootstrap, the work directory,
// OnSession); CreateSession does, now or on first use. With a SandboxCreator
// and no recipe the returned session is nil: CreateSession defers it.
func (a *Agent) acquireSandboxSession(ctx context.Context, opts CreateSessionOptions, isResumedSession bool) (providerutils.SandboxSession, string, *Bootstrap, error) {
	harness := a.settings.Harness

	if opts.SandboxSession != nil || opts.SandboxCreator != nil {
		var defaultWD string
		if opts.SandboxCreator != nil {
			defaultWD = opts.SandboxCreator.DefaultWorkingDirectory
		} else {
			var err error
			if defaultWD, err = ResolveSandboxDefaultWorkingDirectory(ctx, opts.SandboxSession); err != nil {
				return nil, "", nil, err
			}
		}
		sessionWorkDir := ResolveSessionWorkDir(defaultWD, harness.HarnessID(), opts.SessionID, a.sandboxConfig.WorkDir)
		recipe, err := GetBootstrap(ctx, harness)
		if err != nil {
			return nil, "", nil, err
		}
		session := opts.SandboxSession
		if opts.SandboxCreator != nil {
			if recipe == nil {
				return nil, sessionWorkDir, nil, nil
			}
			if session, err = opts.SandboxCreator.CreateSandboxSession(ctx); err != nil {
				return nil, "", nil, err
			}
		}
		if recipe != nil {
			restricted := GetRestrictedSandboxSession(session)
			identity := HashHarnessBootstrap(*recipe)
			home, err := ResolveSandboxHomeDir(ctx, restricted)
			if err != nil {
				return nil, "", nil, err
			}
			if err := ApplyBootstrapRecipe(ctx, restricted, *recipe, identity, StateDirectoryPath(home)); err != nil {
				return nil, "", nil, err
			}
		}
		return session, sessionWorkDir, recipe, nil
	}

	if a.settings.Sandbox == nil {
		return nil, "", nil, errors.New("HarnessAgent.CreateSession: configure `Sandbox` on the agent or pass `SandboxSession`.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	recipe, err := GetBootstrap(ctx, harness)
	if err != nil {
		return nil, "", nil, err
	}

	if isResumedSession {
		resumer, ok := a.settings.Sandbox.(SandboxSessionResumer)
		if !ok {
			return nil, "", nil, NewCapabilityUnsupportedError(
				fmt.Sprintf("Sandbox provider '%s' does not support resume.", a.settings.Sandbox.ProviderID()),
				harness.HarnessID(), nil)
		}
		resumed, err := resumer.ResumeSession(ctx, opts.SessionID)
		if err != nil {
			return nil, "", nil, err
		}
		sessionWorkDir := ResolveSessionWorkDir(resumed.DefaultWorkingDirectory(), harness.HarnessID(), opts.SessionID, a.sandboxConfig.WorkDir)
		if recipe != nil {
			identity := HashHarnessBootstrap(*recipe)
			home, err := ResolveSandboxHomeDir(ctx, resumed)
			if err == nil {
				err = ApplyBootstrapRecipe(ctx, resumed.Restricted(), *recipe, identity, StateDirectoryPath(home))
			}
			if err != nil {
				// The agent owns this sandbox: do not leak it when the
				// bootstrap fails (TS cleanupAfterStartFailure).
				a.cleanupAfterStartFailure(ctx, resumed, true)
				return nil, "", nil, err
			}
		}
		return resumed, sessionWorkDir, recipe, nil
	}

	plan, err := CreateSandboxBootstrapPlan(recipe, a.sandboxConfig)
	if err != nil {
		return nil, "", nil, err
	}
	created, err := a.settings.Sandbox.CreateSession(ctx, CreateSandboxSessionOptions{
		SessionID: opts.SessionID, Identity: plan.Identity, OnFirstCreate: plan.OnFirstCreate,
	})
	if err != nil {
		return nil, "", nil, err
	}
	sessionWorkDir := ResolveSessionWorkDir(created.DefaultWorkingDirectory(), harness.HarnessID(), opts.SessionID, plan.WorkDir)
	if plan.Recipe != nil && plan.RecipeIdentity != "" {
		home, err := ResolveSandboxHomeDir(ctx, created)
		if err == nil {
			err = ApplyBootstrapRecipe(ctx, created.Restricted(), *plan.Recipe, plan.RecipeIdentity, StateDirectoryPath(home))
		}
		if err != nil {
			a.cleanupAfterStartFailure(ctx, created, true)
			return nil, "", nil, err
		}
	}
	return created, sessionWorkDir, recipe, nil
}

func (a *Agent) cleanupAfterStartFailure(ctx context.Context, sandboxSession providerutils.SandboxSession, ownsSandboxLifecycle bool) {
	if !ownsSandboxLifecycle {
		return
	}
	stopSandbox(context.WithoutCancel(ctx), sandboxSession)
}

func validateLifecycleStateData(h Harness, state LifecycleState) error {
	var data []byte
	var nested *ContinueTurnState
	switch s := state.(type) {
	case *ResumeSessionState:
		if err := s.Validate(); err != nil {
			return err
		}
		if s.HarnessID != h.HarnessID() {
			return NewHarnessError(fmt.Sprintf("Lifecycle state was produced by harness '%s' but this agent uses '%s'.", s.HarnessID, h.HarnessID()), nil)
		}
		data, nested = s.Data, s.ContinueFrom
	case *ContinueTurnState:
		if err := s.Validate(); err != nil {
			return err
		}
		if s.HarnessID != h.HarnessID() {
			return NewHarnessError(fmt.Sprintf("Lifecycle state was produced by harness '%s' but this agent uses '%s'.", s.HarnessID, h.HarnessID()), nil)
		}
		data = s.Data
	}
	if v, ok := h.(LifecycleStateValidator); ok {
		if err := v.ValidateLifecycleStateData(data); err != nil {
			// Mirrors TS: a schema failure is reported as a HarnessError.
			return NewHarnessError(fmt.Sprintf("Lifecycle state failed schema validation for harness '%s': %s", h.HarnessID(), err.Error()), err)
		}
	}
	// TS validates a resume-session's nested `continueFrom` recursively
	// (type, harness id and adapter data schema).
	if nested != nil {
		return validateLifecycleStateData(h, nested)
	}
	return nil
}

func (a *Agent) sessionFromOptions(opts agent.AgentGenerateOptions) (*AgentSession, error) {
	session, ok := opts.HarnessSession.(*AgentSession)
	if !ok || session == nil {
		return nil, errors.New("HarnessAgent: AgentGenerateOptions.HarnessSession must be a *harness.AgentSession created via Agent.CreateSession.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	return session, nil
}

// Generate runs one fresh prompt turn to completion and returns the buffered
// result. Requires opts.HarnessSession (a *AgentSession from CreateSession)
// with no unfinished turn. Mirrors TS `HarnessAgent.generate`.
func (a *Agent) Generate(ctx context.Context, opts agent.AgentGenerateOptions) (*ai.GenerateTextResult, error) {
	session, err := a.sessionFromOptions(opts)
	if err != nil {
		return nil, err
	}
	mode, approvals, results, err := resolveTurnMode(opts)
	if err != nil {
		return nil, err
	}
	result, err := a.startTurn(ctx, session, opts, mode, approvals, results)
	if err != nil {
		return nil, err
	}
	if err := result.Err(); err != nil {
		return nil, err
	}
	return streamResultToGenerateResult(result), nil
}

// resolveTurnMode mirrors TS `HarnessAgent.generate`/`stream`: a trailing
// `tool` message carrying approval responses or tool results continues the
// session's unfinished turn instead of starting a new prompt.
func resolveTurnMode(opts agent.AgentGenerateOptions) (mode string, approvals []types.ToolApprovalResponseContent, results []types.ToolResultContent, err error) {
	if opts.Prompt != "" || len(opts.Messages) == 0 {
		return "prompt", nil, nil, nil
	}
	approvals, err = CollectToolApprovalContinuations(opts.Messages)
	if err != nil {
		return "", nil, nil, err
	}
	results = CollectToolResultContinuations(opts.Messages)
	if len(approvals) > 0 || len(results) > 0 {
		return "continue", approvals, results, nil
	}
	return "prompt", nil, nil, nil
}

// Stream runs one fresh prompt turn and returns the streaming result.
// Requires opts.HarnessSession with no unfinished turn. Mirrors TS
// `HarnessAgent.stream`.
func (a *Agent) Stream(ctx context.Context, opts agent.AgentStreamOptions) (*ai.StreamTextResult, error) {
	session, err := a.sessionFromOptions(opts.AgentGenerateOptions)
	if err != nil {
		return nil, err
	}
	mode, approvals, results, err := resolveTurnMode(opts.AgentGenerateOptions)
	if err != nil {
		return nil, err
	}
	return a.startTurn(ctx, session, opts.AgentGenerateOptions, mode, approvals, results)
}

// ContinueGenerate resumes a paused turn (awaiting an approval, a tool
// result, or explicitly suspended) to completion and returns the buffered
// result. toolApprovalContinuations/toolResultContinuations are typically
// produced by CollectToolApprovalContinuations/CollectToolResultContinuations
// over the caller's UI messages. Mirrors TS `HarnessAgent.continueGenerate`.
func (a *Agent) ContinueGenerate(ctx context.Context, opts agent.AgentGenerateOptions, toolApprovalContinuations []types.ToolApprovalResponseContent, toolResultContinuations []types.ToolResultContent) (*ai.GenerateTextResult, error) {
	session, err := a.sessionFromOptions(opts)
	if err != nil {
		return nil, err
	}
	result, err := a.startTurn(ctx, session, opts, "continue", toolApprovalContinuations, toolResultContinuations)
	if err != nil {
		return nil, err
	}
	if err := result.Err(); err != nil {
		return nil, err
	}
	return streamResultToGenerateResult(result), nil
}

// ContinueStream resumes a paused turn and returns the streaming result.
// Mirrors TS `HarnessAgent.continueStream`.
func (a *Agent) ContinueStream(ctx context.Context, opts agent.AgentStreamOptions, toolApprovalContinuations []types.ToolApprovalResponseContent, toolResultContinuations []types.ToolResultContent) (*ai.StreamTextResult, error) {
	session, err := a.sessionFromOptions(opts.AgentGenerateOptions)
	if err != nil {
		return nil, err
	}
	return a.startTurn(ctx, session, opts.AgentGenerateOptions, "continue", toolApprovalContinuations, toolResultContinuations)
}

// ExperimentalSteer submits an additional user message to session's active
// (running) turn, if the harness adapter supports it. Mirrors TS
// `HarnessAgent.experimental_steer`. See AgentSession.ExperimentalSteerTurn.
func (a *Agent) ExperimentalSteer(ctx context.Context, session *AgentSession, text string) error {
	return session.ExperimentalSteerTurn(ctx, text)
}

func (a *Agent) startTurn(ctx context.Context, session *AgentSession, opts agent.AgentGenerateOptions, mode string, toolApprovalContinuations []types.ToolApprovalResponseContent, toolResultContinuations []types.ToolResultContent) (*ai.StreamTextResult, error) {
	// No early idle/continuable check here: the guard against a turn already
	// in flight is performed atomically with the state transition in
	// session.startTrackedTurn below, immediately before runPrompt is
	// invoked. Checking here instead (before PrepareCall/tool-filtering,
	// which can take non-zero time and does not hold session.mu) would leave
	// a TOCTOU window in which two concurrent callers on the same session
	// could both observe an idle/continuable turnState and both proceed to
	// start a turn. See session.startTrackedTurn's doc comment and TS
	// `HarnessAgentSession.promptTurn`/`continueTurn`, which likewise call
	// requirePromptableTurn/requireContinuableTurn only immediately before
	// startTrackedTurn (after any async prepareCall work has already
	// resolved), not before it.

	model := a.settings.Model
	// instructionsRaw carries either a string or a *types.Message (system
	// message) through PrepareCall exactly as TS does, extracted to a plain
	// string only once, below, after PrepareCall has had a chance to replace
	// it (TS 4d1bf28: `HarnessAgentSettings.instructions: string |
	// SystemModelMessage`).
	var instructionsRaw = a.settings.Instructions
	// A continuation runs with the agent's own settings (TS
	// `_prepareContinueTurnInput` / `continueGenerate` read `this.settings`
	// only), so the per-call overrides below apply to fresh prompts alone.
	toolsContext := a.settings.ToolsContext
	if opts.ToolsContext != nil && mode != "continue" {
		toolsContext = opts.ToolsContext
	}
	// RuntimeContext mirrors TS `this.settings.runtimeContext ?? {}`
	// (HarnessAgent.generate/stream/continueGenerate/continueStream): the
	// agent-level default, overridden by a per-call value when the caller
	// supplies one.
	runtimeContext := a.settings.RuntimeContext
	if opts.RuntimeContext != nil && mode != "continue" {
		runtimeContext = opts.RuntimeContext
	}
	skills := a.settings.Skills
	tools := a.tools

	// TS _preparePromptTurnInput: the custom options are validated (and
	// replaced by the validated value) before anything else of a prompt
	// turn is prepared.
	callOptions := opts.CallOptions
	if mode != "continue" {
		var err error
		if callOptions, err = validateHarnessCallOptions(a.settings.CallOptionsSchema, callOptions); err != nil {
			return nil, err
		}
	}

	var prompt Prompt
	if mode != "continue" {
		var err error
		if prompt, err = resolvePromptTurnInput(opts); err != nil {
			return nil, err
		}
	}
	if opts.Instructions != nil && mode != "continue" {
		instructionsRaw = *opts.Instructions
	}

	// PrepareCall (TS 14d4fc0/8961fde/7608210) derives the turn-scoped
	// model/skills/instructions/tools/prompt from the caller's custom
	// CallOptions. Its result is authoritative over both the agent-level
	// defaults above and the per-call Instructions/ToolsContext already
	// applied, matching TS's "prepared values are frozen for the lifetime of
	// the turn" contract.
	// A continuation runs with the agent's own settings (no prepareCall), like
	// TS `_prepareContinueTurnInput`.
	if a.settings.PrepareCall != nil && mode != "continue" {
		prepared, err := a.settings.PrepareCall(ctx, PrepareCallOptions{
			CallOptions: callOptions, Prompt: prompt, Model: model,
			Skills: skills, Instructions: instructionsRaw, Tools: maps.Clone(a.userTools), ToolsContext: toolsContext,
			RuntimeContext: runtimeContext,
		})
		if err != nil {
			return nil, err
		}
		if prepared.Model != "" {
			model = prepared.Model
		}
		if prepared.Skills != nil {
			skills = prepared.Skills
		}
		if prepared.HasInstructions {
			instructionsRaw = prepared.Instructions
		}
		if prepared.Tools != nil {
			// TS _prepareTurnSettings re-asserts the reserved name on the
			// tools prepareCall returned.
			if err := assertNoReservedQuestionTool(a.settings.Harness, prepared.Tools); err != nil {
				return nil, err
			}
			// TS _prepareTurnSettings: `{...harness.builtinTools,
			// ...preparedTools}`, so the harness builtins stay available
			// when PrepareCall returns only user tools.
			tools = preparedTurnTools(a.settings.Harness, prepared.Tools)
		}
		if prepared.ToolsContext != nil {
			toolsContext = prepared.ToolsContext
		}
		if prepared.HasRuntimeContext {
			runtimeContext = prepared.RuntimeContext
		}
		if prepared.Prompt.Message != nil {
			one := []types.Message{*prepared.Prompt.Message}
			ap, aerr := CollectToolApprovalContinuations(one)
			if aerr != nil {
				return nil, aerr
			}
			if len(ap) > 0 || len(CollectToolResultContinuations(one)) > 0 {
				return nil, errors.New("HarnessAgent.PrepareCall must return a fresh user prompt, not a tool continuation.") //nolint:staticcheck // matches TS SDK's exact error text
			}
		}
		if prepared.Prompt.Text != "" || prepared.Prompt.Message != nil {
			prompt = prepared.Prompt
		}
	}

	// Extracted once, after PrepareCall has had its say, exactly like TS
	// `_prepareTurnSettings` — every harness-v1 adapter only understands a
	// plain instructions string.
	instructions, err := instructionsText(instructionsRaw)
	if err != nil {
		return nil, err
	}

	// Re-resolve the active *user* tool set for this turn — mirrors TS
	// `_prepareTurnSettings`'s fresh `resolveHarnessAgentToolFiltering` call
	// on every turn (TS 7859cea), applied against whatever PrepareCall may
	// have replaced Tools with. Settings.ActiveTools/InactiveTools are fixed
	// for the agent's lifetime (unlike model/skills/instructions/tools,
	// PrepareCall cannot override them — matches TS, which always reads
	// `this.settings.activeTools`/`inactiveTools` here, never a per-call
	// value). This must NOT be skipped/cached from NewAgent time: NewAgent
	// only used ResolveToolFiltering to validate eagerly and to derive the
	// (turn-invariant) BuiltinToolFiltering — its ActiveUserTools result was
	// deliberately discarded there, exactly as TS's constructor discards
	// `toolFiltering.activeUserTools` too.
	builtinNames := a.settings.Harness.BuiltinTools()
	userTools := make(map[string]types.Tool, len(tools))
	for name, t := range tools {
		if _, isBuiltin := builtinNames[name]; !isBuiltin {
			userTools[name] = t
		}
	}
	toolFiltering, err := ResolveToolFiltering(ResolveToolFilteringOptions{
		Harness: a.settings.Harness, UserTools: userTools, AllTools: tools,
		ActiveTools: a.settings.ActiveTools, InactiveTools: a.settings.InactiveTools,
	})
	if err != nil {
		return nil, err
	}
	activeTools := toolFiltering.ActiveUserTools

	toolSandbox := GetRestrictedSandboxSession(session.sandboxSession)
	var toolSpecs []ToolSpec
	if mode != "continue" || session.needsContinuationToolSpecs() {
		descriptionContext := toolsContext
		if mode == "continue" && session.resumedToolsContext != nil {
			descriptionContext = session.resumedToolsContext
		}
		// Wire-format projection of *active user* tools only: harness builtins
		// are executed by the runtime and the adapter already knows about them
		// (never re-declared over the wire), and inactive user tools are
		// excluded too — mirrors TS `_toToolSpecs`.
		toolSpecs = make([]ToolSpec, 0, len(activeTools))
		for name, t := range activeTools {
			toolSpecs = append(toolSpecs, ToolSpec{Name: name, Description: t.Description, InputSchema: toolSpecInputSchema(t)})
		}
		// Go map iteration is random, while TS follows tool definition order.
		// The specs feed order-sensitive consumers (Codex's turn-configuration
		// fingerprint, ACP's lossy-rerun tool-catalog check), so a stable order
		// keeps a resumed turn from looking like a changed tool catalog.
		sort.Slice(toolSpecs, func(i, j int) bool { return toolSpecs[i].Name < toolSpecs[j].Name })

		for i := range toolSpecs {
			name := toolSpecs[i].Name
			if describe := activeTools[name].DescriptionFunc; describe != nil {
				toolSpecs[i].Description = describe(ctx, types.ToolDescriptionOptions{
					Context: descriptionContext[name], ExperimentalSandbox: toolSandbox,
				})
			}
		}
	}

	// Resolve the turn's settings. A fresh prompt persists them on the
	// session; a continuation reuses the unfinished turn's (rebuilding them
	// from persisted state for a resumed session). Mirrors TS
	// `promptTurn`/`continueTurn` + `resolveActiveTurnSettings`.
	cur := &activeTurnSettings{
		persisted:      TurnSettings{Model: model, Skills: skills, Instructions: instructions, Tools: toolSpecs},
		tools:          tools,
		toolsContext:   toolsContext,
		runtimeContext: runtimeContext,
		activeTools:    activeTools, builtinToolFiltering: a.builtinToolFiltering,
	}

	// Resolved fresh for every turn (TS `_resolveResponseFormat`, called from
	// both the fresh-prompt and continue paths) rather than cached at
	// NewAgent time, matching how instructions/tools/etc are re-derived per
	// turn above.
	responseFormat, err := resolveOutputResponseFormat(ctx, a.settings.Output)
	if err != nil {
		// TS awaits `output.responseFormat` and lets its error through.
		return nil, err
	}

	turnID, active, err := session.startTrackedTurn(mode, cur)
	if err != nil {
		return nil, err
	}
	pendingApprovals, pendingResults, _ := session.snapshotPendingState()
	model, skills, instructions = active.persisted.Model, active.persisted.Skills, active.persisted.Instructions
	tools, toolsContext, runtimeContext = active.tools, active.toolsContext, active.runtimeContext
	activeTools, toolSpecs = active.activeTools, active.persisted.Tools

	out := runPrompt(ctx, runPromptInput{
		Harness: a.settings.Harness, Session: session.underlying,
		Mode: mode, Prompt: prompt,
		Model: model, Skills: skills, Instructions: instructions,
		Tools: tools, ToolsContext: toolsContext, ActiveTools: activeTools, ToolSpecs: toolSpecs,
		BuiltinToolFiltering: active.builtinToolFiltering,
		SandboxSession:       toolSandbox, SessionWorkDir: session.sessionWorkDir,
		ResponseFormat: responseFormat, Output: a.settings.Output, Telemetry: a.settings.Telemetry,
		Callbacks: a.turnCallbacks(opts, mode), StopConditions: a.stopConditions, ToolApproval: a.settings.ToolApproval, ToolApprovalReasons: a.settings.ToolApprovalReasons,
		PendingToolApprovals: pendingApprovals, PendingToolResults: pendingResults,
		ToolApprovalContinuations: toolApprovalContinuations, ToolResultContinuations: toolResultContinuations,
		OnPendingToolApproval: session.recordPendingApproval,
		OnToolApprovalSettled: session.settleApproval,
		OnPendingToolResult:   session.recordPendingResult,
		OnToolResultSettled:   session.settleResult,
		// OnPromptControlAvailable hands the turn's PromptControl to the
		// session (turnID-scoped) as soon as DoPromptTurn/DoContinueTurn
		// returns it, so ExperimentalSteer can reach it while the turn is
		// still running. Mirrors TS AgentSession's `setPromptControl` call
		// site in its own doPromptTurn/doContinueTurn wrappers.
		OnPromptControlAvailable: func(control PromptControl) { session.setActivePromptControl(turnID, control) },
		// OnTurnFinished/OnTurnFailed are called synchronously by the turn
		// driver's own goroutine before it signals Done (see run_prompt.go),
		// so the session's turn state is always settled by the time a
		// caller observes the turn ending — via Generate/ContinueGenerate
		// returning, or via <-out.Done for a Stream/ContinueStream caller
		// that wants to know when it is safe to start another turn. A turn
		// that *pauses* (an approval or a client tool result is needed)
		// calls neither: session.recordPendingApproval/recordPendingResult
		// already transitioned the turn to awaiting-approval/
		// awaiting-tool-result at the moment the pause was discovered.
		IsTurnSuspending: func() bool { return session.isTurnSuspending(turnID) },
		OnTurnFinished:   func() { session.finishTrackedTurn(turnID) },
		OnTurnFailed:     func() { session.finishTrackedTurn(turnID) },
		// OnStopConditionMet suspends the underlying harness session's turn
		// in place when StopWhen stops the result early, so it stays
		// resumable via ContinueGenerate/ContinueStream instead of being
		// discarded. See run_prompt.go's suspendOrFinishNow and
		// session.go's captureStopConditionBoundary.
		OnStopConditionMet: func(ctx context.Context) (*ContinueTurnState, error) {
			return session.captureStopConditionBoundary(ctx, turnID)
		},
		RuntimeContext: runtimeContext,
	})

	session.setActivePromptDone(turnID, out.Done)
	return out.Result, nil
}

// turnCallbacks merges the agent's lifecycle callbacks with the call's own
// (both run, settings first), for a fresh prompt. A continuation uses the
// settings alone, and the language-model-call callbacks are settings-only.
// Mirrors TS `_resolveLifecycleCallbacks`, whose merged pairs are
// `onStart`/`experimental_onStart`, `onStepStart`/`experimental_onStepStart`,
// `onToolExecutionStart`/`experimental_onToolCallStart`,
// `onToolExecutionEnd`/`experimental_onToolCallFinish`, `onStepEnd`/
// `onStepFinish` and `onEnd`/`onFinish`.
func (a *Agent) turnCallbacks(opts agent.AgentGenerateOptions, mode string) Callbacks {
	c := a.settings.Callbacks
	if mode == "continue" {
		return c
	}
	c.OnStart = mergeCallbacks(c.OnStart, opts.OnStart)
	c.OnStepStart = mergeCallbacks(c.OnStepStart, opts.OnStepStart)
	c.OnToolExecutionStart = mergeCallbacks(c.OnToolExecutionStart, firstCallback(opts.OnToolExecutionStart, opts.OnToolCallStart)) //nolint:staticcheck // the call's deprecated alias still applies
	c.OnToolExecutionEnd = mergeCallbacks(c.OnToolExecutionEnd, firstCallback(opts.OnToolExecutionEnd, opts.OnToolCallFinish))      //nolint:staticcheck // the call's deprecated alias still applies
	c.OnStepEnd = mergeCallbacks(c.OnStepEnd, firstCallback(opts.OnStepEnd, opts.OnStepFinish))                                     //nolint:staticcheck // the call's deprecated alias still applies
	c.OnEnd = mergeCallbacks(c.OnEnd, firstCallback(opts.OnEnd, opts.OnFinish))                                                     //nolint:staticcheck // the call's deprecated alias still applies
	return c
}

// reportCallbackPanic logs a lifecycle callback panic that was recovered (the
// turn goes on, as TS allSettled).
func reportCallbackPanic(r interface{}) {
	LogBridgeError(LogBridgeErrorOptions{Write: turnErrorWrite, HarnessID: "harness", Context: "a lifecycle callback panicked", Error: cycleguard.Errorf("%v", r)})
}

// firstCallback is TS `a ?? b`.
func firstCallback[E any](a, b func(context.Context, E)) func(context.Context, E) {
	if a != nil {
		return a
	}
	return b
}

// mergeCallbacks runs every non-nil callback in order; a panic in one does not
// stop the others (TS `mergeCallbacks` awaits them with `Promise.allSettled`).
func mergeCallbacks[E any](callbacks ...func(context.Context, E)) func(context.Context, E) {
	var live []func(context.Context, E)
	for _, cb := range callbacks {
		if cb != nil {
			live = append(live, safeCallback(cb, reportCallbackPanic))
		}
	}
	switch len(live) {
	case 0:
		return nil
	case 1:
		return live[0]
	}
	return func(ctx context.Context, e E) {
		for _, cb := range live {
			cb(ctx, e)
		}
	}
}

// resolvePromptTurnInput reduces the call's input to the single user message
// the harness runs for this turn: the harness session owns prior-turn state,
// so earlier messages are never replayed. A message list collapses to its last
// `user` entry. Mirrors TS `_resolvePromptTurnInput`.
func resolvePromptTurnInput(opts agent.AgentGenerateOptions) (Prompt, error) {
	if opts.Prompt != "" {
		return TextPrompt(opts.Prompt), nil
	}
	for i := len(opts.Messages) - 1; i >= 0; i-- {
		if opts.Messages[i].Role == types.RoleUser {
			m := opts.Messages[i]
			return Prompt{Message: &m}, nil
		}
	}
	// TS `Array.isArray(messages)`: a non-nil empty list is a message list
	// without a user entry.
	if opts.Messages != nil {
		return Prompt{}, errors.New("HarnessAgent: messages must contain at least one `role: \"user\"` entry.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	return Prompt{}, errors.New("HarnessAgent: either `prompt` or `messages` is required.") //nolint:staticcheck // matches TS SDK's exact error text
}

// Execute runs a single prompt to completion against an ephemeral session
// (created via CreateSession and destroyed afterward) and returns the
// convenience agent.AgentResult shape. Requires a.settings.Sandbox to be
// configured (there is no caller-provided sandbox session to reuse in this
// call shape). Prefer CreateSession + Generate/Stream (and
// ContinueGenerate/ContinueStream) directly for multi-turn use, where the
// session — and the sandbox it holds open — is reused across calls. Mirrors
// TS's underlying `Agent.execute` used by callers that don't need multi-turn
// harness session management.
func (a *Agent) Execute(ctx context.Context, prompt string) (*agent.AgentResult, error) {
	return a.ExecuteWithMessages(ctx, []types.Message{{
		Role:    types.RoleUser,
		Content: []types.ContentPart{types.TextContent{Text: prompt}},
	}})
}

// ExecuteWithMessages is Execute with a message history as input.
func (a *Agent) ExecuteWithMessages(ctx context.Context, messages []types.Message) (*agent.AgentResult, error) {
	session, err := a.CreateSession(ctx, CreateSessionOptions{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = session.Destroy(context.WithoutCancel(ctx)) }()

	result, err := a.Generate(ctx, agent.AgentGenerateOptions{Messages: messages, HarnessSession: session})
	if err != nil {
		return nil, err
	}
	return &agent.AgentResult{
		Text: result.Text, Output: result.Output, Steps: result.Steps, ToolResults: result.ToolResults,
		FinishReason: result.FinishReason, StopReason: result.StopReason,
		// streamResultToGenerateResult sets Usage and its deprecated alias
		// TotalUsage to the same turn total (across all steps, or the
		// bridge's own total when it reports one).
		Usage:    result.TotalUsage, //nolint:staticcheck
		Warnings: result.Warnings,
	}, nil
}

// streamResultToGenerateResult drains a completed *ai.StreamTextResult into
// the buffered *ai.GenerateTextResult shape Agent.Generate/.ContinueGenerate
// return, matching how TS's `HarnessGenerateTextResult` derives every field
// from the finished stream's `steps`.
func streamResultToGenerateResult(r *ai.StreamTextResult) *ai.GenerateTextResult {
	steps := r.Steps()
	var finalStep types.StepResult
	if len(steps) > 0 {
		finalStep = steps[len(steps)-1]
	}
	return &ai.GenerateTextResult{
		Content: r.Content(),
		Text:    r.Text(),
		Output:  r.Output(),
		// Reasoning/ReasoningText are deprecated aliases of
		// FinalStep.Reasoning/FinalStep.ReasoningText, set here for callers
		// still reading the old top-level fields (mirrors generate.go's own
		// GenerateTextResult population).
		Reasoning:          finalStep.Reasoning,     //nolint:staticcheck
		ReasoningText:      finalStep.ReasoningText, //nolint:staticcheck
		ToolCalls:          r.ToolCalls(),
		StaticToolCalls:    r.StaticToolCalls(),
		DynamicToolCalls:   r.DynamicToolCalls(),
		ToolResults:        r.ToolResults(),
		StaticToolResults:  r.StaticToolResults(),
		DynamicToolResults: r.DynamicToolResults(),
		Steps:              steps,
		FinalStep:          finalStep,
		FinishReason:       r.FinishReason(),
		// TS HarnessGenerateTextResult: `usage` is the stream result's usage,
		// the total across all steps (the bridge's own total when it reports
		// one), and `totalUsage` is its deprecated alias.
		Usage:            r.Usage(),
		TotalUsage:       r.Usage(), //nolint:staticcheck
		RawFinishReason:  finalStep.RawFinishReason,
		Request:          finalStep.Request,          //nolint:staticcheck // mirrors TS HarnessGenerateTextResult.request
		Response:         finalStep.Response,         //nolint:staticcheck // mirrors TS HarnessGenerateTextResult.response
		ProviderMetadata: finalStep.ProviderMetadata, //nolint:staticcheck
		Warnings:         r.Warnings(),
		Sources:          r.Sources(),
		Files:            r.Files(),
		ResponseMessages: r.ResponseMessages(),
	}
}

// toolSpecInputSchema is a user tool's JSON Schema for its ToolSpec (TS
// `asSchema(tool.inputSchema).jsonSchema`). A schema with a key order (a
// struct schema in field order, an *schema.OrderedSchema, an MCP tool's
// schema with its ParameterKeyOrder) is an *schema.OrderedSchema, which
// marshals in that order as the TS object keeps its keys; any other schema is
// its JSON Schema map. A bare schema.Validator contributes its JSONSchema().
// nil means no schema.
func toolSpecInputSchema(t types.Tool) any {
	if jsonschema.IsNoneValue(t.Parameters) {
		return nil
	}
	if ordered, ok := jsonschema.OrderedToolParameters(t.Parameters, t.ParameterKeyOrder); ok {
		return ordered
	}
	if ordered, ok := jsonschema.OrderedParameters(t.Parameters); ok {
		return ordered
	}
	switch p := t.Parameters.(type) {
	case *jsonschema.OrderedSchema:
		if p != nil {
			return p
		}
		return nil
	case jsonschema.Schema:
	case jsonschema.Validator:
		if v := reflect.ValueOf(p); v.Kind() == reflect.Pointer && v.IsNil() {
			return nil
		}
		if m := p.JSONSchema(); m != nil {
			return m
		}
		return nil
	}
	if m, ok := jsonschema.ParametersMap(t.Parameters); ok {
		return m
	}
	return nil
}

// validateHarnessCallOptions is TS validateTypes({value: options.options,
// schema: callOptionsSchema, context: {field: 'options'}}) for a prompt
// turn: nil options (TS undefined) or no schema pass through; otherwise the
// schema's defaults are applied and the result validated. A failure is a
// *ValidationError with context field "options".
func validateHarnessCallOptions(callOptionsSchema jsonschema.Schema, callOptions interface{}) (interface{}, error) {
	if jsonschema.IsNone(callOptionsSchema) || callOptions == nil {
		return callOptions, nil
	}
	// Go-typed values (a struct, map[string]string, int64) are validated as
	// the plain JSON object TS validates.
	value := callOptions
	if b, err := jsonstr.StdMarshalRecovering(callOptions); err == nil {
		var plain interface{}
		if json.Unmarshal(b, &plain) == nil {
			value = plain
		}
	}
	defaulted, err := jsonschema.ApplyDefaultsErr(value, callOptionsSchema)
	if err == nil {
		err = callOptionsSchema.Validator().Validate(defaulted)
	}
	if err != nil {
		return nil, providererrors.NewValidationErrorWithContext(callOptions, err.Error(), err,
			&providererrors.ValidationContext{Field: "options"})
	}
	return defaulted, nil
}
