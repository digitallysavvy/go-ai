package acp

import (
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/digitallysavvy/go-ai/pkg/internal/cycleguard"
)

// gatewayValues are the AI Gateway values a provider-authentication profile
// resolves against. Mirrors TS `ACPGatewayValues`.
type gatewayValues struct {
	APIKey           string
	BaseURL          string
	ClientAppName    string
	ClientAppVersion string
}

var trailingSlashes = regexp.MustCompile(`/+$`)

// resolveProfileValue mirrors TS `resolveACPProfileValue`: it resolves the
// `$source` tokens of a provider-authentication profile against the gateway
// values.
//
// The profile is the caller's own map. A map or slice that contains itself
// (or is nested past cycleguard.MaxDepth) is kept as it is at that point, and
// resolveLaunchEnvironment rejects it.
func resolveProfileValue(value any, gw gatewayValues) any {
	return resolveProfileValuePath(value, gw, cycleguard.New())
}

func resolveProfileValuePath(value any, gw gatewayValues, path *cycleguard.Path) any {
	ref, err := path.Enter(value)
	if err != nil {
		return value
	}
	defer path.Leave(ref)
	switch v := value.(type) {
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = resolveProfileValuePath(item, gw, path)
		}
		return out
	case []string:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = item
		}
		return out
	case map[string]string:
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = item
		}
		return out
	case map[string]any:
		if source, ok := v["$source"].(string); ok {
			prefix, _ := v["prefix"].(string)
			suffix, _ := v["suffix"].(string)
			resolved := prefix + resolveProfileSource(source, gw)
			if ensure, ok := v["ensureSuffix"].(string); ok {
				normalized := trailingSlashes.ReplaceAllString(resolved, "")
				if strings.HasSuffix(normalized, ensure) {
					return normalized
				}
				return normalized + ensure
			}
			return resolved + suffix
		}
		out := make(map[string]any, len(v))
		for k, item := range v {
			out[k] = resolveProfileValuePath(item, gw, path)
		}
		return out
	}
	return value
}

func resolveProfileSource(source string, gw gatewayValues) string {
	switch source {
	case "gateway-api-key":
		return gw.APIKey
	case "gateway-base-url":
		return gw.BaseURL
	case "gateway-authorization":
		return "Bearer " + gw.APIKey
	case "client-app":
		return gw.ClientAppName + "/" + gw.ClientAppVersion
	case "client-app-name":
		return gw.ClientAppName
	case "client-app-version":
		return gw.ClientAppVersion
	}
	// TS resolveSource returns undefined for any other $source string, which
	// the template literal writes as "undefined".
	return "undefined"
}

// resolveLaunchEnvironment mirrors TS `resolveACPLaunchEnvironment` for an
// AI Gateway profile: the profile resolves to an object whose values become
// environment variables (non-strings are JSON-encoded).
func resolveLaunchEnvironment(profile map[string]any, gw gatewayValues) (map[string]string, error) {
	if err := cycleguard.Check(profile); err != nil {
		if errors.Is(err, cycleguard.ErrTooDeep) {
			return nil, errors.New("ACP profile data must not be nested more than 10000 levels deep.") //nolint:staticcheck // matches the other profile errors
		}
		return nil, errors.New("ACP profile data must not contain a reference cycle.") //nolint:staticcheck // matches the other profile errors
	}
	// The resolve below copies and the launch environment encodes every path
	// through shared containers: a profile that repeats them is refused.
	if cycleguard.JSONExceeds(profile, maxACPSettingWork) {
		return nil, fmt.Errorf("ACP profile data is too large: its JSON form repeats shared containers (more than %d values inside them).", maxACPSettingWork) //nolint:staticcheck // matches the other profile errors
	}
	resolved, ok := resolveProfileValue(profile, gw).(map[string]any)
	if !ok {
		return nil, errors.New("ACP profile data must resolve to an object.") //nolint:staticcheck // matches TS SDK's exact error text
	}
	out := make(map[string]string, len(resolved))
	for k, v := range resolved {
		if s, ok := v.(string); ok {
			out[k] = s
			continue
		}
		// TS JSON.stringify(value): <, > and & literal, NaN / +-Inf null.
		data, err := encodeNoEscape(v)
		if err != nil {
			return nil, err
		}
		out[k] = data
	}
	return out, nil
}

// resolveProviderEnvironment mirrors TS `resolveProviderEnvironment`: the
// concrete launch environment for an AI Gateway provider profile, or an empty
// map for any other authentication type.
func resolveProviderEnvironment(resolved resolvedProviderAuthentication, clientApp ClientApp) (map[string]string, error) {
	if resolved.Type != "ai-gateway" {
		return map[string]string{}, nil
	}
	apiKey, ok := resolved.Env["AI_SDK_ACP_GATEWAY_API_KEY"]
	if !ok {
		return nil, fmt.Errorf("ACP resolved environment value %s is unavailable.", "AI_SDK_ACP_GATEWAY_API_KEY") //nolint:staticcheck // matches TS SDK's exact error text
	}
	baseURL, ok := resolved.Env["AI_SDK_ACP_GATEWAY_BASE_URL"]
	if !ok {
		return nil, fmt.Errorf("ACP resolved environment value %s is unavailable.", "AI_SDK_ACP_GATEWAY_BASE_URL") //nolint:staticcheck // matches TS SDK's exact error text
	}
	return resolveLaunchEnvironment(resolved.GatewayEnv, gatewayValues{
		APIKey: apiKey, BaseURL: baseURL, ClientAppName: clientApp.Name, ClientAppVersion: clientApp.Version,
	})
}

// providerCredentialEnvironmentVariables mirrors TS
// `resolveACPProviderCredentialEnvironmentVariables`: the profile keys whose
// resolved value carries the gateway credential.
func providerCredentialEnvironmentVariables(resolved resolvedProviderAuthentication) []string {
	if resolved.Type != "ai-gateway" {
		return nil
	}
	var names []string
	for name, value := range resolved.GatewayEnv {
		if containsProviderCredential(value) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

// containsProviderCredential reports whether the profile value carries the
// gateway credential. A value that contains itself (or is nested past
// cycleguard.MaxDepth) is treated as carrying it: the answer decides which
// variables are kept out of the forwarded environment, so the safe answer when
// the value cannot be read in full is yes.
func containsProviderCredential(value any) bool {
	return containsProviderCredentialPath(value, cycleguard.New())
}

func containsProviderCredentialPath(value any, path *cycleguard.Path) bool {
	// done remembers the containers searched without finding the credential:
	// a value that shares one container by many paths (a Go caller can build
	// one) is searched once per container (the answer for a container does not
	// depend on the path to it).
	done := path.Done()
	tok, skip := done.Visit(value, path)
	if skip {
		return false
	}
	ref, err := path.Enter(value)
	if err != nil {
		return true
	}
	defer path.Leave(ref)
	switch v := value.(type) {
	case []any:
		for _, item := range v {
			if containsProviderCredentialPath(item, path) {
				return true
			}
		}
	case map[string]any:
		if source, ok := v["$source"]; ok {
			return source == "gateway-api-key" || source == "gateway-authorization"
		}
		for _, item := range v {
			if containsProviderCredentialPath(item, path) {
				return true
			}
		}
	}
	done.Finish(tok, path)
	return false
}
