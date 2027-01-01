package acp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
	"maps"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/harness/harnessutil"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/bridgeauthkeys"
	"github.com/digitallysavvy/go-ai/pkg/harness/internal/posixpath"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	jsonschema "github.com/digitallysavvy/go-ai/pkg/schema"
)

var harnessIDRegexp = regexp.MustCompile(`^[a-z0-9]+(?:-[a-z0-9]+)*$`)

// ReservedMCPServerName is reserved for HarnessAgent tools; Settings.MCPServers
// must not define a server with this name. Mirrors TS
// `"ai-sdk-harness-tools"`.
const ReservedMCPServerName = "ai-sdk-harness-tools"

type acpHarness struct {
	settings  Settings
	impl      implementation
	clientApp ClientApp
	bootstrap *bootstrapCache
	permMap   *PermissionModeMapping
}

// CreateACP returns an ACP harness-v1 adapter wrapping the ACP
// implementation described by settings. Mirrors TS `createACP`
// (`acp-harness.ts`), minus the concrete per-implementation configs (Cursor,
// fx, GitHub Copilot, Grok Build — WG12).
func CreateACP(settings Settings) (harness.Harness, error) {
	if settings.Version != "" && settings.Version != "v1" {
		return nil, fmt.Errorf("Unsupported ACP protocol version %s.", jsonString(settings.Version)) //nolint:staticcheck // matches TS SDK's exact error text
	}
	// Copy the caller's nested containers first: every check below reads the
	// values the harness will later start with.
	if err := cloneCallerSettings(&settings); err != nil {
		return nil, err
	}
	if (settings.CredentialEnv == nil) != (settings.CredentialBrokering == nil && settings.CredentialBrokeringErr == nil) {
		return nil, fmt.Errorf("ACP credentialEnv and credentialBrokering must be configured together.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	if _, reserved := settings.MCPServers[ReservedMCPServerName]; reserved {
		return nil, fmt.Errorf("ACP MCP server name %s is reserved for HarnessAgent tools.", jsonString(ReservedMCPServerName)) //nolint:staticcheck // matches TS SDK's exact error text
	}
	if !harnessIDRegexp.MatchString(settings.HarnessID) {
		return nil, fmt.Errorf("ACP harnessId must be a stable kebab-case identifier; received %s.", jsonString(settings.HarnessID)) //nolint:staticcheck // matches TS SDK's exact error text
	}
	// TS validateACPV1Settings requires both callbacks, after the harnessId
	// check and before the source checks.
	if settings.IsMcpToolCall == nil {
		return nil, errors.New("ACP isMcpToolCall must be a function.") //nolint:staticcheck // matches TS SDK exact error text
	}
	if settings.ResolveHostToolCall == nil {
		return nil, errors.New("ACP resolveHostToolCall must be a function.") //nolint:staticcheck // matches TS SDK exact error text
	}
	// The bridge receives these slices at DoStart: copy them so the values
	// validated here are the values sent, whatever the caller later does to
	// its own slices.
	settings.WriteProtectedPaths = slices.Clone(settings.WriteProtectedPaths)
	settings.CustomExtensionMethods = slices.Clone(settings.CustomExtensionMethods)
	settings.NonTextContentTypes = slices.Clone(settings.NonTextContentTypes)
	// The remaining caller-owned containers that are read after CreateACP
	// returns (the identity hash above and every DoStart) are copied, so a
	// later change to the caller's slices / maps / structs does not change
	// what this harness starts or hashes. The map[string]any settings
	// (MCPServers, ClientCapabilities, SessionMeta, Authentication,
	// ProviderAuthentication, the permission targets) are deep copies.
	settings.Args = slices.Clone(settings.Args)
	settings.ForwardEnv = slices.Clone(settings.ForwardEnv)
	settings.CredentialEnv = slices.Clone(settings.CredentialEnv)
	settings.Env = maps.Clone(settings.Env)
	settings.BuiltinTools = maps.Clone(settings.BuiltinTools)
	if settings.InstructionMapping != nil {
		im := *settings.InstructionMapping
		im.Path = slices.Clone(im.Path)
		settings.InstructionMapping = &im
	}
	if settings.OutputSchemaMapping != nil {
		om := *settings.OutputSchemaMapping
		om.Path = slices.Clone(om.Path)
		settings.OutputSchemaMapping = &om
	}
	if settings.AskUserQuestions != nil {
		// The request method is compared with the custom method names here
		// and sent to the bridge at DoStart: copy the struct so a caller
		// changing it later cannot make the two collide.
		ask := *settings.AskUserQuestions
		settings.AskUserQuestions = &ask
	}
	for _, entry := range settings.WriteProtectedPaths {
		if err := validateWriteProtectedPath(entry); err != nil {
			return nil, err
		}
	}
	if err := validateCustomExtensionMethods(settings.CustomExtensionMethods, askUserQuestionsRequestMethod(settings.AskUserQuestions)); err != nil {
		return nil, err
	}
	impl := newImplementation(settings)
	if err := validateImplementation(impl); err != nil {
		return nil, err
	}
	bridge.WarnMintBridgeTokenIgnored(settings.HarnessID, settings.MintBridgeToken, nil)
	clientApp := settings.ClientApp
	if clientApp == (ClientApp{}) {
		clientApp = DefaultClientApp
	}
	builtinTools := settings.BuiltinTools
	if settings.AskUserQuestions != nil {
		merged := map[string]harness.BuiltinTool{}
		for k, v := range builtinTools {
			merged[k] = v
		}
		std := harness.StandardBuiltinTools()
		merged[string(harness.BuiltinToolAskUserQuestions)] = harness.BuiltinTool{
			Tool: std[harness.BuiltinToolAskUserQuestions], CommonName: harness.BuiltinToolAskUserQuestions,
		}
		builtinTools = merged
	}
	h := &acpHarness{
		settings: settings, impl: impl, clientApp: clientApp, bootstrap: &bootstrapCache{},
		permMap: completePermissionModeMapping(settings.PermissionModeMapping),
	}
	h.settings.BuiltinTools = builtinTools
	return h, nil
}

// completePermissionModeMapping mirrors TS `isCompletePermissionModeMapping`:
// only a mapping with an entry for every mode is used outside the identity.
func completePermissionModeMapping(m *PermissionModeMapping) *PermissionModeMapping {
	if m.IsComplete() {
		return m
	}
	return nil
}

func (h *acpHarness) SpecificationVersion() string { return harness.SpecificationVersion }
func (h *acpHarness) HarnessID() string            { return h.settings.HarnessID }

// SupportsBuiltinToolApprovals is true for every ACP implementation.
func (h *acpHarness) SupportsBuiltinToolApprovals() bool { return true }

// SupportsBuiltinToolFiltering is false: ACP built-in tool filtering is not
// available in this initial ACP v1 implementation (matches TS).
func (h *acpHarness) SupportsBuiltinToolFiltering() bool { return false }

func (h *acpHarness) BuiltinTools() map[string]harness.BuiltinTool { return h.settings.BuiltinTools }

func (h *acpHarness) GetBootstrap(ctx context.Context) (*harness.Bootstrap, error) {
	return h.bootstrap.getBootstrap(ctx, h.settings.HarnessID, h.impl)
}

// resolveInitialGuidanceApplied mirrors TS `resolveACPInitialGuidanceApplied`:
// false for a fresh session, else the persisted flag, true when the state
// lacks it (a state saved before the flag existed already announced its
// guidance).
func resolveInitialGuidanceApplied(isResume bool, persisted *bool) bool {
	if !isResume {
		return false
	}
	return persisted == nil || *persisted
}

// resumeStateData is the adapter-defined `data` payload of lifecycle state.
// Mirrors TS `ACPLifecycleData` (`acp-v1-lifecycle.ts`).
type resumeStateData struct {
	AgentIdentity                string                         `json:"agentIdentity"`
	AuthenticationProfile        *authenticationProfileIdentity `json:"authenticationProfile,omitempty"`
	SandboxCredentialEnvironment map[string]string              `json:"sandboxCredentialEnvironment,omitzero"`
	ACPSessionID                 string                         `json:"acpSessionId,omitempty"`
	Bridge                       *bridgeCoords                  `json:"bridge,omitempty"`
	ColdSession                  *ColdSessionState              `json:"coldSession,omitempty"`
	TurnStartConfig              *TurnStartConfig               `json:"turnStartConfig,omitempty"`
	Recovery                     *recoveryInfo                  `json:"recovery,omitempty"`
	Restoration                  *restorationInfo               `json:"restoration,omitempty"`
	InitialGuidanceApplied       *bool                          `json:"initialGuidanceApplied,omitempty"` // pointer: an explicit false must round-trip (absent means true on resume)
	InstructionsFingerprint      string                         `json:"instructionsFingerprint,omitempty"`
	SkillsDirectory              string                         `json:"skillsDirectory,omitempty"`
}

type bridgeCoords struct {
	Port int `json:"port"`
	// PrivateKey is the host-only bridge authentication key (TS c849d37dac);
	// it never reaches the sandbox.
	PrivateKey      string  `json:"privateKey"`
	LastSeenEventID float64 `json:"lastSeenEventId"`
	SandboxID       string  `json:"sandboxId,omitempty"`
	StateDir        string  `json:"stateDir,omitempty"`
}

// ValidateLifecycleStateData mirrors TS `acpResumeStateSchema` (zod): the data
// must be an object carrying a string `agentIdentity`, well-typed
// bridge coordinates, and enum-valued recovery/restoration markers.
func (h *acpHarness) ValidateLifecycleStateData(data json.RawMessage) error {
	var probe map[string]json.RawMessage
	if err := json.Unmarshal(data, &probe); err != nil || probe == nil {
		return fmt.Errorf("ACP lifecycle state data must be an object.") //nolint:staticcheck // mirrors the TS zod object requirement
	}
	if raw, ok := probe["agentIdentity"]; !ok || !isRawString(raw) {
		return fmt.Errorf("ACP lifecycle state data: agentIdentity must be a string.") //nolint:staticcheck // mirrors the TS zod string requirement
	}
	// zod `.optional()` rejects an explicit null.
	for _, key := range []string{"authenticationProfile", "sandboxCredentialEnvironment", "acpSessionId", "bridge", "coldSession", "turnStartConfig", "recovery", "restoration", "initialGuidanceApplied", "instructionsFingerprint", "skillsDirectory"} {
		if raw, ok := probe[key]; ok && string(bytes.TrimSpace(raw)) == "null" {
			return fmt.Errorf("ACP lifecycle state data: %s must not be null.", key) //nolint:staticcheck // mirrors the TS zod optional
		}
	}
	if err := harnessutil.RejectNullRecordValues(probe, "sandboxCredentialEnvironment"); err != nil {
		return fmt.Errorf("ACP lifecycle state data: %w.", err) //nolint:staticcheck // mirrors the TS zod record
	}
	var v resumeStateData
	if err := json.Unmarshal(data, &v); err != nil {
		return fmt.Errorf("ACP lifecycle state data is invalid: %w", err)
	}
	if b := v.Bridge; b != nil {
		var bridgeProbe map[string]json.RawMessage
		_ = json.Unmarshal(probe["bridge"], &bridgeProbe)
		for _, key := range []string{"port", "privateKey", "lastSeenEventId"} {
			if raw, ok := bridgeProbe[key]; !ok || isJSONNull(raw) {
				return fmt.Errorf("ACP lifecycle state data: bridge.%s is required.", key) //nolint:staticcheck // mirrors the TS zod requirement
			}
		}
		for _, key := range []string{"sandboxId", "stateDir"} {
			if raw, ok := bridgeProbe[key]; ok && isJSONNull(raw) {
				return fmt.Errorf("ACP lifecycle state data: bridge.%s must not be null.", key) //nolint:staticcheck // mirrors the TS zod optional
			}
		}
	}
	if rawProfile, ok := probe["authenticationProfile"]; ok {
		var profile map[string]json.RawMessage
		if err := json.Unmarshal(rawProfile, &profile); err != nil || profile == nil {
			return fmt.Errorf("ACP lifecycle state data: authenticationProfile must be an object.") //nolint:staticcheck // mirrors the TS zod object
		}
		for _, key := range []string{"acpMethodId", "providerMode"} {
			if raw, ok := profile[key]; ok && isJSONNull(raw) {
				return fmt.Errorf("ACP lifecycle state data: authenticationProfile.%s must not be null.", key) //nolint:staticcheck // mirrors the TS zod optional
			}
		}
		if raw, ok := profile["digest"]; !ok || isJSONNull(raw) {
			return fmt.Errorf("ACP lifecycle state data: authenticationProfile.digest is required.") //nolint:staticcheck // mirrors the TS zod requirement
		}
		enums := []struct {
			key      string
			required bool
			nullable bool
			allowed  []string
		}{
			{"providerKind", true, false, []string{"direct", "ai-gateway"}},
			{"providerMode", false, false, []string{"auto", "direct", "ai-gateway"}},
			{"gatewayCredentialSource", false, true, []string{"AI_GATEWAY_API_KEY", "VERCEL_OIDC_TOKEN"}},
		}
		for _, e := range enums {
			raw, present := profile[e.key]
			if !present {
				if e.required {
					return fmt.Errorf("ACP lifecycle state data: authenticationProfile.%s is required.", e.key) //nolint:staticcheck // mirrors the TS zod requirement
				}
				continue
			}
			if e.nullable && string(bytes.TrimSpace(raw)) == "null" {
				continue
			}
			var value string
			if json.Unmarshal(raw, &value) != nil || !slices.Contains(e.allowed, value) {
				return fmt.Errorf("ACP lifecycle state data: authenticationProfile.%s must be one of %s.", e.key, strings.Join(e.allowed, ", ")) //nolint:staticcheck // mirrors the TS zod enum
			}
		}
	}
	if rawRecovery, ok := probe["recovery"]; ok {
		var recovery map[string]json.RawMessage
		_ = json.Unmarshal(rawRecovery, &recovery)
		if raw, ok := recovery["reason"]; !ok || isJSONNull(raw) {
			return fmt.Errorf("ACP lifecycle state data: recovery.reason is required.") //nolint:staticcheck // mirrors the TS zod requirement
		}
	}
	// acpTurnStartConfigSchema / acpColdSessionStateSchema: the persisted start
	// configuration must be well-formed before it is trusted for recovery.
	if raw, ok := probe["turnStartConfig"]; ok {
		if err := validateStartConfigShape(raw, "turnStartConfig", true); err != nil {
			return err
		}
	}
	if raw, ok := probe["coldSession"]; ok {
		if err := validateStartConfigShape(raw, "coldSession", false); err != nil {
			return err
		}
	}
	if r := v.Recovery; r != nil && r.Mode != "disk-replay" && r.Mode != "lossy-rerun" {
		return fmt.Errorf("ACP lifecycle state data: recovery.mode must be 'disk-replay' or 'lossy-rerun'.") //nolint:staticcheck // mirrors the TS zod enum
	}
	if r := v.Restoration; r != nil && r.Method != "resume" && r.Method != "load" {
		return fmt.Errorf("ACP lifecycle state data: restoration.method must be 'resume' or 'load'.") //nolint:staticcheck // mirrors the TS zod enum
	}
	return nil
}

// validateStartConfigShape checks the required, enum and array fields of a
// persisted turnStartConfig (withPrompt) or coldSession object, mirroring the
// zod schemas' `version: literal(1)`, `configurationFingerprint: string`,
// `permissionMode` enum, `prompt` content blocks and `tools`/`builtinTools`
// arrays (`.default([])` accepts only an absent key, not null).
func validateStartConfigShape(raw json.RawMessage, key string, withPrompt bool) error {
	var cfg map[string]json.RawMessage
	if err := json.Unmarshal(raw, &cfg); err != nil || cfg == nil {
		return fmt.Errorf("ACP lifecycle state data: %s must be an object.", key) //nolint:staticcheck // mirrors the TS zod object
	}
	if v, ok := cfg["version"]; !ok || string(bytes.TrimSpace(v)) != "1" {
		return fmt.Errorf("ACP lifecycle state data: %s.version must be 1.", key) //nolint:staticcheck // mirrors the TS zod literal
	}
	if v, ok := cfg["configurationFingerprint"]; !ok || !isRawString(v) {
		return fmt.Errorf("ACP lifecycle state data: %s.configurationFingerprint must be a string.", key) //nolint:staticcheck // mirrors the TS zod string
	}
	var mode string
	if v, ok := cfg["permissionMode"]; !ok || json.Unmarshal(v, &mode) != nil ||
		(mode != string(harness.PermissionModeAllowReads) && mode != string(harness.PermissionModeAllowEdits) && mode != string(harness.PermissionModeAllowAll)) {
		return fmt.Errorf("ACP lifecycle state data: %s.permissionMode must be one of allow-reads, allow-edits, allow-all.", key) //nolint:staticcheck // mirrors the TS zod enum
	}
	for _, name := range []string{"tools", "builtinTools"} {
		if v, ok := cfg[name]; ok {
			var items []json.RawMessage
			if err := json.Unmarshal(v, &items); err != nil || items == nil {
				return fmt.Errorf("ACP lifecycle state data: %s.%s must be an array.", key, name) //nolint:staticcheck // mirrors the TS zod array
			}
		}
	}
	if err := validateStartConfigMembers(cfg, key, !withPrompt); err != nil {
		return err
	}
	if withPrompt {
		var blocks []struct {
			Type     string  `json:"type"`
			Text     *string `json:"text"`
			Data     *string `json:"data"`
			MimeType *string `json:"mimeType"`
		}
		if v, ok := cfg["prompt"]; !ok || json.Unmarshal(v, &blocks) != nil || blocks == nil {
			return fmt.Errorf("ACP lifecycle state data: %s.prompt must be an array of text and image blocks.", key) //nolint:staticcheck // mirrors the TS zod array
		}
		for _, b := range blocks {
			validText := b.Type == "text" && b.Text != nil
			validImage := b.Type == "image" && b.Data != nil && b.MimeType != nil
			if !validText && !validImage {
				return fmt.Errorf("ACP lifecycle state data: %s.prompt must be an array of text and image blocks.", key) //nolint:staticcheck // mirrors the TS zod array
			}
		}
	}
	return nil
}

func isJSONNull(raw json.RawMessage) bool { return string(bytes.TrimSpace(raw)) == "null" }

func unsupported(harnessID, message string) error {
	return harness.NewCapabilityUnsupportedError(message, harnessID, nil)
}

func unsupportedCause(harnessID, message string, cause error) error {
	return harness.NewCapabilityUnsupportedError(message, harnessID, cause)
}

// acpRespawnStrategy mirrors TS `ACPRespawnStrategy`: the process-loss
// recovery tier chosen when a live attach to a persisted bridge coordinate
// fails (or no coordinate was persisted). Exactly one of disk-replay,
// lossy-rerun or cold-restore applies.
type acpRespawnStrategy struct {
	mode acpRecoveryMode
	// reason (disk-replay/lossy-rerun only): recorded on the resumeStateData
	// for the NEXT lifecycle snapshot's `recovery.reason`, and, for
	// lossy-rerun, sent as the bridge's `recoveryMode.reason`.
	reason string
	// afterSeq (disk-replay only): the cursor a respawned bridge should
	// resume its channel replay from.
	afterSeq float64
	// turnStartConfig (lossy-rerun/cold-restore only): the persisted,
	// fingerprint-validated configuration to restart the turn/session with.
	turnStartConfig *TurnStartConfig
	// acpSessionID (lossy-rerun/cold-restore only): the native ACP session
	// id the respawned bridge should resume or load.
	acpSessionID string
}

type acpRecoveryMode string

const (
	acpRecoveryDiskReplay  acpRecoveryMode = "disk-replay"
	acpRecoveryLossyRerun  acpRecoveryMode = "lossy-rerun"
	acpRecoveryColdRestore acpRecoveryMode = "cold-restore"
)

func (h *acpHarness) DoStart(ctx context.Context, opts harness.StartOptions) (harness.Session, error) {
	settings := h.settings
	if opts.BuiltinToolFiltering != nil {
		return nil, unsupported(settings.HarnessID, "ACP built-in tool filtering is not available in this initial ACP v1 implementation.")
	}
	if err := rejectCyclicSettings(settings); err != nil {
		return nil, err
	}
	permissionMode := opts.PermissionMode
	if permissionMode == "" {
		permissionMode = harness.PermissionModeAllowAll
	}
	// An unknown mode maps to no target, which reads as "keep the adapter's
	// default": refuse it before any session is created.
	if !permissionMode.Valid() {
		return nil, harness.NewHarnessError(fmt.Sprintf("%s: invalid permissionMode %q; use 'allow-reads', 'allow-edits' or 'allow-all'.", settings.HarnessID, string(permissionMode)), nil)
	}
	processEnv := harnessutil.ProcessEnv()

	var authenticationEnvironment map[string]string
	if settings.ResolveAuthenticationEnvironment != nil {
		var err error
		authenticationEnvironment, err = settings.ResolveAuthenticationEnvironment(ctx, settings.Auth, processEnv)
		if err != nil {
			return nil, err
		}
	} else {
		authenticationEnvironment = resolveAuthenticationEnvironment(settings.Auth, processEnv)
	}

	compat := resolveProviderAuthenticationCompatibility(settings.Auth, settings.ProviderAuthentication, authenticationEnvironment)
	agentIdentity, err := createAgentIdentity(agentIdentityInput{
		HarnessID: settings.HarnessID, Implementation: h.impl, ClientApp: h.clientApp,
		ClientCapabilities: settings.ClientCapabilities, ModelMapping: settings.ModelMapping,
		ProviderAuthentication: compat, PermissionModeMapping: h.settings.PermissionModeMapping,
		NonTextContentTypes: settings.NonTextContentTypes,
	})
	if err != nil {
		return nil, err
	}
	authProfile, err := createAuthenticationProfileIdentity(settings.Authentication, compat)
	if err != nil {
		return nil, err
	}
	resolvedProviderAuth, err := resolveProviderAuthentication(settings.Auth, settings.ProviderAuthentication, h.clientApp, authenticationEnvironment, compat)
	if err != nil {
		return nil, err
	}

	sandboxSession := opts.SandboxSession
	toolSafeSandboxSession := harness.GetRestrictedSandboxSession(sandboxSession)
	networkSession, isNetwork := harness.AsNetworkSandboxSession(sandboxSession)
	var sandboxID string
	if isNetwork {
		sandboxID = networkSession.ID()
	}
	if err := bridge.ValidateBridgeSandboxSettings(sandboxSession, sandboxID, settings.Port, settings.PortEndpoint, nil, settings.HarnessID); err != nil {
		return nil, err
	}

	// Mirrors TS `startOptions.continueFrom ?? startOptions.resumeFrom?.continueFrom`.
	continueFrom := opts.ContinueFrom
	if continueFrom == nil && opts.ResumeFrom != nil {
		continueFrom = opts.ResumeFrom.ContinueFrom
	}
	isContinue := continueFrom != nil
	isResume := isContinue || opts.ResumeFrom != nil
	var lifecycleData json.RawMessage
	var lifecycleHarnessID string
	switch {
	case continueFrom != nil:
		lifecycleData, lifecycleHarnessID = continueFrom.Data, continueFrom.HarnessID
	case opts.ResumeFrom != nil:
		lifecycleData, lifecycleHarnessID = opts.ResumeFrom.Data, opts.ResumeFrom.HarnessID
	}
	var resumeData resumeStateData
	if len(lifecycleData) > 0 {
		if err := json.Unmarshal(lifecycleData, &resumeData); err != nil {
			return nil, fmt.Errorf("ACP lifecycle state data is invalid: %w", err)
		}
		if lifecycleHarnessID != settings.HarnessID {
			return nil, fmt.Errorf("ACP lifecycle state was produced by harness %s, but this harness is %s.", jsonString(lifecycleHarnessID), jsonString(settings.HarnessID)) //nolint:staticcheck // matches TS SDK's exact error text
		}
		if resumeData.AgentIdentity != agentIdentity {
			return nil, fmt.Errorf("ACP lifecycle state is incompatible with the configured agent.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if resumeData.AuthenticationProfile == nil || !authProfile.matchesDigest(resumeData.AuthenticationProfile.Digest) {
			return nil, fmt.Errorf("ACP lifecycle state is incompatible with the configured authentication profile.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		if coords := resumeData.Bridge; coords != nil && coords.SandboxID != "" && sandboxID != "" && coords.SandboxID != sandboxID {
			return nil, fmt.Errorf("ACP lifecycle state belongs to sandbox %s, not %s.", jsonString(coords.SandboxID), jsonString(sandboxID)) //nolint:staticcheck // matches TS SDK's exact error text
		}
	}

	implEnv := map[string]string{}
	for k, v := range processEnv {
		implEnv[k] = v
	}
	for k, v := range authenticationEnvironment {
		implEnv[k] = v
	}
	implementationEnvironment := resolveImplementationEnvironment(h.impl, implEnv, authenticationEnvironment)
	sandboxImplementationEnvironment := implementationEnvironment
	sandboxProviderAuthEnvironment := resolvedProviderAuth.Env
	var sandboxProviderEnvironment map[string]string
	credentialEnvironmentVariables := uniqueStrings(append(append([]string{}, settings.CredentialEnv...), "AI_GATEWAY_API_KEY", "VERCEL_OIDC_TOKEN"))
	credentialForwardingEnvironmentVariables := uniqueStrings(append(append([]string{}, credentialEnvironmentVariables...), providerCredentialEnvironmentVariables(resolvedProviderAuth)...))
	var sandboxCredentialEnvironment map[string]string

	if settings.CredentialBrokering != nil || settings.CredentialBrokeringErr != nil {
		if adder, ok := sandboxSession.(harness.RequestTransformationAdder); ok {
			providerEnvironment, err := resolveProviderEnvironment(resolvedProviderAuth, h.clientApp)
			if err != nil {
				return nil, err
			}
			brokeringEnvironment := map[string]string{}
			for k, v := range implementationEnvironment {
				brokeringEnvironment[k] = v
			}
			for k, v := range providerEnvironment {
				brokeringEnvironment[k] = v
			}
			sandboxCredentialEnvironment, err = harnessutil.ResolveSandboxCredentialEnvironment(ctx, harnessutil.CredentialForwardingOptions{
				Environment: brokeringEnvironment, CredentialEnvironmentVariables: credentialForwardingEnvironmentVariables,
				CredentialForwarding:                 settings.CredentialForwarding,
				PreviousSandboxCredentialEnvironment: resumeData.SandboxCredentialEnvironment,
			})
			if err != nil {
				return nil, err
			}
			merged := map[string]string{}
			for k, v := range brokeringEnvironment {
				merged[k] = v
			}
			for k, v := range sandboxCredentialEnvironment {
				merged[k] = v
			}
			sandboxImplementationEnvironment = merged
			var transformations []harness.RequestTransformation
			if settings.CredentialBrokeringErr != nil {
				transformations, err = settings.CredentialBrokeringErr(brokeringEnvironment, sandboxImplementationEnvironment, opts.Headers)
				if err != nil {
					return nil, err
				}
			} else {
				transformations = settings.CredentialBrokering(brokeringEnvironment, sandboxImplementationEnvironment, opts.Headers)
			}
			if len(transformations) > 0 {
				if err := adder.AddRequestTransformations(ctx, transformations); err != nil {
					return nil, err
				}
			}
			if resolvedProviderAuth.Type == "ai-gateway" {
				sandboxProviderEnvironment = map[string]string{}
			}
		}
	}
	if settings.CredentialForwarding != nil && sandboxProviderEnvironment == nil && resolvedProviderAuth.Type == "ai-gateway" {
		sandboxProviderEnvironment, err = resolveProviderEnvironment(resolvedProviderAuth, h.clientApp)
		if err != nil {
			return nil, err
		}
	}
	if sandboxProviderEnvironment != nil {
		merged := map[string]string{}
		for k, v := range sandboxImplementationEnvironment {
			merged[k] = v
		}
		for k, v := range sandboxProviderEnvironment {
			merged[k] = v
		}
		sandboxImplementationEnvironment = merged
		filtered := map[string]string{}
		for k, v := range resolvedProviderAuth.Env {
			if k != "AI_SDK_ACP_GATEWAY_API_KEY" && k != "AI_SDK_ACP_GATEWAY_BASE_URL" {
				filtered[k] = v
			}
		}
		sandboxProviderAuthEnvironment = filtered
	}

	sandboxHomeDir, err := harnessutil.ResolveSandboxHomeDir(ctx, toolSafeSandboxSession)
	if err != nil {
		return nil, err
	}
	stateDirectory := harness.StateDirectoryPath(sandboxHomeDir)
	resolvedBridgeDir := stateDirectory + "/" + bootstrapDir(settings.HarnessID)
	agent := resolveAgentLaunch(resolvedBridgeDir, h.impl)
	workDir := opts.SessionWorkDir
	privateSessionDir := resolvePrivateSessionDirectory(stateDirectory, opts.SessionID)
	implementationHomeDir := sandboxHomeDir
	if agent.Home != "" {
		implementationHomeDir = agent.Home
	}
	skillsDir := settings.SkillsDirectory
	if skillsDir == "" {
		skillsDir = DefaultSkillsDirectory
	}
	skillsDirectory, err := resolveSkillsDirectory(implementationHomeDir, settings.SkillsDirectory)
	if err != nil {
		return nil, err
	}
	bridgeStateDir := privateSessionDir + "/bridge"

	builtinToolCatalog := serializeBuiltinTools(settings.BuiltinTools)
	onBridgeErr := bridge.CreateBridgeErrorHandler(settings.HarnessID, opts.SessionID)
	var onDiagnostic func(bridge.OutboundMessage)
	if opts.Observability != nil {
		onDiagnostic = bridge.ReportDiagnostic(opts.Observability.Report, opts.SessionID)
	}

	sessionArgs := sessionParams{
		sessionID: opts.SessionID, harnessID: settings.HarnessID,
		modelMapping: settings.ModelMapping, streamStartFallbackModelID: settings.StreamStartFallbackModelID, sessionMeta: settings.SessionMeta,
		instructionMapping: settings.InstructionMapping, outputSchemaMapping: settings.OutputSchemaMapping,
		askUserQuestions: settings.AskUserQuestions, agentIdentity: agentIdentity,
		authenticationProfile: authProfile, builtinTools: builtinToolCatalog,
		permissionMode: permissionMode, permissionModeMapping: h.permMap, mcpServers: settings.MCPServers,
		isMcpToolCall: settings.IsMcpToolCall, resolveHostToolCall: settings.ResolveHostToolCall, sandbox: toolSafeSandboxSession,
		homePath: implementationHomeDir, skillsDir: skillsDir, skillsDirectory: skillsDirectory,
		sandboxID: sandboxID, sandboxCredentialEnvironment: sandboxCredentialEnvironment,
		reconnect: settings.Reconnect, bridgeStateDir: bridgeStateDir,
		debug: debugConfig(opts.Observability), instructionsFingerprint: resumeData.InstructionsFingerprint,
	}
	sessionArgs.initialGuidanceApplied = resolveInitialGuidanceApplied(isResume, resumeData.InitialGuidanceApplied)

	// Attach to a still-running bridge when coordinates are known (TS's
	// first recovery attempt). On failure, fall through to process-loss
	// recovery: disk-replay/lossy-rerun for a continued turn, cold-restore
	// for a plain resume. Mirrors TS's `isResume` block in `doStart`.
	var respawnStrategy *acpRespawnStrategy
	if isResume {
		if len(lifecycleData) == 0 {
			return nil, fmt.Errorf("ACP lifecycle state data is missing.") //nolint:staticcheck // matches TS SDK's exact error text
		}
		coords := resumeData.Bridge
		if coords == nil && isContinue {
			return nil, unsupported(settings.HarnessID,
				"ACP continuation state does not contain bridge coordinates required for replay or process-loss rerun.")
		}
		if coords != nil {
			sess, attachErr := attachToRunningBridge(ctx, sandboxSession, settings, coords, isContinue, resumeData, onBridgeErr, onDiagnostic, sessionArgs)
			if attachErr == nil {
				return sess, nil
			}
			if isContinue {
				// Unlike the other adapters (TS `.catch(() => null)`), ACP
				// propagates a failed event-log read: the attach error is
				// replaced by it, exactly as the TS catch block does.
				logText, readErr := toolSafeSandboxSession.ReadTextFile(ctx, providerutils.SandboxReadTextFileOptions{Path: bridgeStateDir + "/event-log.ndjson"})
				if readErr != nil {
					return nil, readErr
				}
				if harnessutil.ClassifyDiskLog(logText) == harnessutil.DiskLogReplay {
					respawnStrategy = &acpRespawnStrategy{mode: acpRecoveryDiskReplay, reason: "completed coherent event log", afterSeq: coords.LastSeenEventID}
				} else {
					if resumeData.TurnStartConfig == nil || resumeData.ACPSessionID == "" {
						return nil, unsupportedCause(settings.HarnessID,
							"ACP process-loss recovery is unavailable because the lifecycle state does not contain the persisted turn start configuration and ACP session identifier.",
							attachErr)
					}
					if err := validateTurnStartConfig(*resumeData.TurnStartConfig, validateTurnStartConfigInput{
						AuthenticationProfile: authProfile, SessionMeta: settings.SessionMeta,
						InstructionMapping: settings.InstructionMapping, OutputSchemaMapping: settings.OutputSchemaMapping,
						ModelMapping: settings.ModelMapping, BuiltinTools: builtinToolCatalog,
						PermissionModeMapping: h.permMap, MCPServers: settings.MCPServers,
					}); err != nil {
						return nil, err
					}
					respawnStrategy = &acpRespawnStrategy{
						mode: acpRecoveryLossyRerun, reason: "event log not replayable",
						turnStartConfig: resumeData.TurnStartConfig, acpSessionID: resumeData.ACPSessionID,
					}
				}
			}
		}
		if !isContinue {
			if resumeData.ColdSession == nil || resumeData.ACPSessionID == "" {
				return nil, unsupported(settings.HarnessID,
					"Cold ACP session restoration requires persisted cold-session configuration and an ACP session identifier.")
			}
			cfg, err := validateColdSessionConfiguration(*resumeData.ColdSession, validateColdSessionConfigurationInput{
				PermissionMode: permissionMode, AuthenticationProfile: authProfile, SessionMeta: settings.SessionMeta,
				InstructionMapping: settings.InstructionMapping, OutputSchemaMapping: settings.OutputSchemaMapping,
				ModelMapping: settings.ModelMapping, BuiltinTools: builtinToolCatalog,
				PermissionModeMapping: h.permMap, MCPServers: settings.MCPServers, Debug: debugConfig(opts.Observability),
			})
			if err != nil {
				return nil, err
			}
			respawnStrategy = &acpRespawnStrategy{mode: acpRecoveryColdRestore, turnStartConfig: &cfg, acpSessionID: resumeData.ACPSessionID}
		}
	}

	forwardedImplementationEnvironment := sandboxImplementationEnvironment
	if sandboxCredentialEnvironment == nil {
		forwardedImplementationEnvironment, err = harnessutil.ApplyCredentialForwarding(ctx, harnessutil.CredentialForwardingOptions{
			Environment: sandboxImplementationEnvironment, CredentialEnvironmentVariables: credentialForwardingEnvironmentVariables,
			CredentialForwarding: settings.CredentialForwarding,
		})
		if err != nil {
			return nil, err
		}
	}
	if (settings.CredentialBrokering != nil || settings.CredentialBrokeringErr != nil) && sandboxCredentialEnvironment == nil {
		env := map[string]string{}
		for k, v := range sandboxImplementationEnvironment {
			env[k] = v
		}
		for k, v := range resolvedProviderAuth.Env {
			env[k] = v
		}
		forwarded := map[string]string{}
		for k, v := range forwardedImplementationEnvironment {
			forwarded[k] = v
		}
		for k, v := range sandboxProviderAuthEnvironment {
			forwarded[k] = v
		}
		harnessutil.WarnCredentialBrokeringUnavailable(harnessutil.WarnCredentialBrokeringUnavailableOptions{
			Environment: env, ForwardedEnvironment: forwarded,
			CredentialEnvironmentVariables: append(append([]string{}, credentialForwardingEnvironmentVariables...), "AI_SDK_ACP_GATEWAY_API_KEY"),
		})
	}

	if settings.AuthenticationFiles != nil {
		files := settings.AuthenticationFiles(implementationEnvironment, forwardedImplementationEnvironment, sandboxCredentialEnvironment != nil)
		if err := writeAuthenticationFiles(ctx, toolSafeSandboxSession, implementationHomeDir, files); err != nil {
			return nil, err
		}
	}
	if settings.PrepareSandbox != nil {
		// TS startOptions.abortSignal?.throwIfAborted() before and after:
		// the abort reason.
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
		if err := settings.PrepareSandbox(ctx, PrepareSandboxOptions{Sandbox: toolSafeSandboxSession, WorkDir: workDir}); err != nil {
			return nil, err
		}
		if ctx.Err() != nil {
			return nil, context.Cause(ctx)
		}
	}

	port, err := bridge.ResolveBridgePortOrUnsupported(sandboxSession, settings.Port, settings.HarnessID)
	if err != nil {
		return nil, err
	}
	bridgeAuth := bridgeauthkeys.New()

	if _, err := toolSafeSandboxSession.Run(ctx, providerutils.SandboxProcessOptions{
		Command: "mkdir -p " + harnessutil.ShellQuote(workDir) + " " + harnessutil.ShellQuote(bridgeStateDir),
	}); err != nil {
		return nil, err
	}

	env := map[string]string{}
	for k, v := range forwardedImplementationEnvironment {
		env[k] = v
	}
	var bridgeProviderAuthentication *bridgeProviderAuth
	if resolvedProviderAuth.Type != "" {
		bridgeProviderAuthentication = &bridgeProviderAuth{Type: resolvedProviderAuth.Type, Env: resolvedProviderAuth.GatewayEnv}
	}
	var providerEnvironment *map[string]string
	if sandboxProviderEnvironment != nil {
		providerEnvironment = &map[string]string{}
	}
	bridgeEnvironment, err := createBridgeEnvironment(bridgeConfiguration{
		Agent: agent, Authentication: settings.Authentication, ProviderAuthentication: bridgeProviderAuthentication,
		ProviderEnvironment: providerEnvironment, SessionMeta: settings.SessionMeta,
		ClientCapabilities: settings.ClientCapabilities, AskUserQuestionsRequestMethod: askUserQuestionsRequestMethod(settings.AskUserQuestions),
		HostToolMCPTransport: settings.HostToolMCPTransport, NonTextContentTypes: settings.NonTextContentTypes,
		WriteProtectedPaths: settings.WriteProtectedPaths, CustomExtensionMethods: settings.CustomExtensionMethods,
	})
	if err != nil {
		return nil, err
	}
	for k, v := range bridgeEnvironment {
		env[k] = v
	}
	for k, v := range sandboxProviderAuthEnvironment {
		env[k] = v
	}
	env[bridge.EnvAuthPublicKey] = bridgeAuth.PublicKey
	env[bridge.EnvWSPort] = fmt.Sprint(port)

	command := "node " + harnessutil.ShellQuote(resolvedBridgeDir+"/bridge.mjs") +
		" --workdir " + harnessutil.ShellQuote(workDir) +
		" --bridge-state-dir " + harnessutil.ShellQuote(bridgeStateDir) +
		" --bridge-type " + harnessutil.ShellQuote(settings.HarnessID) +
		harnessutil.HostDisconnectTimeoutFlag(settings.HostDisconnectTimeout)

	timeout := settings.StartupTimeout
	if timeout <= 0 {
		timeout = bridge.DefaultStartupTimeout
	}
	launched, err := bridge.Launch(ctx, bridge.LaunchOptions{
		Label: settings.HarnessID + " ACP bridge", Source: settings.HarnessID, Sandbox: toolSafeSandboxSession,
		Command: command, Env: env, Port: port, AuthPublicKey: bridgeAuth.PublicKey,
		BridgeStateDir: bridgeStateDir, BridgeType: settings.HarnessID, StartupTimeout: timeout,
		ReplayFromDisk: respawnStrategy != nil && respawnStrategy.mode == acpRecoveryDiskReplay,
		ResolveEndpoint: func(ctx context.Context, boundPort int) (harness.PortEndpoint, error) {
			return bridge.ResolveBridgeEndpointOrUnsupported(ctx, sandboxSession, settings.PortEndpoint, boundPort, settings.HarnessID)
		},
	})
	if err != nil {
		return nil, err
	}

	channelOpts := bridge.ChannelOptions{
		Connect:       bridge.NewBridgeConnectFunc(launched.Endpoint, bridge.BridgeConnectOptions{Name: settings.HarnessID + " ACP bridge", OpenRetryTimeout: timeout, StartContext: ctx, AuthPrivateKey: bridgeAuth.PrivateKey}),
		Decode:        decodeOutbound,
		Reconnect:     settings.Reconnect,
		KeepAlive:     settings.KeepAlive,
		OnBridgeError: onBridgeErr,
		OnDiagnostic:  onDiagnostic,
	}
	resumeChannel := false
	if respawnStrategy != nil && respawnStrategy.mode == acpRecoveryDiskReplay {
		channelOpts.InitialLastSeenEventID = respawnStrategy.afterSeq
		resumeChannel = true
	}
	channel := bridge.NewChannel(channelOpts)
	if err := channel.Open(ctx, resumeChannel); err != nil {
		return nil, err
	}

	var coldRestoration string
	if respawnStrategy != nil && respawnStrategy.mode == acpRecoveryColdRestore {
		startMsg := StartMessage{
			StartBase: bridge.StartBase{
				Tools: respawnStrategy.turnStartConfig.Tools, PermissionMode: permissionMode,
				Debug: debugConfig(opts.Observability),
			},
			Prompt: []ContentBlock{}, BuiltinTools: builtinToolCatalog, PermissionModeMapping: h.permMap,
			TurnStartConfig: *respawnStrategy.turnStartConfig,
			RecoveryMode:    &RecoveryMode{Type: "cold-restore", ACPSessionID: respawnStrategy.acpSessionID},
		}
		if settings.InstructionMapping != nil {
			startMsg.InstructionMapping = settings.InstructionMapping
		}
		if settings.MCPServers != nil {
			startMsg.MCPServers = settings.MCPServers
		}
		method, err := restoreColdACPSession(ctx, channel, settings.HarnessID, startMsg)
		if err != nil {
			channel.BeginClose()
			if !channel.IsClosed() {
				_ = channel.Send(bridge.DestroyCommand{})
			}
			_ = launched.Proc.Kill()
			channel.Close()
			return nil, err
		}
		coldRestoration = method
	}

	sessionArgs.channel = channel
	sessionArgs.proc = launched.Proc
	sessionArgs.bridgePort = launched.Port
	sessionArgs.bridgePrivateKey = bridgeAuth.PrivateKey
	sessionArgs.isResume = isResume
	sessionArgs.acpSessionID = resumeData.ACPSessionID
	switch {
	case respawnStrategy != nil && (respawnStrategy.mode == acpRecoveryLossyRerun || respawnStrategy.mode == acpRecoveryColdRestore):
		sessionArgs.turnStartConfig = respawnStrategy.turnStartConfig
	default:
		sessionArgs.turnStartConfig = resumeData.TurnStartConfig
	}
	sessionArgs.turnInFlight = respawnStrategy != nil && (respawnStrategy.mode == acpRecoveryDiskReplay || respawnStrategy.mode == acpRecoveryLossyRerun)
	if respawnStrategy != nil && (respawnStrategy.mode == acpRecoveryDiskReplay || respawnStrategy.mode == acpRecoveryLossyRerun) {
		sessionArgs.recoveryStatus = &recoveryInfo{Mode: string(respawnStrategy.mode), Reason: respawnStrategy.reason}
	}
	// TS leaves recoveryStatus undefined here (cold-restore or fresh): a stale
	// persisted `recovery` marker is not carried into the next snapshot.
	if coldRestoration != "" {
		sessionArgs.restoration = &restorationInfo{Method: coldRestoration}
	} else if resumeData.Restoration != nil {
		sessionArgs.restoration = &restorationInfo{Method: resumeData.Restoration.Method}
	}
	sessionArgs.replayOnly = respawnStrategy != nil && respawnStrategy.mode == acpRecoveryDiskReplay
	sessionArgs.lossyRerun = respawnStrategy != nil && respawnStrategy.mode == acpRecoveryLossyRerun
	return newSession(sessionArgs), nil
}

func debugConfig(o *harness.Observability) *harness.DebugConfig {
	if o == nil {
		return nil
	}
	return o.Debug
}

func askUserQuestionsRequestMethod(s *AskUserQuestionsSettings) string {
	if s == nil {
		return ""
	}
	return s.RequestMethod
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// writeAuthenticationFiles mirrors TS `writeACPAuthenticationFiles`: every path
// must be relative without traversal, all files are written under homePath,
// then restricted to the owner with `chmod 600` (they hold credentials).
func writeAuthenticationFiles(ctx context.Context, sandbox providerutils.SandboxSession, homePath string, files []AuthenticationFile) error {
	targetPaths := make([]string, len(files))
	for i, f := range files {
		traversal := false
		for _, segment := range strings.Split(f.Path, "/") {
			if segment == ".." {
				traversal = true
			}
		}
		if f.Path == "" || posixpath.IsAbs(f.Path) || traversal {
			return fmt.Errorf("ACP authentication file path must be relative without traversal: %s.", jsonString(f.Path)) //nolint:staticcheck // matches TS SDK's exact error text
		}
		targetPaths[i] = posixpath.Join(homePath, f.Path)
	}
	for i, f := range files {
		if err := sandbox.WriteTextFile(ctx, providerutils.SandboxWriteTextFileOptions{
			Path: targetPaths[i], Content: f.Content,
		}); err != nil {
			return err
		}
	}
	if len(targetPaths) == 0 {
		return nil
	}
	quoted := make([]string, len(targetPaths))
	for i, p := range targetPaths {
		quoted[i] = harnessutil.ShellQuote(p)
	}
	result, err := sandbox.Run(ctx, providerutils.SandboxProcessOptions{Command: "chmod 600 -- " + strings.Join(quoted, " ")})
	if err != nil {
		return err
	}
	if result.ExitCode != 0 {
		suffix := ""
		if result.Stderr != "" {
			suffix = ": " + result.Stderr
		}
		return fmt.Errorf("Failed to secure ACP authentication files (exit %d)%s", result.ExitCode, suffix) //nolint:staticcheck // matches TS SDK's exact error text
	}
	return nil
}

// serializeBuiltinTools mirrors TS `serializeBuiltinTools`. Iterates in
// sorted tool-name order for deterministic wire output (Go map iteration is
// randomized; TS `Object.entries` follows insertion order, which callers
// cannot observe here anyway once tools live in a Go map).
func serializeBuiltinTools(tools map[string]harness.BuiltinTool) []BuiltinToolMapping {
	names := make([]string, 0, len(tools))
	for name := range tools {
		names = append(names, name)
	}
	sort.Strings(names)
	out := make([]BuiltinToolMapping, 0, len(tools))
	for _, name := range names {
		tool := tools[name]
		m := BuiltinToolMapping{ToolName: name, NativeName: tool.NativeName, Title: tool.Title, ToolUseKind: string(tool.ToolUseKind)}
		if schema, ok := jsonschema.ParametersMap(tool.Parameters); ok {
			m.InputSchema = schema
		}
		out = append(out, m)
	}
	return out
}

// validateWriteProtectedPath is TS validateWriteProtectedPath (6f9d73fd19): an
// entry is a non-blank relative path with no NUL and no empty, "." or ".."
// segment.
func validateWriteProtectedPath(entry string) error {
	invalid := providerutils.JSTrim(entry) == "" || strings.ContainsRune(entry, 0) || strings.HasPrefix(entry, "/")
	if !invalid {
		for _, segment := range strings.Split(entry, "/") {
			if segment == "" || segment == "." || segment == ".." {
				invalid = true
				break
			}
		}
	}
	if invalid {
		return fmt.Errorf("ACP writeProtectedPaths entries must be relative paths inside the working directory without \".\" or \"..\" segments; received %s.", jsonString(entry)) //nolint:staticcheck // matches TS SDK's exact error text
	}
	return nil
}

// maxACPSettingWork bounds the values the JSON form of one setting repeats
// inside containers it re-enters (cycleguard.Budget; a plain setting of any
// size is not limited).
var maxACPSettingWork = cycleguard.WorkLimit

// rejectCyclicSettings returns an error for a setting that contains itself.
// The identity digests and the turn-start fingerprint canonically encode
// these values, and that encoding panics on a cycle; a start fails with an
// error instead, before any of them is computed.
func rejectCyclicSettings(settings Settings) error {
	type setting struct {
		name  string
		value any
	}
	// Authentication, PermissionModeMapping and PermissionModeTarget
	// implement json.Marshaler, and cycleguard.Check treats a marshaler as a
	// leaf (the json view), so the caller-supplied values they hold are
	// checked on their own: stableStringifySorted panics on a cycle there.
	var hidden []setting
	if a := settings.Authentication; a != nil {
		if a.Meta != nil {
			hidden = append(hidden, setting{"authentication.meta", a.Meta})
		}
		if a.ClientCapabilities != nil {
			hidden = append(hidden, setting{"authentication.clientCapabilities", a.ClientCapabilities})
		}
	}
	if pm := settings.PermissionModeMapping; pm != nil {
		for _, t := range []*PermissionModeTarget{pm.AllowReads, pm.AllowEdits, pm.AllowAll} {
			if t != nil && t.Value != nil {
				hidden = append(hidden, setting{"permissionModeMapping", t.Value})
			}
		}
	}
	// Check also lets through what cannot be encoded: a cycle behind a
	// marshaler, a function or channel, an invalid json.Number. The digests
	// encode every one of these values and panic on such an encoding error, so
	// each is encoded here and a failure ends the start with an error.
	// providerAuthentication and clientCapabilities are not encoded by a digest
	// as they are, so a value there has to be acyclic and within the budget.
	digested := map[string]bool{"mcpServers": true, "sessionMeta": true, "authentication": true,
		"permissionModeMapping": true, "modelMapping": true, "instructionMapping": true, "outputSchemaMapping": true}
	// A value that shares one container by many paths has a JSON text of
	// 2^k bytes: count it first (the pre-pass of the budget) and fail closed
	// instead of encoding it. Every setting is counted, the two that no digest
	// encodes as well (the bridge environment and the initialize request do).
	tooShared := func(c setting) error {
		if cycleguard.JSONExceeds(c.value, maxACPSettingWork) {
			return fmt.Errorf("ACP %s is too large: its JSON form repeats shared containers (more than %d values inside them)", c.name, maxACPSettingWork)
		}
		return nil
	}
	encodable := func(c setting) error {
		if err := tooShared(c); err != nil {
			return err
		}
		if _, err := encodeNoEscape(c.value); err != nil {
			return fmt.Errorf("ACP %s is not JSON-serializable: %w", c.name, err)
		}
		return nil
	}
	for _, c := range hidden {
		if err := cycleguard.Check(c.value); err != nil {
			return fmt.Errorf("ACP %s: %w", c.name, err)
		}
		if err := encodable(c); err != nil {
			return err
		}
	}
	// The input schema of a builtin tool is sent in the turn start
	// configuration (serializeBuiltinTools reads nothing else that holds a
	// container): it has to be acyclic and within the budget like the rest.
	var builtin []setting
	for _, name := range slices.Sorted(maps.Keys(settings.BuiltinTools)) {
		if p := settings.BuiltinTools[name].Parameters; p != nil {
			builtin = append(builtin, setting{"builtinTools." + name + ".parameters", p})
		}
	}
	for _, c := range append(builtin, []setting{
		{"providerAuthentication", settings.ProviderAuthentication},
		{"clientCapabilities", settings.ClientCapabilities},
		{"mcpServers", settings.MCPServers},
		{"sessionMeta", settings.SessionMeta},
		{"authentication", settings.Authentication},
		{"permissionModeMapping", settings.PermissionModeMapping},
		{"modelMapping", settings.ModelMapping},
		{"instructionMapping", settings.InstructionMapping},
		{"outputSchemaMapping", settings.OutputSchemaMapping},
	}...) {
		if err := cycleguard.Check(c.value); err != nil {
			return fmt.Errorf("ACP %s: %w", c.name, err)
		}
		check := tooShared
		if digested[c.name] {
			check = encodable
		}
		if err := check(c); err != nil {
			return err
		}
	}
	return nil
}
