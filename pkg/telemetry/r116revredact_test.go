package telemetry

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

const r116Secret = "r116-SECRET-VALUE"

func r116Body() string {
	return `{"model":"m","tools":[{"type":"mcp","server_label":"x","authorization":"` + r116Secret + `"}]}`
}

type r116JSONRaw struct{ raw json.RawMessage }

func (r r116JSONRaw) MarshalJSON() ([]byte, error) { return r.raw, nil }

func TestR116revredactSpellings(t *testing.T) {
	dbl, _ := json.Marshal(r116Body())
	tri, _ := json.Marshal(string(dbl))
	cases := map[string]interface{}{
		"array of double-encoded string": "[" + string(dbl) + "]",
		"array of triple-encoded string": "[" + string(tri) + "]",
		"sse array of string":            "data: [" + string(dbl) + "]\n\n",
		"struct raw wrapper":             r116JSONRaw{json.RawMessage(r116Body())},
		"ptr struct raw wrapper":         &r116JSONRaw{json.RawMessage(r116Body())},
		"list of struct raw wrapper":     []r116JSONRaw{{json.RawMessage(r116Body())}},
		"map named key":                  map[r116Key]interface{}{"tools": []interface{}{map[string]interface{}{"type": "mcp", "authorization": r116Secret}}},
		"jsonl with string line":         r116Body() + "\n" + string(dbl) + "\n",
	}
	for name, body := range cases {
		out, _ := redactBody(body)
		s := fmt.Sprintf("%v", out)
		if b, ok := out.([]byte); ok {
			s = string(b)
		}
		if strings.Contains(s, r116Secret) {
			t.Errorf("LEAK %s: %.200s", name, s)
		}
	}
}

type r116Key string

func TestR116revredactHeaderNames(t *testing.T) {
	cred := []string{"Authorization", "  authorization\t", "AUTHORIZATION", "X-Authorization", "x_authorization", "Proxy-Authorization", "proxy_authorization",
		"x-api-key", "X-API-KEY", "x_api_key", "Api-Key", "API_KEY", "apikey", "ApiKey", "Cookie", "COOKIE", "Set-Cookie", "x-goog-api-key", "X-Amz-Security-Token",
		"xi-api-key", "x-hume-api-key", "x-gladia-key", "x-subscription-token", "X-Api-Access-Key", "Ocp-Apim-Subscription-Key", "cf-aig-authorization",
		"X-aws-ec2-metadata-token", "x-functions-key", "X-Auth-Token", "Api-Token", "Refresh-Token", "X-Amz-Signature", "X-Amz-Credential", "x-access-token",
		"x-tc-token", "X-XAI-Token-Auth", "X-Session-Token", "Magic-Key", "x-gitlab-token", "DeepL-Auth-Key", "X-Client-Secret", "Webhook-Signature", "webhook-signature", "api_key"}
	for _, n := range cred {
		if !IsCredentialHeader(n) {
			t.Errorf("credential header kept: %q", n)
		}
	}
	keep := []string{"x-amzn-bedrock-input-token-count", "X-Amzn-Bedrock-Input-Token-Count", "X-aws-ec2-metadata-token-ttl-seconds", "x-ratelimit-remaining-tokens",
		"X-Ratelimit-Remaining", "Content-Type", "Retry-After", "anthropic-version", "anthropic-beta", "X-Cache-Key", "Idempotency-Key", "Sec-WebSocket-Key",
		"x-request-id", "openai-organization", "User-Agent", "Msh-Usage-Cache-Write-Tokens-1h", "X-Goog-Upload-Offset", "x-trace-id", "mcp-session-id"}
	for _, n := range keep {
		if IsCredentialHeader(n) {
			t.Errorf("ordinary header redacted: %q", n)
		}
	}
}

func TestR116revredactStringListsStayWhenNoCredential(t *testing.T) {
	for _, body := range []string{`["plain","[DONE]","two words"]`, `["{\"model\":\"m\"}"]`, `[{"model":"m"},"x"]`} {
		if out, changed := redactBody(body); changed || out != body {
			t.Errorf("ordinary list body changed: %q -> %v", body, out)
		}
	}
}

type r116NStr string
type r116NBytes []byte
type r116NRaw json.RawMessage
type r116TypedBody struct {
	Model string                   `json:"model"`
	Tools []map[string]interface{} `json:"tools"`
	Fn    func()                   `json:"-"`
	Ch    chan int
}

func TestR116revredactBodyKinds(t *testing.T) {
	text := r116Body()
	s, ns, nb, nr, raw := text, r116NStr(text), r116NBytes(text), r116NRaw(text), json.RawMessage(text)
	ps, pns, pnb, pnr, praw := &s, &ns, &nb, &nr, &raw
	ppns := &pns
	var iface interface{} = pns
	tool := map[string]interface{}{"type": "mcp", "authorization": r116Secret}
	typed := r116TypedBody{Model: "m", Tools: []map[string]interface{}{tool}, Ch: make(chan int)}
	ptyped := &typed
	cases := map[string]interface{}{
		"named string": ns, "named bytes": nb, "named raw": nr, "ptr string": ps, "ptr named string": pns, "ptr ptr named string": ppns,
		"ptr named bytes": pnb, "ptr named raw": pnr, "ptr raw": praw, "iface ptr": iface, "typed struct": typed, "ptr typed struct": ptyped,
		"list of named": []r116NStr{ns}, "list of ptr raw": []*json.RawMessage{praw}, "array of string": [1]string{text},
		"list of typed": []r116TypedBody{typed}, "list of iface": []interface{}{ns, typed}, "ptr list": &[]string{text},
		"map any": map[string]interface{}{"tools": []interface{}{tool}}, "map named key": map[r116Key]interface{}{"tools": []interface{}{tool}},
		"map ptr tools":      map[string]interface{}{"tools": &[]map[string]interface{}{tool}},
		"map typed tools":    map[string]interface{}{"tools": []r116ToolT{{Type: "mcp", Authorization: r116Secret}}},
		"map ptr tool elems": map[string]interface{}{"tools": []*r116ToolT{{Type: "mcp", Authorization: r116Secret}}},
		"typed struct ptr tools": struct {
			Tools *[]*r116ToolT `json:"tools"`
		}{&[]*r116ToolT{{Type: "mcp", Authorization: r116Secret}}},
	}
	for name, body := range cases {
		out, changed := redactBody(body)
		if !changed {
			t.Errorf("%s: unchanged", name)
			continue
		}
		b, err := json.Marshal(out)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if strings.Contains(string(b), r116Secret) || strings.Contains(fmt.Sprintf("%v", out), r116Secret) {
			t.Errorf("LEAK %s: %.200s", name, b)
		}
	}
	// the same bodies with no credential come back as they are (dual oracle)
	clean := `{"model":"m","tools":[{"type":"function","name":"f"}]}`
	cs, cns := clean, r116NStr(clean)
	for name, body := range map[string]interface{}{"string": clean, "ptr string": &cs, "named": cns, "typed": r116TypedBody{Model: "m"}, "raw": json.RawMessage(clean)} {
		if out, changed := redactBody(body); changed {
			t.Errorf("clean %s changed: %v", name, out)
		}
	}
}

type r116ToolT struct {
	Type          string `json:"type"`
	Authorization string `json:"authorization"`
}
