package claudecode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync/atomic"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// HarnessID is the harness-v1 adapter identifier. Mirrors TS `harnessId:
// 'claude-code'`.
const HarnessID = "claude-code"

var _ harness.Harness = (*Harness)(nil)
var _ harness.BootstrapProvider = (*Harness)(nil)
var _ harness.BuiltinToolApprovalSupport = (*Harness)(nil)
var _ harness.BuiltinToolFilteringSupport = (*Harness)(nil)
var _ harness.LifecycleStateValidator = (*Harness)(nil)

// Harness is the claude-code harness-v1 adapter.
type Harness struct {
	settings Settings
	tools    map[string]harness.BuiltinTool
}

// New builds the claude-code harness. Mirrors TS `createClaudeCode`.
func New(settings Settings) (*Harness, error) {
	if settings.MCPServers != nil {
		if _, reserved := settings.MCPServers["harness-tools"]; reserved {
			return nil, errors.New(`Claude Code MCP server name "harness-tools" is reserved for HarnessAgent tools.`) //nolint:staticcheck // matches TS SDK exact error text
		}
	}
	if settings.Thinking == nil {
		settings.Thinking = &ThinkingConfig{Type: "adaptive", Display: "summarized"}
	}
	bridge.WarnMintBridgeTokenIgnored(HarnessID, settings.MintBridgeToken, nil)
	return &Harness{settings: settings, tools: builtinTools()}, nil
}

// SpecificationVersion returns "harness-v1".
func (h *Harness) SpecificationVersion() string { return harness.SpecificationVersion }

// HarnessID returns "claude-code".
func (h *Harness) HarnessID() string { return HarnessID }

// BuiltinTools returns the complete Claude Code built-in tool table.
func (h *Harness) BuiltinTools() map[string]harness.BuiltinTool { return h.tools }

// SupportsBuiltinToolApprovals returns true.
func (h *Harness) SupportsBuiltinToolApprovals() bool { return true }

// SupportsBuiltinToolFiltering returns true.
func (h *Harness) SupportsBuiltinToolFiltering() bool { return true }

// GetBootstrap returns the embedded bridge bootstrap recipe.
func (h *Harness) GetBootstrap(ctx context.Context) (*harness.Bootstrap, error) {
	return GetBootstrap(ctx)
}

// resumeStateData is the adapter-specific lifecycle `data` payload. Mirrors TS
// `claudeCodeResumeStateSchema` (a loose object: unknown keys are preserved by
// json.RawMessage round-tripping at the harness.ResumeSessionState/
// ContinueTurnState level, so ValidateLifecycleStateData only checks shape).
type resumeStateData struct {
	Bridge                       *bridgeCoords     `json:"bridge,omitempty"`
	SandboxCredentialEnvironment map[string]string `json:"sandboxCredentialEnvironment,omitzero"`
	ClaudeSessionID              string            `json:"claudeSessionId,omitempty"`
}

type bridgeCoords struct {
	Port int `json:"port"`
	// PrivateKey is the session's host-only bridge authentication private
	// key (TS `privateKey`, c849d37dac): an attach answers the bridge's
	// challenge with it. Required: v0.5.2 state carried a shared token
	// instead and is rejected, as in TS.
	PrivateKey      string  `json:"privateKey,omitempty"`
	LastSeenEventID float64 `json:"lastSeenEventId"`
	// StartID is the start of the turn the coordinates were saved in (TS
	// `startId`, 5a05735ed0): a replay or attach keeps only that turn's
	// events.
	StartID   string `json:"startId,omitempty"`
	SandboxID string `json:"sandboxId,omitempty"`
}

