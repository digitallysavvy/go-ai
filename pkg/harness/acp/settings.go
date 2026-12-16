package acp

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/digitallysavvy/go-ai/pkg/harness"
	"github.com/digitallysavvy/go-ai/pkg/harness/bridge"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
	"github.com/digitallysavvy/go-ai/pkg/providerutils"
	"github.com/digitallysavvy/go-ai/pkg/providerutils/jsonstr"
	"golang.org/x/text/unicode/norm"
)

// SourceType discriminates Source. Mirrors TS `ACPSource`.
type SourceType string

const (
	SourceNPMSimple      SourceType = "npm-simple"
	SourceNPMLocked      SourceType = "npm-locked"
	SourceInstallCommand SourceType = "install-command"
)

// Source is where the ACP implementation binary comes from. Exactly the
// fields matching Type are used. Mirrors TS `ACPSource`.
type Source struct {
	Type SourceType

	// npm-simple
	PackageName    string
	PackageVersion string // optional exact semver; empty means "latest"

	// npm-locked
	PackageJSON  string
	PnpmLockYAML string
	// PnpmWorkspaceYAML is optional. An empty string means "not provided"
	// unless PnpmWorkspaceYAMLSet is true, in which case an empty value is
	// rejected like TS (`pnpmWorkspaceYaml?.length === 0` throws).
	PnpmWorkspaceYAMLSet bool
	PnpmWorkspaceYAML    string

	// install-command
	Command string
}

// PermissionModeTargetType discriminates PermissionModeTarget.
type PermissionModeTargetType string

const (
	PermissionTargetSessionMode         PermissionModeTargetType = "session-mode"
	PermissionTargetSessionConfigOption PermissionModeTargetType = "session-config-option"
)

// PermissionModeTarget is where a harness permission mode routes in the ACP
// implementation. Mirrors TS `ACPPermissionModeTarget`.
type PermissionModeTarget struct {
	Type PermissionModeTargetType
	// session-mode
	ModeID string
	// session-config-option
	ConfigID string
	Value    any // string or bool
}

// PermissionModeMapping maps every harness.PermissionMode to a target (nil =
// explicit no-op for that mode). Mirrors TS `ACPPermissionModeMapping`.
//
// TS also accepts a partial record (a key left out). Such a mapping is part of
// the implementation identity but is otherwise ignored: it is never sent to the
// bridge. Go expresses a left-out key by setting its Unset<Mode> flag; the zero
// value (no flag set) is a complete mapping, so existing callers are unchanged.
type PermissionModeMapping struct {
	AllowReads *PermissionModeTarget
	AllowEdits *PermissionModeTarget
	AllowAll   *PermissionModeTarget
	// UnsetAllowReads, UnsetAllowEdits and UnsetAllowAll mark a mode whose key
	// is absent (TS `undefined`); the target field of a marked mode is
	// ignored. Flags (not a slice) keep the struct comparable with ==.
	UnsetAllowReads bool
	UnsetAllowEdits bool
	UnsetAllowAll   bool
}

// IsComplete reports whether every mode has an entry (a target or an explicit
// nil no-op). Mirrors TS `isCompletePermissionModeMapping`; a nil mapping is
// not complete.
func (m *PermissionModeMapping) IsComplete() bool {
	return m != nil &&
		!m.UnsetAllowReads && !m.UnsetAllowEdits && !m.UnsetAllowAll &&
		validPermissionModeTarget(m.AllowReads) &&
		validPermissionModeTarget(m.AllowEdits) &&
		validPermissionModeTarget(m.AllowAll)
}

// validPermissionModeTarget mirrors TS `isPermissionModeMappingValue`: nil (an
// explicit no-op) or a well-formed target. A session-config-option value must
// be a string or bool.
func validPermissionModeTarget(t *PermissionModeTarget) bool {
	if t == nil {
		return true
	}
	switch t.Type {
	case PermissionTargetSessionMode:
		return true
	case PermissionTargetSessionConfigOption:
		switch t.Value.(type) {
		case string, bool:
			return true
		}
	}
	return false
}

