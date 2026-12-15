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

// TS split-data-url: header.split(';')[0].split(':')[1] is "" for "data:;base64,x"
// and "data:,x", and `dataUrlMediaType ?? part.mediaType` falls back only on
// null or undefined. An empty media type written in a data: URL therefore wins
// over the declared one, in the Anthropic converter as in core normalization.
func TestCoverage3AnthropicEmptyDataURLMediaTypeWins(t *testing.T) {
	for _, url := range []string{"data:;base64,aGk=", "data:,aGk="} {
		for _, declared := range []string{"", "application/pdf", "image/png"} {
			f, err := resolveAnthropicFile(types.FileData{}, nil, url, "", "", declared, "")
			if err != nil {
				t.Fatalf("url %q declared %q: %v", url, declared, err)
			}
			if f.mediaType != "" {
				t.Errorf("url %q declared %q: resolveAnthropicFile media type = %q, want the empty one of the URL", url, declared, f.mediaType)
			}
			n, err := NormalizeFileContent(types.FileContent{URL: url, MediaType: declared})
			if err != nil {
				t.Fatalf("url %q declared %q: normalize: %v", url, declared, err)
			}
			if n.MediaType != f.mediaType {
				t.Errorf("url %q declared %q: normalize media type %q differs from the Anthropic converter's %q", url, declared, n.MediaType, f.mediaType)
			}
		}
	}
}
