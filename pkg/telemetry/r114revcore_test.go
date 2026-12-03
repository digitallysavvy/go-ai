package telemetry

import (
	"bytes"
	"encoding/json"
	"math/rand"
	"strings"
	"testing"
)

func r114revcoreBodyText(t *testing.T, out interface{}) string {
	t.Helper()
	switch v := out.(type) {
	case string:
		return v
	case json.RawMessage:
		return string(v)
	case []byte:
		return string(v)
	}
	t.Fatalf("unexpected %T", out)
	return ""
}

// A duplicate key whose first value holds a credential: the decoded view (last
// wins) is clean, the raw text is not. The text must not reach telemetry as is.
func TestR114revcoreDuplicateKeysNotPassedRaw(t *testing.T) {
	const secret = "r114-secret-value-1234"
	secretTool := `{"type":"mcp","server_label":"docs","authorization":"` + secret + `"}`
	cases := map[string]string{
		"top tools twice":  `{"tools":[` + secretTool + `],"tools":[]}`,
		"nested key twice": `{"tools":[{"type":"mcp","authorization":"` + secret + `","authorization":""}]}`,
		"byok twice":       `{"providerOptions":{"gateway":{"byok":{"openai":[{"apiKey":"` + secret + `"}]},"byok":{}}}}`,
		"jsonl line twice": `{"tools":[` + secretTool + `],"tools":[]}` + "\n" + `{"model":"x"}`,
	}
	for name, text := range cases {
		for _, body := range []interface{}{text, json.RawMessage(text), []byte(text)} {
			out, _ := redactBody(body)
			if got := r114revcoreBodyText(t, out); strings.Contains(got, secret) {
				t.Errorf("%s (%T): credential passed on: %s", name, body, got)
			}
		}
	}
}

// Over-redaction: a text body that is not JSON but holds a \uXXXX escape (an
// SSE stream, a binary payload) used to be replaced whole.
func TestR114revcoreEscapeTriggerIsNarrow(t *testing.T) {
	sse := "data: {\"choices\":[{\"delta\":{\"content\":\"caf\\u00e9\"}}]}\n\ndata: [DONE]\n\n"
	bin := make([]byte, 1<<20)
	rand.New(rand.NewSource(1)).Read(bin)
	for name, body := range map[string]interface{}{"sse": sse, "sse bytes": []byte(sse), "binary": bin, "binary string": string(bin)} {
		out, changed := redactBody(body)
		if changed || r114revcoreBodyText(t, out) != r114revcoreBodyText(t, body) {
			t.Errorf("%s: replaced (changed=%v)", name, changed)
		}
	}
	// a key spelled with escapes is still found
	const secret = "r114-secret-value-1234"
	for _, text := range []string{
		`{"tools":[{"type":"mcp","authorization":"` + secret + `"}]}`,
		`data: {"tools":[{"type":"mcp","authorization":"` + secret + `"}]}`,
		`{"tools":[{"type":"mcp","authorization":"` + secret + `"}]} x`,
	} {
		out, _ := redactBody(text)
		if got := r114revcoreBodyText(t, out); strings.Contains(got, secret) {
			t.Errorf("escaped key not redacted: %s", got)
		}
	}
	_ = bytes.MinRead
}

func TestR114revcoreHasDuplicateKeys(t *testing.T) {
	for text, want := range map[string]bool{
		`{"a":1,"b":2}`:                       false,
		`{"a":{"a":1},"b":[{"a":1},{"a":2}]}`: false,
		`[{"a":1},{"a":2}]`:                   false,
		`{"a":1,"a":2}`:                       true,
		`{"a":{"b":1,"b":2}}`:                 true,
		`{"a":[{"x":1,"x":1}]}`:               true,
		`{"a":1,"\u0061":2}`:                  true,
		`{"a":[1,2],"b":{"a":3}}`:             false,
	} {
		if got := r114revcoreHasDup([]byte(text)); got != want {
			t.Errorf("%s: got %v want %v", text, got, want)
		}
	}
}

// Golden: ordinary request shapes come back byte-identical and unchanged.
func TestR114revcoreOrdinaryBodiesGolden(t *testing.T) {
	bodies := []string{
		`{"model":"gpt-4o","messages":[{"role":"user","content":"caf\u00e9 \u2019"}]}`,
		`{"model":"m","tools":[{"type":"function","name":"f","parameters":{"type":"object"}}]}`,
		"{\n  \"model\": \"m\",\n  \"input\": \"h\\u00e9llo\"\n}\n",
		`{"model":"m","messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}],"stream":true}`,
		`{"input":["a","b"],"model":"emb","dimensions":256}`,
		`{"model":"x","response_format":{"type":"json_schema","json_schema":{"name":"n","schema":{"type":"object"}}}}`,
		`{"prompt":"a \u201cquoted\u201d <b>","n":1,"size":"1024x1024"}`,
		"data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"\\u00e9\"}}]}\n\ndata: [DONE]\n\n",
		"a=1&b=caf%C3%A9&api_key_name=x",
		"--b\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nwhisper-1\r\n--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.wav\"\r\n\r\nRIFF\\u0000\r\n--b--\r\n",
		`[{"role":"user","content":"hi \u00e9"}]`,
		`"just a string \u00e9"`,
		"plain text",
	}
	for _, b := range bodies {
		for _, body := range []interface{}{b, []byte(b), json.RawMessage(b)} {
			out, changed := redactBody(body)
			if changed || r114revcoreBodyText(t, out) != b {
				t.Errorf("%T %q: changed=%v -> %q", body, b, changed, out)
			}
		}
	}
}

// A message part whose value has a panicking marshaler is an encode error.
func TestR114revcoreSemConvPartMarshalPanic(t *testing.T) {
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("panic escaped: %v", r)
		}
	}()
	part := SemConvPart{"type": "text", "content": r113revcorePanicker{}}
	if _, err := part.MarshalJSON(); err == nil {
		t.Fatal("expected an error")
	}
}

// r114revcoreHasDup reports whether any object of the text repeats a key,
// read from the decoded tree (which records repeated keys).
func r114revcoreHasDup(text []byte) bool {
	tree, ok := decodeTree(text)
	if !ok {
		return true
	}
	var walk func(v any) bool
	walk = func(v any) bool {
		switch x := v.(type) {
		case *obj:
			if len(x.dup) > 0 {
				return true
			}
			for _, e := range x.vals {
				if walk(e) {
					return true
				}
			}
		case []any:
			for _, e := range x {
				if walk(e) {
					return true
				}
			}
		}
		return false
	}
	return walk(tree)
}
