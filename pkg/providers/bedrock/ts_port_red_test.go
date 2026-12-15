//go:build tsportred

package bedrock

import (
	"context"
	"regexp"
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/ai"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Failing port kept under the tsportred tag (finding, see the report).
//
// TS AmazonBedrockChatLanguageModel.supportedUrls declares that s3:// image and
// video URLs are passed to the model as they are. The Go LanguageModel has no
// SupportedURLs method, so pkg/ai treats it as supporting no URL and tries to
// download an s3:// file part before the request is built.

// TS: packages/amazon-bedrock/src/amazon-bedrock-chat-language-model.test.ts :: supportedUrls > should support S3 URLs for image and video parts
func TestTSPortRedSupportedURLsS3(t *testing.T) {
	m := tsStreamModelWith(t, tsClaudeHaiku, &tsStreamFake{}, nil)
	su, ok := interface{}(m).(interface{ SupportedURLs() map[string][]string })
	if !ok {
		t.Fatal("LanguageModel has no SupportedURLs method (TS supportedUrls: image/* and video/* match ^s3://)")
	}
	got := su.SupportedURLs()
	for _, mt := range []string{"image/*", "video/*"} {
		if len(got[mt]) != 1 || !regexp.MustCompile(got[mt][0]).MatchString("s3://bucket/key") {
			t.Fatalf("SupportedURLs()[%q] = %v", mt, got[mt])
		}
	}
}

// Consequence of the missing declaration, through the core call path: an s3:// image
// part reaches Converse unchanged in TS; in Go the core tries to download it first.
func TestTSPortRedS3ImageThroughGenerateText(t *testing.T) {
	f := &tsStreamFake{header: nil, body: []byte(tsConverseJSON)}
	f.header = map[string][]string{"Content-Type": {"application/json"}}
	m := tsStreamModelWith(t, tsClaudeHaiku, f, nil)
	_, err := ai.GenerateText(context.Background(), ai.GenerateTextOptions{
		Model: m,
		Messages: []types.Message{{Role: types.RoleUser, Content: []types.ContentPart{
			types.FileContent{MediaType: "image/png", URL: "s3://bucket/a.png"},
		}}},
	})
	if err != nil {
		t.Fatalf("GenerateText with an s3:// image failed: %v", err)
	}
	if f.req == nil {
		t.Fatal("no request was sent")
	}
}
