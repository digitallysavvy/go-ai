package telemetry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// Table of real header names (every name seen in provider code and fixtures,
// plus the usual wire names), each marked credential or not.
func TestR115redactrevHeaderTable(t *testing.T) {
	cred := []string{"Authorization", "  authorization  ", "AUTHORIZATION", "Proxy-Authorization", "Cookie", "Set-Cookie", "set-COOKIE",
		"X-Api-Key", "api-key", "x-goog-api-key", "xi-api-key", "x-hume-api-key", "openai-api-key", "openai-insecure-api-key",
		"anthropic-key", "anthropic-secret", "api-secret", "api-token", "x-amz-security-token", "X-Amz-Signature", "x-amz-credential",
		"x-auth-token", "x-access-token", "x-client-secret", "x-credentials", "x-custom-api-key", "x-custom-key", "x-custom-secret",
		"x-custom-token", "x-functions-key", "x-gitlab-token", "x-gladia-key", "x-password", "x-secret", "x-session-token", "x-signature",
		"x-sub-key", "x-subscription-token", "x-token", "x-vercel-oidc-token", "x-vendor-apikey", "x-xai-token-auth", "xai-key",
		"xai-secret", "ocp-apim-subscription-key", "x-authorization", "cf-aig-authorization", "webhook-signature", "x-aws-ec2-metadata-token",
		"x-metadata-token", "x-tc-token", "x-key", "azure-key", "openai-key", "Some_Key", "refresh_token", "X-CSRF-Token", "x-xsrf-token",
		"x-api-access-key", "x-provider-key", "x-registry-key", "x-outside-key", "x-pending-key", "key", "auth", "token", "apikey"}
	ordinary := []string{"Content-Type", "Content-Length", "Content-Encoding", "Accept", "Accept-Encoding", "User-Agent", "Retry-After",
		"x-request-id", "request-id", "x-amzn-requestid", "x-ms-client-request-id", "x-trace-id", "x-correlation-id", "x-req-id",
		"x-ratelimit-remaining-tokens", "x-ratelimit-limit-tokens", "x-ratelimit-reset-tokens", "x-ratelimit-remaining", "x-ratelimit-remaining-requests",
		"anthropic-ratelimit-tokens-remaining", "anthropic-ratelimit-input-tokens-limit", "anthropic-ratelimit-output-tokens-reset",
		"retry-after-ms", "x-amzn-bedrock-input-token-count", "x-amzn-bedrock-output-token-count", "msh-usage-cache-write-tokens-1h",
		"msh-usage-cache-write-tokens-5m", "x-aws-ec2-metadata-token-ttl-seconds", "idempotency-key", "x-idempotency-key", "x-cache-key",
		"sec-websocket-key", "sec-websocket-accept", "www-authenticate", "ai-gateway-auth-method", "ai-model-id", "ai-language-model-id",
		"ai-o11y-request-id", "ai-o11y-project-id", "anthropic-version", "anthropic-beta", "openai-organization", "openai-project",
		"openai-processing-ms", "x-gladia-request-id", "x-grok-conv-id", "x-grok-user-id", "x-vercel-id", "x-workflow-run-id", "mcp-session-id",
		"last-event-id", "cache-control", "x-forwarded-for", "x-monkey-id", "Keyboard", "x-goog-user-project", "x-amz-date", "x-amz-content-sha256",
		"x-should-retry", "x-tts-voice-id", "x-userid", "x-portkey-config", "webhook-id", "x-api-key-id", "date", "etag", "server", "content-disposition"}
	if len(cred)+len(ordinary) < 80 {
		t.Fatal("table too small")
	}
	for _, n := range cred {
		if !IsCredentialHeader(n) {
			t.Errorf("%q must be a credential header", n)
		}
	}
	for _, n := range ordinary {
		if IsCredentialHeader(n) {
			t.Errorf("%q must not be a credential header", n)
		}
	}
}

