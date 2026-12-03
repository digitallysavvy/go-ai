package telemetry

import "testing"

// A header record, a domain secret, a container or a typed list body that
// the redactor cannot read (a marshaler that panics) is replaced, never
// passed on (the redactor cannot prove it holds no credential). r116
// redact-normal: the unit replaced is the value the redactor read as a whole
// (the args object, the list), not the single member that failed.
func TestR115redactUnreadableValuesFailClosed(t *testing.T) {
	bad := r113revcorePanicker{}
	// verify-redact-normal: the unreadable member alone is replaced (partial
	// view); its readable neighbours stay.
	for name, c := range map[string]struct {
		id    string
		args  map[string]interface{}
		field func(map[string]interface{}) interface{}
	}{
		"mcp headers":    {"openai.mcp", map[string]interface{}{"headers": bad, "server_label": "x"}, func(m map[string]interface{}) interface{} { return m["headers"] }},
		"google headers": {"google.mcp_server", map[string]interface{}{"headers": bad, "server_label": "x"}, func(m map[string]interface{}) interface{} { return m["headers"] }},
		"secret": {"openai.code_interpreter", map[string]interface{}{"server_label": "x", "container": map[string]interface{}{"networkPolicy": map[string]interface{}{"domainSecrets": []interface{}{bad}}}}, func(m map[string]interface{}) interface{} {
			return m["container"].(map[string]interface{})["networkPolicy"].(map[string]interface{})["domainSecrets"].([]interface{})[0]
		}},
		"environment": {"openai.shell", map[string]interface{}{"environment": bad, "server_label": "x"}, func(m map[string]interface{}) interface{} { return m["environment"] }},
	} {
		got, changed := redactProviderToolArgsChanged(c.id, c.args)
		if !changed || c.field(got) != redactedToolValue || got["server_label"] != "x" && name != "secret" {
			t.Errorf("%s: %#v changed=%v", name, got, changed)
		}
	}
	if out, changed := redactBody([]interface{}{bad}); !changed || out.([]interface{})[0] != redactedToolValue {
		t.Errorf("list body: %#v changed=%v", out, changed)
	}
}