// ValidateLifecycleStateData accepts any JSON object or null (TS
// `z.looseObject`).
//
// The bridge coordinates are checked here (TS claudeCodeBridgeCoordsSchema):
// port, privateKey and lastSeenEventId are required; v0.5.2 coordinates that
// carry a token instead of privateKey are rejected.
func (h *Harness) ValidateLifecycleStateData(data json.RawMessage) error {
	trimmed := bytes.TrimSpace(data)
	var probe map[string]json.RawMessage
	if len(trimmed) > 0 && string(trimmed) != "null" && json.Unmarshal(trimmed, &probe) == nil {
		if raw, ok := probe["bridge"]; ok {
			if err := validateBridgeCoords(raw); err != nil {
				return err
			}
			delete(probe, "bridge")
			rest, err := json.Marshal(probe)
			if err != nil {
				return err
			}
			trimmed = rest
		}
	}
	return harnessutil.ValidateLifecycleStateObject(trimmed, &resumeStateData{})
}

// validateBridgeCoords is TS claudeCodeBridgeCoordsSchema.
func validateBridgeCoords(raw json.RawMessage) error {
	var coords map[string]json.RawMessage
	if err := json.Unmarshal(raw, &coords); err != nil {
		return fmt.Errorf("invalid lifecycle state data: bridge must be an object: %w", err)
	}
	present := func(key string) bool {
		v, ok := coords[key]
		return ok && string(bytes.TrimSpace(v)) != "null"
	}
	for _, key := range []string{"port", "privateKey", "lastSeenEventId"} {
		if !present(key) {
			return fmt.Errorf("invalid lifecycle state data: bridge.%s is required", key)
		}
	}
	for _, key := range []string{"privateKey", "startId", "sandboxId"} {
		if v, ok := coords[key]; ok && string(bytes.TrimSpace(v)) == "null" {
			return fmt.Errorf("invalid lifecycle state data: bridge.%s must not be null", key)
		}
	}
	var typed bridgeCoords
	if err := json.Unmarshal(raw, &typed); err != nil {
		return fmt.Errorf("invalid lifecycle state data: %w", err)
	}
	return nil
}

// createBridgeAuthKeyPair makes each spawn's key pair (a variable so the
// package tests can fix it for their fake bridges).
var createBridgeAuthKeyPair = bridge.CreateBridgeAuthKeyPair

