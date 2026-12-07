package telemetry

// Golden cases shared by the current tree and the 8c5fdb72b export that made
// testdata/r115redact_golden.json: plain data and redactBody only.

import (
	"encoding/json"
	"strings"
)

const r115redactMarker = "R115-MARKER-credential-0123456789"

type r115redactCase struct {
	Name string
	Body interface{}
}

func r115redactTextCases() []r115redactCase {
	m := r115redactMarker
	openaiResponses := `{"model":"gpt-5","input":"hi","tools":[{"type":"mcp","server_label":"docs","server_url":"https://m.example/mcp","authorization":"` + m + `","headers":{"X-Key":"` + m + `","X-Other":"v"}},{"type":"code_interpreter","container":{"type":"auto","network_policy":{"type":"allowlist","allowed_domains":["a.example"],"domain_secrets":[{"domain":"a.example","name":"K","value":"` + m + `"}]}}},{"type":"shell","environment":{"type":"container_auto","network_policy":{"type":"allowlist","domain_secrets":[{"domain":"a.example","name":"K","value":"` + m + `"}]}}},{"type":"function","name":"f","parameters":{"type":"object"}}],"stream":false}`
	interactions := `{"model":"gemini-3","input":"hi","tools":[{"type":"mcp_server","name":"s","url":"https://m.example","headers":{"Authorization":"Bearer ` + m + `"}},{"type":"google_search"}]}`
	gatewayByok := `{"prompt":[{"role":"user","content":"hi"}],"providerOptions":{"gateway":{"byok":{"anthropic":[{"apiKey":"` + m + `"}],"openai":[{"apiKey":"` + m + `"}]},"order":["anthropic"]},"anthropic":{"thinking":{"type":"enabled"}}}}`
	gatewayBatch := `{"requests":[{"custom_id":"1","options":{"prompt":[],"providerOptions":{"gateway":{"byok":{"openai":[{"apiKey":"` + m + `"}]}}}}},{"custom_id":"2","options":{"prompt":[]}}]}`
	gatewayTools := `{"tools":[{"type":"provider","name":"docs","id":"openai.mcp","args":{"serverLabel":"docs","authorization":"` + m + `","headers":{"X-Key":"` + m + `"}}},{"type":"function","name":"f"}]}`
	return []r115redactCase{
		// Ordinary shapes (no credential in a redacted position): unchanged.
		{"openai chat request", `{"model":"gpt-4o","messages":[{"role":"user","content":"caf\u00e9 \u2019 <b> & x"}],"temperature":0.7,"max_tokens":10}`},
		{"openai chat request pretty", "{\n  \"model\": \"gpt-4o\",\n  \"messages\": [\n    {\"role\": \"user\", \"content\": \"hi\"}\n  ]\n}\n"},
		{"openai chat response", `{"id":"chatcmpl-1","object":"chat.completion","created":1,"model":"gpt-4o","choices":[{"index":0,"message":{"role":"assistant","content":"hello","tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{\"tools\":1}"}}]},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":2,"total_tokens":3}}`},
		{"openai chat tools function only", `{"model":"m","tools":[{"type":"function","function":{"name":"f","parameters":{"type":"object","properties":{"authorization":{"type":"string"}}}}}]}`},
		{"openai chat sse", "data: {\"id\":\"1\",\"choices\":[{\"delta\":{\"content\":\"\\u00e9\"}}]}\n\ndata: {\"id\":\"1\",\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"},
		{"anthropic request", `{"model":"claude","max_tokens":10,"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}],"tools":[{"name":"get","description":"d","input_schema":{"type":"object"}}]}`},
		{"anthropic sse", "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\"}}\n\nevent: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"delta\":{\"text\":\"h\"}}\n\nevent: ping\ndata: {}\n\n"},
		{"anthropic sse crlf", "event: ping\r\ndata: {}\r\n\r\n"},
		{"google request", `{"contents":[{"role":"user","parts":[{"text":"hi"}]}],"tools":[{"functionDeclarations":[{"name":"f"}]},{"googleSearch":{}}]}`},
		{"google response", `{"candidates":[{"content":{"parts":[{"text":"x"}]},"finishReason":"STOP"}],"usageMetadata":{"promptTokenCount":1}}`},
		{"bedrock converse", `{"messages":[{"role":"user","content":[{"text":"hi"}]}],"toolConfig":{"tools":[{"toolSpec":{"name":"f"}}]}}`},
		{"embedding request", `{"input":["a","b"],"model":"emb","dimensions":256}`},
		{"image request", `{"prompt":"a \u201cquoted\u201d <b>","n":1,"size":"1024x1024"}`},
		{"json array", `[{"role":"user","content":"hi"},{"role":"assistant","content":"yo"}]`},
		{"json lines no credential", `{"custom_id":"1","body":{"model":"m"}}` + "\n" + `{"custom_id":"2","body":{"model":"m"}}` + "\n"},
		{"json string", `"just a string \u00e9"`},
		{"form body", "a=1&b=caf%C3%A9&api_key_name=x"},
		{"multipart", "--b\r\nContent-Disposition: form-data; name=\"model\"\r\n\r\nwhisper-1\r\n--b\r\nContent-Disposition: form-data; name=\"file\"; filename=\"a.wav\"\r\n\r\nRIFF\\u0000\"tools\"\r\n--b--\r\n"},
		{"binary audio", "RIFF\x00\x00\x00\x00WAVEfmt \x01\x02\xff\xfe\"tools\"\\u0000"},
		{"plain text", "hello world"},
		{"empty", ""},
		{"whitespace", " \n\t "},
		{"number", "42"},
		{"function tool with marker named fields", `{"tools":[{"type":"function","name":"` + m + `"}],"messages":[{"role":"user","content":"` + m + `"}]}`},
		// Credentials in redacted positions.
		{"openai responses wire tools", openaiResponses},
		{"leak at 8c5fdb72b: bom pretty", "\ufeff\n  " + strings.ReplaceAll(openaiResponses, `,"`, ",\n \"") + "\n"},
		{"google interactions mcp_server", interactions},
		{"gateway byok", gatewayByok},
		{"gateway batch byok", gatewayBatch},
		{"gateway forwarded tools", gatewayTools},
		{"leak at 8c5fdb72b: json lines", openaiResponses + "\n" + openaiResponses + "\n"},
		{"leak at 8c5fdb72b: array", "[" + openaiResponses + "]"},
		{"leak at 8c5fdb72b: duplicate keys", `{"tools":` + `[{"type":"mcp","authorization":"` + m + `"}],"tools":[]}`},
		{"leak at 8c5fdb72b: sse", "data: " + openaiResponses + "\n\n"},
		{"leak at 8c5fdb72b: bom", "\ufeff" + openaiResponses},
		{"leak at 8c5fdb72b: escaped key", strings.Replace(openaiResponses, `"tools"`, `"to\u006fls"`, 1)},
	}
}

func r115redactTypedCases() []r115redactCase {
	m := r115redactMarker
	return []r115redactCase{
		{"map openai tools", map[string]interface{}{"model": "m", "tools": []interface{}{map[string]interface{}{"type": "mcp", "authorization": m, "headers": map[string]interface{}{"X": m}}}}},
		{"map function tools", map[string]interface{}{"model": "m", "tools": []interface{}{map[string]interface{}{"type": "function", "name": "f"}}}},
		{"map gateway byok", map[string]interface{}{"providerOptions": map[string]interface{}{"gateway": map[string]interface{}{"byok": map[string]interface{}{"openai": []interface{}{map[string]interface{}{"apiKey": m}}}}}}},
		{"map plain", map[string]interface{}{"model": "m", "n": 1}},
		{"raw json", json.RawMessage(`{"model":"m","tools":[{"type":"mcp","authorization":"` + m + `"}]}`)},
		{"bytes json", []byte(`{"model":"m"}`)},
		{"int", 7},
	}
}
