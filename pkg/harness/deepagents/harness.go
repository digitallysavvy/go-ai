package deepagents

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
)

// HarnessID is the stable harness-v1 identifier for this adapter.
const HarnessID = "deepagents"

// clientApp is the value sent as AI_SDK_HARNESS_CLIENT_APP / User-Agent.
var clientApp = harnessutil.ClientApp(HarnessID, Version)

// skillsSourcePath is written under $HOME (out of the work dir so it cannot
// clash with code cloned into the work dir) and also discovered from
// <workDir> for repo-provided skills. Mirrors TS `SKILLS_SOURCE_PATH`.
const skillsSourcePath = "/.agents/skills"

// Settings configures CreateDeepAgents. Mirrors TS `DeepAgentsHarnessSettings`.
type Settings struct {
	Auth harness.Authentication
	// CredentialForwarding customizes each credential value before it is
	// forwarded into a sandbox process.
	CredentialForwarding harness.CredentialForwarding
	// Thinking controls Anthropic extended thinking for the Deep Agents
	// model. Nil preserves the Deep Agents runtime default.
	Thinking *ThinkingConfig
	// Effort controls how much effort Claude applies when adaptive thinking
	// is enabled: "low"|"medium"|"high"|"xhigh"|"max".
	Effort string
	// Port overrides the bridge port; defaults to the sandbox's first
	// declared port.
	Port int
	// PortEndpoint overrides the host endpoint used to connect to the
	// sandbox bridge. Required together with Port for a basic sandbox
	// session.
	PortEndpoint *harness.PortEndpoint
	// StartupTimeout is the maximum time to wait for the bridge to advertise
	// its port. Zero defaults to bridge.DefaultStartupTimeout.
	StartupTimeout time.Duration
	// HostDisconnectTimeout aborts a running turn when its host disconnects
	// and does not reconnect within this time, so the turn stops spending.
	// A suspended turn is exempt. Zero keeps the turn running until it
	// finishes. Mirrors TS `hostDisconnectTimeoutMs` (a54f0fd8c6).
	HostDisconnectTimeout time.Duration
	// Reconnect configures reconnection after an established bridge
	// connection drops.
	Reconnect bridge.ReconnectOptions
	// KeepAlive is the WebSocket ping interval (TS `keepAliveMs`, 04a8f3837e).
	// Zero uses the default of 20s; a negative value disables the heartbeat
	// (TS `keepAliveMs: 0`). Two unanswered pings with no inbound bytes
	// terminate the socket and trigger the bounded reconnect.
	KeepAlive time.Duration
	// MintBridgeToken is ignored; CreateDeepAgents logs a warning when it is
	// set.
	//
	// Deprecated: sandbox bridge authentication now uses an
	// adapter-generated Ed25519 key pair (TS c849d37dac).
	MintBridgeToken harness.MintBridgeTokenCallback
	// RecursionLimit is the maximum LangGraph super-steps per turn before it
	// errors. Nil applies the Deep Agents default.
	RecursionLimit *int
	// MCPServers are server definitions keyed by name, in the underlying
	// runtime's native MCP server configuration format.
	MCPServers map[string]any
}

type deepAgentsHarness struct {
	settings Settings
}

// CreateDeepAgents returns the deepagents harness-v1 adapter. Mirrors TS
// `createDeepAgents`.
func CreateDeepAgents(settings ...Settings) harness.Harness {
	s := Settings{}
	if len(settings) > 0 {
		s = settings[0]
	}
	bridge.WarnMintBridgeTokenIgnored(HarnessID, s.MintBridgeToken, nil)
	return &deepAgentsHarness{settings: s}
}

func (h *deepAgentsHarness) SpecificationVersion() string { return harness.SpecificationVersion }
func (h *deepAgentsHarness) HarnessID() string            { return HarnessID }

// SupportsBuiltinToolApprovals is true: built-in tool approvals are gated
// in-bridge via DeepAgents' interruptOn (HITL) middleware.
func (h *deepAgentsHarness) SupportsBuiltinToolApprovals() bool { return true }

func (h *deepAgentsHarness) BuiltinTools() map[string]harness.BuiltinTool { return BuiltinTools() }

func (h *deepAgentsHarness) GetBootstrap(ctx context.Context) (*harness.Bootstrap, error) {
	return GetBootstrap(ctx)
}

// resumeStateData is the adapter-defined `data` payload of lifecycle state.
// Mirrors TS `deepAgentsResumeStateSchema`.
type resumeStateData struct {
	Bridge                       *bridgeCoords     `json:"bridge,omitempty"`
	SandboxCredentialEnvironment map[string]string `json:"sandboxCredentialEnvironment,omitzero"`
}