// DoStart starts a fresh session or respawns the bridge for a resumed one.
// Mirrors TS `createClaudeCode().doStart` (see the package doc for the
// deferred attach/replay rungs).
func (h *Harness) DoStart(ctx context.Context, opts harness.StartOptions) (harness.Session, error) {
	settings := h.settings
	if err := harness.ValidatePermissionMode(HarnessID, opts.PermissionMode); err != nil {
		return nil, err
	}
	sandboxSession := opts.SandboxSession
	restricted := harnessutil.GetRestrictedSandboxSession(sandboxSession)
	networkSandbox, isNetwork := harness.AsNetworkSandboxSession(sandboxSession)
	var sandboxID string
	if isNetwork {
		sandboxID = networkSandbox.ID()
	}
	if err := bridge.ValidateBridgeSandboxSettings(sandboxSession, sandboxID, settings.Port, settings.PortEndpoint, nil, HarnessID); err != nil {
		return nil, err
	}

	var resumeData resumeStateData
	isResume := opts.ContinueFrom != nil || opts.ResumeFrom != nil
	if opts.ContinueFrom != nil {
		_ = json.Unmarshal(opts.ContinueFrom.Data, &resumeData)
	} else if opts.ResumeFrom != nil {
		_ = json.Unmarshal(opts.ResumeFrom.Data, &resumeData)
	}

	authMode := resolveAuthenticationMode(settings.Auth, harnessutil.ProcessEnv())
	authEnv, err := resolveAuthenticationEnvironment(ctx, settings.Auth, harnessutil.ProcessEnv())
	if err != nil {
		return nil, err
	}
	claudeEnv := map[string]string{}
	for k, v := range authEnv {
		claudeEnv[k] = v
	}
	if authEnv["AI_GATEWAY_BASE_URL"] != "" {
		claudeEnv["CLAUDE_AGENT_SDK_CLIENT_APP"] = harnessutil.ClientApp(HarnessID, version)
	}
	for k, v := range settings.Env {
		claudeEnv[k] = v
	}
	if opts.Headers != nil {
		names := make([]string, 0, len(opts.Headers))
		for name := range opts.Headers {
			names = append(names, name)
		}
		sort.Strings(names) // deterministic; TS preserves object insertion order
		var lines []string
		for _, name := range names {
			lines = append(lines, fmt.Sprintf("%s: %s", name, opts.Headers[name]))
		}
		claudeEnv["ANTHROPIC_CUSTOM_HEADERS"] = joinLines(lines)
	}

	sandboxClaudeEnv := claudeEnv
	var sandboxCredentialEnv map[string]string
	if adder, ok := sandboxSession.(harness.RequestTransformationAdder); ok {
		var err error
		sandboxCredentialEnv, err = harnessutil.ResolveSandboxCredentialEnvironment(ctx, harnessutil.CredentialForwardingOptions{
			Environment: claudeEnv, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
			CredentialForwarding:                 settings.CredentialForwarding,
			PreviousSandboxCredentialEnvironment: resumeData.SandboxCredentialEnvironment,
		})
		if err != nil {
			return nil, err
		}
		sandboxClaudeEnv = map[string]string{}
		for k, v := range claudeEnv {
			sandboxClaudeEnv[k] = v
		}
		for k, v := range sandboxCredentialEnv {
			sandboxClaudeEnv[k] = v
		}
		transformations, err := requestTransformations(claudeEnv, sandboxClaudeEnv, authMode)
		if err != nil {
			return nil, err
		}
		if len(transformations) > 0 {
			if err := adder.AddRequestTransformations(ctx, transformations); err != nil {
				return nil, err
			}
		}
	} else {
		var err error
		sandboxClaudeEnv, err = harnessutil.ApplyCredentialForwarding(ctx, harnessutil.CredentialForwardingOptions{
			Environment: sandboxClaudeEnv, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
			CredentialForwarding: settings.CredentialForwarding,
		})
		if err != nil {
			return nil, err
		}
		harnessutil.WarnCredentialBrokeringUnavailable(harnessutil.WarnCredentialBrokeringUnavailableOptions{
			Environment: claudeEnv, ForwardedEnvironment: sandboxClaudeEnv, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
		})
	}

	sandboxHomeDir, err := harnessutil.ResolveSandboxHomeDir(ctx, restricted)
	if err != nil {
		return nil, err
	}
	stateDir := harness.StateDirectoryPath(sandboxHomeDir)
	bootstrapDir := posixpath.Resolve(stateDir, BootstrapDir)
	workDir := opts.SessionWorkDir
	sessionDataDir := harness.SessionDataDirectoryPath(stateDir, opts.SessionID)
	bridgeStateDir := sessionDataDir + "/bridge"
	timeout := settings.StartupTimeout
	if timeout <= 0 {
		timeout = bridge.DefaultStartupTimeout
	}

	// Normalize each forwarded bridge diagnostics frame into the general
	// harness.Diagnostic and report it. Mirrors TS `claude-code-harness.ts`
	// `onDiagnostic` (report ? frame => report(harnessV1DiagnosticFromBridgeFrame(...)) : undefined).
	var onDiagnostic func(bridge.OutboundMessage)
	if opts.Observability != nil {
		onDiagnostic = bridge.ReportDiagnostic(opts.Observability.Report, opts.SessionID)
	}

	// Rung 1 — ATTACH. When lifecycle state carries live bridge coordinates,
	// try to reopen a socket to the still-running bridge instead of
	// respawning. No spawn, no new key pair (the existing bridge still
	// trusts the persisted session key). A continued (suspended) turn requests
	// replay of everything past the persisted cursor; a resumed (parked)
	// session just attaches and waits for the next start. If the bridge is
	// gone the open fails and DoStart falls through to a spawn-based
	// recovery. Mirrors TS `createClaudeCode().doStart` rung 1.
	coords := resumeData.Bridge
	if coords != nil {
		if coords.PrivateKey == "" {
			// v0.5.2 token coordinates: the agent layer rejects them before
			// DoStart (TS: bridge.privateKey is required). A direct DoStart
			// caller still must not leave the recorded bridge running, so
			// stop it by the pid bridge-meta.json records, then reject. On a
			// sandbox that runs on the host there is no key to ask it with
			// and no pid is killed: a bridge that still runs is reported.
			if err := bridge.StopPreviousBridge(ctx, bridge.StopPreviousBridgeOptions{
				Sandbox: restricted, BridgeStateDir: bridgeStateDir, BridgeType: HarnessID,
			}); err != nil {
				return nil, err
			}
			return nil, errors.New("invalid lifecycle state data: bridge.privateKey is required")
		}
		if sess := h.tryAttach(ctx, attachOptions{
			coords: coords, sandboxSession: sandboxSession, settings: settings, timeout: timeout,
			sessionID: opts.SessionID, sandboxID: sandboxID, isContinue: opts.ContinueFrom != nil,
			debug:    debugConfig(opts.Observability),
			maxTurns: settings.MaxTurns, agentProgressSummaries: settings.AgentProgressSummaries, forwardSubagentText: settings.ForwardSubagentText, env: sandboxClaudeEnv, thinking: *settings.Thinking, effort: settings.Effort,
			resumeSessionID:              resumeData.ClaudeSessionID,
			sandboxCredentialEnvironment: sandboxCredentialEnv,
			permissionMode:               opts.PermissionMode, builtinToolFiltering: opts.BuiltinToolFiltering,
			mcpServers: settings.MCPServers, sandbox: restricted, sandboxHomeDir: sandboxHomeDir,
			onDiagnostic: onDiagnostic,
		}); sess != nil {
			return sess, nil
		}
		// Not reachable: respawning below. A bridge that is only too slow to
		// answer still holds its port and runs its turn, so stop it and the
		// processes it started, by the pid bridge-meta.json records, before
		// MarkBridgeStarting overwrites that record (TS d84bf245a0). On a
		// sandbox that runs on the host nothing is killed by pid: the bridge
		// is stopped through the sandbox's handle or asked to exit with a
		// `destroy` frame over its authenticated socket (Go-only).
		if err := bridge.StopPreviousBridge(ctx, bridge.StopPreviousBridgeOptions{
			Sandbox: restricted, BridgeStateDir: bridgeStateDir, BridgeType: HarnessID,
			RequestStop: bridge.DestroyRequester("claude-code bridge", coords.PrivateKey, bridge.DefaultStopGracePeriod,
				func(ctx context.Context) (harness.PortEndpoint, error) {
					return bridge.ResolveBridgeEndpoint(ctx, sandboxSession, settings.PortEndpoint, coords.Port)
				}),
		}); err != nil {
			return nil, err
		}
	}

	// Rungs 2/3 — REPLAY vs RERUN. Respawn the bridge. `replay` is only
	// sound for a continued (suspended) turn: those coordinates carry the
	// cursor the on-disk log is replayed *from*. A resumed (parked) session
	// always reruns — even carrying bridge coordinates, replaying the
	// previous turn would re-deliver stale events into the next one; the CLI
	// continues its own thread from the workdir snapshot via
	// resumeSessionId/continue instead. Mirrors TS `doStart` rungs 2/3.
	respawnStrategy := ""
	if isResume {
		respawnStrategy = "rerun"
	}
	if coords != nil && opts.ContinueFrom != nil {
		logText, _ := restricted.ReadTextFile(ctx, providerutils.SandboxReadTextFileOptions{Path: bridgeStateDir + "/event-log.ndjson"})
		if harnessutil.ClassifyDiskLog(logText) == harnessutil.DiskLogReplay {
			respawnStrategy = "replay"
		}
	}

	port, err := bridge.ResolveBridgePortOrUnsupported(sandboxSession, settings.Port, HarnessID)
	if err != nil {
		return nil, err
	}
	// A fresh key pair per spawn: the sandbox gets only the public key (TS
	// createBridgeAuthKeyPair, c849d37dac).
	bridgeAuth := createBridgeAuthKeyPair()

	// A fresh start creates the workdir and bridge-state directory; resumes
	// reuse the ones already in the sandbox. Mirrors TS `respawnStrategy ===
	// undefined` mkdir.
	if respawnStrategy == "" {
		if err := mkdirs(ctx, restricted, workDir, bridgeStateDir); err != nil {
			return nil, err
		}
	}

	launched, err := bridge.Launch(ctx, bridge.LaunchOptions{
		Label: "claude-code bridge", Source: HarnessID, Sandbox: restricted,
		Command:        fmt.Sprintf("node %s --workdir %s --bridge-state-dir %s", harnessutil.ShellQuote(bootstrapDir+"/bridge.mjs"), harnessutil.ShellQuote(workDir), harnessutil.ShellQuote(bridgeStateDir)) + hostDisconnectTimeoutFlag(settings.HostDisconnectTimeout),
		Port:           port,
		AuthPublicKey:  bridgeAuth.PublicKey,
		ReplayFromDisk: respawnStrategy == "replay",
		BridgeStateDir: bridgeStateDir,
		BridgeType:     HarnessID,
		StartupTimeout: timeout,
		ResolveEndpoint: func(ctx context.Context, boundPort int) (harness.PortEndpoint, error) {
			return bridge.ResolveBridgeEndpointOrUnsupported(ctx, sandboxSession, settings.PortEndpoint, boundPort, HarnessID)
		},
	})
	if err != nil {
		return nil, err
	}

	var supportsUserMessages atomic.Bool
	var bridgeHello atomic.Pointer[bridge.Hello]
	channelOpts := bridge.ChannelOptions{
		Connect: bridge.NewBridgeConnectFunc(launched.Endpoint, bridge.BridgeConnectOptions{
			Name: "claude-code bridge", OpenRetryTimeout: timeout, StartContext: ctx,
			OnHello:        trackHello(&bridgeHello, &supportsUserMessages),
			AuthPrivateKey: bridgeAuth.PrivateKey,
		}),
		Decode:        decodeOutbound,
		Reconnect:     settings.Reconnect,
		KeepAlive:     settings.KeepAlive,
		OnDebug:       settings.OnDebug,
		OnDiagnostic:  onDiagnostic,
		OnBridgeError: bridge.CreateBridgeErrorHandler(HarnessID, opts.SessionID),
	}
	replaying := respawnStrategy == "replay"
	if replaying {
		channelOpts.InitialLastSeenEventID = coords.LastSeenEventID
	}
	channel := bridge.NewChannel(channelOpts)
	var finishAttachment func()
	if replaying {
		finishAttachment = channel.BeginListenerAttachment()
	}
	if err := channel.Open(ctx, replaying); err != nil {
		if finishAttachment != nil {
			finishAttachment()
		}
		return nil, err
	}

	// A rerun hands the respawned bridge the built-in call the previous one
	// deferred while it waited for approval. Mirrors TS `deferredToolUseId`
	// (`(continueFrom ?? resumeFrom?.continueFrom)?.pendingToolApprovals
	// .find(kind === 'builtin')?.toolCallId`).
	var deferredToolUseID string
	if respawnStrategy == "rerun" {
		deferredToolUseID = firstBuiltinApprovalToolCallID(opts)
	}

	return newSession(sessionOptions{
		sessionID: opts.SessionID, channel: channel, proc: launched.Proc, finishListenerAttachment: finishAttachment, debug: debugConfig(opts.Observability),
		maxTurns: settings.MaxTurns, startSettings: startSettingsFrom(settings), agentProgressSummaries: settings.AgentProgressSummaries, forwardSubagentText: settings.ForwardSubagentText, env: sandboxClaudeEnv, thinking: *settings.Thinking, effort: settings.Effort,
		isResume: isResume, continueOnFirstPrompt: isResume, rerunContinue: respawnStrategy == "rerun", deferredToolUseID: deferredToolUseID,
		startID:         replayStartID(replaying, coords),
		resumeSessionID: resumeData.ClaudeSessionID,
		bridgePort:      launched.Port, bridgePrivateKey: bridgeAuth.PrivateKey, sandboxID: sandboxID,
		sandboxCredentialEnvironment: sandboxCredentialEnv,
		permissionMode:               opts.PermissionMode, builtinToolFiltering: opts.BuiltinToolFiltering,
		mcpServers: settings.MCPServers, sandbox: restricted, sandboxHomeDir: sandboxHomeDir,
		supportsUserMessages: supportsUserMessages.Load,
		bridgeHello:          bridgeHello.Load, turnStartTimeout: turnStartTimeout(settings),
	}), nil
}