func (m *PermissionModeMapping) isUnset(mode harness.PermissionMode) bool {
	switch mode {
	case harness.PermissionModeAllowReads:
		return m.UnsetAllowReads
	case harness.PermissionModeAllowEdits:
		return m.UnsetAllowEdits
	case harness.PermissionModeAllowAll:
		return m.UnsetAllowAll
	}
	return false
}

// Get returns the target configured for mode (nil if mode is unmapped or
// explicitly a no-op).
func (m *PermissionModeMapping) Get(mode harness.PermissionMode) *PermissionModeTarget {
	if m == nil || m.isUnset(mode) {
		return nil
	}
	switch mode {
	case harness.PermissionModeAllowReads:
		return m.AllowReads
	case harness.PermissionModeAllowEdits:
		return m.AllowEdits
	case harness.PermissionModeAllowAll:
		return m.AllowAll
	}
	return nil
}

// InstructionMappingType discriminates InstructionMapping.
type InstructionMappingType string

const (
	InstructionMappingSessionMeta   InstructionMappingType = "session-meta"
	InstructionMappingLaunchEnvJSON InstructionMappingType = "launch-env-json"
	InstructionMappingFilesystem    InstructionMappingType = "filesystem"
)

// InstructionMapping describes where an ACP implementation accepts native
// session instructions. Mirrors TS `ACPInstructionMapping`.
type InstructionMapping struct {
	Type InstructionMappingType
	// session-meta / launch-env-json
	Path []string
	// launch-env-json
	Variable string
	// filesystem
	FilePath string
}

// OutputSchemaMapping maps structured output JSON Schema to a path below the
// ACP session prompt's `_meta` field. Mirrors TS `ACPOutputSchemaMapping`.
type OutputSchemaMapping struct {
	Path []string
}

// ModelMappingType discriminates ModelMapping.
type ModelMappingType string

const (
	ModelMappingSessionConfigOption ModelMappingType = "session-config-option"
	ModelMappingSessionModel        ModelMappingType = "session-model"
)

// ModelMapping maps the HarnessAgent model identifier to an ACP session
// operation. Mirrors TS `ACPModelMapping`.
type ModelMapping struct {
	Type ModelMappingType `json:"type"`
	Path string           `json:"path"`
}

// ProviderAuthentication configures the ACP implementation to authenticate
// through AI Gateway using a profile of environment values the in-sandbox
// bridge resolves (magic `$source` tokens such as "gateway-api-key" are
// resolved by the unchanged embedded bridge, never on the host). Mirrors TS
// `ACPProviderAuthentication`.
type ProviderAuthentication struct {
	GatewayEnv map[string]any
}

// Authentication identifies the ACP authentication method already selected
// for the implementation (methodId from `authenticate`). Mirrors TS
// `ACPAuthentication`.
type Authentication struct {
	MethodID           string         `json:"methodId"`
	Meta               map[string]any `json:"meta,omitempty"`
	ClientCapabilities map[string]any `json:"clientCapabilities,omitempty"`
}

// MarshalJSON keeps a non-nil empty Meta or ClientCapabilities on the wire:
// TS emits `_meta` whenever `authentication.meta` is not null, so an empty
// record is sent as `{}`.
func (a Authentication) MarshalJSON() ([]byte, error) {
	type wire struct {
		MethodID           string          `json:"methodId"`
		Meta               *map[string]any `json:"meta,omitempty"`
		ClientCapabilities *map[string]any `json:"clientCapabilities,omitempty"`
	}
	w := wire{MethodID: a.MethodID}
	if a.Meta != nil {
		w.Meta = &a.Meta
	}
	if a.ClientCapabilities != nil {
		w.ClientCapabilities = &a.ClientCapabilities
	}
	return jsonstr.StdMarshal(w)
}

// CredentialBrokering builds request transformations from resolved
// credential environments. Mirrors TS `ACPCredentialBrokering`.
type CredentialBrokering func(env, sandboxEnv, headers map[string]string) []harness.RequestTransformation

// CredentialBrokeringErr is CredentialBrokering for implementations whose
// transformation construction can fail (for example an invalid base URL in the
// environment). TS `createCredentialRequestTransformation` throws there and
// the error fails the session start; this form surfaces it the same way.
type CredentialBrokeringErr func(env, sandboxEnv, headers map[string]string) ([]harness.RequestTransformation, error)

