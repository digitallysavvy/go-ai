package acp

import (
	"fmt"

	"github.com/digitallysavvy/go-ai/pkg/harness/internal/jsstr"
)

// BridgeConfigurationEnv is the environment variable the host serializes
// ACPBridgeConfiguration into for the embedded bridge to read. Mirrors TS
// `ACP_BRIDGE_CONFIGURATION_ENV`.
const BridgeConfigurationEnv = "AI_SDK_ACP_BRIDGE_CONFIGURATION"

// bridgeConfiguration is the non-secret-shaped (secrets travel as plain env
// vars, not in this JSON blob) configuration the host hands the bridge.
// Mirrors TS `ACPBridgeConfiguration`.
type bridgeConfiguration struct {
	Agent                         agentLaunch          `json:"agent"`
	Authentication                *Authentication      `json:"authentication,omitempty"`
	ProviderAuthentication        *bridgeProviderAuth  `json:"providerAuthentication,omitempty"`
	ProviderEnvironment           *map[string]string   `json:"providerEnvironment,omitempty"` // pointer: an empty map must still serialize as {}
	SessionMeta                   map[string]any       `json:"sessionMeta,omitempty"`
	ClientCapabilities            map[string]any       `json:"clientCapabilities,omitempty"`
	AskUserQuestionsRequestMethod string               `json:"askUserQuestionsRequestMethod,omitempty"`
	CustomExtensionMethods        []string             `json:"customExtensionMethods,omitempty"`
	HostToolMCPTransport          HostToolMCPTransport `json:"hostToolMcpTransport,omitempty"`
	NonTextContentTypes           []NonTextContentType `json:"nonTextContentTypes,omitempty"`
	WriteProtectedPaths           []string             `json:"writeProtectedPaths,omitempty"`
}

// MarshalJSON emits sessionMeta, clientCapabilities, customExtensionMethods,
// nonTextContentTypes and writeProtectedPaths
// whenever they are non-nil, even when empty: TS spreads each one under a
// `== null` check, so an empty record or array still reaches the bridge (an
// empty sessionMeta becomes `_meta: {}` on session/new).
func (c bridgeConfiguration) MarshalJSON() ([]byte, error) {
	type wire struct {
		Agent                         agentLaunch           `json:"agent"`
		Authentication                *Authentication       `json:"authentication,omitempty"`
		ProviderAuthentication        *bridgeProviderAuth   `json:"providerAuthentication,omitempty"`
		ProviderEnvironment           *map[string]string    `json:"providerEnvironment,omitempty"`
		SessionMeta                   *map[string]any       `json:"sessionMeta,omitempty"`
		ClientCapabilities            *map[string]any       `json:"clientCapabilities,omitempty"`
		AskUserQuestionsRequestMethod string                `json:"askUserQuestionsRequestMethod,omitempty"`
		CustomExtensionMethods        *[]string             `json:"customExtensionMethods,omitempty"`
		HostToolMCPTransport          HostToolMCPTransport  `json:"hostToolMcpTransport,omitempty"`
		NonTextContentTypes           *[]NonTextContentType `json:"nonTextContentTypes,omitempty"`
		WriteProtectedPaths           *[]string             `json:"writeProtectedPaths,omitempty"`
	}
	w := wire{
		Agent: c.Agent.withArgs(), Authentication: c.Authentication, ProviderAuthentication: c.ProviderAuthentication,
		ProviderEnvironment: c.ProviderEnvironment, AskUserQuestionsRequestMethod: c.AskUserQuestionsRequestMethod,
		HostToolMCPTransport: c.HostToolMCPTransport,
	}
	if c.SessionMeta != nil {
		w.SessionMeta = &c.SessionMeta
	}
	if c.ClientCapabilities != nil {
		w.ClientCapabilities = &c.ClientCapabilities
	}
	if c.CustomExtensionMethods != nil {
		w.CustomExtensionMethods = &c.CustomExtensionMethods
	}
	if c.NonTextContentTypes != nil {
		w.NonTextContentTypes = &c.NonTextContentTypes
	}
	if c.WriteProtectedPaths != nil {
		w.WriteProtectedPaths = &c.WriteProtectedPaths
	}
	return jsstr.Marshal(w)
}

// bridgeProviderAuth mirrors TS `ACPResolvedProviderAuthentication`
// (discriminated union collapsed into one struct for the Go wire encoding).
type bridgeProviderAuth struct {
	Type string         `json:"type"`
	Env  map[string]any `json:"env,omitzero"` // nil: absent (TS undefined); empty non-nil: {}
}

// createBridgeEnvironment mirrors TS `createACPBridgeEnvironment`.
// A caller value JSON cannot encode (a channel, a func, a cycle) comes back
// as an error.
func createBridgeEnvironment(cfg bridgeConfiguration) (map[string]string, error) {
	// TS JSON.stringify: a non-finite number in sessionMeta,
	// clientCapabilities or the provider env is null (encoding/json failed
	// it).
	data, err := jsstr.Marshal(cfg)
	if err != nil {
		return nil, fmt.Errorf("acp: bridge configuration is not JSON-serializable: %w", err)
	}
	return map[string]string{BridgeConfigurationEnv: string(data)}, nil
}

// withArgs returns the launch with a non-nil Args, so the wire carries `[]`
// like TS (`args: z.array(z.string())` is required).
func (a agentLaunch) withArgs() agentLaunch {
	if a.Args == nil {
		a.Args = []string{}
	}
	return a
}