// attachOptions is the input of tryAttach.
type attachOptions struct {
	coords         *bridgeCoords
	sandboxSession providerutils.SandboxSession
	settings       Settings
	timeout        time.Duration
	sessionID      string
	sandboxID      string
	isContinue     bool

	maxTurns                     int
	agentProgressSummaries       bool
	forwardSubagentText          bool
	env                          map[string]string
	thinking                     ThinkingConfig
	effort                       string
	resumeSessionID              string
	sandboxCredentialEnvironment map[string]string
	permissionMode               harness.PermissionMode
	builtinToolFiltering         *harness.BuiltinToolFiltering
	mcpServers                   map[string]any
	sandbox                      providerutils.SandboxSession
	sandboxHomeDir               string
	onDiagnostic                 func(bridge.OutboundMessage)
	debug                        *harness.DebugConfig
}

// tryAttach reopens a socket to a still-running bridge using persisted
// coordinates and session private key (no new key pair) and reusing the
// existing process (proc: nil — DoDestroy/DoStop then only close the
// channel). Returns nil when the bridge is unreachable, so the caller falls
// through to a spawn-based recovery. Mirrors TS rung 1 of `doStart`.
func (h *Harness) tryAttach(ctx context.Context, opts attachOptions) *session {
	endpoint, err := bridge.ResolveBridgeEndpoint(ctx, opts.sandboxSession, opts.settings.PortEndpoint, opts.coords.Port)
	if err != nil {
		return nil
	}
	var supportsUserMessages atomic.Bool
	var bridgeHello atomic.Pointer[bridge.Hello]
	channel := bridge.NewChannel(bridge.ChannelOptions{
		Connect: bridge.NewBridgeConnectFunc(endpoint, bridge.BridgeConnectOptions{
			Name:           "claude-code bridge",
			OnHello:        trackHello(&bridgeHello, &supportsUserMessages),
			AuthPrivateKey: opts.coords.PrivateKey,
		}),
		Decode:                 decodeOutbound,
		Reconnect:              opts.settings.Reconnect,
		KeepAlive:              opts.settings.KeepAlive,
		OnDebug:                opts.settings.OnDebug,
		InitialLastSeenEventID: opts.coords.LastSeenEventID,
		OnDiagnostic:           opts.onDiagnostic,
		OnBridgeError:          bridge.CreateBridgeErrorHandler(HarnessID, opts.sessionID),
	})
	var finishAttachment func()
	if opts.isContinue {
		finishAttachment = channel.BeginListenerAttachment()
	}
	if err := channel.Open(ctx, opts.isContinue); err != nil {
		if finishAttachment != nil {
			finishAttachment()
		}
		return nil
	}
	return newSession(sessionOptions{
		sessionID: opts.sessionID, channel: channel, proc: nil, finishListenerAttachment: finishAttachment, debug: opts.debug,
		maxTurns: opts.maxTurns, startSettings: startSettingsFrom(opts.settings), agentProgressSummaries: opts.agentProgressSummaries, forwardSubagentText: opts.forwardSubagentText, env: opts.env, thinking: opts.thinking, effort: opts.effort,
		isResume: true, continueOnFirstPrompt: false, rerunContinue: false,
		startID:         opts.coords.StartID,
		resumeSessionID: opts.resumeSessionID,
		bridgePort:      opts.coords.Port, bridgePrivateKey: opts.coords.PrivateKey, sandboxID: opts.sandboxID,
		sandboxCredentialEnvironment: opts.sandboxCredentialEnvironment,
		supportsUserMessages:         supportsUserMessages.Load,
		bridgeHello:                  bridgeHello.Load, turnStartTimeout: turnStartTimeout(opts.settings),
		permissionMode: opts.permissionMode, builtinToolFiltering: opts.builtinToolFiltering,
		mcpServers: opts.mcpServers, sandbox: opts.sandbox, sandboxHomeDir: opts.sandboxHomeDir,
	})
}

