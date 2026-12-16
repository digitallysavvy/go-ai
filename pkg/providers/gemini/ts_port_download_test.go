package gemini

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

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