// bridgeCoords are the live bridge coordinates returned by doDetach/
// doSuspendTurn so a later process can reattach. Mirrors TS
// `deepAgentsBridgeCoordsSchema`.
type bridgeCoords struct {
	Port int `json:"port"`
	// PrivateKey is the host-only bridge authentication key (TS c849d37dac);
	// it never reaches the sandbox.
	PrivateKey      string  `json:"privateKey"`
	LastSeenEventID float64 `json:"lastSeenEventId"`
	SandboxID       string  `json:"sandboxId,omitempty"`
}

// ValidateLifecycleStateData mirrors TS `lifecycleStateSchema`.
func (h *deepAgentsHarness) ValidateLifecycleStateData(data json.RawMessage) error {
	return harnessutil.ValidateLifecycleStateObject(data, &resumeStateData{})
}

func unsupported(capability string) error {
	return harness.NewCapabilityUnsupportedError(
		fmt.Sprintf("Harness 'deepagents' does not support %s yet.", capability), HarnessID, nil)
}

func (h *deepAgentsHarness) DoStart(ctx context.Context, opts harness.StartOptions) (harness.Session, error) {
	settings := h.settings
	if err := harness.ValidatePermissionMode(HarnessID, opts.PermissionMode); err != nil {
		return nil, err
	}
	sandboxSession := opts.SandboxSession
	toolSafeSandboxSession := harness.GetRestrictedSandboxSession(sandboxSession)
	networkSession, isNetwork := harness.AsNetworkSandboxSession(sandboxSession)
	var sandboxID string
	if isNetwork {
		sandboxID = networkSession.ID()
	}
	if err := bridge.ValidateBridgeSandboxSettings(sandboxSession, sandboxID, settings.Port, settings.PortEndpoint, nil, HarnessID); err != nil {
		return nil, err
	}

	isContinue := opts.ContinueFrom != nil
	isResume := isContinue || opts.ResumeFrom != nil
	var lifecycleData json.RawMessage
	switch {
	case opts.ContinueFrom != nil:
		lifecycleData = opts.ContinueFrom.Data
	case opts.ResumeFrom != nil:
		lifecycleData = opts.ResumeFrom.Data
	}
	var resumeData resumeStateData
	if len(lifecycleData) > 0 {
		_ = json.Unmarshal(lifecycleData, &resumeData)
	}
	coords := resumeData.Bridge

	authenticationMode := resolveAuthenticationMode(settings.Auth, harnessutil.ProcessEnv())
	resolvedAuthEnvironment := resolveEnv(settings.Auth, harnessutil.ProcessEnv())
	sandboxAuthEnvironment := resolvedAuthEnvironment
	var sandboxCredentialEnvironment map[string]string
	credentialsBrokered := false

	if adder, ok := sandboxSession.(harness.RequestTransformationAdder); ok {
		var err error
		sandboxCredentialEnvironment, err = harnessutil.ResolveSandboxCredentialEnvironment(ctx, harnessutil.CredentialForwardingOptions{
			Environment:                          resolvedAuthEnvironment,
			CredentialEnvironmentVariables:       CredentialEnvironmentVariables,
			CredentialForwarding:                 settings.CredentialForwarding,
			PreviousSandboxCredentialEnvironment: resumeData.SandboxCredentialEnvironment,
		})
		if err != nil {
			return nil, err
		}
		merged := map[string]string{}
		for k, v := range resolvedAuthEnvironment {
			merged[k] = v
		}
		for k, v := range sandboxCredentialEnvironment {
			merged[k] = v
		}
		sandboxAuthEnvironment = merged
		transformations, err := createDeepAgentsRequestTransformations(createRequestTransformationsInput{
			Env: resolvedAuthEnvironment, SandboxEnv: sandboxAuthEnvironment, Auth: authenticationMode,
		})
		if err != nil {
			return nil, err
		}
		if len(transformations) > 0 {
			if err := adder.AddRequestTransformations(ctx, transformations); err != nil {
				return nil, err
			}
		}
		credentialsBrokered = true
	}

	// Harness SDK state (bootstrap, per-session runs) always lives under the
	// sandbox's own HOME, never the working directory.
	homeDir, err := harnessutil.ResolveSandboxHomeDir(ctx, toolSafeSandboxSession)
	if err != nil {
		return nil, err
	}
	stateDir := harness.StateDirectoryPath(homeDir)
	bootstrapDir := stateDir + "/" + BootstrapDir

	workDir := opts.SessionWorkDir
	homeSkillsRoot := homeDir + skillsSourcePath
	skillsPaths := []string{workDir + skillsSourcePath, homeSkillsRoot}
	sessionDataDir := harness.SessionDataDirectoryPath(stateDir, opts.SessionID)
	bridgeStateDir := sessionDataDir + "/bridge"
	timeout := settings.StartupTimeout
	if timeout <= 0 {
		timeout = bridge.DefaultStartupTimeout
	}

	onBridgeErr := bridge.CreateBridgeErrorHandler(HarnessID, opts.SessionID)
	var onDiagnostic func(bridge.OutboundMessage)
	if opts.Observability != nil {
		onDiagnostic = bridge.ReportDiagnostic(opts.Observability.Report, opts.SessionID)
	}

	sessionArgs := sessionParams{
		sessionID: opts.SessionID, thinking: settings.Thinking, effort: settings.Effort,
		sandboxID: sandboxID, sandboxCredentialEnvironment: sandboxCredentialEnvironment,
		sandbox: toolSafeSandboxSession, homeDir: homeDir, skillsPaths: skillsPaths,
		permissionMode: opts.PermissionMode, builtinToolFiltering: opts.BuiltinToolFiltering,
		recursionLimit: settings.RecursionLimit, mcpServers: settings.MCPServers, headers: opts.Headers,
		reconnect: settings.Reconnect,
	}

	// Attach to the still-running bridge (continueFrom replays past the
	// cursor); on failure fall through to a fresh spawn.
	if coords != nil {
		if sess, ok := attachToRunningBridge(ctx, sandboxSession, settings, coords, isContinue, onBridgeErr, onDiagnostic, sessionArgs); ok {
			return sess, nil
		}
	}

	port, err := bridge.ResolveBridgePortOrUnsupported(sandboxSession, settings.Port, HarnessID)
	if err != nil {
		return nil, err
	}
	bridgeAuth := bridgeauthkeys.New()

	forwardedAuthEnvironment := sandboxAuthEnvironment
	if !credentialsBrokered {
		forwardedAuthEnvironment, err = harnessutil.ApplyCredentialForwarding(ctx, harnessutil.CredentialForwardingOptions{
			Environment: sandboxAuthEnvironment, CredentialEnvironmentVariables: CredentialEnvironmentVariables,
			CredentialForwarding: settings.CredentialForwarding,
		})
		if err != nil {
			return nil, err
		}
		harnessutil.WarnCredentialBrokeringUnavailable(harnessutil.WarnCredentialBrokeringUnavailableOptions{
			Environment: resolvedAuthEnvironment, ForwardedEnvironment: forwardedAuthEnvironment,
			CredentialEnvironmentVariables: CredentialEnvironmentVariables,
		})
	}
	env := map[string]string{}
	for k, v := range forwardedAuthEnvironment {
		env[k] = v
	}
	env["AI_SDK_HARNESS_CLIENT_APP"] = clientApp

	if _, err := toolSafeSandboxSession.Run(ctx, providerutils.SandboxProcessOptions{
		Command: "mkdir -p " + harnessutil.ShellQuote(workDir) + " " + harnessutil.ShellQuote(bridgeStateDir),
	}); err != nil {
		return nil, err
	}

	command := "node " + harnessutil.ShellQuote(bootstrapDir+"/bridge.mjs") +
		" --workdir " + harnessutil.ShellQuote(workDir) +
		" --home-dir " + harnessutil.ShellQuote(homeDir) +
		" --bridge-state-dir " + harnessutil.ShellQuote(bridgeStateDir) +
		" --bootstrap-dir " + harnessutil.ShellQuote(bootstrapDir)
	if isResume {
		command += " --resume true"
	}
	command += harnessutil.HostDisconnectTimeoutFlag(settings.HostDisconnectTimeout)

	launched, err := bridge.Launch(ctx, bridge.LaunchOptions{
		Label: "deepagents bridge", Source: HarnessID, Sandbox: toolSafeSandboxSession,
		Command: command, Env: env, Port: port, AuthPublicKey: bridgeAuth.PublicKey, // The TS adapter never sets BRIDGE_REPLAY_FROM_DISK: a respawned
		// deepagents bridge resumes through `--resume true` only.
		ReplayFromDisk: false,
		BridgeStateDir: bridgeStateDir, BridgeType: HarnessID, StartupTimeout: timeout,
		ResolveEndpoint: func(ctx context.Context, boundPort int) (harness.PortEndpoint, error) {
			return bridge.ResolveBridgeEndpointOrUnsupported(ctx, sandboxSession, settings.PortEndpoint, boundPort, HarnessID)
		},
	})
	if err != nil {
		return nil, err
	}

	channel := bridge.NewChannel(bridge.ChannelOptions{
		Connect:       bridge.NewBridgeConnectFunc(launched.Endpoint, bridge.BridgeConnectOptions{Name: "deepagents bridge", OpenRetryTimeout: timeout, StartContext: ctx, AuthPrivateKey: bridgeAuth.PrivateKey}),
		Reconnect:     settings.Reconnect,
		KeepAlive:     settings.KeepAlive,
		OnBridgeError: onBridgeErr,
		OnDiagnostic:  onDiagnostic,
	})
	if err := channel.Open(ctx, false); err != nil {
		return nil, err
	}

	sessionArgs.channel = channel
	sessionArgs.proc = launched.Proc
	sessionArgs.bridgePort = launched.Port
	sessionArgs.bridgePrivateKey = bridgeAuth.PrivateKey
	sessionArgs.isResume = isResume
	return newSession(sessionArgs), nil
}