// defaultTurnStartTimeout is the default Settings.TurnStartTimeout (TS
// `turnStartTimeoutMs ?? 120_000`).
const defaultTurnStartTimeout = 120 * time.Second

// turnStartTimeout resolves Settings.TurnStartTimeout: zero is the default
// (TS `turnStartTimeoutMs ?? 120_000`); any other value is used as given.
func turnStartTimeout(settings Settings) time.Duration {
	if settings.TurnStartTimeout == 0 {
		return defaultTurnStartTimeout
	}
	return settings.TurnStartTimeout
}

// trackHello records the latest bridge-hello of the connection (TS
// `onHello`: `bridgeHello = hello`) and its user-message capability.
func trackHello(latest *atomic.Pointer[bridge.Hello], supported *atomic.Bool) func(*bridge.Hello) {
	track := trackUserMessageResponses(supported)
	return func(h *bridge.Hello) {
		latest.Store(h)
		track(h)
	}
}

// trackUserMessageResponses records the capability of each bridge-hello,
// including a later one without it. Mirrors TS `onHello`
// (`supportsUserMessageResponses = hello.capabilities?.experimental_userMessageResponses === true`).
func trackUserMessageResponses(supported *atomic.Bool) func(*bridge.Hello) {
	return func(h *bridge.Hello) { supported.Store(h.SupportsUserMessageResponses()) }
}