// AuthenticationFile is one file materialized under the ACP implementation's
// private home directory before it starts. Mirrors TS `ACPAuthenticationFile`.
type AuthenticationFile struct {
	Path    string
	Content string
}

// AuthenticationFilesFunc mirrors TS `ACPAuthenticationFiles`.
type AuthenticationFilesFunc func(env, sandboxEnv map[string]string, credentialBrokeringAvailable bool) []AuthenticationFile

// HostToolMCPTransport selects the transport for the harness-owned MCP
// server that exposes host tools to the ACP implementation. Mirrors TS
// `ACPHostToolMCPTransport`.
type HostToolMCPTransport string

const (
	HostToolMCPStdio HostToolMCPTransport = "stdio"
	HostToolMCPHTTP  HostToolMCPTransport = "http"
)

// NonTextContentType is a kind of non-text tool model output (produced by a
// tool's toModelOutput transformation) an ACP implementation can deliver to
// its model. Text is always supported. Mirrors the elements of TS
// `nonTextContentTypes` (`'image'`).
type NonTextContentType string

// NonTextContentImage declares that the implementation accepts inline images.
const NonTextContentImage NonTextContentType = "image"

// AskUserQuestionsSettings normalizes an ACP implementation's native
// clarifying-question mechanism into the harness askUserQuestions built-in
// tool. Mirrors TS `ACPAskUserQuestionsSettings`.
type AskUserQuestionsSettings struct {
	RequestMethod string
	// IsNativeToolCall reports whether a native tool-call candidate the
	// bridge could not resolve is actually this implementation's native
	// question mechanism (so it should be suppressed from the harness tool
	// stream rather than surfaced as an unknown dynamic tool call).
	IsNativeToolCall func(nativeToolCall ToolCall) bool
	// FromNativeRequest converts one native question request into a
	// client-executed askUserQuestions tool-call StreamPart, or nil if this
	// request is not (or no longer) an askUserQuestions request. As in TS,
	// the returned call must carry an explicit client-executed flag: set
	// ProviderExecutedOmitted to model an undefined `providerExecuted`,
	// which is rejected.
	FromNativeRequest func(nativeRequest any, nativeToolCall *ToolCall) *harness.ToolCallPart
	// ToNativeResponse converts the harness askUserQuestions tool result
	// back into the implementation's native response shape.
	ToNativeResponse func(nativeRequest any, toolResult types.ToolResultContent) any
	// MatchesNativeRequest correlates a buffered result (submitted before
	// the native request arrived) with a newly observed native request.
	MatchesNativeRequest func(previousNativeRequest, nativeRequest any) bool
}

