package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"reflect"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Hand ports of the remaining packages/gateway/src/gateway-language-model.test.ts
// doGenerate cases (warnings, abortSignal, file part encoding, provider
// options, file data encoding). The TS mock answers with a raw `content`
// object and prompt_tokens usage; Go decodes V4 results, so the V4 body
// tsgwV4Body (or one with the TS warnings added) is used and the result text
// is not asserted where the TS case does not assert it either.

// tsgwReqJSON decodes the request body of the last request.
func tsgwReqJSON(t *testing.T, rt *tsgwTransport) map[string]interface{} {
	t.Helper()
	b, err := io.ReadAll(rt.last(t).Body)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]interface{}
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func tsgwGenerate(t *testing.T, body string, opts *provider.GenerateOptions) (*types.GenerateResult, *tsgwTransport) {
	t.Helper()
	rt := &tsgwTransport{body: body}
	if opts.Prompt.Messages == nil {
		opts.Prompt = tsgwTestPrompt
	}
	res, err := tsgwLM(t, rt).DoGenerate(context.Background(), opts)
	if err != nil {
		t.Fatal(err)
	}
	return res, rt
}

func tsgwJSONEq(t *testing.T, got interface{}, want string) {
	t.Helper()
	var w interface{}
	if err := json.Unmarshal([]byte(want), &w); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, w) {
		g, _ := json.Marshal(got)
		t.Fatalf("got %s, want %s", g, want)
	}
}

