package provider

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestR103integOrdinarySettingsSurviveValueRules: the round-103 value-based
// credential rules must keep ordinary settings: a NAME=value string whose
// name is not a credential (mode=fast), a "key=value" label string outside a
// header or query context, and a {name, value} pair whose name is a setting
// ({name: "temperature", value: 0.2}), in a struct field, a map member and a
// list.
func TestR103integOrdinarySettingsSurviveValueRules(t *testing.T) {
	type pair struct {
		Name  string      `json:"name"`
		Value interface{} `json:"value"`
	}
	type cfg struct {
		Mode   string            `json:"mode"`
		Label  string            `json:"label"`
		Labels []string          `json:"labels"`
		Tags   map[string]string `json:"tags"`
		Params []pair            `json:"params"`
		Extra  map[string]interface{}
	}
	value := cfg{
		Mode:   "mode=fast",
		Label:  "key=value",
		Labels: []string{"key=value", "mode=fast"},
		Tags:   map[string]string{"t": "key=value"},
		Params: []pair{{"temperature", 0.2}},
		Extra:  map[string]interface{}{"param": map[string]interface{}{"name": "temperature", "value": 0.2}, "label": "key=value"},
	}
	b, err := json.Marshal(SerializableConfig(value))
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{`"mode":"mode=fast"`, `"label":"key=value"`, `"labels":["key=value","mode=fast"]`, `"tags":{"t":"key=value"}`,
		`"params":[{"name":"temperature","value":0.2}]`, `"param":{"name":"temperature","value":0.2}`} {
		if !strings.Contains(got, want) {
			t.Errorf("%s dropped from %s", want, got)
		}
	}
	if strings.Count(got, `"key=value"`) != 4 {
		t.Errorf("key=value strings: %s", got)
	}
}

// TestR103integBareKeyAssignmentStillDroppedInAssignmentLists is the negative
// case: in header lines, query / parameter strings, environment lists and
// name / value pairs a bare "key" still names a credential.
func TestR103integBareKeyAssignmentStillDroppedInAssignmentLists(t *testing.T) {
	const secret = "s3cr3tvalue42"
	cases := []map[string]interface{}{
		{"Headers": []string{"key: " + secret}},
		{"Env": []string{"KEY=" + secret}},
		{"EnvVars": []string{"key=" + secret}},
		{"Params": []string{"key=" + secret}},
		{"Query": "key=" + secret},
		{"ExtraQueryParams": "a=1&key=" + secret},
		{"Route": "/v1/models?key=" + secret},
		{"Pairs": []map[string]interface{}{{"name": "key", "value": secret}}},
		{"Label": "token=" + secret},
		{"Label": "X-Api-Key: " + secret},
	}
	for _, c := range cases {
		b, err := json.Marshal(SerializableConfig(c))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), secret) {
			t.Errorf("credential serialized: %v -> %s", c, b)
		}
	}
}