// Settings configures CreateACP. Mirrors TS `ACPHarnessSettings` (which
// flattens `ACPV1Settings`).
type Settings struct {
	// Version selects the ACP protocol version. Empty and "v1" select the
	// only supported version; any other value makes CreateACP fail with
	// `Unsupported ACP protocol version "<v>"`. Mirrors TS createACP
	// `version`.
	Version string

	// BuiltinTools are the tools the ACP implementation exposes natively.
	// Unlike DeepAgents/OpenCode, ACP has no fixed built-in tool table: it is
	// entirely supplied by the caller (the concrete per-implementation
	// wrapper — Cursor, fx, GitHub Copilot, Grok Build — which is WG12, out
	// of this package's scope).
	BuiltinTools map[string]harness.BuiltinTool

	MCPServers map[string]any
	// IsMcpToolCall classifies an ACP tool call that did not resolve to a
	// host tool as a dynamic MCP tool call. Required: a session fails to
	// start without it (TS 03dac28304 makes it required, "ACP isMcpToolCall
	// must be a function.").
	IsMcpToolCall func(ToolCall) bool
	// ResolveHostToolCall resolves an ACP tool call to the host tool it
	// invokes (host tools are exposed to the ACP agent through the
	// harness-owned MCP server). Required: a session fails to start without
	// it ("ACP resolveHostToolCall must be a function."), since the bridge no
	// longer resolves host tools itself (TS 03dac28304). The Cursor, GitHub
	// Copilot and Grok Build adapters set their own; LegacyResolveHostToolCall
	// keeps the pre-0.6 bridge behavior.
	ResolveHostToolCall ResolveHostToolCallFunc

	Port           int
	PortEndpoint   *harness.PortEndpoint
	StartupTimeout time.Duration
	// HostDisconnectTimeout aborts a running turn when its host disconnects
	// and does not reconnect within this time, so the turn stops spending.
	// A suspended turn is exempt. Zero keeps the turn running until it
	// finishes. Mirrors TS `hostDisconnectTimeoutMs` (a54f0fd8c6).
	HostDisconnectTimeout time.Duration
	Reconnect             bridge.ReconnectOptions
	// KeepAlive is the WebSocket ping interval (TS `keepAliveMs`, 04a8f3837e).
	// Zero uses the default of 20s; a negative value disables the heartbeat
	// (TS `keepAliveMs: 0`). Two unanswered pings with no inbound bytes
	// terminate the socket and trigger the bounded reconnect.
	KeepAlive time.Duration

	// ClientApp overrides the default "ai-sdk-harness-acp"/Version identity
	// sent to the ACP implementation and used in the implementation identity
	// hash. Concrete wrapper adapters normally set their own.
	ClientApp ClientApp

	// HarnessID must be a stable kebab-case identifier (e.g. "cursor").
	HarnessID string

	Auth                             harness.Authentication
	ResolveAuthenticationEnvironment func(ctx context.Context, auth harness.Authentication, env map[string]string) (map[string]string, error)

	Source     Source
	Executable string
	Args       []string
	// ForwardEnv/CredentialEnv/Env must not overlap (validated).
	ForwardEnv          []string
	CredentialEnv       []string
	CredentialBrokering CredentialBrokering
	// CredentialBrokeringErr is the error-returning form of
	// CredentialBrokering; when set it is used instead, and its error fails
	// the session start. Configure at most one of the two.
	CredentialBrokeringErr CredentialBrokeringErr
	AuthenticationFiles    AuthenticationFilesFunc
	// PrepareSandbox prepares runtime-specific sandbox configuration before
	// a bridge process starts, after authentication files have been
	// written. It receives only the restricted sandbox session and is not
	// invoked when reattaching to a live bridge. An error rejects startup
	// without launching the bridge. Mirrors TS `prepareSandbox`
	// (deeb2bfb62); ctx replaces its abortSignal.
	PrepareSandbox       func(ctx context.Context, opts PrepareSandboxOptions) error
	CredentialForwarding harness.CredentialForwarding
	Env                  map[string]string

	Authentication         *Authentication
	ClientCapabilities     map[string]any
	ProviderAuthentication *ProviderAuthentication
	ModelMapping           ModelMapping
	SkillsDirectory        string
	InstructionMapping     *InstructionMapping
	OutputSchemaMapping    *OutputSchemaMapping
	HostToolMCPTransport   HostToolMCPTransport
	// StreamStartFallbackModelID is reported as the model of every
	// stream-start part that carries none. TS wraps the GitHub Copilot
	// harness for this (`withGitHubCopilotGatewayModel`): Copilot's BYOK mode
	// exposes no model over ACP. Empty leaves stream-start parts unchanged.
	StreamStartFallbackModelID string
	// NonTextContentTypes lists the non-text tool model output the ACP
	// implementation can deliver to its model. Text is always supported;
	// undeclared image content is omitted with a bridge stderr warning.
	// Declaring NonTextContentImage also enables image prompts when the ACP
	// agent does not advertise image prompt support. Defaults to none.
	// Mirrors TS `nonTextContentTypes`.
	NonTextContentTypes []NonTextContentType
	AskUserQuestions    *AskUserQuestionsSettings
	// CustomExtensionMethods lists custom ACP extension methods the agent
	// sends as agent-to-client JSON-RPC requests. The bridge forwards each
	// request as a `raw` stream part ({method, params}) and answers `{}`
	// instead of a JSON-RPC method-not-found error. A nil slice omits the
	// bridge key; a non-nil empty slice sends `[]`. Each name must be a
	// non-blank string without control characters and must not be a
	// built-in ACP client method, the askUserQuestions request method, or a
	// JSON-RPC reserved name (also after trimming, NFKC and case folding), and
	// no name may be listed twice ("$/..." or "rpc.*"): the bridge registers a
	// handler per name, and a colliding name could replace the permission
	// or question handler. TS accepts any string (z.string()); the stricter
	// check is a Go-only guard, and the error is returned before any bridge
	// starts. Mirrors TS `customExtensionMethods`.
	CustomExtensionMethods []string
	PermissionModeMapping  *PermissionModeMapping
	// WriteProtectedPaths are paths relative to the session working directory
	// (files or directories) the ACP agent must not write to without host
	// approval. Under the allow-reads and allow-edits permission modes, edit,
	// delete and move permission requests touching these paths always require
	// approval. .agents/skills is always protected. allow-all is unaffected.
	// Entries must be relative, without empty, "." or ".." segments. Mirrors
	// TS `writeProtectedPaths` (6f9d73fd19).
	WriteProtectedPaths []string
	SessionMeta         map[string]any
	// MintBridgeToken is ignored; CreateACP logs a warning when it is set.
	//
	// Deprecated: sandbox bridge authentication now uses an
	// adapter-generated Ed25519 key pair (TS c849d37dac).
	MintBridgeToken harness.MintBridgeTokenCallback
}

