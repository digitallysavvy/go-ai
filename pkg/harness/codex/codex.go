package codex

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// HarnessID is the harness-v1 adapter identifier. Mirrors TS `harnessId:
// 'codex'`.
const HarnessID = "codex"

// version is used in the client-app attribution string, mirroring TS
// `VERSION` pinned to the embedded bridge's source package version (VERSIONS.json).
const version = "1.0.201"

var _ harness.Harness = (*Harness)(nil)
var _ harness.BootstrapProvider = (*Harness)(nil)
var _ harness.LifecycleStateValidator = (*Harness)(nil)
var _ harness.BuiltinToolFilteringSupport = (*Harness)(nil)

// Harness is the codex harness-v1 adapter.
type Harness struct {
	settings Settings
	tools    map[string]harness.BuiltinTool
}

// New builds the codex harness. Mirrors TS `createCodex`.
func New(settings Settings) *Harness {
	bridge.WarnMintBridgeTokenIgnored(HarnessID, settings.MintBridgeToken, nil) //nolint:staticcheck // TS warnMintBridgeTokenIgnored
	return &Harness{settings: settings, tools: builtinTools()}
}

// SpecificationVersion returns "harness-v1".
func (h *Harness) SpecificationVersion() string { return harness.SpecificationVersion }

// HarnessID returns "codex".
func (h *Harness) HarnessID() string { return HarnessID }

// BuiltinTools returns Codex's model-callable built-in tools.
func (h *Harness) BuiltinTools() map[string]harness.BuiltinTool { return h.tools }

// SupportsBuiltinToolFiltering returns true. Mirrors TS
// `createCodex().supportsBuiltinToolFiltering = true`: Codex app-server
// filters bash/webSearch/view_image via its `features` config and
// apply_patch via a trusted hook (see codex-tool-filtering{,-hook}.ts,
// bridge-internal — no host-side gating is needed beyond forwarding the
// caller's HarnessV1BuiltinToolFiltering on the `start` frame).
func (h *Harness) SupportsBuiltinToolFiltering() bool { return true }

// GetBootstrap returns the embedded bridge bootstrap recipe.
func (h *Harness) GetBootstrap(ctx context.Context) (*harness.Bootstrap, error) {
	return GetBootstrap(ctx)
}

// resumeStateData is the adapter-specific lifecycle `data` payload. Mirrors
// TS `codexResumeStateSchema`.
type resumeStateData struct {
	ThreadID                     string            `json:"threadId,omitempty"`
	TurnConfigurationFingerprint string            `json:"turnConfigurationFingerprint,omitempty"`
	Bridge                       *bridgeCoords     `json:"bridge,omitempty"`
	SandboxCredentialEnvironment map[string]string `json:"sandboxCredentialEnvironment,omitzero"`
}

type bridgeCoords struct {
	Port int `json:"port"`
	// PrivateKey is the host-only bridge authentication key (TS c849d37dac);
	// it never reaches the sandbox.
	PrivateKey      string  `json:"privateKey"`
	LastSeenEventID float64 `json:"lastSeenEventId"`
	SandboxID       string  `json:"sandboxId,omitempty"`
}

// ValidateLifecycleStateData accepts any JSON object (TS `z.object`, all
// fields optional).
func (h *Harness) ValidateLifecycleStateData(data json.RawMessage) error {
	return harnessutil.ValidateLifecycleStateObject(data, &resumeStateData{})
}

