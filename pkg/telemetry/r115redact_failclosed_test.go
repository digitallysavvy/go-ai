package telemetry

import "testing"

// A header record, a domain secret, a container or a typed list body that
// the redactor cannot read (a marshaler that panics) is replaced, never
// passed on (the redactor cannot prove it holds no credential).
func TestR115redactUnreadableValuesFailClosed(t *testing.T) {
	bad := r113revcorePanicker{}
	got, changed := redactOpenAIToolArgs("mcp", map[string]interface{}{"headers": bad}, false)
	if !changed || got["headers"] != redactedToolValue {
		t.Errorf("mcp headers: %#v changed=%v", got["headers"], changed)
	}
	got, changed = redactGoogleMCPServerArgs(map[string]interface{}{"headers": bad})
	if !changed || got["headers"] != redactedToolValue {
		t.Errorf("google headers: %#v changed=%v", got["headers"], changed)
	}
	policy := func(secret interface{}) map[string]interface{} {
		return map[string]interface{}{"container": map[string]interface{}{"networkPolicy": map[string]interface{}{"domainSecrets": []interface{}{secret}}}}
	}
	got, changed = redactOpenAIToolArgs("code_interpreter", policy(bad), false)
	secrets := got["container"].(map[string]interface{})["networkPolicy"].(map[string]interface{})["domainSecrets"].([]interface{})
	if !changed || secrets[0] != redactedToolValue {
		t.Errorf("secret: %#v changed=%v", secrets[0], changed)
	}
	got, changed = redactOpenAIToolArgs("shell", map[string]interface{}{"environment": bad}, false)
	if !changed || got["environment"] != redactedToolValue {
		t.Errorf("environment: %#v changed=%v", got["environment"], changed)
	}
	if out, changed := redactBody([]interface{}{bad}); !changed || out.([]interface{})[0] != redactedToolValue {
		t.Errorf("list body: %#v changed=%v", out, changed)
	}
}
