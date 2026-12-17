package moonshot

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

func TestMoonshotInlineWildcardImageIsSniffed(t *testing.T) {
	png := []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a, 0, 0, 0, 0}
	out, _, err := convertToMoonshotChatMessages("kimi-k2.5", []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
		types.TextContent{Text: "a"},
		types.FileContent{MediaType: "image/*", Data: png},
	}}}, "")
	if err != nil {
		t.Fatal(err)
	}
	parts := out[0].(map[string]interface{})["content"].([]interface{})
	img := parts[1].(map[string]interface{})["image_url"].(map[string]interface{})["url"].(string)
	if !strings.HasPrefix(img, "data:image/png;base64,") {
		t.Fatalf("url = %s, want sniffed image/png data URL", img)
	}
}

// TS: packages/moonshotai/src/convert-to-moonshotai-chat-messages.test.ts :: message names > should serialize a name from a custom provider options namespace
func TestMoonshotMessageNameFromCustomProviderOptionsNamespace(t *testing.T) {
	msgs := []types.Message{{
		Role:            types.RoleUser,
		Content:         []types.ContentPart{types.TextContent{Text: "Hello"}},
		ProviderOptions: map[string]interface{}{"custom": map[string]interface{}{"name": "alice"}},
	}}
	out, _, err := convertToMoonshotChatMessagesNamed("kimi-k2.5", msgs, "", "custom")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"role": "user", "content": "Hello", "name": "alice"}
	if len(out) != 1 || !reflect.DeepEqual(out[0], want) {
		t.Fatalf("messages = %#v, want %#v", out, want)
	}
	// Default namespace: "custom" is not read.
	out, _, err = convertToMoonshotChatMessages("kimi-k2.5", msgs, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := out[0].(map[string]interface{})["name"]; ok {
		t.Fatalf("name read without the namespace: %#v", out[0])
	}
}

// The model built with a custom provider id reads that namespace for its
// options and writes providerMetadata under it (TS providerOptionsName).
func TestMoonshotCustomProviderNameNamespace(t *testing.T) {
	var body map[string]interface{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"x","object":"chat.completion","model":"kimi-k2.5","choices":[{"index":0,"message":{"role":"assistant","content":"hi"},"finish_reason":"stop"}],"usage":{"prompt_tokens":1,"completion_tokens":1,"total_tokens":2}}`))
	}))
	defer srv.Close()
	p := New(Config{APIKey: "k", BaseURL: srv.URL, ProviderName: " custom .chat"})
	m, err := p.LanguageModel("kimi-k2.5")
	if err != nil {
		t.Fatal(err)
	}
	if m.Provider() != " custom .chat" {
		t.Fatalf("Provider() = %q", m.Provider())
	}
	res, err := m.DoGenerate(context.Background(), &provider.GenerateOptions{
		Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{types.TextContent{Text: "Hello"}},
			ProviderOptions: map[string]interface{}{"custom": map[string]interface{}{"name": "alice"}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	msgs, _ := body["messages"].([]interface{})
	if len(msgs) != 1 || msgs[0].(map[string]interface{})["name"] != "alice" {
		t.Fatalf("messages = %#v", body["messages"])
	}
	if _, ok := res.ProviderMetadata["custom"]; !ok || len(res.ProviderMetadata) != 1 {
		t.Fatalf("provider metadata = %#v", res.ProviderMetadata)
	}
}
