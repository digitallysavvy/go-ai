package gemini

import (
	"context"
	"encoding/json"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/digitallysavvy/go-ai/pkg/provider"
	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// Ports of packages/google/src/download-tool-result-files.test.ts through the
// model's ToolResultDownload seam: the default downloader is the validated,
// DNS-pinned fileutil download that cannot be pointed at a fake transport, so
// the TS global-fetch mock becomes a fake download function.

func toolResultPrompt(urls ...string) []types.Message {
	var blocks []types.ToolResultContentBlock
	for _, u := range urls {
		blocks = append(blocks, types.FileContentBlock{URL: u, MediaType: "image"})
	}
	return []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
		ToolCallID: "tool-call-id", ToolName: "get-image",
		Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: blocks},
	}}}}
}

// The TS assertion that fetch is called with { redirect: 'manual' } cannot be
// made through the seam (redirect handling is inside the default downloader).
// TS: packages/google/src/download-tool-result-files.test.ts :: downloadToolResultFiles > downloads remote files in tool results without changing user files
func TestTSPortDownloadToolResultFilesLeavesUserFilesAlone(t *testing.T) {
	var urls []string
	m := &LanguageModel{cfg: Config{ToolResultDownloadMaxBytes: 7 * 1024 * 1024,
		ToolResultDownload: func(ctx context.Context, url string, maxBytes int64) ([]byte, string, error) {
			urls = append(urls, url)
			return []byte{0xff, 0xd8, 0xff}, "image/jpeg", nil
		}}}
	user := types.Message{Role: types.RoleUser, Content: []types.ContentPart{types.FileContent{URL: "https://example.com/user-image.png", MediaType: "image/png"}}}
	prompt := append([]types.Message{user}, toolResultPrompt("https://example.com/tool-image.jpg")...)

	out, err := m.downloadToolResultFiles(context.Background(), prompt, nil)
	assert.NoError(t, err)
	assert.Equal(t, []string{"https://example.com/tool-image.jpg"}, urls)
	assert.Equal(t, user, out[0])
	fb := out[1].Content[0].(types.ToolResultContent).Output.Content[0].(types.FileContentBlock)
	assert.Equal(t, "image/jpeg", fb.MediaType)
	assert.Equal(t, []byte{0xff, 0xd8, 0xff}, fb.Data)
	assert.Empty(t, fb.URL)
}

// TS: packages/google/src/download-tool-result-files.test.ts :: downloadToolResultFiles > preserves tool result URLs supported in function responses
func TestTSPortDownloadToolResultFilesPreservesSupportedURLs(t *testing.T) {
	called := false
	m := &LanguageModel{cfg: Config{ToolResultDownloadMaxBytes: 7 * 1024 * 1024,
		ToolResultDownload: func(context.Context, string, int64) ([]byte, string, error) { called = true; return nil, "", nil }}}
	prompt := toolResultPrompt("gs://example-bucket/tool-image.jpg")
	out, err := m.downloadToolResultFiles(context.Background(), prompt, map[string][]*regexp.Regexp{"*": {regexp.MustCompile(`^gs://.*$`)}})
	assert.NoError(t, err)
	assert.False(t, called, "fetch must not be called")
	assert.Equal(t, prompt, out)
}

// TS: packages/google/src/download-tool-result-files.test.ts :: downloadToolResultFiles > downloads files sequentially
func TestTSPortDownloadToolResultFilesSequential(t *testing.T) {
	active, maxActive := 0, 0
	m := &LanguageModel{cfg: Config{ToolResultDownloadMaxBytes: 7 * 1024 * 1024,
		ToolResultDownload: func(context.Context, string, int64) ([]byte, string, error) {
			active++
			maxActive = max(maxActive, active)
			time.Sleep(time.Millisecond)
			active--
			return []byte{0xff, 0xd8, 0xff}, "", nil
		}}}
	_, err := m.downloadToolResultFiles(context.Background(),
		toolResultPrompt("https://example.com/tool-image-1.jpg", "https://example.com/tool-image-2.jpg"), nil)
	assert.NoError(t, err)
	assert.Equal(t, 1, maxActive)
}

