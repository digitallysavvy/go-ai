package acp

import "testing"

func TestR108kindsProfileWalkersAcceptEveryKind(t *testing.T) {
	gw := gatewayValues{APIKey: "k", BaseURL: "https://x.example"}
	r108kindsRun(t, "resolveProfileValue", 600, func(v interface{}) interface{} {
		return []interface{}{resolveProfileValue(v, gw), resolveProfileValue(map[string]any{"a": v, "b": []any{v, v}}, gw)}
	})
	r108kindsRun(t, "resolveLaunchEnvironment", 600, func(v interface{}) interface{} {
		env, err := resolveLaunchEnvironment(map[string]any{"A": v, "B": v, "C": map[string]any{"d": v}}, gw)
		return []interface{}{env, r108kindsRender(err)}
	})
	r108kindsRun(t, "containsProviderCredential", 600, func(v interface{}) interface{} {
		return []bool{containsProviderCredential(v), containsProviderCredential(map[string]any{"a": v, "b": []any{v, v}})}
	})
}

// rejectCyclicSettings must accept every acyclic value in every setting that
// holds a caller value, including the ones a marshaler hides from the guard.
func TestR108kindsRejectCyclicSettingsAcceptsEveryKind(t *testing.T) {
	target := func(v any) *PermissionModeTarget {
		return &PermissionModeTarget{Type: PermissionTargetSessionConfigOption, ConfigID: "mode", Value: v}
	}
	r108kindsRun(t, "rejectCyclicSettings", 600, func(v interface{}) interface{} {
		m := map[string]any{"a": v, "b": v, "c": []any{v}}
		err := rejectCyclicSettings(Settings{
			ProviderAuthentication: &ProviderAuthentication{GatewayEnv: m},
			ClientCapabilities:     m,
			MCPServers:             m,
			SessionMeta:            m,
			Authentication:         &Authentication{MethodID: "m", Meta: m, ClientCapabilities: m},
			PermissionModeMapping:  &PermissionModeMapping{AllowReads: target(v), AllowEdits: target(m), AllowAll: target([]any{v, v})},
		})
		if err != nil {
			t.Errorf("acyclic %T: %v", v, err)
		}
		return r108kindsRender(err)
	})
}