// DoStart starts a fresh session or respawns the bridge for a resumed one.
// Mirrors TS `createCodex().doStart` (see the package doc for the deferred
// attach/replay rungs).
func (h *Harness) DoStart(ctx context.Context, opts harness.StartOptions) (harness.Session, error) {
	settings := h.settings
	if err := harness.ValidatePermissionMode(HarnessID, opts.PermissionMode); err != nil {
		return nil, err
	}
	if opts.PermissionMode != "" && opts.PermissionMode != harness.PermissionModeAllowAll {
		return nil, harness.NewCapabilityUnsupportedError("Harness 'codex' does not support built-in tool approval requests; use permissionMode: 'allow-all'.", HarnessID, nil)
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
	storeMode, _ := settings.CodexConfig["cli_auth_credentials_store"].(string)
	resolvedAuthEnv, resolvedRequestHeaders, err := resolveAuthentication(ctx, settings.Auth, harnessutil.ProcessEnv(), storeMode)
	if err != nil {
		return nil, err
	}

	sandboxAuthEnv := resolvedAuthEnv
	var sandboxCredentialEnv map[string]string
	credentialsBrokered := false
	if adder, ok := sandboxSession.(harness.RequestTransformationAdder); ok {
		var err error
		sandboxCredentialEnv, err = harnessutil.ResolveSandboxCredentialEnvironment(ctx, harnessutil.CredentialForwardingOptions{
			Environment: resolvedAuthEnv, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
			CredentialForwarding:                 settings.CredentialForwarding,
			PreviousSandboxCredentialEnvironment: resumeData.SandboxCredentialEnvironment,
		})
		if err != nil {
			return nil, err
		}
		sandboxAuthEnv = map[string]string{}
		for k, v := range resolvedAuthEnv {
			sandboxAuthEnv[k] = v
		}
		for k, v := range sandboxCredentialEnv {
			sandboxAuthEnv[k] = v
		}
		transformations, err := requestTransformations(resolvedAuthEnv, sandboxAuthEnv, authMode, resolvedRequestHeaders)
		if err != nil {
			return nil, err
		}
		if len(transformations) > 0 {
			if err := adder.AddRequestTransformations(ctx, transformations); err != nil {
				return nil, err
			}
			if authMode == AuthModeDirect && resolvedAuthEnv["OPENAI_BASE_URL"] == "" {
				sandboxAuthEnv["OPENAI_BASE_URL"] = DefaultOpenAIBaseURL
			}
		}
		credentialsBrokered = true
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
	// harness.Diagnostic and report it. Mirrors TS `codex-harness.ts`
	// `onDiagnostic` (report ? frame => report(harnessV1DiagnosticFromBridgeFrame(...)) : undefined).
	var onDiagnostic func(bridge.OutboundMessage)
	if opts.Observability != nil {
		onDiagnostic = bridge.ReportDiagnostic(opts.Observability.Report, opts.SessionID)
	}

	// Rung 1 — ATTACH. When lifecycle state carries live bridge coordinates,
	// try to reopen a socket to the still-running bridge instead of
	// respawning. No spawn, no fresh key. A continued (suspended) turn
	// requests replay of everything past the persisted cursor; a resumed
	// (parked) session just attaches and waits for the next start. If the
	// bridge is gone the open fails and DoStart falls through to a
	// spawn-based recovery. Mirrors TS `createCodex().doStart` rung 1.
	coords := resumeData.Bridge
	if coords != nil {
		if sess := h.tryAttach(ctx, attachOptions{
			coords: coords, sandboxSession: sandboxSession, settings: settings, timeout: timeout,
			sessionID: opts.SessionID, sandboxID: sandboxID, isContinue: opts.ContinueFrom != nil,
			reasoningEffort: settings.ReasoningEffort, webSearch: settings.WebSearch,
			builtinToolFiltering: opts.BuiltinToolFiltering,
			codexConfig:          settings.CodexConfig, mcpServers: settings.MCPServers, headers: opts.Headers,
			resumeThreadID:               resumeData.ThreadID,
			sandboxCredentialEnvironment: sandboxCredentialEnv,
			permissionMode:               opts.PermissionMode, sandbox: restricted, sandboxHomeDir: sandboxHomeDir,
			turnConfigurationFingerprint: resumeData.TurnConfigurationFingerprint,
			onDiagnostic:                 onDiagnostic,
			debug:                        debugConfig(opts.Observability),
		}); sess != nil {
			return sess, nil
		}
	}

	// Rungs 2/3 — REPLAY vs RERUN. Respawn the bridge. `replay` is only
	// sound for a continued (suspended) turn; a resumed (parked) session
	// always reruns via `codex.resumeThread(threadId)`. Mirrors TS `doStart`
	// rungs 2/3.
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
	bridgeAuth := bridgeauthkeys.New()

	forwardedAuthEnv := sandboxAuthEnv
	if !credentialsBrokered {
		forwardedAuthEnv, err = harnessutil.ApplyCredentialForwarding(ctx, harnessutil.CredentialForwardingOptions{
			Environment: sandboxAuthEnv, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
			CredentialForwarding: settings.CredentialForwarding,
		})
		if err != nil {
			return nil, err
		}
		harnessutil.WarnCredentialBrokeringUnavailable(harnessutil.WarnCredentialBrokeringUnavailableOptions{
			Environment: resolvedAuthEnv, ForwardedEnvironment: forwardedAuthEnv, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
		})
	}
	env := map[string]string{}
	for k, v := range forwardedAuthEnv {
		env[k] = v
	}
	env["AI_SDK_HARNESS_CLIENT_APP"] = harnessutil.ClientApp(HarnessID, version)

	// A fresh start creates the workdir and bridge-state directory; resumes
	// reuse the ones already in the sandbox. Mirrors TS `respawnStrategy ===
	// undefined` mkdir.
	if respawnStrategy == "" {
		if err := mkdirs(ctx, restricted, workDir, bridgeStateDir); err != nil {
			return nil, err
		}
	}

	launched, err := bridge.Launch(ctx, bridge.LaunchOptions{
		Label: "codex bridge", Source: HarnessID, Sandbox: restricted,
		Command: fmt.Sprintf("node %s --workdir %s --bridge-state-dir %s",
			harnessutil.ShellQuote(bootstrapDir+"/bridge.mjs"), harnessutil.ShellQuote(workDir), harnessutil.ShellQuote(bridgeStateDir)) +
			harnessutil.HostDisconnectTimeoutFlag(settings.HostDisconnectTimeout),
		Env: env, Port: port, AuthPublicKey: bridgeAuth.PublicKey, ReplayFromDisk: respawnStrategy == "replay",
		BridgeStateDir: bridgeStateDir, BridgeType: HarnessID, StartupTimeout: timeout,
		ResolveEndpoint: func(ctx context.Context, boundPort int) (harness.PortEndpoint, error) {
			return bridge.ResolveBridgeEndpointOrUnsupported(ctx, sandboxSession, settings.PortEndpoint, boundPort, HarnessID)
		},
	})
	if err != nil {
		return nil, err
	}

	channelOpts := bridge.ChannelOptions{
		Connect:       bridge.NewBridgeConnectFunc(launched.Endpoint, bridge.BridgeConnectOptions{Name: "codex bridge", OpenRetryTimeout: timeout, StartContext: ctx, AuthPrivateKey: bridgeAuth.PrivateKey}),
		Reconnect:     settings.Reconnect,
		KeepAlive:     settings.KeepAlive,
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
	err = channel.Open(ctx, replaying)
	if finishAttachment != nil {
		finishAttachment()
	}
	if err != nil {
		return nil, err
	}

	return newSession(sessionOptions{
		sessionID: opts.SessionID, channel: channel, proc: launched.Proc,
		model: DefaultModel, reasoningEffort: settings.ReasoningEffort, webSearch: settings.WebSearch,
		builtinToolFiltering: opts.BuiltinToolFiltering,
		codexConfig:          settings.CodexConfig, mcpServers: settings.MCPServers, headers: opts.Headers,
		isResume: isResume, seedResumeThreadOnFirstPrompt: isResume, rerunContinue: respawnStrategy == "rerun",
		resumeThreadID: resumeData.ThreadID,
		bridgePort:     launched.Port, bridgePrivateKey: bridgeAuth.PrivateKey, sandboxID: sandboxID,
		sandboxCredentialEnvironment: sandboxCredentialEnv,
		permissionMode:               opts.PermissionMode, sandbox: restricted, sandboxHomeDir: sandboxHomeDir,
		turnConfigurationFingerprint: resumeData.TurnConfigurationFingerprint,
		debug:                        debugConfig(opts.Observability),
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

	reasoningEffort              string
	webSearch                    *bool
	builtinToolFiltering         *harness.BuiltinToolFiltering
	codexConfig                  map[string]any
	mcpServers                   map[string]any
	headers                      map[string]string
	resumeThreadID               string
	sandboxCredentialEnvironment map[string]string
	permissionMode               harness.PermissionMode
	sandbox                      providerutils.SandboxSession
	sandboxHomeDir               string
	turnConfigurationFingerprint string
	onDiagnostic                 func(bridge.OutboundMessage)
	debug                        *harness.DebugConfig
}

// tryAttach reopens a socket to a still-running bridge using persisted
// coordinates, reusing the persisted private key (no new key) and reusing the
// existing process (proc: nil). Returns nil when the bridge is unreachable,
// so the caller falls through to a spawn-based recovery. Mirrors TS rung 1
// of `doStart`.
func (h *Harness) tryAttach(ctx context.Context, opts attachOptions) *session {
	if opts.coords.PrivateKey == "" {
		// Legacy token coordinates (rejected by ValidateLifecycleStateData):
		// a current bridge cannot be authenticated without the key.
		return nil
	}
	endpoint, err := bridge.ResolveBridgeEndpoint(ctx, opts.sandboxSession, opts.settings.PortEndpoint, opts.coords.Port)
	if err != nil {
		return nil
	}
	channel := bridge.NewChannel(bridge.ChannelOptions{
		Connect:                bridge.NewBridgeConnectFunc(endpoint, bridge.BridgeConnectOptions{Name: "codex bridge", AuthPrivateKey: opts.coords.PrivateKey}),
		Reconnect:              opts.settings.Reconnect,
		KeepAlive:              opts.settings.KeepAlive,
		InitialLastSeenEventID: opts.coords.LastSeenEventID,
		OnDiagnostic:           opts.onDiagnostic,
		OnBridgeError:          bridge.CreateBridgeErrorHandler(HarnessID, opts.sessionID),
	})
	var finishAttachment func()
	if opts.isContinue {
		finishAttachment = channel.BeginListenerAttachment()
	}
	err = channel.Open(ctx, opts.isContinue)
	if finishAttachment != nil {
		finishAttachment()
	}
	if err != nil {
		return nil
	}
	return newSession(sessionOptions{
		sessionID: opts.sessionID, channel: channel, proc: nil,
		model: DefaultModel, reasoningEffort: opts.reasoningEffort, webSearch: opts.webSearch,
		builtinToolFiltering: opts.builtinToolFiltering,
		codexConfig:          opts.codexConfig, mcpServers: opts.mcpServers, headers: opts.headers,
		isResume: true, seedResumeThreadOnFirstPrompt: false, rerunContinue: false,
		resumeThreadID: opts.resumeThreadID,
		bridgePort:     opts.coords.Port, bridgePrivateKey: opts.coords.PrivateKey, sandboxID: opts.sandboxID,
		sandboxCredentialEnvironment: opts.sandboxCredentialEnvironment,
		permissionMode:               opts.permissionMode, sandbox: opts.sandbox, sandboxHomeDir: opts.sandboxHomeDir,
		turnConfigurationFingerprint: opts.turnConfigurationFingerprint,
		debug:                        opts.debug,
	})
}

func mkdirs(ctx context.Context, sandbox providerutils.SandboxSession, dirs ...string) error {
	quoted := make([]string, len(dirs))
	for i, dir := range dirs {
		quoted[i] = harnessutil.ShellQuote(dir)
	}
	_, err := sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: "mkdir -p " + strings.Join(quoted, " ")})
	return err
}

func debugConfig(o *harness.Observability) *harness.DebugConfig {
	if o == nil {
		return nil
	}
	return o.Debug
}