// The TS case serves 3 bytes over https with a 2 byte limit; the default
// downloader cannot reach a fake transport, so the same 3 bytes come from a
// data: URL (the default downloader's own limit applies to them).
// TS: packages/google/src/download-tool-result-files.test.ts :: downloadToolResultFiles > limits the size of each download
func TestTSPortDownloadToolResultFilesLimitsSize(t *testing.T) {
	m := &LanguageModel{cfg: Config{ToolResultDownloadMaxBytes: 2}}
	_, err := m.downloadToolResultFiles(context.Background(), toolResultPrompt("data:image/jpeg;base64,/9j/"), nil)
	if err == nil || !strings.Contains(err.Error(), "exceeded maximum size of 2 bytes") {
		t.Fatalf("err = %v, want the 2 byte limit", err)
	}
}

// Go idiom: WORKFLOW_SERIALIZE/DESERIALIZE of the model config is a JS
// mechanism and is not asserted (the Go model is not serialized); what is
// asserted is the behaviour the restored model must show: gs:// forwarded as
// fileData on a Vertex Gemini 3 model, the https file downloaded once and sent
// as inlineData.
// TS: packages/google/src/google-language-model.test.ts :: doGenerate > should preserve Vertex tool result URL handling across workflow serialization
func TestTSPortVertexToolResultURLHandling(t *testing.T) {
	var downloaded []string
	m := NewLanguageModel(Config{
		ProviderName: "google.vertex.chat", MetadataKey: "vertex", ProviderOptionsKeys: []string{"googleVertex", "vertex", "google"},
		IsVertex: true, SupportsGoogleCloudStorageUrls: true, ToolResultDownloadMaxBytes: 7 * 1024 * 1024,
		ToolResultDownload: func(ctx context.Context, url string, maxBytes int64) ([]byte, string, error) {
			downloaded = append(downloaded, url)
			return []byte{0xff, 0xd8, 0xff}, "image/jpeg", nil
		},
	}, "gemini-3.7-flash")
	opts := &provider.GenerateOptions{Prompt: types.Prompt{Messages: []types.Message{{Role: types.RoleTool, Content: []types.ContentPart{types.ToolResultContent{
		ToolCallID: "testCallId", ToolName: "viewFiles",
		Output: &types.ToolResultOutput{Type: types.ToolResultOutputContent, Content: []types.ToolResultContentBlock{
			types.FileContentBlock{URL: "gs://example-bucket/result.png", MediaType: "image/png"},
			types.FileContentBlock{URL: "https://example.com/tool-result.jpg", MediaType: "image/jpeg"},
		}},
	}}}}}}
	body, _, _, err := m.buildRequest(context.Background(), opts, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(downloaded, []string{"https://example.com/tool-result.jpg"}) {
		t.Fatalf("downloaded = %v", downloaded)
	}
	raw, _ := json.Marshal(body["contents"])
	var contents []struct {
		Parts []struct {
			FunctionResponse struct {
				Parts []map[string]map[string]string `json:"parts"`
			} `json:"functionResponse"`
		} `json:"parts"`
	}
	if err := json.Unmarshal(raw, &contents); err != nil || len(contents) != 1 || len(contents[0].Parts) != 1 {
		t.Fatalf("contents = %s (%v)", raw, err)
	}
	got := contents[0].Parts[0].FunctionResponse.Parts
	want := []map[string]map[string]string{
		{"fileData": {"mimeType": "image/png", "fileUri": "gs://example-bucket/result.png"}},
		{"inlineData": {"mimeType": "image/jpeg", "data": "/9j/"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("function response parts = %s, want %v", raw, want)
	}
}