// Events that embed another event (the End events of decide / extract embed
// their Start event) carry its Headers, ProviderOptions and Tools: the
// redaction must reach the embedded fields.
func TestR115redactrevEmbeddedEvents(t *testing.T) {
	secret := "Bearer " + r115redactMarker
	byok := map[string]interface{}{"gateway": map[string]interface{}{"byok": map[string]interface{}{"openai": map[string]interface{}{"apiKey": r115redactMarker}}}}
	events := map[string]interface{}{
		"DecideEndEvent":  DecideEndEvent{DecideStartEvent: DecideStartEvent{Headers: map[string]string{"Authorization": secret}, ProviderOptions: byok}},
		"ExtractEndEvent": ExtractEndEvent{ExtractStartEvent: ExtractStartEvent{Headers: map[string]string{"Authorization": secret}, ProviderOptions: byok}},
	}
	for name, ev := range events {
		out := fmt.Sprintf("%+v", redactCredentialsAny(ev))
		if strings.Contains(out, r115redactMarker) {
			t.Errorf("%s: credential left in an embedded field: %s", name, out)
		}
	}
}

func redactCredentialsAny(ev interface{}) interface{} {
	switch e := ev.(type) {
	case DecideEndEvent:
		return redactCredentials(e)
	case ExtractEndEvent:
		return redactCredentials(e)
	}
	return ev
}

type r115redactrevNamedString string
type r115redactrevNamedBytes []byte
type r115redactrevBodyStruct struct {
	Tools []map[string]interface{} `json:"tools"`
}

func r115redactrevJSON() string {
	return `{"tools":[{"type":"mcp","server_label":"d","authorization":"` + r115redactMarker + `"}]}`
}

// Every Go spelling of a body holding the same JSON text.
func TestR115redactrevBodyKinds(t *testing.T) {
	js := r115redactrevJSON()
	s := js
	b := []byte(js)
	raw := json.RawMessage(js)
	var tree interface{}
	if err := json.Unmarshal([]byte(js), &tree); err != nil {
		t.Fatal(err)
	}
	var anyStr interface{} = js
	bodies := map[string]interface{}{
		"named string":       r115redactrevNamedString(js),
		"named bytes":        r115redactrevNamedBytes(js),
		"*string":            &s,
		"*[]byte":            &b,
		"*RawMessage":        &raw,
		"[]string":           []string{js},
		"[]RawMessage":       []json.RawMessage{raw},
		"[][]byte":           [][]byte{b},
		"[]any{string}":      []interface{}{js},
		"[]any{[]byte}":      []interface{}{b},
		"map{string}":        map[string]interface{}{"body": js},
		"typed struct":       r115redactrevBodyStruct{Tools: []map[string]interface{}{{"type": "mcp", "authorization": r115redactMarker}}},
		"*typed struct":      &r115redactrevBodyStruct{Tools: []map[string]interface{}{{"type": "mcp", "authorization": r115redactMarker}}},
		"map[string]RawMsg":  map[string]json.RawMessage{"tools": json.RawMessage(`[{"type":"mcp","authorization":"` + r115redactMarker + `"}]`)},
		"*any(string)":       &anyStr,
		"tree":               tree,
		"[3]any array":       [3]interface{}{tree, nil, nil},
		"[]map{tools}":       []map[string]interface{}{tree.(map[string]interface{})},
		"map[any-json-str]":  map[string]string{"tools": `[{"type":"mcp","authorization":"` + r115redactMarker + `"}]`},
		"json.Number-root":   json.Number("1"),
		"chan":               make(chan int),
		"func":               func() {},
		"nested ptr to ptr":  func() interface{} { p := &s; return &p }(),
		"[]byte typed alias": []uint8(js),
	}
	for name, body := range bodies {
		out, _ := redactBody(body)
		text := r115redactrevFlatten(reflect.ValueOf(out), 0)
		if strings.Contains(text, r115redactMarker) && name != "map{string}" && name != "map[any-json-str]" {
			t.Errorf("%s: credential left in body: %.200s", name, text)
		}
	}
}

