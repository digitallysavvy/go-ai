package prompt

import (
	"testing"

	"github.com/digitallysavvy/go-ai/pkg/provider/types"
)

// TS convertPartToLanguageModelPart: `mediaType = dataUrlMediaType ??
// part.mediaType`. The media type written in a data: URL wins over the
// declared one (core NormalizeFileContent does the same before providers see
// the prompt); the Anthropic converter must agree when it is given a part that
// was not normalized.
func TestCoverage2AnthropicDataURLMediaTypeWinsOverDeclared(t *testing.T) {
	coverage2RunAnthropic(t, []coverage2AnthropicCase{
		{
			name: "pdf data URL declared as octet-stream",
			messages: []types.Message{coverage2User(
				types.FileContent{FileData: types.FileData{Type: types.FileDataTypeURL, URL: "data:application/pdf;base64,JVBERi0="}, MediaType: "application/octet-stream"},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"document","source":{"type":"base64","media_type":"application/pdf","data":"JVBERi0="}}]}]`,
			wantBetas:    []string{AnthropicBetaPDFs},
		},
		{
			name: "text data URL declared as an image",
			messages: []types.Message{coverage2User(
				types.FileContent{URL: "data:text/plain;base64,aGk=", MediaType: "image/png", Filename: "note.txt"},
			)},
			wantMessages: `[{"role":"user","content":[{"type":"document","source":{"type":"text","media_type":"text/plain","data":"hi"},"title":"note.txt"}]}]`,
		},
	})
}