func TestTSPortLanguageModelGenerateWarnings(t *testing.T) {
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should forward warnings returned by the gateway
	t.Run("forward warnings", func(t *testing.T) {
		body := `{"content":[{"type":"text","text":"Hello, World!"}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{"total":4},"outputTokens":{"total":30}},` +
			`"warnings":[{"type":"compatibility","feature":"maxOutputTokens","details":"lowered to 38000"},{"type":"other","message":"from provider"}]}`
		res, _ := tsgwGenerate(t, body, &provider.GenerateOptions{})
		want := []types.Warning{
			{Type: "compatibility", Feature: "maxOutputTokens", Details: "lowered to 38000"},
			{Type: "other", Message: "from provider"},
		}
		if !reflect.DeepEqual(res.Warnings, want) {
			t.Fatalf("warnings = %+v", res.Warnings)
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should default warnings to an empty array when absent
	t.Run("default warnings empty", func(t *testing.T) {
		body := `{"content":[{"type":"text","text":"Hello"}],"finishReason":{"unified":"stop"},"usage":{"inputTokens":{"total":4},"outputTokens":{"total":30}}}`
		res, _ := tsgwGenerate(t, body, &provider.GenerateOptions{})
		if res.Warnings == nil || len(res.Warnings) != 0 {
			t.Fatalf("warnings = %#v, want a non-nil empty slice", res.Warnings)
		}
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > should remove abortSignal from the request body
	t.Run("abortSignal not in request body", func(t *testing.T) {
		// Go has no abortSignal option; the caller's cancelable context is the equivalent.
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		rt := &tsgwTransport{body: tsgwV4Body}
		if _, err := tsgwLM(t, rt).DoGenerate(ctx, &provider.GenerateOptions{Prompt: tsgwTestPrompt}); err != nil {
			t.Fatal(err)
		}
		if _, ok := tsgwReqJSON(t, rt)["abortSignal"]; ok {
			t.Fatal("abortSignal in the request body")
		}
	})
}

func tsgwUserPrompt(parts ...types.ContentPart) types.Prompt {
	return types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: parts}}}
}

func tsgwPromptContent(t *testing.T, rt *tsgwTransport, msg int) []interface{} {
	t.Helper()
	p := tsgwReqJSON(t, rt)["prompt"].([]interface{})
	return p[msg].(map[string]interface{})["content"].([]interface{})
}

func TestTSPortLanguageModelImagePartEncoding(t *testing.T) {
	b64 := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > Image part encoding > should not modify prompt without image parts
	t.Run("no image parts", func(t *testing.T) {
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: tsgwTestPrompt})
		tsgwJSONEq(t, tsgwReqJSON(t, rt)["prompt"], `[{"role":"user","content":[{"type":"text","text":"Hello"}]}]`)
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > Image part encoding > should encode Uint8Array image part to inline base64 data with default mime type
	t.Run("bytes default mime type", func(t *testing.T) {
		img := []byte{1, 2, 3, 4}
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: tsgwUserPrompt(
			types.TextContent{Text: "Describe this image:"},
			types.FileContent{Data: img, MediaType: "image/jpeg"})})
		c := tsgwPromptContent(t, rt, 0)
		part := c[1].(map[string]interface{})
		if part["type"] != "file" || part["mediaType"] != "image/jpeg" {
			t.Fatalf("part = %v", part)
		}
		tsgwJSONEq(t, part["data"], `{"type":"data","data":"`+b64(img)+`"}`)
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > Image part encoding > should encode Uint8Array image part to inline base64 data with specified mime type
	t.Run("bytes specified mime type", func(t *testing.T) {
		img := []byte{5, 6, 7, 8}
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: tsgwUserPrompt(
			types.FileContent{Data: img, MediaType: "image/png"})})
		part := tsgwPromptContent(t, rt, 0)[0].(map[string]interface{})
		if part["type"] != "file" || part["mediaType"] != "image/png" {
			t.Fatalf("part = %v", part)
		}
		tsgwJSONEq(t, part["data"], `{"type":"data","data":"`+b64(img)+`"}`)
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > Image part encoding > should not modify image part with URL
	t.Run("url unchanged", func(t *testing.T) {
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: tsgwUserPrompt(
			types.TextContent{Text: "Image URL:"},
			types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/image.jpg"}, MediaType: "image/jpeg"})})
		part := tsgwPromptContent(t, rt, 0)[1].(map[string]interface{})
		if part["type"] != "file" {
			t.Fatalf("part = %v", part)
		}
		tsgwJSONEq(t, part["data"], `{"type":"url","url":"https://example.com/image.jpg"}`)
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > doGenerate > Image part encoding > should handle mixed content types correctly
	t.Run("mixed content", func(t *testing.T) {
		img := []byte{1, 2, 3, 4}
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: tsgwUserPrompt(
			types.TextContent{Text: "First text."},
			types.FileContent{Data: img, MediaType: "image/gif"},
			types.TextContent{Text: "Second text."},
			types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/image2.png"}, MediaType: "image/png"})})
		c := tsgwPromptContent(t, rt, 0)
		tsgwJSONEq(t, c[0], `{"type":"text","text":"First text."}`)
		tsgwJSONEq(t, c[1], `{"type":"file","data":{"type":"data","data":"`+b64(img)+`"},"mediaType":"image/gif"}`)
		tsgwJSONEq(t, c[2], `{"type":"text","text":"Second text."}`)
		tsgwJSONEq(t, c[3], `{"type":"file","data":{"type":"url","url":"https://example.com/image2.png"},"mediaType":"image/png"}`)
	})
}

func TestTSPortLanguageModelProviderOptionsGenerate(t *testing.T) {
	cases := []struct {
		title string
		opts  string
		want  string
	}{
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass provider routing order for doGenerate
		{"routing order", `{"gateway":{"order":["bedrock","anthropic"]}}`, `{"gateway":{"order":["bedrock","anthropic"]}}`},
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass single provider in order array
		{"single provider order", `{"gateway":{"order":["openai"]}}`, `{"gateway":{"order":["openai"]}}`},
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should validate provider options against schema
		{"validate order", `{"gateway":{"order":["anthropic","bedrock","openai"]}}`, `{"gateway":{"order":["anthropic","bedrock","openai"]}}`},
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass providerTimeouts for doGenerate
		{"providerTimeouts", `{"gateway":{"providerTimeouts":{"byok":{"openai":5000,"anthropic":2000}}}}`, `{"gateway":{"providerTimeouts":{"byok":{"openai":5000,"anthropic":2000}}}}`},
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass zeroDataRetention option
		{"zeroDataRetention", `{"gateway":{"zeroDataRetention":true}}`, `{"gateway":{"zeroDataRetention":true}}`},
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass disallowPromptTraining option
		{"disallowPromptTraining", `{"gateway":{"disallowPromptTraining":true}}`, `{"gateway":{"disallowPromptTraining":true}}`},
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass quotaEntityId option
		{"quotaEntityId", `{"gateway":{"quotaEntityId":"entity-123"}}`, `{"gateway":{"quotaEntityId":"entity-123"}}`},
		// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > Provider Options > should pass quotaEntityId with other options
		{"quotaEntityId with user", `{"gateway":{"quotaEntityId":"entity-123","user":"user-456"}}`, `{"gateway":{"quotaEntityId":"entity-123","user":"user-456"}}`},
	}
	for _, c := range cases {
		t.Run(c.title, func(t *testing.T) {
			var po map[string]interface{}
			if err := json.Unmarshal([]byte(c.opts), &po); err != nil {
				t.Fatal(err)
			}
			_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{ProviderOptions: po})
			tsgwJSONEq(t, tsgwReqJSON(t, rt)["providerOptions"], c.want)
		})
	}
}

func TestTSPortLanguageModelFileDataEncoding(t *testing.T) {
	b64 := func(b []byte) string { return base64.StdEncoding.EncodeToString(b) }
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > file data encoding > should base64-encode Uint8Array data in a reasoning-file part
	t.Run("reasoning-file bytes", func(t *testing.T) {
		bytes := []byte{1, 2, 3, 4}
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ReasoningFileContent{FileData: types.FileData{Type: types.FileDataTypeData, Data: bytes}, MediaType: "image/png"}}}}}})
		c := tsgwPromptContent(t, rt, 0)[0].(map[string]interface{})
		tsgwJSONEq(t, c["data"], `{"type":"data","data":"`+b64(bytes)+`"}`)
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > file data encoding > should base64-encode Uint8Array data in tool-result file content
	t.Run("tool-result file content bytes", func(t *testing.T) {
		bytes := []byte{5, 6, 7, 8}
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{
			types.ToolResultContent{ToolCallID: "call_1", ToolName: "render", Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent,
				Content: []types.ToolResultContentBlock{types.FileContentBlock{FileData: types.FileData{Type: types.FileDataTypeData, Data: bytes}, MediaType: "image/png"}}}}}}}}})
		c := tsgwPromptContent(t, rt, 0)[0].(map[string]interface{})
		v := c["output"].(map[string]interface{})["value"].([]interface{})[0].(map[string]interface{})
		tsgwJSONEq(t, v["data"], `{"type":"data","data":"`+b64(bytes)+`"}`)
	})
	// TS: packages/gateway/src/gateway-language-model.test.ts :: GatewayLanguageModel > file data encoding > should not modify reasoning-file data that is a URL
	t.Run("reasoning-file url", func(t *testing.T) {
		_, rt := tsgwGenerate(t, tsgwV4Body, &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleAssistant, Content: []types.ContentPart{
			types.ReasoningFileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "https://example.com/a.png"}, MediaType: "image/png"}}}}}})
		c := tsgwPromptContent(t, rt, 0)[0].(map[string]interface{})
		tsgwJSONEq(t, c["data"], `{"type":"url","url":"https://example.com/a.png"}`)
	})
}