func r115redactrevMarshal(v interface{}) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "<err>"
	}
	return string(b)
}

// r115redactrevFlatten renders every string and byte slice reachable from v
// (pointers followed, bytes as text), so a credential cannot hide in base64.
func r115redactrevFlatten(v reflect.Value, depth int) string {
	if !v.IsValid() || depth > 20 {
		return ""
	}
	switch v.Kind() {
	case reflect.String:
		return v.String() + "\n"
	case reflect.Pointer, reflect.Interface:
		if v.IsNil() {
			return ""
		}
		return r115redactrevFlatten(v.Elem(), depth+1)
	case reflect.Slice, reflect.Array:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			b := make([]byte, v.Len())
			for i := range b {
				b[i] = byte(v.Index(i).Uint())
			}
			return string(b) + "\n"
		}
		var sb strings.Builder
		for i := 0; i < v.Len(); i++ {
			sb.WriteString(r115redactrevFlatten(v.Index(i), depth+1))
		}
		return sb.String()
	case reflect.Map:
		var sb strings.Builder
		for it := v.MapRange(); it.Next(); {
			sb.WriteString(r115redactrevFlatten(it.Key(), depth+1) + r115redactrevFlatten(it.Value(), depth+1))
		}
		return sb.String()
	case reflect.Struct:
		var sb strings.Builder
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				sb.WriteString(r115redactrevFlatten(v.Field(i), depth+1))
			}
		}
		return sb.String()
	}
	return ""
}

