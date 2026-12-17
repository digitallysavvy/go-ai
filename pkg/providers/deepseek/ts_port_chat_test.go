package deepseek

import (
	"reflect"
	"testing"
)

// TS: packages/deepseek/src/chat/deepseek-chat-language-model.test.ts :: DeepSeekChatLanguageModel > supportedUrls > should natively support HTTP image URLs
func TestTSPortChatSupportedURLsHTTPImages(t *testing.T) {
	m, err := New(Config{APIKey: "test-api-key"}).LanguageModel("deepseek-chat")
	if err != nil {
		t.Fatal(err)
	}
	su, ok := m.(interface{ SupportedURLs() map[string][]string })
	if !ok {
		t.Fatalf("%T has no SupportedURLs", m)
	}
	want := map[string][]string{"image/*": {`^https?://.*$`}}
	if got := su.SupportedURLs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("SupportedURLs = %v, want %v", got, want)
	}
}
