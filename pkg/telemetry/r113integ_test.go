package telemetry

import (
	"encoding/json"
	"strings"
	"testing"
)

// Round 113 (revcore open item): a body text that is not exactly one JSON
// object used to pass through unredacted, so a provider tool credential in
// it reached diagnostic subscribers. Now: JSON Lines are redacted per line,
// anything else that may hold a credential is replaced (fail closed).
func TestR113integNonJSONBodyFailsClosed(t *testing.T) {
	const secret = "r113integ-secret-value"
	raw, _ := json.Marshal(r90carryOpenAIBody(secret))
	s := string(raw)
	cases := map[string]string{
		"jsonl":     s + "\n" + s + "\n",
		"bom":       string(rune(0xFEFF)) + s,
		"truncated": s[:len(s)-2],
		"array":     "[" + s + "]",
		"trailing":  s + " x",
		"escaped":   strings.Replace(s, `"tools"`, `"tools"`, 1),
	}
	for name, text := range cases {
		for _, body := range []interface{}{text, json.RawMessage(text), []byte(text)} {
			out, changed := redactBody(body)
			var got string
			switch v := out.(type) {
			case string:
				got = v
			case json.RawMessage:
				got = string(v)
			case []byte:
				got = string(v)
			default:
				t.Fatalf("%s: %T became %T", name, body, out)
			}
			if !changed || strings.Contains(got, secret) {
				t.Errorf("%s (%T): changed=%v, secret present=%v", name, body, changed, strings.Contains(got, secret))
			}
		}
	}
	// JSON Lines keep every line, redacted.
	out, _ := redactBody(s + "\n" + s + "\n")
	if lines := strings.Split(strings.TrimSpace(out.(string)), "\n"); len(lines) != 2 || !strings.Contains(lines[1], "[redacted]") {
		t.Errorf("jsonl lines: %q", out)
	}
}

// Differential: ordinary bodies without credentials are returned as they are.
func TestR113integOrdinaryBodiesUnchanged(t *testing.T) {
	fn := `{"model":"m","tools":[{"type":"function","name":"f","parameters":{}}]}`
	for name, text := range map[string]string{
		"object without credentials": fn,
		"jsonl without credentials":  fn + "\n" + fn + "\n",
		"plain text":                 "hello world",
		"array without markers":      `[1,2,3]`,
		"form body":                  "a=1&b=2",
	} {
		out, changed := redactBody(text)
		if changed || out.(string) != text {
			t.Errorf("%s: changed=%v out=%q", name, changed, out)
		}
	}
}