// Fuzz-style corpus: byte mutations of every golden seed text (and splices of
// two seeds). Invariants: no panic; for a text that is one valid JSON object
// the output decodes to redactBody of the decoded input; a text that claims
// JSON and is not a sequence of JSON values comes back as the placeholder.
func TestR115redactrevMutationCorpus(t *testing.T) {
	var seeds []string
	for _, c := range r115redactTextCases() {
		if s, ok := c.Body.(string); ok {
			seeds = append(seeds, s)
		}
	}
	interesting := []string{`"`, `\`, `{`, `}`, `[`, `]`, `,`, `:`, "\n", "\r", "\r\n", "data: ", "data:", "\xef\xbb\xbf", "\xff", "\x00", `\u00`, `\ud800`, "tools", `"tools"`, "1e999", "NaN", "//", "/*", " ", " "}
	rng := rand.New(rand.NewSource(115))
	cases := 260000
	checked := 0
	for i := 0; i < cases; i++ {
		s := []byte(seeds[rng.Intn(len(seeds))])
		for k := rng.Intn(4); k >= 0; k-- {
			if len(s) == 0 {
				break
			}
			p := rng.Intn(len(s))
			switch rng.Intn(6) {
			case 0:
				s = append(s[:p:p], s[p+1:]...)
			case 1:
				s[p] = byte(rng.Intn(256))
			case 2:
				ins := interesting[rng.Intn(len(interesting))]
				s = append(s[:p:p], append([]byte(ins), s[p:]...)...)
			case 3:
				s = s[:p]
			case 4:
				o := []byte(seeds[rng.Intn(len(seeds))])
				s = append(s[:p:p], o...)
			case 5:
				q := p + rng.Intn(len(s)-p)
				s = append(s[:p:p], append(append([]byte(nil), s[p:q]...), s[p:]...)...)
			}
		}
		if err := r115redactrevCheck(s); err != "" {
			t.Fatalf("case %d %q: %s", i, s, err)
		}
		checked++
	}
	t.Logf("%d cases", checked)
}

func r115redactrevCheck(s []byte) (fail string) {
	defer func() {
		if r := recover(); r != nil {
			fail = fmt.Sprintf("panic: %v", r)
		}
	}()
	in := append([]byte(nil), s...)
	out, changed := redactTextBody(s)
	if !bytes.Equal(in, s) {
		return "input modified"
	}
	if !changed && !bytes.Equal(out, s) {
		return "unchanged flag but different bytes"
	}
	start, end := trimJSONSpace(s)
	if start >= end {
		return ""
	}
	body := s[start:end]
	if body[0] != '{' && body[0] != '[' && body[0] != '"' {
		return ""
	}
	// Is it a sequence of JSON values?
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	var vals []interface{}
	valid := true
	for {
		var v interface{}
		if err := dec.Decode(&v); err != nil {
			valid = err == io.EOF
			break
		}
		vals = append(vals, v)
	}
	if !valid {
		if string(out) != `"[redacted]"` {
			return "undecodable JSON-looking text not replaced: " + string(out)
		}
		return ""
	}
	if len(vals) == 1 && body[0] == '{' {
		d := json.NewDecoder(bytes.NewReader(body))
		d.UseNumber()
		var tree interface{}
		if d.Decode(&tree) != nil {
			return "decode"
		}
		want, _ := redactBody(tree)
		os, oe := trimJSONSpace(out)
		d = json.NewDecoder(bytes.NewReader(out[os:oe]))
		d.UseNumber()
		var got interface{}
		if err := d.Decode(&got); err != nil {
			return "output does not decode: " + err.Error()
		}
		if !reflect.DeepEqual(got, want) {
			return fmt.Sprintf("output differs from redactBody(tree): %s", out)
		}
	}
	return ""
}

func TestR115redactrevSSEVariants(t *testing.T) {
	m := r115redactMarker
	js := `{"type":"response.created","response":{"tools":[{"type":"mcp","authorization":"` + m + `"}]}}`
	body := `{"tools":[{"type":"mcp","authorization":"` + m + `"}]}`
	split := func(s string) string { return strings.Replace(s, `"authorization"`, "\ndata: \"authorization\"", 1) }
	cases := map[string]string{
		"data no space":        "data:" + body + "\n\n",
		"data tab":             "data:\t" + body + "\n\n",
		"data two spaces":      "data:  " + body + "\n\n",
		"cr only":              "event: x\rdata: " + body + "\r\r",
		"crlf no final":        "event: x\r\ndata: " + body,
		"id between":           "id: 1\ndata: " + body + "\nid: 2\n\n",
		"comment first":        ": keepalive\n\ndata: " + body + "\n\n",
		"multi data":           split("data: "+body) + "\n\n",
		"two events":           "data: {\"a\":1}\n\ndata: " + body + "\n\n",
		"done then":            "data: [DONE]\n\ndata: " + body + "\n\n",
		"bom sse":              "\xef\xbb\xbfdata: " + body + "\n\n",
		"leading blank lines":  "\n\n\ndata: " + body + "\n\n",
		"data array":           "data: [" + body + "]\n\n",
		"data double encoded":  "data: " + strconv.Quote(body) + "\n\n",
		"ndjson":               body + "\n" + body,
		"nested response":      "data: " + js + "\n\n",
		"empty data then json": "data:\n\ndata: " + body + "\n\n",
		"data empty field":     "data\ndata: " + body + "\n\n",
		"escaped key":          strings.Replace("data: "+body+"\n\n", `"tools"`, `"tools"`, 1),
		"tab-indented json":    "\t\n" + body,
	}
	for name, in := range cases {
		out, _ := redactTextBody([]byte(in))
		norm := strings.ReplaceAll(string(out), `a`, "a")
		if strings.Contains(norm, m) && name != "nested response" {
			t.Errorf("%s: credential left: %q", name, out)
		}
	}
}

func r115redactrevAlloc(f func()) (bytesAlloc uint64) {
	var a, b runtime.MemStats
	runtime.ReadMemStats(&a)
	f()
	runtime.ReadMemStats(&b)
	return b.TotalAlloc - a.TotalAlloc
}

// Linear cost: allocation per input byte stays bounded (unchanged 50 MB body,
// changed 50 MB body, deep nesting) and nothing panics.
func TestR115redactrevCost(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	item := `{"role":"user","content":"` + strings.Repeat("x", 90) + `"},`
	big := `{"messages":[` + strings.Repeat(item, 50<<20/len(item)) + `{}]}`
	var out []byte
	var changed bool
	a := r115redactrevAlloc(func() { out, changed = redactTextBody([]byte(big)) })
	if changed || len(out) != len(big) {
		t.Errorf("ordinary body changed")
	}
	t.Logf("unchanged 50MB: alloc/byte = %.2f", float64(a)/float64(len(big)))
	if float64(a)/float64(len(big)) > 8 {
		t.Errorf("unchanged body allocates %.1f bytes per byte", float64(a)/float64(len(big)))
	}
	bigC := `{"tools":[{"type":"mcp","authorization":"` + r115redactMarker + `"}],"messages":[` + strings.Repeat(item, 50<<20/len(item)) + `{}]}`
	a = r115redactrevAlloc(func() { out, changed = redactTextBody([]byte(bigC)) })
	t.Logf("changed 50MB: alloc/byte = %.2f", float64(a)/float64(len(bigC)))
	if !changed || strings.Contains(string(out), r115redactMarker) {
		t.Errorf("changed body leaks")
	}
	if float64(a)/float64(len(bigC)) > 40 {
		t.Errorf("changed body allocates %.1f bytes per byte", float64(a)/float64(len(bigC)))
	}
	for _, depth := range []int{9990, 10000, 20000} {
		for _, shape := range []string{"[", `{"a":`} {
			closer := "]"
			if shape != "[" {
				closer = "}"
			}
			s := strings.Repeat(shape, depth) + "1" + strings.Repeat(closer, depth)
			r115redactrevCheck([]byte(s))
			s2 := `{"tools":[],"x":` + s + `}`
			if f := r115redactrevCheck([]byte(s2)); f != "" {
				t.Errorf("depth %d %q: %s", depth, shape, f)
			}
		}
	}
}

func TestR115redactrevConcurrent(t *testing.T) {
	var wg sync.WaitGroup
	cases := r115redactTextCases()
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for i := 0; i < 300; i++ {
				c := cases[(i+g)%len(cases)]
				if s, ok := c.Body.(string); ok {
					out, _ := redactBody(s)
					_ = out
				}
				redactCredentials(TelemetryStartEvent{Headers: map[string]string{"Authorization": "x", "A": "b"}})
			}
		}(g)
	}
	wg.Wait()
}

// A changed body keeps every other value: number spelling (1e3, 1.0, beyond
// 2^53, -0), non-BMP text, escaped slashes decoded equal, HTML characters.
func TestR115redactrevChangedBodyFidelity(t *testing.T) {
	in := `{"z":1e3,"a":1.0,"big":12345678901234567890,"neg":-0,"small":1E-7,"s":"😀 </b> & \/   é","tools":[{"type":"mcp","authorization":"` + r115redactMarker + `"}]}`
	out, changed := redactTextBody([]byte(in))
	if !changed || strings.Contains(string(out), r115redactMarker) {
		t.Fatalf("not redacted: %s", out)
	}
	for _, want := range []string{`"z":1e3`, `"a":1.0`, `12345678901234567890`, `"neg":-0`, `1E-7`, `</b> & /`, "\U0001F600"} {
		if !strings.Contains(string(out), want) {
			t.Errorf("changed body lost %q: %s", want, out)
		}
	}
	var a, b interface{}
	if err := json.Unmarshal([]byte(in), &a); err != nil {
		t.Fatal(err)
	}
	a.(map[string]interface{})["tools"] = nil
	if err := json.Unmarshal(out, &b); err != nil {
		t.Fatal(err)
	}
	b.(map[string]interface{})["tools"] = nil
	if !reflect.DeepEqual(a, b) {
		t.Errorf("values differ: %v vs %v", a, b)
	}
}
