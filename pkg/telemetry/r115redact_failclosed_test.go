package telemetry

import "testing"

// A header record, a domain secret, a container or a typed list body that
// the redactor cannot read (a marshaler that panics) is replaced, never
// passed on (the redactor cannot prove it holds no credential). r116
// redact-normal: the unit replaced is the value the redactor read as a whole
// (the args object, the list), not the single member that failed.
func TestR115redactUnreadableValuesFailClosed(t *testing.T) {
	bad := r113revcorePanicker{}
	for name, c := range map[string]struct {
		id   string
		args map[string]interface{}
	}{
		"mcp headers":    {"openai.mcp", map[string]interface{}{"headers": bad}},
		"google headers": {"google.mcp_server", map[string]interface{}{"headers": bad}},
		"secret":         {"openai.code_interpreter", map[string]interface{}{"container": map[string]interface{}{"networkPolicy": map[string]interface{}{"domainSecrets": []interface{}{bad}}}}},
		"environment":    {"openai.shell", map[string]interface{}{"environment": bad}},
	} {
		got, changed := redactProviderToolArgsChanged(c.id, c.args)
		if !changed || len(got) != 0 {
			t.Errorf("%s: %#v changed=%v", name, got, changed)
		}
	}
	if out, changed := redactBody([]interface{}{bad}); !changed || out != redactedToolValue {
		t.Errorf("list body: %#v changed=%v", out, changed)
	}
}