// PrepareSandboxOptions is passed to Settings.PrepareSandbox. Mirrors the TS
// `prepareSandbox` options.
type PrepareSandboxOptions struct {
	// Sandbox is the restricted sandbox session.
	Sandbox providerutils.SandboxSession
	// WorkDir is the session working directory.
	WorkDir string
}

// ClientApp identifies the harness adapter to the ACP implementation and
// participates in the implementation identity hash. Mirrors TS `ACPClientApp`.
type ClientApp struct {
	Name    string
	Version string
}

// DefaultClientApp is used when Settings.ClientApp is the zero value.
var DefaultClientApp = ClientApp{Name: "ai-sdk-harness-acp", Version: Version}

// reservedACPClientMethods are the ACP client-side method names the bridge
// already serves (or the protocol reserves); a custom extension method with
// one of these names would replace the built-in handler.
var reservedACPClientMethods = map[string]bool{
	"session/request_permission": true,
	"session/update":             true,
	"fs/read_text_file":          true,
	"fs/write_text_file":         true,
	"terminal/create":            true,
	"terminal/output":            true,
	"terminal/release":           true,
	"terminal/wait_for_exit":     true,
	"terminal/kill":              true,
}

// foldACPMethod maps a method name to the form compared with the reserved
// names: trimmed like JS trim(), Unicode NFKC, lower case. A name that folds
// to a reserved name is rejected even though a case-sensitive exact-match
// handler table would keep it apart: the ACP library that registers the
// handlers (a JS package inside the bridge bundle, not readable here) is not
// known to match exactly.
func foldACPMethod(m string) string {
	return strings.ToLower(norm.NFKC.String(providerutils.JSTrim(m)))
}

// validateCustomExtensionMethods rejects a customExtensionMethods entry the
// bridge must not register: a blank name, a name with a control character
// (including NUL and line breaks), a built-in ACP client method, the
// askUserQuestions request method (each also after trimming, NFKC and case
// folding), a JSON-RPC reserved name, or a name listed twice. TS accepts any
// string; the extra checks are a Go-only guard because the bridge registers
// one handler per name through client.onRequest(name, ...) and how the
// library treats a second registration of one name (replace or reject) could
// not be verified, so a duplicate is rejected rather than relied on.
func validateCustomExtensionMethods(methods []string, askUserQuestionsMethod string) error {
	seen := map[string]bool{}
	foldedAsk := foldACPMethod(askUserQuestionsMethod)
	for _, m := range methods {
		f := foldACPMethod(m)
		invalid := f == "" || seen[m] || strings.HasPrefix(f, "$/") || strings.HasPrefix(f, "rpc.") ||
			reservedACPClientMethods[f] || (foldedAsk != "" && f == foldedAsk)
		seen[m] = true
		if !invalid {
			for _, r := range m {
				if r < 0x20 || (r >= 0x7f && r <= 0x9f) || r == 0x2028 || r == 0x2029 {
					invalid = true
					break
				}
			}
		}
		if invalid {
			b, _ := json.Marshal(m)
			return fmt.Errorf("ACP customExtensionMethods entries must be unique non-blank method names without control characters that do not replace a built-in ACP method; received %s.", b) //nolint:staticcheck // user-facing message in TS style
		}
	}
	return nil
}