// firstBuiltinApprovalToolCallID returns the tool call ID of the first
// built-in pending approval of the continued turn, or "".
func firstBuiltinApprovalToolCallID(opts harness.StartOptions) string {
	continueFrom := opts.ContinueFrom
	if continueFrom == nil && opts.ResumeFrom != nil {
		continueFrom = opts.ResumeFrom.ContinueFrom
	}
	if continueFrom == nil {
		return ""
	}
	for _, approval := range continueFrom.PendingToolApprovals {
		if approval.Kind == "builtin" {
			return approval.ToolCallID
		}
	}
	return ""
}

func mkdirs(ctx context.Context, sandbox providerutils.SandboxSession, dirs ...string) error {
	quoted := make([]string, len(dirs))
	for i, dir := range dirs {
		quoted[i] = harnessutil.ShellQuote(dir)
	}
	_, err := sandbox.Run(ctx, providerutils.SandboxProcessOptions{
		Command: "mkdir -p " + strings.Join(quoted, " "),
	})
	return err
}

func debugConfig(o *harness.Observability) *harness.DebugConfig {
	if o == nil {
		return nil
	}
	return o.Debug
}

func joinLines(lines []string) string { return strings.Join(lines, "\n") }

// replayStartID is the persisted turn start a replaying respawn keeps (TS
// `respawnStrategy === 'replay' ? coords?.startId : undefined`).
func replayStartID(replaying bool, coords *bridgeCoords) string {
	if !replaying || coords == nil {
		return ""
	}
	return coords.StartID
}

// hostDisconnectTimeoutFlag is the bridge's --host-disconnect-timeout-ms
// argument for a positive timeout (TS appends it whenever
// hostDisconnectTimeoutMs is defined; the bridge ignores a value that is
// not positive, so a zero / negative Go duration sends nothing).
func hostDisconnectTimeoutFlag(d time.Duration) string {
	if d <= 0 {
		return ""
	}
	return " --host-disconnect-timeout-ms " + harnessutil.ShellQuote(providerutils.JSNumberString(float64(d)/float64(time.Millisecond)))
}
